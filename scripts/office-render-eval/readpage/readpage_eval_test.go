//go:build ignore

// Before/after eval for the shared PDF page reader. run.sh copies this file
// into document/renderpdf as zz_readpage_eval_test.go, because it injects the
// provider's unexported readPage, then runs TestReadPageEval. It uses only
// symbols that exist at the PR base and on the PR branch. Every input is
// synthetic: fake page text and a fake converter.

package renderpdf

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/media/mediatest"
	"go.kenn.io/docbank/internal/pdfproduction"
)

type evalRow struct {
	Case         string   `json:"case"`
	Outcome      string   `json:"outcome"`
	Detail       string   `json:"detail,omitempty"`
	Family       string   `json:"family,omitempty"`
	Completeness string   `json:"completeness,omitempty"`
	Units        int      `json:"units,omitempty"`
	Omissions    []string `json:"omissions,omitempty"`
	Warnings     []string `json:"warnings,omitempty"`
	Usage        string   `json:"usage,omitempty"`
	TextSHA256   string   `json:"text_sha256,omitempty"`
}

// fakePages returns a readPage serving the given escaped-before text per page.
// A nil entry in errs means no error; pagesReported overrides the page count.
func fakePages(texts []string, errs map[int]error, reported int) func(context.Context, []byte, int, int64, int) (pdfproduction.PDFTextPage, error) {
	return func(_ context.Context, _ []byte, index int, _ int64, _ int) (pdfproduction.PDFTextPage, error) {
		if err := errs[index]; err != nil {
			return pdfproduction.PDFTextPage{}, err
		}
		text := texts[index]
		return pdfproduction.PDFTextPage{Pages: reported, Characters: len(text), Text: text}, nil
	}
}

func TestReadPageEval(t *testing.T) {
	out := os.Getenv("READPAGE_EVAL_OUT")
	if out == "" {
		t.Skip("set READPAGE_EVAL_OUT to run the eval")
	}
	type evalCase struct {
		name, file, family, mediaType string
		pages                         int
		texts                         []string
		errs                          map[int]error
		reported                      int
		limit                         int
	}
	three := []string{"alpha one", "beta two", "gamma three"}
	cases := []evalCase{
		{name: "word_three_pages", file: "synthetic.doc", family: "word", mediaType: "application/msword", pages: 3, texts: three, reported: 3},
		{name: "word_blank_and_whitespace_pages", file: "synthetic.doc", family: "word", mediaType: "application/msword", pages: 3, texts: []string{"alpha one", "", "   "}, reported: 3},
		{name: "word_escaped_text", file: "synthetic.doc", family: "word", mediaType: "application/msword", pages: 1, texts: []string{"<tag> & text"}, reported: 1},
		{name: "presentation_degraded", file: "synthetic.ppt", family: "presentation", mediaType: "application/vnd.ms-powerpoint", pages: 3, texts: three, reported: 3},
		{name: "spreadsheet_degraded", file: "synthetic.xls", family: "spreadsheet", mediaType: "application/vnd.ms-excel", pages: 3, texts: three, reported: 3},
		{name: "drawing_degraded", file: "synthetic.vsd", family: "drawing", mediaType: "application/vnd.visio", pages: 3, texts: three, reported: 3},
		{name: "no_readable_text_at_all", file: "synthetic.doc", family: "word", mediaType: "application/msword", pages: 2, texts: []string{"", ""}, reported: 2},
		{name: "output_limit", file: "synthetic.doc", family: "word", mediaType: "application/msword", pages: 3, texts: three, reported: 3, limit: 12},
		{name: "page_read_rss_limit", file: "synthetic.doc", family: "word", mediaType: "application/msword", pages: 3, texts: three, reported: 3,
			errs: map[int]error{1: fmt.Errorf("read: %w", &pdfproduction.RSSLimitError{})}},
		{name: "page_read_deadline", file: "synthetic.doc", family: "word", mediaType: "application/msword", pages: 3, texts: three, reported: 3,
			errs: map[int]error{1: fmt.Errorf("read: %w", context.DeadlineExceeded)}},
		{name: "page_read_other_error", file: "synthetic.doc", family: "word", mediaType: "application/msword", pages: 3, texts: three, reported: 3,
			errs: map[int]error{1: errors.New("invalid page")}},
		{name: "page_count_mismatch", file: "synthetic.doc", family: "word", mediaType: "application/msword", pages: 3, texts: three, reported: 5},
	}
	var rows []evalRow
	for _, test := range cases {
		runner := &recordingRunner{identity: testRunnerIdentity, pdf: testPDFBytesPages(test.pages)}
		kind := FlatTextKind
		switch test.family {
		case "presentation":
			kind = FlatPresKind
		case "spreadsheet":
			kind = FlatCalcKind
		case "drawing":
			kind = FlatDrawKind
		}
		runner.output = flatODF(kind, "<p/>")
		provider := newTestProvider(t, runner)
		provider.readPage = fakePages(test.texts, test.errs, test.reported)
		content := providerFixture(t, test.file)
		upload := mediatest.NewUpload(content, document.AuthorizedUploadMetadata{Filename: test.file, MediaFamily: test.family, MediaType: test.mediaType})
		authorization := mediatest.Authorization(provider.Descriptor(), upload.Metadata())
		if test.limit > 0 {
			authorization.MaxTotalResultBytes = test.limit
		}
		result, err := document.RenderRendition(t.Context(), provider, upload, authorization)
		row := evalRow{Case: test.name}
		if err != nil {
			row.Outcome = "error"
			var providerError *document.RenditionProviderError
			if errors.As(err, &providerError) {
				row.Outcome = "error:" + string(providerError.Code())
			}
			if cause := errors.Unwrap(err); cause != nil {
				row.Detail = strings.SplitN(cause.Error(), "\n", 2)[0]
			}
			rows = append(rows, row)
			continue
		}
		row.Outcome = "ok"
		row.Family = result.Evidence.Family
		row.Completeness = string(result.Evidence.Completeness)
		row.Units = len(result.Evidence.Units)
		var text strings.Builder
		for _, unit := range result.Evidence.Units {
			text.WriteString(unit.Text + "\x1f")
		}
		for _, omission := range result.Evidence.Omissions {
			label := omission.Reason
			if omission.Locator != nil {
				label = fmt.Sprintf("%s@%d", omission.Reason, omission.Locator.Start)
			}
			row.Omissions = append(row.Omissions, label)
		}
		sum := sha256.Sum256([]byte(text.String()))
		row.TextSHA256 = hex.EncodeToString(sum[:8])
		row.Warnings = result.Receipt.Warnings
		row.Usage = fmt.Sprintf("%+v", result.Receipt.Usage)
		rows = append(rows, row)
	}
	data, err := json.MarshalIndent(rows, "", "  ")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(out, append(data, '\n'), 0o600))
}
