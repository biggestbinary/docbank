// Package localtext implements the one local rendition provider behind the
// built-in local-text profile.
//
// It routes each admitted source to the local reader for its format: plain
// text, email, web archives, EPUB, PDF (embedded text) and,
// DOCX, XLSX and PPTX through the native Office reader and, when the sandboxed
// LibreOffice converter is configured, the legacy Office, OpenDocument, RTF and
// Visio formats. Every reader runs on this host and none opens a network
// connection, so the provider needs no hosted-provider consent.
//
// Each reader keeps its own limits and warnings. This package only chooses the
// reader, binds its result to the composite descriptor, and tags the receipt
// with the detected source format.
package localtext

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/epub"
	"go.kenn.io/docbank/document/internal/providerutil"
	"go.kenn.io/docbank/document/mhtml"
	"go.kenn.io/docbank/document/ooxml"
	"go.kenn.io/docbank/document/pdftext"
	"go.kenn.io/docbank/document/plaintext"
	"go.kenn.io/docbank/document/renderpdf"
)

const (
	// AdapterContract selects this provider in a daemon rendition profile.
	AdapterContract = "docbank-local-text-rendition/v1"
	// ProviderID identifies the composite descriptor.
	ProviderID = document.LocalTextProviderID

	provider = providerutil.Provider("localtext")
	// Changes to routing or to a reader's limits need a new version.
	policyVersion = "localtext/v3:route-by-format;readers=plaintext,eml,mhtml,epub,ooxml,pdftext,renderpdf;local-only"
	// policyVersionBeforeHyperlinkDrop is the identity of the first release that
	// read DOCX, XLSX and PPTX itself and refused every external relationship.
	policyVersionBeforeHyperlinkDrop = "localtext/v2:route-by-format;readers=plaintext,eml,mhtml,epub,ooxml,pdftext,renderpdf;local-only"
	// policyVersionBeforeNativeOffice is the identity before the ooxml reader.
	policyVersionBeforeNativeOffice = "localtext/v1:route-by-format;readers=plaintext,eml,mhtml,epub,pdftext,renderpdf;local-only"

	// Per-format source ceilings. The binding admits the largest of them and
	// each reader enforces its own.
	plaintextMaxBytes = plaintext.MaxDocumentBytes
	emlMaxBytes       = int64(64 << 20)
	archiveMaxBytes   = int64(100 << 20)
	archiveMaxUnits   = int64(1_000)
	pdfMaxBytes       = int64(500 << 20)
	pdfMaxPages       = int64(5_000)
	// The native Office reader keeps the converter's source ceiling but takes
	// as many units as a PDF, because a spreadsheet is far longer than a page.
	ooxmlMaxBytes  = int64(50 << 20)
	ooxmlMaxUnits  = pdfMaxPages
	officeMaxBytes = int64(50 << 20)
	officeMaxPages = int64(1_000)
)

// MaxDocumentBytes is the largest source any reader accepts.
const MaxDocumentBytes = pdfMaxBytes

// MaxUnits is the largest unit count any reader accepts.
const MaxUnits = int(pdfMaxPages)

// Profile selects the optional readers. The zero value reads text, email, web
// archives, EPUB and PDF text layers.
type Profile struct {
	// Office, when set, reads Office, OpenDocument, RTF and Visio files. Build
	// it with renderpdf.NewProvider and DefaultOfficeProfile.
	Office document.RenditionProvider
	// OfficeEnabled declares the Office formats in the descriptor without a
	// runtime, so configuration can compute the same identity the daemon runs.
	OfficeEnabled bool
	// Earlier reproduces an identity an earlier release shipped. It exists only
	// so the daemon can find the consent that release recorded.
	Earlier Release
}

// Release names a shipped composite identity.
type Release int

const (
	// Current is the identity this package ships.
	Current Release = iota
	// BeforeNativeOffice is the identity before this package read DOCX, XLSX
	// and PPTX itself, when the converter read them.
	BeforeNativeOffice
	// BeforeHyperlinkDrop is the first release that read DOCX, XLSX and PPTX
	// itself and refused every external relationship.
	BeforeHyperlinkDrop
	// BeforeEPUBv4 is the hyperlink-dropping release with the epub/v3 reader,
	// before upstream changed EPUB text to epub/v4.
	BeforeEPUBv4
)

// Releases lists every earlier identity, oldest first.
var Releases = []Release{BeforeNativeOffice, BeforeHyperlinkDrop, BeforeEPUBv4}

// epubV3Fingerprint is the EPUB reader descriptor every earlier release
// composed. Earlier identities pin it so they keep the value they shipped with.
const epubV3Fingerprint = "caf374a537adf70597fcad44533d35d5d837ba816e5f11082006a9531b5980dd"

// DefaultOfficeProfile is the limit pair the composite expects from Office.
func DefaultOfficeProfile() renderpdf.ProviderProfile {
	return renderpdf.ProviderProfile{MaxDocumentBytes: officeMaxBytes, MaxPages: officeMaxPages}
}

type route struct {
	family, mediaType string
}

