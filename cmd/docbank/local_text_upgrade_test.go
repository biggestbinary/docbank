package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.kenn.io/docbank/internal/api"
	"go.kenn.io/docbank/internal/blob"
	"go.kenn.io/docbank/internal/config"
	"go.kenn.io/docbank/internal/home"
	"go.kenn.io/docbank/internal/processing"
	"go.kenn.io/docbank/internal/store"
	"go.kenn.io/kit/embedlocal"
)

// upgradeVault is a vault whose consent was granted by an earlier release. The
// built-in local-text profile then read plain text only, so its fingerprint
// differs from the one this release computes.
type upgradeVault struct {
	t       *testing.T
	catalog *store.Store
	blobs   *blob.Store
	gate    *api.OperationGate
	layout  home.Layout
	node    store.Node
}

func newUpgradeVault(t *testing.T) *upgradeVault {
	t.Helper()
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("USERPROFILE", homeDir)
	layout := home.Layout{Root: t.TempDir()}
	require.NoError(t, layout.Ensure())
	catalog, err := store.Open(t.Context(), layout.DBPath())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, catalog.Close()) })
	blobs, err := blob.New(store.NewPackCatalog(catalog), layout.BlobsDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, blobs.Close()) })
	written, err := blobs.WriteDetailedContext(t.Context(), strings.NewReader("synthetic upgrade document"))
	require.NoError(t, err)
	encoding, err := written.EncodingName()
	require.NoError(t, err)
	node, err := catalog.CreateFile(t.Context(), catalog.RootID(), "upgrade.txt", written.Hash, written.Size, "text/plain", store.BlobPhysical{Encoding: encoding, StoredBytes: written.StoredSize})
	require.NoError(t, err)
	return &upgradeVault{t: t, catalog: catalog, blobs: blobs, gate: api.NewOperationGate(), layout: layout, node: node}
}

func (v *upgradeVault) service(profiles map[string]processing.ProfileConfig) *processing.Service {
	v.t.Helper()
	service, err := processing.NewService(v.t.Context(), processing.ServiceConfig{Catalog: v.catalog, Blobs: v.blobs, Gate: v.gate, Profiles: profiles,
		Principal: "daemon:operator", Scope: "document-processing", SpoolDirectory: v.layout.BlobTmpDir()})
	require.NoError(v.t, err)
	v.t.Cleanup(service.Stop)
	return service
}

func (v *upgradeVault) builtin(cfg config.Config, model string) *processing.Service {
	v.t.Helper()
	candidate, err := localTextCandidate(cfg, "local", "", model)
	require.NoError(v.t, err)
	bundle, err := configureEmbeddingRuntimeBundle(candidate)
	require.NoError(v.t, err)
	profiles, err := executableProcessingProfiles(candidate, bundle, nil)
	require.NoError(v.t, err)
	return v.service(profiles)
}

func (v *upgradeVault) server(cfg config.Config, target processing.LocalTextTarget) *processing.Service {
	v.t.Helper()
	candidate, _, err := localTextServerCandidateWithRetainedMedia(cfg, config.LocalTextConfig{}, target, config.LocalTextProfile)
	require.NoError(v.t, err)
	bundle, err := configureEmbeddingRuntimeBundle(candidate)
	require.NoError(v.t, err)
	profiles, err := executableProcessingProfiles(candidate, bundle, nil)
	require.NoError(v.t, err)
	return v.service(profiles)
}

// approve gives the service's local-text profile the user's consent, as
// `docbank processing local` did.
func (v *upgradeVault) approve(service *processing.Service) {
	v.t.Helper()
	selector := processing.Selector{Profile: config.LocalTextProfile, NodeID: v.node.ID, ContentVersionID: v.node.CurrentVersionID}
	plan, err := service.Plan(v.t.Context(), selector)
	require.NoError(v.t, err)
	_, err = service.GrantConsent(v.t.Context(), processing.ConsentGrantRequest{Selector: selector, PlanFingerprint: plan.Fingerprint})
	require.NoError(v.t, err)
}

