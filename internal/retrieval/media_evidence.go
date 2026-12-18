package retrieval

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"sync"

	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/internal/store"
	"go.kenn.io/kit/packstore"
)

// MediaEvidenceBlobReader opens exact retained evidence artifacts. Readers
// must authenticate the bytes before they can be projected into search output.
type MediaEvidenceBlobReader interface {
	OpenStreamContext(ctx context.Context, hash string) (packstore.VerifiedReadCloser, int64, error)
}

// MediaTimeSpanFromLocator converts a retained segment locator without
// inventing timing for untimed evidence.
func MediaTimeSpanFromLocator(locator document.EvidenceLocatorV1) (*MediaTimeSpan, error) {
	if locator.Kind != document.EvidenceLocatorSegment {
		return nil, nil //nolint:nilnil // Absence is the truthful result for an untimed locator.
	}
	if locator.IndexOrigin != document.EvidenceIndexOriginZero || locator.Start < 0 || locator.End <= locator.Start {
		return nil, errors.New("invalid retained media locator")
	}
	return &MediaTimeSpan{StartMS: locator.Start, EndMS: locator.End}, nil
}

// MediaEvidenceResolver projects verified immutable artifacts into search locators.
// One resolver belongs to one vault's processing service.
type MediaEvidenceResolver struct {
	blobs  MediaEvidenceBlobReader
	mu     sync.Mutex
	cache  map[store.SearchMediaEvidence]map[string]mediaEvidenceInput
	inputs int
	bytes  int64
}

const (
	maxCachedMediaInputs = 100_000
	maxCachedMediaBytes  = 64 << 20
)

type mediaEvidenceInput struct {
	excerpt string
	span    *MediaTimeSpan
	// evidenceUnitID and rawText place the chunk in a rendition unit: the
	// evidence unit it was cut from, that unit's raw text, and the chunk's rune
	// range inside it.
	evidenceUnitID     string
	rawText            string
	runeStart, runeEnd int
}

func NewMediaEvidenceResolver(blobs MediaEvidenceBlobReader) *MediaEvidenceResolver {
	return &MediaEvidenceResolver{blobs: blobs, cache: make(map[store.SearchMediaEvidence]map[string]mediaEvidenceInput)}
}

func (resolver *MediaEvidenceResolver) resolveInput(ctx context.Context, artifacts store.SearchMediaEvidence,
	inputID string,
) (mediaEvidenceInput, error) {
	if err := ctx.Err(); err != nil {
		return mediaEvidenceInput{}, err
	}
	resolver.mu.Lock()
	inputs := resolver.cache[artifacts]
	resolver.mu.Unlock()
	if inputs == nil {
		var err error
		inputs, err = resolver.load(ctx, artifacts)
		if err != nil {
			return mediaEvidenceInput{}, err
		}
		resolver.mu.Lock()
		inputBytes := mediaEvidenceInputBytes(inputs)
		if resolver.cache[artifacts] == nil && len(inputs) <= maxCachedMediaInputs && inputBytes <= maxCachedMediaBytes {
			// ponytail: clear at the input ceiling; use LRU if large working sets churn it.
			if resolver.inputs+len(inputs) > maxCachedMediaInputs || resolver.bytes+inputBytes > maxCachedMediaBytes {
				clear(resolver.cache)
				resolver.inputs, resolver.bytes = 0, 0
			}
			resolver.cache[artifacts] = inputs
			resolver.inputs += len(inputs)
			resolver.bytes += inputBytes
		}
		resolver.mu.Unlock()
	}
	input, ok := inputs[inputID]
	if !ok {
		return mediaEvidenceInput{}, errors.New("embedding input is absent from its exact retained generation")
	}
	if input.span != nil {
		input.span = new(*input.span)
	}
	return input, nil
}

// unitPlacement is what one search learns about an evidence unit once: which
// stored rendition units were cut from it and, when it was cut at headings,
// where each piece lies in the raw text. Every chunk of the unit reuses it.
type unitPlacement struct {
	pieces []store.RenditionUnitRecord
	// cuts is non-nil only when document.VerifiedUnitCuts proved the stored
	// pieces are the raw text cut at its headings.
	cuts []document.UnitCut
}

// newUnitPlacement proves the placement of one evidence unit. A unit kept whole
// has one stored unit and needs no proof. A unit cut at headings is placed only
// when the raw text, cut the same way, reproduces every stored piece exactly (see
// document.VerifiedUnitCuts); anything else, such as a heading the sanitizer
// dropped or a piece a limit cut, leaves cuts nil, so a hit never names a
// section it is not sure of.
func newUnitPlacement(evidenceUnitID, rawText string, units []store.RenditionUnitRecord,
	verify func(string, []document.RenditionPiece) []document.UnitCut,
) *unitPlacement {
	placement := &unitPlacement{}
	for _, unit := range units {
		if unit.EvidenceUnitID == evidenceUnitID {
			placement.pieces = append(placement.pieces, unit)
		}
	}
	// Without an anchor on any stored piece there is nothing to name, so the raw
	// text need not be parsed to prove which piece holds a chunk.
	anchored := false
	for _, piece := range placement.pieces {
		anchored = anchored || piece.Locator.AnchorID != ""
	}
	if !anchored {
		return placement
	}
	stored := make([]document.RenditionPiece, len(placement.pieces))
	for i, piece := range placement.pieces {
		stored[i] = document.RenditionPiece{EvidenceUnitID: piece.EvidenceUnitID, Order: piece.Order,
			HeadingPath: piece.HeadingPath, Locator: piece.Locator, Checksum: piece.Checksum}
	}
	placement.cuts = verify(rawText, stored)
	return placement
}

