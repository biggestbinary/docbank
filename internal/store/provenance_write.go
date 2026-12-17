package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"go.kenn.io/docbank/internal/query"
)

// ProvenanceAppendInput describes one post-ingest origin assertion. A positive
// IfRevision is required; UnconditionalRev is reserved for embedded callers
// that have already serialized the operation through their own lifecycle.
type ProvenanceAppendInput struct {
	NodeID            int64
	IfRevision        int64
	SourceKind        string
	SourceDescription string
	OriginalPath      string
	OriginalMTime     *string
	Supersedes        *string
}

// ProvenanceAppendResult is the authority committed by AppendNodeProvenance.
type ProvenanceAppendResult struct {
	Node Node
	Path string
	Fact ProvenanceFact
}

// AppendNodeProvenance appends one immutable origin assertion and advances
// the target node revision in the same metadata transaction.
func (s *Store) AppendNodeProvenance(
	ctx context.Context, input ProvenanceAppendInput,
) (ProvenanceAppendResult, error) {
	if input.NodeID < 1 {
		return ProvenanceAppendResult{}, fmt.Errorf("provenance node ID must be positive: %w", ErrNotFound)
	}
	if input.IfRevision < 1 && input.IfRevision != UnconditionalRev {
		return ProvenanceAppendResult{}, errors.New("provenance revision must be positive")
	}
	if err := validateProvenanceAppendFields(input); err != nil {
		return ProvenanceAppendResult{}, err
	}
	run, err := s.BeginCallerSuppliedIngest(ctx, input.SourceKind, input.SourceDescription)
	if err != nil {
		return ProvenanceAppendResult{}, err
	}
	var result ProvenanceAppendResult
	err = s.withStorageTx(ctx, func(tx *sql.Tx) error {
		var err error
		result, err = s.appendProvenanceTx(ctx, tx, run, input, run.record.StartedAt, "")
		return err
	})
	if err != nil {
		return ProvenanceAppendResult{}, err
	}
	return result, nil
}

// appendProvenanceTx publishes one origin fact inside the caller's transaction.
// recordedAt stamps the node revision, the audit operation and any binding.
// A non-empty bindVersionID pins the fact to that content version of the node.
func (s *Store) appendProvenanceTx(
	ctx context.Context, tx *sql.Tx, run IngestRun, input ProvenanceAppendInput,
	recordedAt, bindVersionID string,
) (ProvenanceAppendResult, error) {
	var result ProvenanceAppendResult
	prior, err := validateProvenanceTargetTx(ctx, tx, input)
	if err != nil {
		return result, err
	}
	activeAudit, err := auditAuthorityActiveTx(ctx, tx)
	if err != nil {
		return result, err
	}
	if _, err := s.ensureIngestRunTx(ctx, tx, run); err != nil {
		return result, err
	}
	provenance, binding, err := s.insertProvenanceRecordTx(ctx, tx, run.record.ID, input, recordedAt, bindVersionID)
	if err != nil {
		return result, err
	}
	if err := s.refreshProvenanceTargetTx(ctx, tx, prior, input, run, provenance, recordedAt, bindVersionID, &result); err != nil {
		return result, err
	}
	if !activeAudit {
		return result, nil
	}
	authority, scopes, nodeSequence, err := s.loadAuditedNodeAuthority(ctx, tx, input.NodeID)
	if err != nil {
		return result, err
	}
	return result, persistAuditedProvenanceAppend(ctx, tx, s.vaultID, run.record.ID,
		recordedAt, nodeSequence, authority, scopes, prior, result.Node, run.record, provenance, binding)
}

