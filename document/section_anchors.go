package document

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/yuin/goldmark/v2/ast"
	"github.com/yuin/goldmark/v2/extension"
	"github.com/yuin/goldmark/v2/parser"
	"github.com/yuin/goldmark/v2/util"
	"golang.org/x/text/unicode/norm"
)

// SectionAnchorGrammarV1 is the section anchor grammar. A section's anchor_id
// is the slugs of its headings from the top one down, joined by "/". A slug is
// the heading's plain text, lowercased, with spaces as "-" and only letters,
// numbers, marks, "-" and "_" kept; a heading with no such characters is
// "section". A slug already used by an earlier sibling under the same parent
// gets "-2", "-3" and so on. The document itself has the empty anchor. A leaf
// alias, the last slug alone, is offered when exactly one section ends in it
// and it is no section's full anchor. Text outside every heading is cited as
// "line-<n>" by the 1-based line it starts on.
//
// An anchor follows the headings and so survives edits to other sections and
// a different rendition engine; content_sha256 says whether the text under it
// changed. The grammar is versioned: a change gets a new name.
const SectionAnchorGrammarV1 = "docbank-section-anchor/v1"

// MaxTextAnchorChars bounds an anchor_id: six slugs of at most
// MaxTextOutlineTitleChars characters, each with a suffix, and their separators.
const MaxTextAnchorChars = 1100

// MaxTextHeadingDepth is the deepest heading path.
const MaxTextHeadingDepth = 6

// SectionHeading is the part of a heading that decides its anchor.
type SectionHeading struct {
	Level         int
	TitleMarkdown string
}

// SectionAnchor is the anchor of one heading section.
type SectionAnchor struct {
	ID    string
	Alias string
	// HeadingPath is the plain titles from the top heading to this one,
	// leaving out headings with no text. It is never nil.
	HeadingPath []string
}

// headingTrail follows the open headings of a document as it is read in order.
type headingTrail struct {
	frames []*anchorFrame
}

type anchorFrame struct {
	level int
	id    string
	path  []string
	used  map[string]struct{}
}

// enter closes every open heading at the same or a deeper level, opens the new
// one and returns its anchor.
func (t *headingTrail) enter(level int, titleMarkdown string) (SectionAnchor, string) {
	if len(t.frames) == 0 {
		t.frames = []*anchorFrame{{used: map[string]struct{}{}}}
	}
	for len(t.frames) > 1 && t.frames[len(t.frames)-1].level >= level {
		t.frames = t.frames[:len(t.frames)-1]
	}
	parent := t.frames[len(t.frames)-1]
	title := PlainHeadingTitle(titleMarkdown)
	base := HeadingSlug(title)
	slug := base
	for suffix := 2; ; suffix++ {
		if _, taken := parent.used[slug]; !taken {
			break
		}
		slug = base + "-" + strconv.Itoa(suffix)
	}
	parent.used[slug] = struct{}{}
	id := slug
	if parent.id != "" {
		id = parent.id + "/" + slug
	}
	path := append([]string{}, parent.path...)
	if title != "" {
		path = append(path, title)
	}
	t.frames = append(t.frames, &anchorFrame{level: level, id: id, path: path, used: map[string]struct{}{}})
	return SectionAnchor{ID: id, HeadingPath: path}, slug
}

// path returns the titles of the headings open now.
func (t *headingTrail) path() []string {
	if len(t.frames) == 0 {
		return nil
	}
	return t.frames[len(t.frames)-1].path
}

// AssignSectionAnchors gives each heading its anchor under SectionAnchorGrammarV1.
func AssignSectionAnchors(headings []SectionHeading) []SectionAnchor {
	anchors := make([]SectionAnchor, len(headings))
	leaves := make([]string, len(headings))
	leafCount := make(map[string]int, len(headings))
	var trail headingTrail
	for i, heading := range headings {
		anchors[i], leaves[i] = trail.enter(heading.Level, heading.TitleMarkdown)
		leafCount[leaves[i]]++
	}
	ids := make(map[string]struct{}, len(anchors))
	for _, anchor := range anchors {
		ids[anchor.ID] = struct{}{}
	}
	for i := range anchors {
		_, shadows := ids[leaves[i]]
		if leaves[i] != anchors[i].ID && leafCount[leaves[i]] == 1 && !shadows {
			anchors[i].Alias = leaves[i]
		}
	}
	return anchors
}

var (
	headingHTMLTag = regexp.MustCompile(`<[^>]*>`)
	headingLink    = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	headingEscape  = regexp.MustCompile("\\\\([!-/:-@\\[-`{-~])")
	headingMarks   = strings.NewReplacer("*", "", "`", "", "~~", "")
)

// PlainHeadingTitle reduces a heading's Markdown to NFC text: a link keeps its
// label; HTML tags, backslash escapes and emphasis marks go; whitespace
// collapses; and the result stops at MaxTextOutlineTitleChars characters.
func PlainHeadingTitle(markdown string) string {
	plain := headingHTMLTag.ReplaceAllString(markdown, "")
	plain = headingLink.ReplaceAllString(plain, "$1")
	plain = headingEscape.ReplaceAllString(plain, "$1")
	plain = headingMarks.Replace(plain)
	plain = norm.NFC.String(strings.Join(strings.Fields(plain), " "))
	if utf8.RuneCountInString(plain) > MaxTextOutlineTitleChars {
		plain = strings.TrimSpace(string([]rune(plain)[:MaxTextOutlineTitleChars]))
	}
	return plain
}

