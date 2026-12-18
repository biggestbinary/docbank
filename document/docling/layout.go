package docling

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/internal/providerutil"
	"go.kenn.io/docbank/document/layout"
	"go.kenn.io/docbank/document/providerhttp"
	"go.kenn.io/docbank/internal/recordtime"
)

// LayoutEngineContract names the Docling Serve request this engine sends. A
// change to the request options or to how results are read needs a new value,
// because it changes the layout provider's identity.
const LayoutEngineContract = "docling-serve-layout/v1:to=json;ocr=on;tables=accurate;images=off;pdf=docling_parse"

const statusPartialSuccess = "partial_success"

// layoutFields are the conversion options sent with every upload. Docling
// runs OCR only on regions without a text layer unless force_ocr is set.
var layoutFields = [][2]string{
	{"to_formats", "json"}, {"target_type", "inbody"},
	{"do_ocr", "true"}, {"do_table_structure", "true"}, {"table_mode", "accurate"},
	{"include_images", "false"}, {"image_export_mode", "placeholder"}, {"pdf_backend", "docling_parse"},
}

// LayoutProfile connects the layout engine to one Docling Serve on this host.
type LayoutProfile struct {
	// Endpoint is the loopback origin, such as http://127.0.0.1:5001.
	Endpoint string
	// SecretBinding names the API key, or is empty when the server needs none.
	SecretBinding                              string
	RequestTimeout, TotalTimeout, PollInterval time.Duration
	MaxPollAttempts                            int
	MaxResponseBytes                           int64
}

// LayoutEngine is a layout.Engine backed by a Docling Serve on this host.
type LayoutEngine struct {
	client *Client
}

var _ layout.Engine = (*LayoutEngine)(nil)

// NewLayoutEngine builds the engine with a client that can reach only the
// loopback endpoint. It does not contact the server.
func NewLayoutEngine(profile LayoutProfile, secrets SecretResolver) (*LayoutEngine, error) {
	timeout := profile.RequestTimeout
	if timeout == 0 {
		timeout = defaultRequestTimeout
	}
	httpClient, err := providerhttp.NewLoopbackClient(profile.Endpoint, timeout)
	if err != nil {
		return nil, err
	}
	// The transport client needs a descriptor only for its origin rules; the
	// layout provider owns the identity docbank records.
	descriptor, err := DocumentDescriptor(document.RenditionTrustOperatorNetwork)
	if err != nil {
		return nil, err
	}
	if secrets == nil {
		profile.SecretBinding = ""
	}
	client, err := newTransportClient(Profile{
		Origin: profile.Endpoint, Descriptor: descriptor, SecretBinding: profile.SecretBinding,
		RequestTimeout: profile.RequestTimeout, TotalTimeout: profile.TotalTimeout, PollInterval: profile.PollInterval,
		MaxPollAttempts: profile.MaxPollAttempts, MaxResponseBytes: profile.MaxResponseBytes,
		MaxDocumentBytes: layout.MaxDocumentBytes,
	}, secrets, httpClient)
	if err != nil {
		return nil, err
	}
	return &LayoutEngine{client: client}, nil
}

// Identity names the request contract, not the deployment.
func (engine *LayoutEngine) Identity() string { return LayoutEngineContract }

// LocalOnly is true: NewLayoutEngine always builds the loopback-only client.
func (engine *LayoutEngine) LocalOnly() bool { return engine != nil && engine.client != nil }

// Analyze converts one document and returns its pages in Docling's reading order.
func (engine *LayoutEngine) Analyze(ctx context.Context, source layout.Source) (layout.Analysis, error) {
	if engine == nil || engine.client == nil {
		return layout.Analysis{}, errors.New("docling: layout engine is required")
	}
	// A connection failure during upload is an ambiguous submission, which a
	// job cannot retry on its own. Checking readiness first turns an engine
	// that is not running into a plain transient error before anything is sent.
	if err := engine.Ready(ctx); err != nil {
		if ctx.Err() != nil {
			return layout.Analysis{}, provider.Canceled(ctx.Err())
		}
		return layout.Analysis{}, provider.Classified(document.RenditionErrorTransient, "the local Docling Serve is not ready", err)
	}
	client := engine.client
	operation, err := providerutil.NewOperation(ctx, provider,
		recordtime.Now().UTC().Add(client.totalTimeout).Format(providerutil.TimestampForm), client.totalTimeout)
	if err != nil {
		return layout.Analysis{}, err
	}
	defer operation.Cancel()
	run := &rendering{
		operation: operation, source: source.Content, inputBytes: int64(len(source.Content)),
		metadata: document.AuthorizedUploadMetadata{Filename: source.Filename, MediaType: source.MediaType},
		// The result size is bounded by the engine's own response limit.
		authorization: document.RenditionAuthorization{MaxTotalResultBytes: int(client.executor.MaxResponseBytes)},
	}
	task, result, err := client.convert(run, layoutFields)
	if err != nil {
		return layout.Analysis{}, err
	}
	// As in buildResult, either the task or the result can report partial success.
	if task.status == statusPartialSuccess {
		result.status = task.status
	}
	return readLayout(result, source.Pages)
}

