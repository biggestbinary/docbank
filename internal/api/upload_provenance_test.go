package api_test

import (
	"bytes"
	"encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.kenn.io/docbank/internal/api"
	"go.kenn.io/docbank/internal/config"
)

const syntheticKind = "synthetic.receipt/v1"

func originHeader(receipt, path string) string {
	out, err := json.Marshal(api.UploadProvenance{SourceKind: syntheticKind, SourceDescription: receipt, OriginalPath: path})
	if err != nil {
		panic(err)
	}
	return string(out)
}

func uploadWithOrigin(t *testing.T, ts *httptest.Server, rootID int64, name string, content []byte, header string) (*http.Response, string) {
	t.Helper()
	return sendUpload(t, ts.URL, ts.Client(), rootID, uploadRequest{
		name: name, content: content, provenance: header,
		expectedHash: uploadIdentity(content), expectedSize: int64(len(content)),
	})
}

func nodeProvenance(t *testing.T, ts *httptest.Server, id int64) api.ProvenancePage {
	t.Helper()
	resp, body := do(t, ts, http.MethodGet, "/api/v1/nodes/"+strconv.FormatInt(id, 10)+"/provenance", nil, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	var page api.ProvenancePage
	require.NoError(t, json.Unmarshal([]byte(body), &page))
	return page
}

func versionsFor(t *testing.T, ts *httptest.Server, receipt string) api.ProvenanceVersionPage {
	t.Helper()
	query := url.Values{"source_kind": {syntheticKind}, "source_description": {receipt}}
	resp, body := do(t, ts, http.MethodGet, "/api/v1/provenance/versions?"+query.Encode(), nil, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	var page api.ProvenanceVersionPage
	require.NoError(t, json.Unmarshal([]byte(body), &page))
	return page
}

func TestUploadRecordsOriginBoundToItsVersion(t *testing.T) {
	t.Parallel()
	ts, s := newTestServer(t, nil)
	resp, body := uploadWithOrigin(t, ts, s.RootID(), "a.txt", []byte("synthetic body"), originHeader("rcpt-1", "origin://alpha/a"))
	require.Equal(t, http.StatusCreated, resp.StatusCode, body)
	var receipt api.UploadReceipt
	require.NoError(t, json.Unmarshal([]byte(body), &receipt))

	var bound []api.ProvenanceFact
	for _, fact := range nodeProvenance(t, ts, receipt.Node.ID).Items {
		if fact.SourceKind == syntheticKind {
			bound = append(bound, fact)
		}
	}
	require.Len(t, bound, 1)
	assert.Equal(t, receipt.Node.CurrentVersionID, bound[0].ContentVersionID)
	assert.Equal(t, "rcpt-1", bound[0].SourceDescription)
	assert.Equal(t, "origin://alpha/a", bound[0].OriginalPath)

	found := versionsFor(t, ts, "rcpt-1")
	require.Equal(t, 1, found.Total)
	assert.Equal(t, receipt.Node.ID, found.Items[0].NodeID)
	assert.Equal(t, receipt.Node.CurrentVersionID, found.Items[0].ContentVersionID)
	assert.Equal(t, receipt.ComputedHash, found.Items[0].BlobHash)
	assert.Zero(t, versionsFor(t, ts, "rcpt-none").Total)
}

func TestUploadDigestMismatchWritesNeitherVersionNorFact(t *testing.T) {
	t.Parallel()
	ts, s := newTestServer(t, nil)
	content := []byte("synthetic body")
	resp, body := sendUpload(t, ts.URL, ts.Client(), s.RootID(), uploadRequest{
		name: "bad.txt", content: content, provenance: originHeader("rcpt-bad", "origin://bad"),
		expectedHash: uploadIdentity([]byte("different")), expectedSize: int64(len(content)),
	})
	require.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode, body)
	assert.Contains(t, body, "digest_mismatch")
	_, err := s.NodeByPath(t.Context(), "/bad.txt")
	require.Error(t, err)
	assert.Zero(t, versionsFor(t, ts, "rcpt-bad").Total)
}

func TestUploadRejectsMalformedOriginBeforeWriting(t *testing.T) {
	t.Parallel()
	ts, s := newTestServer(t, nil)
	for name, header := range map[string]string{
		"not json":      "nope",
		"missing path":  `{"source_kind":"k","source_description":"d"}`,
		"unknown field": `{"source_kind":"k","source_description":"d","original_path":"p","extra":1}`,
		"with fetch":    originHeader("rcpt-f", "origin://f"),
	} {
		in := uploadRequest{name: "m.txt", content: []byte("x"), provenance: header, expectedHash: uploadIdentity([]byte("x")), expectedSize: 1}
		if name == "with fetch" {
			in.urlFetch = `{"version":1,"requested_url":"https://example.test/m.txt","final_url":"https://example.test/m.txt","fetched_at":"2026-01-01T00:00:00Z"}`
		}
		resp, body := sendUpload(t, ts.URL, ts.Client(), s.RootID(), in)
		assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode, name+": "+body)
		_, err := s.NodeByPath(t.Context(), "/m.txt")
		require.Error(t, err, name)
	}
}

