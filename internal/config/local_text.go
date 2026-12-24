package config

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/localtext"
	"go.kenn.io/docbank/document/openaicompat"
	"go.kenn.io/docbank/document/plaintext"
	"go.kenn.io/kit/embedlocal"
)

const LocalTextProfile = "local-text"

// LocalTextConfig selects vault-wide, ongoing text indexing after approval.
type LocalTextConfig struct {
	Version int    `json:"version"`
	Profile string `json:"profile"`
	Server  string `json:"server"`

	Targets map[string]LocalTextSelection `json:"targets,omitempty"`
}

type LocalTextSelection struct {
	Target   LocalTextServer   `json:"target"`
	Media    *LocalTextServer  `json:"media,omitempty"`
	Bindings map[string]string `json:"bindings,omitempty"`
}

type LocalTextServer struct {
	Server     string `json:"server"`
	Model      string `json:"model"`
	Dimensions int    `json:"dimensions"`
}

func localTextFingerprint(value string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte("docbank/local-text/v1/"+value)))
}

// WithLocalText supplies the built-in text profile. Runtime discovery
// remains lazy and performs no network access here.
func (c Config) WithLocalText(model string) (Config, error) {
	if model == "" {
		model = embedlocal.TextModel
	}
	info, ok := embedlocal.TextInfoFor(model)
	if !ok {
		return c, fmt.Errorf("unknown local text model %q", model)
	}
	var err error
	if _, exists := c.ProcessingProfiles[LocalTextProfile]; exists {
		return c, fmt.Errorf("processing profile %q is reserved for local text", LocalTextProfile)
	}
	// Every reader runs on this host. The Office reader joins the descriptor only
	// when the operator pinned a sandboxed LibreOffice in [office_pdf].
	var rendition RenditionProfileConfig
	if c.LocalTextRendition != nil {
		rendition = *c.LocalTextRendition
	} else if rendition, err = localTextCompositeRendition(c.OfficePDF != nil, false, false); err != nil {
		return c, err
	}
	h := localTextFingerprint
	c.RenditionProfiles = maps.Clone(c.RenditionProfiles)
	c.RenditionProfiles[LocalTextProfile] = rendition
	embedding := EmbeddingProfileConfig{
		Activation: "optional", CompatibilityID: "nomic/search/v1", DescriptorID: openaicompat.ProviderID,
		Dimensions: 768, DocumentFormatter: openaicompat.DocumentFormatterV1,
		QueryFormatter: openaicompat.QueryFormatterV1, InputKind: "rendition_chunk", MaxBatchItems: embedlocal.BatchItems,
		MaxInputBytes: 1 << 20, MaxInputTokens: 1024, MaxResponseBytes: 32 << 20,
		Metric: "cosine", Model: "nomic-embed-text", Normalization: "unit_length", ScalarEncoding: "float32",
		ModelInput: EmbeddingModelInputConfig{Profile: string(document.ModelInputProfileNomic)},
		Chunk: EmbeddingChunkConfig{ //nolint:gosec // This fingerprint identifies chunk policy.
			ContextFingerprint: h("chunk-context"), Formatter: "chunk/v1", MaxTokens: 1024,
			OverlapTokens: 128, Tokenizer: "unicode-runes", TokenizerRevision: "v1", TruncationPolicy: "reject_indivisible"},
		Runtime: &EmbeddingRuntimeConfig{AdapterContract: "docbank-openai-compatible-embeddings/v1",
			ModelRevision: "nomic-embed-text-v1.5", DeploymentEpoch: "nomic-embed-text-v1.5",
			RequestTimeout: Duration(embedlocal.RequestTimeout), MaxRequestBytes: 2 << 20},
	}
	if info.Name != embedlocal.TextModel {
		embedding.Model, embedding.Dimensions = info.Name, info.Dimensions
		embedding.CompatibilityID = "granite-embedding-30m/search/v1"
		embedding.ModelInput = EmbeddingModelInputConfig{Profile: string(document.ModelInputProfileCustom), CompatibilityID: embedding.CompatibilityID,
			Document: EmbeddingModelInputEncoderConfig{Mode: "text", Template: info.DocumentPrefix + "{{content}}"},
			Query:    EmbeddingModelInputEncoderConfig{Mode: "text", Template: info.QueryPrefix + "{{content}}"}}
		embedding.Runtime.ModelRevision, embedding.Runtime.DeploymentEpoch = "granite-embedding-30m-english-f16", "granite-embedding-30m-english-f16"
		embedding.Chunk.MaxTokens, embedding.MaxInputTokens = info.MaxTokens-2, info.MaxTokens-2
	}
	embedding, err = LocalTextEmbedding(embedding, "")
	if err != nil {
		return c, err
	}
	c.EmbeddingProfiles[LocalTextProfile] = embedding
	c.RetrievalProfiles[LocalTextProfile] = RetrievalProfileConfig{LexicalLimit: 100, VectorLimit: 100}
	c.ProcessingProfiles[LocalTextProfile] = ProcessingProfileConfig{
		Rendition: LocalTextProfile, Embeddings: []string{LocalTextProfile}, Retrieval: LocalTextProfile,
		AttachmentPolicyFingerprint: h("attachments"), CompletenessFingerprint: h("completeness"),
		ConsentFingerprint: h("consent"), LexicalSegmenterFingerprint: h("segmenter"),
		MaxDocumentChars: 16 << 20, MaxSegmentRunes: 4096, MaxUnitRunes: 16 << 20,
		NormalizerFingerprint: h("normalizer"), SanitizerFingerprint: h("sanitizer"),
		RetainSanitizedMarkdown: true, TrustBoundary: "vault",
	}
	return c, nil
}

