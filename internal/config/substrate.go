package config

import (
	"errors"
	"fmt"
	"regexp"
)

// MaxSubstrateMCPTools bounds the [substrate] mcp_tools allowlist.
const MaxSubstrateMCPTools = 128

var substrateToolNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// SubstrateConfig selects substrate mode for a consumer that owns document
// qualification. The consumer reaches Docbank only through its HTTP API, so
// Docbank's own intake is switched off and the MCP surface shrinks to the
// tools the operator names. Unset, nothing changes.
type SubstrateConfig struct {
	// Enabled refuses watched folders, push, server-path ingest, mailbox and
	// package import, URL fetch, and browser uploads.
	Enabled bool `toml:"enabled"`
	// MCPTools names the only MCP tools the daemon and `docbank mcp` offer in
	// substrate mode. Substrate mode with an empty list offers none.
	MCPTools []string `toml:"mcp_tools"`
}

// MCPToolAllowlist returns the MCP tool names a substrate vault exposes, or
// nil when substrate mode is off and every tool stays available. An enabled
// vault without names returns an empty non-nil list so it fails closed.
func (s SubstrateConfig) MCPToolAllowlist() []string {
	if !s.Enabled {
		return nil
	}
	return append([]string{}, s.MCPTools...)
}

// LoadSubstrate reads substrate policy, checking only [substrate].
func LoadSubstrate(root string) (SubstrateConfig, error) {
	c := Default()
	if err := parseSections(root, map[string]any{"substrate": &c.Substrate}); err != nil {
		return SubstrateConfig{}, err
	}
	if err := validateSubstrate(c); err != nil {
		return SubstrateConfig{}, err
	}
	return c.Substrate, nil
}

// validateSubstrate checks [substrate] and its interaction with watched
// folders. LoadSubstrate reads no [[watch]] tables, so only a full Validate
// can hit the watch check.
func validateSubstrate(c Config) error {
	s := c.Substrate
	if !s.Enabled && len(s.MCPTools) > 0 {
		return errors.New("[substrate] mcp_tools requires enabled = true")
	}
	if len(s.MCPTools) > MaxSubstrateMCPTools {
		return fmt.Errorf("[substrate] mcp_tools lists at most %d tools", MaxSubstrateMCPTools)
	}
	seen := make(map[string]struct{}, len(s.MCPTools))
	for _, name := range s.MCPTools {
		if !substrateToolNamePattern.MatchString(name) {
			return fmt.Errorf("[substrate] mcp_tools entry %q must be a tool name of 1-64 lowercase letters, digits, or underscores", name)
		}
		if _, dup := seen[name]; dup {
			return fmt.Errorf("[substrate] mcp_tools entry %q is duplicated", name)
		}
		seen[name] = struct{}{}
	}
	if s.Enabled && len(c.Watches) > 0 {
		return errors.New("[substrate] enabled disables watched folders; remove every [[watch]] table")
	}
	return nil
}
