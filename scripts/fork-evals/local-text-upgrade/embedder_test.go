//go:build docbank_eval

package localtextupgrade

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json/v2"
	"math"
	"net"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/kenn-io/kennembed/embedserver"
	"go.kenn.io/kit/embedclient"
)

const (
	embedModel      = "bartowski/granite-embedding-30m-english-GGUF:F16"
	embedDimensions = 384
	serverModel     = "synthetic-text-model"
)

var (
	wordPattern   = regexp.MustCompile(`[a-z]+`)
	promptPattern = regexp.MustCompile(`^(search_(document|query): |title: none \| text: |task: search result \| query: )`)
)

// vector is the normalized sum of one fixed pseudo-random direction per word,
// so a query that shares a word with a document is close to it.
func vector(text string, dims int) []float32 {
	total := make([]float64, dims)
	for _, word := range wordPattern.FindAllString(promptPattern.ReplaceAllString(strings.ToLower(text), ""), -1) {
		for i := range total {
			sum := sha256.Sum256([]byte(word + ":" + string(rune('a'+i%26)) + ":" + string(rune('a'+i/26%26))))
			total[i] += float64(int64(binary.BigEndian.Uint64(sum[:8]))) / math.MaxInt64
		}
	}
	var norm float64
	for _, x := range total {
		norm += x * x
	}
	norm = math.Sqrt(norm)
	if norm == 0 {
		norm = 1
	}
	out := make([]float32, dims)
	for i, x := range total {
		out[i] = float32(x / norm)
	}
	return out
}

// sharedEmbedder stands in for the per-user local embedding server.
func sharedEmbedder() http.Handler {
	mux := http.NewServeMux()
	reply := func(w http.ResponseWriter, value any) {
		body, _ := json.Marshal(value)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}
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
			data[i] = map[string]any{"object": "embedding", "index": i, "embedding": vector(text, embedDimensions)}
		}
		reply(w, map[string]any{"object": "list", "model": embedModel, "data": data})
	})
	return mux
}

type serverBackend struct{}

func (serverBackend) Encode(_ context.Context, dims int, inputs []embedclient.Input) ([][]float32, error) {
	out := make([][]float32, len(inputs))
	for i, input := range inputs {
		out[i] = vector(input.Text, dims)
	}
	return out, nil
}

// serve starts a handler on a loopback port and returns its address.
func serve(ctx context.Context, handler http.Handler) (addr string, stop func(), err error) {
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	server := &http.Server{Handler: handler, ReadHeaderTimeout: time.Minute}
	go func() { _ = server.Serve(listener) }()
	return listener.Addr().String(), func() { _ = server.Close() }, nil
}

func embeddingServer() http.Handler {
	return embedserver.Handler(serverBackend{}, []string{serverModel})
}
