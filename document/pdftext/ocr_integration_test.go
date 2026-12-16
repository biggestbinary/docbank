package pdftext

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/glmocr"
	"go.kenn.io/docbank/document/pagerender"
)

func pinnedExecutable(t *testing.T, path string) pagerender.Executable {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	require.NoError(t, err)
	content, err := os.ReadFile(resolved)
	require.NoError(t, err)
	digest := sha256.Sum256(content)
	return pagerender.Executable{Path: resolved, SHA256: hex.EncodeToString(digest[:])}
}

// newPageRuntime builds the real Poppler-backed runtime, or skips.
func newPageRuntime(t *testing.T) *pagerender.Runtime {
	t.Helper()
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("optional renderer is Linux amd64 only")
	}
	renderer := os.Getenv("DOCBANK_TEST_PDFTOPPM")
	if renderer == "" {
		var err error
		if renderer, err = exec.LookPath("pdftoppm"); err != nil {
			t.Skip("Poppler unavailable")
		}
	}
	limiter, err := exec.LookPath("prlimit")
	if err != nil {
		t.Skip("prlimit unavailable")
	}
	inspector := filepath.Join(t.TempDir(), "page-inspect")
	out, err := exec.CommandContext(t.Context(), "go", "build", "-tags", "fts5", "-o", inspector, "go.kenn.io/docbank/document/pagerender/cmd/docbank-page-inspect").CombinedOutput()
	require.NoError(t, err, string(out))
	runtime, err := pagerender.New(t.Context(), pagerender.Profile{
		Inspector: pinnedExecutable(t, inspector), Renderer: pinnedExecutable(t, renderer),
		Limiter: pinnedExecutable(t, limiter), DeploymentIdentity: "synthetic-test-deployment",
	})
	require.NoError(t, err)
	return runtime
}

// TestOCRMixedPDFWithRealRendererAndLoopbackService runs the acceptance
// scenario end to end: real page rasterization, the real GLM-OCR client, and a
// loopback stand-in service that fails page 3 on every attempt.
func TestOCRMixedPDFWithRealRendererAndLoopbackService(t *testing.T) {
	pages := newPageRuntime(t)
	var served, pagePosts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		pagePosts.Add(1)
		// The first distinct page succeeds; the next page never does.
		if served.Load() > 0 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		served.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"model":"glm-ocr","deployment_fingerprint":"`+glmocr.DefaultDeploymentFingerprint+`","json_result":[[{"index":0,"label":"text","content":"synthetic scanned text","bbox_2d":null}]]}`)
	}))
	defer server.Close()
	normalize, err := document.NewNormalizePolicy(1_000_000)
	require.NoError(t, err)
	policy, err := glmocr.NewPolicy(glmocr.PolicyConfig{Endpoint: server.URL + "/glmocr/parse", MaxDocumentBytes: 8 << 20, MaxResponseBytes: 1 << 20, MaxUnits: 1, NormalizePolicy: normalize})
	require.NoError(t, err)
	client, err := glmocr.NewClient(policy, glmocr.ClientConfig{Timeout: 10 * time.Second, MaxRetries: glmocr.SingleAttempt})
	require.NoError(t, err)
	p, err := New(Profile{MaxDocumentBytes: 4 << 20, MaxPages: 10, OCR: &OCRProfile{Renderer: pages, Processor: client, DPI: 72, RetryDelay: time.Millisecond}})
	require.NoError(t, err)

	result := renderMixed(t, p, []string{"synthetic native text", "", ""})

	require.Len(t, result.Evidence.Units, 3)
	require.Contains(t, result.Evidence.Units[0].Text, "synthetic")
	require.Equal(t, "synthetic scanned text", result.Evidence.Units[1].Text)
	require.Equal(t, "[OCR failed for page 3]", result.Evidence.Units[2].Text)
	require.Equal(t, []string{WarningMachineOCR, WarningPartialOCRFailure, WarningDegradedProvenance}, result.Receipt.Warnings)
	require.Equal(t, []int{3}, provenance(t, result).FailedOCRPages)
	// Page 2: one request. Page 3: the first attempt and one retry, never more.
	require.Equal(t, int32(3), pagePosts.Load(), "the page budget is one retry, with no hidden client retries")
	require.Equal(t, int64(1+1+2), result.Receipt.Usage.Requests)
	require.Equal(t, int64(1), result.Receipt.Usage.Retries)
	_, err = document.NormalizeEvidenceV1(result.Evidence, mustEvidencePolicy(t))
	require.NoError(t, err)
}
