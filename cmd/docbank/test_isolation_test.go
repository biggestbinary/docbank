package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"go.kenn.io/kit/embedlocal"

	"go.kenn.io/docbank/internal/config"
)

// hostHomeEnv carries the developer's real home directory into the isolated
// test process, for the toolchain and for the test that checks the isolation.
const hostHomeEnv = "DOCBANK_TEST_HOST_HOME"

// userDirectoryEnv lists the variables that locate the home and configuration
// directories a test daemon reads: ~/.kenn/embeddings (a running kennembed and
// the shared search-by-meaning choice) and the hosted provider list.
var userDirectoryEnv = []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "APPDATA"}

// isolateUserDirectories points the user directories at a new empty directory
// so that a developer's own services, choices and providers cannot change test
// results. Child test processes inherit the isolation. It returns the cleanup.
func isolateUserDirectories() (cleanup func(), err error) {
	if os.Getenv(hostHomeEnv) != "" {
		return func() {}, nil
	}
	host, err := os.UserHomeDir()
	if err != nil {
		host = "unknown"
	}
	dir, err := os.MkdirTemp("", "docbank-test-home-")
	if err != nil {
		return nil, fmt.Errorf("creating the isolated home directory: %w", err)
	}
	for name, value := range map[string]string{
		"HOME": dir, "USERPROFILE": dir,
		"XDG_CONFIG_HOME": filepath.Join(dir, ".config"), "APPDATA": filepath.Join(dir, "AppData"),
		config.ProviderConfigHomeEnv: filepath.Join(dir, "docbank-config"),
		hostHomeEnv:                  host,
	} {
		if err := os.Setenv(name, value); err != nil {
			return nil, err
		}
	}
	return func() {
		if err := os.RemoveAll(dir); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
	}, nil
}

// toolchainEnv returns the environment for go build: the isolated test home
// would send the module and build caches to an empty directory.
func toolchainEnv() []string {
	env := os.Environ()
	if host := os.Getenv(hostHomeEnv); host != "" && host != "unknown" {
		env = append(env, "HOME="+host, "USERPROFILE="+host)
	}
	return env
}

// A developer's own kennembed service, shared search-by-meaning choice and
// hosted providers live under their home directory or DOCBANK_CONFIG_HOME. Test
// daemons must not see them, or tests pass in CI and fail on a developer
// machine that runs docbank.
func TestTestProcessCannotSeeTheHostsUserDirectories(t *testing.T) {
	hostHome := os.Getenv(hostHomeEnv)
	require.NotEmpty(t, hostHome, "TestMain records the real home directory before isolating the process")
	home, err := os.UserHomeDir()
	require.NoError(t, err)
	require.NotEqual(t, hostHome, home)
	embeddings, err := embedlocal.DefaultDir()
	require.NoError(t, err)
	providers, err := config.DefaultHostedProviderStore()
	require.NoError(t, err)
	// The isolated home may itself sit under the real one when TMPDIR does, so
	// check that each location resolves inside the isolated home, not outside
	// the real one.
	for name, path := range map[string]string{"embeddings": embeddings, "hosted providers": providers.Path()} {
		rel, err := filepath.Rel(home, path)
		require.NoError(t, err)
		require.True(t, filepath.IsLocal(rel), "%s directory %s is outside the isolated home %s", name, path, home)
	}
}
