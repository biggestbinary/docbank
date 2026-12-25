package processing

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"testing/synctest"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
	"github.com/yuin/goldmark/v2/ast"
	"github.com/yuin/goldmark/v2/parser"
	"github.com/yuin/goldmark/v2/text"
	"github.com/yuin/goldmark/v2/util"
	"go.kenn.io/docbank/document"

	"go.kenn.io/docbank/internal/store"
	"go.kenn.io/kit/pack"
	"go.kenn.io/kit/packstore"
)

func TestTextNavigationService(t *testing.T) {
	t.Parallel()
	f := NewTextCitationTestFixture(t)
	outline, err := f.Service.GetTextOutline(t.Context(),
		document.TextOutlineRequest{Citation: f.Citation})
	require.NoError(t, err)
	request := document.TextSectionRequest{Citation: f.Citation,
		Section: outline.EnclosingSection, MaxChars: 16000}
	before, err := f.Service.ReadTextSection(t.Context(), request)
	require.NoError(t, err)
	require.True(t, before.Complete)
	require.Contains(t, before.Text, "aé界🙂z")
	derived := f.Citation
	derived.Start = before.ActualStart
	derived.End = before.ActualEnd
	quote, err := f.Service.ResolveTextCitation(t.Context(), derived)
	require.NoError(t, err)
	require.Equal(t, before.Text, quote.Text)
	require.Equal(t, before.TextSHA256, quote.TextSHA256)
	publisher := mustPublisher(t, f.Catalog, f.Blobs)
	mustPublishRendition(t, publisher, f.fixture.stage(t,
		publicationIDs{"navigation-next-build", "navigation-next-attachment"},
		"replacement rendition", "Other quote"))
	f.ReplaceSource(t)
	after, err := f.Service.ReadTextSection(t.Context(), request)
	require.NoError(t, err)
	require.Equal(t, before, after)
}

func TestTextNavigationVerification(t *testing.T) {
	t.Parallel()
	f := newPublicationFixture(t)
	citation, size := writeCitationBlob(t, f, "quote; original suffix")
	for _, tc := range []struct {
		name   string
		source verifiedBlobReader
		cause  error
	}{
		{"unverified", citationReadBoundary{source: f.blobs, unverified: true},
			pack.ErrVerificationIncomplete},
		{"dropped", citationReadBoundary{source: f.blobs, wrap: func(io.Reader) io.Reader {
			return iotest.ErrReader(io.ErrUnexpectedEOF)
		}}, io.ErrUnexpectedEOF},
		{"close", citationReadBoundary{source: f.blobs, closeErr: io.ErrClosedPipe}, io.ErrClosedPipe},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := readTextNavigationBlob(t.Context(), tc.source, citation, size)
			require.ErrorIs(t, err, tc.cause)
			require.Empty(t, got)
			if tc.name == "unverified" {
				require.ErrorIs(t, err, document.ErrCitationIntegrity)
			} else {
				require.NotErrorIs(t, err, document.ErrCitationIntegrity)
			}
		})
	}
	_, err := readTextNavigationBlob(t.Context(), f.blobs, citation, size+1)
	require.ErrorIs(t, err, document.ErrCitationIntegrity)
	bad, badSize := writeCitationBlob(t, f, "quote\xff")
	_, err = readTextNavigationBlob(t.Context(), f.blobs, bad, badSize)
	require.ErrorIs(t, err, document.ErrCitationIntegrity)
	layout, err := packstore.NewLayout(filepath.Join(filepath.Dir(f.databasePath), "blobs"),
		packstore.LayoutOptions{Staging: packstore.StagingStoreDirectory, StagingDir: "tmp"})
	require.NoError(t, err)
	hash, err := packstore.ParseHash(citation.RenditionSHA256)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(layout.LoosePath(hash), []byte("quote; tampered suffix"), 0o600))
	_, err = readTextNavigationBlob(t.Context(), f.blobs, citation, size)
	require.ErrorIs(t, err, document.ErrCitationIntegrity)
	require.NoError(t, f.blobs.Remove(citation.RenditionSHA256))
	_, err = readTextNavigationBlob(t.Context(), f.blobs, citation, size)
	require.ErrorIs(t, err, document.ErrCitationUnavailable)
}

