package main

import (
	"encoding/json/v2"
	"fmt"
	"net/http"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

const statusOffJSON = `{"state":"off","active":false,"provider":"","download_bytes":0,"restart_required":false}`

func fakeRestrictions(restrictionsBody string) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/restrictions" {
			_, _ = fmt.Fprint(w, restrictionsBody)
			return
		}
		_, _ = fmt.Fprint(w, statusOffJSON)
	}
}

func statusRestrictions(t *testing.T) restrictions {
	t.Helper()
	out, err := runCLI(t, "daemon", "status", "--json")
	require.NoError(t, err)
	var result struct {
		Restrictions restrictions `json:"restrictions"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &result))
	return result.Restrictions
}

func TestDaemonStatusReportsRestrictions(t *testing.T) {
	for _, test := range []struct {
		name, body string
		want       restrictions
		text       []string
		absent     []string
	}{
		{"both", `{"intake_api_only":true,"mcp_tools_limited":true,"mcp_tools":["search_documents","get_document"]}`,
			restrictions{Readable: true, IntakeAPIOnly: true, MCPToolsLimited: true, MCPTools: []string{"search_documents", "get_document"}},
			[]string{"intake: API only; built-in intake disabled", "MCP tools: search_documents, get_document"}, nil},
		{"intake only", `{"intake_api_only":true,"mcp_tools_limited":false}`,
			restrictions{Readable: true, IntakeAPIOnly: true},
			[]string{"intake: API only"}, []string{"MCP tools"}},
		{"tools only", `{"intake_api_only":false,"mcp_tools_limited":true,"mcp_tools":["get_document"]}`,
			restrictions{Readable: true, MCPToolsLimited: true, MCPTools: []string{"get_document"}},
			[]string{"MCP tools: get_document"}, []string{"intake:"}},
		{"empty list", `{"intake_api_only":false,"mcp_tools_limited":true}`,
			restrictions{Readable: true, MCPToolsLimited: true},
			[]string{"MCP tools: none"}, []string{"intake:"}},
		{"neither", `{"intake_api_only":false,"mcp_tools_limited":false}`,
			restrictions{Readable: true}, nil, []string{"intake:", "MCP tools"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			setupFakeDaemon(t, fakeRestrictions(test.body))
			require.Equal(t, test.want, statusRestrictions(t))
			out, err := runCLI(t, "daemon", "status")
			require.NoError(t, err)
			for _, want := range test.text {
				require.Contains(t, out, want)
			}
			for _, absent := range test.absent {
				require.NotContains(t, out, absent)
			}
		})
	}
}

// TestDaemonStatusJSONReadsBothEndpointsOnOneConnection checks that the two
// status reads share one proven socket.
func TestDaemonStatusJSONReadsBothEndpointsOnOneConnection(t *testing.T) {
	var mu sync.Mutex
	remotes := map[string]bool{}
	var reads int
	inner := fakeRestrictions(`{"intake_api_only":false,"mcp_tools_limited":false}`)
	setupFakeDaemon(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		remotes[r.RemoteAddr] = true
		reads++
		mu.Unlock()
		inner(w, r)
	})
	_, err := runCLI(t, "daemon", "status", "--json")
	require.NoError(t, err)
	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, 2, reads, "both status endpoints are read")
	require.Len(t, remotes, 1, "both reads use one connection")
}
