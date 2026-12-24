package localtext

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/internal/providerutil"
	"go.kenn.io/docbank/document/media/mediatest"
	"go.kenn.io/docbank/document/renderpdf"
	"go.kenn.io/docbank/internal/canonical"
)

// officeStub stands in for the sandboxed converter, which needs LibreOffice.
type officeStub struct{ descriptor document.RenditionDescriptor }

func (s officeStub) Descriptor() document.RenditionDescriptor { return s.descriptor }

func (s officeStub) Render(_ context.Context, upload document.AuthorizedUpload, authorization document.RenditionAuthorization) (document.RenditionResult, error) {
	metadata := upload.Metadata()
	evidence := providerutil.DegradedEvidence(metadata.MediaFamily, "stub office cedar text", "converted")
	receipt, err := providerutil.NewReceipt(providerutil.Provider("stub"), providerutil.Receipt{
		Descriptor: s.descriptor, Authorization: authorization, SourceSHA256: metadata.SHA256,
		OperationID: "stub-office", StartedAt: time.Now().UTC(), CompletedAt: time.Now().UTC(),
		Warnings: []string{document.RenditionWarningConvertedFormat},
		Usage:    document.RenditionUsage{Requests: 1, InputBytes: metadata.ByteLength, OutputBytes: 22, Units: 1},
	})
	return document.RenditionResult{Evidence: evidence, Receipt: receipt}, err
}

func newOfficeStub(t *testing.T) officeStub {
	t.Helper()
	descriptor, err := renderpdf.ProviderDescriptor(DefaultOfficeProfile())
	require.NoError(t, err)
	return officeStub{descriptor: descriptor}
}

func renderBytes(t *testing.T, p *Provider, data []byte, name, family, mediaType string) (document.RenditionResult, error) {
	t.Helper()
	upload := mediatest.NewUpload(data, document.AuthorizedUploadMetadata{Filename: name, MediaFamily: family, MediaType: mediaType})
	authorization := mediatest.Authorization(p.Descriptor(), upload.Metadata())
	authorization.DiscloseFilename = true
	authorization.MaxArtifacts, authorization.MaxArtifactBytes = 0, 0
	return document.RenderRendition(t.Context(), p, upload, authorization)
}

func simpleEPUB(t *testing.T) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for name, body := range map[string]string{
		"mimetype":               "application/epub+zip",
		"META-INF/container.xml": `<container xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="OPS/book.opf"/></rootfiles></container>`,
		"OPS/book.opf":           `<package xmlns="http://www.idpf.org/2007/opf"><manifest><item id="a" href="a.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="a"/></spine></package>`,
		"OPS/a.xhtml":            `<html xmlns="http://www.w3.org/1999/xhtml"><body><p>synthetic epub marble</p></body></html>`,
	} {
		file, err := writer.Create(name)
		require.NoError(t, err)
		_, err = file.Write([]byte(body))
		require.NoError(t, err)
	}
	require.NoError(t, writer.Close())
	return buffer.Bytes()
}

const (
	docxMediaType = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	xlsxMediaType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	pptxMediaType = "application/vnd.openxmlformats-officedocument.presentationml.presentation"
)

// syntheticOOXML builds the smallest package of one Office format that holds text.
func syntheticOOXML(t *testing.T, mainPart, mainType, mainXML string, extra ...[2]string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	parts := append([][2]string{
		{"[Content_Types].xml", `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Override PartName="/` + mainPart + `" ContentType="` + mainType + `"/></Types>`},
		{mainPart, mainXML},
	}, extra...)
	for _, part := range parts {
		file, err := writer.Create(part[0])
		require.NoError(t, err)
		_, err = file.Write([]byte(part[1]))
		require.NoError(t, err)
	}
	require.NoError(t, writer.Close())
	return buffer.Bytes()
}

func syntheticDOCX(t *testing.T) []byte {
	t.Helper()
	return syntheticOOXML(t, "word/document.xml", "application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml",
		`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>synthetic docx basalt</w:t></w:r></w:p></w:body></w:document>`)
}