// Provider routes one authorized upload to the local reader for its format.
type Provider struct {
	descriptor document.RenditionDescriptor
	readers    map[route]reader
}

type reader struct {
	name     string
	provider document.RenditionProvider
	// limit is the largest source this reader accepts.
	limit int64
}

// New builds the composite provider. A nil Office reader with OfficeEnabled
// set declares the formats but cannot render them.
func New(profile Profile) (*Provider, error) {
	readers, err := buildReaders(profile)
	if err != nil {
		return nil, err
	}
	descriptor, err := compose(readers, profile)
	if err != nil {
		return nil, err
	}
	routes := make(map[route]reader)
	for _, r := range readers {
		for _, format := range r.provider.Descriptor().SupportedFormats {
			key := route{format.MediaFamily, format.MediaType}
			if _, exists := routes[key]; exists {
				return nil, fmt.Errorf("localtext: %s/%s is claimed by two readers", key.family, key.mediaType)
			}
			routes[key] = r
		}
	}
	return &Provider{descriptor: descriptor, readers: routes}, nil
}

// Descriptor is the composite identity New would produce, without constructing
// a runtime for any reader.
func Descriptor(profile Profile) (document.RenditionDescriptor, error) {
	readers, err := buildReaders(profile)
	if err != nil {
		return document.RenditionDescriptor{}, err
	}
	return compose(readers, profile)
}

func buildReaders(profile Profile) ([]reader, error) {
	plain, err := plaintext.New(plaintext.Profile{MaxDocumentBytes: plaintextMaxBytes})
	if err != nil {
		return nil, err
	}
	mail, err := newEMLRenderer(emlMaxBytes)
	if err != nil {
		return nil, err
	}
	web, err := mhtml.New(mhtml.Profile{MaxDocumentBytes: archiveMaxBytes, MaxUnits: archiveMaxUnits})
	if err != nil {
		return nil, err
	}
	book, err := epub.New(epub.Profile{MaxDocumentBytes: archiveMaxBytes, MaxUnits: archiveMaxUnits})
	if err != nil {
		return nil, err
	}
	native, err := ooxml.New(ooxml.Profile{MaxDocumentBytes: ooxmlMaxBytes, MaxUnits: ooxmlMaxUnits,
		BeforeHyperlinkDrop: profile.Earlier == BeforeHyperlinkDrop})
	if err != nil {
		return nil, err
	}
	pdf, err := pdftext.New(pdftext.Profile{MaxDocumentBytes: pdfMaxBytes, MaxPages: pdfMaxPages})
	if err != nil {
		return nil, err
	}
	readers := []reader{
		{"plaintext", withoutMail{plain}, plaintextMaxBytes}, {"eml", mail, emlMaxBytes},
		{"mhtml", web, archiveMaxBytes}, {"epub", book, archiveMaxBytes},
		{"ooxml", native, ooxmlMaxBytes}, {"pdftext", pdf, pdfMaxBytes},
	}
	converter := func(p document.RenditionProvider) document.RenditionProvider {
		return withoutNative{p}
	}
	if profile.Earlier == BeforeNativeOffice {
		readers = slices.DeleteFunc(readers, func(r reader) bool { return r.name == "ooxml" })
		converter = func(p document.RenditionProvider) document.RenditionProvider { return p }
	}
	switch {
	case profile.Office != nil:
		want, err := renderpdf.ProviderDescriptor(DefaultOfficeProfile())
		if err != nil {
			return nil, err
		}
		if got := profile.Office.Descriptor(); got.Fingerprint != want.Fingerprint {
			return nil, errors.New("localtext: Office reader does not use the expected limits")
		}
		readers = append(readers, reader{"renderpdf", converter(profile.Office), officeMaxBytes})
	case profile.OfficeEnabled:
		descriptor, err := renderpdf.ProviderDescriptor(DefaultOfficeProfile())
		if err != nil {
			return nil, err
		}
		readers = append(readers, reader{"renderpdf", converter(unavailable{descriptor}), officeMaxBytes})
	}
	return readers, nil
}

func compose(readers []reader, profile Profile) (document.RenditionDescriptor, error) {
	version := policyVersion
	switch profile.Earlier {
	case BeforeNativeOffice:
		version = policyVersionBeforeNativeOffice
	case BeforeHyperlinkDrop:
		version = policyVersionBeforeHyperlinkDrop
	case Current, BeforeEPUBv4:
		// BeforeEPUBv4 kept the current version; only its EPUB reader differs.
	}
	var formats []document.RenditionFormatCapability
	var parts []string
	for _, r := range readers {
		descriptor := r.provider.Descriptor()
		formats = append(formats, descriptor.SupportedFormats...)
		fingerprint := descriptor.Fingerprint
		if r.name == "epub" && profile.Earlier != Current {
			fingerprint = epubV3Fingerprint
		}
		parts = append(parts, r.name+"="+fingerprint)
	}
	slices.Sort(parts)
	return document.NewRenditionDescriptor(document.RenditionDescriptor{
		ID: ProviderID, ContractVersion: document.RenditionProviderContractVersion,
		PolicyFingerprint: providerutil.SHA256Hex([]byte(version + "\x00" + strings.Join(parts, "\x00"))),
		TrustBoundary:     document.RenditionTrustLocalProcess,
		SupportedFormats:  formats, ReturnsStructured: true,
		ArtifactRoles: []document.EvidenceArtifactRole{document.EvidenceArtifactStructured},
	})
}

