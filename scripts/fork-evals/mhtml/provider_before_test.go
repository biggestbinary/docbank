//go:build docbank_eval && mhtml_eval_before

package mhtmleval

import (
	"context"
	"testing"

	"go.kenn.io/docbank/document/media"
)

// render reports nothing: a commit built with this tag has no web-archive
// extractor, so no file can be extracted.
func render(context.Context, *testing.T, sample, media.CapabilityRecord) *rendering { return nil }
