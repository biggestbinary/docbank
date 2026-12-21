package main

import (
	"context"
	"errors"
	"log/slog"

	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/localtext"
	"go.kenn.io/docbank/document/renderpdf"
	"go.kenn.io/docbank/internal/config"
	"go.kenn.io/docbank/internal/jobs"
)

// newOfficeRuntime builds the sandboxed LibreOffice renderer once at daemon
// startup so every rendition profile and the startup probe share one
// qualification state. It returns nil when [office_pdf] is absent.
func newOfficeRuntime(cfg config.Config) (*renderpdf.Runtime, error) {
	if cfg.OfficePDF == nil {
		return nil, nil //nolint:nilnil // An omitted opt-in configuration intentionally has no runtime.
	}
	return renderpdf.NewRuntime(renderpdf.RuntimeConfig{
		Executable: cfg.OfficePDF.LibreOffice, ExecutableSHA256: cfg.OfficePDF.LibreOfficeSHA256,
	})
}

// officeRuntimeFor returns the daemon's runtime when candidate pins the same
// executable and hash, so profiles rebuilt from it share one qualification
// state. Otherwise it returns nil and the candidate builds a private runtime,
// as an earlier identity with a different pin must.
func officeRuntimeFor(candidate config.Config, base config.Config, shared *renderpdf.Runtime) *renderpdf.Runtime {
	if candidate.OfficePDF == nil || base.OfficePDF == nil || *candidate.OfficePDF != *base.OfficePDF {
		return nil
	}
	return shared
}

// configureOfficeRendition builds the provider for a docbank-office-rendition/v1
// profile. The provider exists as soon as [office_pdf] is configured; each
// render fails retryably until the startup probe qualifies the sandbox.
func configureOfficeRendition(office *renderpdf.Runtime, configured config.RenditionProfileConfig) (document.RenditionProvider, error) {
	if office == nil {
		return nil, errors.New("docbank-office-rendition/v1 requires an [office_pdf] section")
	}
	return renderpdf.NewProvider(office, renderpdf.ProviderProfile{
		MaxDocumentBytes: configured.MaxDocumentBytes, MaxPages: int64(configured.MaxUnits),
	})
}

// startOfficeRuntimeProbe qualifies the sandboxed LibreOffice in the
// background, as the page runtime and email PDF probes do. A failure logs a
// warning and leaves the renderer unconfigured; retained originals stay
// readable and Office rendition jobs retry.
func startOfficeRuntimeProbe(office *renderpdf.Runtime, supervisor *jobs.Supervisor, logger *slog.Logger) error {
	if office == nil {
		return nil
	}
	return supervisor.StartWorker("probe:office-pdf", func(ctx context.Context) error {
		if err := office.Qualify(ctx); err != nil {
			logger.Warn("office renderer unavailable; Office rendition jobs will retry", "status", "unconfigured", "error", err)
			return err
		}
		logger.Info("office renderer qualified", "status", "qualified")
		return nil
	})
}

// configureLocalTextRendition builds the composite local-text provider. The
// Office reader attaches only when [office_pdf] pins a LibreOffice; its
// descriptor then matches the one WithLocalText computed from the same config.
func configureLocalTextRendition(cfg config.Config, runtime *renderpdf.Runtime) (document.RenditionProvider, error) {
	profile := localtext.Profile{}
	if cfg.OfficePDF != nil {
		if runtime == nil {
			return nil, errors.New("localtext Office reader requires an [office_pdf] runtime")
		}
		office, err := renderpdf.NewProvider(runtime, localtext.DefaultOfficeProfile())
		if err != nil {
			return nil, err
		}
		profile.Office = office
	}
	return localtext.New(profile)
}