func syntheticXLSX(t *testing.T) []byte {
	t.Helper()
	const rels = `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/></Relationships>`
	return syntheticOOXML(t, "xl/workbook.xml", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml",
		`<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="Ledger" sheetId="1" r:id="rId1"/></sheets></workbook>`,
		[2]string{"xl/_rels/workbook.xml.rels", rels},
		[2]string{"xl/worksheets/sheet1.xml", `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData><row><c t="inlineStr"><is><t>synthetic xlsx granite</t></is></c></row></sheetData></worksheet>`})
}

func syntheticPPTX(t *testing.T) []byte {
	t.Helper()
	const rels = `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/slide" Target="slides/slide1.xml"/></Relationships>`
	return syntheticOOXML(t, "ppt/presentation.xml", "application/vnd.openxmlformats-officedocument.presentationml.presentation.main+xml",
		`<p:presentation xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><p:sldIdLst><p:sldId id="256" r:id="rId1"/></p:sldIdLst></p:presentation>`,
		[2]string{"ppt/_rels/presentation.xml.rels", rels},
		[2]string{"ppt/slides/slide1.xml", `<p:sld xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><p:cSld><p:spTree><p:sp><p:txBody><a:p><a:r><a:t>synthetic pptx marble</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:sld>`})
}

const syntheticMHTML = "MIME-Version: 1.0\r\nContent-Type: multipart/related; boundary=B1\r\n\r\n" +
	"--B1\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<html><body><p>synthetic archive lantern</p></body></html>\r\n--B1--\r\n"

const syntheticEML = "From: Ada <ada@example.test>\r\nTo: Grace <grace@example.test>\r\nSubject: Synthetic =?UTF-8?Q?caf=C3=A9?= notes\r\n" +
	"Date: Tue, 2 Jan 2024 03:04:05 -0700\r\nMIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=OUT\r\n\r\n" +
	"--OUT\r\nContent-Type: multipart/alternative; boundary=ALT\r\n\r\n" +
	"--ALT\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nplain fallback body\r\n" +
	"--ALT\r\nContent-Type: text/html; charset=utf-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n<p>html body <b>quartz</b> reading</p>\r\n--ALT--\r\n" +
	"--OUT\r\nContent-Type: text/plain\r\nContent-Disposition: attachment; filename=\"skipped.txt\"\r\n\r\nattachment secret\r\n--OUT--\r\n"

func TestProviderRoutesEveryFormatToItsReader(t *testing.T) {
	t.Parallel()
	p, err := New(Profile{Office: newOfficeStub(t)})
	require.NoError(t, err)
	cases := []struct {
		name, file, family, mediaType string
		data                          []byte
		want                          string
		warnings                      []string
	}{
		{"markdown", "note.md", "text", "text/markdown", []byte("# Title\n\nsynthetic needle"), "synthetic needle", []string{"degraded_provenance"}},
		{"eml", "mail.eml", "mail", "message/rfc822", []byte(syntheticEML), "quartz", nil},
		{"mhtml", "page.mhtml", "text", document.MHTMLMediaType, []byte(syntheticMHTML), "archive lantern", nil},
		{"epub", "book.epub", "ebook", "application/epub+zip", nil, "epub marble", nil},
		{"pdf", "doc.pdf", "pdf", "application/pdf", mediatest.PDFTextPages([]string{"synthetic pdf cobalt"}, false), "pdf cobalt", nil},
		{"docx", "doc.docx", "word", docxMediaType, nil, "docx basalt", []string{"degraded_provenance"}},
		{"xlsx", "sheet.xlsx", "spreadsheet", xlsxMediaType, nil, "xlsx granite", nil},
		{"pptx", "deck.pptx", "presentation", pptxMediaType, nil, "pptx marble", nil},
		{"office", "doc.doc", "word", "application/msword", []byte("stub"), "office cedar", []string{"converted_format"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			data := tc.data
			switch tc.name {
			case "epub":
				data = simpleEPUB(t)
			case "docx":
				data = syntheticDOCX(t)
			case "xlsx":
				data = syntheticXLSX(t)
			case "pptx":
				data = syntheticPPTX(t)
			}
			result, err := renderBytes(t, p, data, tc.file, tc.family, tc.mediaType)
			require.NoError(t, err)
			require.NotEmpty(t, result.Evidence.Units)
			var joinedText strings.Builder
			for _, unit := range result.Evidence.Units {
				joinedText.WriteString(unit.Text)
			}
			joined := joinedText.String()
			assert.Contains(t, joined, tc.want)
			assert.Equal(t, ProviderID, result.Receipt.ProviderID)
			assert.Equal(t, p.Descriptor().Fingerprint, result.Receipt.DescriptorFingerprint)
			assert.ElementsMatch(t, tc.warnings, result.Receipt.Warnings)
		})
	}
}

