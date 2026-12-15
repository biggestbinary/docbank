//go:build docbank_eval && !windows

// Package runtimeperms measures the permissions of the daemon's runtime record,
// which holds the API key and shutdown token, in a synthetic scratch vault. It
// runs the real daemon binary, so the same test runs on a base commit (before,
// with EVAL_BIN) and on a fix branch (after). It reports file kinds and modes
// only; it never prints or keeps a credential value. On a base binary the
// assertions fail by design, and the result file is still written.
//
//	EVAL_LABEL=after  EVAL_OUT=after.json  go test -tags "fts5 docbank_eval" ./scripts/fork-evals/runtime-perms
//	EVAL_LABEL=before EVAL_OUT=before.json EVAL_BIN=/path/to/base/docbank go test -tags "fts5 docbank_eval" ./scripts/fork-evals/runtime-perms
//
// RESULTS.md holds the committed before/after summary.
package runtimeperms

import (
	"encoding/json/v2"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	kitdaemon "go.kenn.io/kit/daemon"

	"go.kenn.io/docbank/scripts/fork-evals/internal/evalkit"
)

// credentialKeys are the runtime-record metadata keys that hold bearer
// credentials.
var credentialKeys = []string{"api_key", "shutdown_token"}

func TestRuntimeCredentialFileModes(t *testing.T) {
	bin := evalkit.Binary(t)
	result := evalkit.NewResult()
	cases := []struct {
		name  string
		after func(t *testing.T, root string) // runs once the daemon is up
	}{
		{name: "fresh-vault"},
		// An admin, backup/restore tool or container volume can widen the
		// vault directory while a daemon runs. The file's own mode is then the
		// only barrier between the bearer token and other local users.
		{name: "loosened-dir", after: func(t *testing.T, root string) { require.NoError(t, os.Chmod(root, 0o755)) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := evalkit.NewDaemon(t, bin, evalkit.DaemonOptions{NoAPIKey: true})
			require.NoError(t, d.Start(t.Context()))
			if tc.after != nil {
				tc.after(t, d.Home)
			}
			path := recordPath(t, d.Home)
			info, err := os.Stat(path)
			require.NoError(t, err)
			dirInfo, err := os.Stat(d.Home)
			require.NoError(t, err)

			group := result.Group(tc.name)
			group["holds_credential"] = evalkit.Bool(holdsCredential(t, path))
			group["file_owner_only"] = evalkit.Bool(info.Mode().Perm() == 0o600)
			group["other_user_reads"] = evalkit.Bool(otherCanRead(info.Mode(), dirInfo.Mode()))
			result.AddSample(tc.name, map[string]string{
				"file_mode": fmtMode(info.Mode().Perm()), "dir_mode": fmtMode(dirInfo.Mode().Perm())})

			require.True(t, holdsCredential(t, path), "the daemon record is the credential-bearing file")
			require.Zero(t, group["other_user_reads"], "another local user must not read the daemon record")
			require.Equal(t, fs.FileMode(0o600), info.Mode().Perm(), "daemon record must be owner-only")
		})
	}
	result.Report(t)
}

// otherCanRead reports whether a local user who is neither the owner nor in
// the owner's group could open the record from permission bits alone: the file
// needs o+r and the vault directory that holds it needs o+x. This measures what
// a second local account would see, without needing one or root.
func otherCanRead(file, dir fs.FileMode) bool {
	return file.Perm()&0o004 != 0 && dir.Perm()&0o001 != 0
}

func fmtMode(mode fs.FileMode) string { return "0" + modeOctal(mode) }

func modeOctal(mode fs.FileMode) string {
	const digits = "01234567"
	return string([]byte{digits[mode>>6&7], digits[mode>>3&7], digits[mode&7]})
}

// recordPath finds the single daemon runtime record in the vault directory.
func recordPath(t *testing.T, root string) string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(root, "daemon.*.json"))
	require.NoError(t, err)
	require.Len(t, paths, 1)
	return paths[0]
}

// holdsCredential reads the record only to classify it; the values stay unused.
func holdsCredential(t *testing.T, path string) bool {
	t.Helper()
	body, err := os.ReadFile(path)
	require.NoError(t, err)
	var rec kitdaemon.RuntimeRecord
	require.NoError(t, json.Unmarshal(body, &rec))
	for _, key := range credentialKeys {
		if rec.Metadata[key] != "" {
			return true
		}
	}
	return false
}
