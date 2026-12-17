package main

import (
	"bytes"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"go.kenn.io/docbank/document/renderpdf"
	"go.kenn.io/docbank/internal/config"
	"go.kenn.io/docbank/internal/jobs"
)

func officeRuntimeConfig(t *testing.T) config.Config {
	t.Helper()
	descriptor, err := renderpdf.ProviderDescriptor(renderpdf.ProviderProfile{MaxDocumentBytes: 32 << 20, MaxPages: 500})
	require.NoError(t, err)
	fingerprint, err := plaintextProviderForDaemonTest()
	require.NoError(t, err)
	cfg := plaintextProcessingConfig(fingerprint)
	binding := cfg.RenditionProfiles["plaintext"]
	binding.AdapterContract = renderpdf.AdapterContract
	binding.DescriptorID = descriptor.ID
	binding.DescriptorFingerprint = descriptor.Fingerprint
	binding.MaxDocumentBytes = 32 << 20
	binding.MaxUnits = 500
	binding.RequestedArtifacts = []string{"structured_evidence"}
	cfg.RenditionProfiles["office"] = binding
	profile := cfg.ProcessingProfiles["private-text"]
	profile.Rendition = "office"
	cfg.ProcessingProfiles["office"] = profile
	cfg.OfficePDF = &config.OfficePDFConfig{
		LibreOffice: filepath.Join(t.TempDir(), "libreoffice", "program", "soffice.bin"), LibreOfficeSHA256: strings.Repeat("a", 64)}
	return cfg
}

func TestOfficeRenditionProfileBindsDescriptorAndLimits(t *testing.T) {
	for _, field := range []string{"bytes", "pages"} {
		t.Run(field, func(t *testing.T) {
			cfg := officeRuntimeConfig(t)
			require.NoError(t, cfg.Validate())
			providers, _, err := configureRenditionProviders(cfg, nil)
			require.NoError(t, err)
			require.Contains(t, providers, "office")
			binding := cfg.RenditionProfiles["office"]
			if field == "bytes" {
				binding.MaxDocumentBytes--
			} else {
				binding.MaxUnits--
			}
			cfg.RenditionProfiles["office"] = binding
			_, _, err = configureRenditionProviders(cfg, nil)
			require.ErrorContains(t, err, "descriptor differs")
		})
	}
}

func TestOfficeRenditionProfileRequiresOfficeSection(t *testing.T) {
	cfg := officeRuntimeConfig(t)
	cfg.OfficePDF = nil
	_, _, err := configureRenditionProviders(cfg, nil)
	require.ErrorContains(t, err, "[office_pdf]")
}

func TestOfficePDFConfigValidation(t *testing.T) {
	cfg := officeRuntimeConfig(t)
	cfg.OfficePDF.LibreOffice = "relative/soffice.bin"
	require.ErrorContains(t, cfg.Validate(), "[office_pdf]")
	cfg = officeRuntimeConfig(t)
	cfg.OfficePDF.LibreOfficeSHA256 = "ABC"
	require.ErrorContains(t, cfg.Validate(), "[office_pdf]")
}

func TestOfficeProbeLeavesMissingRuntimeUnqualified(t *testing.T) {
	cfg := officeRuntimeConfig(t)
	cfg.OfficePDF.LibreOffice = filepath.Join(t.TempDir(), "missing", "soffice.bin")
	office, err := newOfficeRuntime(cfg)
	require.NoError(t, err)
	require.False(t, office.Qualified())

	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	supervisor := jobs.New(t.Context(), logger)
	require.NoError(t, startOfficeRuntimeProbe(office, supervisor, logger))
	require.NoError(t, supervisor.Shutdown(t.Context()))

	require.False(t, office.Qualified(), "a failed probe leaves the renderer unqualified")
	require.Contains(t, logs.String(), "office renderer unavailable; Office rendition jobs will retry")
	require.Contains(t, logs.String(), "status=unconfigured")
}

func TestOfficeRuntimeAbsentWithoutSection(t *testing.T) {
	office, err := newOfficeRuntime(config.Config{})
	require.NoError(t, err)
	require.Nil(t, office)
	// Without [office_pdf] no worker starts.
	require.NoError(t, startOfficeRuntimeProbe(office, (*jobs.Supervisor)(nil), slog.Default()))
}

func TestOfficeRuntimeSharedOnlyForSamePin(t *testing.T) {
	base := officeRuntimeConfig(t)
	shared, err := newOfficeRuntime(base)
	require.NoError(t, err)
	require.Same(t, shared, officeRuntimeFor(base, base, shared))

	other := officeRuntimeConfig(t)
	other.OfficePDF.LibreOfficeSHA256 = strings.Repeat("b", 64)
	require.Nil(t, officeRuntimeFor(other, base, shared))
	other.OfficePDF = nil
	require.Nil(t, officeRuntimeFor(other, base, shared))
}

func TestOfficeRuntimeRejectsRelativeExecutable(t *testing.T) {
	cfg := officeRuntimeConfig(t)
	cfg.OfficePDF.LibreOffice = "relative/soffice.bin"
	_, err := newOfficeRuntime(cfg)
	require.ErrorContains(t, err, "absolute clean path")
}