func TestEmailKeepsHeadersAndBestBodyAndDropsAttachments(t *testing.T) {
	t.Parallel()
	p, err := New(Profile{})
	require.NoError(t, err)
	result, err := renderBytes(t, p, []byte(syntheticEML), "mail.eml", "mail", "message/rfc822")
	require.NoError(t, err)
	require.Equal(t, document.EvidenceComplete, result.Evidence.Completeness)
	require.Equal(t, document.EvidenceUnitMessage, result.Evidence.UnitKind)
	text := result.Evidence.Units[0].Text
	assert.Contains(t, text, "Subject\\: Synthetic café notes")
	assert.Contains(t, text, "html body")
	assert.Contains(t, text, "quartz")
	assert.NotContains(t, text, "plain fallback", "the richer alternative wins")
	assert.NotContains(t, text, "attachment secret")
}

func TestEmailRejectsMalformedAndEmptyMessages(t *testing.T) {
	t.Parallel()
	p, err := New(Profile{})
	require.NoError(t, err)
	for name, data := range map[string]string{
		"no body":   "From: a@example.test\r\nDate: Tue, 2 Jan 2024 03:04:05 -0700\r\n\r\n",
		"no header": "not a message at all",
		"only attachment": "From: a@example.test\r\nContent-Type: multipart/mixed; boundary=X\r\n\r\n" +
			"--X\r\nContent-Type: text/plain\r\nContent-Disposition: attachment\r\n\r\nx\r\n--X--\r\n",
	} {
		t.Run(name, func(t *testing.T) {
			result, err := renderBytes(t, p, []byte(data), "mail.eml", "mail", "message/rfc822")
			require.Error(t, err)
			classified, ok := errAsProvider(err)
			require.True(t, ok, "%v", err)
			assert.Equal(t, document.RenditionErrorUnsupportedInput, classified.Code())
			assert.Equal(t, document.RenditionResult{}, result)
		})
	}
}

func TestEmailBoundsNestingAndSize(t *testing.T) {
	t.Parallel()
	p, err := New(Profile{})
	require.NoError(t, err)
	var nested strings.Builder
	nested.WriteString("From: a@example.test\r\nContent-Type: multipart/mixed; boundary=B0\r\n\r\n")
	for i := range 20 {
		nested.WriteString("--B" + string(rune('0'+i%10)) + "\r\nContent-Type: multipart/mixed; boundary=B" + string(rune('0'+(i+1)%10)) + "\r\n\r\n")
	}
	deep := nested.String()
	_, err = renderBytes(t, p, []byte(deep), "deep.eml", "mail", "message/rfc822")
	require.Error(t, err)

	large := "From: a@example.test\r\nDate: Tue, 2 Jan 2024 03:04:05 -0700\r\n\r\n" + strings.Repeat("word ", 400_000)
	upload := mediatest.NewUpload([]byte(large), document.AuthorizedUploadMetadata{Filename: "big.eml", MediaFamily: "mail", MediaType: "message/rfc822"})
	authorization := mediatest.Authorization(p.Descriptor(), upload.Metadata())
	authorization.MaxTotalResultBytes = 1 << 10
	_, err = document.RenderRendition(t.Context(), p, upload, authorization)
	require.Error(t, err)
}

