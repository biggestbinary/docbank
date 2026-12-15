//go:build docbank_eval

package searchfloor

import (
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"encoding/json/v2"
	"math"
	"math/big"
	"net"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	embedModel      = "bartowski/granite-embedding-30m-english-GGUF:F16"
	embedDimensions = 384
)

// mt19937 is the Mersenne Twister Python's random module uses. Seeding it the
// way Python seeds a bytes value, and drawing Gaussians the way random.gauss
// does, reproduces the stand-in vectors of the Python eval this replaced, so
// its results carry over unchanged.
type mt19937 struct {
	state [624]uint32
	index int
	next  *float64 // cached second Gaussian of a pair
}

func newMT(seed []byte) *mt19937 {
	// Python 3 (version 2 seeding): bytes -> int of the bytes plus their SHA-512,
	// then init_by_array over the 32-bit little-endian words of that integer.
	sum := sha512.Sum512(seed)
	value := new(big.Int).SetBytes(append(append([]byte{}, seed...), sum[:]...))
	words := (max(value.BitLen(), 1)-1)/32 + 1
	buf := value.FillBytes(make([]byte, words*4))
	key := make([]uint32, words)
	for i := range key {
		key[i] = binary.BigEndian.Uint32(buf[len(buf)-4*(i+1):])
	}
	m := &mt19937{}
	m.initGenrand(19650218)
	i, j := 1, 0
	for k := max(624, len(key)); k > 0; k-- {
		m.state[i] = (m.state[i] ^ ((m.state[i-1] ^ (m.state[i-1] >> 30)) * 1664525)) + key[j] + uint32(j)
		i++
		j++
		if i >= 624 {
			m.state[0] = m.state[623]
			i = 1
		}
		if j >= len(key) {
			j = 0
		}
	}
	for k := 623; k > 0; k-- {
		m.state[i] = (m.state[i] ^ ((m.state[i-1] ^ (m.state[i-1] >> 30)) * 1566083941)) - uint32(i)
		i++
		if i >= 624 {
			m.state[0] = m.state[623]
			i = 1
		}
	}
	m.state[0] = 0x80000000
	m.index = 624
	return m
}

func (m *mt19937) initGenrand(seed uint32) {
	m.state[0] = seed
	for i := 1; i < 624; i++ {
		m.state[i] = 1812433253*(m.state[i-1]^(m.state[i-1]>>30)) + uint32(i)
	}
	m.index = 624
}

func (m *mt19937) uint32() uint32 {
	if m.index >= 624 {
		for k := range 624 {
			y := (m.state[k] & 0x80000000) | (m.state[(k+1)%624] & 0x7fffffff)
			next := m.state[(k+397)%624] ^ (y >> 1)
			if y&1 != 0 {
				next ^= 0x9908b0df
			}
			m.state[k] = next
		}
		m.index = 0
	}
	y := m.state[m.index]
	m.index++
	y ^= y >> 11
	y ^= (y << 7) & 0x9d2c5680
	y ^= (y << 15) & 0xefc60000
	y ^= y >> 18
	return y
}

func (m *mt19937) float() float64 {
	a, b := m.uint32()>>5, m.uint32()>>6
	return (float64(a)*67108864 + float64(b)) / 9007199254740992
}

// gauss matches random.gauss(0, 1).
func (m *mt19937) gauss() float64 {
	if m.next != nil {
		z := *m.next
		m.next = nil
		return z
	}
	angle := m.float() * 2 * math.Pi
	radius := math.Sqrt(-2 * math.Log(1-m.float()))
	m.next = new(math.Sin(angle) * radius)
	return math.Cos(angle) * radius
}

// embedder is a stand-in embedding server. Each word has a fixed pseudo-random
// unit direction; a text is the normalized sum of its words. Synonym pairs
// share one direction, so a query written in synonyms still reaches its
// documents. It replaces the shared per-user embedding server, so the eval
// needs no model, network or download.
type embedder struct {
	canonical map[string]string
	mu        sync.Mutex
	cache     map[string][]float64
	gate      atomic.Pointer[chan struct{}] // non-nil: requests wait until it closes
	requests  atomic.Int64
}

func newEmbedder(synonyms [][2]string) *embedder {
	e := &embedder{canonical: map[string]string{}, cache: map[string][]float64{}}
	for _, pair := range synonyms {
		e.canonical[pair[1]] = pair[0]
	}
	return e
}

func (e *embedder) word(w string) []float64 {
	if canonical, ok := e.canonical[w]; ok {
		w = canonical
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if vector, ok := e.cache[w]; ok {
		return vector
	}
	seed := sha256.Sum256([]byte(w))
	rng := newMT(seed[:])
	vector := make([]float64, embedDimensions)
	for i := range vector {
		vector[i] = rng.gauss()
	}
	e.cache[w] = vector
	return vector
}

var (
	wordPattern   = regexp.MustCompile(`[a-z]+`)
	promptPattern = regexp.MustCompile(`^search_(document|query): `)
)

func (e *embedder) vector(text string) []float64 {
	total := make([]float64, embedDimensions)
	for _, w := range wordPattern.FindAllString(promptPattern.ReplaceAllString(strings.ToLower(text), ""), -1) {
		for i, x := range e.word(w) {
			total[i] += x
		}
	}
	var sum float64
	for _, x := range total {
		sum += x * x
	}
	norm := math.Sqrt(sum)
	if norm == 0 {
		norm = 1
	}
	for i := range total {
		total[i] /= norm
	}
	return total
}

// hold makes embedding requests wait until the returned release is called.
func (e *embedder) hold() (release func()) {
	gate := make(chan struct{})
	e.gate.Store(&gate)
	return func() {
		if e.gate.CompareAndSwap(&gate, nil) {
			close(gate)
		}
	}
}

func (e *embedder) handler() http.Handler {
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
		e.requests.Add(1)
		if gate := e.gate.Load(); gate != nil {
			select {
			case <-*gate:
			case <-r.Context().Done():
				return
			}
		}
		data := make([]map[string]any, len(request.Input))
		for i, text := range request.Input {
			data[i] = map[string]any{"object": "embedding", "index": i, "embedding": e.vector(text)}
		}
		reply(w, map[string]any{"object": "list", "model": embedModel, "data": data})
	})
	return mux
}

// serve starts the stand-in on a loopback port and returns its address.
func (e *embedder) serve(ctx context.Context) (addr string, stop func(), err error) {
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	server := &http.Server{Handler: e.handler(), ReadHeaderTimeout: time.Minute}
	go func() { _ = server.Serve(listener) }()
	return listener.Addr().String(), func() { _ = server.Close() }, nil
}
