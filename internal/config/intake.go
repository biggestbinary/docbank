package config

import (
	"errors"
	"fmt"
	"regexp"
)

// MaxMCPTools bounds the [mcp] tools allowlist.
const MaxMCPTools = 128

var mcpToolNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// IntakeConfig controls Docbank's own intake. Unset, nothing changes.
type IntakeConfig struct {
	// APIOnly refuses watched folders, push, server-path ingest, mailbox and
	// package import, URL fetch, and browser uploads. Content then enters the
	// vault only through plain API uploads.
	APIOnly bool `toml:"api_only"`
}

// LoadMCPTools reads the [mcp] tools allowlist, checking only [mcp]. A nil
// result means every tool stays available; an empty non-nil list offers none.
func LoadMCPTools(root string) ([]string, error) {
	c := Default()
	if err := parseSections(root, map[string]any{"mcp": &c.MCP}); err != nil {
		return nil, err
	}
	if err := validateMCPTools(c.MCP.Tools); err != nil {
		return nil, err
	}
	return c.MCP.Tools, nil
}

// validateMCPTools checks the [mcp] tools allowlist names.
func validateMCPTools(tools []string) error {
	if len(tools) > MaxMCPTools {
		return fmt.Errorf("[mcp] tools lists at most %d tools", MaxMCPTools)
	}
	seen := make(map[string]struct{}, len(tools))
	for _, name := range tools {
		if !mcpToolNamePattern.MatchString(name) {
			return fmt.Errorf("[mcp] tools entry %q must be a tool name of 1-64 lowercase letters, digits, or underscores", name)
		}
		if _, dup := seen[name]; dup {
			return fmt.Errorf("[mcp] tools entry %q is duplicated", name)
		}
		seen[name] = struct{}{}
	}
	return nil
}

// validateIntake checks [intake] against watched folders, which a full Validate
// sees and a partial loader does not.
func validateIntake(c Config) error {
	if c.Intake.APIOnly && len(c.Watches) > 0 {
		return errors.New("[intake] api_only disables watched folders; remove every [[watch]] table")
	}
	return nil
}
