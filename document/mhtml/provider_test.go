package mhtml

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/media/mediatest"
	"go.kenn.io/docbank/internal/canonical"
)

// qualifiedProfile is the profile whose descriptor the qualification manifest pins.
var qualifiedProfile = Profile{MaxDocumentBytes: 16 << 20, MaxUnits: 1000}

type testUpload struct {
	*mediatest.Upload

	closes int
}

func (upload *testUpload) Close() error { upload.closes++; return nil }

func newUpload(data []byte, filename string) *testUpload {
	return &testUpload{Upload: mediatest.NewUpload(data, document.AuthorizedUploadMetadata{
		Filename: filename, MediaFamily: "text", MediaType: document.MHTMLMediaType,
	})}
}

func render(t *testing.T, profile Profile, data []byte, filename string) (document.RenditionResult, error) {
	t.Helper()
	p, err := New(profile)
	require.NoError(t, err)
	upload := newUpload(data, filename)
	authorization := mediatest.Authorization(p.Descriptor(), upload.Metadata())
	authorization.DiscloseFilename = filename != ""
	result, err := document.RenderRendition(t.Context(), p, upload, authorization)
	require.Equal(t, 1, upload.closes)
	return result, err
}

func requireClass(t *testing.T, result document.RenditionResult, err error, code document.RenditionErrorCode) {
	t.Helper()
	require.Error(t, err)
	classified, ok := errors.AsType[*document.RenditionProviderError](err)
	require.True(t, ok, "%v", err)
	require.Equal(t, code, classified.Code())
	require.Equal(t, document.RenditionResult{}, result)
}

const confluenceStyleArchive = "Date: Mon, 01 Jan 2024 00:00:00 +0000\r\nSubject: Synthetic export\r\nMIME-Version: 1.0\r\n" +
	"Content-Type: multipart/related; type=\"text/html\";\r\n\tboundary=\"----=_Part_7_1\"\r\n\r\n" +
	"------=_Part_7_1\r\nContent-Type: text/html; charset=utf-8\r\nContent-Transfer-Encoding: quoted-printable\r\nContent-Location: https://example.test/page\r\n\r\n" +
	"<html><head><title>hidden title</title><style>p{background:url(http://example.test/bg.png)}</style><script>var hidden=1;</script></head>" +
	"<body><h1>Synthetic caf=C3=A9 notes</h1><p>Alpha needle paragraph.</p><img src=3D\"cid:logo@example.test\" alt=3D\"inline logo\">" +
	"<img src=3D\"https://example.test/tracker.gif\"><link rel=3D\"stylesheet\" href=3D\"https://example.test/site.css\">" +
	"<a href=3D\"https://example.test/nav\">navigate</a></body></html>\r\n" +
	"------=_Part_7_1\r\nContent-Type: image/png\r\nContent-Transfer-Encoding: base64\r\nContent-ID: <logo@example.test>\r\n\r\nUE5HREFUQQ==\r\n" +
	"------=_Part_7_1--\r\n"

func TestProviderExtractsSanitizedMarkdownWithoutFetching(t *testing.T) {
	result, err := render(t, qualifiedProfile, []byte(confluenceStyleArchive), "export.mht")
	require.NoError(t, err)
	require.Equal(t, document.EvidenceComplete, result.Evidence.Completeness)
	require.Equal(t, document.EvidenceUnitSection, result.Evidence.UnitKind)
	require.Equal(t, "text", result.Evidence.Family)
	require.Len(t, result.Evidence.Units, 1)
	text := result.Evidence.Units[0].Text
	for _, want := range []string{"Synthetic café notes", "Alpha needle paragraph", "inline logo", "navigate"} {
		assert.Contains(t, text, want)
	}
	for _, banned := range []string{"hidden title", "hidden=1", "bg.png", "tracker.gif", "site.css"} {
		assert.NotContains(t, text, banned)
	}
	assert.Equal(t, document.SourceEvidenceLocatorV1{Kind: document.EvidenceLocatorSection,
		IndexOrigin: document.EvidenceIndexOriginNone, Name: "part-0"}, result.Evidence.Units[0].Locator)
	assert.Equal(t, providerID, result.Receipt.ProviderID)
	assert.Equal(t, []string{"external_references_blocked"}, result.Receipt.Warnings)
	assert.Equal(t, int64(1), result.Receipt.Usage.Units)
	assert.Empty(t, result.ProviderMarkdown)
	descriptor := newProvider(t).Descriptor()
	assert.Equal(t, document.RenditionTrustLocalProcess, descriptor.TrustBoundary)
	_, qualified := canonical.LookupFormatQualification(canonical.FormatQualificationQuery{
		CatalogID: "mhtml", Capability: canonical.FormatCapabilityText,
		Evidence: "TestProviderExtractsSanitizedMarkdownWithoutFetching", DescriptorFingerprint: descriptor.Fingerprint,
		InputKind: canonical.FormatInputOriginalFile,
	})
	assert.True(t, qualified, "executed provider descriptor %s is absent from the qualification manifest", descriptor.Fingerprint)
}

