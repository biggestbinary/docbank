package processing

import (
	"context"
	"errors"
	"slices"

	"go.kenn.io/docbank/internal/retrieval"
	"go.kenn.io/docbank/internal/store"
)

// annotateRenditionWarnings copies each result's rendition warnings so a caller
// can weigh converted or machine-recognized text. A result carries the warnings
// of the builds its evidence cites and no others: a name match or a result whose
// cited build was purged carries none. Callers cut the report to its limit first,
// so the lookups cover only the results returned.
func (service *Service) annotateRenditionWarnings(ctx context.Context, report *retrieval.Report) error {
	for index := range report.Results {
		result := &report.Results[index]
		warnings, err := service.resultRenditionWarnings(ctx, *result)
		if err != nil {
			return err
		}
		result.Warnings = warnings
	}
	return nil
}

// resultRenditionWarnings returns the sorted union of the warnings on every
// build the result's evidence cites. It never falls back to the active
// rendition, which a result that cites no build did not read.
func (service *Service) resultRenditionWarnings(ctx context.Context, result retrieval.Result) ([]string, error) {
	var warnings []string
	seen := make(map[string]struct{})
	for _, evidence := range result.Evidence {
		if evidence.BuildID == "" {
			continue
		}
		if _, done := seen[evidence.BuildID]; done {
			continue
		}
		seen[evidence.BuildID] = struct{}{}
		build, err := service.catalog.RenditionBuild(ctx, evidence.BuildID)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		warnings = append(warnings, build.Warnings...)
	}
	slices.Sort(warnings)
	return slices.Compact(warnings), nil
}
