package processing

import (
	"context"
	"errors"
	"slices"

	"go.kenn.io/docbank/internal/retrieval"
	"go.kenn.io/docbank/internal/store"
)

// annotateRenditionWarnings copies each result's rendition warnings so a caller
// can weigh converted or machine-recognized text. A result cites its exact build
// when its evidence names one, which keeps a selected-media result tied to the
// build it selected. Otherwise the profile's active rendition applies. A result
// with neither (a name match, say) carries none.
func (service *Service) annotateRenditionWarnings(ctx context.Context, report *retrieval.Report, profileFingerprint string) error {
	for index := range report.Results {
		result := &report.Results[index]
		warnings, err := service.resultRenditionWarnings(ctx, *result, profileFingerprint)
		if err != nil {
			return err
		}
		result.Warnings = warnings
	}
	return nil
}

func (service *Service) resultRenditionWarnings(ctx context.Context, result retrieval.Result, profileFingerprint string) ([]string, error) {
	for _, evidence := range result.Evidence {
		if evidence.BuildID == "" {
			continue
		}
		build, err := service.catalog.RenditionBuild(ctx, evidence.BuildID)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		return slices.Clone(build.Warnings), nil
	}
	view, err := service.catalog.ActiveRendition(ctx, result.Document.ContentVersionID, profileFingerprint)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return slices.Clone(view.Build.Warnings), nil
}