func newProvider(t *testing.T) *Provider {
	t.Helper()
	p, err := New(qualifiedProfile)
	require.NoError(t, err)
	return p
}

func TestProviderWarnsWhenADocNameHeldAnArchive(t *testing.T) {
	result, err := render(t, qualifiedProfile, []byte(confluenceStyleArchive), "Export.DOC")
	require.NoError(t, err)
	assert.Equal(t, []string{"converted_format", "external_references_blocked"}, result.Receipt.Warnings)

	result, err = render(t, qualifiedProfile, []byte(confluenceStyleArchive), "")
	require.NoError(t, err)
	assert.Equal(t, []string{"external_references_blocked"}, result.Receipt.Warnings, "a withheld filename cannot be judged")
}

func TestProviderCountsNoBlockedReferencesForSelfContainedPages(t *testing.T) {
	data := "MIME-Version: 1.0\r\nContent-Type: multipart/related; boundary=B1\r\n\r\n--B1\r\nContent-Type: text/html\r\n\r\n<p>plain page</p>\r\n--B1--\r\n"
	result, err := render(t, qualifiedProfile, []byte(data), "page.mhtml")
	require.NoError(t, err)
	assert.Empty(t, result.Receipt.Warnings)
}

func TestProviderEmitsRootFirstThenOtherHTMLParts(t *testing.T) {
	data := "Content-Type: multipart/related; boundary=B1; start=\"<b@example.test>\"\r\n\r\n" +
		"--B1\r\nContent-Type: text/html\r\nContent-ID: <a@example.test>\r\n\r\n<p>appendix text</p>\r\n" +
		"--B1\r\nContent-Type: text/html\r\nContent-ID: <b@example.test>\r\n\r\n<p>root text</p>\r\n--B1--\r\n"
	result, err := render(t, qualifiedProfile, []byte(data), "page.mht")
	require.NoError(t, err)
	require.Len(t, result.Evidence.Units, 2)
	assert.Contains(t, result.Evidence.Units[0].Text, "root text")
	assert.Equal(t, "part-1", result.Evidence.Units[0].Locator.Name)
	assert.Contains(t, result.Evidence.Units[1].Text, "appendix text")
}

func TestProviderDecodesDeclaredCharsets(t *testing.T) {
	data := "Content-Type: multipart/related; boundary=B1\r\n\r\n--B1\r\nContent-Type: text/html; charset=iso-8859-1\r\n" +
		"Content-Transfer-Encoding: 8bit\r\n\r\n<p>caf\xe9 latin text</p>\r\n--B1--\r\n"
	result, err := render(t, qualifiedProfile, []byte(data), "page.mht")
	require.NoError(t, err)
	assert.Contains(t, result.Evidence.Units[0].Text, "café latin text")
}

