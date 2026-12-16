package store

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// retainedVersionFixture is a live file whose first version has a published
// rendition and a newer second version that has none, the "reviewed v1, then
// unreviewed v2" shape.
type retainedVersionFixture struct {
	s          *Store
	node       Node // the node as of v1
	profile    ProcessingProfileRecord
	attachment RenditionAttachmentRecord
	generation string
	v1, v2     string
	v1Revision int64
	path       string
}

func newRetainedVersionFixture(t *testing.T, open func(*testing.T) *Store) retainedVersionFixture {
	t.Helper()
	s := open(t)
	versions := seedRenditionCatalogVersions(t, s)
	profile := catalogProcessingProfile(t, false)
	build := lexicalSearchBuild(s, profile, catalogBuildID, "mercury synthetic reviewed text")
	require.NoError(t, s.StageRenditionBuild(t.Context(), build))
	attachment := RenditionAttachmentRecord{ID: catalogAttachmentFirst, VaultID: s.VaultID(),
		ContentVersionID: versions[0], BuildID: build.ID, Profile: profile, AttachedAt: embeddingCatalogTime}
	generation := fakeHash("c8")
	require.NoError(t, publishRenditionForTest(t, s, attachment, embeddingCatalogTime, generation))
	node, err := s.NodeByPath(t.Context(), "/synthetic-source-a.pdf")
	require.NoError(t, err)
	_, v2, err := s.ReplaceContent(t.Context(), node.ID, node.Revision, fakeHash("77"), 9, "application/pdf")
	require.NoError(t, err)
	return retainedVersionFixture{s: s, node: node, profile: profile, attachment: attachment,
		generation: generation, v1: versions[0], v2: v2.ID, v1Revision: node.Revision, path: "/synthetic-source-a.pdf"}
}

