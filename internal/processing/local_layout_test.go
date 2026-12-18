package processing

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"go.kenn.io/docbank/document/layout"
	"go.kenn.io/docbank/document/media/mediatest"
	"go.kenn.io/docbank/internal/store"
)

type scannedLayoutEngine struct{}

func (scannedLayoutEngine) Identity() string { return "synthetic-layout/v1" }
func (scannedLayoutEngine) LocalOnly() bool  { return true }
func (scannedLayoutEngine) Analyze(_ context.Context, source layout.Source) (layout.Analysis, error) {
	pages := make([]layout.Page, 0, source.Pages)
	for number := int64(1); number <= source.Pages; number++ {
		pages = append(pages, layout.Page{Number: number, Text: "| Part | Count |\n| --- | --- |\n| lanternquartz | 12 |", OCR: true})
	}
	return layout.Analysis{Pages: pages}, nil
}

func TestLocalLayoutProfileMakesScannedPDFsSearchable(t *testing.T) {
	t.Parallel()
	fixture := newPublicationFixture(t)
	provider, err := layout.New(layout.Profile{Engine: scannedLayoutEngine{}})
	require.NoError(t, err)
	name, profile, err := NewLocalLayoutProfile(provider)
	require.NoError(t, err)
	service, err := NewService(t.Context(), ServiceConfig{Catalog: fixture.catalog, Blobs: fixture.blobs, Gate: newWorkerTestGate(), SpoolDirectory: t.TempDir(), Profiles: map[string]ProfileConfig{name: profile}})
	require.NoError(t, err)
	t.Cleanup(service.Stop)
	require.NoError(t, service.InitializeLocalConsent(t.Context(), name))
	active, err := service.ProfileConsentActive(t.Context(), name)
	require.NoError(t, err)
	require.True(t, active, "a local_process profile needs no extra consent")

	written, err := fixture.blobs.WriteDetailedContext(t.Context(), bytes.NewReader(mediatest.PDFTextPages([]string{"", ""}, false)))
	require.NoError(t, err)
	node, err := fixture.catalog.CreateFile(t.Context(), fixture.catalog.RootID(), "scan.pdf", written.Hash, written.Size, "application/pdf", processingBlobPhysical(t, written))
	require.NoError(t, err)
	selector := Selector{Profile: name, NodeID: node.ID, ContentVersionID: node.CurrentVersionID}
	plan, err := service.Plan(t.Context(), selector)
	require.NoError(t, err)
	require.Empty(t, plan.RenditionIneligibleReason)
	_, err = service.Start(t.Context(), StartRequest{Selector: selector, PlanFingerprint: plan.Fingerprint, Consent: true})
	require.NoError(t, err)

	results, err := service.Search(t.Context(), SearchRequest{Profile: name, Query: "lanternquartz", Mode: "lexical", Limit: 10, AllLive: &store.SearchOptions{}})
	require.NoError(t, err)
	require.Len(t, results.Results, 1)
	report, err := service.Coverage(t.Context(), name, SourceFence{VaultUID: fixture.catalog.VaultID(), ContentVersionIDs: []string{node.CurrentVersionID}})
	require.NoError(t, err)
	require.Empty(t, report.PagesWithoutText)

	_, err = service.RevokeConsent(t.Context())
	require.NoError(t, err)
	require.NoError(t, service.InitializeLocalConsent(t.Context(), name))
	active, err = service.ProfileConsentActive(t.Context(), name)
	require.NoError(t, err)
	require.False(t, active, "a revoked decision stays revoked")
}