func TestProviderRejectsMalformedAndOversizedArchives(t *testing.T) {
	for name, data := range map[string]string{
		"not an archive":   "plain text only\n",
		"no html part":     "Content-Type: multipart/related; boundary=B1\r\n\r\n--B1\r\nContent-Type: image/png\r\n\r\nx\r\n--B1--\r\n",
		"missing boundary": "Content-Type: multipart/related\r\n\r\n",
	} {
		t.Run(name, func(t *testing.T) {
			result, err := render(t, qualifiedProfile, []byte(data), "page.mht")
			requireClass(t, result, err, document.RenditionErrorUnsupportedInput)
		})
	}

	t.Run("too many parts", func(t *testing.T) {
		var parts strings.Builder
		parts.WriteString("Content-Type: multipart/related; boundary=B1\r\n\r\n--B1\r\nContent-Type: text/html\r\n\r\n<p>x</p>\r\n")
		//nolint:kennlint // benchtest: the part cap is the fixed shared limit (10000); one more part must trip it
		for i := range 10_001 {
			fmt.Fprintf(&parts, "--B1\r\nContent-Type: text/plain\r\nContent-ID: <p%d>\r\n\r\nx\r\n", i)
		}
		parts.WriteString("--B1--\r\n")
		result, err := render(t, Profile{MaxDocumentBytes: 16 << 20, MaxUnits: 10}, []byte(parts.String()), "page.mht")
		requireClass(t, result, err, document.RenditionErrorPolicyRejected)
	})
	t.Run("output over the unit limit", func(t *testing.T) {
		data := "Content-Type: multipart/related; boundary=B1\r\n\r\n--B1\r\nContent-Type: text/html\r\n\r\n<p>" + strings.Repeat("word ", 20_000) + "</p>\r\n--B1--\r\n"
		result, err := render(t, Profile{MaxDocumentBytes: 1 << 20, MaxUnits: 1}, []byte(data), "page.mht")
		requireClass(t, result, err, document.RenditionErrorPolicyRejected)
	})
	t.Run("source over the byte limit", func(t *testing.T) {
		result, err := render(t, Profile{MaxDocumentBytes: 50, MaxUnits: 10}, []byte(confluenceStyleArchive), "page.mht")
		requireClass(t, result, err, document.RenditionErrorPolicyRejected)
	})
}

func TestProviderProfileIdentityAndLimits(t *testing.T) {
	first, err := New(qualifiedProfile)
	require.NoError(t, err)
	again, err := New(qualifiedProfile)
	require.NoError(t, err)
	assert.Equal(t, first.Descriptor(), again.Descriptor())
	other, err := New(Profile{MaxDocumentBytes: qualifiedProfile.MaxDocumentBytes, MaxUnits: qualifiedProfile.MaxUnits + 1})
	require.NoError(t, err)
	assert.NotEqual(t, first.Descriptor().Fingerprint, other.Descriptor().Fingerprint)
	for _, profile := range []Profile{{}, {MaxDocumentBytes: 1}, {MaxUnits: 1}, {MaxDocumentBytes: 501 << 20, MaxUnits: 1}, {MaxDocumentBytes: 1, MaxUnits: 1_000_001}} {
		_, err := New(profile)
		require.Error(t, err, "%+v", profile)
	}
	var nilProvider *Provider
	assert.Equal(t, document.RenditionDescriptor{}, nilProvider.Descriptor())
}

func TestProviderStopsOnCancellation(t *testing.T) {
	p := newProvider(t)
	upload := newUpload([]byte(confluenceStyleArchive), "page.mht")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := p.Render(ctx, upload, mediatest.Authorization(p.Descriptor(), upload.Metadata()))
	classified, ok := errors.AsType[*document.RenditionProviderError](err)
	require.True(t, ok, "%v", err)
	assert.Equal(t, document.RenditionErrorCanceled, classified.Code())
}

