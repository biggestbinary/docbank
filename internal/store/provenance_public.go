package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

const MaxProvenancePageSize = 1000

// ProvenanceFact is one immutable statement about where a document entered
// Docbank. A newer fact may supersede an older fact without rewriting it.
type ProvenanceFact struct {
	Identity          string
	NodeID            int64
	IngestID          string
	IngestStartedAt   string
	SourceKind        string
	SourceDescription string
	OriginalPath      string
	OriginalMTime     *string
	Supersedes        *string
	Active            bool
	// ContentVersionID names the content version the fact is bound to. It is
	// empty for a node-level fact that was never bound to a version.
	ContentVersionID string
}

// NodeProvenancePage is one transactionally consistent document and bounded
// page of its newest-ingest-first provenance facts. Path is empty for trash.
type NodeProvenancePage struct {
	Node   Node
	Path   string
	Items  []ProvenanceFact
	Total  int
	Limit  int
	Offset int
}

// NodeProvenance returns immutable origin facts for one file node. The node,
// live path, count, and page come from one read snapshot so the response cannot
// combine provenance with a later move or trash operation.
func (s *Store) NodeProvenance(
	ctx context.Context, nodeID int64, limit, offset int,
) (NodeProvenancePage, error) {
	if limit < 1 || limit > MaxProvenancePageSize {
		return NodeProvenancePage{}, fmt.Errorf(
			"provenance limit must be between 1 and %d", MaxProvenancePageSize,
		)
	}
	if offset < 0 {
		return NodeProvenancePage{}, errors.New("provenance offset must not be negative")
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return NodeProvenancePage{}, fmt.Errorf("starting provenance snapshot: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	page := NodeProvenancePage{Items: []ProvenanceFact{}, Limit: limit, Offset: offset}
	page.Node, err = nodeByIDTx(ctx, tx, nodeID)
	if err != nil {
		return NodeProvenancePage{}, err
	}
	if page.Node.IsDir() {
		return NodeProvenancePage{}, fmt.Errorf("node %d: %w", nodeID, ErrNotFile)
	}
	if page.Node.TrashedAt == nil {
		page.Path, err = pathOf(ctx, tx, nodeID)
		if err != nil {
			return NodeProvenancePage{}, err
		}
	}
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM provenance WHERE node_id = $1`, nodeID,
	).Scan(&page.Total); err != nil {
		return NodeProvenancePage{}, fmt.Errorf("counting provenance for node %d: %w", nodeID, err)
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT p.identity, p.node_id, p.ingest_id, i.started_at,
		       i.source_kind, i.source_desc, p.original_path,
		       p.original_mtime, p.supersedes,
		       NOT EXISTS(SELECT 1 FROM provenance next WHERE next.supersedes = p.identity),
		       (SELECT b.content_version_id FROM provenance_version_bindings b
		        WHERE b.provenance_identity = p.identity
		        ORDER BY b.observed_at DESC, b.content_version_id LIMIT 1)
		FROM provenance p JOIN ingests i ON i.id = p.ingest_id
		WHERE p.node_id = $1
		ORDER BY i.started_at DESC, p.identity DESC
		LIMIT $2 OFFSET $3`, nodeID, limit, offset)
	if err != nil {
		return NodeProvenancePage{}, fmt.Errorf("listing provenance for node %d: %w", nodeID, err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var fact ProvenanceFact
		var originalMTime, supersedes, versionID sql.NullString
		if err := rows.Scan(
			&fact.Identity, &fact.NodeID, &fact.IngestID, &fact.IngestStartedAt,
			&fact.SourceKind, &fact.SourceDescription, &fact.OriginalPath,
			&originalMTime, &supersedes, &fact.Active, &versionID,
		); err != nil {
			return NodeProvenancePage{}, fmt.Errorf("scanning provenance for node %d: %w", nodeID, err)
		}
		fact.SourceKind = publicProvenanceSourceKind(fact.SourceKind)
		fact.OriginalMTime = stringPtr(originalMTime)
		fact.Supersedes = stringPtr(supersedes)
		fact.ContentVersionID = versionID.String
		page.Items = append(page.Items, fact)
	}
	if err := rows.Err(); err != nil {
		return NodeProvenancePage{}, fmt.Errorf("listing provenance for node %d: %w", nodeID, err)
	}
	if err := tx.Commit(); err != nil {
		return NodeProvenancePage{}, fmt.Errorf("closing provenance snapshot: %w", err)
	}
	return page, nil
}

// ProvenanceVersion locates one content version by an origin fact bound to it.
type ProvenanceVersion struct {
	ProvenanceIdentity string
	NodeID             int64
	ContentVersionID   string
	BlobHash           string
	OriginalPath       string
	OriginalMTime      *string
	ObservedAt         string
	Active             bool
}

// ProvenanceVersionPage is one bounded page of versions bound to a source.
type ProvenanceVersionPage struct {
	Items  []ProvenanceVersion
	Total  int
	Limit  int
	Offset int
}

// ProvenanceVersions finds every content version bound to a caller-supplied
// fact with this exact kind and description, oldest binding first. A consumer
// that recorded its own receipt ID as the description recovers the version it
// published from this call alone. The list includes superseded facts; Active
// tells them apart.
func (s *Store) ProvenanceVersions(
	ctx context.Context, sourceKind, sourceDescription string, limit, offset int,
) (ProvenanceVersionPage, error) {
	if limit < 1 || limit > MaxProvenancePageSize {
		return ProvenanceVersionPage{}, fmt.Errorf(
			"provenance limit must be between 1 and %d", MaxProvenancePageSize)
	}
	if offset < 0 {
		return ProvenanceVersionPage{}, errors.New("provenance offset must not be negative")
	}
	if sourceKind == "" || sourceDescription == "" {
		return ProvenanceVersionPage{}, errors.New("provenance source kind and description are required")
	}
	for name, value := range map[string]string{"kind": sourceKind, "description": sourceDescription} {
		if err := validateUTF8Field("provenance source "+name, value); err != nil {
			return ProvenanceVersionPage{}, err
		}
	}
	pg := s.postgresSchema != ""
	prefix := "substr(i.source_desc, 1, 256) = substr($2, 1, 256)"
	if pg {
		prefix = "substring(i.source_desc FROM 1 FOR 256) = substring($2::bytea FROM 1 FOR 256)"
	}
	storedKind := storedString(pg, callerSuppliedSourceKindPrefix+sourceKind)
	storedDesc := storedString(pg, sourceDescription)
	const from = ` FROM ingests i
		JOIN provenance p ON p.ingest_id = i.id
		JOIN provenance_version_bindings b ON b.provenance_identity = p.identity
		JOIN content_versions cv ON cv.version_id = b.content_version_id
		WHERE i.source_kind = $1 AND `
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return ProvenanceVersionPage{}, fmt.Errorf("starting provenance lookup snapshot: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	page := ProvenanceVersionPage{Items: []ProvenanceVersion{}, Limit: limit, Offset: offset}
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*)`+from+prefix+` AND i.source_desc = $2`,
		storedKind, storedDesc).Scan(&page.Total); err != nil {
		return ProvenanceVersionPage{}, fmt.Errorf("counting provenance versions: %w", err)
	}
	rows, err := tx.QueryContext(ctx, `SELECT p.identity, p.node_id, b.content_version_id, cv.blob_hash,
		p.original_path, p.original_mtime, b.observed_at,
		NOT EXISTS(SELECT 1 FROM provenance next WHERE next.supersedes = p.identity)`+from+prefix+
		` AND i.source_desc = $2
		ORDER BY b.observed_at, p.identity, b.content_version_id LIMIT $3 OFFSET $4`,
		storedKind, storedDesc, limit, offset)
	if err != nil {
		return ProvenanceVersionPage{}, fmt.Errorf("listing provenance versions: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var item ProvenanceVersion
		var mtime sql.NullString
		if err := rows.Scan(&item.ProvenanceIdentity, &item.NodeID, &item.ContentVersionID, &item.BlobHash,
			&item.OriginalPath, &mtime, &item.ObservedAt, &item.Active); err != nil {
			return ProvenanceVersionPage{}, fmt.Errorf("scanning provenance version: %w", err)
		}
		item.OriginalMTime = stringPtr(mtime)
		page.Items = append(page.Items, item)
	}
	if err := rows.Err(); err != nil {
		return ProvenanceVersionPage{}, fmt.Errorf("listing provenance versions: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return ProvenanceVersionPage{}, fmt.Errorf("closing provenance lookup snapshot: %w", err)
	}
	return page, nil
}
