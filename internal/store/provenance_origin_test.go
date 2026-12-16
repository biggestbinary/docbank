package store

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"
)

func originFor(receipt, path string) CallerProvenance {
	return CallerProvenance{SourceKind: "synthetic.receipt/v1", SourceDescription: receipt, OriginalPath: path}
}

// checkOriginBoundToVersion proves an upload and its origin fact commit as one
// unit, that the fact names the exact version, and that a replacement keeps the
// older version's fact.
func checkOriginBoundToVersion(t *testing.T, s *Store) {
	t.Helper()
	ctx := t.Context()
	run, err := s.BeginIngest(ctx, "upload", "a.txt")
	require.NoError(t, err)
	node, added, err := s.IngestFileWithOrigin(ctx, run, s.RootID(), nil, "a.txt", fakeHash("a1"), 3,
		"text/plain", "a.txt", "", originFor("rcpt-1", "origin://alpha/1"))
	require.NoError(t, err)
	require.True(t, added)
	first := node.CurrentVersionID

	page, err := s.NodeProvenance(ctx, node.ID, 10, 0)
	require.NoError(t, err)
	var bound []ProvenanceFact
	for _, fact := range page.Items {
		if fact.SourceKind == "synthetic.receipt/v1" {
			bound = append(bound, fact)
		}
	}
	require.Len(t, bound, 1)
	require.Equal(t, first, bound[0].ContentVersionID)
	require.Equal(t, "rcpt-1", bound[0].SourceDescription)
	require.Equal(t, "origin://alpha/1", bound[0].OriginalPath)
	require.True(t, bound[0].Active)

	replaced, version, err := s.ReplaceContentWithOrigin(ctx, node.ID, UnconditionalRev, fakeHash("a2"), 4,
		"text/plain", originFor("rcpt-2", "origin://alpha/2"))
	require.NoError(t, err)
	require.Equal(t, version.ID, replaced.CurrentVersionID)

	page, err = s.NodeProvenance(ctx, node.ID, 10, 0)
	require.NoError(t, err)
	byReceipt := map[string]string{}
	for _, fact := range page.Items {
		if fact.SourceKind == "synthetic.receipt/v1" {
			byReceipt[fact.SourceDescription] = fact.ContentVersionID
		}
	}
	require.Equal(t, map[string]string{"rcpt-1": first, "rcpt-2": version.ID}, byReceipt)

	for receipt, want := range map[string]string{"rcpt-1": first, "rcpt-2": version.ID} {
		found, err := s.ProvenanceVersions(ctx, "synthetic.receipt/v1", receipt, 10, 0)
		require.NoError(t, err)
		require.Equal(t, 1, found.Total)
		require.Len(t, found.Items, 1)
		require.Equal(t, want, found.Items[0].ContentVersionID)
		require.Equal(t, node.ID, found.Items[0].NodeID)
		require.True(t, found.Items[0].Active)
	}
	require.Equal(t, fakeHash("a1"), mustVersionBlob(t, s, first))
	missing, err := s.ProvenanceVersions(ctx, "synthetic.receipt/v1", "rcpt-none", 10, 0)
	require.NoError(t, err)
	require.Zero(t, missing.Total)
	require.Empty(t, missing.Items)
}

func mustVersionBlob(t *testing.T, s *Store, versionID string) string {
	t.Helper()
	found, err := s.ProvenanceVersions(t.Context(), "synthetic.receipt/v1", "rcpt-1", 10, 0)
	require.NoError(t, err)
	for _, item := range found.Items {
		if item.ContentVersionID == versionID {
			return item.BlobHash
		}
	}
	require.FailNow(t, "version not found by lookup")
	return ""
}

