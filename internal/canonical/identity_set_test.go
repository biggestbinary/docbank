package canonical

import (
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	setLow  = "00000000-0000-4000-8000-000000000001"
	setHigh = "ffffffff-ffff-4fff-bfff-ffffffffffff"
)

func TestSortedUUIDv4SetLeavesInputAlone(t *testing.T) {
	input := []string{setHigh, setLow}
	sorted, err := SortedUUIDv4Set(input)
	require.NoError(t, err)
	require.Equal(t, []string{setLow, setHigh}, sorted)
	require.Equal(t, []string{setHigh, setLow}, input)
}

func TestUUIDv4SetRejectsMalformedAndRepeatedIDs(t *testing.T) {
	for _, bad := range []string{"not-an-id", "00000000-0000-1000-8000-000000000001", "FFFFFFFF-FFFF-4FFF-BFFF-FFFFFFFFFFFF", ""} {
		var idErr *IDSetError
		require.ErrorAs(t, CheckUUIDv4Set([]string{setLow, bad}), &idErr, bad)
		require.Equal(t, bad, idErr.ID)
		require.False(t, idErr.Duplicate)
	}
	err := CheckUUIDv4Set([]string{setLow, setHigh, setLow})
	require.True(t, IsDuplicateID(err))
	require.NoError(t, CheckUUIDv4Set(nil))
}

// The first fault depends on the walk order, so callers keep their own.
func TestUUIDv4SetReportsTheFirstFaultInWalkOrder(t *testing.T) {
	mixed := []string{"not-an-id", setLow, setLow}
	require.False(t, IsDuplicateID(CheckUUIDv4Set(mixed)), "given order meets the malformed ID first")
	_, err := SortedUUIDv4Set(mixed)
	require.True(t, IsDuplicateID(err), "sorted order meets the repeat first")
}