// HeadingSlug is one slug of SectionAnchorGrammarV1.
func HeadingSlug(plain string) string {
	var slug strings.Builder
	for _, char := range strings.ToLower(plain) {
		switch {
		case char == ' ':
			slug.WriteByte('-')
		case char == '-' || char == '_' || unicode.IsLetter(char) || unicode.IsNumber(char) || unicode.IsMark(char):
			slug.WriteRune(char)
		}
	}
	if slug.Len() == 0 {
		return "section"
	}
	return slug.String()
}

// SectionContentSHA256 hashes a section's Markdown with CRLF read as LF and
// without trailing whitespace or trailing "---" unit separators, so it follows
// the section's words and not the layout of the build that holds it.
func SectionContentSHA256(text []byte) string {
	text = TrimSectionText(text)
	if bytes.IndexByte(text, '\r') >= 0 {
		text = bytes.ReplaceAll(text, []byte("\r\n"), []byte("\n"))
	}
	digest := sha256.Sum256(text)
	return hex.EncodeToString(digest[:])
}

// TrimSectionText drops trailing whitespace and trailing "---" unit separators
// from a section's Markdown. A line span ends at the last line that remains.
func TrimSectionText(text []byte) []byte {
	for {
		text = bytes.TrimRight(text, " \t\r\n")
		switch {
		case bytes.Equal(text, []byte("---")):
			text = nil
		case bytes.HasSuffix(text, []byte("\n---")):
			text = text[:len(text)-len("---")]
		default:
			return text
		}
	}
}

// RenditionFrontMatterLength returns the byte length of the leading Docbank
// frontmatter envelope in a retained rendition, or 0 when there is none. It
// does not validate the envelope: section indexing only needs to step over it,
// because a Markdown parser reads its closing "---" as a heading underline.
func RenditionFrontMatterLength(data []byte) int {
	const opening = "---\ndocbank:\n  contract: \"" + RenditionMarkdownContractV1 + "\"\n"
	if !bytes.HasPrefix(data, []byte(opening)) {
		return 0
	}
	const closing = "\n---\n"
	end := bytes.Index(data[len(opening)-1:], []byte(closing))
	if end < 0 {
		return 0
	}
	length := len(opening) - 1 + end + len(closing)
	if length > maxRenditionFrontMatterBytes {
		return 0
	}
	return length
}

// NewMarkdownSectionParser returns the block-only Markdown parser that decides
// what a heading is. Inline parsing adds potentially quadratic work; titles use
// the original block lines. The block parsers and priorities are those of
// parser.CommonMark.
func NewMarkdownSectionParser() parser.Parser {
	return parser.New(
		parser.WithDefaultParsers(false),
		parser.WithBlockParsers(
			util.Prioritized(parser.NewSetextHeadingParser(), 100),
			util.Prioritized(parser.NewThematicBreakParser(), 200),
			util.Prioritized(parser.NewListParser(), 300),
			util.Prioritized(parser.NewListItemParser(), 400),
			util.Prioritized(parser.NewCodeBlockParser(), 500),
			util.Prioritized(parser.NewATXHeadingParser(), 600),
			util.Prioritized(parser.NewFencedCodeBlockParser(), 700),
			util.Prioritized(parser.NewBlockquoteParser(), 800),
			util.Prioritized(parser.NewHTMLBlockParser(), 900),
			util.Prioritized(parser.NewParagraphParser(), 1000),
		),
		parser.WithParagraphTransformers(util.Prioritized(parser.LinkReferenceParagraphTransformer, 100)),
		parser.WithExtensions(extension.NewTableParser()),
	)
}

// MarkdownHeading is one top-level heading found by ScanMarkdownHeadings.
type MarkdownHeading struct {
	// Offset is the byte offset of the heading's first line in the source.
	Offset         int
	Level          int
	TitleMarkdown  string
	TitleTruncated bool
}

// ScanMarkdownHeadings returns the top-level ATX and Setext headings of source
// in order, or ErrTextNavigationLimit when there are more than maxHeadings.
// Headings inside lists, quotes, code or tables are not headings, and a "---"
// between units is a thematic break.
func ScanMarkdownHeadings(source []byte, markdown parser.Parser, maxHeadings int) ([]MarkdownHeading, error) {
	root := markdown.Parse(source)
	var headings []MarkdownHeading
	for node := root.FirstChild(); node != nil; node = node.NextSibling() {
		heading, ok := node.(*ast.Heading)
		if !ok {
			continue
		}
		if len(headings) >= maxHeadings {
			return nil, ErrTextNavigationLimit
		}
		pos := heading.Pos()
		for pos > 0 && source[pos-1] != '\n' {
			pos--
		}
		title, truncated := headingSourceTitle(heading, source)
		headings = append(headings, MarkdownHeading{
			Offset: pos, Level: heading.Level, TitleMarkdown: title, TitleTruncated: truncated})
	}
	return headings, nil
}

func headingSourceTitle(heading *ast.Heading, data []byte) (string, bool) {
	var title strings.Builder
	for i, line := range heading.Source() {
		if i > 0 {
			title.WriteByte(' ')
		}
		title.Write(bytes.TrimSpace(line.Bytes(data)))
	}
	value := strings.TrimSpace(title.String())
	chars := 0
	for offset := range value {
		if chars == MaxTextOutlineTitleChars {
			return strings.Clone(value[:offset]), true
		}
		chars++
	}
	return strings.Clone(value), false
}
