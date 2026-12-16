package document

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRenditionProvenanceWarningsKeepsOnlyConfidenceTokens(t *testing.T) {
	t.Parallel()
	got := RenditionProvenanceWarnings([]string{
		"external_references_blocked", RenditionWarningMachineOCR, RenditionWarningConvertedFormat,
		RenditionWarningMachineOCR, RenditionWarningPartialOCRFailure, "degraded_provenance",
	})
	assert.Equal(t, []string{"machine_ocr", "converted_format", "partial_ocr_failure"}, got)
	assert.Empty(t, RenditionProvenanceWarnings(nil))
}
