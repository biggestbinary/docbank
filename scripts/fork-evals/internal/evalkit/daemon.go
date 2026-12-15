//go:build docbank_eval

package evalkit

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// EnvBin names a prebuilt docbank binary to measure instead of building the
// checkout under test. A before run against a base commit sets it.
const EnvBin = "EVAL_BIN"

// APIKey is the fixed key every scratch daemon is configured with. It is
// synthetic and only ever guards a loopback daemon that lives for one run.
const APIKey = "synthetic-eval-key-0123456789abcdefghij"

// Legacy reports whether the run measures an explicitly supplied binary
// (EVAL_BIN), which may predate the feature under test. Only such a run may
// report a feature as unsupported; the checkout under test must always work.
func Legacy() bool { return os.Getenv(EnvBin) != "" }

// Binary returns the docbank binary to measure: $EVAL_BIN when set, else a
// build of the checkout under test with the fts5 tag.
func Binary(t *testing.T) string {
	t.Helper()
	if bin := os.Getenv(EnvBin); bin != "" {
		return bin
	}
	name := "docbank"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	bin := filepath.Join(t.TempDir(), name)
	cmd := exec.CommandContext(t.Context(), "go", "build", "-tags", "fts5", "-o", bin, "go.kenn.io/docbank/cmd/docbank")
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "build docbank: %s", out)
	return bin
}

// Daemon is a scratch vault served by one real docbank daemon. It is
// black-box: it drives the built binary over its CLI, HTTP API and MCP server.
type Daemon struct {
	Bin      string
	Home     string // vault directory (DOCBANK_HOME)
	UserHome string // HOME of the daemon and its clients
	Env      []string
	Addr     string
	hasKey   bool
}

// DaemonOptions tune a scratch daemon.
type DaemonOptions struct {
	// Config is written to config.toml in the vault before the first start.
	Config string
	// NoAPIKey leaves the key unconfigured, so the daemon makes its own.
	NoAPIKey bool
}

// NewDaemon prepares a private scratch vault path under t.TempDir(). The daemon
// creates the vault directory itself unless a Config needs it earlier. It does
// not start the daemon. Parent DOCBANK_* settings never reach the scratch daemon.
func NewDaemon(t *testing.T, bin string, opts DaemonOptions) *Daemon {
	t.Helper()
	dir := t.TempDir()
	d := &Daemon{Bin: bin, Home: filepath.Join(dir, "vault"), UserHome: filepath.Join(dir, "home"), hasKey: !opts.NoAPIKey}
	require.NoError(t, os.MkdirAll(d.UserHome, 0o700))
	if opts.Config != "" {
		require.NoError(t, os.MkdirAll(d.Home, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(d.Home, "config.toml"), []byte(opts.Config), 0o600))
	}
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "DOCBANK_") {
			d.Env = append(d.Env, kv)
		}
	}
	d.Env = append(d.Env, "DOCBANK_HOME="+d.Home, "DOCBANK_API_PORT=0", "HOME="+d.UserHome,
		"USERPROFILE="+d.UserHome, "DO_NOT_TRACK=1")
	if d.hasKey {
		d.Env = append(d.Env, "DOCBANK_API_KEY="+APIKey)
	}
	t.Cleanup(func() { _, _ = d.CLI(context.WithoutCancel(t.Context()), "daemon", "stop") })
	return d
}

// CLI runs the docbank binary with the scratch environment and returns its
// combined output.
func (d *Daemon) CLI(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, d.Bin, args...)
	cmd.Env = d.Env
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// Start starts the daemon and records its address. The error carries the
// first line of the failure, as a binary that rejects the config reports it.
func (d *Daemon) Start(ctx context.Context) error {
	if out, err := d.CLI(ctx, "daemon", "start"); err != nil {
		line, _, _ := strings.Cut(strings.TrimSpace(out), "\n")
		return fmt.Errorf("daemon start: %s: %w", line, err)
	}
	return d.Refresh(ctx)
}

