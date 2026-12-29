package evercore

import (
	"errors"
	"fmt"
)

// ErrConcurrencyConflict indicates another writer used the same stream sequence.
var ErrConcurrencyConflict = errors.New("event sequence conflict")

func sequenceConflict(e StorageEngineEvent) error {
	return fmt.Errorf("%w: aggregate %d sequence %d", ErrConcurrencyConflict, e.AggregateID, e.Sequence)
}
