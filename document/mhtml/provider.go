// Package mhtml implements the bounded local rendition provider for RFC 2557
// MHTML web archives, including legacy .doc files that hold such an archive.
//
// The provider parses the archive in memory and never touches the network.
// It keeps text, drops scripts, stylesheets and every other active element,
// and counts but does not follow each reference to a resource outside the
// archive.
package mhtml

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/internal/formatdetect"
	"go.kenn.io/docbank/document/internal/mhtmlparse"
	"go.kenn.io/docbank/document/internal/providerutil"
	"go.kenn.io/docbank/internal/recordtime"
)

const (
	providerID = "mhtml.in-process-v1"
	provider   = providerutil.Provider("mhtml")
	// Changes to admission, normalization, budgets or counting need a new version.
	policyVersion = "mhtml/v1:rfc2557-html-parts;complete-or-reject;text-only;no-network;charset-utf8;" +
		"input=profile;units=80x48;evidence-section;warnings=converted_format,external_references_blocked"
)

// Profile fixes the source size and cumulative virtual units; zero is invalid.
type Profile struct {
	MaxDocumentBytes int64
	MaxUnits         int64
}

// Provider renders verified archive bytes without network access.
type Provider struct {
	descriptor document.RenditionDescriptor
	profile    Profile
}

// New snapshots validated limits into an immutable provider identity.
func New(profile Profile) (*Provider, error) {
	if profile.MaxDocumentBytes < 1 || profile.MaxDocumentBytes > formatdetect.MaxDocumentBytes {
		return nil, fmt.Errorf("mhtml: max document bytes must be between 1 and %d", formatdetect.MaxDocumentBytes)
	}
	if profile.MaxUnits < 1 || profile.MaxUnits > 1_000_000 {
		return nil, errors.New("mhtml: max units must be between 1 and 1000000")
	}
	identity := policyVersion + "\x00" + formatdetect.DetectionImplementationID + "\x00" +
		strconv.FormatInt(profile.MaxDocumentBytes, 10) + "\x00" + strconv.FormatInt(profile.MaxUnits, 10)
	descriptor, err := document.NewRenditionDescriptor(document.RenditionDescriptor{
		ID: providerID, ContractVersion: document.RenditionProviderContractVersion,
		PolicyFingerprint: providerutil.SHA256Hex([]byte(identity)), TrustBoundary: document.RenditionTrustLocalProcess,
		SupportedFormats: []document.RenditionFormatCapability{{
			MediaFamily: "text", MediaType: document.MHTMLMediaType, InputKind: document.RenditionInputOriginalFile,
		}},
		ReturnsStructured: true, ArtifactRoles: []document.EvidenceArtifactRole{document.EvidenceArtifactStructured},
	})
	if err != nil {
		return nil, fmt.Errorf("mhtml: descriptor: %w", err)
	}
	return &Provider{descriptor: descriptor, profile: profile}, nil
}

// Descriptor returns a defensive copy of the provider identity.
func (p *Provider) Descriptor() document.RenditionDescriptor {
	if p == nil {
		return document.RenditionDescriptor{}
	}
	return providerutil.CloneDescriptor(p.descriptor)
}

