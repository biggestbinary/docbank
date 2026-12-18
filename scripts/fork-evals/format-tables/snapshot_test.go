//go:build ignore

// This file is copied into internal/processing by run.sh, with this header
// removed, so it can reach the unexported extension chooser. It uses only
// symbols present at the base commit and on the branch.

package processing

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/renderpdf"
)

// TestFormatTablesSnapshot writes the extension for every catalog media type
// (plus a few off-catalog ones) and the Office provider capability rows with
// the provider fingerprint. All inputs are synthetic catalog data.
func TestFormatTablesSnapshot(t *testing.T) {
	var out strings.Builder
	for _, format := range document.FormatMetadataCatalog() {
		fmt.Fprintf(&out, "ext %s %s\n", format.MediaType, extensionForMediaType(format.MediaType))
	}
	for _, mediaType := range []string{"audio/x-wav", "audio/x-m4a", "text/plain; charset=utf-8",
		"MULTIPART/Related", "application/octet-stream", ""} {
		fmt.Fprintf(&out, "ext %q %s\n", mediaType, extensionForMediaType(mediaType))
	}
	descriptor, err := renderpdf.ProviderDescriptor(renderpdf.ProviderProfile{MaxDocumentBytes: 1 << 20, MaxPages: 50})
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(&out, "fingerprint %s\n", descriptor.Fingerprint)
	for _, format := range descriptor.SupportedFormats {
		fmt.Fprintf(&out, "capability %s %s %s\n", format.MediaFamily, format.MediaType, format.InputKind)
	}
	if path := os.Getenv("EVAL_OUT"); path != "" {
		if err := os.WriteFile(path, []byte(out.String()), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Log(out.String())
}
