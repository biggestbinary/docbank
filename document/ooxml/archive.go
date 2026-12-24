package ooxml

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"path"
	"slices"
	"strings"

	"go.kenn.io/docbank/document/internal/formatdetect"
)

const (
	// maxPartBytes bounds one decompressed XML part; maxWorkBytes bounds every
	// part one rendering reads. Detection has already bounded the package.
	maxPartBytes = int64(64 << 20)
	maxWorkBytes = int64(256 << 20)
	maxXMLDepth  = 256

	relationshipsNS = "http://schemas.openxmlformats.org/package/2006/relationships"
	documentRelNS   = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
)

// strictNamespaces maps the ISO strict namespaces to the transitional ones the
// readers match, so one reader serves both. Unrelated namespaces stay as they
// are and fail the match.
var strictNamespaces = map[string]string{
	"http://purl.oclc.org/ooxml/wordprocessingml/main":        "http://schemas.openxmlformats.org/wordprocessingml/2006/main",
	"http://purl.oclc.org/ooxml/spreadsheetml/main":           "http://schemas.openxmlformats.org/spreadsheetml/2006/main",
	"http://purl.oclc.org/ooxml/presentationml/main":          "http://schemas.openxmlformats.org/presentationml/2006/main",
	"http://purl.oclc.org/ooxml/drawingml/main":               "http://schemas.openxmlformats.org/drawingml/2006/main",
	"http://purl.oclc.org/ooxml/officeDocument/relationships": documentRelNS,
}

func transitional(space string) string {
	if mapped, ok := strictNamespaces[space]; ok {
		return mapped
	}
	return space
}

// strictRelationshipPrefix starts every strict relationship type.
const strictRelationshipPrefix = "http://purl.oclc.org/ooxml/officeDocument/relationships/"

var (
	// errMalformed marks a package this reader cannot read as Office text.
	errMalformed = errors.New("OOXML package is malformed or unsupported")
	// errLimit marks a package that is valid but exceeds a work or output bound.
	errLimit = errors.New("OOXML package exceeds its bounds")
)

// archive reads parts of one verified package within a shared work budget.
type archive struct {
	ctx   context.Context
	files map[string]*zip.File
	read  int64
}

func newArchive(ctx context.Context, files []*zip.File) *archive {
	named := make(map[string]*zip.File, len(files))
	for _, file := range files {
		named[file.Name] = file
	}
	return &archive{ctx: ctx, files: named}
}

// part returns one decompressed part or fails closed.
func (a *archive) part(name string) ([]byte, error) {
	file := a.files[name]
	if file == nil {
		return nil, errMalformed
	}
	size := int64(min(file.UncompressedSize64, uint64(maxWorkBytes+1)))
	if size > maxPartBytes || size > maxWorkBytes-a.read {
		return nil, errLimit
	}
	data, err := formatdetect.ReadZIPEntryContext(a.ctx, file, maxPartBytes)
	if err != nil {
		if ctxErr := a.ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, errMalformed
	}
	a.read += int64(len(data))
	return data, nil
}

// walkXML feeds every token to visit. It rejects document type declarations,
// which carry the only entity definitions XML allows, and bounds nesting. The
// character data handed to visit is copied by the caller if it keeps it.
func walkXML(ctx context.Context, data []byte, root xml.Name, visit func(xml.Token) error) error {
	decoder := xml.NewDecoder(bytes.NewReader(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})))
	depth, seenRoot := 0, false
	for count := 0; ; count++ {
		if count%1024 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return errMalformed
		}
		switch typed := token.(type) {
		case xml.Directive:
			return errMalformed
		case xml.StartElement:
			typed = canonicalStart(typed)
			token = typed
			if depth == 0 {
				if seenRoot || typed.Name != root {
					return errMalformed
				}
				seenRoot = true
			}
			if depth++; depth > maxXMLDepth {
				return errLimit
			}
		case xml.EndElement:
			typed.Name.Space = transitional(typed.Name.Space)
			token = typed
			depth--
		}
		if err := visit(token); err != nil {
			return err
		}
	}
	if !seenRoot {
		return errMalformed
	}
	return nil
}

// canonicalStart rewrites strict namespaces on an element and its attributes.
func canonicalStart(start xml.StartElement) xml.StartElement {
	start.Name.Space = transitional(start.Name.Space)
	start.Attr = slices.Clone(start.Attr)
	for index := range start.Attr {
		start.Attr[index].Name.Space = transitional(start.Attr[index].Name.Space)
	}
	return start
}

