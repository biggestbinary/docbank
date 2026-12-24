//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	"go.kenn.io/docbank/internal/daemonconn"
)

// The daemon record holds the API key and shutdown token. Until kit publishes
// it owner-only, the private vault folder is what keeps other local users out,
// so the folder must be 0700 whatever mode it had before, and the record must
// stay where and what clients expect.
func TestDaemonRuntimeRecordLivesInPrivateVaultFolder(t *testing.T) {
	root := daemonMCPEnvironment(t)
	require.NoError(t, os.Chmod(root, 0o755)) // defeat the umask

	startServe(t)

	info, err := os.Stat(root)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o700), info.Mode().Perm(), "folder holding the record must be private")

	records, err := daemonconn.RuntimeStore(root).List()
	require.NoError(t, err)
	require.Len(t, records, 1)
	rec := records[0]
	path, err := daemonconn.RuntimeStore(root).Path(rec.PID)
	require.NoError(t, err)
	require.Equal(t, filepath.Join(root, "daemon."+strconv.Itoa(rec.PID)+".json"), path)
	require.Equal(t, daemonconn.Service, rec.Service)
	require.NotEmpty(t, rec.Address)
	for _, key := range []string{"api_key", "shutdown_token", "protocol_version"} {
		require.NotEmpty(t, rec.Metadata[key], key)
	}
}
