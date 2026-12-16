package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.kenn.io/docbank/internal/api"
	"go.kenn.io/docbank/internal/config"
)

func apiOnlyServer(t *testing.T) *httptest.Server {
	t.Helper()
	ts, _ := newTestServer(t, func(d *api.Deps) {
		d.Cfg.Intake = config.IntakeConfig{APIOnly: true}
	})
	return ts
}

func TestAPIOnlyRefusesBuiltInIntakeWithATypedError(t *testing.T) {
	t.Parallel()
	ts := apiOnlyServer(t)
	for _, route := range []struct{ method, path string }{
		{http.MethodPost, "/api/v1/ingest"},
		{http.MethodPost, "/api/v1/ingest/stream"},
		{http.MethodPost, "/api/v1/ingest/preflight"},
		{http.MethodGet, "/api/v1/push/sources?push_name=laptop"},
		{http.MethodPost, "/api/v1/push/uploads"},
		{http.MethodPost, "/api/v1/mailbox/containers"},
		{http.MethodPost, "/api/v1/mailbox/transfers"},
		{http.MethodPost, "/api/v1/mailbox/jobs"},
		{http.MethodPost, "/api/v1/packages/containers"},
		{http.MethodPost, "/api/v1/packages/preflights"},
		{http.MethodPost, "/api/v1/packages/imports"},
		{http.MethodPost, "/api/v1/photos/imports"},
		{http.MethodPost, "/api/v1/photos/checkouts"},
		{http.MethodGet, "/api/daemon/web-upload"},
		{http.MethodPost, "/api/v1/settings/watches"},
		{http.MethodPut, "/api/v1/settings/watches"},
		{http.MethodDelete, "/api/v1/settings/watches"},
	} {
		resp, body := do(t, ts, route.method, route.path, nil, nil)
		assert.Equal(t, http.StatusForbidden, resp.StatusCode, route.method+" "+route.path+": "+body)
		assert.Contains(t, body, `"code":"intake_disabled"`, route.method+" "+route.path)
	}
}

func TestAPIOnlyRefusesURLFetchUploadsButKeepsPlainUploads(t *testing.T) {
	t.Parallel()
	ts := apiOnlyServer(t)
	fetched := uploadRequest{
		name: "page.txt", content: []byte("synthetic fetched bytes"), parentPath: "/inbox",
		urlFetch: `{"version":1,"requested_url":"https://example.test/page.txt","final_url":"https://example.test/page.txt"}`,
	}
	fetched.expectedHash, fetched.expectedSize = uploadIdentity(fetched.content), int64(len(fetched.content))
	resp, body := sendUpload(t, ts.URL, ts.Client(), 0, fetched)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode, body)
	assert.Contains(t, body, `"code":"intake_disabled"`)

	plain := uploadRequest{name: "note.txt", content: []byte("synthetic published bytes"), parentPath: "/published"}
	plain.expectedHash, plain.expectedSize = uploadIdentity(plain.content), int64(len(plain.content))
	resp, body = sendUpload(t, ts.URL, ts.Client(), 0, plain)
	assert.Equal(t, http.StatusCreated, resp.StatusCode, body)
}

func TestAPIOnlyKeepsReadsAndWatchSettingsReadable(t *testing.T) {
	t.Parallel()
	ts := apiOnlyServer(t)
	for _, path := range []string{"/api/v1/info", "/api/v1/watches", "/api/v1/settings/watches"} {
		resp, body := get(t, ts, path, nil)
		assert.Equal(t, http.StatusOK, resp.StatusCode, path+": "+body)
	}
}

func restrictionsFor(t *testing.T, mutate func(*api.Deps)) api.RestrictionsStatus {
	t.Helper()
	ts, _ := newTestServer(t, mutate)
	resp, body := get(t, ts, "/api/v1/restrictions", nil)
	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	var status api.RestrictionsStatus
	require.NoError(t, json.Unmarshal([]byte(body), &status))
	return status
}

func TestRestrictionsReportEachControlAlone(t *testing.T) {
	t.Parallel()
	assert.Equal(t, api.RestrictionsStatus{}, restrictionsFor(t, nil))
	assert.Equal(t, api.RestrictionsStatus{IntakeAPIOnly: true}, restrictionsFor(t, func(d *api.Deps) {
		d.Cfg.Intake.APIOnly = true
	}))
	assert.Equal(t, api.RestrictionsStatus{MCPToolsLimited: true, MCPTools: []string{"search_documents"}}, restrictionsFor(t, func(d *api.Deps) {
		d.Cfg.MCP.Tools = []string{"search_documents"}
	}))
	assert.Equal(t, api.RestrictionsStatus{MCPToolsLimited: true}, restrictionsFor(t, func(d *api.Deps) {
		d.Cfg.MCP.Tools = []string{}
	}), "an empty list is limited: it offers no tool")
	assert.Equal(t, api.RestrictionsStatus{IntakeAPIOnly: true, MCPToolsLimited: true, MCPTools: []string{"get_document"}}, restrictionsFor(t, func(d *api.Deps) {
		d.Cfg.Intake.APIOnly = true
		d.Cfg.MCP.Tools = []string{"get_document"}
	}))
}

func TestMCPToolsAloneKeepIntakeOpen(t *testing.T) {
	t.Parallel()
	ts, _ := newTestServer(t, func(d *api.Deps) { d.Cfg.MCP.Tools = []string{"search_documents"} })
	resp, body := do(t, ts, http.MethodPost, "/api/v1/ingest/preflight", nil, map[string]any{"paths": []string{t.TempDir()}})
	assert.Equal(t, http.StatusOK, resp.StatusCode, body)
	assert.NotContains(t, body, "intake_disabled")
}

func TestAPIOnlyRequiresAuthenticationBeforeRefusing(t *testing.T) {
	t.Parallel()
	ts := apiOnlyServer(t)
	resp, body := do(t, ts, http.MethodPost, "/api/v1/ingest", map[string]string{"X-Api-Key": ""}, nil)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, body)
	assert.NotContains(t, body, "intake_disabled")
}

func TestDefaultsKeepIntakeOpen(t *testing.T) {
	t.Parallel()
	ts, _ := newTestServer(t, nil)
	resp, body := do(t, ts, http.MethodPost, "/api/v1/ingest/preflight", nil, map[string]any{"paths": []string{t.TempDir()}})
	assert.Equal(t, http.StatusOK, resp.StatusCode, body)
	assert.NotContains(t, body, "intake_disabled")

	resp, body = do(t, ts, http.MethodGet, "/api/v1/push/sources?push_name=laptop", nil, nil)
	assert.Equal(t, http.StatusOK, resp.StatusCode, body)
}