func TestTextNavigationReadLimits(t *testing.T) {
	t.Parallel()
	f := newPublicationFixture(t)
	citation, size := writeCitationBlob(t, f, strings.Repeat("x", document.MaxTextNavigationBytes))
	got, err := readTextNavigationBlob(t.Context(), f.blobs, citation, size)
	require.NoError(t, err)
	require.Len(t, got, document.MaxTextNavigationBytes)
	_, err = readTextNavigationBlob(t.Context(), nil, citation, size+1)
	require.ErrorIs(t, err, document.ErrTextNavigationLimit)
	stream := &instrumentedVerifiedStream{reader: strings.NewReader(strings.Repeat("x", int(size)+8))}
	_, err = readTextNavigationBlob(t.Context(),
		instrumentedVerifiedSource{stream: stream, size: size}, citation, size)
	require.ErrorIs(t, err, document.ErrCitationIntegrity)
	require.NotErrorIs(t, err, document.ErrTextNavigationLimit)
	require.LessOrEqual(t, stream.bytesRead, int(size)+1)
}

type navigationPausedCatalog struct {
	*store.PackCatalog

	entered chan struct{}
	resume  chan struct{}
	calls   atomic.Int32
}

func (c *navigationPausedCatalog) ResolveLocations(
	ctx context.Context, hash packstore.Hash,
) (packstore.Resolution, error) {
	locations, err := c.PackCatalog.ResolveLocations(ctx, hash)
	if err != nil {
		return locations, err
	}
	if c.calls.Add(1) <= 2 {
		c.entered <- struct{}{}
		select {
		case <-ctx.Done():
			return packstore.Resolution{}, ctx.Err()
		case <-c.resume:
		}
	}
	return locations, nil
}

func TestTextNavigationAdmission(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		f := NewTextCitationTestFixture(t)
		paused := &navigationPausedCatalog{PackCatalog: store.NewPackCatalog(f.Catalog),
			entered: make(chan struct{}, 2), resume: make(chan struct{})}
		release := sync.OnceFunc(func() { close(paused.resume) })
		defer release()
		blobs := mustBlobs(t, paused, filepath.Join(filepath.Dir(f.fixture.databasePath), "blobs"))
		t.Cleanup(func() { require.NoError(t, blobs.Close()) })
		f.Service.blobs = blobs
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		request := document.TextOutlineRequest{Citation: f.Citation}
		done := make(chan error, 2)
		for range 2 {
			go func() { _, err := f.Service.GetTextOutline(ctx, request); done <- err }()
		}
		for range 2 {
			select {
			case <-paused.entered:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		}
		waiting, stop := context.WithTimeout(ctx, 50*time.Millisecond)
		defer stop()
		_, err := f.Service.GetTextOutline(waiting, request)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.Equal(t, int32(2), paused.calls.Load(), "third read must not reach physical I/O")
		quote, err := f.Service.ResolveTextCitation(ctx, f.Citation)
		require.NoError(t, err)
		require.Equal(t, "é界🙂", quote.Text)
		release()
		for range 2 {
			require.NoError(t, <-done)
		}
		bad := request
		bad.Citation.BuildID = strings.Repeat("f", 64)
		_, err = f.Service.GetTextOutline(ctx, bad)
		require.ErrorIs(t, err, document.ErrCitationUnavailable)
		_, err = f.Service.GetTextOutline(ctx, request)
		require.NoError(t, err)
	})
}

type navigationParsePause struct {
	entered chan struct{}
	resume  <-chan struct{}
}

func (p navigationParsePause) Transform(_ *ast.Document, _ text.Reader, _ parser.Context) {
	p.entered <- struct{}{}
	<-p.resume
}

