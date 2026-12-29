package evercore_test

import (
	"testing"

	evercore "github.com/kernelplex/evercore/base"
)

type accountState struct {
	Name   string
	Active bool
}
type account struct {
	evercore.StateAggregate[accountState]
}

func (*account) GetSnapshotFrequency() int64 { return 2 }

type named struct{ Name string }
type activated struct{ Active bool }

func TestAggregateHelpers(t *testing.T) {
	engine := evercore.NewMemoryStorageEngine()
	store := evercore.NewEventStore(engine)
	r := evercore.NewRegistry()
	evercore.RegisterStateEvent[named](r)
	evercore.RegisterStateEvent[activated](r)
	store.SetRegistry(r)

	id, err := store.InContext(t.Context(), func(tx evercore.EventStoreContext) (int64, error) {
		a, err := evercore.CreateWithKey[account](tx, "alice")
		if err != nil {
			return 0, err
		}
		for _, event := range []any{
			named{"Alice"},
			named{"Alicia"},
			activated{true},
		} {
			if err := tx.Apply(a, event); err != nil {
				return 0, err
			}
		}
		return a.GetId(), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(engine.CapturedSnapshots) != 1 || engine.CapturedSnapshots[0].Sequence != 2 {
		t.Fatalf("expected snapshot at sequence 2, got %v", engine.CapturedSnapshots)
	}
	// Require the snapshot for Name and the remaining event for Active.
	engine.CapturedEvents = engine.CapturedEvents[2:]
	check := func(a *account, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		if a == nil || a.GetId() != id || a.GetSequence() != 3 || a.State != (accountState{Name: "Alicia", Active: true}) {
			t.Fatalf("unexpected account: %+v", a)
		}
	}
	if err := store.WithReadonlyContext(t.Context(), func(tx evercore.EventStoreReadonlyContext) error {
		check(evercore.Load[account](tx, id))
		check(evercore.LoadByKey[account](tx, "alice"))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.WithContext(t.Context(), func(tx evercore.EventStoreContext) error {
		check(evercore.Load[account](tx, id))
		check(evercore.LoadByKey[account](tx, "alice"))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestAggregateHelpersUnkeyedAndErrors(t *testing.T) {
	store := evercore.NewEventStore(evercore.NewMemoryStorageEngine())
	a, err := store.InContext(t.Context(), func(tx evercore.EventStoreContext) (*account, error) {
		if _, err := evercore.CreateWithKey[account](tx, "taken"); err != nil {
			return nil, err
		}
		return evercore.Create[account](tx)
	})
	if err != nil {
		t.Fatal(err)
	}
	if a.GetId() == 0 {
		t.Fatal("missing ID")
	}
	loaded, err := store.InReadonlyContext(t.Context(), func(tx evercore.EventStoreReadonlyContext) (*account, error) {
		return evercore.Load[account](tx, a.GetId())
	})
	if err != nil || loaded == nil || loaded == a || loaded.GetId() != a.GetId() {
		t.Fatalf("load unkeyed aggregate: %+v, %v", loaded, err)
	}
	expectError := func(got *account, err error) {
		t.Helper()
		if got != nil || err == nil {
			t.Fatalf("expected nil aggregate and error, got %+v, %v", got, err)
		}
	}
	expectError(store.InContext(t.Context(), func(tx evercore.EventStoreContext) (*account, error) {
		return evercore.CreateWithKey[account](tx, "taken")
	}))
	if err := store.WithReadonlyContext(t.Context(), func(tx evercore.EventStoreReadonlyContext) error {
		expectError(evercore.Load[account](tx, 999))
		expectError(evercore.LoadByKey[account](tx, "missing"))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
