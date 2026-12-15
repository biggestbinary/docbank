package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.kenn.io/docbank/internal/api"
	"go.kenn.io/docbank/internal/blob"
	"go.kenn.io/docbank/internal/config"
	"go.kenn.io/docbank/internal/daemonconn"
	"go.kenn.io/docbank/internal/home"
	"go.kenn.io/docbank/internal/processing"
	"go.kenn.io/docbank/internal/store"
	kitdaemon "go.kenn.io/kit/daemon"
	"go.kenn.io/kit/embedlocal"
)

// grantLegacyLocalText records consent for the built-in local-text recipe under
// the plaintext-only rendition identity that shipped before the routing reader.
// A daemon built before that change would have written exactly these grants.
// revoke inserts a revocation between two approvals, so the vault has a fence.
func grantLegacyLocalText(t *testing.T, root string, cfg config.Config, revoke bool) {
	t.Helper()
	layout := home.Layout{Root: root}
	require.NoError(t, layout.Ensure())
	catalog, err := store.Open(t.Context(), layout.DBPath())
	require.NoError(t, err)
	defer func() { require.NoError(t, catalog.Close()) }()
	blobs, err := blob.New(store.NewPackCatalog(catalog), layout.BlobsDir())
	require.NoError(t, err)
	defer func() { require.NoError(t, blobs.Close()) }()
	cfg, err = cfg.WithLocalTextRendition(config.LocalTextIdentity{Legacy: true})
	require.NoError(t, err)
	bundle, err := configureEmbeddingRuntimeBundle(cfg)
	require.NoError(t, err)
	profiles, err := executableProcessingProfiles(cfg, bundle)
	require.NoError(t, err)
	service, err := processing.NewService(t.Context(), processing.ServiceConfig{Catalog: catalog, Blobs: blobs, Gate: api.NewOperationGate(), Profiles: profiles,
		Principal: "daemon:operator", Scope: "document-processing", SpoolDirectory: layout.BlobTmpDir()})
	require.NoError(t, err)
	defer service.Stop()
	written, err := blobs.WriteDetailedContext(t.Context(), strings.NewReader("synthetic upgrade text"))
	require.NoError(t, err)
	encoding, err := written.EncodingName()
	require.NoError(t, err)
	node, err := catalog.CreateFile(t.Context(), catalog.RootID(), "document.txt", written.Hash, written.Size, "text/plain", store.BlobPhysical{Encoding: encoding, StoredBytes: written.StoredSize})
	require.NoError(t, err)
	selector := processing.Selector{Profile: config.LocalTextProfile, NodeID: node.ID, ContentVersionID: node.CurrentVersionID}
	approve := func() {
		plan, err := service.Plan(t.Context(), selector)
		require.NoError(t, err)
		_, err = service.GrantConsent(t.Context(), processing.ConsentGrantRequest{Selector: selector, PlanFingerprint: plan.Fingerprint})
		require.NoError(t, err)
	}
	approve()
	if revoke {
		_, err = service.RevokeConsent(t.Context())
		require.NoError(t, err)
		approve()
	}
}

func recordLocalEmbeddingServer(t *testing.T, model string) {
	t.Helper()
	server := httptest.NewServer(localTextDiscoveryHandler(model))
	t.Cleanup(server.Close)
	dir, err := embedlocal.DefaultDir()
	require.NoError(t, err)
	endpoint, err := kitdaemon.ParseEndpoint(server.URL, kitdaemon.ParseEndpointOptions{TCPPolicy: kitdaemon.RequireLoopback})
	require.NoError(t, err)
	_, err = (kitdaemon.RuntimeStore{Dir: dir, Prefix: embedlocal.Service}).Write(kitdaemon.NewRuntimeRecord(embedlocal.Service, embedlocal.Version, endpoint))
	require.NoError(t, err)
}

func upgradeEnv(t *testing.T) string {
	t.Helper()
	homeDir, root := t.TempDir(), t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("USERPROFILE", homeDir)
	t.Setenv("DOCBANK_HOME", root)
	t.Setenv("DO_NOT_TRACK", "1")
	return root
}

// TestLocalTextConsentSurvivesFingerprintChange starts a vault whose only
// approval was granted under the plaintext-only identity. The routing reader
// changes the profile fingerprint, and consent binds to the exact fingerprint,
// so the daemon must carry the grant to the new one.
func TestLocalTextConsentSurvivesFingerprintChange(t *testing.T) {
	for _, tc := range []struct {
		name    string
		model   string
		revoked bool
		office  bool
	}{
		// Each vault has revocation history, so no undecided grant can stand in for the lost one.
		{"Granite re-approved after revocation", embedlocal.Granite30MModel, true, false},
		{"Nomic re-approved after revocation", embedlocal.TextModel, true, false},
		{"Office configured after approval", embedlocal.Granite30MModel, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := upgradeEnv(t)
			recordLocalEmbeddingServer(t, embedlocal.Granite30MModel)
			cfg, err := localTextCandidate(config.Default(), "local", config.LocalTextProfile, tc.model)
			require.NoError(t, err)
			grantLegacyLocalText(t, root, cfg, tc.revoked)
			require.NoError(t, saveLocalText(root, config.LocalTextConfig{Profile: config.LocalTextProfile, Server: "local"}))
			if tc.office {
				writeOfficeConfig(t, root)
			}
			stop, _ := startServeReady(t)
			defer stop()
			settleDaemon(t)
			connection, err := daemonconn.Ensure(t.Context())
			require.NoError(t, err)
			defer func() { require.NoError(t, connection.Close()) }()
			status, err := connection.API().GetLocalTextStatus(t.Context())
			require.NoError(t, err)
			require.True(t, status.Active, "the earlier approval carries to the new fingerprint")
			require.Equal(t, "on", status.State)
			require.NotEqual(t, "consent_withdrawn", status.Reason)
		})
	}
}