func validateProvenanceTargetTx(ctx context.Context, tx *sql.Tx, input ProvenanceAppendInput) (Node, error) {
	prior, err := nodeByIDTx(ctx, tx, input.NodeID)
	if err != nil {
		return Node{}, err
	}
	if prior.IsDir() {
		return Node{}, fmt.Errorf("node %d: %w", input.NodeID, ErrNotFile)
	}
	if input.IfRevision != UnconditionalRev && prior.Revision != input.IfRevision {
		return Node{}, fmt.Errorf("node %d at revision %d, expected %d: %w",
			input.NodeID, prior.Revision, input.IfRevision, ErrStaleRevision)
	}
	if input.Supersedes != nil {
		if err := validateProvenancePredecessorTx(ctx, tx, input.NodeID, *input.Supersedes); err != nil {
			return Node{}, err
		}
	}
	return prior, nil
}

func (s *Store) insertProvenanceRecordTx(
	ctx context.Context, tx *sql.Tx, ingestID string, input ProvenanceAppendInput, recordedAt, bindVersionID string,
) (metadataProvenance, *ProvenanceVersionBinding, error) {
	provenance := metadataProvenance{
		Type: metadataProvenanceType, NodeID: input.NodeID, IngestID: ingestID,
		OriginalPath: input.OriginalPath, OriginalMTime: input.OriginalMTime,
		Supersedes: input.Supersedes,
	}
	var err error
	provenance.Identity, err = provenanceIdentity(provenance)
	if err != nil {
		return metadataProvenance{}, nil, fmt.Errorf("identifying appended provenance: %w", err)
	}
	if err := validateProvenanceRecord(provenance); err != nil {
		return metadataProvenance{}, nil, fmt.Errorf("validating appended provenance: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO provenance(
		identity,node_id,ingest_id,original_path,original_mtime,supersedes)
		VALUES($1,$2,$3,$4,$5,$6)`, provenance.Identity, provenance.NodeID, provenance.IngestID,
		storedString(s.postgresSchema != "", provenance.OriginalPath), nullString(provenance.OriginalMTime), nullString(provenance.Supersedes)); err != nil {
		return metadataProvenance{}, nil, fmt.Errorf("recording appended provenance: %w", err)
	}
	if provenance.Supersedes != nil {
		if err := s.invalidateSupersededProvenanceEventsTx(ctx, tx, *provenance.Supersedes); err != nil {
			return metadataProvenance{}, nil, err
		}
	}
	if bindVersionID == "" {
		return provenance, nil, nil
	}
	binding := &ProvenanceVersionBinding{
		ProvenanceIdentity: provenance.Identity, ContentVersionID: bindVersionID,
		ObservedAt: recordedAt, BasisRef: provenanceVersionBindingBasis,
	}
	if err := s.bindProvenanceVersionTx(ctx, tx, *binding); err != nil {
		return metadataProvenance{}, nil, fmt.Errorf("binding appended provenance: %w", err)
	}
	return provenance, binding, nil
}

func (s *Store) refreshProvenanceTargetTx(
	ctx context.Context, tx *sql.Tx, prior Node, input ProvenanceAppendInput, run IngestRun,
	provenance metadataProvenance, recordedAt, bindVersionID string, result *ProvenanceAppendResult,
) error {
	if err := bumpRevisionTx(ctx, tx, input.NodeID, recordedAt); err != nil {
		return err
	}
	var err error
	result.Node, err = nodeByIDTx(ctx, tx, input.NodeID)
	if err != nil {
		return err
	}
	if result.Node.TrashedAt == nil {
		if result.Path, err = pathOf(ctx, tx, input.NodeID); err != nil {
			return err
		}
	}
	result.Fact = ProvenanceFact{
		Identity: provenance.Identity, NodeID: provenance.NodeID, IngestID: run.record.ID,
		IngestStartedAt: run.record.StartedAt, SourceKind: input.SourceKind,
		SourceDescription: input.SourceDescription, OriginalPath: input.OriginalPath,
		OriginalMTime: input.OriginalMTime, Supersedes: input.Supersedes, Active: true,
		ContentVersionID: bindVersionID,
	}
	if provenance.Supersedes != nil {
		if err := s.refreshPhotoTimelineTx(ctx, tx, input.NodeID); err != nil {
			return fmt.Errorf("refreshing corrected photo timeline: %w", err)
		}
	}
	if err := s.refreshNodePhotoWorkTx(ctx, tx, result.Node, &prior); err != nil {
		return fmt.Errorf("refreshing provenance photo export: %w", err)
	}
	return nil
}

// validateProvenanceAppendFields checks the caller-supplied fact before any
// transaction opens, so a bad fact never reaches storage.
func validateProvenanceAppendFields(input ProvenanceAppendInput) error {
	mtime := ""
	if input.OriginalMTime != nil {
		if *input.OriginalMTime == "" {
			return fmt.Errorf("%w: timestamp must not be empty", ErrInvalidProvenanceTime)
		}
		mtime = *input.OriginalMTime
	}
	if err := validateProvenanceSourceFields(
		input.SourceKind, input.SourceDescription, input.OriginalPath, mtime,
	); err != nil {
		return err
	}
	if input.Supersedes != nil && *input.Supersedes == "" {
		return fmt.Errorf("superseded provenance identity is empty: %w", ErrProvenanceMismatch)
	}
	return nil
}

func validateProvenancePredecessorTx(
	ctx context.Context, tx *sql.Tx, nodeID int64, identity string,
) error {
	var predecessorNode int64
	var sourceKind string
	if err := tx.QueryRowContext(ctx,
		`SELECT p.node_id, i.source_kind
		 FROM provenance p JOIN ingests i ON i.id=p.ingest_id WHERE p.identity=$1`, identity,
	).Scan(&predecessorNode, &sourceKind); errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("provenance predecessor %s was not found: %w", identity, ErrProvenanceMismatch)
	} else if err != nil {
		return fmt.Errorf("reading provenance predecessor %s: %w", identity, err)
	}
	if predecessorNode != nodeID {
		return fmt.Errorf("provenance predecessor %s belongs to node %d, not %d: %w",
			identity, predecessorNode, nodeID, ErrProvenanceMismatch)
	}
	// Operational facts anchor re-ingest idempotency. Corrections may retire
	// caller-supplied evidence, but must leave those ingest observations active.
	if !query.IsEmbeddedSourceKind(sourceKind) {
		return fmt.Errorf("operational ingest provenance cannot be superseded: %w", ErrProvenanceMismatch)
	}
	var successor bool
	if err := tx.QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM provenance WHERE supersedes=$1)`, identity,
	).Scan(&successor); err != nil {
		return fmt.Errorf("checking provenance predecessor %s: %w", identity, err)
	}
	if successor {
		return fmt.Errorf("provenance predecessor %s is already superseded: %w", identity, ErrProvenanceMismatch)
	}
	return nil
}

