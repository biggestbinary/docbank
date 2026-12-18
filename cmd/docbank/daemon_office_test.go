package main

import (
	"context"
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
			providers, _, err := configureRenditionProviders(cfg)
			require.NoError(t, err)
			require.Contains(t, providers, "office")
			binding := cfg.RenditionProfiles["office"]
			if field == "bytes" {
				binding.MaxDocumentBytes--
			} else {
				binding.MaxUnits--
			}
			cfg.RenditionProfiles["office"] = binding
			_, _, err = configureRenditionProviders(cfg)
			require.ErrorContains(t, err, "descriptor differs")
		})
	}
}

func TestOfficeRenditionProfileRequiresOfficeSection(t *testing.T) {
	cfg := officeRuntimeConfig(t)
	cfg.OfficePDF = nil
	_, _, err := configureRenditionProviders(cfg)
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

func TestOfficeProbeReportsQualification(t *testing.T) {
	cfg := officeRuntimeConfig(t)
	cfg.OfficePDF.LibreOfficeSHA256 = strings.Repeat("b", 64) // a fresh shared runtime for this test
	require.Equal(t, renderpdf.StatusUnconfigured, officeStatus(cfg))

	original := officeQualifyFunc
	t.Cleanup(func() { officeQualifyFunc = original })
	officeQualifyFunc = func(context.Context, *renderpdf.Runtime) error { return context.Canceled }
	runtime, err := officeRuntimeFor(*cfg.OfficePDF)
	require.NoError(t, err)
	require.Error(t, officeQualifyFunc(t.Context(), runtime))
	require.Equal(t, renderpdf.StatusUnconfigured, officeStatus(cfg), "a failed probe leaves the renderer unconfigured")

	// A config without [office_pdf] starts no worker.
	require.NoError(t, startOfficeRuntimeProbe(config.Config{}, (*jobs.Supervisor)(nil), slog.Default()))
}
