//go:build docbank_eval

package evalkit

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json/v2"
	"fmt"
	"math"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const (
	embedModel      = "bartowski/granite-embedding-30m-english-GGUF:F16"
	embedDimensions = 384
)

var (
	embedWords   = regexp.MustCompile(`[a-z]+`)
	embedPrompts = regexp.MustCompile(`^search_(document|query): `)
)

// vectorOf is a deterministic stand-in embedding: each word has a fixed
// pseudo-random direction, and a text is the normalized sum of its words.
func vectorOf(text string) []float64 {
	total := make([]float64, embedDimensions)
	for _, word := range embedWords.FindAllString(embedPrompts.ReplaceAllString(strings.ToLower(text), ""), -1) {
		seed := sha256.Sum256([]byte(word))
		rng := rand.New(rand.NewPCG( //nolint:gosec // deterministic synthetic vectors, not security-sensitive
			binary.BigEndian.Uint64(seed[:8]), binary.BigEndian.Uint64(seed[8:16])))
		for i := range total {
			total[i] += rng.NormFloat64()
		}
	}
	var sum float64
	for _, x := range total {
		sum += x * x
	}
	if norm := math.Sqrt(sum); norm != 0 {
		for i := range total {
			total[i] /= norm
		}
	}
	return total
}

// ServeEmbedder starts a loopback stand-in for the shared embedding server and
// registers its runtime record under the daemon's scratch home, so `processing
// local` finds it and installs no model and downloads nothing. Call it before
// the daemon starts. The server stops when the test ends.
func (d *Daemon) ServeEmbedder(t *testing.T) {
	t.Helper()
	reply := func(w http.ResponseWriter, value any) {
		body, _ := json.Marshal(value)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/ping", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, map[string]any{"ok": true, "service": "kit-embed", "version": "2", "pid": os.Getpid()})
	})
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, map[string]any{"models": []string{"nomic-embed-text", embedModel}})
	})
	mux.HandleFunc("POST /", func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Input []string `json:"input"`
		}
		if json.UnmarshalRead(r.Body, &request) != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		data := make([]map[string]any, len(request.Input))
		for i, text := range request.Input {
			data[i] = map[string]any{"object": "embedding", "index": i, "embedding": vectorOf(text)}
		}
		reply(w, map[string]any{"object": "list", "model": embedModel, "data": data})
	})
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	server := &http.Server{Handler: mux, ReadHeaderTimeout: time.Minute}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })

	dir := filepath.Join(d.UserHome, ".kenn", "embeddings")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	record, err := json.Marshal(map[string]any{"pid": os.Getpid(), "network": "tcp", "address": listener.Addr().String(),
		"service": "kit-embed", "version": "2", "started_at": "2026-01-01T00:00:00Z"})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, fmt.Sprintf("kit-embed.%d.json", os.Getpid())), record, 0o600))
}