func TestUploadFromTwoOriginsKeepsBothReceipts(t *testing.T) {
	t.Parallel()
	ts, s := newTestServer(t, nil)
	same := []byte("identical synthetic bytes")
	resp, body := uploadWithOrigin(t, ts, s.RootID(), "same.txt", same, originHeader("rcpt-a", "origin://a"))
	require.Equal(t, http.StatusCreated, resp.StatusCode, body)
	var first api.UploadReceipt
	require.NoError(t, json.Unmarshal([]byte(body), &first))
	resp, body = uploadWithOrigin(t, ts, s.RootID(), "same.txt", same, originHeader("rcpt-b", "origin://b"))
	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	var second api.UploadReceipt
	require.NoError(t, json.Unmarshal([]byte(body), &second))
	assert.Equal(t, first.Node.ID, second.Node.ID)
	for _, receipt := range []string{"rcpt-a", "rcpt-b"} {
		found := versionsFor(t, ts, receipt)
		require.Equal(t, 1, found.Total, receipt)
		assert.Equal(t, first.Node.CurrentVersionID, found.Items[0].ContentVersionID)
	}
}

func TestReplaceContentRecordsOriginAndKeepsOlderFact(t *testing.T) {
	t.Parallel()
	ts, s := newTestServer(t, nil)
	resp, body := uploadWithOrigin(t, ts, s.RootID(), "r.txt", []byte("first body"), originHeader("rcpt-1", "origin://r/1"))
	require.Equal(t, http.StatusCreated, resp.StatusCode, body)
	var created api.UploadReceipt
	require.NoError(t, json.Unmarshal([]byte(body), &created))
	firstVersion := created.Node.CurrentVersionID

	next := []byte("second body")
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPut,
		ts.URL+"/api/v1/nodes/"+strconv.FormatInt(created.Node.ID, 10)+"/content", bytes.NewReader(next))
	require.NoError(t, err)
	req.Header.Set("If-Match", strconv.Quote(strconv.FormatInt(created.Node.Revision, 10)))
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set(api.BlobHashHeader, uploadIdentity(next))
	req.Header.Set(api.BlobSizeHeader, strconv.Itoa(len(next)))
	req.Header.Set(api.ProvenanceHeader, originHeader("rcpt-2", "origin://r/2"))
	put, err := ts.Client().Do(req)
	require.NoError(t, err)
	defer func() { _ = put.Body.Close() }()
	var replaced api.ContentReplacementReceipt
	putBody, err := io.ReadAll(put.Body)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(putBody, &replaced), string(putBody))
	require.Equal(t, http.StatusOK, put.StatusCode)

	assert.Equal(t, firstVersion, versionsFor(t, ts, "rcpt-1").Items[0].ContentVersionID)
	assert.Equal(t, replaced.Version.ID, versionsFor(t, ts, "rcpt-2").Items[0].ContentVersionID)
	assert.NotEqual(t, firstVersion, replaced.Version.ID)

	// A stale revision refuses the write and its fact.
	req, err = http.NewRequestWithContext(t.Context(), http.MethodPut,
		ts.URL+"/api/v1/nodes/"+strconv.FormatInt(created.Node.ID, 10)+"/content", bytes.NewReader([]byte("third body")))
	require.NoError(t, err)
	req.Header.Set("If-Match", strconv.Quote(strconv.FormatInt(created.Node.Revision, 10)))
	req.Header.Set(api.BlobHashHeader, uploadIdentity([]byte("third body")))
	req.Header.Set(api.BlobSizeHeader, "10")
	req.Header.Set(api.ProvenanceHeader, originHeader("rcpt-3", "origin://r/3"))
	stale, err := ts.Client().Do(req)
	require.NoError(t, err)
	_ = stale.Body.Close()
	assert.Equal(t, http.StatusPreconditionFailed, stale.StatusCode)
	assert.Zero(t, versionsFor(t, ts, "rcpt-3").Total)
}