func TestTextNavigationParsingReleasesCapture(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		f := NewTextCitationTestFixture(t)
		request := document.TextOutlineRequest{Citation: f.Citation}
		entered, resume := make(chan struct{}, 2), make(chan struct{})
		release := sync.OnceFunc(func() { close(resume) })
		defer release()
		f.Service.textParser = func() parser.Parser {
			p := newTextSectionParser()
			// goldmark v2 keeps AddOptions on its concrete parser only.
			configurable, ok := p.(interface {
				AddOptions(options ...parser.Option)
			})
			require.True(t, ok, "goldmark parser no longer accepts added options")
			configurable.AddOptions(parser.WithASTTransformers(
				util.Prioritized[parser.ASTTransformer](navigationParsePause{entered, resume}, 1000)))
			return p
		}
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		done := make(chan error, 2)
		for range 2 {
			go func() { _, err := f.Service.GetTextOutline(ctx, request); done <- err }()
		}
		for range 2 {
			select {
			case <-entered:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		}
		waiting, stop := context.WithTimeout(ctx, 50*time.Millisecond)
		defer stop()
		_, err := f.Service.GetTextOutline(waiting, request)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		purge := DerivativePurgeRequest{AttachmentIDs: []string{f.Citation.RenditionAttachmentID}}
		plan, err := f.Service.PlanDerivativePurge(ctx, purge)
		require.NoError(t, err)
		receipt, err := f.Service.RunDerivativePurge(ctx, DerivativePurgeJobRequest{
			DerivativePurgeRequest: purge, PlanFingerprint: plan.Fingerprint})
		require.NoError(t, err, "purge must finish while the actual parser is paused")
		require.Equal(t, 1, receipt.RemovedAttachments)
		release()
		for range 2 {
			require.NoError(t, <-done)
		}
		_, err = f.Service.GetTextOutline(ctx, request)
		require.ErrorIs(t, err, document.ErrCitationUnavailable)
	})
}

func TestTextNavigationMutationAfterSnapshot(t *testing.T) {
	t.Parallel()
	f := NewTextCitationTestFixture(t)
	outline, err := f.Service.GetTextOutline(t.Context(),
		document.TextOutlineRequest{Citation: f.Citation})
	require.NoError(t, err)
	request := document.TextSectionRequest{Citation: f.Citation,
		Section: outline.EnclosingSection, MaxChars: 16000}
	entered, resume := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(resume) })
	defer release()
	blobs := mustBlobs(t, &citationPausedCatalog{PackCatalog: store.NewPackCatalog(f.Catalog),
		entered: entered, resume: resume}, filepath.Join(filepath.Dir(f.fixture.databasePath), "blobs"))
	t.Cleanup(func() { require.NoError(t, blobs.Close()) })
	f.Service.blobs = blobs
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	done := make(chan error, 1)
	var page document.TextSectionPage
	go func() { var err error; page, err = f.Service.ReadTextSection(ctx, request); done <- err }()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	err = f.Service.gate.MutateContext(ctx, func() error {
		_, _, err := f.Catalog.Trash(ctx, f.Citation.NodeID, store.UnconditionalRev)
		return err
	})
	require.NoError(t, err, "trash must finish during physical read")
	release()
	require.NoError(t, <-done)
	require.Contains(t, page.Text, "aé界🙂z")
	_, err = f.Service.ReadTextSection(ctx, request)
	require.ErrorIs(t, err, document.ErrCitationUnavailable)
}

func TestResolveTextCitationPlacement(t *testing.T) {
	t.Parallel()
	f := NewTextCitationTestFixture(t)
	quote, err := f.Service.ResolveTextCitation(t.Context(), f.Citation)
	require.NoError(t, err)
	require.Equal(t, "é界🙂", quote.Text)
	// The fixture's text has no heading, so the quotation is cited by its line.
	require.Equal(t, "line-1", quote.AnchorID)
	require.Empty(t, quote.HeadingPath)
	require.Equal(t, 1, quote.LineStart)
	require.Equal(t, 1, quote.LineEnd)
	require.Len(t, quote.ContentSHA256, 64)
	outline, err := f.Service.GetTextOutline(t.Context(), document.TextOutlineRequest{Citation: f.Citation})
	require.NoError(t, err)
	require.Equal(t, outline.Sections[0].ContentSHA256, quote.ContentSHA256)
}

func TestPlaceTextCitationInSection(t *testing.T) {
	t.Parallel()
	source := "---\ndocbank:\n  contract: \"docbank-sanitized-markdown/v1\"\n---\n# Top\nintro\n\n## Inner\nalpha\nbeta\n\n# Last\nend\n"
	index := sectionIndex(t, source)
	start := strings.Index(source, "alpha")
	chars := func(byteOffset int) int { return utf8.RuneCountInString(source[:byteOffset]) }
	result := document.ResolvedTextCitation{Citation: document.TextCitation{
		Start: chars(start), End: chars(start + len("alpha\nbeta"))}}
	index.place([]byte(source), &result)
	require.Equal(t, "top/inner", result.AnchorID)
	require.Equal(t, "inner", result.HeadingSlug)
	require.Equal(t, []string{"Top", "Inner"}, result.HeadingPath)
	require.Equal(t, 5, result.LineStart, "lines count from the first line after the envelope")
	require.Equal(t, 6, result.LineEnd)
	require.Equal(t, index.sections[2].ContentSHA256, result.ContentSHA256)
}

