package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"go.kenn.io/kit/embedlocal"

	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/localtext"
	"go.kenn.io/docbank/document/renderpdf"
	"go.kenn.io/docbank/internal/config"
	"go.kenn.io/docbank/internal/jobs"
	"go.kenn.io/docbank/internal/processing"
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
func configureLocalTextRendition(cfg config.Config, configured config.RenditionProfileConfig, runtime *renderpdf.Runtime) (document.RenditionProvider, error) {
	profile := localtext.Profile{}
	// A candidate built only to read an earlier release's consent binds that
	// release's identity, which read DOCX, XLSX and PPTX through the converter.
	if before, err := localtext.Descriptor(localtext.Profile{OfficeEnabled: cfg.OfficePDF != nil, BeforeNativeOffice: true}); err == nil &&
		configured.DescriptorFingerprint == before.Fingerprint {
		profile.BeforeNativeOffice = true
	}
	// Likewise for the first native release, which refused every external link.
	if before, err := localtext.Descriptor(localtext.Profile{OfficeEnabled: cfg.OfficePDF != nil, BeforeHyperlinkDrop: true}); err == nil &&
		configured.DescriptorFingerprint == before.Fingerprint {
		profile.BeforeHyperlinkDrop = true
	}
	if cfg.OfficePDF != nil {
		office, err := renderpdf.NewProvider(runtime, localtext.DefaultOfficeProfile())
		if err != nil {
			return nil, err
		}
		profile.Office = office
	}
	return localtext.New(profile)
}

// earlierLocalTextBuilder constructs processing services for earlier
// built-in local-text identities so active consent carries across format-reader
// upgrades instead of dropping when the profile fingerprint changes.
type earlierLocalTextBuilder struct {
	configs      []config.Config
	savedTargets config.LocalTextConfig
	newService   func(map[string]processing.ProfileConfig) (*processing.Service, error)
	addCleanup   func(func(context.Context))
	logger       *slog.Logger
	local        func(config.Config, string, string, string) (map[string]processing.ProfileConfig, config.Config, error)
	server       func(config.Config, processing.LocalTextTarget, string) (map[string]processing.ProfileConfig, config.Config, []processing.LocalTextRetained, error)
}

func newEarlierLocalTextBuilder(
	baseConfig config.Config,
	savedTargets config.LocalTextConfig,
	newService func(map[string]processing.ProfileConfig) (*processing.Service, error),
	addCleanup func(func(context.Context)),
	logger *slog.Logger,
	local func(config.Config, string, string, string) (map[string]processing.ProfileConfig, config.Config, error),
	server func(config.Config, processing.LocalTextTarget, string) (map[string]processing.ProfileConfig, config.Config, []processing.LocalTextRetained, error),
) (*earlierLocalTextBuilder, error) {
	configs, err := baseConfig.EarlierLocalTextConfigs()
	if err != nil {
		return nil, fmt.Errorf("configuring earlier local text identities: %w", err)
	}
	return &earlierLocalTextBuilder{
		configs: configs, savedTargets: savedTargets, newService: newService,
		addCleanup: addCleanup, logger: logger, local: local, server: server,
	}, nil
}

func (b *earlierLocalTextBuilder) appendService(
	services []*processing.Service, profiles map[string]processing.ProfileConfig,
) []*processing.Service {
	service, err := b.newService(profiles)
	if err != nil {
		b.logger.Warn("configure earlier local text identity; its consent will not carry over", "error", err)
		return services
	}
	b.addCleanup(func(context.Context) { service.Stop() })
	return append(services, service)
}

func (b *earlierLocalTextBuilder) localServices(server, profile string) []*processing.Service {
	var services []*processing.Service
	for _, earlier := range b.configs {
		for _, model := range []string{embedlocal.TextModel, embedlocal.Granite30MModel} {
			if profiles, _, err := b.local(earlier, server, profile, model); err == nil {
				services = b.appendService(services, profiles)
			}
		}
	}
	return services
}

func (b *earlierLocalTextBuilder) targetServices() []*processing.Service {
	saved, ok := b.savedTargets.Targets[config.LocalTextProfile]
	if !ok {
		return nil
	}
	target := processing.LocalTextTarget{
		EmbeddingServer: saved.Target.Server, EmbeddingModel: saved.Target.Model,
		EmbeddingDimensions: saved.Target.Dimensions,
	}
	var services []*processing.Service
	for _, earlier := range b.configs {
		if profiles, _, _, err := b.server(earlier, target, config.LocalTextProfile); err == nil {
			services = b.appendService(services, profiles)
		}
	}
	return services
}
