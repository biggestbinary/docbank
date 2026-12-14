package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"
)

// IntakeDisabledCode is the stable problem code for a request that substrate
// mode refuses because Docbank's own intake is switched off.
const IntakeDisabledCode = "intake_disabled"

// substrateIntakePrefixes name route trees whose every method brings content
// into the vault from outside the consuming application: server-side path
// ingest, push sources, mailbox and EML import, load-file package import, photo
// folder import, and the browser upload socket.
var substrateIntakePrefixes = []string{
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

// substrateRefuses reports whether substrate mode refuses the request.
// Uploads stay open as the consuming application's publication path; only an
// upload that carries URL-fetch evidence, which only a built-in fetch sends,
// is intake. Watched folders are configuration, so saving one is refused.
func substrateRefuses(r *http.Request) bool {
	path := r.URL.Path
	for _, prefix := range substrateIntakePrefixes {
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

// substrateMiddleware refuses built-in intake with a typed 403 problem. It
// runs after authentication, so an unauthenticated caller learns nothing.
func substrateMiddleware(next http.Handler, enabled bool) http.Handler {
	if !enabled {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if substrateRefuses(r) {
			rejectUpload(w, NewError(http.StatusForbidden, IntakeDisabledCode,
				"substrate mode disables Docbank's own intake; publish content through the consuming application"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// SubstrateStatus reports the daemon's effective substrate policy.
type SubstrateStatus struct {
	Enabled bool `json:"enabled"`
	// MCPTools lists the only MCP tools offered. It is omitted when substrate
	// mode is off, because every tool stays available.
	MCPTools []string `json:"mcp_tools,omitempty"`
}

func registerSubstrateRoute(api huma.API, d Deps) {
	type output struct{ Body SubstrateStatus }
	huma.Register(api, huma.Operation{
		OperationID: "getSubstrateStatus", Method: http.MethodGet, Path: "/api/v1/substrate",
		Summary: "Report whether substrate mode disables built-in intake and which MCP tools it offers",
	}, func(context.Context, *struct{}) (*output, error) {
		return &output{Body: SubstrateStatus{
			Enabled: d.Cfg.Substrate.Enabled, MCPTools: d.Cfg.Substrate.MCPToolAllowlist(),
		}}, nil
	})
}