func TestProviderRejectsAnArchiveWithAnUnreadableHTMLPage(t *testing.T) {
	page := "Content-Type: text/html\r\n\r\n<p>readable</p>"
	for name, bad := range map[string]string{
		"unknown character set": "Content-Type: text/html; charset=x-no-such-set\r\n\r\n<p>lost</p>",
		"unknown transfer":      "Content-Type: text/html\r\nContent-Transfer-Encoding: uuencode\r\n\r\n<p>lost</p>",
	} {
		t.Run(name, func(t *testing.T) {
			data := "Content-Type: multipart/related; boundary=B1\r\n\r\n--B1\r\n" + page + "\r\n--B1\r\n" + bad + "\r\n--B1--\r\n"
			result, err := render(t, qualifiedProfile, []byte(data), "page.mht")
			requireClass(t, result, err, document.RenditionErrorUnsupportedInput)
		})
	}
	// An unreadable attachment that is not HTML does not matter.
	data := "Content-Type: multipart/related; boundary=B1\r\n\r\n--B1\r\n" + page + "\r\n--B1\r\nContent-Type: image/png\r\nContent-Transfer-Encoding: uuencode\r\n\r\nlost\r\n--B1--\r\n"
	_, err := render(t, qualifiedProfile, []byte(data), "page.mht")
	require.NoError(t, err)
}

func TestProviderWarnsOnlyForExternalReferencesInCSSCode(t *testing.T) {
	archive := func(style string) []byte {
		return []byte("MIME-Version: 1.0\r\nContent-Type: multipart/related; boundary=B1\r\n\r\n--B1\r\nContent-Type: text/html\r\n\r\n" +
			"<html><head><style>" + style + "</style></head><body><p>plain page</p></body></html>\r\n--B1--\r\n")
	}
	tests := []struct {
		name  string
		style string
		want  []string
	}{
		{"url in a comment", "/* url(https://example.test/a.png) */p{margin:0}", nil},
		{"import in a comment", `/* @import "https://example.test/a.css"; */p{margin:0}`, nil},
		{"escaped function name", `p{background:u\72l(https://example.test/a.png)}`, []string{"external_references_blocked"}},
		{"real url", "p{background:url(https://example.test/a.png)}", []string{"external_references_blocked"}},
		{"real import", `@import "https://example.test/a.css";`, []string{"external_references_blocked"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			result, err := render(t, qualifiedProfile, archive(test.style), "page.mhtml")
			require.NoError(t, err)
			assert.Equal(t, test.want, result.Receipt.Warnings)
		})
	}
}

func TestProviderChecksEveryPageAgainstOneLocatorSet(t *testing.T) {
	data := "Content-Type: multipart/related; boundary=B1\r\n\r\n" +
		"--B1\r\nContent-Type: text/html\r\n\r\n<img src=\"https://example.test/archived.png\">\r\n" +
		"--B1\r\nContent-Type: text/html\r\n\r\n<img src=\"https://example.test/archived.png\"><img src=\"https://example.test/live.png\">\r\n" +
		"--B1\r\nContent-Type: image/png\r\nContent-Location: https://example.test/archived.png\r\n\r\nPNG\r\n--B1--\r\n"
	result, err := render(t, qualifiedProfile, []byte(data), "page.mht")
	require.NoError(t, err)
	assert.Len(t, result.Evidence.Units, 2)
	assert.Equal(t, []string{"external_references_blocked"}, result.Receipt.Warnings, "the second page names a live resource")
}

func TestProviderRefusesHTMLPartsItCannotDecodeToSafeUTF8(t *testing.T) {
	for name, part := range map[string]string{
		"unknown charset":     "Content-Type: text/html; charset=x-synthetic-unknown\r\n\r\n<p>text</p>",
		"invalid, no charset": "Content-Type: text/html\r\nContent-Transfer-Encoding: 8bit\r\n\r\n<p>\xc3\x28</p>",
		"meta charset only":   "Content-Type: text/html\r\nContent-Transfer-Encoding: 8bit\r\n\r\n<meta charset=\"iso-8859-1\"><p>caf\xe9</p>",
	} {
		t.Run(name, func(t *testing.T) {
			data := "Content-Type: multipart/related; boundary=B1\r\n\r\n--B1\r\n" + part + "\r\n--B1--\r\n"
			result, err := render(t, qualifiedProfile, []byte(data), "page.mht")
			requireClass(t, result, err, document.RenditionErrorUnsupportedInput)
		})
	}
}