// Refresh re-reads the daemon address, which changes after a restart.
func (d *Daemon) Refresh(ctx context.Context) error {
	out, err := d.CLI(ctx, "daemon", "status", "--json")
	if err != nil {
		return fmt.Errorf("daemon status: %w: %s", err, out)
	}
	var status struct {
		Address string `json:"address"`
	}
	if err := json.Unmarshal([]byte(out), &status); err != nil {
		return fmt.Errorf("daemon status: %w", err)
	}
	d.Addr = status.Address
	return nil
}

// Stop stops the daemon.
func (d *Daemon) Stop(ctx context.Context) error {
	out, err := d.CLI(ctx, "daemon", "stop")
	if err != nil {
		return fmt.Errorf("daemon stop: %w: %s", err, out)
	}
	return nil
}

// HTTP sends one API request. A map, slice or struct body is sent as JSON.
func (d *Daemon) HTTP(ctx context.Context, method, path string, body any, headers map[string]string) (int, string, error) {
	var payload io.Reader
	contentType := ""
	switch value := body.(type) {
	case nil:
	case []byte:
		payload = bytes.NewReader(value)
	default:
		encoded, err := json.Marshal(value)
		if err != nil {
			return 0, "", err
		}
		payload, contentType = bytes.NewReader(encoded), "application/json"
	}
	request, err := http.NewRequestWithContext(ctx, method, "http://"+d.Addr+path, payload)
	if err != nil {
		return 0, "", err
	}
	if d.hasKey {
		request.Header.Set("X-Api-Key", APIKey)
	}
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return 0, "", err
	}
	defer func() { _ = response.Body.Close() }()
	raw, err := io.ReadAll(response.Body)
	return response.StatusCode, string(raw), err
}

// Upload stores one text document under /eval through the upload API.
// Extra headers are added to the request.
func (d *Daemon) Upload(ctx context.Context, name, text string, extra map[string]string) (int, string, error) {
	content := []byte(text)
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreatePart(textproto.MIMEHeader{
		"Content-Disposition": {fmt.Sprintf(`form-data; name="file"; filename=%q`, name)},
		"Content-Type":        {"text/plain"},
	})
	if err != nil {
		return 0, "", fmt.Errorf("multipart part: %w", err)
	}
	if _, err := part.Write(content); err != nil {
		return 0, "", fmt.Errorf("multipart content: %w", err)
	}
	if err := form.Close(); err != nil {
		return 0, "", fmt.Errorf("multipart close: %w", err)
	}
	sum := sha256.Sum256(content)
	headers := map[string]string{
		"Content-Type":        form.FormDataContentType(),
		"X-Docbank-Blob-Hash": hex.EncodeToString(sum[:]),
		"X-Docbank-Blob-Size": strconv.Itoa(len(content)),
	}
	maps.Copy(headers, extra)
	query := url.Values{"parent_path": {"/eval"}, "name": {name}}.Encode()
	return d.HTTP(ctx, http.MethodPost, "/api/v1/uploads?"+query, body.Bytes(), headers)
}

// MustUpload uploads a document and fails the test unless it is accepted.
func (d *Daemon) MustUpload(t *testing.T, name, text string) {
	t.Helper()
	status, raw, err := d.Upload(t.Context(), name, text, nil)
	require.NoError(t, err)
	require.Contains(t, []int{http.StatusOK, http.StatusCreated}, status, "upload %s: %s", name, raw)
}

// WaitFor polls condition every 250 ms until it holds or the context ends. It
// waits on a real clock because the daemon is a separate process.
func WaitFor(ctx context.Context, what string, condition func() bool) error {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for !condition() {
		select {
		case <-ctx.Done():
			return fmt.Errorf("waiting for %s: %w", what, errors.Join(ctx.Err(), context.Cause(ctx)))
		case <-ticker.C:
		}
	}
	return nil
}
