package processing

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"go.kenn.io/docbank/document"
	"go.kenn.io/docbank/document/media/mediatest"
	"go.kenn.io/docbank/internal/store"
)

// failingReader fails every render of one source with a temporary error and
// reads the rest normally.
type failingReader struct {
	*workerProvider

	failSource string
	attempts   atomic.Int64
}

func (reader *failingReader) Render(ctx context.Context, upload document.AuthorizedUpload, authorization document.RenditionAuthorization) (document.RenditionResult, error) {
	if authorization.SourceSHA256 == reader.failSource {
		reader.attempts.Add(1)
		return document.RenditionResult{}, transientReaderError()
	}
	return reader.workerProvider.Render(ctx, upload, authorization)
}

func syntheticPDF(i int) []byte {
	return append(mediatest.PDF(), fmt.Appendf(nil, "\n%% synthetic document %d", i)...)
}

// A reader that keeps failing temporarily on one document must not hold the lane
// from the documents behind it, and the stuck document stays queued for retry.
func TestLocalTextTransientReaderDoesNotBlockNextDocument(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		renderer := &failingReader{workerProvider: newWorkerProvider(t)}
		renderer.textForSource = true
		fixture, setup := newLocalTextBackfillFixture(t, renderer)
		stuck := storeFile(t, fixture.catalog, fixture.blobs, "stuck.pdf", syntheticPDF(1), "application/pdf")
		next := storeFile(t, fixture.catalog, fixture.blobs, "next.pdf", syntheticPDF(2), "application/pdf")
		// The lane walks versions in ID order, and IDs are random: the stuck one goes first.
		if next.CurrentVersionID < stuck.CurrentVersionID {
			stuck, next = next, stuck
		}
		stuckVersion := mustVersion(t, fixture.catalog, stuck.CurrentVersionID)
		renderer.failSource = stuckVersion.BlobHash
		var logs bytes.Buffer
		setup.Service.logger = slog.New(slog.NewTextHandler(&logs, nil))

		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- setup.Backfill(ctx, nil) }()
		defer func() { cancel(); require.ErrorIs(t, <-done, context.Canceled) }()
		profile := setup.Service.profiles["pdf"]
		jobsFor := func(version string) []store.EmbeddingJobStatus {
			jobs, err := fixture.catalog.EmbeddingJobsForVersionProfile(ctx, version, profile.record.Fingerprint)
			require.NoError(t, err)
			return jobs
		}
		for range 600 {
			synctest.Wait()
			if jobs := jobsFor(next.CurrentVersionID); len(jobs) == 1 && jobs[0].State == "completed" {
				break
			}
			time.Sleep(time.Second)
		}
		require.Len(t, jobsFor(next.CurrentVersionID), 1)
		require.Equal(t, "completed", jobsFor(next.CurrentVersionID)[0].State, "the document behind the stuck one must finish")
		require.Empty(t, jobsFor(stuck.CurrentVersionID))

		// The stuck document is visible and retryable: still a target, with a queued job and a logged cause.
		targets, err := setup.targets(ctx, "", 50)
		require.NoError(t, err)
		require.Equal(t, []string{stuck.CurrentVersionID}, versionIDs(targets))
		require.Contains(t, logs.String(), "rendition job will retry")
		require.Contains(t, logs.String(), "provider")

		// Once the reader recovers, the next pass publishes it.
		renderer.failSource = ""
		for range 600 {
			synctest.Wait()
			if jobs := jobsFor(stuck.CurrentVersionID); len(jobs) == 1 && jobs[0].State == "completed" {
				break
			}
			time.Sleep(time.Second)
		}
		require.Len(t, jobsFor(stuck.CurrentVersionID), 1)
		require.Equal(t, "completed", jobsFor(stuck.CurrentVersionID)[0].State)
	})
}

func versionIDs(items []store.DocumentSummary) []string {
	ids := make([]string, len(items))
	for i, item := range items {
		ids[i] = item.ContentVersionID
	}
	return ids
}

