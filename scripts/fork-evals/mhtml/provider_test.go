//go:build docbank_eval && !mhtml_eval_before

package mhtmleval

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/media"
	"go.kenn.io/docbank/document/media/mediatest"
	"go.kenn.io/docbank/document/mhtml"
)

type evalUpload struct{ *mediatest.Upload }

func (evalUpload) Close() error { return nil }

// render runs the in-process extractor on an admitted web archive.
func render(ctx context.Context, t *testing.T, input sample, record media.CapabilityRecord) *rendering {
	t.Helper()
	if record.Format != "mhtml" {
		return nil
	}
	provider, err := mhtml.New(mhtml.Profile{MaxDocumentBytes: 16 << 20, MaxUnits: 1000})
	require.NoError(t, err)
	upload := evalUpload{mediatest.NewUpload(input.Data, document.AuthorizedUploadMetadata{
		Filename: input.Name, MediaFamily: record.MediaFamily, MediaType: record.MediaType,
	})}
	authorization := mediatest.Authorization(provider.Descriptor(), upload.Metadata())
	authorization.DiscloseFilename = true
	out := &rendering{}
	if analysis, err := mhtml.Analyze(input.Data); err == nil {
		out.externalSeen = analysis.References.External
		out.inlineResolved = analysis.References.Inline
	}
	rendered, err := document.RenderRendition(ctx, provider, upload, authorization)
	if err != nil {
		return out
	}
	var text strings.Builder
	for _, unit := range rendered.Evidence.Units {
		text.WriteString(unit.Text)
		text.WriteString("\n")
	}
	body := text.String()
	out.extracted = strings.TrimSpace(body) != "" && (input.Sentinel == "" || strings.Contains(body, input.Sentinel))
	for _, url := range input.ExternalURLs {
		if strings.Contains(body, url) {
			out.leaked++
		}
	}
	return out
}
