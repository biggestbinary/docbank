//go:build docbank_eval

package evalkit_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.kenn.io/docbank/scripts/fork-evals/internal/evalkit"
)

func TestPercentileUsesNearestRankWithoutReordering(t *testing.T) {
	assert.Zero(t, evalkit.Percentile(nil, 0.5))
	samples := []float64{50, 10, 40, 20, 30}
	assert.InDelta(t, 30, evalkit.Percentile(samples, 0.50), 0)
	assert.InDelta(t, 50, evalkit.Percentile(samples, 0.95), 0)
	assert.InDelta(t, 10, evalkit.Percentile(samples, 0.01), 0)
	assert.Equal(t, []float64{50, 10, 40, 20, 30}, samples)
}

func TestResultRoundTripsThroughJSON(t *testing.T) {
	t.Setenv(evalkit.EnvLabel, "after")
	result := evalkit.NewResult()
	result.Group(".odp")["admitted"] = 1
	result.AddSample("a.odp", map[string]string{"reason": "eligible"})
	data, err := result.Marshal()
	require.NoError(t, err)
	path := t.TempDir() + "/result.json"
	require.NoError(t, writeFile(path, data))
	loaded, err := evalkit.Load(path)
	require.NoError(t, err)
	assert.Equal(t, result, loaded)
}

func TestCompareShowsDeltasMissingRowsAndChangedSamples(t *testing.T) {
	before := &evalkit.Result{Label: "base", Groups: map[string]evalkit.Group{".odp": {"admitted": 0, "files": 2}, ".rtf": {"files": 2}},
		Samples: []evalkit.Sample{{Name: "a.odp", Attrs: map[string]string{"reason": "unbounded_media_family"}},
			{Name: "same.odp", Attrs: map[string]string{"reason": "eligible"}}}}
	after := &evalkit.Result{Label: "branch", Groups: map[string]evalkit.Group{".odp": {"admitted": 2, "files": 2, "extracted": 3}, ".vsdx": {"admitted": 1}},
		Samples: []evalkit.Sample{{Name: "a.odp", Attrs: map[string]string{"reason": "eligible"}},
			{Name: "same.odp", Attrs: map[string]string{"reason": "eligible"}}}}
	var out bytes.Buffer
	evalkit.Compare(&out, before, after)
	text := out.String()
	assert.Contains(t, text, "Before = base, After = branch.")
	assert.Contains(t, text, "| admitted | 0 | 2 | +2 |")
	assert.Contains(t, text, "| files | 2 | 2 | 0 |")
	assert.Contains(t, text, "| admitted | - | 1 | n/a |", "a group absent before reads as missing")
	assert.Contains(t, text, "| files | 2 | - | n/a |", "a group absent after reads as missing")
	assert.Contains(t, text, "| extracted | 0 | 3 | +3 |", "a counter never incremented before reads as zero")
	assert.Contains(t, text, "| a.odp | reason | unbounded_media_family | eligible |")
	assert.NotContains(t, text, "same.odp")
}

func writeFile(path string, data []byte) error { return os.WriteFile(path, data, 0o600) }

func TestUploadEncodesReservedCharactersInNames(t *testing.T) {
	var gotName string
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		gotName = r.URL.Query().Get("name")
	}))
	t.Cleanup(server.Close)
	d := &evalkit.Daemon{Addr: strings.TrimPrefix(server.URL, "http://")}
	for _, name := range []string{"a+b.txt", "a&b.txt", "a#b.txt", "a b.txt"} {
		_, _, err := d.Upload(t.Context(), name, "text", nil)
		require.NoError(t, err)
		assert.Equal(t, name, gotName)
	}
}
