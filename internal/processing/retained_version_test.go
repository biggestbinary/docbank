package processing

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.kenn.io/docbank/document/media/mediatest"
)

func TestProcessingStartsOnRetainedVersion(t *testing.T) {
	t.Parallel()
	checkProcessingStartsOnRetainedVersion(t, newPublicationFixture)
}

// checkProcessingStartsOnRetainedVersion proves that a plan for a retained,
// non-current version of a live file starts. It produces that version's
// rendition and, because semantic retrieval reads current versions only, no
// embedding job. The current version still plans an embedding stage.
func checkProcessingStartsOnRetainedVersion(t *testing.T, makeFixture publicationFixtureFactory) {
	t.Helper()
	fixture, setup := newLocalTextBackfillFixtureOn(t, makeFixture, newWorkerProvider(t))
	service, ctx := setup.Service, t.Context()
	unrelated, err := fixture.catalog.ContentVersionByID(ctx, fixture.versionID)
	require.NoError(t, err)
	_, _, err = fixture.catalog.Trash(ctx, unrelated.NodeID, -1) // keep the helper's unprocessed file out of the vault
	require.NoError(t, err)
	write := func(data []byte) (string, int64) {
		written, writeErr := fixture.blobs.WriteDetailedContext(ctx, bytes.NewReader(data))
		require.NoError(t, writeErr)
		return written.Hash, written.Size
	}
	hash, size := write(mediatest.PDF())
	receipt, err := fixture.blobs.WriteDetailedContext(ctx, bytes.NewReader(mediatest.PDF()))
	require.NoError(t, err)
	node, err := fixture.catalog.CreateFile(ctx, fixture.catalog.RootID(), "retained.pdf", hash, size, "application/pdf", processingBlobPhysical(t, receipt))
	require.NoError(t, err)
	v1 := node.CurrentVersionID
	second := mediatest.PDFTextPages([]string{"synthetic replacement"}, false)
	hash2, size2 := write(second)
	receipt2, err := fixture.blobs.WriteDetailedContext(ctx, bytes.NewReader(second))
	require.NoError(t, err)
	node, v2, err := fixture.catalog.ReplaceContent(ctx, node.ID, node.Revision, hash2, size2, "application/pdf", processingBlobPhysical(t, receipt2))
	require.NoError(t, err)
	require.NotEqual(t, v1, v2.ID)

	// The fixture grants the whole profile; start from no consent so the
	// start below is the only grant.
	_, err = service.RevokeConsent(ctx)
	require.NoError(t, err)
	selector := Selector{Profile: "pdf", NodeID: node.ID, ContentVersionID: v1}
	plan, err := service.Plan(ctx, selector)
	require.NoError(t, err)
	for _, hop := range plan.Flow {
		assert.NotEqual(t, "embedding", hop.Capability, "a retained version has no embedding stage")
	}
	assert.Zero(t, plan.Estimate.VectorSpaces)
	job, err := service.Start(ctx, StartRequest{Selector: selector, PlanFingerprint: plan.Fingerprint, Consent: true})
	require.NoError(t, err)
	assert.Empty(t, job.EmbeddingJobIDs, "no embedding job for a retained version")
	assert.NotEmpty(t, job.AttachmentID)
	// Approving the embedding-free plan must not authorize the profile's
	// embedding stages for the rest of the vault.
	for _, request := range service.profileConsentRequests(service.profiles["pdf"]) {
		if request.DisclosureFingerprint == service.profiles["pdf"].record.RenditionDisclosureFingerprint {
			continue
		}
		_, authErr := fixture.catalog.AuthorizeProviderOperation(ctx, request)
		require.Error(t, authErr, "retained-version consent covers no embedding stage")
	}
	afterStart, err := service.Plan(ctx, selector)
	require.NoError(t, err)
	assert.False(t, afterStart.ConsentRequired, "the approved retained-version plan reports active consent")
	status, err := service.Status(ctx, job.ID)
	require.NoError(t, err)
	assert.Equal(t, "completed", status.State)
	rendition, err := fixture.catalog.ActiveRendition(ctx, v1, plan.ProfileFingerprint)
	require.NoError(t, err)
	assert.Equal(t, v1, rendition.Attachment.ContentVersionID)

	current := Selector{Profile: "pdf", NodeID: node.ID, ContentVersionID: v2.ID}
	currentPlan, err := service.Plan(ctx, current)
	require.NoError(t, err)
	embedding := 0
	for _, hop := range currentPlan.Flow {
		if hop.Capability == "embedding" {
			embedding++
		}
	}
	assert.Positive(t, embedding, "the current version still plans its embedding stage")
}
