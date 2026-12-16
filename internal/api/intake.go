package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"
)

// IntakeDisabledCode is the stable problem code for a request that
// [intake] api_only refuses because Docbank's own intake is switched off.
const IntakeDisabledCode = "intake_disabled"

// intakePrefixes name route trees whose every method brings content
// into the vault from outside the API caller: server-side path
// ingest, push sources, mailbox and EML import, load-file package import, photo
// folder import, and the browser upload socket.
var intakePrefixes = []string{
	"/api/v1/ingest",
	"/api/v1/push",
	"/api/v1/mailbox",
	"/api/v1/packages/containers",
	"/api/v1/packages/preflights",
	"/api/v1/packages/imports",
	"/api/v1/photos/imports",
	"/api/v1/photos/checkouts",
	"/api/v1/photos/browser-imports",
	webUploadSocketPath,
}

// intakeRefused reports whether [intake] api_only refuses the request.
// Plain uploads stay open as the API publication path; only an
// upload that carries URL-fetch evidence, which only a built-in fetch sends,
// is intake. Watched folders are configuration, so saving one is refused.
func intakeRefused(r *http.Request) bool {
	path := r.URL.Path
	for _, prefix := range intakePrefixes {
		if path == prefix || strings.HasPrefix(path, prefix+"/") {
			return true
		}
	}
	switch {
	case path == "/api/v1/uploads":
		return r.Method == http.MethodPost && r.Header.Get("X-Docbank-Url-Fetch") != ""
	case path == "/api/v1/settings/watches":
		return r.Method != http.MethodGet && r.Method != http.MethodHead
	}
	return false
}

// intakeMiddleware refuses built-in intake with a typed 403 problem. It
// runs after authentication, so an unauthenticated caller learns nothing.
func intakeMiddleware(next http.Handler, enabled bool) http.Handler {
	if !enabled {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if intakeRefused(r) {
			rejectUpload(w, NewError(http.StatusForbidden, IntakeDisabledCode,
				"[intake] api_only disables Docbank's own intake; publish content through the API"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// RestrictionsStatus reports the daemon's effective intake and MCP limits.
type RestrictionsStatus struct {
	IntakeAPIOnly bool `json:"intake_api_only"`
	// MCPToolsLimited is true when [mcp] tools is set, even to an empty list
	// that offers no tool.
	MCPToolsLimited bool `json:"mcp_tools_limited"`
	// MCPTools lists the only MCP tools offered. It is omitted when
	// MCPToolsLimited is false, because every tool stays available.
	MCPTools []string `json:"mcp_tools,omitempty"`
}

func registerRestrictionsRoute(api huma.API, d Deps) {
	type output struct{ Body RestrictionsStatus }
	huma.Register(api, huma.Operation{
		OperationID: "getRestrictions", Method: http.MethodGet, Path: "/api/v1/restrictions",
		Summary: "Report whether intake is API-only and which MCP tools are offered",
	}, func(context.Context, *struct{}) (*output, error) {
		return &output{Body: RestrictionsStatus{
			IntakeAPIOnly:   d.Cfg.Intake.APIOnly,
			MCPToolsLimited: d.Cfg.MCP.Tools != nil,
			MCPTools:        d.Cfg.MCP.Tools,
		}}, nil
	})
}