type relationship struct{ typ, target string }

// relationships reads the relationships of one part, keyed by ID.
func (a *archive) relationships(partName string) (map[string]relationship, error) {
	data, err := a.part(path.Join(path.Dir(partName), "_rels", path.Base(partName)+".rels"))
	if err != nil {
		return nil, err
	}
	result := make(map[string]relationship)
	external := make(map[string]bool)
	err = walkXML(a.ctx, data, xml.Name{Space: relationshipsNS, Local: "Relationships"}, func(token xml.Token) error {
		start, ok := token.(xml.StartElement)
		if !ok || start.Name != (xml.Name{Space: relationshipsNS, Local: "Relationship"}) {
			return nil
		}
		var id string
		var rel relationship
		var isExternal bool
		for _, attr := range start.Attr {
			switch attr.Name.Local {
			case "Id":
				id = attr.Value
			case "Type":
				rel.typ = attr.Value
			case "Target":
				rel.target = attr.Value
			case "TargetMode":
				isExternal = strings.EqualFold(attr.Value, "External")
			}
		}
		if _, duplicate := result[id]; id == "" || duplicate {
			return errMalformed
		}
		result[id], external[id] = rel, isExternal
		return nil
	})
	if err != nil {
		return nil, err
	}
	for id := range external {
		if external[id] {
			// Only the relationships a part actually uses matter, so an
			// external hyperlink is kept as an unusable entry.
			result[id] = relationship{typ: result[id].typ}
		}
	}
	return result, nil
}

// hyperlinkTargets checks every relationships part in the package and returns
// how many external hyperlink targets it holds. The reader never opens, fetches
// or prints one, so a hyperlink is only counted. Any other external
// relationship (a remote image, a linked object, a template, a data connection,
// a frame) means the package reaches outside itself and is refused, whichever
// part owns it and whether or not a part uses it.
func (a *archive) hyperlinkTargets() (int, error) {
	names := make([]string, 0, 8)
	for name := range a.files {
		if strings.HasSuffix(strings.ToLower(name), ".rels") {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	dropped := 0
	for _, name := range names {
		data, err := a.part(name)
		if err != nil {
			return 0, err
		}
		seen := make(map[string]bool)
		err = walkXML(a.ctx, data, xml.Name{Space: relationshipsNS, Local: "Relationships"}, func(token xml.Token) error {
			start, ok := token.(xml.StartElement)
			if !ok || start.Name != (xml.Name{Space: relationshipsNS, Local: "Relationship"}) {
				return nil
			}
			var id string
			var rel relationship
			external, attrs := false, make(map[string]bool, len(start.Attr))
			for _, attr := range start.Attr {
				if attrs[attr.Name.Local] {
					return errMalformed
				}
				attrs[attr.Name.Local] = true
				switch attr.Name.Local {
				case "Id":
					id = attr.Value
				case "Type":
					rel.typ = attr.Value
				case "Target":
					rel.target = attr.Value
				case "TargetMode":
					external = strings.EqualFold(attr.Value, "External")
				}
			}
			if id == "" || seen[id] || rel.typ == "" {
				return errMalformed
			}
			seen[id] = true
			if !external {
				return nil
			}
			if rel.target == "" || !hasType(rel, "hyperlink") {
				return errMalformed
			}
			dropped++
			return nil
		})
		if err != nil {
			return 0, err
		}
	}
	return dropped, nil
}

// target resolves a relationship from the part that owns it to a package part
// name. It refuses external and package-escaping targets.
func target(owner string, rel relationship) (string, error) {
	if rel.target == "" || strings.ContainsAny(rel.target, "\\:?#") {
		return "", errMalformed
	}
	var resolved string
	if rooted, ok := strings.CutPrefix(rel.target, "/"); ok {
		resolved = path.Clean(rooted)
	} else {
		resolved = path.Join(path.Dir(owner), rel.target)
	}
	if resolved == "." || resolved == ".." || strings.HasPrefix(resolved, "../") || strings.HasPrefix(resolved, "/") {
		return "", errMalformed
	}
	return resolved, nil
}

func hasType(rel relationship, kind string) bool {
	return rel.typ == documentRelNS+"/"+kind || rel.typ == strictRelationshipPrefix+kind
}
