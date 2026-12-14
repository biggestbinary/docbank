//go:build !windows

package main

import (
	"encoding/json/v2"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	kitdaemon "go.kenn.io/kit/daemon"
)

// credentialKeys are the runtime-record metadata keys that hold bearer
// credentials. The eval reads them only to classify a file; it never prints
// or retains their values.
var credentialKeys = []string{"api_key", "shutdown_token"}

// otherCanRead reports whether a local user who is neither the owner nor in
// the owner's group could open path, from permission bits alone: the file
// needs o+r and every directory from the vault root down needs o+x. It
// measures the same thing as running a second local account against the
// file, without needing a second account or root.
func otherCanRead(t *testing.T, root, path string) bool {
	t.Helper()
	info, err := os.Stat(path)
	require.NoError(t, err)
	if info.Mode().Perm()&0o004 == 0 {
		return false
	}
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		dirInfo, err := os.Stat(dir)
		require.NoError(t, err)
		if dirInfo.Mode().Perm()&0o001 == 0 {
			return false
		}
		if dir == root {
			return true
		}
	}
}

func holdsCredential(t *testing.T, path string) bool {
	t.Helper()
	body, err := os.ReadFile(path)
	require.NoError(t, err)
	var rec kitdaemon.RuntimeRecord
	if json.Unmarshal(body, &rec) != nil {
		return false
	}
	for _, key := range credentialKeys {
		if rec.Metadata[key] != "" {
			return true
		}
	}
	return false
}

// evalRow is one measurement. It carries file kind and modes only.
type evalRow struct {
	Scenario        string
	Kind            string // runtime-record file kind: "daemon" or "kit-embed"
	HoldsCredential bool
	FileMode        fs.FileMode
	DirMode         fs.FileMode
	OtherUserReads  bool
}

func measureRuntimeFiles(t *testing.T, scenario, root string) []evalRow {
	t.Helper()
	dirInfo, err := os.Stat(root)
	require.NoError(t, err)
	paths, err := filepath.Glob(filepath.Join(root, "*.json"))
	require.NoError(t, err)
	var rows []evalRow
	for _, path := range paths {
		name := filepath.Base(path)
		kind, _, ok := strings.Cut(name, ".")
		if !ok || (kind != "daemon" && kind != "kit-embed") {
			continue
		}
		info, err := os.Stat(path)
		require.NoError(t, err)
		rows = append(rows, evalRow{
			Scenario:        scenario,
			Kind:            kind,
			HoldsCredential: holdsCredential(t, path),
			FileMode:        info.Mode().Perm(),
			DirMode:         dirInfo.Mode().Perm(),
			OtherUserReads:  otherCanRead(t, root, path),
		})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Kind < rows[j].Kind })
	return rows
}

func logRows(t *testing.T, rows []evalRow) {
	t.Helper()
	for _, row := range rows {
		t.Logf("EVAL scenario=%s kind=%s credential=%t file=%04o dir=%04o other_user_reads=%t",
			row.Scenario, row.Kind, row.HoldsCredential, row.FileMode, row.DirMode, row.OtherUserReads)
	}
}

// TestRuntimeCredentialFileModesEval measures the permissions of every
// credential-bearing runtime file in a synthetic test vault. It runs the real
// daemon binary, so the same test file runs unchanged on the base commit
// (before) and on a fix branch (after). It reports modes and file kinds only.
func TestRuntimeCredentialFileModesEval(t *testing.T) {
	bin := buildDocbank(t)

	t.Run("daemon record in a fresh vault", func(t *testing.T) {
		root := filepath.Join(t.TempDir(), "vault")
		out, err := runDaemon(t, bin, root, "daemon", "start")
		require.NoError(t, err, out)
		t.Cleanup(func() { _, _ = runDaemon(t, bin, root, "daemon", "stop") })

		rows := measureRuntimeFiles(t, "fresh-vault", root)
		logRows(t, rows)
		require.Len(t, rows, 1)
		require.True(t, rows[0].HoldsCredential, "daemon record must be the credential-bearing file")
		require.False(t, rows[0].OtherUserReads, "another local user must not read the daemon record")
		require.Equal(t, fs.FileMode(0o600), rows[0].FileMode, "daemon record must be owner-only")
	})

	t.Run("daemon record when the vault directory is later loosened", func(t *testing.T) {
		// An admin, backup/restore tool or container volume can widen the
		// vault directory while a daemon runs. The file's own mode is then
		// the only barrier between the bearer token and other local users.
		root := filepath.Join(t.TempDir(), "vault")
		out, err := runDaemon(t, bin, root, "daemon", "start")
		require.NoError(t, err, out)
		t.Cleanup(func() { _, _ = runDaemon(t, bin, root, "daemon", "stop") })
		require.NoError(t, os.Chmod(root, 0o755))

		rows := measureRuntimeFiles(t, "loosened-dir", root)
		logRows(t, rows)
		require.Len(t, rows, 1)
		require.False(t, rows[0].OtherUserReads, "file mode must hold when the directory is widened")
	})

	t.Run("embedding helper record", func(t *testing.T) {
		// The embedding helper's kit-embed.<pid>.json is written by kennembed
		// through kit's runtime store with no metadata. Measure its file kind,
		// mode and whether it holds a credential; it must hold none.
		root := filepath.Join(t.TempDir(), "embed")
		store := kitdaemon.RuntimeStore{Dir: root, Prefix: "kit-embed"}
		rec := kitdaemon.NewRuntimeRecord("kit-embed", "test",
			kitdaemon.Endpoint{Network: kitdaemon.NetworkTCP, Address: "127.0.0.1:1"})
		_, err := store.Write(rec)
		require.NoError(t, err)

		rows := measureRuntimeFiles(t, "embedding-helper", root)
		logRows(t, rows)
		require.Len(t, rows, 1)
		require.False(t, rows[0].HoldsCredential, "embedding helper record must hold no credential")
	})
}

func runDaemon(t *testing.T, bin, root string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), bin, args...)
	cmd.Env = append(os.Environ(), "DOCBANK_HOME="+root)
	out, err := cmd.CombinedOutput()
	return string(out), err
}
