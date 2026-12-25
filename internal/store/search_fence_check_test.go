package store

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// A fence that names two versions of one file is refused every time, and one
// that names each file once keeps working, the second time from memory.
func TestRepeatedSearchFenceStaysRefused(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := t.Context()
	first := mustFile(t, s, s.RootID(), "first.txt", fakeHash("a1"), 4, "text/plain")
	other := mustFile(t, s, s.RootID(), "other.txt", fakeHash("b2"), 4, "text/plain")
	_, second, err := s.ReplaceContent(ctx, first.ID, first.Revision, fakeHash("a2"), 4, "text/plain")
	require.NoError(t, err)

	twice := SearchOptions{ContentVersionIDs: []string{first.CurrentVersionID, second.ID}}
	once := SearchOptions{ContentVersionIDs: []string{first.CurrentVersionID, other.CurrentVersionID}}
	for range 2 {
		_, err := s.NormalizeSearchOptions(ctx, twice)
		require.ErrorIs(t, err, ErrInvalidProcessingSourceFence)
		_, err = s.NormalizeSearchOptions(ctx, once)
		require.NoError(t, err)
	}
}