// TestLocalTextSavedTargetKeepsConsentAcrossFingerprintChange covers a vault
// saved with --embedding-server: its local-text target loses consent unless the
// daemon carries the grant forward.
func TestLocalTextSavedTargetKeepsConsentAcrossFingerprintChange(t *testing.T) {
	root := upgradeEnv(t)
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	selection := config.LocalTextSelection{Target: config.LocalTextServer{Server: server.URL, Model: "synthetic-text-model", Dimensions: 4}}
	choice := config.LocalTextConfig{Targets: map[string]config.LocalTextSelection{config.LocalTextProfile: selection}}
	target := processing.LocalTextTarget{EmbeddingServer: selection.Target.Server, EmbeddingModel: selection.Target.Model, EmbeddingDimensions: selection.Target.Dimensions}
	cfg, _, err := localTextServerCandidateWithRetainedMedia(config.Default(), choice, target, config.LocalTextProfile)
	require.NoError(t, err)
	grantLegacyLocalText(t, root, cfg, true)
	require.NoError(t, saveLocalText(root, choice))
	stop, _ := startServeReady(t)
	defer stop()
	settleDaemon(t)
	connection, err := daemonconn.Ensure(t.Context())
	require.NoError(t, err)
	defer func() { require.NoError(t, connection.Close()) }()
	status, err := connection.API().GetLocalTextStatus(t.Context())
	require.NoError(t, err)
	require.True(t, status.Active, "indexing and semantic search keep the earlier approval")
	require.Equal(t, "on", status.State)
	require.Equal(t, strings.TrimPrefix(server.URL, "http://"), status.Server)
	saved, err := readLocalText(root)
	require.NoError(t, err)
	require.Equal(t, choice.Targets, saved.Targets, "the saved selection is unchanged")
}

func TestLocalTextUpgradeDoesNotGrantUnapprovedConsent(t *testing.T) {
	root := upgradeEnv(t)
	recordLocalEmbeddingServer(t, embedlocal.Granite30MModel)
	// Revoked and never re-approved: nothing is active under any identity.
	cfg, err := localTextCandidate(config.Default(), "local", config.LocalTextProfile, embedlocal.Granite30MModel)
	require.NoError(t, err)
	grantLegacyLocalText(t, root, cfg, true)
	layout := home.Layout{Root: root}
	catalog, err := store.Open(t.Context(), layout.DBPath())
	require.NoError(t, err)
	blobs, err := blob.New(store.NewPackCatalog(catalog), layout.BlobsDir())
	require.NoError(t, err)
	legacy, err := cfg.WithLocalTextRendition(config.LocalTextIdentity{Legacy: true})
	require.NoError(t, err)
	bundle, err := configureEmbeddingRuntimeBundle(legacy)
	require.NoError(t, err)
	profiles, err := executableProcessingProfiles(legacy, bundle)
	require.NoError(t, err)
	service, err := processing.NewService(t.Context(), processing.ServiceConfig{Catalog: catalog, Blobs: blobs, Gate: api.NewOperationGate(), Profiles: profiles,
		Principal: "daemon:operator", Scope: "document-processing", SpoolDirectory: layout.BlobTmpDir()})
	require.NoError(t, err)
	_, err = service.RevokeConsent(t.Context())
	require.NoError(t, err)
	service.Stop()
	require.NoError(t, blobs.Close())
	require.NoError(t, catalog.Close())
	require.NoError(t, saveLocalText(root, config.LocalTextConfig{Profile: config.LocalTextProfile, Server: "local"}))
	stop, _ := startServeReady(t)
	defer stop()
	connection, err := daemonconn.Ensure(t.Context())
	require.NoError(t, err)
	defer func() { require.NoError(t, connection.Close()) }()
	status, err := connection.API().GetLocalTextStatus(t.Context())
	require.NoError(t, err)
	require.False(t, status.Active, "a withdrawn approval stays withdrawn after an upgrade")
	require.Equal(t, "consent_withdrawn", status.Reason)
}

// writeOfficeConfig pins a LibreOffice path that does not exist. The daemon
// logs that the renderer is unavailable and keeps serving; the recipe's
// identity still moves, which is what the test needs.
func writeOfficeConfig(t *testing.T, root string) {
	t.Helper()
	body := fmt.Sprintf("[office_pdf]\nlibreoffice = %q\nlibreoffice_sha256 = %q\n", "/opt/synthetic/soffice.bin", strings.Repeat("a", 64))
	require.NoError(t, os.WriteFile(filepath.Join(root, "config.toml"), []byte(body), 0o600))
}
