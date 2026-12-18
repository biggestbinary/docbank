package canonical

import (
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
)

// ValidateUUIDv4 checks canonical lowercase version-4 identities.
func ValidateUUIDv4(value string) error {
	if len(value) != 36 || value[8] != '-' || value[13] != '-' ||
		value[18] != '-' || value[23] != '-' {
		return errors.New("must be a canonical UUIDv4")
	}
	compact := value[0:8] + value[9:13] + value[14:18] + value[19:23] + value[24:36]
	var raw [16]byte
	decoded, err := hex.Decode(raw[:], []byte(compact))
	if err != nil || decoded != len(raw) || hex.EncodeToString(raw[:]) != compact {
		return errors.New("must be a canonical lowercase UUIDv4")
	}
	if raw[6]>>4 != 4 || raw[8]>>6 != 2 {
		return errors.New("must be a version-4 UUID with an RFC 4122 variant")
	}
	return nil
}

// IDSetError names the first ID that stops a set from being unique canonical
// UUIDv4 values: a malformed one, or one that repeats an earlier ID.
type IDSetError struct {
	ID        string
	Duplicate bool
}

func (e *IDSetError) Error() string {
	if e.Duplicate {
		return fmt.Sprintf("%q is duplicated", e.ID)
	}
	return fmt.Sprintf("%q must be a canonical UUIDv4", e.ID)
}

// CheckUUIDv4Set walks ids in the order given and returns an *IDSetError for
// the first ID that is malformed or repeats an earlier one.
func CheckUUIDv4Set(ids []string) error {
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if ValidateUUIDv4(id) != nil {
			return &IDSetError{ID: id}
		}
		if _, repeated := seen[id]; repeated {
			return &IDSetError{ID: id, Duplicate: true}
		}
		seen[id] = struct{}{}
	}
	return nil
}

// SortedUUIDv4Set returns a sorted copy of ids and leaves ids untouched. It
// reports the first fault in sorted order, as CheckUUIDv4Set does.
func SortedUUIDv4Set(ids []string) ([]string, error) {
	sorted := slices.Clone(ids)
	slices.Sort(sorted)
	if err := CheckUUIDv4Set(sorted); err != nil {
		return nil, err
	}
	return sorted, nil
}

// IsDuplicateID reports whether err names a repeated ID rather than a
// malformed one.
func IsDuplicateID(err error) bool {
	var idErr *IDSetError
	return errors.As(err, &idErr) && idErr.Duplicate
}