// localTextRendition binds one local-text rendition descriptor to the stable
// anonymous binding identities. Every variant shares them, so only the
// descriptor and limits tell one identity from another.
func localTextRendition(adapter string, descriptor document.RenditionDescriptor, maxBytes int64, maxUnits int) RenditionProfileConfig {
	h := localTextFingerprint
	return RenditionProfileConfig{ //nolint:gosec // Stable anonymous binding identities contain no credentials.
		AdapterContract: adapter, AuthorizationFingerprint: h("render-authorization"),
		CredentialBinding: "credential:local-text", DeploymentFingerprint: h("render-deployment"),
		DescriptorID: descriptor.ID, DescriptorFingerprint: descriptor.Fingerprint,
		DisclosureFingerprint: h("render-disclosure"), MaxDocumentBytes: maxBytes,
		MaxResponseBytes: 64 << 20, MaxUnits: maxUnits, RequestedArtifacts: []string{"structured_evidence"},
		TrustBoundary: string(descriptor.TrustBoundary), UploadOptionsFingerprint: h("render-upload"),
	}
}

func localTextCompositeRendition(office, beforeNativeOffice, beforeHyperlinkDrop bool) (RenditionProfileConfig, error) {
	descriptor, err := localtext.Descriptor(localtext.Profile{OfficeEnabled: office,
		BeforeNativeOffice: beforeNativeOffice, BeforeHyperlinkDrop: beforeHyperlinkDrop})
	if err != nil {
		return RenditionProfileConfig{}, err
	}
	return localTextRendition(localtext.AdapterContract, descriptor, localtext.MaxDocumentBytes, localtext.MaxUnits), nil
}

// earlierLocalTextOffice stands in for [office_pdf] when a config needs the
// other Office setting. It names no real file and opens nothing: the daemon
// builds such a config only to read an earlier profile's consent requests.
// The path is absolute on every platform, so the Office runtime accepts it.
var earlierLocalTextOffice = OfficePDFConfig{LibreOffice: filepath.Join(os.TempDir(), "docbank-earlier-local-text", "soffice.bin"), LibreOfficeSHA256: strings.Repeat("0", 64)}

// EarlierLocalTextConfigs returns copies of the config under which the
// built-in local-text profile held a different rendition identity: the
// plain-text-only reader every earlier release shipped, the composite reader
// with [office_pdf] switched, and the composite from before DOCX, XLSX and PPTX
// had a native reader, and the first native release that refused every external
// relationship, each with and without [office_pdf]. Consent binds to the
// exact profile fingerprint, so the daemon reads each earlier identity's consent and carries
// it forward instead of silently dropping an upgraded vault's approval.
func (c Config) EarlierLocalTextConfigs() ([]Config, error) {
	plain, err := plaintext.New(plaintext.Profile{MaxDocumentBytes: plaintext.MaxDocumentBytes})
	if err != nil {
		return nil, err
	}
	legacy := c
	legacy.LocalTextRendition = new(localTextRendition("docbank-plaintext-rendition/v1", plain.Descriptor(), plaintext.MaxDocumentBytes, 1))
	toggled := c
	toggled.LocalTextRendition = nil
	toggled.OfficePDF = nil
	if c.OfficePDF == nil {
		toggled.OfficePDF = new(earlierLocalTextOffice)
	}
	configs := []Config{legacy, toggled}
	// Each earlier composite held one identity for each [office_pdf] setting,
	// whichever one the operator has now: the converter-only release, then the
	// first native Office release that refused every external relationship.
	for _, beforeHyperlinkDrop := range []bool{false, true} {
		for _, withOffice := range []bool{true, false} {
			rendition, err := localTextCompositeRendition(withOffice, !beforeHyperlinkDrop, beforeHyperlinkDrop)
			if err != nil {
				return nil, err
			}
			before := c
			before.LocalTextRendition = &rendition
			switch {
			case withOffice && c.OfficePDF != nil:
			case withOffice:
				before.OfficePDF = new(earlierLocalTextOffice)
			default:
				before.OfficePDF = nil
			}
			configs = append(configs, before)
		}
	}
	return configs, nil
}