// Descriptor returns a defensive copy of the composite identity.
func (p *Provider) Descriptor() document.RenditionDescriptor {
	if p == nil {
		return document.RenditionDescriptor{}
	}
	return providerutil.CloneDescriptor(p.descriptor)
}

// Render hands the upload to the reader for its format, then rewrites the
// receipt so it binds to this provider and the caller's authorization.
func (p *Provider) Render(
	ctx context.Context, upload document.AuthorizedUpload, authorization document.RenditionAuthorization,
) (document.RenditionResult, error) {
	if p == nil {
		return document.RenditionResult{}, errors.New("localtext: provider is required")
	}
	metadata := upload.Metadata()
	selected, ok := p.readers[route{metadata.MediaFamily, metadata.MediaType}]
	if !ok {
		return document.RenditionResult{}, provider.Classified(document.RenditionErrorUnsupportedInput,
			"no local reader handles this format", nil)
	}
	child := selected.provider.Descriptor()
	delegated := authorization
	delegated.ProviderID, delegated.DescriptorFingerprint, delegated.PolicyFingerprint =
		child.ID, child.Fingerprint, child.PolicyFingerprint
	result, err := selected.provider.Render(ctx, upload, delegated)
	if err != nil {
		return document.RenditionResult{}, err
	}
	fingerprint, err := authorization.Fingerprint()
	if err != nil {
		return document.RenditionResult{}, provider.Classified(document.RenditionErrorPolicyRejected,
			"authorization fingerprint is invalid", err)
	}
	result.Receipt.ProviderID = p.descriptor.ID
	result.Receipt.DescriptorFingerprint = p.descriptor.Fingerprint
	result.Receipt.PolicyFingerprint = p.descriptor.PolicyFingerprint
	result.Receipt.AuthorizationFingerprint = fingerprint
	return result, nil
}

// SourceLimit is the largest source the reader for a format accepts, or zero
// when no reader handles the format. Admission uses it so a large file of a
// small-limit format is refused before work queues.
func (p *Provider) SourceLimit(mediaFamily, mediaType string) int64 {
	if p == nil {
		return 0
	}
	return p.readers[route{mediaFamily, mediaType}].limit
}

// PDFPasswords lets the daemon open encrypted PDFs for the PDF reader.
func (p *Provider) PDFPasswords() ([]string, bool, error) { return []string{}, true, nil }

// withoutMail hides the plain-text reader's raw-message route; the email
// reader owns message/rfc822.
type withoutMail struct{ *plaintext.Provider }

func (w withoutMail) Descriptor() document.RenditionDescriptor {
	descriptor := w.Provider.Descriptor()
	descriptor.SupportedFormats = slices.DeleteFunc(descriptor.SupportedFormats, func(f document.RenditionFormatCapability) bool {
		return f.MediaFamily == "mail"
	})
	return descriptor
}

// Render delegates with the full plain-text descriptor identity.
func (w withoutMail) Render(
	ctx context.Context, upload document.AuthorizedUpload, authorization document.RenditionAuthorization,
) (document.RenditionResult, error) {
	return w.Provider.Render(ctx, upload, authorization)
}

// withoutNative hides the formats the native Office reader owns, so DOCX, XLSX
// and PPTX never wait for the converter. The converter keeps every other
// format and its own descriptor identity.
type withoutNative struct{ document.RenditionProvider }

func (w withoutNative) Descriptor() document.RenditionDescriptor {
	descriptor := providerutil.CloneDescriptor(w.RenditionProvider.Descriptor())
	descriptor.SupportedFormats = slices.DeleteFunc(descriptor.SupportedFormats, func(f document.RenditionFormatCapability) bool {
		return slices.ContainsFunc(nativeOfficeTypes, func(mediaType string) bool { return f.MediaType == mediaType })
	})
	return descriptor
}

// nativeOfficeTypes are the media types the native reader handles.
var nativeOfficeTypes = []string{
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	"application/vnd.openxmlformats-officedocument.presentationml.presentation",
}

// unavailable declares formats whose runtime is not attached. Rendering fails
// with a retryable class, as the Office runtime does until it is qualified.
type unavailable struct{ descriptor document.RenditionDescriptor }

func (u unavailable) Descriptor() document.RenditionDescriptor {
	return providerutil.CloneDescriptor(u.descriptor)
}

func (u unavailable) Render(context.Context, document.AuthorizedUpload, document.RenditionAuthorization) (document.RenditionResult, error) {
	return document.RenditionResult{}, provider.Classified(document.RenditionErrorTransient,
		"the local Office renderer is not attached", nil)
}

var _ document.RenditionSourceLimiter = (*Provider)(nil)

var _ document.RenditionProvider = (*Provider)(nil)
