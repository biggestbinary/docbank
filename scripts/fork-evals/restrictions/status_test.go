//go:build docbank_eval

package restrictionseval

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"go.kenn.io/docbank/scripts/fork-evals/internal/evalkit"
)

// statusReads are the status endpoints `docbank daemon status` reads. A base
// binary that names the second endpoint differently sets
// EVAL_BASE_RESTRICTIONS_PATH to its path.
var statusReads = []string{"/api/v1/processing/local/status", "/api/v1/restrictions", os.Getenv("EVAL_BASE_RESTRICTIONS_PATH")}

// TestStatusConnections counts the daemon connections `docbank daemon status
// --json` opens. It starts a daemon on a scratch vault, runs the status
// command, and reads the daemon's request log for the lines the command added.
// A "proven connection" is one remote address that read a status endpoint after
// an ownership proof. The result also keeps the status output, minus its
// per-run fields, so before and after runs can be compared.
//
//	EVAL_LABEL=after  EVAL_OUT=status-after.json  go test -tags "fts5 docbank_eval" -run TestStatusConnections ./scripts/fork-evals/restrictions
//	EVAL_LABEL=before EVAL_OUT=status-before.json EVAL_BIN=/path/to/base/docbank EVAL_BASE_RESTRICTIONS_PATH=/api/v1/<base path> go test -tags "fts5 docbank_eval" -run TestStatusConnections ./scripts/fork-evals/restrictions
func TestStatusConnections(t *testing.T) {
	ctx := t.Context()
	d := evalkit.NewDaemon(t, evalkit.Binary(t), evalkit.DaemonOptions{})
	// Start through the CLI, not d.Start: Start runs `daemon status` itself to
	// find the address, which would add reads this eval must not count.
	out, err := d.CLI(ctx, "daemon", "start")
	require.NoError(t, err, out)
	output, err := d.CLI(ctx, "daemon", "status", "--json")
	require.NoError(t, err, output)
	// The request logger writes in the background. A graceful stop drains it, so
	// every read the command made is in the log before it is counted.
	require.NoError(t, d.Stop(ctx))

	logs, err := filepath.Glob(filepath.Join(d.Home, "logs", "docbank-*.log"))
	require.NoError(t, err)
	require.Len(t, logs, 1)
	data, err := os.ReadFile(logs[0])
	require.NoError(t, err)
	reads, remotes := 0, map[string]bool{}
	for line := range strings.SplitSeq(strings.TrimSpace(string(data)), "\n") {
		var request struct {
			Msg    string `json:"msg"`
			Path   string `json:"path"`
			Remote string `json:"remote"`
		}
		if json.Unmarshal([]byte(line), &request) != nil || request.Msg != "request" {
			continue
		}
		if slices.Contains(statusReads, request.Path) {
			reads++
			remotes[request.Remote] = true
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
	require.Equal(t, 2, reads, "daemon status reads each status endpoint once")
}
