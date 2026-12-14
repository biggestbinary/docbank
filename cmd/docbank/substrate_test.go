package main

import (
	"encoding/json/v2"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"go.kenn.io/docbank/internal/config"
)

func TestCheckSubstrateMCPToolsRejectsUnknownNames(t *testing.T) {
	t.Parallel()
	require.NoError(t, checkSubstrateMCPTools(config.SubstrateConfig{}))
	require.NoError(t, checkSubstrateMCPTools(config.SubstrateConfig{Enabled: true, MCPTools: []string{"search_documents", "start_processing"}}))
	err := checkSubstrateMCPTools(config.SubstrateConfig{Enabled: true, MCPTools: []string{"search_documents", "serch_documents"}})
	require.ErrorContains(t, err, `"serch_documents" is not a Docbank MCP tool`)
}

func TestDaemonStatusReportsSubstrateMode(t *testing.T) {
	setupFakeDaemon(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/substrate" {
			_, _ = fmt.Fprint(w, `{"enabled":true,"mcp_tools":["search_documents","get_document"]}`)
			return
		}
		_, _ = fmt.Fprint(w, `{"state":"off","active":false,"provider":"","download_bytes":0,"restart_required":false}`)
	})
	out, err := runCLI(t, "daemon", "status", "--json")
	require.NoError(t, err)
	var result struct {
		Substrate substrateStatus `json:"substrate"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &result))
	require.Equal(t, substrateStatus{State: "on", MCPTools: []string{"search_documents", "get_document"}}, result.Substrate)

	out, err = runCLI(t, "daemon", "status")
	require.NoError(t, err)
	require.Contains(t, out, "substrate mode: on; built-in intake disabled; MCP tools: search_documents, get_document")
}

func TestDaemonStatusReportsSubstrateModeOff(t *testing.T) {
	setupFakeDaemon(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/substrate" {
			_, _ = fmt.Fprint(w, `{"enabled":false}`)
			return
		}
		_, _ = fmt.Fprint(w, `{"state":"off","active":false,"provider":"","download_bytes":0,"restart_required":false}`)
	})
	out, err := runCLI(t, "daemon", "status", "--json")
	require.NoError(t, err)
	var result struct {
		Substrate substrateStatus `json:"substrate"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &result))
	require.Equal(t, substrateStatus{State: "off"}, result.Substrate)

	out, err = runCLI(t, "daemon", "status")
	require.NoError(t, err)
	require.NotContains(t, out, "substrate")
}
