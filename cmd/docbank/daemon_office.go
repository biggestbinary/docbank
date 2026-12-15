package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/localtext"
	"go.kenn.io/docbank/document/renderpdf"
	"go.kenn.io/docbank/internal/config"
	"go.kenn.io/docbank/internal/jobs"
)

// officeRuntimes shares one renderer per pinned executable, so every rendition
// profile and the startup probe see the same qualification state.
var officeRuntimes sync.Map // "path\x00sha256" -> *renderpdf.Runtime

// officeQualifyFunc is a test seam; production qualifies in the real sandbox.
var officeQualifyFunc = func(ctx context.Context, runtime *renderpdf.Runtime) error {
	return runtime.Qualify(ctx)
}

func officeRuntimeFor(office config.OfficePDFConfig) (*renderpdf.Runtime, error) {
	key := office.LibreOffice + "\x00" + office.LibreOfficeSHA256
	if existing, ok := officeRuntimes.Load(key); ok {
		return existing.(*renderpdf.Runtime), nil //nolint:forcetypeassert // Only this function stores values.
	}
	runtime, err := renderpdf.NewRuntime(renderpdf.RuntimeConfig{
		Executable: office.LibreOffice, ExecutableSHA256: office.LibreOfficeSHA256,
	})
	if err != nil {
		return nil, err
	}
	actual, _ := officeRuntimes.LoadOrStore(key, runtime)
	return actual.(*renderpdf.Runtime), nil //nolint:forcetypeassert // Only this function stores values.
}

// configureOfficeRendition builds the provider for a docbank-office-rendition/v1
// profile. The provider exists as soon as [office_pdf] is configured; each
// render fails retryably until the startup probe qualifies the sandbox.
func configureOfficeRendition(cfg config.Config, configured config.RenditionProfileConfig) (document.RenditionProvider, error) {
	if cfg.OfficePDF == nil {
		return nil, errors.New("docbank-office-rendition/v1 requires an [office_pdf] section")
	}
	runtime, err := officeRuntimeFor(*cfg.OfficePDF)
	if err != nil {
		return nil, err
	}
	return renderpdf.NewProvider(runtime, renderpdf.ProviderProfile{
		MaxDocumentBytes: configured.MaxDocumentBytes, MaxPages: int64(configured.MaxUnits),
	})
}

// officeStatus reports "qualified" once the startup probe passes and
// "unconfigured" when [office_pdf] is absent or the probe has not passed.
func officeStatus(cfg config.Config) string {
	if cfg.OfficePDF == nil {
		return renderpdf.StatusUnconfigured
	}
	runtime, err := officeRuntimeFor(*cfg.OfficePDF)
	if err != nil {
		return renderpdf.StatusUnconfigured
	}
	return runtime.Status()
}

// startOfficeRuntimeProbe qualifies the sandboxed LibreOffice in the
// background, as the page runtime and email PDF probes do. A failure logs a
// warning and leaves the renderer unconfigured; retained originals stay
// readable and Office rendition jobs retry.
func startOfficeRuntimeProbe(cfg config.Config, supervisor *jobs.Supervisor, logger *slog.Logger) error {
	if cfg.OfficePDF == nil {
		return nil
	}
	runtime, err := officeRuntimeFor(*cfg.OfficePDF)
	if err != nil {
		return fmt.Errorf("configuring [office_pdf]: %w", err)
	}
	return supervisor.StartWorker("probe:office-pdf", func(ctx context.Context) error {
		if err := officeQualifyFunc(ctx, runtime); err != nil {
			logger.Warn("office renderer unavailable; Office rendition jobs will retry", "status", renderpdf.StatusUnconfigured, "error", err)
			return err
		}
		logger.Info("office renderer qualified", "status", renderpdf.StatusQualified)
		return nil
	})
}

// configureLocalTextRendition builds the composite local-text provider. The
// Office reader attaches only when [office_pdf] pins a LibreOffice and the
// profile declares Office formats; its descriptor then matches the one
// WithLocalText computed from the same config. An earlier identity that the
// daemon rebuilds only to find consent never renders, so it may declare Office
// formats without a runtime, or omit them.
func configureLocalTextRendition(cfg config.Config, configured config.RenditionProfileConfig) (document.RenditionProvider, error) {
	declared, err := localtext.Descriptor(localtext.Profile{OfficeEnabled: true})
	if err != nil {
		return nil, err
	}
	profile := localtext.Profile{}
	switch {
	case configured.DescriptorFingerprint != declared.Fingerprint:
	case cfg.OfficePDF == nil:
		profile.OfficeEnabled = true
	default:
		runtime, err := officeRuntimeFor(*cfg.OfficePDF)
		if err != nil {
			return nil, err
		}
		office, err := renderpdf.NewProvider(runtime, localtext.DefaultOfficeProfile())
		if err != nil {
			return nil, err
		}
		profile.Office = office
	}
	return localtext.New(profile)
}
