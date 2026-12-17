//go:build docbank_eval && !local_text_eval_before

package localtexteval

import (
	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/localtext"
)

const label = "after: composite local-text provider"

// newProvider returns the local-text provider and the descriptor used to test admission.
// This branch ships the composite provider.
// The Office reader is declared but not attached: the eval needs no LibreOffice.
func newProvider() (document.RenditionProvider, document.RenditionDescriptor, error) {
	descriptor, err := localtext.Descriptor(localtext.Profile{OfficeEnabled: true})
	if err != nil {
		return nil, document.RenditionDescriptor{}, err
	}
	provider, err := localtext.New(localtext.Profile{})
	return provider, descriptor, err
}
