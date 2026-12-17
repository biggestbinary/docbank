//go:build docbank_eval && local_text_eval_before

package localtexteval

import (
	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/plaintext"
)

const label = "before: plaintext-only local-text provider"

// newProvider builds the provider the PR base ships for local-text.
func newProvider() (document.RenditionProvider, document.RenditionDescriptor, error) {
	provider, err := plaintext.New(plaintext.Profile{MaxDocumentBytes: plaintext.MaxDocumentBytes})
	if err != nil {
		return nil, document.RenditionDescriptor{}, err
	}
	return provider, provider.Descriptor(), nil
}
