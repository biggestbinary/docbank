package main

import (
	"encoding/json/v2"
	"fmt"
	"net/http"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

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

// TestDaemonStatusJSONReadsBothEndpointsOnOneConnection checks that the two
// status reads share one proven socket.
func TestDaemonStatusJSONReadsBothEndpointsOnOneConnection(t *testing.T) {
	var mu sync.Mutex
	remotes := map[string]bool{}
	var reads int
	setupFakeDaemon(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		remotes[r.RemoteAddr] = true
		reads++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/substrate" {
			_, _ = fmt.Fprint(w, `{"enabled":false}`)
			return
		}
		_, _ = fmt.Fprint(w, `{"state":"off","active":false,"provider":"","download_bytes":0,"restart_required":false}`)
	})
	_, err := runCLI(t, "daemon", "status", "--json")
	require.NoError(t, err)
	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, 2, reads, "both status endpoints are read")
	require.Len(t, remotes, 1, "both reads use one connection")
}
