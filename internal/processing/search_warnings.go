package processing

import (
	"context"
	"errors"
	"slices"

	"go.kenn.io/docbank/internal/retrieval"
	"go.kenn.io/docbank/internal/store"
)

// annotateRenditionWarnings copies each result's rendition warnings so a caller
// can weigh converted or machine-recognized text. Warnings come only from the
// builds a result's evidence cites, and a result with no cited build, or whose
// cited build is gone, carries none. A name or native-text match therefore
// never takes warnings from an unrelated rendition. Run it after the results
// are cut to the limit, so it reads only the builds a caller can see.
func (service *Service) annotateRenditionWarnings(ctx context.Context, report *retrieval.Report) error {
	cache := make(map[string][]string)
	for index := range report.Results {
		result := &report.Results[index]
		result.Warnings = nil
		for _, evidence := range result.Evidence {
			warnings, err := service.cachedRenditionWarnings(ctx, cache, evidence.BuildID)
			if err != nil {
				return err
			}
			result.Warnings = appendUniqueWarnings(result.Warnings, warnings)
		}
	}
	return nil
}

func (service *Service) cachedRenditionWarnings(
	ctx context.Context, cache map[string][]string, buildID string,
) ([]string, error) {
	if buildID == "" {
		return nil, nil
	}
	if warnings, seen := cache[buildID]; seen {
		return warnings, nil
	}
	build, err := service.catalog.RenditionBuild(ctx, buildID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	var warnings []string
	if err == nil {
		warnings = build.Warnings
	}
	cache[buildID] = warnings
	return warnings, nil
}

func appendUniqueWarnings(existing, additions []string) []string {
	for _, warning := range additions {
		if !slices.Contains(existing, warning) {
			existing = append(existing, warning)
		}
	}
	return existing
}