// earlier builds one service per earlier identity and model, as the daemon does.
func (v *upgradeVault) earlier(cfg config.Config, build func(config.Config, string) *processing.Service) []*processing.Service {
	v.t.Helper()
	configs, err := cfg.EarlierLocalTextConfigs()
	require.NoError(v.t, err)
	var services []*processing.Service
	for _, earlier := range configs {
		for _, model := range []string{embedlocal.TextModel, embedlocal.Granite30MModel} {
			services = append(services, build(earlier, model))
		}
	}
	return services
}

func syntheticOfficeConfig(cfg config.Config) config.Config {
	cfg.OfficePDF = &config.OfficePDFConfig{LibreOffice: filepath.Join(os.TempDir(), "docbank-upgrade-test", "soffice.bin"), LibreOfficeSHA256: processingHashForRuntimeTest("upgrade-office")}
	return cfg
}

func noopStartup(context.Context, bool, string) error { return nil }

func TestLocalTextUpgradeCarriesPlaintextConsentForward(t *testing.T) {
	for _, tc := range []struct {
		name       string
		revocation bool
	}{{"first grant", false}, {"revoked then approved again", true}} {
		t.Run(tc.name, func(t *testing.T) {
			v := newUpgradeVault(t)
			cfg := config.Default()
			legacyConfigs, err := cfg.EarlierLocalTextConfigs()
			require.NoError(t, err)
			legacy := v.builtin(legacyConfigs[0], embedlocal.TextModel)
			v.approve(legacy)
			if tc.revocation {
				_, err = legacy.RevokeConsent(t.Context())
				require.NoError(t, err)
				v.approve(legacy)
			}
			current := v.builtin(cfg, embedlocal.Granite30MModel)
			active, err := current.ProfileConsentActive(t.Context(), config.LocalTextProfile)
			require.NoError(t, err)
			require.False(t, active, "the new fingerprint holds no consent until it carries forward")

			// Without the earlier identity, revocation history withdraws consent.
			bare := &processing.LocalTextSetup{Service: current, Selected: config.LocalTextProfile, Startup: noopStartup}
			if tc.revocation {
				eligible, err := bare.InheritedConsentEligible(t.Context())
				require.NoError(t, err)
				require.False(t, eligible)
			}
			setup := &processing.LocalTextSetup{Service: current, Selected: config.LocalTextProfile, Startup: noopStartup,
				Earlier: v.earlier(cfg, v.builtin)}
			carried, err := setup.InitializeInherited(t.Context(), false)
			require.NoError(t, err)
			require.True(t, carried, "the earlier plaintext grant carries to the new fingerprint")
			active, err = current.ProfileConsentActive(t.Context(), config.LocalTextProfile)
			require.NoError(t, err)
			require.True(t, active)
		})
	}
}

func TestLocalTextUpgradeCarriesConsentAcrossOfficeToggle(t *testing.T) {
	for _, tc := range []struct{ name string }{{"office added"}, {"office removed"}} {
		t.Run(tc.name, func(t *testing.T) {
			v := newUpgradeVault(t)
			before, after := config.Default(), syntheticOfficeConfig(config.Default())
			if tc.name == "office removed" {
				before, after = after, before
			}
			approved := v.builtin(before, embedlocal.Granite30MModel)
			v.approve(approved)
			_, err := approved.RevokeConsent(t.Context())
			require.NoError(t, err)
			v.approve(approved)
			current := v.builtin(after, embedlocal.Granite30MModel)
			setup := &processing.LocalTextSetup{Service: current, Selected: config.LocalTextProfile, Startup: noopStartup,
				Earlier: v.earlier(after, v.builtin)}
			carried, err := setup.InitializeInherited(t.Context(), false)
			require.NoError(t, err)
			require.True(t, carried, "consent follows the [office_pdf] setting")
		})
	}
}