// checkOriginIdenticalBytesTwoOrigins proves that the same bytes arriving from
// two origins keep one node and bind each receipt to the version, and that a
// retry of the same origin records nothing new.
func checkOriginIdenticalBytesTwoOrigins(t *testing.T, s *Store) {
	t.Helper()
	ctx := t.Context()
	put := func(receipt string) (Node, bool) {
		run, err := s.BeginIngest(ctx, "upload", "same.txt")
		require.NoError(t, err)
		node, added, err := s.IngestFileWithOrigin(ctx, run, s.RootID(), nil, "same.txt", fakeHash("b1"), 3,
			"text/plain", "same.txt", "", originFor(receipt, "origin://"+receipt))
		require.NoError(t, err)
		return node, added
	}
	first, added := put("rcpt-a")
	require.True(t, added)
	second, added := put("rcpt-b")
	require.False(t, added, "identical bytes converge on the existing node")
	require.Equal(t, first.ID, second.ID)
	require.Equal(t, first.CurrentVersionID, second.CurrentVersionID)
	retry, _ := put("rcpt-b")
	require.Equal(t, second.Revision, retry.Revision, "an identical retry writes nothing")

	for _, receipt := range []string{"rcpt-a", "rcpt-b"} {
		found, err := s.ProvenanceVersions(ctx, "synthetic.receipt/v1", receipt, 10, 0)
		require.NoError(t, err)
		require.Equal(t, 1, found.Total, receipt)
		require.Equal(t, first.CurrentVersionID, found.Items[0].ContentVersionID)
	}
}

// checkOriginSupersession proves a repeated fact still applies a requested
// correction and still rejects an unknown predecessor.
func checkOriginSupersession(t *testing.T, s *Store) {
	t.Helper()
	ctx := t.Context()
	put := func(origin CallerProvenance) (Node, error) {
		run, err := s.BeginIngest(ctx, "upload", "s.txt")
		require.NoError(t, err)
		node, _, err := s.IngestFileWithOrigin(ctx, run, s.RootID(), nil, "s.txt", fakeHash("d1"), 3,
			"text/plain", "s.txt", "", origin)
		return node, err
	}
	node, err := put(originFor("rcpt-a", "origin://a"))
	require.NoError(t, err)
	_, err = put(originFor("rcpt-b", "origin://b"))
	require.NoError(t, err)
	page, err := s.NodeProvenance(ctx, node.ID, 10, 0)
	require.NoError(t, err)
	var first string
	for _, fact := range page.Items {
		if fact.SourceDescription == "rcpt-a" {
			first = fact.Identity
		}
	}
	require.NotEmpty(t, first)

	unknown := fakeHash("ee")
	repeat := originFor("rcpt-b", "origin://b")
	repeat.Supersedes = &unknown
	_, err = put(repeat)
	require.ErrorIs(t, err, ErrProvenanceMismatch, "an unknown predecessor is rejected even on a repeated fact")

	repeat.Supersedes = &first
	_, err = put(repeat)
	require.NoError(t, err)
	_, err = put(repeat)
	require.NoError(t, err, "repeating the committed correction is idempotent")
	page, err = s.NodeProvenance(ctx, node.ID, 10, 0)
	require.NoError(t, err)
	active := map[string]bool{}
	for _, fact := range page.Items {
		if fact.SourceKind == "synthetic.receipt/v1" {
			active[fact.SourceDescription+fact.OriginalPath] = fact.Active
		}
	}
	require.False(t, active["rcpt-aorigin://a"], "the correction retires the first fact")
	require.True(t, active["rcpt-borigin://b"])

	// A superseding content replacement keeps the old receipt pointing at the
	// old version but marks it inactive; the new receipt is active.
	run, err := s.BeginIngest(ctx, "upload", "t.txt")
	require.NoError(t, err)
	other, _, err := s.IngestFileWithOrigin(ctx, run, s.RootID(), nil, "t.txt", fakeHash("d3"), 3,
		"text/plain", "t.txt", "", originFor("rcpt-d", "origin://d"))
	require.NoError(t, err)
	oldLookup, err := s.ProvenanceVersions(ctx, "synthetic.receipt/v1", "rcpt-d", 10, 0)
	require.NoError(t, err)
	require.Len(t, oldLookup.Items, 1)
	require.True(t, oldLookup.Items[0].Active)
	oldVersion := oldLookup.Items[0].ContentVersionID
	next := originFor("rcpt-e", "origin://e")
	next.Supersedes = &oldLookup.Items[0].ProvenanceIdentity
	replaced, version, err := s.ReplaceContentWithOrigin(ctx, other.ID, UnconditionalRev, fakeHash("d4"), 4,
		"text/plain", next)
	require.NoError(t, err)
	require.Equal(t, version.ID, replaced.CurrentVersionID)
	require.NotEqual(t, oldVersion, version.ID)
	oldLookup, err = s.ProvenanceVersions(ctx, "synthetic.receipt/v1", "rcpt-d", 10, 0)
	require.NoError(t, err)
	require.Len(t, oldLookup.Items, 1)
	require.Equal(t, oldVersion, oldLookup.Items[0].ContentVersionID)
	require.False(t, oldLookup.Items[0].Active, "the superseded receipt is inactive")
	newLookup, err := s.ProvenanceVersions(ctx, "synthetic.receipt/v1", "rcpt-e", 10, 0)
	require.NoError(t, err)
	require.Len(t, newLookup.Items, 1)
	require.Equal(t, version.ID, newLookup.Items[0].ContentVersionID)
	require.True(t, newLookup.Items[0].Active)
}

