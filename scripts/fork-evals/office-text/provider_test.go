//go:build docbank_eval && !office_text_eval_before

package officetexteval

import (
	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/localtext"
)

const label = "after: local-text with the native Office reader (default install)"

// newProvider builds the composite with no [office_pdf] configured.
func newProvider() (document.RenditionProvider, error) {
	return localtext.New(localtext.Profile{})
}
