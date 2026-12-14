package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSubstrateDefaultsLeaveIntakeAndMCPUnrestricted(t *testing.T) {
	t.Parallel()
	cfg, err := Load(privateTestConfigDir(t))
	require.NoError(t, err)
	require.False(t, cfg.Substrate.Enabled)
	require.Nil(t, cfg.Substrate.MCPToolAllowlist())
	require.NoError(t, cfg.Validate())
}

func TestSubstrateLoadsAllowlist(t *testing.T) {
	t.Parallel()
	dir := privateTestConfigDir(t)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "config.toml"),
		[]byte("[substrate]\nenabled = true\nmcp_tools = [\"search_documents\", \"get_document\"]\n"), 0o600))
	cfg, err := Load(dir)
	require.NoError(t, err)
	require.NoError(t, cfg.Validate())
	require.True(t, cfg.Substrate.Enabled)
	require.Equal(t, []string{"search_documents", "get_document"}, cfg.Substrate.MCPToolAllowlist())

	web, err := LoadSubstrate(dir)
	require.NoError(t, err)
	require.Equal(t, cfg.Substrate, web)
}

func TestSubstrateWithoutAllowlistFailsClosed(t *testing.T) {
	t.Parallel()
	c := Default()
	c.Substrate = SubstrateConfig{Enabled: true}
	require.NoError(t, c.Validate())
	allowed := c.Substrate.MCPToolAllowlist()
	require.NotNil(t, allowed, "enabled substrate mode never means every tool")
	require.Empty(t, allowed)
}

func TestSubstrateRejectsUnsafeConfiguration(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name    string
		mutate  func(*Config)
		message string
	}{
		{"allowlist without mode", func(c *Config) { c.Substrate.MCPTools = []string{"get_document"} }, "mcp_tools requires enabled"},
		{"empty name", func(c *Config) { c.Substrate = SubstrateConfig{Enabled: true, MCPTools: []string{""}} }, "mcp_tools"},
		{"bad characters", func(c *Config) { c.Substrate = SubstrateConfig{Enabled: true, MCPTools: []string{"Get-Document"}} }, "mcp_tools"},
		{"too long", func(c *Config) {
			c.Substrate = SubstrateConfig{Enabled: true, MCPTools: []string{strings.Repeat("a", 65)}}
		}, "mcp_tools"},
		{"duplicate", func(c *Config) {
			c.Substrate = SubstrateConfig{Enabled: true, MCPTools: []string{"get_document", "get_document"}}
		}, "duplicated"},
		{"too many", func(c *Config) {
			names := make([]string, 0, MaxSubstrateMCPTools+1)
			for i := range MaxSubstrateMCPTools + 1 {
				names = append(names, "tool_"+strings.Repeat("a", i/26)+string(rune('a'+i%26)))
			}
			c.Substrate = SubstrateConfig{Enabled: true, MCPTools: names}
		}, "at most"},
		{"watch folders", func(c *Config) {
			c.Substrate.Enabled = true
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

func TestSubstrateRejectsUnknownKeys(t *testing.T) {
	t.Parallel()
	dir := privateTestConfigDir(t)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "config.toml"), []byte("[substrate]\nenable = true\n"), 0o600))
	_, err := Load(dir)
	require.ErrorContains(t, err, "unknown key")
	_, err = LoadSubstrate(dir)
	require.ErrorContains(t, err, "unknown key")
}
