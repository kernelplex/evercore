package evercoreenginetests

import (
	"errors"
	"testing"

	evercore "github.com/kernelplex/evercore/base"
)

type ledgerState struct{ Balance int }
type ledger struct {
	evercore.StateAggregate[ledgerState]
}
type balanceChanged struct{ Balance int }

// Exercise the same transaction boundaries through every storage implementation.
func (s *StorageEngineTestSuite) reliability(t *testing.T) {
	ctx := t.Context()
	r := evercore.NewRegistry()
	evercore.RegisterAggregate[ledger](r)
	evercore.RegisterStateEventAs[balanceChanged](r, "ledger.balance.v1")
	store := evercore.NewEventStore(s.iut)
	store.SetRegistry(r)
	store.SetSnapshotPolicy(evercore.SnapshotPolicy{Frequency: 2, Version: 1})
	id, err := store.InContext(ctx, func(tx evercore.EventStoreContext) (int64, error) {
		a, err := evercore.CreateWithKey[ledger](tx, "ledger-main")
		if err != nil {
			return 0, err
		}
		return a.GetId(), tx.Apply(a, balanceChanged{1})
	})
	if err != nil {
		t.Fatal(err)
	}

	// Abort after writes reach the engine, including key metadata and a snapshot.
	func() {
		tx, err := s.iut.GetTransactionInfo()
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		typ, err := s.iut.GetAggregateTypeId(tx, ctx, "ledgerState")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.iut.NewAggregateWithKey(tx, ctx, typ, "ledger-aborted"); err != nil {
			t.Fatal(err)
		}
		if err := s.iut.ChangeAggregateNaturalKey(tx, ctx, id, "ledger-renamed"); err != nil {
			t.Fatal(err)
		}
		ev := evercore.SerializedEvent{AggregateId: id, Sequence: 2, EventType: "ledger.balance.v1", State: `{"Balance":99}`}
		snap := evercore.Snapshot{AggregateId: id, Sequence: 2, State: ev.State}
		if err := store.SaveState(ctx, tx, evercore.EventSlice{ev}, evercore.SnapshotSlice{snap}); err != nil {
			t.Fatal(err)
		}
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
	}()
	if err := store.WithReadonlyContext(ctx, func(tx evercore.EventStoreReadonlyContext) error {
		for _, key := range []string{"ledger-renamed", "ledger-aborted"} {
			if _, err := evercore.LoadByKey[ledger](tx, key); err == nil {
				t.Fatalf("rollback leaked key %s", key)
			}
		}
		state, err := tx.LoadAggregateStateByKey("ledgerState", "ledger-main")
		if err != nil {
			return err
		}
		if state.Snapshot != nil || len(state.Events) != 1 || state.Events[0].EventID == 0 {
			t.Fatalf("rollback or replay IDs: %+v", state)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	load := func() *ledger {
		a, err := store.InReadonlyContext(ctx, func(tx evercore.EventStoreReadonlyContext) (*ledger, error) { return evercore.Load[ledger](tx, id) })
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	first, stale := load(), load()
	if err := store.WithContext(ctx, func(tx evercore.EventStoreContext) error {
		if err := tx.Apply(first, balanceChanged{2}); err != nil {
			return err
		}
		return tx.Apply(first, balanceChanged{3})
	}); err != nil {
		t.Fatal(err)
	}
	err = store.WithContext(ctx, func(tx evercore.EventStoreContext) error {
		if err := tx.ChangeAggregateNaturalKey(id, "ledger-loser"); err != nil {
			return err
		}
		return tx.Apply(stale, balanceChanged{42})
	})
	if !errors.Is(err, evercore.ErrConcurrencyConflict) {
		t.Fatalf("expected stale sequence conflict, got %v", err)
	}
	for _, version := range []uint64{1, 2} {
		store.SetSnapshotPolicy(evercore.SnapshotPolicy{Frequency: 2, Version: version})
		if err := store.WithReadonlyContext(ctx, func(tx evercore.EventStoreReadonlyContext) error {
			state, err := tx.LoadAggregateStateByKey("ledgerState", "ledger-main")
			if err != nil {
				return err
			}
			if version == 1 && (state.Snapshot == nil || state.Snapshot.Sequence != 2 || len(state.Events) != 1) {
				t.Fatalf("expected snapshot plus tail: %+v", state)
			}
			if version == 2 && (state.Snapshot != nil || len(state.Events) != 3) {
				t.Fatalf("expected full replay: %+v", state)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if a := load(); a.State.Balance != 3 || a.Sequence != 3 {
			t.Fatalf("bad replay: %+v", a)
		}
	}
}