func placeAt(t *testing.T, source, quote string) document.ResolvedTextCitation {
	t.Helper()
	index := sectionIndex(t, source)
	at := strings.Index(source, quote)
	require.GreaterOrEqual(t, at, 0, "quote must be in the source")
	start := utf8.RuneCountInString(source[:at])
	result := document.ResolvedTextCitation{Citation: document.TextCitation{
		Start: start, End: start + utf8.RuneCountInString(quote)}}
	index.place([]byte(source), &result)
	return result
}

func TestPlaceTextCitationInEnvelope(t *testing.T) {
	t.Parallel()
	envelope := "---\ndocbank:\n  contract: \"docbank-sanitized-markdown/v1\"\n---\n"
	source := envelope + "first line\nsecond line\n\n# Top\nbody\n"
	envelopeChars := utf8.RuneCountInString(envelope)
	// Wholly inside the envelope: metadata, so nothing is placed.
	metadata := placeAt(t, source, "contract")
	require.Empty(t, metadata.AnchorID)
	require.Empty(t, metadata.ContentSHA256)
	require.Zero(t, metadata.LineStart)
	require.Zero(t, metadata.LineEnd)
	// Starting in the envelope and ending in the body: placed from the first
	// character of the body.
	spanning := document.ResolvedTextCitation{Citation: document.TextCitation{
		Start: envelopeChars - 8, End: envelopeChars + utf8.RuneCountInString("first line\nsecond")}}
	sectionIndex(t, source).place([]byte(source), &spanning)
	require.Equal(t, "line-1", spanning.AnchorID)
	require.Equal(t, 1, spanning.LineStart)
	require.Equal(t, 2, spanning.LineEnd)
	require.Len(t, spanning.ContentSHA256, 64)
	// The same quotation, wholly in the body, is placed identically.
	body := placeAt(t, source, "first line\nsecond")
	require.Equal(t, body.AnchorID, spanning.AnchorID)
	require.Equal(t, body.LineStart, spanning.LineStart)
	require.Equal(t, body.LineEnd, spanning.LineEnd)
}

func TestPlaceTextCitationInPagedRendition(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("../../document/testdata/anchors/golden-v1/paged-preamble.md")
	require.NoError(t, err)
	source := string(data)
	// A page before the first heading is cited by its page number.
	cover := placeAt(t, source, "Cover page")
	require.Equal(t, "page-1", cover.AnchorID)
	require.Equal(t, 1, cover.LineStart)
	// A heading section keeps its heading anchor, including a headingless page
	// that follows the heading.
	chapter := placeAt(t, source, "Continues the chapter")
	require.Equal(t, "chapter", chapter.AnchorID)
	// Text with no envelope (or no page navigation) falls back to the line.
	plain := placeAt(t, "no heading\nhere\n", "here")
	require.Equal(t, "line-2", plain.AnchorID)
	headingless, err := os.ReadFile("../../document/testdata/anchors/golden-v1/paged-headingless.md")
	require.NoError(t, err)
	for quote, anchor := range map[string]string{"Second page": "page-2", "Third page": "page-3", "First page": "page-1"} {
		require.Equal(t, anchor, placeAt(t, string(headingless), quote).AnchorID, quote)
	}
}

// A fallback anchor labels where a quotation sits before the first heading. It
// names no section, so reading it back fails closed instead of guessing.
func TestFallbackAnchorIsAPlacementLabelNotASection(t *testing.T) {
	t.Parallel()
	source := "no heading\nhere\n"
	placed := placeAt(t, source, "here")
	require.Equal(t, "line-2", placed.AnchorID)
	_, _, err := sectionIndex(t, source).find(document.TextSectionRequest{AnchorID: placed.AnchorID})
	require.ErrorIs(t, err, document.ErrTextSectionMissing)
}

func TestPlaceTextCitationAcrossTwoHeadingsIsNotFallbackPlaced(t *testing.T) {
	t.Parallel()
	placed := placeAt(t, "# A\none\n# B\ntwo\n", "one\n# B\ntwo")
	require.Empty(t, placed.AnchorID, "a quotation that spans two headings is not a headingless one")
	require.Len(t, placed.ContentSHA256, 64)
}
