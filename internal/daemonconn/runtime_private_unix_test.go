//go:build !windows

package daemonconn

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWriteRecordIsOwnerOnlyOnUnix(t *testing.T) {
	root := filepath.Join(t.TempDir(), "vault")
	require.NoError(t, os.Mkdir(root, 0o755))
	require.NoError(t, os.Chmod(root, 0o755)) // defeat the umask

	rec := NewRecord("127.0.0.1:4100", "synthetic-api-key", "synthetic-shutdown-token", "")
	path, err := WriteRecord(root, rec)
	require.NoError(t, err)
	require.Equal(t, filepath.Join(root, "daemon."+strconv.Itoa(rec.PID)+".json"), path)

	fileInfo, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), fileInfo.Mode().Perm(), "record holds api_key and shutdown_token")
	dirInfo, err := os.Stat(root)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o700), dirInfo.Mode().Perm())

	got, err := RuntimeStore(root).Read(path)
	require.NoError(t, err)
	require.Equal(t, "synthetic-api-key", got.Metadata[metaAPIKey])
	require.Equal(t, "synthetic-shutdown-token", got.Metadata[metaShutdownToken])
	require.Equal(t, rec.PID, got.PID)
	listed, err := RuntimeStore(root).List()
	require.NoError(t, err)
	require.Len(t, listed, 1)
}

func TestWriteRecordReplacesWiderExistingRecord(t *testing.T) {
	root := t.TempDir()
	rec := NewRecord("127.0.0.1:4100", "k", "t", "")
	path, err := RuntimeStore(root).Write(rec) // kit publishes 0644
	require.NoError(t, err)
	require.NoError(t, os.Chmod(path, 0o644))

	_, err = WriteRecord(root, rec)
	require.NoError(t, err)
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

func TestWriteRecordRejectsEmptyAddress(t *testing.T) {
	_, err := WriteRecord(t.TempDir(), NewRecord("", "k", "t", ""))
	require.Error(t, err)
}