// checkOriginRejectionWritesNothing proves a refused fact leaves neither the
// node, the version, the fact nor the ingest behind.
func checkOriginRejectionWritesNothing(t *testing.T, s *Store) {
	t.Helper()
	ctx := t.Context()
	count := func() [4]int {
		var c [4]int
		require.NoError(t, s.db.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM nodes),
			(SELECT COUNT(*) FROM content_versions),(SELECT COUNT(*) FROM provenance),
			(SELECT COUNT(*) FROM ingests)`).Scan(&c[0], &c[1], &c[2], &c[3]))
		return c
	}
	before := count()
	unknown := fakeHash("ff")
	for name, origin := range map[string]CallerProvenance{
		"empty path":     originFor("rcpt-x", ""),
		"empty kind":     {SourceDescription: "rcpt-x", OriginalPath: "origin://x"},
		"bad supersedes": {SourceKind: "synthetic.receipt/v1", SourceDescription: "rcpt-x", OriginalPath: "origin://x", Supersedes: &unknown},
	} {
		run, err := s.BeginIngest(ctx, "upload", "r.txt")
		require.NoError(t, err)
		_, _, err = s.IngestFileWithOrigin(ctx, run, s.RootID(), nil, "r.txt", fakeHash("c1"), 3,
			"text/plain", "r.txt", "", origin)
		require.Error(t, err, name)
		require.Equal(t, before, count(), name)
	}
	node, err := s.CreateFile(ctx, s.RootID(), "r.txt", fakeHash("c1"), 3, "text/plain")
	require.NoError(t, err)
	before = count()
	_, _, err = s.ReplaceContentWithOrigin(ctx, node.ID, node.Revision, fakeHash("c2"), 4, "text/plain",
		originFor("rcpt-x", ""))
	require.Error(t, err)
	require.Equal(t, before, count())
	_, _, err = s.ReplaceContentWithOrigin(ctx, node.ID, node.Revision+5, fakeHash("c2"), 4, "text/plain",
		originFor("rcpt-x", "origin://x"))
	require.ErrorIs(t, err, ErrStaleRevision)
	require.Equal(t, before, count())
}

func TestOriginBoundToVersionSQLite(t *testing.T) {
	t.Parallel()
	checkOriginBoundToVersion(t, newTestStore(t))
}
func TestOriginIdenticalBytesSQLite(t *testing.T) {
	t.Parallel()
	checkOriginIdenticalBytesTwoOrigins(t, newTestStore(t))
}
func TestOriginRejectionWritesNothingSQLite(t *testing.T) {
	t.Parallel()
	checkOriginRejectionWritesNothing(t, newTestStore(t))
}

// checkOriginAudited proves a fact and its binding validate as audit evidence
// and survive an export and import of the signed history.
func checkOriginAudited(t *testing.T, s, restored *Store) {
	t.Helper()
	ctx := t.Context()
	plan, err := s.PreviewInitialAudit(ctx, s.RootID(), "cli", nil)
	require.NoError(t, err)
	_, err = s.EnableInitialAudit(ctx, plan)
	require.NoError(t, err)
	checkOriginBoundToVersion(t, s)
	require.NoError(t, s.ValidateMetadata(ctx))
	if restored == nil {
		return // PostgreSQL restore needs the schema owner; replay above covers the history.
	}
	var exported bytes.Buffer
	require.NoError(t, s.ExportMetadata(ctx, &exported))
	require.NoError(t, restored.ImportMetadata(ctx, bytes.NewReader(exported.Bytes())))
	var again bytes.Buffer
	require.NoError(t, restored.ExportMetadata(ctx, &again))
	require.Equal(t, exported.Bytes(), again.Bytes())
}

func TestOriginAuditedReplaySQLite(t *testing.T) {
	t.Parallel()
	checkOriginAudited(t, newTestStore(t), newTestStore(t))
}
