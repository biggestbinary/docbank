package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestLocalLayoutConfig(t *testing.T) {
	dir := privateTestConfigDir(t)
	cfg, err := Load(dir)
	require.NoError(t, err)
	require.Nil(t, cfg.LocalLayout, "the local layout profile is off until configured")

	require.NoError(t, os.WriteFile(filepath.Join(dir, "config.toml"), []byte(
		"[local_layout]\nengine = \"docling-serve\"\nendpoint = \"http://127.0.0.1:5001\"\napi_key_env = \"DOCLING_SERVE_API_KEY\"\n"), 0o600))
	cfg, err = Load(dir)
	require.NoError(t, err)
	require.Equal(t, &LocalLayoutConfig{Engine: "docling-serve", Endpoint: "http://127.0.0.1:5001", APIKeyEnv: "DOCLING_SERVE_API_KEY"}, cfg.LocalLayout)

	for name, layout := range map[string]LocalLayoutConfig{
		"unknown engine": {Engine: "other", Endpoint: "http://127.0.0.1:5001"},
		"remote host":    {Engine: "docling-serve", Endpoint: "http://192.0.2.1:5001"},
		"no port":        {Engine: "docling-serve", Endpoint: "http://127.0.0.1"},
		"path":           {Engine: "docling-serve", Endpoint: "http://127.0.0.1:5001/v1"},
		"bad key env":    {Engine: "docling-serve", Endpoint: "http://127.0.0.1:5001", APIKeyEnv: "BAD-NAME"},
	} {
		c := Default()
		c.LocalLayout = &layout
		require.Error(t, c.Validate(), name)
	}

	c := Default()
	c.ProcessingProfiles = map[string]ProcessingProfileConfig{LocalLayoutProfile: {}}
	require.ErrorContains(t, c.Validate(), "reserved")
}

func TestWatchCanRouteToTheConfiguredLocalLayoutProfile(t *testing.T) {
	c := Default()
	c.Watches = []WatchConfig{{Name: "scans", Source: t.TempDir(), Destination: "/scans", SettleTime: Duration(time.Second), ScanInterval: Duration(time.Second), Profile: LocalLayoutProfile}}
	require.ErrorContains(t, c.Validate(), "not defined", "the profile exists only once [local_layout] is set")

	c.LocalLayout = &LocalLayoutConfig{Engine: LocalLayoutEngineDoclingServe, Endpoint: "http://127.0.0.1:5001"}
	require.NoError(t, c.Validate())
}
