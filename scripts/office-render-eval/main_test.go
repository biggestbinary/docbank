package main

import (
	"bytes"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPercentileNearestRank(t *testing.T) {
	t.Parallel()
	assert.Zero(t, percentile(nil, 0.5))
	samples := []float64{50, 10, 40, 20, 30}
	assert.InDelta(t, 30, percentile(samples, 0.50), 0)
	assert.InDelta(t, 50, percentile(samples, 0.95), 0)
	assert.InDelta(t, 10, percentile(samples, 0.01), 0)
	assert.Equal(t, []float64{50, 10, 40, 20, 30}, samples, "input must not be reordered")
}

func TestCompareShowsBeforeAfterAndMissingBeforeRows(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write := func(name string, result Result) string {
		data, err := json.Marshal(result)
		require.NoError(t, err)
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, data, 0o600))
		return path
	}
	before := write("before.json", Result{Commit: "aaa", Reps: 2, Rows: []Row{
		{Extension: "odp", ReasonOffice: "unbounded_media_family", FirstError: "unsupported format", Attempts: 2, Failures: 2}}})
	after := write("after.json", Result{Commit: "bbb", Reps: 2, Rows: []Row{
		{Extension: "odp", InCatalog: true, AdmittedOffice: true, ReasonOffice: "eligible", Converted: 2, NonEmptyText: 2, Pages: 2, Attempts: 2, P50MS: 100, P95MS: 120},
		{Extension: "vsdx", InCatalog: true, AdmittedOffice: true, Converted: 2, NonEmptyText: 2, Pages: 1, Attempts: 2}}})
	var out bytes.Buffer
	require.NoError(t, compare(&out, before, after))
	text := out.String()
	assert.Contains(t, text, "Before = aaa, After = bbb")
	assert.Contains(t, text, "unbounded_media_family")
	assert.Contains(t, text, "| .odp | 0/2 | 2/2 | 0/2 | 2/2 |")
	assert.Contains(t, text, "| .vsdx | 0/0 | 2/2 |", "a format absent before reads as zero attempts")
	assert.Error(t, compare(&out, filepath.Join(dir, "missing.json"), after))
}
