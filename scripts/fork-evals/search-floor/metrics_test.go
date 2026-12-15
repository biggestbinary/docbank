//go:build docbank_eval

package searchfloor

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestScorePresenceCountsOnlyHitsALaneReturned(t *testing.T) {
	score := new(1.0)
	got := (*scorePresence)(nil).add([]hit{
		{LexicalRank: 1, LexicalScore: score},
		{LexicalRank: 2},
		{SemanticRank: 1, SemanticScore: score},
		{SemanticRank: 2, SemanticScore: score},
	})
	assert.Equal(t, scorePresence{lexicalReturned: 2, lexicalScored: 1, semanticReturned: 2, semanticScored: 2}, *got)
}

func TestChooseFloorIsTheLowestFloorThatKeepsRecallAndRejectsEveryAbsentQuery(t *testing.T) {
	rows := []qualityRow{
		{absent: 0, recall: 0.9},
		{floor: new(0.1), absent: 0.5, recall: 0.9},
		{floor: new(0.2), absent: 1, recall: 0.9},
		{floor: new(0.4), absent: 1, recall: 0.6},
	}
	floor, ok := chooseFloor(rows)
	assert.True(t, ok)
	assert.InDelta(t, 0.2, floor, 0)
	_, ok = chooseFloor(rows[:2])
	assert.False(t, ok)
}

func TestStandInVectorsMatchTheirPythonOrigin(t *testing.T) {
	// The first Gaussians random.Random(sha256(b"darutub").digest()) draws in
	// Python; the stand-in reproduces them so results carry over unchanged.
	e := newEmbedder(nil)
	got := e.word("darutub")
	assert.InDelta(t, -1.2506357804592232, got[0], 1e-12)
	assert.InDelta(t, 1.6754470307372977, got[1], 1e-12)
	assert.InDelta(t, 1.8716107354189024, got[2], 1e-12)
}

func TestSynonymsShareOneDirection(t *testing.T) {
	e := newEmbedder([][2]string{{"darutub", "sokagat"}})
	assert.Equal(t, e.vector("search_query: darutub"), e.vector("sokagat"))
}

func TestOnlyALegacyBinaryMayRejectAFloor(t *testing.T) {
	t.Setenv("EVAL_BIN", "/legacy/docbank")
	assert.True(t, legacyFloorRejection(new(0.1), 422), "a legacy binary may refuse a floor it predates")
	assert.False(t, legacyFloorRejection(new(0.1), 500), "an unexpected HTTP failure is never a rejection")
	assert.False(t, legacyFloorRejection(nil, 422), "a request without a floor is never a floor rejection")
	t.Setenv("EVAL_BIN", "")
	assert.False(t, legacyFloorRejection(new(0.1), 422), "the checkout under test must accept every floor")
}

func TestCheckModesFlagsWrongActualModeAndMissingDegradation(t *testing.T) {
	good := func() []modeOutcome {
		return []modeOutcome{
			{"index ready", "lexical", 200, report{ActualMode: "lexical"}},
			{"index ready", "semantic", 200, report{ActualMode: "semantic"}},
			{"index ready", "hybrid", 200, report{ActualMode: "hybrid"}},
			{"profile without embeddings", "hybrid", 422, report{Code: "semantic_unavailable"}},
			{"index rebuilding", "hybrid", 200, report{ActualMode: "lexical", Degradations: []string{"semantic_index_building"}}},
			{"index rebuilding", "semantic", 422, report{Code: "semantic_unavailable"}},
		}
	}
	require.NoError(t, checkModes(good(), true))

	wrong := good()
	wrong[1].rep.ActualMode = "lexical"
	require.Error(t, checkModes(wrong, true))

	server := good()
	server[0].status = 500
	require.Error(t, checkModes(server, false))

	unnamed := good()
	unnamed[4].rep.Degradations = nil
	require.Error(t, checkModes(unnamed, true), "the floor-era binary must name the degradation")
	require.NoError(t, checkModes(unnamed, false), "a legacy binary names none")

	require.Error(t, checkModes(good()[:5], true), "every scenario must be measured")
}
