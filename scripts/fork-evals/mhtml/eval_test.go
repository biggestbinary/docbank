//go:build docbank_eval

// Package mhtmleval measures how the document pipeline treats web archives.
//
// Every input is synthetic and generated in corpus_test.go. Run it on a base
// commit and on a branch, then compare the two results:
//
//	EVAL_LABEL=after  EVAL_OUT=after.json  go test -tags "fts5 docbank_eval" -run TestEval ./scripts/fork-evals/mhtml
//	EVAL_LABEL=before EVAL_OUT=before.json go test -tags "fts5 docbank_eval mhtml_eval_before" -run TestEval ./scripts/fork-evals/mhtml
//	go run -tags docbank_eval ./scripts/fork-evals/internal/evalkit/cmd/evalcompare before.json after.json
//
// The mhtml_eval_before tag drops the one file that needs the extractor, so
// the same package compiles on a commit that predates it. RESULTS.md holds the
// committed before/after summary.
package mhtmleval

import (
	"bytes"
	"context"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"go.kenn.io/docbank/document/media"
	"go.kenn.io/docbank/internal/ingest"
	"go.kenn.io/docbank/scripts/fork-evals/internal/evalkit"
)

func measure(ctx context.Context, t *testing.T) *evalkit.Result {
	t.Helper()
	result := evalkit.NewResult()
	for _, input := range corpus() {
		group := result.Group(strings.ToLower(filepath.Ext(input.Name)))
		group["files"]++
		group["magic_"+input.Kind]++

		mediaType := ingest.DetectMIME(input.Name, input.Data[:min(len(input.Data), 512)])
		policy := evalkit.InspectionPolicy(input.Name, mediaType, input.Data)
		record, err := media.InspectCapability(ctx, bytes.NewReader(input.Data), policy)
		require.NoError(t, err, input.Name)
		detected := record.Format
		if record.Eligible {
			group["admitted"]++
		} else {
			detected = "refused:" + string(record.Reason)
			group["refused"]++
		}
		group["detected_"+detected]++
		if (input.Kind == "ole2" && detected == "mhtml") || (input.Archive && detected == "doc") {
			group["misdetected"]++
		}

		extracted, warned := false, false
		if input.Archive {
			group["archives"]++
			if input.External > 0 {
				group["expect_warn"]++
			}
			if input.External == 0 && input.Inline > 0 {
				group["inline_only"]++
			}
		}
		if record.Eligible {
			if rendered := render(ctx, t, input, record); rendered != nil {
				extracted, warned = rendered.extracted, rendered.warned
				if rendered.extracted && input.Archive {
					group["extracted"]++
				}
				group["external_leaked"] += rendered.leaked
				if input.Archive && rendered.rendered {
					switch {
					case rendered.warned && input.External > 0:
						group["warned"]++
					case rendered.warned:
						group["warned"]++
						group["false_warn"]++
					case input.External > 0:
						group["missed_warn"]++
					}
					if input.External == 0 && input.Inline > 0 && !rendered.warned {
						group["inline_clean"]++
					}
				}
			}
		}
		result.AddSample(input.Name, map[string]string{
			"kind": input.Kind, "mime": mediaType, "detected_as": detected,
			"extracted": strconv.FormatBool(extracted), "warned": strconv.FormatBool(warned)})
	}
	return result
}

type rendering struct {
	rendered  bool
	extracted bool
	warned    bool
	leaked    float64
}

func TestEval(t *testing.T) {
	result := measure(t.Context(), t)
	result.Report(t)
	for extension, group := range result.Groups {
		require.Zero(t, group["misdetected"], "a file's identity contradicted its bytes in the %s group", extension)
		require.InDelta(t, group["files"], group["admitted"]+group["refused"], 0)
		require.Zero(t, group["external_leaked"], "extracted text must hold no external resource URL")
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
