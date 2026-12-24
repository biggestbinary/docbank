package media_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.kenn.io/docbank/document/media"
)

func officePolicy(data []byte, filename, mediaType string, localOffice bool) media.InspectionPolicy {
	policy := inspectionPolicy(data, filename, mediaType)
	policy.LocalOffice = localOffice
	return policy
}

func officeFixture(t *testing.T, name string) []byte {
	t.Helper()
	// The fixtures are synthetic and shared with the renderpdf package tests.
	content, err := os.ReadFile(filepath.Join("..", "renderpdf", "testdata", "office", name))
	require.NoError(t, err)
	return content
}

// The same bytes stay unbounded for every provider but the sandboxed local
// Office converter, and become eligible only for it.
func TestInspectOfficeFormatsOnlyForLocalConverter(t *testing.T) {
	t.Parallel()
	cases := []struct{ file, mediaType, family string }{
		{"synthetic.doc", "application/msword", "word"},
		{"synthetic.xls", "application/vnd.ms-excel", "spreadsheet"},
		{"synthetic.ppt", "application/vnd.ms-powerpoint", "presentation"},
		{"synthetic.vsd", "application/vnd.visio", "drawing"},
		{"synthetic.rtf", "application/rtf", "word"},
		{"synthetic.odt", "application/vnd.oasis.opendocument.text", "word"},
		{"synthetic.odp", "application/vnd.oasis.opendocument.presentation", "presentation"},
		{"synthetic.vsdx", "application/vnd.ms-visio.drawing.main+xml", "drawing"},
		{"synthetic.docm", "application/vnd.ms-word.document.macroenabled.12", "word"},
		{"synthetic.docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", "word"},
	}
	for _, test := range cases {
		t.Run(test.file, func(t *testing.T) {
			t.Parallel()
			data := officeFixture(t, test.file)
			before, err := media.InspectCapability(t.Context(), bytes.NewReader(data),
				officePolicy(data, test.file, test.mediaType, false))
			require.NoError(t, err)
			assert.False(t, before.Eligible, "other providers must not admit %s", test.file)
			assert.Equal(t, media.CapabilityReasonUnboundedFamily, before.Reason)

			after, err := media.InspectCapability(t.Context(), bytes.NewReader(data),
				officePolicy(data, test.file, test.mediaType, true))
			require.NoError(t, err)
			require.True(t, after.Eligible, "%+v", after)
			assert.Equal(t, test.family, after.MediaFamily)
			assert.Equal(t, strings.TrimPrefix(filepath.Ext(test.file), "."), after.Format)
			assert.Equal(t, test.mediaType, after.MediaType)
			assert.NoError(t, media.ValidateCapabilityRecord(after))
		})
	}
}

func TestInspectLegacyOfficeRejectsBadHeader(t *testing.T) {
	t.Parallel()
	data := bytes.Repeat([]byte{'x'}, 1024)
	record, err := media.InspectCapability(t.Context(), bytes.NewReader(data),
		officePolicy(data, "report.doc", "application/msword", true))
	require.NoError(t, err)
	assert.False(t, record.Eligible)
	assert.Equal(t, media.CapabilityReasonMalformed, record.Reason)
}

func TestInspectRTFBoundsStructure(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		data   string
		reason media.CapabilityReason
	}{
		"eligible":            {`{\rtf1\ansi docbank synthetic \{escaped\} text}`, media.CapabilityReasonEligible},
		"missing header":      {`plain text, not rich text`, media.CapabilityReasonMalformed},
		"unclosed group":      {`{\rtf1 {\b open}`, media.CapabilityReasonMalformed},
		"extra close":         {`{\rtf1 text}}`, media.CapabilityReasonMalformed},
		"nul byte":            {"{\\rtf1 a\x00b}", media.CapabilityReasonMalformed},
		"too deep":            {`{\rtf1 ` + strings.Repeat("{", 1100) + strings.Repeat("}", 1100) + `}`, media.CapabilityReasonMalformed},
		"linked object":       {`{\rtf1{\object\objlink{\*\objclass x}}}`, media.CapabilityReasonExternalReference},
		"embedded object":     {`{\rtf1{\object\objemb{\*\objdata 00}}}`, media.CapabilityReasonNestedContainer},
		"escaped brace stays": {`{\rtf1 \}}`, media.CapabilityReasonEligible},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			data := []byte(test.data)
			record, err := media.InspectCapability(t.Context(), bytes.NewReader(data),
				officePolicy(data, "note.rtf", "application/rtf", true))
			require.NoError(t, err)
			assert.Equal(t, test.reason, record.Reason)
			assert.Equal(t, test.reason == media.CapabilityReasonEligible, record.Eligible)
		})
	}
}

func TestInspectOfficeContainerRejectsSourceOverBound(t *testing.T) {
	t.Parallel()
	data := officeFixture(t, "synthetic.doc")
	policy := officePolicy(data, "synthetic.doc", "application/msword", true)
	policy.MaxSourceBytes = int64(len(data)) - 1
	_, err := media.InspectCapability(t.Context(), bytes.NewReader(data), policy)
	require.Error(t, err)
}

func TestInspectDOCMRejectsNestedContainerAndExternalTarget(t *testing.T) {
	t.Parallel()
	const docmType = "application/vnd.ms-word.document.macroenabled.12"
	base := func(extra ...zipEntry) []byte {
		return zipBytes(t, append([]zipEntry{
			{name: "[Content_Types].xml", body: `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Override PartName="/word/document.xml" ContentType="application/vnd.ms-word.document.macroEnabled.main+xml"/></Types>`},
			{name: "word/document.xml", body: `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"/>`},
		}, extra...))
	}
	eligible := base()
	record, err := media.InspectCapability(t.Context(), bytes.NewReader(eligible), officePolicy(eligible, "a.docm", docmType, true))
	require.NoError(t, err)
	require.True(t, record.Eligible, "%+v", record)

	nested := base(zipEntry{name: "word/embeddings/inner.docx", body: "x"})
	record, err = media.InspectCapability(t.Context(), bytes.NewReader(nested), officePolicy(nested, "a.docm", docmType, true))
	require.NoError(t, err)
	assert.Equal(t, media.CapabilityReasonNestedContainer, record.Reason)

	external := base(zipEntry{name: "word/_rels/document.xml.rels", body: `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="r1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="http://127.0.0.1:9/x.png" TargetMode="External"/></Relationships>`})
	record, err = media.InspectCapability(t.Context(), bytes.NewReader(external), officePolicy(external, "a.docm", docmType, true))
	require.NoError(t, err)
	assert.Equal(t, media.CapabilityReasonExternalReference, record.Reason)
}
