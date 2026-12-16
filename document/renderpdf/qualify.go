package renderpdf

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync/atomic"

	"go.kenn.io/docbank/document/internal/formatdetect"
	"go.kenn.io/docbank/document/ocr"
)

// RuntimeConfig names the operator-pinned LibreOffice executable.
type RuntimeConfig struct {
	// Executable is the absolute, clean path to soffice.bin.
	Executable string
	// ExecutableSHA256 pins the executable's bytes. Empty means "hash the file
	// now"; daemons always pass the operator's pin.
	ExecutableSHA256 string
	// Roots are the runtime discovery roots. Empty means DefaultRuntimeRoots.
	Roots []string
	// Limits bound every conversion. The zero value means DefaultLimits.
	Limits Limits
	// Runner replaces the native sandbox. Tests only.
	Runner Runner
}

// Runtime is one operator-pinned LibreOffice installation. It owns no process:
// each Convert call launches its own sandbox. A runtime starts unqualified.
// Qualify discovers and hashes the installation, builds the conversion policy,
// and converts a trusted document end to end; only then does Convert work.
type Runtime struct {
	config RuntimeConfig
	policy atomic.Pointer[Policy]
}

// Status values a daemon reports for the runtime.
const (
	StatusQualified    = "qualified"
	StatusUnconfigured = "unconfigured"
)

// ValidateRuntime checks everything that does not require converting a
// document: the platform, the pinned executable, the discovered runtime
// manifest, and the sandbox runner. It reads the whole runtime to hash it.
// PDF text needs no pdftotext or pdfinfo: the embedded PDFium reads it.
func ValidateRuntime(config RuntimeConfig) (Policy, error) {
	if runtime.GOOS != "linux" && config.Runner == nil {
		return Policy{}, fmt.Errorf("%w: the sandboxed office renderer needs Linux", ErrUnavailable)
	}
	if !filepath.IsAbs(config.Executable) || filepath.Clean(config.Executable) != config.Executable {
		return Policy{}, errors.New("render PDF executable must be an absolute clean path")
	}
	pin := config.ExecutableSHA256
	if pin == "" {
		content, err := os.ReadFile(config.Executable)
		if err != nil {
			return Policy{}, fmt.Errorf("%w: read renderer executable: %w", ErrUnavailable, err)
		}
		sum := sha256.Sum256(content)
		pin = hex.EncodeToString(sum[:])
	}
	roots := config.Roots
	if len(roots) == 0 {
		roots = DefaultRuntimeRoots()
	}
	manifest, err := DiscoverRuntime(roots)
	if err != nil {
		return Policy{}, fmt.Errorf("%w: discover renderer runtime: %w", ErrUnavailable, err)
	}
	limits := config.Limits
	if limits == (Limits{}) {
		limits = DefaultLimits()
	}
	policy, err := NewPolicy(Renderer{
		Executable: config.Executable, ExecutableSHA256: pin,
		Runtime: manifest.Files, RuntimeSymlinks: manifest.Symlinks,
		RuntimeIdentity: manifest.Identity, Runner: config.Runner,
	}, limits)
	if err != nil {
		return Policy{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return policy, nil
}

// NewRuntime records config without touching the host.
func NewRuntime(config RuntimeConfig) (*Runtime, error) {
	if !filepath.IsAbs(config.Executable) || filepath.Clean(config.Executable) != config.Executable {
		return nil, errors.New("render PDF executable must be an absolute clean path")
	}
	return &Runtime{config: config}, nil
}

// Qualified reports whether Qualify has succeeded.
func (r *Runtime) Qualified() bool { return r != nil && r.policy.Load() != nil }

// Status is StatusQualified once Qualify has succeeded, else StatusUnconfigured.
func (r *Runtime) Status() string {
	if r.Qualified() {
		return StatusQualified
	}
	return StatusUnconfigured
}

// Policy returns the qualified conversion policy. The zero Policy means the
// runtime is not qualified.
func (r *Runtime) Policy() Policy {
	if policy := r.policy.Load(); policy != nil {
		return *policy
	}
	return Policy{}
}

// Qualify validates the installation, then proves the sandbox can run
// LibreOffice by converting a trusted DOCX to a counted PDF. A failure leaves
// the runtime unqualified; Qualify may be called again.
func (r *Runtime) Qualify(ctx context.Context) error {
	if r == nil {
		return ErrUnavailable
	}
	policy, err := ValidateRuntime(r.config)
	if err != nil {
		return err
	}
	fixture := trustedDOCXFixture()
	source, err := ocr.NewSource(io.NopCloser(bytes.NewReader(fixture)), docxMediaType,
		int64(len(fixture)), digest(fixture))
	if err != nil {
		return err
	}
	result, err := Convert(ctx, source, "docx", policy)
	if err != nil {
		return fmt.Errorf("qualify office renderer: %w", err)
	}
	if result.Receipt().Pages < 1 {
		return errors.New("qualify office renderer: fixture produced no page")
	}
	r.policy.Store(&policy)
	return nil
}

// Convert converts one verified source with the qualified policy.
func (r *Runtime) Convert(ctx context.Context, source ocr.Source, formatID string) (*Result, error) {
	policy := r.policy.Load()
	if policy == nil {
		return nil, fmt.Errorf("%w: office renderer is not qualified", ErrUnavailable)
	}
	return Convert(ctx, source, formatID, *policy)
}

// SupportedFormats lists the catalog format IDs Convert admits, sorted.
func SupportedFormats() []string {
	ids := make([]string, 0, len(renderProfiles))
	for index := range renderProfiles {
		ids = append(ids, renderProfiles[index].ID)
	}
	slices.Sort(ids)
	return ids
}

// DetectedFormat returns the catalog format of verified source bytes.
func DetectedFormat(content []byte, mediaType string) (string, error) {
	candidate, err := formatdetect.DetectFormat(bytes.NewReader(content), int64(len(content)), mediaType)
	if err != nil {
		return "", fmt.Errorf("%w: render PDF source format is invalid", ErrSourceRejected)
	}
	return candidate.ID, nil
}
