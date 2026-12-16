package retrieval

import (
	"errors"
	"fmt"
	"math"

	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/embedding"
	"go.kenn.io/docbank/internal/store"
)

// ErrInvalidSearchRequest marks a search request whose options contradict its
// mode or the active vector space, such as a similarity floor without a vector lane.
var ErrInvalidSearchRequest = errors.New("invalid search request")

const (
	DefaultCandidateLimit = embedding.DefaultCandidateLimit
	MaxCandidateLimit     = embedding.MaxCandidateLimit
	ReciprocalRankK       = embedding.DefaultReciprocalRankConstant
)

type Mode string

const (
	ModeAuto     Mode = "auto"
	ModeLexical  Mode = "lexical"
	ModeSemantic Mode = "semantic"
	ModeHybrid   Mode = "hybrid"
)

// Granularity says what one search result is: a whole document, or one heading
// section of a document.
type Granularity string

const (
	// GranularityDocument returns each document once, with the locator of its
	// best-matching section.
	GranularityDocument Granularity = "document"
	// GranularitySection ranks the heading sections of a document independently,
	// each as a result of its own.
	GranularitySection Granularity = "section"
)

// ValidateGranularity accepts the empty default and the two named values.
func ValidateGranularity(value Granularity) error {
	switch value {
	case "", GranularityDocument, GranularitySection:
		return nil
	}
	return fmt.Errorf("%w: granularity must be document or section", ErrInvalidSearchRequest)
}

// Locator names the heading section a hit sits in, under
// document.SectionAnchorGrammarV1, and carries the verification metadata that
// resolves it in the retained Markdown: the same fields the outline and
// read_text_section report. Spans cover the whole section, subsections
// included, not the matching passage.
type Locator struct {
	AnchorID      string
	HeadingSlug   string
	HeadingPath   []string
	ContentSHA256 string
	LineStart     int
	LineEnd       int
	RuneStart     int
	RuneEnd       int
}

// LocatorFromEvidence reads a rendition unit's section locator, or returns nil
// for evidence that has none (a filename match, an original-file embedding, or
// a rendition built before section locators).
func LocatorFromEvidence(locator document.EvidenceLocatorV1, headingPath []string) *Locator {
	if locator.AnchorID == "" {
		return nil
	}
	return &Locator{AnchorID: locator.AnchorID, HeadingSlug: locator.HeadingSlug,
		HeadingPath: append([]string{}, headingPath...), ContentSHA256: locator.ContentSHA256,
		LineStart: locator.LineStart, LineEnd: locator.LineEnd,
		RuneStart: locator.RuneStart, RuneEnd: locator.RuneEnd}
}

type Lane string

const (
	LaneLexical  Lane = "lexical"
	LaneSemantic Lane = "semantic"
)

type DocumentIdentity struct {
	BuildID          string
	VaultID          string
	NodeID           int64
	ContentVersionID string
	// AnchorID names the section a section-granularity result stands for. It
	// is empty on document results and on hits with no section, so the
	// identity is the document's.
	AnchorID string
}

// MediaTimeSpan is one exact half-open interval in retained media.
type MediaTimeSpan struct {
	StartMS int64 `json:"start_ms"`
	EndMS   int64 `json:"end_ms"`
}

// EvidenceReference cites the authority behind one result. NodeName is set
// only on node_name evidence: the name read with that match, which
// revalidation requires to be unchanged.
type EvidenceReference struct {
	MediaSources           []MediaSource
	Kind                   string
	NodeName               string
	VaultID                string
	NodeID                 int64
	NodeRevision           int64
	ContentVersionID       string
	VectorSpaceID          string
	EmbeddingSetID         string
	InputGenerationID      string
	InputID                string
	InputKind              document.EmbeddingInputKind
	BuildID                string
	SegmentID              string
	BlobHash               string
	SourceManifestChecksum string
	TimeSpan               *MediaTimeSpan
}

type MediaSource struct {
	SourceID         string
	SourceVersionID  string
	ContentVersionID string
}

type MediaSourceSelector struct {
	SourceID, SourceVersionID, ContentVersionID string
	SuppliedInputIDs                            []string
}

func (source MediaSourceSelector) Identity() MediaSource {
	return MediaSource{SourceID: source.SourceID, SourceVersionID: source.SourceVersionID,
		ContentVersionID: source.ContentVersionID}
}

type Candidate struct {
	// photoBlobHash groups copies before the shared fusion limit.
	photoBlobHash string
	Document      DocumentIdentity
	Lane          Lane
	Rank          int
	Score         float64
	// RawScore is the lane's own relevance (BM25 or vector similarity), or
	// nil when the lane has none. It never feeds fusion.
	RawScore      *float64
	VectorSpaceID string
	Path          string
	Excerpt       string
	Evidence      []EvidenceReference
	// Locator is the section the evidence sits in, or nil when it has none.
	Locator *Locator
}

type Contribution struct {
	Lane         Lane
	Rank         int
	Contribution float64
}

