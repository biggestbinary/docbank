//go:build docbank_eval && linux

package officerendereval

// This file measures the Office runtime wiring refactor: the daemon builds one
// runtime at startup instead of keeping a package-level map, and the unused
// status API goes away. It uses only APIs that exist on the base commit, so the
// same file runs before and after the change. Two things must not change:
//
//   - the daemon's startup log lines for a qualified and an unconfigured Office
//     runtime, observed by running the real binary against a scratch vault;
//   - the conversion each fixture gets from a qualified runtime (pages and a
//     digest of the extracted text).
//
// Run it where LibreOffice and bubblewrap exist, with DOCBANK_TEST_LIBREOFFICE_EXECUTABLE
// set to soffice.bin. The conversions link the checkout the test runs in, and
// EVAL_BIN names the daemon whose startup logs are measured, so a before run
// copies this file and compare_refactor.py into a checkout of the base commit
// and sets EVAL_BIN to a daemon built from that same commit. The sandbox re-executes the daemon
// binary, so it must be readable and executable by the user that runs the test
// (a binary on a bind mount owned by another user fails with "permission denied").
//
//	EVAL_OUT=after.json go test -tags "fts5 docbank_eval" -run TestRefactorEval ./scripts/fork-evals/office-render
//	python3 scripts/fork-evals/office-render/compare_refactor.py before.json after.json
//
// Every input is synthetic.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"go.kenn.io/docbank/document/ocr"
	"go.kenn.io/docbank/document/renderpdf"
	"go.kenn.io/docbank/internal/pdfproduction"
	"go.kenn.io/docbank/scripts/fork-evals/internal/evalkit"
)

// RefactorResult is the JSON document one run writes.
type RefactorResult struct {
	// StartupLogs maps a scenario to the Office probe log lines the daemon wrote,
	// with timestamps and error detail removed.
	StartupLogs map[string][]string `json:"startup_logs"`
	// Conversions maps a fixture extension to its page count and text digest.
	Conversions map[string]Conversion `json:"conversions"`
}

// Conversion is one fixture's outcome through a qualified runtime.
type Conversion struct {
	Pages    int    `json:"pages"`
	TextHash string `json:"text_sha256"`
	Error    string `json:"error,omitempty"`
}

func TestRefactorEval(t *testing.T) {
	executable := os.Getenv("DOCBANK_TEST_LIBREOFFICE_EXECUTABLE")
	if executable == "" {
		t.Skip("set DOCBANK_TEST_LIBREOFFICE_EXECUTABLE to soffice.bin to run the Office refactor eval")
	}
	content, err := os.ReadFile(executable)
	require.NoError(t, err)
	pin := evalkit.SHA256Hex(content)

	result := RefactorResult{StartupLogs: map[string][]string{}, Conversions: map[string]Conversion{}}
	bin := evalkit.Binary(t)
	missing := filepath.Join(t.TempDir(), "absent", "soffice.bin")
	result.StartupLogs["qualified"] = officeLogs(t, bin, executable, pin, "qualified")
	result.StartupLogs["unconfigured"] = officeLogs(t, bin, missing, pin, "unavailable")

	runtime, err := renderpdf.NewRuntime(renderpdf.RuntimeConfig{Executable: executable, ExecutableSHA256: pin})
	require.NoError(t, err)
	require.False(t, runtime.Qualified())
	require.NoError(t, runtime.Qualify(t.Context()))
	require.True(t, runtime.Qualified())
	extensions := make([]string, 0, len(mediaTypes))
	for extension := range mediaTypes {
		extensions = append(extensions, extension)
	}
	slices.Sort(extensions)
	for _, extension := range extensions {
		data, err := os.ReadFile(filepath.Join(defaultFixtures, "synthetic."+extension))
		require.NoError(t, err)
		result.Conversions[extension] = convertWith(t.Context(), runtime, data, extension)
	}

	encoded, err := json.MarshalIndent(result, "", "  ")
	require.NoError(t, err)
	if out := os.Getenv("EVAL_OUT"); out != "" {
		require.NoError(t, os.WriteFile(out, append(encoded, '\n'), 0o600))
	}
	t.Logf("%s", encoded)
}

// officeLogs starts a scratch daemon that pins the given LibreOffice, waits for
// its Office probe to log the outcome, and returns those lines normalized.
func officeLogs(t *testing.T, bin, executable, pin, outcome string) []string {
	t.Helper()
	config := "[office_pdf]\nlibreoffice = \"" + executable + "\"\nlibreoffice_sha256 = \"" + pin + "\"\n"
	daemon := evalkit.NewDaemon(t, bin, evalkit.DaemonOptions{Config: config})
	require.NoError(t, daemon.Start(t.Context()))
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	var lines []string
	err := evalkit.WaitFor(ctx, "office probe "+outcome, func() bool {
		lines = readOfficeLines(t, filepath.Join(daemon.Home, "logs"))
		return slices.ContainsFunc(lines, func(line string) bool { return strings.Contains(line, outcome) })
	})
	if err != nil {
		raw, _ := filepath.Glob(filepath.Join(daemon.Home, "logs", "*"))
		for _, name := range raw {
			data, _ := os.ReadFile(name)
			t.Logf("%s:\n%s", name, data)
		}
	}
	require.NoError(t, err)
	require.NoError(t, daemon.Stop(t.Context()))
	return lines
}

// readOfficeLines returns the Office renderer log records as "level message
// status", dropping the timestamp and the host-specific error text.
func readOfficeLines(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := filepath.Glob(filepath.Join(dir, "*.log"))
	require.NoError(t, err)
	var lines []string
	for _, entry := range entries {
		raw, err := os.ReadFile(entry)
		require.NoError(t, err)
		for line := range strings.SplitSeq(string(raw), "\n") {
			var record struct {
				Level  string `json:"level"`
				Msg    string `json:"msg"`
				Status string `json:"status"`
			}
			if json.Unmarshal([]byte(line), &record) != nil || !strings.HasPrefix(record.Msg, "office renderer") {
				continue
			}
			lines = append(lines, record.Level+" "+record.Msg+" status="+record.Status)
		}
	}
	return lines
}

func convertWith(ctx context.Context, runtime *renderpdf.Runtime, data []byte, extension string) Conversion {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	source, err := ocr.NewSource(io.NopCloser(bytes.NewReader(data)), mediaTypes[extension], int64(len(data)), evalkit.SHA256Hex(data))
	if err != nil {
		return Conversion{Error: firstLine(err.Error())}
	}
	converted, err := runtime.Convert(ctx, source, extension)
	if err != nil {
		return Conversion{Error: firstLine(err.Error())}
	}
	pages := converted.Receipt().Pages
	var text strings.Builder
	for index := range pages {
		page, err := pdfproduction.ReadPDFTextPage(ctx, converted.PDF(), index, 500, 4_000_000)
		if err != nil {
			return Conversion{Pages: pages, Error: firstLine(err.Error())}
		}
		text.WriteString(page.Text)
	}
	return Conversion{Pages: pages, TextHash: evalkit.SHA256Hex([]byte(text.String()))}
}
