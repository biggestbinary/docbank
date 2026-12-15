//go:build docbank_eval

package substrateeval

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"go.kenn.io/docbank/scripts/fork-evals/internal/evalkit"
)

// statusReads are the status endpoints `docbank daemon status` reads.
var statusReads = []string{"/api/v1/processing/local/status", "/api/v1/substrate"}

// TestStatusConnections counts the daemon connections `docbank daemon status
// --json` opens. It starts a daemon on a scratch vault, runs the status
// command, and reads the daemon's request log for the lines the command added.
// A "proven connection" is one remote address that read a status endpoint after
// an ownership proof. The result also keeps the status output, minus its
// per-run fields, so before and after runs can be compared.
//
//	EVAL_LABEL=after  EVAL_OUT=status-after.json  go test -tags "fts5 docbank_eval" -run TestStatusConnections ./scripts/fork-evals/substrate
//	EVAL_LABEL=before EVAL_OUT=status-before.json EVAL_BIN=/path/to/base/docbank go test -tags "fts5 docbank_eval" -run TestStatusConnections ./scripts/fork-evals/substrate
func TestStatusConnections(t *testing.T) {
	ctx := t.Context()
	d := evalkit.NewDaemon(t, evalkit.Binary(t), evalkit.DaemonOptions{})
	require.NoError(t, d.Start(ctx))
	logs, err := filepath.Glob(filepath.Join(d.Home, "logs", "docbank-*.log"))
	require.NoError(t, err)
	require.Len(t, logs, 1)
	lines := func() []string {
		data, err := os.ReadFile(logs[0])
		require.NoError(t, err)
		return strings.Split(strings.TrimSpace(string(data)), "\n")
	}
	seen := len(lines())
	output, err := d.CLI(ctx, "daemon", "status", "--json")
	require.NoError(t, err, output)

	reads, remotes := 0, map[string]bool{}
	for _, line := range lines()[seen:] {
		var request struct {
			Msg    string `json:"msg"`
			Path   string `json:"path"`
			Remote string `json:"remote"`
		}
		if json.Unmarshal([]byte(line), &request) != nil || request.Msg != "request" {
			continue
		}
		for _, read := range statusReads {
			if request.Path == read {
				reads++
				remotes[request.Remote] = true
			}
		}
	}
	var status map[string]any
	require.NoError(t, json.Unmarshal([]byte(output), &status))
	for _, perRun := range []string{"address", "pid", "started_at"} {
		delete(status, perRun)
	}
	shown, err := json.Marshal(status, json.Deterministic(true))
	require.NoError(t, err)

	result := evalkit.NewResult()
	group := result.Group("daemon status")
	group["status_reads"] = float64(reads)
	group["proven_connections_for_reads"] = float64(len(remotes))
	result.AddSample("daemon status --json", map[string]string{"output": string(shown)})
	result.Report(t)
	require.Positive(t, reads, "daemon status must read the status endpoints")
}