// locate names the heading section holding the chunk's rune range, or nil when
// no stored piece provably holds most of it.
func (placement *unitPlacement) locate(runeStart, runeEnd int) *Locator {
	if placement.cuts == nil {
		return nil
	}
	index := document.PieceOfChunk(placement.cuts, runeStart, runeEnd)
	if index < 0 {
		return nil
	}
	return LocatorFromEvidence(placement.pieces[index].Locator, placement.pieces[index].HeadingPath)
}

// locate places the chunk once, for callers that hold a single chunk. A search
// reads many chunks of the same unit through a shared unitPlacement instead.
func (input mediaEvidenceInput) locate(units []store.RenditionUnitRecord) *Locator {
	return newUnitPlacement(input.evidenceUnitID, input.rawText, units, document.VerifiedUnitCuts).
		locate(input.runeStart, input.runeEnd)
}

func mediaEvidenceInputBytes(inputs map[string]mediaEvidenceInput) int64 {
	var total int64
	for _, input := range inputs {
		if int64(len(input.excerpt)) > int64(^uint64(0)>>1)-total {
			return int64(^uint64(0) >> 1)
		}
		total += int64(len(input.excerpt))
	}
	return total
}

func (resolver *MediaEvidenceResolver) load(ctx context.Context, artifacts store.SearchMediaEvidence) (map[string]mediaEvidenceInput, error) {
	if artifacts.BuildID == "" || artifacts.GenerationBlobHash == "" || artifacts.GenerationEncodedSize <= 0 ||
		artifacts.GenerationChecksum == "" || artifacts.EvidenceFingerprint == "" ||
		artifacts.EvidenceEncodedSize <= 0 || artifacts.InputCount <= 0 {
		return nil, errors.New("rendition-chunk evidence artifact authority is incomplete")
	}
	generationBytes, err := readExactSearchBlob(ctx, resolver.blobs,
		artifacts.GenerationBlobHash, artifacts.GenerationEncodedSize)
	if err != nil {
		return nil, fmt.Errorf("reading embedding generation: %w", err)
	}
	evidenceBytes, err := readExactSearchBlob(ctx, resolver.blobs,
		artifacts.EvidenceFingerprint, artifacts.EvidenceEncodedSize)
	if err != nil {
		return nil, fmt.Errorf("reading normalized evidence: %w", err)
	}
	generation, err := document.DecodeEmbeddingInputGeneration(generationBytes,
		document.EmbeddingInputGenerationDecodeBounds{
			MaxEncodedBytes: artifacts.GenerationEncodedSize,
			MaxInputs:       artifacts.InputCount,
		})
	if err != nil {
		return nil, err
	}
	if generation.Checksum != artifacts.GenerationChecksum ||
		generation.EvidenceChecksum != artifacts.EvidenceFingerprint {
		return nil, errors.New("embedding generation disagrees with catalog authority")
	}
	var evidence document.NormalizedEvidenceV1
	if err := json.Unmarshal(evidenceBytes, &evidence, json.RejectUnknownMembers(true)); err != nil {
		return nil, fmt.Errorf("decoding normalized evidence: %w", err)
	}
	if err := generation.ValidateEvidence(evidence); err != nil {
		return nil, err
	}
	inputs := make(map[string]mediaEvidenceInput, len(generation.Inputs))
	for _, input := range generation.Inputs {
		span, err := MediaTimeSpanFromLocator(evidence.Units[input.SourceSpan.UnitIndex].Locator)
		if err != nil {
			return nil, err
		}
		excerpt := input.Content
		if generation.Version == document.EmbeddingInputGenerationHeadingsVersion {
			excerpt = document.FormatRenditionHeadingContext(input.HeadingPath, excerpt)
		}
		unit := evidence.Units[input.SourceSpan.UnitIndex]
		inputs[input.Key] = mediaEvidenceInput{excerpt: excerpt, span: span, evidenceUnitID: unit.ID,
			rawText: unit.Text, runeStart: input.SourceSpan.CharStart, runeEnd: input.SourceSpan.CharEnd}
	}
	return inputs, nil
}

func readExactSearchBlob(
	ctx context.Context, blobs MediaEvidenceBlobReader, hash string, expectedSize int64,
) (_ []byte, retErr error) {
	if blobs == nil {
		return nil, errors.New("media evidence blob reader is unavailable")
	}
	stream, size, err := blobs.OpenStreamContext(ctx, hash)
	if err != nil {
		return nil, err
	}
	defer func() { retErr = errors.Join(retErr, stream.Close()) }()
	if size != expectedSize {
		return nil, errors.New("retained artifact size disagrees with catalog authority")
	}
	data, err := io.ReadAll(io.LimitReader(stream, expectedSize+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) != expectedSize {
		return nil, errors.New("retained artifact bytes disagree with catalog authority")
	}
	if err := stream.Verify(); err != nil {
		return nil, fmt.Errorf("verifying retained artifact: %w", err)
	}
	digest := sha256.Sum256(data)
	if hex.EncodeToString(digest[:]) != hash {
		return nil, errors.New("retained artifact checksum disagrees with catalog authority")
	}
	return data, nil
}
