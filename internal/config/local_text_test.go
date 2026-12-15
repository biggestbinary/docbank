package config

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/openaicompat"
	"go.kenn.io/kit/embedlocal"
)

func TestLocalTextConfigurationRejections(t *testing.T) {
	cfg := validProcessingConfig()
	cfg.CredentialBindings = map[string]CredentialBindingConfig{"embedding-primary": {EnvironmentVariable: "DOCBANK_TEST_REVISION_KEY"}}
	profile := cfg.EmbeddingProfiles["semantic"]
	profile.Model, profile.Dimensions = "nomic-embed-text", 768
	profile.DescriptorID, profile.TrustBoundary = openaicompat.ProviderID, string(document.EmbeddingTrustOperatorNetwork)
	profile.DocumentFormatter, profile.QueryFormatter = openaicompat.DocumentFormatterV1, openaicompat.QueryFormatterV1
	profile.ModelInput, profile.CompatibilityID = EmbeddingModelInputConfig{Profile: string(document.ModelInputProfileNomic)}, "nomic/search/v1"
	profile.Runtime = &EmbeddingRuntimeConfig{AdapterContract: "docbank-openai-compatible-embeddings/v1",
		Endpoint: "http://127.0.0.1:12345", ModelRevision: "source-revision", ProviderRevisionHeader: "X-Model-Revision",
		RequestTimeout: Duration(time.Second), MaxRequestBytes: 1 << 20, AllowedCIDRs: []string{"127.0.0.0/8"},
		ProxyMode: "disabled", ConnectTimeout: Duration(time.Second), KeepAlive: Duration(time.Second), TLSHandshakeTimeout: Duration(time.Second)}
	cfg.EmbeddingProfiles["semantic"] = profile
	require.NoError(t, cfg.Validate())
	_, err := LocalTextEmbedding(profile, "local")
	require.ErrorContains(t, err, "openaicompat: exactly one deployment epoch or provider revision header is required")
	require.False(t, profile.Runtime.Managed)
	require.Empty(t, profile.Runtime.ServerMode)
	cfg.ProcessingProfiles[LocalTextProfile] = cfg.ProcessingProfiles["archive"]
	_, err = cfg.WithLocalText("nomic-embed-text")
	require.ErrorContains(t, err, "reserved for local text")
}

func TestLocalTextPreservesFormattedInputCapacity(t *testing.T) {
	cfg, err := Default().WithLocalText("nomic-embed-text")
	require.NoError(t, err)
	profile := cfg.EmbeddingProfiles[LocalTextProfile]
	profile.ModelInput = EmbeddingModelInputConfig{Profile: "custom/v1", CompatibilityID: profile.CompatibilityID,
		Document: EmbeddingModelInputEncoderConfig{Mode: "text", Template: "{{content}}"},
		Query:    EmbeddingModelInputEncoderConfig{Mode: "text", Template: "{{content}}"}}
	profile.MaxInputTokens = 2046
	moved, err := LocalTextEmbedding(profile, "local")
	require.NoError(t, err)
	require.Equal(t, profile.ModelInput, moved.ModelInput)
	profile.MaxInputTokens = 2047
	_, err = LocalTextEmbedding(profile, "local")
	require.ErrorContains(t, err, "model or input contract differs from local Nomic")
}

func TestLocalTextTransportDefaults(t *testing.T) {
	cfg, err := Default().WithLocalText("nomic-embed-text")
	require.NoError(t, err)
	local := cfg.EmbeddingProfiles[LocalTextProfile]
	require.Equal(t, 8, local.MaxBatchItems)
	require.Equal(t, 5*time.Minute, local.Runtime.RequestTimeout.Std())

	local.MaxBatchItems = 23
	local.Runtime.RequestTimeout = Duration(42 * time.Second)
	local.Runtime.Endpoint = "http://127.0.0.1:12345"
	local.Runtime.Managed = false
	cfg.EmbeddingProfiles["remote"] = local
	remote, err := cfg.EmbeddingProfile("remote")
	require.NoError(t, err)
	require.Equal(t, 23, remote.MaxBatchItems)
	require.Equal(t, 42*time.Second, remote.Runtime.RequestTimeout.Std())
	moved, err := LocalTextEmbedding(remote, "local")
	require.NoError(t, err)
	require.Equal(t, 23, moved.MaxBatchItems)
	require.Equal(t, 42*time.Second, moved.Runtime.RequestTimeout.Std())
}

