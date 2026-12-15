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

func TestRefusalsPassOnlyForALegacyBinaryRejectingAFloor(t *testing.T) {
	floorRefused := map[string][]qualityRow{"semantic": {{}, {floor: new(0.1), unsupported: 422}}}
	serverError := map[string][]qualityRow{"semantic": {{}, {floor: new(0.1), unsupported: 500}}}
	t.Setenv("EVAL_BIN", "/legacy/docbank")
	require.NoError(t, unexpectedRefusal(floorRefused))
	require.Error(t, unexpectedRefusal(serverError), "an unexpected HTTP failure fails even for a legacy binary")
	t.Setenv("EVAL_BIN", "")
	require.Error(t, unexpectedRefusal(floorRefused), "the checkout under test must accept every floor")
}