// Render verifies authorized bytes and produces one section unit for each
// HTML part, the archive's root page first.
func (p *Provider) Render(ctx context.Context, upload document.AuthorizedUpload, authorization document.RenditionAuthorization) (document.RenditionResult, error) {
	if p == nil {
		return document.RenditionResult{}, errors.New("mhtml: provider is required")
	}
	metadata := upload.Metadata()
	if metadata.ByteLength <= 0 || metadata.ByteLength > p.profile.MaxDocumentBytes {
		return document.RenditionResult{}, rejected("input exceeds the MHTML byte limit")
	}
	if err := ctx.Err(); err != nil {
		return document.RenditionResult{}, provider.Canceled(err)
	}
	started := recordtime.Now().UTC()
	data, err := providerutil.ReadAuthorizedUpload(ctx, upload, metadata, string(provider))
	if err != nil {
		return document.RenditionResult{}, err
	}
	archive, err := mhtmlparse.Parse(data, formatdetect.MHTMLLimits(), mhtmlparse.IsHTML)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return document.RenditionResult{}, provider.Canceled(ctxErr)
	}
	switch {
	case errors.Is(err, mhtmlparse.ErrLimit):
		return document.RenditionResult{}, rejected("MHTML archive exceeds its bounds")
	case err != nil:
		return document.RenditionResult{}, unsupported()
	}
	// The declared root leads, so a unit order never depends on part position.
	root, _ := archive.Root()
	order := []int{root.Index}
	for index, part := range archive.Parts {
		if index != root.Index && mhtmlparse.IsHTML(part.MediaType) {
			order = append(order, index)
		}
	}
	// An HTML part that failed to decode rejects the archive rather than
	// extracting from a subset of its pages.
	externalReferences := false
	for _, index := range order {
		part := archive.Parts[index]
		if part.Undecodable || part.Body == nil {
			return document.RenditionResult{}, unsupported()
		}
		externalReferences = externalReferences || archive.HasExternalReference(part.Body)
	}

	evidence := document.SourceEvidenceV1{
		ContractVersion: document.SourceEvidenceContractV1, Family: "text",
		UnitKind: document.EvidenceUnitSection, Completeness: document.EvidenceComplete,
	}
	budget := providerutil.NewBudget(p.profile.MaxUnits, int64(authorization.MaxTotalResultBytes))
	for index, partIndex := range order {
		if err := ctx.Err(); err != nil {
			return document.RenditionResult{}, provider.Canceled(err)
		}
		maxRunes, ok := budget.MaxRunes()
		if !ok {
			return document.RenditionResult{}, rejected("MHTML output exceeds its limit")
		}
		markdown, err := document.RenditionMarkdownFromHTML(archive.Parts[partIndex].Body, int(maxRunes))
		if ctxErr := ctx.Err(); ctxErr != nil {
			return document.RenditionResult{}, provider.Canceled(ctxErr)
		}
		if errors.Is(err, document.ErrRenditionXHTMLBudget) {
			return document.RenditionResult{}, rejected("MHTML normalization exceeds its limit")
		}
		if err != nil {
			return document.RenditionResult{}, unsupported()
		}
		if !budget.Take(markdown) {
			return document.RenditionResult{}, rejected("MHTML output exceeds its limit")
		}
		evidence.Units = append(evidence.Units, document.SourceEvidenceUnitV1{Order: index, Text: markdown,
			Locator: document.SourceEvidenceLocatorV1{
				Kind: document.EvidenceLocatorSection, IndexOrigin: document.EvidenceIndexOriginNone,
				Name: "part-" + strconv.Itoa(partIndex),
			}})
	}
	if err := document.ValidateSourceEvidenceV1(evidence); err != nil {
		return document.RenditionResult{}, rejected("MHTML evidence exceeds its limits")
	}
	receipt, err := providerutil.NewReceipt(provider, providerutil.Receipt{
		Descriptor: p.descriptor, Authorization: authorization, SourceSHA256: metadata.SHA256,
		OperationID: "mhtml-" + authorization.RenditionRequestFingerprint, StartedAt: started, CompletedAt: recordtime.Now().UTC(),
		Warnings: warnings(metadata.Filename, externalReferences),
		Usage:    document.RenditionUsage{Requests: 1, InputBytes: int64(len(data)), OutputBytes: budget.OutputBytes(), Units: budget.Units()},
	})
	if err != nil {
		return document.RenditionResult{}, err
	}
	result := document.RenditionResult{Evidence: evidence, Receipt: receipt}
	if err := document.ValidateRenditionResult(p.descriptor, authorization, result); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return document.RenditionResult{}, provider.Canceled(ctxErr)
		}
		return document.RenditionResult{}, rejected("MHTML result exceeds its authorization")
	}
	return result, nil
}

// warnings lists stable receipt codes. "converted_format" marks a .doc name
// that held a web archive; it is absent when the filename is withheld.
func warnings(filename string, externalReferences bool) []string {
	var codes []string
	if strings.EqualFold(filepath.Ext(filename), ".doc") {
		codes = append(codes, document.RenditionWarningConvertedFormat)
	}
	if externalReferences {
		codes = append(codes, "external_references_blocked")
	}
	return codes
}

func rejected(message string) error {
	return provider.Classified(document.RenditionErrorPolicyRejected, message, nil)
}

func unsupported() error {
	return provider.Classified(document.RenditionErrorUnsupportedInput, "MHTML archive is malformed or unsupported", nil)
}

var _ document.RenditionProvider = (*Provider)(nil)
