package processing

import (
	"context"

	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/internal/config"
	"go.kenn.io/docbank/internal/store"
)

// LocalLayoutProfileName is the built-in profile that reads PDFs and images
// through the configured local layout engine.
const LocalLayoutProfileName = config.LocalLayoutProfile

// NewLocalLayoutProfile binds a local layout provider to the built-in profile.
// Every value except the provider's own descriptor is fixed, so the profile
// fingerprint changes only when the engine contract or limits change.
func NewLocalLayoutProfile(provider document.RenditionProvider) (string, ProfileConfig, error) {
	descriptor := provider.Descriptor()
	h := func(part string) string { return store.LengthPrefixedSHA256("docbank/local-layout-" + part + "/v1") }
	binding := h("source")
	profile := document.ProcessingProfileV1{
		ContractVersion: document.ProcessingProfileContractV1,
		Rendition: &document.RenditionBindingV1{ //nolint:gosec // Contains a stable non-secret local binding identity.
			Name: LocalLayoutProfileName, AdapterContract: "docbank-local-layout/v1",
			Descriptor:               document.ProviderDescriptorV1{ID: descriptor.ID, Fingerprint: descriptor.Fingerprint},
			AuthorizationFingerprint: store.LengthPrefixedSHA256("docbank/local-layout-authorization/v1", binding),
			CredentialBinding:        "credential:local-layout",
			DeploymentFingerprint:    binding,
			DisclosureFingerprint:    store.LengthPrefixedSHA256("docbank/local-layout-disclosure/v1", binding),
			TrustBoundary:            string(descriptor.TrustBoundary), MaxDocumentBytes: 200 << 20,
			MaxResponseBytes: 64 << 20, MaxUnits: 2_000,
			RequestedArtifacts:       []document.EvidenceArtifactRole{document.EvidenceArtifactStructured},
			UploadOptionsFingerprint: store.LengthPrefixedSHA256("docbank/local-layout-upload/v1", binding),
		},
		EvidenceLexical: document.EvidenceLexicalPolicyV1{
			CompletenessFingerprint: h("completeness"), LexicalSegmenterFingerprint: h("segmenter"),
			MaxDocumentChars: 16 << 20, MaxSegmentRunes: 1 << 20, MaxUnitRunes: 1 << 20,
			NormalizedEvidenceContract: document.NormalizedEvidenceContractV1, NormalizerFingerprint: h("normalizer"),
			RenditionContract: document.RenditionContractV1, SanitizerFingerprint: h("sanitizer"),
			SourceEvidenceContract: document.SourceEvidenceContractV1,
		},
		Retrieval: document.RetrievalPolicyV1{LexicalLimit: 100, VectorLimit: 100},
		RetentionDisclosure: document.RetentionDisclosurePolicyV1{
			AttachmentPolicyFingerprint: h("attachments"),
			ConsentFingerprint:          store.LengthPrefixedSHA256("docbank/local-layout-consent/v1", binding),
			RetainSanitizedMarkdown:     true, RetainTypedArtifacts: true,
			TrustBoundary: string(descriptor.TrustBoundary),
		},
	}
	return LocalLayoutProfileName, ProfileConfig{Profile: profile, RenditionProvider: provider}, nil
}

// InitializeLocalConsent grants consent to a built-in profile that runs only
// on this host, unless the owner already decided. A revoked or expired
// decision stays as it is.
func (service *Service) InitializeLocalConsent(ctx context.Context, name string) error {
	p, ok := service.profiles[name]
	if !ok {
		return ErrProfileNotConfigured
	}
	for _, request := range service.profileConsentRequests(p) {
		_, err := service.catalog.AuthorizeProviderOperation(ctx, request)
		state, err := processingConsentState(err)
		if err != nil {
			return err
		}
		if state == "required" {
			return service.grantProfileConsent(ctx, p, nil)
		}
	}
	return nil
}
