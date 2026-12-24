//go:build docbank_eval && office_text_eval_before

package officetexteval

import (
	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/localtext"
)

const label = "before: local-text without the native Office reader (default install)"

// newProvider builds the composite as the PR base ships it. No [office_pdf] is
// configured, so DOCX, XLSX and PPTX have no reader.
func newProvider() (document.RenditionProvider, error) {
	return localtext.New(localtext.Profile{Earlier: localtext.BeforeNativeOffice})
}