// Ready reports whether the server answers its readiness route.
func (engine *LayoutEngine) Ready(ctx context.Context) error {
	if engine == nil || engine.client == nil {
		return errors.New("docling: layout engine is required")
	}
	operation, err := providerutil.NewOperation(ctx, provider,
		recordtime.Now().UTC().Add(time.Minute).Format(providerutil.TimestampForm), 10*time.Second)
	if err != nil {
		return err
	}
	defer operation.Cancel()
	var usage providerutil.Usage
	response, err := engine.client.executor.Do(operation, &usage, providerutil.Request{
		Stage: providerutil.StageJob, Method: http.MethodGet, Path: "/ready", MaxResponseBytes: 4 << 10,
	})
	if err != nil {
		return err
	}
	if response.Status != http.StatusOK {
		return provider.StatusError(providerutil.StageJob, response.Status, response.RetryAfter, nil)
	}
	return nil
}

// readLayout maps a Docling result onto the source's pages. Page text uses
// the same mapping as the Docling rendition client: text items and Markdown
// tables in reading order, each on the one page its provenance names.
func readLayout(result doclingResult, pages int64) (layout.Analysis, error) {
	var wire doclingDocument
	if len(result.document) == 0 || json.Unmarshal(result.document, &wire) != nil ||
		wire.SchemaName != "DoclingDocument" || !supportedDoclingMajor(wire.Version) {
		return layout.Analysis{}, provider.Malformed("Docling layout result requires a supported document schema", nil)
	}
	if int64(len(wire.Pages)) != pages {
		return layout.Analysis{}, provider.Malformed("Docling page registry does not match the source", nil)
	}
	indexes, texts, unmappedTables, ok := doclingPageTexts(&wire, 1, true)
	if !ok {
		return layout.Analysis{}, provider.Malformed("Docling layout result has unlocated text", nil)
	}
	failed := map[int64]bool{}
	if result.status == statusPartialSuccess {
		partial, err := parsePartialPages(result.errors)
		if err != nil {
			return layout.Analysis{}, err
		}
		for _, page := range partial {
			failed[page] = true
		}
	}
	ocr, err := ocrPages(result.confidence)
	if err != nil {
		return layout.Analysis{}, err
	}
	analysis := layout.Analysis{Pages: make([]layout.Page, 0, len(indexes))}
	for _, number := range indexes {
		analysis.Pages = append(analysis.Pages, layout.Page{
			Number: number, Text: strings.Join(texts[number], "\n\n"), OCR: ocr[number], Failed: failed[number],
		})
	}
	describedPictures := 0
	for _, picture := range wire.Pictures {
		if picture.describes() {
			describedPictures++
		}
	}
	for _, field := range []struct {
		name  string
		count int
	}{
		{"tables", unmappedTables}, {"pictures", describedPictures},
		{"key_value_items", len(wire.KeyValueItems)}, {"form_items", len(wire.FormItems)},
		{"field_regions", len(wire.FieldRegions)}, {"field_items", len(wire.FieldItems)},
	} {
		if field.count != 0 {
			analysis.Unmapped = append(analysis.Unmapped, field.name)
		}
	}
	return analysis, nil
}

// ocrPages reads Docling's per-page confidence. A page has an ocr_score only
// when OCR recognized text on it, so a present score marks machine OCR.
func ocrPages(raw jsontext.Value) (map[int64]bool, error) {
	result := map[int64]bool{}
	if len(raw) == 0 || string(raw) == "null" {
		return result, nil
	}
	var wire struct {
		Pages map[string]struct {
			OCRScore *float64 `json:"ocr_score"`
		} `json:"pages"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return nil, provider.Malformed("Docling confidence report is invalid", err)
	}
	for key, page := range wire.Pages {
		number, err := strconv.ParseInt(key, 10, 64)
		if err != nil || number < 1 {
			return nil, provider.Malformed("Docling confidence names an invalid page", err)
		}
		result[number] = page.OCRScore != nil
	}
	return result, nil
}
