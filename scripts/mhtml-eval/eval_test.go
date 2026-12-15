// Package mhtmleval measures how the document pipeline treats web archives.
//
// Every input is synthetic and generated in corpus_test.go. Run it on a base
// commit and on a branch, then compare the two JSON results:
//
//	MHTML_EVAL_OUT=after.json go test -tags fts5 -run TestEval ./scripts/mhtml-eval
//	MHTML_EVAL_OUT=before.json go test -tags fts5,mhtml_eval_before -run TestEval ./scripts/mhtml-eval
//	python3 scripts/mhtml-eval/compare.py before.json after.json
//
// The mhtml_eval_before tag drops the one file that needs the extractor, so
// the same package compiles on a commit that predates it.
package mhtmleval

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/media"
	"go.kenn.io/docbank/internal/ingest"
)

// Result is the JSON document one run writes.
type Result struct {
	Label   string                `json:"label"`
	Groups  map[string]*GroupStat `json:"groups"`
	Samples []SampleResult        `json:"samples"`
}

// GroupStat counts one extension group.
type GroupStat struct {
	Files int `json:"files"`
	// ByKind counts files by their magic bytes (ole2, mime, other).
	ByKind map[string]int `json:"by_kind"`
	// DetectedAs counts the format each file was admitted as, or refused:<reason>.
	DetectedAs map[string]int `json:"detected_as"`
	Admitted   int            `json:"admitted"`
	Refused    int            `json:"refused"`
	// Misdetected counts files whose identity contradicts their magic bytes:
	// an OLE2 file admitted as mhtml, or a web archive typed as Word.
	Misdetected int `json:"misdetected"`
	// Archives counts well-formed archives; Extracted counts those that
	// produced non-empty text containing the page's visible word.
	Archives  int `json:"archives"`
	Extracted int `json:"extracted"`
	// ExpectWarn counts archives that name a fetchable external resource;
	// Warned counts rendered archives whose receipt carries
	// external_references_blocked. FalseWarn counts warnings on archives with
	// no such resource; MissedWarn counts archives that needed one and got none.
	ExpectWarn     int `json:"expect_warn"`
	Warned         int `json:"warned"`
	FalseWarn      int `json:"false_warn"`
	MissedWarn     int `json:"missed_warn"`
	ExternalLeaked int `json:"external_leaked"`
	// InlineOnly counts archives that name only cid: parts; InlineClean counts
	// those rendered without the external warning.
	InlineOnly  int `json:"inline_only"`
	InlineClean int `json:"inline_clean"`
}

// SampleResult is one file's outcome.
type SampleResult struct {
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	MIME       string `json:"mime"`
	DetectedAs string `json:"detected_as"`
	Extracted  bool   `json:"extracted"`
	Warned     bool   `json:"warned"`
}

func policyFor(name, mediaType string, data []byte) media.InspectionPolicy {
	digest := sha256.Sum256(data)
	return media.InspectionPolicy{
		Filename: name, DeclaredMediaType: mediaType,
		ExpectedBytes: int64(len(data)), ExpectedSHA256: hex.EncodeToString(digest[:]),
		DescriptorFingerprint: strings.Repeat("a", 64), ProfileFingerprint: strings.Repeat("b", 64),
		DisclosureFingerprint: strings.Repeat("c", 64), InputKind: document.RenditionInputOriginalFile,
		MaxSourceBytes: 16 << 20, MaxExpandedBytes: 16 << 20, MaxEntryBytes: 16 << 20, MaxEntries: 100_000,
		MaxNestingDepth: 1, MaxTextLines: 10_000_000, MaxCharacters: 1_000_000_000, MaxRecords: 10_000_000,
		MaxPages: 1000, MaxSlides: 1000, MaxSheets: 1000, MaxCells: 100_000_000, MaxSpineItems: 1_000_000,
		MaxResources: 1_000_000,
	}
}

func measure(ctx context.Context, t *testing.T, label string) Result {
	t.Helper()
	result := Result{Label: label, Groups: map[string]*GroupStat{}}
	for _, input := range corpus() {
		extension := strings.ToLower(filepath.Ext(input.Name))
		group := result.Groups[extension]
		if group == nil {
			group = &GroupStat{ByKind: map[string]int{}, DetectedAs: map[string]int{}}
			result.Groups[extension] = group
		}
		group.Files++
		group.ByKind[input.Kind]++

		mediaType := ingest.DetectMIME(input.Name, input.Data[:min(len(input.Data), 512)])
		record, err := media.InspectCapability(ctx, bytes.NewReader(input.Data), policyFor(input.Name, mediaType, input.Data))
		require.NoError(t, err, input.Name)
		detected := record.Format
		if !record.Eligible {
			detected = "refused:" + string(record.Reason)
			group.Refused++
		} else {
			group.Admitted++
		}
		group.DetectedAs[detected]++
		if (input.Kind == "ole2" && detected == "mhtml") || (input.Archive && detected == "doc") {
			group.Misdetected++
		}

		outcome := SampleResult{Name: input.Name, Kind: input.Kind, MIME: mediaType, DetectedAs: detected}
		if input.Archive {
			group.Archives++
			if input.External > 0 {
				group.ExpectWarn++
			}
			if input.External == 0 && input.Inline > 0 {
				group.InlineOnly++
			}
		}
		if record.Eligible {
			if rendered := render(ctx, t, input, record); rendered != nil {
				outcome.Extracted = rendered.extracted
				if rendered.extracted && input.Archive {
					group.Extracted++
				}
				outcome.Warned = rendered.warned
				group.ExternalLeaked += rendered.leaked
				if input.Archive && rendered.rendered {
					switch {
					case rendered.warned && input.External > 0:
						group.Warned++
					case rendered.warned:
						group.Warned++
						group.FalseWarn++
					case input.External > 0:
						group.MissedWarn++
					}
					if input.External == 0 && input.Inline > 0 && !rendered.warned {
						group.InlineClean++
					}
				}
			}
		}
		result.Samples = append(result.Samples, outcome)
	}
	return result
}

type rendering struct {
	rendered  bool
	extracted bool
	warned    bool
	leaked    int
}

func TestEval(t *testing.T) {
	label := os.Getenv("MHTML_EVAL_LABEL")
	if label == "" {
		label = "run"
	}
	result := measure(t.Context(), t, label)
	encoded, err := json.MarshalIndent(result, "", "  ")
	require.NoError(t, err)
	if out := os.Getenv("MHTML_EVAL_OUT"); out != "" {
		require.NoError(t, os.WriteFile(out, append(encoded, '\n'), 0o600))
	}
	t.Logf("%s", encoded)
	for extension, group := range result.Groups {
		require.Equal(t, 0, group.Misdetected, "a file's identity contradicted its bytes in the %s group", extension)
		require.Equal(t, group.Files, group.Admitted+group.Refused)
		require.Zero(t, group.ExternalLeaked, "extracted text must hold no external resource URL")
	}
}

func TestCorpusIsSyntheticAndStable(t *testing.T) {
	first, second := corpus(), corpus()
	require.Equal(t, first, second)
	for _, input := range first {
		// Every host name in the corpus is a reserved example.test name.
		for _, host := range regexp.MustCompile(`https?://([a-z0-9.-]+)`).FindAllStringSubmatch(string(input.Data), -1) {
			require.True(t, strings.HasSuffix(host[1], "example.test"), "%s names host %s", input.Name, host[1])
		}
		if input.Archive {
			require.Equal(t, "mime", input.Kind, input.Name)
		}
	}
}
