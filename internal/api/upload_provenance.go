package api

import (
	"encoding/json/v2"
	"fmt"
	"net/http"

	"go.kenn.io/docbank/internal/store"
)

// ProvenanceHeader carries one optional origin fact on an upload or a content
// replacement. The daemon records it in the same transaction as the version.
const ProvenanceHeader = "X-Docbank-Provenance"

// maxProvenanceHeaderBytes bounds the header before it is parsed.
const maxProvenanceHeaderBytes = 8 << 10

// UploadProvenance is the JSON value of ProvenanceHeader. OriginalPath is
// opaque evidence and is never opened.
type UploadProvenance struct {
	SourceKind        string  `json:"source_kind"`
	SourceDescription string  `json:"source_description"`
	OriginalPath      string  `json:"original_path"`
	Supersedes        *string `json:"supersedes,omitempty"`
}

// parseUploadProvenance reads ProvenanceHeader. It returns nil without an
// error when the header is absent, so a request without it behaves as before.
func parseUploadProvenance(r *http.Request) (*store.CallerProvenance, *Error) {
	raw := r.Header.Get(ProvenanceHeader)
	if raw == "" {
		return nil, nil
	}
	invalid := func(detail string) *Error {
		return NewError(http.StatusUnprocessableEntity, "validation", fmt.Sprintf("%s %s", ProvenanceHeader, detail))
	}
	if len(raw) > maxProvenanceHeaderBytes {
		return nil, invalid(fmt.Sprintf("must be at most %d bytes", maxProvenanceHeaderBytes))
	}
	var value UploadProvenance
	if err := json.Unmarshal([]byte(raw), &value, json.RejectUnknownMembers(true)); err != nil {
		return nil, invalid("must be a JSON object with source_kind, source_description, original_path and optional supersedes: " + err.Error())
	}
	origin := store.CallerProvenance{
		SourceKind: value.SourceKind, SourceDescription: value.SourceDescription,
		OriginalPath: value.OriginalPath, Supersedes: value.Supersedes,
	}
	if err := store.ValidateCallerProvenance(origin); err != nil {
		return nil, invalid("is invalid: " + err.Error())
	}
	return &origin, nil
}

const provenanceHeaderDescription = "Optional JSON origin fact recorded with the new version in the same " +
	"transaction: {\"source_kind\",\"source_description\",\"original_path\",\"supersedes\"?}. " +
	"The fact is bound to that version and returned by GET /nodes/{id}/provenance and " +
	"GET /provenance/versions. If any check fails, nothing is written."