// Documents requested at once share vector index builds, and search finds every
// one of them when the requests finish.
func TestRequestedDocumentsShareVectorIndexBuilds(t *testing.T) {
	t.Parallel()
	const documents = 12
	renderer := newWorkerProvider(t)
	renderer.textForSource = true
	fixture, setup := newLocalTextBackfillFixture(t, renderer)
	service := setup.Service
	var builds atomic.Int64
	service.vectorBuild = func(ctx context.Context, space string) error {
		builds.Add(1)
		return service.buildVectorSpace(ctx, space)
	}
	var wg sync.WaitGroup
	errs := make(chan error, documents)
	var requested []string
	for i := range documents {
		node := storeFile(t, fixture.catalog, fixture.blobs, fmt.Sprintf("requested-%02d.pdf", i), syntheticPDF(i), "application/pdf")
		requested = append(requested, node.CurrentVersionID)
		selector := Selector{Profile: "pdf", NodeID: node.ID, ContentVersionID: node.CurrentVersionID}
		plan := mustPlan(t, service, selector)
		wg.Go(func() {
			_, err := service.Start(t.Context(), StartRequest{Selector: selector, PlanFingerprint: plan.Fingerprint})
			errs <- err
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	t.Logf("%d requested documents shared %d index builds", documents, builds.Load())
	require.Positive(t, builds.Load())
	require.Less(t, builds.Load(), int64(documents), "requests that overlap must share builds")
	report := mustSearch(t, service, SearchRequest{Profile: "pdf", Query: "synthetic", Mode: "semantic", Limit: documents, AllLive: &store.SearchOptions{}})
	found := map[string]bool{}
	for _, result := range report.Results {
		found[result.Document.ContentVersionID] = true
	}
	require.Len(t, found, documents, "search finds every requested document")
	for _, id := range requested {
		require.True(t, found[id], id)
	}
}

// A request waits for a build that began after it asked, so it never returns
// before its own embeddings are in the index.
func TestVectorIndexSyncCoversEveryRequest(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		service := &Service{}
		var running, builds atomic.Int64
		release := make(chan struct{})
		service.vectorBuild = func(context.Context, string) error {
			builds.Add(1)
			require.EqualValues(t, 1, running.Add(1), "builds of one space never overlap")
			<-release
			running.Add(-1)
			return nil
		}
		var wg sync.WaitGroup
		wg.Go(func() { require.NoError(t, service.rebuildVectorSpaces(t.Context(), []string{"space"})) })
		synctest.Wait()
		// These arrive while the first build runs, so one later build serves all three.
		for range 3 {
			wg.Go(func() { require.NoError(t, service.rebuildVectorSpaces(t.Context(), []string{"space"})) })
		}
		synctest.Wait()
		close(release)
		wg.Wait()
		require.EqualValues(t, 2, builds.Load())
	})
}

// A build that lost its claim and could not release it is a lost race, not a
// failure of the documents whose embeddings it would have indexed.
func TestLostVectorIndexBuildRace(t *testing.T) {
	t.Parallel()
	cleanup := context.DeadlineExceeded
	for _, race := range []error{store.ErrVectorIndexBuildFenced, store.ErrVectorIndexBuildInProgress, store.ErrVectorIndexSourceStale} {
		require.True(t, lostBuildRace(race))
		require.True(t, lostBuildRace(&abandonFailedError{cause: race, cleanup: cleanup}))
	}
	require.False(t, lostBuildRace(&abandonFailedError{cause: errors.New("payload unreadable"), cleanup: cleanup}))
	require.ErrorIs(t, &abandonFailedError{cause: store.ErrVectorIndexBuildFenced, cleanup: cleanup}, context.DeadlineExceeded)
}

func transientReaderError() error {
	err, _ := document.NewRenditionProviderError(document.RenditionErrorTransient, 0, errors.New("synthetic reader fault"))
	return err
}
