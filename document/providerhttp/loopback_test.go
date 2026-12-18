package providerhttp_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.kenn.io/docbank/document/providerhttp"
)

func TestLoopbackClientReachesOnlyTheLocalHost(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/moved" {
			http.Redirect(w, r, "/elsewhere", http.StatusFound)
			return
		}
		_, _ = io.WriteString(w, "local")
	}))
	defer server.Close()

	client, err := providerhttp.NewLoopbackClient(server.URL, time.Second)
	require.NoError(t, err)
	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL, nil)
	require.NoError(t, err)
	response, err := client.Do(request)
	require.NoError(t, err)
	body, _ := io.ReadAll(response.Body)
	require.NoError(t, response.Body.Close())
	assert.Equal(t, "local", string(body))

	request, err = http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL+"/moved", nil)
	require.NoError(t, err)
	redirected, err := client.Do(request)
	require.NoError(t, err)
	require.NoError(t, redirected.Body.Close())
	assert.Equal(t, http.StatusFound, redirected.StatusCode, "redirects are never followed")

	for _, endpoint := range []string{"http://192.0.2.1:5001", "http://example.com:5001", "http://127.0.0.1"} {
		_, err := providerhttp.NewLoopbackClient(endpoint, time.Second)
		assert.Error(t, err, endpoint)
	}
}
