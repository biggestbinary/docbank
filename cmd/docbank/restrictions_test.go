package main

import (
	"encoding/json/v2"
	"fmt"
	"net/http"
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
	}{
		{"both", `{"intake_api_only":true,"mcp_tools_limited":true,"mcp_tools":["search_documents","get_document"]}`,
			restrictions{Readable: true, IntakeAPIOnly: true, MCPToolsLimited: true, MCPTools: []string{"search_documents", "get_document"}}},
		{"intake only", `{"intake_api_only":true,"mcp_tools_limited":false}`,
			restrictions{Readable: true, IntakeAPIOnly: true}},
		{"empty tool list", `{"intake_api_only":false,"mcp_tools_limited":true}`,
			restrictions{Readable: true, MCPToolsLimited: true}},
		{"neither", `{"intake_api_only":false,"mcp_tools_limited":false}`, restrictions{Readable: true}},
	} {
		t.Run(test.name, func(t *testing.T) {
			setupFakeDaemon(t, fakeRestrictions(test.body))
			require.Equal(t, test.want, statusRestrictions(t))
		})
	}
}
