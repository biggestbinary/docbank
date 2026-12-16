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
			if evidence.BuildID == "" {
				continue
			}
			warnings, seen := cache[evidence.BuildID]
			if !seen {
				build, err := service.catalog.RenditionBuild(ctx, evidence.BuildID)
				if err != nil && !errors.Is(err, store.ErrNotFound) {
					return err
				}
				if err == nil {
					warnings = build.Warnings
				}
				cache[evidence.BuildID] = warnings
			}
			for _, warning := range warnings {
				if !slices.Contains(result.Warnings, warning) {
					result.Warnings = append(result.Warnings, warning)
				}
			}
		}
	}
	return nil
}
