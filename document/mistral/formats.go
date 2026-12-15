package mistral

import (
	"fmt"
	"slices"

	"go.kenn.io/docbank/document/internal/formatdetect"
)

const (
	mediaTypeJSON = "application/json"
	mediaTypePDF  = "application/pdf"
	formatIDPDF   = "pdf"
)

// CandidateFormat describes one locally detectable document format. A
// candidate does not authorize an upload.
type CandidateFormat = formatdetect.CandidateFormat

var candidateFormats = remoteCandidateFormats()

// remoteCandidateFormats drops formats that only local providers extract.
func remoteCandidateFormats() []CandidateFormat {
	return slices.DeleteFunc(formatdetect.CandidateFormats(), func(candidate CandidateFormat) bool {
		return candidate.ID == "mhtml"
	})
}

// CandidateFormats returns a defensive copy in stable probe order.
func CandidateFormats() []CandidateFormat {
	return remoteCandidateFormats()
}

// CandidateFormatByID returns the candidate with the given stable identifier.
func CandidateFormatByID(id string) (CandidateFormat, bool) {
	for _, candidate := range candidateFormats {
		if candidate.ID == id {
			return candidate, true
		}
	}
	return CandidateFormat{}, false
}

// ProbeFixtureSentinel returns the synthetic phrase required in one fixture.
func ProbeFixtureSentinel(formatID string) (string, error) {
	if _, ok := CandidateFormatByID(formatID); !ok {
		return "", fmt.Errorf("unknown Mistral probe format %q", formatID)
	}
	return "docbank probe " + formatID + " cedar 7319", nil
}