func TestDescriptorIsStableAndCoversEveryReader(t *testing.T) {
	t.Parallel()
	plain, err := Descriptor(Profile{})
	require.NoError(t, err)
	again, err := Descriptor(Profile{})
	require.NoError(t, err)
	assert.Equal(t, plain, again)
	declared, err := Descriptor(Profile{OfficeEnabled: true})
	require.NoError(t, err)
	assert.NotEqual(t, plain.Fingerprint, declared.Fingerprint, "attaching Office changes the identity")
	attached, err := New(Profile{Office: newOfficeStub(t)})
	require.NoError(t, err)
	assert.Equal(t, declared, attached.Descriptor(), "the declared and attached identities match")
	for _, want := range []document.RenditionFormatCapability{
		{MediaFamily: "text", MediaType: "text/plain", InputKind: document.RenditionInputOriginalFile},
		{MediaFamily: "mail", MediaType: "message/rfc822", InputKind: document.RenditionInputOriginalFile},
		{MediaFamily: "text", MediaType: document.MHTMLMediaType, InputKind: document.RenditionInputOriginalFile},
		{MediaFamily: "ebook", MediaType: "application/epub+zip", InputKind: document.RenditionInputOriginalFile},
		{MediaFamily: "pdf", MediaType: "application/pdf", InputKind: document.RenditionInputOriginalFile},
		{MediaFamily: "word", MediaType: docxMediaType, InputKind: document.RenditionInputOriginalFile},
		{MediaFamily: "spreadsheet", MediaType: xlsxMediaType, InputKind: document.RenditionInputOriginalFile},
		{MediaFamily: "presentation", MediaType: pptxMediaType, InputKind: document.RenditionInputOriginalFile},
	} {
		assert.True(t, plain.Supports(want), "%+v", want)
	}
	assert.False(t, plain.Supports(document.RenditionFormatCapability{MediaFamily: "word", MediaType: "application/msword", InputKind: document.RenditionInputOriginalFile}))
	assert.True(t, declared.Supports(document.RenditionFormatCapability{MediaFamily: "word", MediaType: "application/msword", InputKind: document.RenditionInputOriginalFile}))
	assert.Equal(t, document.RenditionTrustLocalProcess, plain.TrustBoundary)
}

func TestUnattachedOfficeFailsRetryablyAndUnknownFormatsAreRefused(t *testing.T) {
	t.Parallel()
	declared, err := New(Profile{OfficeEnabled: true})
	require.NoError(t, err)
	_, err = renderBytes(t, declared, []byte("stub"), "a.doc", "word", "application/msword")
	require.Error(t, err)
	assert.True(t, document.IsRenditionProviderErrorRetryable(err), "an unqualified renderer retries")

	plain, err := New(Profile{})
	require.NoError(t, err)
	_, err = renderBytes(t, plain, []byte("x"), "a.doc", "word", "application/msword")
	require.Error(t, err, "the descriptor does not admit the format at all")
}

func TestOfficeReaderMustUseTheExpectedLimits(t *testing.T) {
	t.Parallel()
	other, err := renderpdf.ProviderDescriptor(renderpdf.ProviderProfile{MaxDocumentBytes: 1 << 20, MaxPages: 10})
	require.NoError(t, err)
	_, err = New(Profile{Office: officeStub{descriptor: other}})
	require.Error(t, err)
}

func errAsProvider(err error) (*document.RenditionProviderError, bool) {
	classified, ok := errors.AsType[*document.RenditionProviderError](err)
	return classified, ok
}

