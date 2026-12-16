package daemonconn

import (
	"fmt"
	"github.com/stretchr/testify/require"
	"go.kenn.io/docbank/internal/api"
	"testing"
)

func TestSelectedMediaLexicalFallbackReceipt(t *testing.T) {
	version := "22222222-2222-4222-8222-222222222222"
	request := api.DocumentSearchRequest{Query: "fixture", Mode: "semantic", Profile: "supplied-transcript", Fence: api.DocumentSourceFence{VaultUID: "11111111-1111-4111-8111-111111111111", ContentVersionIDs: []string{version}}, MediaSources: api.MediaSearchSources{{SourceID: "source", SourceVersionID: "version", ContentVersionID: version}}}
	report := api.DocumentSearchReport{RequestedMode: "semantic", ActualMode: "lexical", MediaSourceSelection: true, Degradations: []string{"semantic_unavailable"}, Coverage: api.DocumentSearchCoverage{BindingRequired: true, State: "incomplete", ScopedDocuments: 1, CompleteDocuments: 0}}
	require.NoError(t, validateDocumentSearchReport(request, report))
	bad := report
	bad.Degradations = nil
	require.Error(t, validateDocumentSearchReport(request, bad))
	ordinary := request
	ordinary.MediaSources = nil
	require.Error(t, validateDocumentSearchReport(ordinary, report))
	bad = report
	bad.MediaSourceSelection = false
	require.Error(t, validateDocumentSearchReport(request, bad))
	reranked := request
	reranked.Rerank = true
	bad = report
	bad.Reranking = &api.DocumentSearchRerankingReceipt{Outcome: "skipped"}
	require.Error(t, validateDocumentSearchReport(reranked, bad))
}

func TestSearchReportValidatesLargeFenceBound(t *testing.T) {
	versions := func(n int) []string {
		ids := make([]string, n)
		for i := range ids {
			ids[i] = fmt.Sprintf("00000000-0000-4000-8000-%012d", i)
		}
		return ids
	}
	report := api.DocumentSearchReport{RequestedMode: "lexical", ActualMode: "lexical",
		Coverage: api.DocumentSearchCoverage{State: "unknown"}}
	request := api.DocumentSearchRequest{Query: "fixture", Mode: "lexical", Profile: "private",
		Fence: api.DocumentSourceFence{VaultUID: "11111111-1111-4111-8111-111111111111", ContentVersionIDs: versions(5000)}}
	require.NoError(t, validateDocumentSearchReport(request, report), "a fence above 4096 is valid for search")
	request.Fence.ContentVersionIDs = versions(65537)
	require.ErrorContains(t, validateDocumentSearchReport(request, report), "request fence identity is invalid")
}
