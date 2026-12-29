package evercore_test

import (
	"testing"
	"time"

	evercore "github.com/kernelplex/evercore/base"
)

type renamed struct{ Name string }

func (e renamed) GetEventType() string { return "renamed" }
func (e renamed) Serialize() string    { return evercore.SerializeToJson(e) }

type profile struct {
	evercore.StateAggregate[accountState]
	updated   time.Time
	reference string
}

func (p *profile) ApplyEventState(event evercore.EventState, at time.Time, ref string) error {
	if e, ok := event.(renamed); ok {
		p.State.Name = e.Name
		p.updated = at
		p.reference = ref
		return nil
	}
	return p.StateAggregate.ApplyEventState(event, at, ref)
}

func TestApplyWorkflow(t *testing.T) {
	engine := evercore.NewMemoryStorageEngine()
	store := evercore.NewEventStore(engine)
	r := evercore.NewRegistry()
	evercore.RegisterStateEventAs[named](r, "profile.created.v1")
	evercore.RegisterEventAs[renamed](r, "profile.renamed.v1")
	store.SetRegistry(r)
	at := time.Date(2025, 4, 1, 12, 0, 0, 0, time.UTC)
	before := time.Now()
	id, err := store.InContext(t.Context(), func(tx evercore.EventStoreContext) (int64, error) {
		p, err := evercore.Create[profile](tx)
		if err != nil {
			return 0, err
		}
		for _, invalid := range []any{nil, (*named)(nil), activated{true}, evercore.NewStateEvent(activated{true})} {
			if err := tx.Apply(p, invalid); err == nil || p.GetSequence() != 0 || p.State != (accountState{}) {
				t.Fatalf("accepted %T or changed aggregate", invalid)
			}
		}
		if err := tx.Apply(p, named{"Alice"}); err != nil {
			return 0, err
		}
		if p.State.Name != "Alice" {
			t.Fatal(p.State)
		}
		if err := tx.Apply(p, renamed{"Alicia"}, evercore.WithReference("request-123"), evercore.WithEventTime(at)); err != nil {
			return 0, err
		}
		if p.updated != at || p.reference != "request-123" {
			t.Fatal("missing options on live aggregate")
		}
		return p.GetId(), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(engine.CapturedEvents) != 2 {
		t.Fatal(engine.CapturedEvents)
	}
	first, second := engine.CapturedEvents[0], engine.CapturedEvents[1]
	if first.EventTime.Location() != time.UTC || first.EventTime.Before(before) || first.EventTime.After(time.Now()) || first.Reference != "" || first.Sequence != 1 || engine.EventTypesInv[first.EventTypeID] != "profile.created.v1" {
		t.Fatal(first)
	}
	if second.EventTime != at || second.Reference != "request-123" || second.Sequence != 2 || engine.EventTypesInv[second.EventTypeID] != "profile.renamed.v1" {
		t.Fatal(second)
	}
	p, err := store.InReadonlyContext(t.Context(), func(tx evercore.EventStoreReadonlyContext) (*profile, error) {
		return evercore.Load[profile](tx, id)
	})
	if err != nil {
		t.Fatal(err)
	}
	if p.State.Name != "Alicia" || p.updated != at || p.reference != "request-123" || p.GetSequence() != 2 {
		t.Fatal(p)
	}
}

func TestApplyAggregateRegistry(t *testing.T) {
	store := evercore.NewEventStore(evercore.NewMemoryStorageEngine())
	if err := store.WithContext(t.Context(), func(tx evercore.EventStoreContext) error {
		a, err := evercore.Create[account](tx)
		if err != nil {
			return err
		}
		if err := tx.Apply(a, named{"Alice"}); err == nil {
			t.Fatal("raw payload accepted without registry")
		}
		r := evercore.NewRegistry()
		evercore.RegisterStateEvent[named](r)
		a.SetRegistry(r)
		if err := tx.Apply(a, &named{"Alice"}); err != nil {
			return err
		}
		return tx.Apply(a, evercore.NewStateEvent(named{"Alicia"}))
	}); err != nil {
		t.Fatal(err)
	}
}