// LocalTextEmbedding keeps the model and input identity while moving its transport.
func LocalTextEmbedding(p EmbeddingProfileConfig, mode string) (EmbeddingProfileConfig, error) {
	info, ok := embedlocal.TextInfoFor(p.Model)
	if p.Runtime == nil || p.Runtime.AdapterContract != "docbank-openai-compatible-embeddings/v1" || !ok || p.MaxInputTokens > info.MaxTokens-2 {
		return p, errors.New("model or input contract differs from local Nomic")
	}
	p.Runtime = new(*p.Runtime)
	p.Runtime.Managed, p.Runtime.ServerMode = true, mode
	p.Runtime.ProviderEgressConfig = ProviderEgressConfig{}
	p.Embedder = nil
	p.AuthorizationFingerprint, p.DisclosureFingerprint = localTextFingerprint("embed-authorization"), localTextFingerprint("embed-disclosure")
	p.CredentialBinding, p.TrustBoundary = "credential:local-text", string(document.EmbeddingTrustOperatorNetwork)
	_, err := ManagedEmbeddingProfile(p, nil)
	return p, err
}

// ManagedEmbedding identifies the daemon-owned Kit provider override.
func ManagedEmbedding(p EmbeddingProfileConfig) bool {
	return p.Runtime != nil && p.Runtime.AdapterContract == "docbank-openai-compatible-embeddings/v1" &&
		p.Runtime.Managed
}

// ManagedEmbeddingProfile derives the same stable provider policy at validation
// and runtime construction. Discovery is injected only by the runtime owner.
func ManagedEmbeddingProfile(p EmbeddingProfileConfig, resolve func(context.Context) (string, error)) (openaicompat.Profile, error) {
	info, ok := embedlocal.TextInfoFor(p.Model)
	if p.Runtime == nil || !ok || p.Dimensions != info.Dimensions {
		return openaicompat.Profile{}, errors.New("managed embeddings require a known model with its catalog dimensions")
	}
	input, err := embeddingModelInputContract(p.ModelInput)
	if err != nil {
		return openaicompat.Profile{}, err
	}
	mode := p.Runtime.ServerMode
	if mode == "" {
		mode = "auto"
	}
	if resolve == nil {
		resolve = func(context.Context) (string, error) {
			return "", errors.New("local embeddings runtime is unavailable")
		}
	}
	d, err := document.NewEmbeddingDescriptor(EmbeddingDescriptor(p, input))
	if err != nil {
		return openaicompat.Profile{}, err
	}
	profile := openaicompat.Profile{ManagedService: "kit-embed", SelectionMode: mode, ResolveOrigin: resolve,
		Descriptor: d, ModelInput: input, DeploymentEpoch: p.Runtime.DeploymentEpoch,
		RequestTimeout: p.Runtime.RequestTimeout.Std(), MaxBatchItems: p.MaxBatchItems, MaxInputBytes: p.MaxInputBytes,
		MaxRequestBytes: p.Runtime.MaxRequestBytes, MaxResponseBytes: p.MaxResponseBytes,
	}
	fingerprint, err := openaicompat.PolicyFingerprint(profile)
	if err != nil {
		return profile, err
	}
	d.PolicyFingerprint, d.Fingerprint = fingerprint, ""
	profile.Descriptor, err = document.NewEmbeddingDescriptor(d)
	return profile, err
}

func EmbeddingDescriptor(profile EmbeddingProfileConfig, modelInput document.ModelInputContract) document.EmbeddingDescriptor {
	runtime := profile.Runtime
	modes := []document.ModelInputMode{modelInput.Document.Mode}
	supportsQuery := runtime.AdapterContract == "docbank-standard-embedding-bridge/v2" ||
		runtime.AdapterContract == "docbank-openai-compatible-embeddings/v1" ||
		(runtime.AdapterContract == "docbank-voyage-embeddings/v1" && profile.InputKind == string(document.EmbeddingInputRenditionChunk))
	if supportsQuery && modelInput.Query.Mode != modelInput.Document.Mode {
		modes = append(modes, modelInput.Query.Mode)
	}
	return document.EmbeddingDescriptor{ID: profile.DescriptorID,
		ContractVersion: document.EmbeddingProviderContractVersion, PolicyFingerprint: strings.Repeat("0", 64),
		TrustBoundary: document.EmbeddingTrustBoundary(profile.TrustBoundary), Model: profile.Model,
		ModelRevision: runtime.ModelRevision, Dimension: profile.Dimensions, Metric: profile.Metric,
		Normalization: profile.Normalization, ScalarEncoding: profile.ScalarEncoding,
		DocumentFormatter: profile.DocumentFormatter, QueryFormatter: profile.QueryFormatter,
		InputKinds:      []document.EmbeddingInputKind{document.EmbeddingInputKind(profile.InputKind)},
		CompatibilityID: profile.CompatibilityID, SupportsTextQuery: supportsQuery,
		ModelInput: modelInput, SupportedRequestModes: modes}
}
