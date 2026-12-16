package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRestrictionsDefaultToUnrestricted(t *testing.T) {
	t.Parallel()
	cfg, err := Load(privateTestConfigDir(t))
	require.NoError(t, err)
	require.False(t, cfg.Intake.APIOnly)
	require.Nil(t, cfg.MCP.Tools, "an unset list means every tool")
	require.NoError(t, cfg.Validate())
}

// TestIntakeAndMCPToolsWorkAlone loads each control by itself and both
// together.
func TestIntakeAndMCPToolsWorkAlone(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name     string
		toml     string
		apiOnly  bool
		tools    []string
		toolsSet bool
	}{
		{"neither", "", false, nil, false},
		{"intake only", "[intake]\napi_only = true\n", true, nil, false},
		{"tools only", "[mcp]\ntools = [\"search_documents\", \"get_document\"]\n", false, []string{"search_documents", "get_document"}, true},
		{"empty tools offer none", "[mcp]\ntools = []\n", false, []string{}, true},
		{"both", "[intake]\napi_only = true\n[mcp]\ntools = [\"get_document\"]\n", true, []string{"get_document"}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			dir := privateTestConfigDir(t)
			require.NoError(t, os.WriteFile(filepath.Join(dir, "config.toml"), []byte(test.toml), 0o600))
			cfg, err := Load(dir)
			require.NoError(t, err)
			require.NoError(t, cfg.Validate())
			require.Equal(t, test.apiOnly, cfg.Intake.APIOnly)
			require.Equal(t, test.toolsSet, cfg.MCP.Tools != nil)
			require.Equal(t, test.tools, cfg.MCP.Tools)

			tools, err := LoadMCPTools(dir)
			require.NoError(t, err)
			require.Equal(t, test.tools, tools)
		})
	}
}

func TestRestrictionsRejectUnsafeConfiguration(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name    string
		mutate  func(*Config)
		message string
	}{
		{"empty name", func(c *Config) { c.MCP.Tools = []string{""} }, "[mcp] tools"},
		{"bad characters", func(c *Config) { c.MCP.Tools = []string{"Get-Document"} }, "[mcp] tools"},
		{"too long", func(c *Config) { c.MCP.Tools = []string{strings.Repeat("a", 65)} }, "[mcp] tools"},
		{"duplicate", func(c *Config) { c.MCP.Tools = []string{"get_document", "get_document"} }, "duplicated"},
		{"too many", func(c *Config) {
			names := make([]string, 0, MaxMCPTools+1)
			for i := range MaxMCPTools + 1 {
				names = append(names, "tool_"+strings.Repeat("a", i/26)+string(rune('a'+i%26)))
			}
			c.MCP.Tools = names
		}, "at most"},
		{"watch folders", func(c *Config) {
			c.Intake.APIOnly = true
			c.Watches = []WatchConfig{{Name: "inbox", Source: "/tmp/inbox", Destination: "/inbox"}}
		}, "[[watch]]"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			c := Default()
			test.mutate(&c)
			err := c.Validate()
			require.Error(t, err)
			require.Contains(t, err.Error(), test.message)
		})
	}
}

func TestRestrictionsRejectUnknownKeys(t *testing.T) {
	t.Parallel()
	dir := privateTestConfigDir(t)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "config.toml"), []byte("[intake]\napi_only_typo = true\n"), 0o600))
	_, err := Load(dir)
	require.ErrorContains(t, err, "unknown key")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "config.toml"), []byte("[mcp]\ntool = []\n"), 0o600))
	_, err = LoadMCPTools(dir)
	require.ErrorContains(t, err, "unknown key")
}