func TestLocalTextUpgradeCarriesSavedEmbeddingServerConsent(t *testing.T) {
	v := newUpgradeVault(t)
	cfg := config.Default()
	target := processing.LocalTextTarget{EmbeddingServer: "http://127.0.0.1:4600", EmbeddingModel: "text-model", EmbeddingDimensions: 2}
	legacyConfigs, err := cfg.EarlierLocalTextConfigs()
	require.NoError(t, err)
	legacy := v.server(legacyConfigs[0], target)
	v.approve(legacy)
	current := v.server(cfg, target)
	active, err := current.ProfileConsentActive(t.Context(), config.LocalTextProfile)
	require.NoError(t, err)
	require.False(t, active, "indexing stops until the earlier approval carries forward")

	serverEarlier := func(from config.Config, _ string) *processing.Service { return v.server(from, target) }
	setup := &processing.LocalTextSetup{Service: current, Selected: config.LocalTextProfile,
		Earlier: v.earlier(cfg, serverEarlier)}
	carried, err := setup.CarryEarlierConsent(t.Context())
	require.NoError(t, err)
	require.True(t, carried)
	active, err = current.ProfileConsentActive(t.Context(), config.LocalTextProfile)
	require.NoError(t, err)
	require.True(t, active)
	again, err := setup.CarryEarlierConsent(t.Context())
	require.NoError(t, err)
	require.False(t, again, "carrying twice grants nothing new")
}

// TestLocalTextUpgradeCarriesConsentAcrossNativeOffice covers the release that
// reads DOCX, XLSX and PPTX itself: the composite identity changes even when
// [office_pdf] does not, and the consent given under the old one must follow.
func TestLocalTextUpgradeCarriesConsentAcrossNativeOffice(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cfg    config.Config
		before int // the earlier composite that matches this [office_pdf] setting
	}{{"without office", config.Default(), 3}, {"with office", syntheticOfficeConfig(config.Default()), 2}} {
		t.Run(tc.name, func(t *testing.T) {
			v := newUpgradeVault(t)
			configs, err := tc.cfg.EarlierLocalTextConfigs()
			require.NoError(t, err)
			require.Len(t, configs, 6)
			before := v.builtin(configs[tc.before], embedlocal.Granite30MModel)
			v.approve(before)
			current := v.builtin(tc.cfg, embedlocal.Granite30MModel)
			active, err := current.ProfileConsentActive(t.Context(), config.LocalTextProfile)
			require.NoError(t, err)
			require.False(t, active, "the new identity holds no consent until it carries forward")
			setup := &processing.LocalTextSetup{Service: current, Selected: config.LocalTextProfile, Startup: noopStartup,
				Earlier: v.earlier(tc.cfg, v.builtin)}
			carried, err := setup.InitializeInherited(t.Context(), false)
			require.NoError(t, err)
			require.True(t, carried)
		})
	}
}

// TestLocalTextUpgradeCarriesConsentAcrossHyperlinkDrop covers the release that
// reads Office files with hyperlinks: the composite identity changes again, and
// the consent given under the first native-Office identity must follow.
func TestLocalTextUpgradeCarriesConsentAcrossHyperlinkDrop(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cfg    config.Config
		before int // the native-Office composite that matches this [office_pdf] setting
	}{{"without office", config.Default(), 5}, {"with office", syntheticOfficeConfig(config.Default()), 4}} {
		t.Run(tc.name, func(t *testing.T) {
			v := newUpgradeVault(t)
			configs, err := tc.cfg.EarlierLocalTextConfigs()
			require.NoError(t, err)
			require.Len(t, configs, 6)
			before := v.builtin(configs[tc.before], embedlocal.Granite30MModel)
			v.approve(before)
			current := v.builtin(tc.cfg, embedlocal.Granite30MModel)
			active, err := current.ProfileConsentActive(t.Context(), config.LocalTextProfile)
			require.NoError(t, err)
			require.False(t, active, "the new identity holds no consent until it carries forward")
			setup := &processing.LocalTextSetup{Service: current, Selected: config.LocalTextProfile, Startup: noopStartup,
				Earlier: v.earlier(tc.cfg, v.builtin)}
			carried, err := setup.InitializeInherited(t.Context(), false)
			require.NoError(t, err)
			require.True(t, carried)
		})
	}
}