func TestLocalTextGraniteModel(t *testing.T) {
	info, ok := embedlocal.TextInfoFor(embedlocal.Granite30MModel)
	require.True(t, ok)
	cfg, err := Default().WithLocalText(info.Name)
	require.NoError(t, err)
	profile := cfg.EmbeddingProfiles[LocalTextProfile]
	require.Equal(t, info.Dimensions, profile.Dimensions)
	require.Equal(t, info.MaxTokens-2, profile.Chunk.MaxTokens)
	require.Equal(t, info.MaxTokens-2, profile.MaxInputTokens)
	require.Equal(t, info.DocumentPrefix+"{{content}}", profile.ModelInput.Document.Template)
	require.Equal(t, info.QueryPrefix+"{{content}}", profile.ModelInput.Query.Template)
	profile.MaxInputTokens = 1024
	_, err = LocalTextEmbedding(profile, "local")
	require.Error(t, err)
	profile.Dimensions++
	_, err = ManagedEmbeddingProfile(profile, nil)
	require.Error(t, err)
}

func TestLocalTextNomicFingerprint(t *testing.T) {
	cfg, err := Default().WithLocalText(embedlocal.TextModel)
	require.NoError(t, err)
	profile, err := cfg.ProcessingProfile(LocalTextProfile)
	require.NoError(t, err)
	_, fingerprints, err := document.CanonicalProfile(profile.Document)
	require.NoError(t, err)
	require.Equal(t, "402b15fcfdce26f18fa910e1b08c49ca8e22df4f10ba82d79d6ef74010ad370f", fingerprints.Profile)
}

// TestLocalTextIdentities pins the built-in recipe identities that earlier
// releases granted consent against. Consent binds to the exact profile
// fingerprint, so these values must never drift.
func TestLocalTextIdentities(t *testing.T) {
	fingerprint := func(t *testing.T, model string, identity LocalTextIdentity) string {
		t.Helper()
		cfg := mustIdentity(t, model, identity)
		profile, err := cfg.ProcessingProfile(LocalTextProfile)
		require.NoError(t, err)
		_, fingerprints, err := document.CanonicalProfile(profile.Document)
		require.NoError(t, err)
		return fingerprints.Profile
	}
	legacy := LocalTextIdentity{Legacy: true}
	require.Equal(t, "d1f826046b2db49311c21df0b54e24d11d51116250749ab71c89c49aa84c86ff", fingerprint(t, embedlocal.TextModel, legacy))
	require.Equal(t, "646ab62dcf8c84e2f475ca24280f30150c08050121bfd2be0478a942c2ed1caf", fingerprint(t, embedlocal.Granite30MModel, legacy))
	require.Equal(t, "402b15fcfdce26f18fa910e1b08c49ca8e22df4f10ba82d79d6ef74010ad370f", fingerprint(t, embedlocal.TextModel, LocalTextIdentity{}))
	require.NotEqual(t, fingerprint(t, embedlocal.TextModel, LocalTextIdentity{}), fingerprint(t, embedlocal.TextModel, LocalTextIdentity{Office: true}))

	// WithLocalText follows the vault's [office_pdf] setting.
	plain, err := Default().WithLocalText(embedlocal.TextModel)
	require.NoError(t, err)
	withOffice := Default()
	withOffice.OfficePDF = &OfficePDFConfig{LibreOffice: "/opt/office/soffice.bin", LibreOfficeSHA256: strings.Repeat("a", 64)}
	office, err := withOffice.WithLocalText(embedlocal.TextModel)
	require.NoError(t, err)
	require.Equal(t, plain.RenditionProfiles[LocalTextProfile].DescriptorFingerprint,
		mustIdentity(t, embedlocal.TextModel, LocalTextIdentity{}).RenditionProfiles[LocalTextProfile].DescriptorFingerprint)
	require.Equal(t, office.RenditionProfiles[LocalTextProfile].DescriptorFingerprint,
		mustIdentity(t, embedlocal.TextModel, LocalTextIdentity{Office: true}).RenditionProfiles[LocalTextProfile].DescriptorFingerprint)
}

func mustIdentity(t *testing.T, model string, identity LocalTextIdentity) Config {
	t.Helper()
	cfg, err := Default().WithLocalText(model)
	require.NoError(t, err)
	cfg, err = cfg.WithLocalTextRendition(identity)
	require.NoError(t, err)
	return cfg
}
