//go:build docbank_eval && !mhtml_eval_before

package mhtmleval

// TestCharsetEval compares what preflight inspection and the renderer decide
// for the same web archive whose HTML part declares, hides or garbles its
// character set. Inspection and rendering must agree: a file that inspection
// admits must render, and a file that cannot render must not be admitted.
//
//	EVAL_LABEL=after EVAL_OUT=after.json go test -tags "fts5 docbank_eval" -run TestCharsetEval ./scripts/fork-evals/mhtml
//
// Run it on the base commit and on the branch, then compare with evalcompare.
// It uses only APIs that exist on the base commit. Every input is synthetic.

import (
	"bytes"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/stretchr/testify/require"

	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/media"
	"go.kenn.io/docbank/document/media/mediatest"
	"go.kenn.io/docbank/document/mhtml"
	"go.kenn.io/docbank/scripts/fork-evals/internal/evalkit"
)

type charsetCase struct {
	name string
	// parts are the raw MIME parts, in archive order.
	parts []string
}

func utf16Bytes(text string) []byte {
	var out bytes.Buffer
	for _, unit := range utf16.Encode([]rune(text)) {
		out.WriteByte(byte(unit))
		out.WriteByte(byte(unit >> 8))
	}
	return out.Bytes()
}

func utf16LE(text string) string { return base64.StdEncoding.EncodeToString(utf16Bytes(text)) }

func charsetCases() []charsetCase {
	const page = "<html><body><p>zorvik paragraph text.</p></body></html>"
	return []charsetCase{
		{"utf8-declared", []string{"Content-Type: text/html; charset=utf-8\r\n\r\n" + page}},
		{"latin1-declared", []string{"Content-Type: text/html; charset=iso-8859-1\r\n\r\n<p>caf\xe9 plenth text</p>"}},
		{"utf8-undeclared", []string{"Content-Type: text/html\r\n\r\n" + page}},
		{"utf16-declared", []string{"Content-Type: text/html; charset=utf-16le\r\nContent-Transfer-Encoding: base64\r\n\r\n" + utf16LE(page)}},
		{"meta-charset-only", []string{"Content-Type: text/html\r\nContent-Transfer-Encoding: 8bit\r\n\r\n<html><head><meta charset=\"iso-8859-1\"></head><body><p>caf\xe9 quomar</p></body></html>"}},
		{"unknown-charset", []string{"Content-Type: text/html; charset=x-synthetic-unknown\r\n\r\n" + page}},
		{"invalid-utf8-empty-charset", []string{"Content-Type: text/html\r\nContent-Transfer-Encoding: 8bit\r\n\r\n<p>drevil \xc3\x28 text</p>"}},
		{"utf8-bom-declared", []string{"Content-Type: text/html; charset=utf-8\r\nContent-Transfer-Encoding: base64\r\n\r\n" +
			base64.StdEncoding.EncodeToString([]byte("\xef\xbb\xbf"+page))}},
		{"utf16-bom-undeclared", []string{"Content-Type: text/html\r\nContent-Transfer-Encoding: base64\r\n\r\n" +
			base64.StdEncoding.EncodeToString(append([]byte{0xff, 0xfe}, utf16Bytes(page)...))}},
		{"utf8-label-invalid-bytes", []string{"Content-Type: text/html; charset=utf-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\n<p>tulgex \xff text</p>"}},
		{"replacement-label", []string{"Content-Type: text/html; charset=iso-2022-kr\r\n\r\n" + page}},
		{"odd-length-utf16", []string{"Content-Type: text/html; charset=utf-16le\r\nContent-Transfer-Encoding: base64\r\n\r\n" +
			base64.StdEncoding.EncodeToString(append(utf16Bytes(page), 'x'))}},
		{"nul-byte", []string{"Content-Type: text/html; charset=utf-8\r\nContent-Transfer-Encoding: base64\r\n\r\n" +
			base64.StdEncoding.EncodeToString([]byte("<p>sanbro\x00text</p>"))}},
		{"empty-html-part", []string{"Content-Type: text/html; charset=utf-8\r\n\r\n"}},
		{"non-html-first-part", []string{"Content-Type: text/plain; charset=utf-8\r\n\r\nplain note",
			"Content-Type: text/html; charset=utf-8\r\n\r\n" + page}},
	}
}

func charsetArchive(parts []string) []byte {
	var out strings.Builder
	out.WriteString("MIME-Version: 1.0\r\nContent-Type: multipart/related; type=\"text/html\"; boundary=\"B1\"\r\n\r\n")
	for _, part := range parts {
		out.WriteString("--B1\r\n" + part + "\r\n")
	}
	out.WriteString("--B1--\r\n")
	return []byte(out.String())
}

func TestCharsetEval(t *testing.T) {
	ctx := t.Context()
	result := evalkit.NewResult()
	group := result.Group("charset")
	for _, input := range charsetCases() {
		data := charsetArchive(input.parts)
		name := input.name + ".mhtml"
		record, err := media.InspectCapability(ctx, bytes.NewReader(data), evalkit.InspectionPolicy(name, "multipart/related", data))
		require.NoError(t, err, input.name)
		inspect := "eligible"
		if !record.Eligible {
			inspect = "refused:" + string(record.Reason)
		}

		provider, err := mhtml.New(mhtml.Profile{MaxDocumentBytes: 16 << 20, MaxUnits: 1000})
		require.NoError(t, err)
		upload := evalUpload{mediatest.NewUpload(data, document.AuthorizedUploadMetadata{
			Filename: name, MediaFamily: "text", MediaType: "multipart/related",
		})}
		render := "ok"
		if _, err := document.RenderRendition(ctx, provider, upload, mediatest.Authorization(provider.Descriptor(), upload.Metadata())); err != nil {
			render = "unclassified"
			if coded, ok := errors.AsType[*document.RenditionProviderError](err); ok {
				render = "refused:" + string(coded.Code())
			}
		}

		agree := record.Eligible == (render == "ok")
		group["cases"]++
		group["disagreements"] += 0 // keep the measure in both runs, even at zero
		if !agree {
			group["disagreements"]++
		}
		result.AddSample(input.name, map[string]string{
			"inspect": inspect, "inspect_characters": strconv.FormatInt(record.Measurements.Characters, 10),
			"render": render, "agree": strconv.FormatBool(agree),
		})
	}
	result.Report(t)
}