// CallerProvenance is one caller-supplied origin fact that travels with a
// content write. The write and the fact commit together or not at all, and the
// fact is bound to the exact content version the write produced.
type CallerProvenance struct {
	SourceKind        string
	SourceDescription string
	OriginalPath      string
	OriginalMTime     *string
	Supersedes        *string
}

func (c CallerProvenance) input(nodeID int64) ProvenanceAppendInput {
	return ProvenanceAppendInput{
		NodeID: nodeID, IfRevision: UnconditionalRev, SourceKind: c.SourceKind,
		SourceDescription: c.SourceDescription, OriginalPath: c.OriginalPath,
		OriginalMTime: c.OriginalMTime, Supersedes: c.Supersedes,
	}
}

// ValidateCallerProvenance checks an origin fact before a caller streams bytes.
func ValidateCallerProvenance(origin CallerProvenance) error {
	return validateProvenanceAppendFields(origin.input(1))
}

// attachOriginTx records origin against node's current content version in the
// caller's transaction. A write that repeats an identical active fact (same
// origin and same superseded fact) for the same version changes nothing, so a
// retried upload stays idempotent. A new or different supersession is applied
// and validated like any other fact.
func (s *Store) attachOriginTx(
	ctx context.Context, tx *sql.Tx, node Node, origin CallerProvenance,
) (Node, error) {
	run, err := s.BeginCallerSuppliedIngest(ctx, origin.SourceKind, origin.SourceDescription)
	if err != nil {
		return Node{}, err
	}
	pg := s.postgresSchema != ""
	var repeated bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(
		SELECT 1 FROM provenance p
		JOIN ingests i ON i.id=p.ingest_id
		JOIN provenance_version_bindings b ON b.provenance_identity=p.identity
		WHERE p.node_id=$1 AND b.content_version_id=$2 AND i.source_kind=$3 AND i.source_desc=$4
		  AND p.original_path=$5 AND COALESCE(p.original_mtime,'')=$6
		  AND COALESCE(p.supersedes,'')=$7
		  AND NOT EXISTS(SELECT 1 FROM provenance next WHERE next.supersedes=p.identity))`,
		node.ID, node.CurrentVersionID,
		storedString(pg, run.record.SourceKind), storedString(pg, run.record.SourceDesc),
		storedString(pg, origin.OriginalPath), stringValue(origin.OriginalMTime), stringValue(origin.Supersedes),
	).Scan(&repeated); err != nil {
		return Node{}, fmt.Errorf("checking repeated provenance: %w", err)
	}
	if repeated {
		return node, nil
	}
	appended, err := s.appendProvenanceTx(ctx, tx, run, origin.input(node.ID), nowRFC3339(), node.CurrentVersionID)
	if err != nil {
		return Node{}, err
	}
	return appended.Node, nil
}

func stringValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// IngestFileWithOrigin is IngestFile for a remote upload that also carries a
// caller-supplied origin fact. It lands the file, or converges on the existing
// node with the same content, and binds the fact to that node's current
// version in the same transaction. A nil plan means parentID names the folder.
func (s *Store) IngestFileWithOrigin(
	ctx context.Context, run IngestRun, parentID int64, plan *IngestDirectoryPlan,
	name, blobHash string, size int64, mimeType, originalPath, originalMtime string,
	origin CallerProvenance, physical ...BlobPhysical,
) (Node, bool, error) {
	if err := ValidateCallerProvenance(origin); err != nil {
		return Node{}, false, err
	}
	receipt, added, _, err := s.ingestFile(ctx, run, parentID, name, blobHash, size, mimeType,
		originalPath, originalMtime, ingestFileOptions{directoryPlan: plan, origin: &origin}, physical...)
	return receipt.Node, added, err
}

// ReplaceContentWithOrigin is ReplaceContent plus an origin fact bound to the
// new version. Both commit in one transaction under the same revision check.
func (s *Store) ReplaceContentWithOrigin(
	ctx context.Context, nodeID, ifRev int64, blobHash string, size int64, mimeType string,
	origin CallerProvenance, physical ...BlobPhysical,
) (Node, ContentVersion, error) {
	if size < 0 {
		return Node{}, ContentVersion{}, errors.New("content size must not be negative")
	}
	if err := validateUTF8Field("content MIME type", mimeType); err != nil {
		return Node{}, ContentVersion{}, err
	}
	if err := ValidateCallerProvenance(origin); err != nil {
		return Node{}, ContentVersion{}, err
	}
	var node Node
	var version ContentVersion
	err := s.withStorageTx(ctx, func(tx *sql.Tx) error {
		prior, err := nodeByIDTx(ctx, tx, nodeID)
		if err != nil {
			return err
		}
		node, version, err = s.replaceContentTx(ctx, tx, prior, ifRev, blobHash, size, mimeType, physical...)
		if err != nil {
			return err
		}
		node, err = s.attachOriginTx(ctx, tx, node, origin)
		return err
	})
	if err != nil {
		return Node{}, ContentVersion{}, err
	}
	return node, version, nil
}
