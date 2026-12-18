package main

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"go.kenn.io/docbank/internal/config"
)

func TestLocalLayoutProfileSendsTheConfiguredAPIKey(t *testing.T) {
	keys := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		keys <- request.Header.Get("X-Api-Key")
		response.Header().Set("Content-Type", "application/json")
		_, _ = response.Write([]byte(`{"status":"ok"}`))
	}))
	defer server.Close()
	t.Setenv("DOCBANK_TEST_LAYOUT_KEY", "synthetic-key")

	_, err := localLayoutProfile(t.Context(), &config.LocalLayoutConfig{
		Engine: config.LocalLayoutEngineDoclingServe, Endpoint: server.URL, APIKeyEnv: "DOCBANK_TEST_LAYOUT_KEY",
	}, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	require.Equal(t, "synthetic-key", <-keys)
}