func TestSubstrateModeAcceptsUploadWithOrigin(t *testing.T) {
	t.Parallel()
	ts, s := newTestServer(t, func(d *api.Deps) {
		d.Cfg.Substrate = config.SubstrateConfig{Enabled: true}
	})
	resp, body := uploadWithOrigin(t, ts, s.RootID(), "s.txt", []byte("substrate body"), originHeader("rcpt-s", "origin://s"))
	require.Equal(t, http.StatusCreated, resp.StatusCode, body)
	assert.Equal(t, 1, versionsFor(t, ts, "rcpt-s").Total)
}

func TestSupersedingReplacementRetiresOldReceiptLookup(t *testing.T) {
	t.Parallel()
	ts, s := newTestServer(t, nil)
	resp, body := uploadWithOrigin(t, ts, s.RootID(), "v.txt", []byte("first body"), originHeader("rcpt-1", "origin://v/1"))
	require.Equal(t, http.StatusCreated, resp.StatusCode, body)
	var created api.UploadReceipt
	require.NoError(t, json.Unmarshal([]byte(body), &created))
	old := versionsFor(t, ts, "rcpt-1")
	require.Len(t, old.Items, 1)
	require.True(t, old.Items[0].Active)

	next := []byte("second body")
	superseding, err := json.Marshal(api.UploadProvenance{
		SourceKind: syntheticKind, SourceDescription: "rcpt-2", OriginalPath: "origin://v/2",
		Supersedes: &old.Items[0].ProvenanceIdentity,
	})
	require.NoError(t, err)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPut,
		ts.URL+"/api/v1/nodes/"+strconv.FormatInt(created.Node.ID, 10)+"/content", bytes.NewReader(next))
	require.NoError(t, err)
	req.Header.Set("If-Match", strconv.Quote(strconv.FormatInt(created.Node.Revision, 10)))
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set(api.BlobHashHeader, uploadIdentity(next))
	req.Header.Set(api.BlobSizeHeader, strconv.Itoa(len(next)))
	req.Header.Set(api.ProvenanceHeader, string(superseding))
	put, err := ts.Client().Do(req)
	require.NoError(t, err)
	defer func() { _ = put.Body.Close() }()
	putBody, err := io.ReadAll(put.Body)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, put.StatusCode, string(putBody))
	var replaced api.ContentReplacementReceipt
	require.NoError(t, json.Unmarshal(putBody, &replaced))

	old = versionsFor(t, ts, "rcpt-1")
	require.Len(t, old.Items, 1)
	assert.Equal(t, created.Node.CurrentVersionID, old.Items[0].ContentVersionID)
	assert.False(t, old.Items[0].Active)
	current := versionsFor(t, ts, "rcpt-2")
	require.Len(t, current.Items, 1)
	assert.Equal(t, replaced.Version.ID, current.Items[0].ContentVersionID)
	assert.True(t, current.Items[0].Active)
	assert.Equal(t, created.Node.ID, current.Items[0].NodeID)
}