type ResultValidity struct {
	State                      document.ValidityState
	SupersededBy               []ValiditySuccessor
	EffectiveFrom, EffectiveTo string
}

type ValiditySuccessor struct {
	NodeID              int64
	Path, EffectiveFrom string
}

type Result struct {
	Validity        *ResultValidity
	Document        DocumentIdentity
	Rank            int
	Score           float64
	RerankRelevance *float64
	Path            string
	Excerpt         string
	LexicalRank     int
	SemanticRank    int
	// LexicalScore and SemanticScore are the lanes' raw relevance: BM25 (higher
	// is better, comparable only within one query) and the vector metric's
	// similarity. Each is nil when its lane did not return the result.
	LexicalScore  *float64
	SemanticScore *float64
	// Warnings are the stable provenance and confidence tokens of the active
	// rendition (converted_format, machine_ocr, partial_ocr_failure, ...).
	Warnings    []string
	Evidence    []EvidenceReference
	Explanation []Contribution
	// Locator is the section of the best-matching evidence: the section the
	// result stands for at section granularity, otherwise the section of the
	// better-ranked lane's top hit. It is nil when no evidence has a section.
	Locator       *Locator
	locatorRank   int
	rerankExcerpt string
}

type CoverageState string

const (
	CoverageUnknown    CoverageState = "unknown"
	CoverageComplete   CoverageState = "complete"
	CoverageIncomplete CoverageState = "incomplete"
)

type Coverage struct {
	CompleteContentVersionIDs []string
	BindingRequired           bool
	ScopedDocuments           int
	CompleteDocuments         int
	State                     CoverageState
}

type Degradation string

const (
	DegradationNone Degradation = ""
	// DegradationSemanticUnavailable reports that a hybrid or semantic request
	// ran as keyword search because no embedding binding can serve it.
	DegradationSemanticUnavailable Degradation = "semantic_unavailable"
	// DegradationSemanticIndexBuilding reports that a hybrid request ran as
	// keyword search while the built-in search-by-meaning index rebuilds.
	DegradationSemanticIndexBuilding Degradation = "semantic_index_building"
	DegradationExpansionDegraded     Degradation = "query_expansion_degraded"
	DegradationRerankingDegraded     Degradation = "reranking_degraded"
)

// DegradationFor names why a semantic or hybrid request ran as keyword search.
// Every search path derives the label here so document and media search agree.
// The built-in index rebuilding explains only a hybrid request, because a
// semantic request is refused while it builds. Auto and lexical requests are
// keyword searches by definition and never degrade.
func DegradationFor(requested, actual Mode, building bool) Degradation {
	if requested != ModeSemantic && requested != ModeHybrid || actual != ModeLexical && actual != ModeAuto {
		return DegradationNone
	}
	if building && requested == ModeHybrid {
		return DegradationSemanticIndexBuilding
	}
	return DegradationSemanticUnavailable
}

// ValidateMinSimilarity checks a similarity floor against the requested mode.
// Only semantic and hybrid searches have a vector lane to floor. Callers on
// every boundary share it so one request fails with one message.
func ValidateMinSimilarity(mode Mode, floor *float64) error {
	if floor == nil {
		return nil
	}
	if mode != ModeSemantic && mode != ModeHybrid {
		return fmt.Errorf("%w: min_similarity requires semantic or hybrid mode", ErrInvalidSearchRequest)
	}
	if math.IsNaN(*floor) || math.IsInf(*floor, 0) {
		return fmt.Errorf("%w: min_similarity must be a finite number", ErrInvalidSearchRequest)
	}
	return nil
}

type TraceCode string

const (
	TraceLexicalCandidates  TraceCode = "lexical_candidates"
	TraceSemanticCandidates TraceCode = "semantic_candidates"
	TraceFusedCandidates    TraceCode = "fused_candidates"
	TraceRerankedCandidates TraceCode = "reranked_candidates"
)

type TraceEvent struct {
	Code  TraceCode
	Count int
}

type MediaSelection struct {
	SourceID, SourceVersionID, ContentVersionID string
	Origin, SuppliedInputID, Completeness       string
}

type Report struct {
	AsOf                 string
	MediaSelections      []MediaSelection
	MediaSourceSelection bool
	RequestedMode        Mode
	ActualMode           Mode
	Coverage             Coverage
	Results              []Result
	Truncated            bool
	Trace                []TraceEvent
	Degradations         []Degradation
	Receipts             []ProviderReceipt
}

type Query struct {
	Text  string
	Mode  Mode
	Limit int
	// Lane limits bound candidates before fusion. Zero uses Limit.
	LexicalLimit                 int
	VectorLimit                  int
	MinVectorScore               *float64
	Granularity                  Granularity
	ContentFirst                 bool
	Scope                        store.SearchOptions
	ProcessingProfileFingerprint string
	BindingID                    string
	Authorization                document.EmbeddingAuthorization
}
