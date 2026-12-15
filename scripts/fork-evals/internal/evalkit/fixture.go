//go:build docbank_eval

package evalkit

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/media"
)

// SHA256Hex returns the lowercase hex SHA-256 of data.
func SHA256Hex(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

// InspectionPolicy builds the preflight policy for one synthetic file with
// limits far above any fixture's size. It uses only fields that exist on the
// base commits the evals run against; callers set newer fields themselves.
func InspectionPolicy(name, mediaType string, data []byte) media.InspectionPolicy {
	return media.InspectionPolicy{
		Filename: name, DeclaredMediaType: mediaType,
		ExpectedBytes: int64(len(data)), ExpectedSHA256: SHA256Hex(data),
		DescriptorFingerprint: strings.Repeat("a", 64), ProfileFingerprint: strings.Repeat("b", 64),
		DisclosureFingerprint: strings.Repeat("c", 64), InputKind: document.RenditionInputOriginalFile,
		MaxSourceBytes: 32 << 20, MaxExpandedBytes: 128 << 20, MaxEntryBytes: 64 << 20,
		MaxEntries: 10_000, MaxNestingDepth: 1, MaxTextLines: 1_000_000, MaxCharacters: 16 << 20,
		MaxRecords: 1_000, MaxPages: 500, MaxSlides: 500, MaxSheets: 500, MaxCells: 1_000_000,
		MaxSpineItems: 1_000, MaxResources: 10_000,
	}
}