// TestProviderRoutesEveryFormatToItsReader renders each format. This test
// pins the descriptors that run, so a limit change cannot slip past the
// qualification manifest that format-coverage/v1 reads.
func TestQualifiedDescriptorsAreInTheManifest(t *testing.T) {
	t.Parallel()
	for _, profile := range []Profile{{}, {OfficeEnabled: true}} {
		descriptor, err := Descriptor(profile)
		require.NoError(t, err)
		for _, catalogID := range []string{"docx", "eml", "epub", "mhtml", "pdf", "pptx", "xlsx"} {
			_, qualified := canonical.LookupFormatQualification(canonical.FormatQualificationQuery{
				CatalogID: catalogID, Capability: canonical.FormatCapabilityText,
				Evidence: "TestProviderRoutesEveryFormatToItsReader", DescriptorFingerprint: descriptor.Fingerprint,
				InputKind: canonical.FormatInputOriginalFile,
			})
			assert.True(t, qualified, "%s with %s is absent from the qualification manifest", catalogID, descriptor.Fingerprint)
		}
	}
}

func TestEmailRendersTheRelatedRootAndSkipsUndecodableAlternatives(t *testing.T) {
	t.Parallel()
	p, err := New(Profile{})
	require.NoError(t, err)
	related := "From: a@example.test\r\nDate: Tue, 2 Jan 2024 03:04:05 -0700\r\nContent-Type: multipart/related; boundary=R; start=\"<root>\"\r\n\r\n" +
		"--R\r\nContent-Type: text/plain\r\nContent-ID: <res>\r\n\r\nresource prose\r\n" +
		"--R\r\nContent-Type: text/html\r\nContent-ID: <root>\r\n\r\n<p>root jasper body</p>\r\n--R--\r\n"
	result, err := renderBytes(t, p, []byte(related), "r.eml", "mail", "message/rfc822")
	require.NoError(t, err)
	text := result.Evidence.Units[0].Text
	assert.Contains(t, text, "jasper")
	assert.NotContains(t, text, "resource prose")

	alternative := "From: a@example.test\r\nDate: Tue, 2 Jan 2024 03:04:05 -0700\r\nContent-Type: multipart/alternative; boundary=A\r\n\r\n" +
		"--A\r\nContent-Type: text/plain; charset=x-no-such-charset\r\n\r\nplain fallback\r\n" +
		"--A\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<p>html onyx body</p>\r\n--A--\r\n"
	result, err = renderBytes(t, p, []byte(alternative), "a.eml", "mail", "message/rfc822")
	require.NoError(t, err)
	assert.Contains(t, result.Evidence.Units[0].Text, "onyx")
	reversed := strings.NewReplacer("x-no-such-charset", "utf-8", "plain fallback", "plain ruby body", "html onyx body", "html onyx body", "text/html; charset=utf-8", "text/html; charset=x-no-such-charset").Replace(alternative)
	result, err = renderBytes(t, p, []byte(reversed), "b.eml", "mail", "message/rfc822")
	require.NoError(t, err)
	assert.Contains(t, result.Evidence.Units[0].Text, "ruby", "falls back when the preferred alternative cannot decode")
}

func TestEarlierOfficeIdentitiesStayDistinct(t *testing.T) {
	t.Parallel()
	for _, office := range []bool{false, true} {
		current, err := Descriptor(Profile{OfficeEnabled: office})
		require.NoError(t, err)
		nativeFirst, err := Descriptor(Profile{OfficeEnabled: office, Earlier: BeforeHyperlinkDrop})
		require.NoError(t, err)
		converter, err := Descriptor(Profile{OfficeEnabled: office, Earlier: BeforeNativeOffice})
		require.NoError(t, err)
		assert.NotEqual(t, current.Fingerprint, nativeFirst.Fingerprint, "reading hyperlinks changes the identity")
		assert.NotEqual(t, nativeFirst.Fingerprint, converter.Fingerprint)
		assert.NotEqual(t, current.Fingerprint, converter.Fingerprint)
	}
}
