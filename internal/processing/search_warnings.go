package processing

import (
	"context"
	"errors"
	"slices"

	"go.kenn.io/docbank/internal/retrieval"
	"go.kenn.io/docbank/internal/store"
)

// annotateRenditionWarnings copies each result's active-rendition warnings so a
// caller can weigh converted or machine-recognized text. A result without an
// active rendition for the profile (a name match, say) carries none.
func (service *Service) annotateRenditionWarnings(ctx context.Context, report *retrieval.Report, profileFingerprint string) error {
	for index := range report.Results {
		result := &report.Results[index]
		view, err := service.catalog.ActiveRendition(ctx, result.Document.ContentVersionID, profileFingerprint)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		result.Warnings = slices.Clone(view.Build.Warnings)
	}
	return nil
}