func checkRetainedVersionFences(t *testing.T, open func(*testing.T) *Store) {
	t.Helper()
	f := newRetainedVersionFixture(t, open)
	s, ctx := f.s, t.Context()
	fence := SearchOptions{ContentVersionIDs: []string{f.v1}}

	t.Run("fence resolution", func(t *testing.T) {
		resolved, err := s.ResolveProcessingSourceFence(ctx, ProcessingSourceFenceRequest{ContentVersionIDs: []string{f.v1}})
		require.NoError(t, err)
		assert.Equal(t, []string{f.v1}, resolved.ContentVersionIDs)
		_, err = s.ResolveProcessingSourceFence(ctx, ProcessingSourceFenceRequest{ContentVersionIDs: []string{f.v1, f.v2}})
		require.ErrorIs(t, err, ErrInvalidProcessingSourceFence, "one node twice breaks one-result-per-node fusion")
		_, _, err = s.SearchExplainedLexicalCandidates(ctx, "mercury", 10,
			SearchOptions{ContentVersionIDs: []string{f.v1, f.v2}}, true)
		require.ErrorIs(t, err, ErrInvalidProcessingSourceFence)
	})
	t.Run("lexical candidates", func(t *testing.T) {
		hits, truncated, err := s.SearchExplainedLexicalCandidates(ctx, "mercury", 10, fence, true)
		require.NoError(t, err)
		require.False(t, truncated)
		require.Len(t, hits, 1)
		assert.Equal(t, f.v1, hits[0].Node.CurrentVersionID, "the hit names the fenced version")
		assert.Equal(t, catalogSourceHash, hits[0].Node.BlobHash)
		assert.Equal(t, "rendition_segment", hits[0].EvidenceKind)
		page, _, err := s.SearchPageWithOptions(ctx, "mercury", 10, fence)
		require.NoError(t, err)
		require.Len(t, page, 1)
		assert.Equal(t, f.node.ID, page[0].Node.ID)
	})
	t.Run("filter-only page", func(t *testing.T) {
		anchored := SearchOptions{ContentVersionIDs: []string{f.v1}, ModifiedSince: "2000-01-01T00:00:00Z"}
		page, _, err := s.SearchPageWithOptions(ctx, "", 10, anchored)
		require.NoError(t, err)
		require.Len(t, page, 1)
		assert.Equal(t, f.v1, page[0].Node.CurrentVersionID, "the row names the fenced version")
		anchored.ContentVersionIDs = nil
		page, _, err = s.SearchPageWithOptions(ctx, "", 10, anchored)
		require.NoError(t, err)
		var heads []string
		for _, hit := range page {
			if hit.Node.ID == f.node.ID {
				heads = append(heads, hit.Node.CurrentVersionID)
			}
		}
		assert.Equal(t, []string{f.v2}, heads, "unfenced stays on the head")
	})
	t.Run("unfenced search stays on the current version", func(t *testing.T) {
		hits, _, err := s.SearchExplainedLexicalCandidates(ctx, "mercury", 10, SearchOptions{}, true)
		require.NoError(t, err)
		assert.Empty(t, hits, "v1 text must not leak into all-live search")
		page, _, err := s.SearchPageWithOptions(ctx, "mercury", 10, SearchOptions{})
		require.NoError(t, err)
		assert.Empty(t, page)
	})
	t.Run("candidate revalidation", func(t *testing.T) {
		candidates := []SearchCandidateIdentity{{NodeID: f.node.ID, ContentVersionID: f.v1,
			Evidence: []SearchEvidenceIdentity{{NodeID: f.node.ID, ContentVersionID: f.v1, Kind: "rendition_segment",
				BuildID: catalogBuildID, SegmentID: "lexical_segment_" + fakeHash("41")}}}}
		kept, err := s.RevalidateSearchCandidates(ctx, candidates, fence, "", "")
		require.NoError(t, err)
		assert.Len(t, kept.Candidates, 1)
		dropped, err := s.RevalidateSearchCandidates(ctx, candidates, SearchOptions{}, "", "")
		require.NoError(t, err)
		assert.Empty(t, dropped.Candidates, "an unfenced check keeps only the current version")
	})
	t.Run("processing coverage", func(t *testing.T) {
		coverage, err := s.ProcessingCoverage(ctx, ProcessingCoverageScope{
			ContentVersionIDs: []string{f.v1}, ProcessingProfileFingerprint: f.profile.Fingerprint})
		require.NoError(t, err)
		assert.Equal(t, ProcessingClassCoverage{Name: "rendition", State: "complete", Total: 1, Complete: 1}, coverage.Renditions)
	})
	t.Run("as-of validity scope", func(t *testing.T) {
		got, err := s.SearchResultValidity(ctx, fence, []int64{f.node.ID})
		require.NoError(t, err)
		assert.Contains(t, got, f.node.ID)
		got, err = s.SearchResultValidity(ctx, SearchOptions{ContentVersionIDs: []string{f.v2}}, []int64{f.node.ID})
		require.NoError(t, err)
		assert.Contains(t, got, f.node.ID)
	})
	t.Run("rendition window authority", func(t *testing.T) {
		node, view, err := s.CurrentRenditionByAttachment(ctx, f.node.ID, f.v1, catalogSourceHash, f.attachment.ID)
		require.NoError(t, err)
		assert.Equal(t, f.attachment.ID, view.Attachment.ID)
		assert.Equal(t, catalogSourceHash, node.BlobHash, "content fields describe the requested version")
		_, _, err = s.CurrentRenditionByAttachment(ctx, f.node.ID, f.v1, fakeHash("77"), f.attachment.ID)
		require.ErrorIs(t, err, ErrNotFound, "the hash must match the retained version")
		_, _, err = s.CurrentRenditionByAttachment(ctx, f.node.ID, f.v2, "", f.attachment.ID)
		require.ErrorIs(t, err, ErrNotFound, "another version does not own the attachment")
	})
	t.Run("rendition text", func(t *testing.T) {
		binding := RenditionTextBinding{NodeID: f.node.ID, NodeRevision: f.v1Revision, ContentVersionID: f.v1,
			SourceSHA256: catalogSourceHash, SourceSize: 20, ProfileFingerprint: f.profile.Fingerprint,
			GenerationID: f.generation, AttachmentID: f.attachment.ID, BuildID: catalogBuildID}
		view, err := s.ResolveRenditionText(ctx, binding)
		require.NoError(t, err, "a newer node revision must not strand the retained version")
		assert.Equal(t, f.v1, view.Version.ID)
		stale := binding
		stale.SourceSHA256 = fakeHash("77")
		_, err = s.ResolveRenditionText(ctx, stale)
		require.ErrorIs(t, err, ErrRenditionTextStale)
		stale = binding
		stale.NodeRevision = 0
		_, err = s.ResolveRenditionText(ctx, stale)
		require.ErrorIs(t, err, ErrRenditionTextStale, "a revision before the version existed is not a read of it")
	})
	t.Run("document summaries", func(t *testing.T) {
		items, err := s.ResolveDocumentSummaries(ctx, []DocumentCatalogIdentity{{
			NodeID: f.node.ID, ContentVersionID: f.v1, Path: f.path}})
		require.NoError(t, err)
		require.Len(t, items, 1)
		assert.Equal(t, f.v1, items[0].ContentVersionID)
		require.Len(t, items[0].ActiveRenditions, 1)
		assert.Equal(t, f.attachment.ID, items[0].ActiveRenditions[0].AttachmentID)
		_, err = s.ResolveDocumentSummaries(ctx, []DocumentCatalogIdentity{{
			NodeID: f.node.ID, ContentVersionID: f.v1, Path: "/moved.pdf"}})
		require.ErrorIs(t, err, ErrProcessingSourceFenceStaleVersion)
	})
	t.Run("rendition job on a retained version", func(t *testing.T) {
		// Plan and start agree: a retained version of a live file can be queued
		// and authorized, so reviewed text is processable after a replacement.
		request := renditionJobTestRequest(f.v1, f.profile)
		grantRenditionJobConsent(t, s, request)
		_, _, err := s.EnqueueRenditionJob(ctx, request)
		require.ErrorIs(t, err, ErrRenditionJobStaleAuthority, "a superseded source needs an explicit retained-version request")
		request.AllowRetainedVersion = true
		job, waiter, err := s.EnqueueRenditionJob(ctx, request)
		require.NoError(t, err)
		assert.Equal(t, f.v1, waiter.ContentVersionID)
		now := time.Now().UTC().Add(time.Second)
		claim, err := s.ClaimRenditionJob(ctx, job.ID, "retained-version-test", now, time.Minute)
		require.NoError(t, err)
		_, err = s.RenditionJobWorkByClaim(ctx, claim, now)
		require.NoError(t, err, "waiter authority holds for a retained version")
	})
	t.Run("trash ends every read", func(t *testing.T) {
		current, err := s.NodeByID(ctx, f.node.ID)
		require.NoError(t, err)
		_, _, err = s.Trash(ctx, current.ID, current.Revision)
		require.NoError(t, err)
		_, err = s.ResolveProcessingSourceFence(ctx, ProcessingSourceFenceRequest{ContentVersionIDs: []string{f.v1}})
		require.ErrorIs(t, err, ErrProcessingSourceFenceStaleVersion)
		hits, _, err := s.SearchExplainedLexicalCandidates(ctx, "mercury", 10, fence, true)
		require.NoError(t, err)
		assert.Empty(t, hits)
		_, _, err = s.CurrentRenditionByAttachment(ctx, f.node.ID, f.v1, catalogSourceHash, f.attachment.ID)
		require.ErrorIs(t, err, ErrNotFound)
	})
}
