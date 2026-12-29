package evercore

import (
	"context"
	"slices"
	"testing"
	"time"
)

type registryUser struct{ Name string }
type registryAggregate struct{ StateAggregate[registryUser] }
type registryCreated struct{ Name string }
type registryCustom struct{ ID int }

func (e registryCustom) GetEventType() string { return "custom" }
func (e registryCustom) Serialize() string    { return SerializeToJson(e) }

func TestRegistryStoreRoundTrip(t *testing.T) {
	ctx := context.Background()
	r := NewRegistry()
	RegisterAggregate[registryAggregate](r)
	RegisterStateEventAs[registryCreated](r, "user.created.v1")
	engine := NewMemoryStorageEngine()
	store := NewEventStore(engine)
	store.SetRegistry(r)
	if !slices.Equal(r.AggregateTypes(), []string{"registryUser"}) {
		t.Fatal(r.AggregateTypes())
	}
	if err := store.Warmup(ctx, r.AggregateTypes(), r.EventTypes()); err != nil {
		t.Fatal(err)
	}
	var user registryAggregate
	if err := store.WithContext(ctx, func(tx EventStoreContext) error {
		if err := tx.CreateAggregateWithKeyInto(&user, "test"); err != nil {
			return err
		}
		if err := tx.ApplyEventTo(&user, NewStateEvent(registryUser{"bad"}), time.Now(), ""); err == nil || user.State.Name != "" || user.Sequence != 0 {
			t.Fatal("unregistered event applied")
		}
		return tx.ApplyEventTo(&user, NewStateEvent(registryCreated{"Alice"}), time.Now(), "")
	}); err != nil {
		t.Fatal(err)
	}
	if name := engine.EventTypesInv[engine.CapturedEvents[0].EventTypeID]; name != "user.created.v1" {
		t.Fatal(name)
	}
	if err := store.WithReadonlyContext(ctx, func(tx EventStoreReadonlyContext) error {
		var byID, byKey registryAggregate
		if err := tx.LoadStateInto(&byID, user.Id); err != nil {
			return err
		}
		if err := tx.LoadStateByKeyInto(&byKey, "test"); err != nil {
			return err
		}
		if byID.State.Name != "Alice" || byKey.State != byID.State || byKey.Sequence != 1 {
			t.Fatal(byID, byKey)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestRegistryDecode(t *testing.T) {
	r := NewRegistry()
	RegisterStateEvent[registryCreated](r)
	RegisterEventAs[registryCustom](r, "custom.v1")
	if !slices.Equal(r.EventTypes(), []string{"custom.v1", "registryCreated"}) {
		t.Fatal(r.EventTypes())
	}
	ev := SerializedEvent{EventType: "custom.v1", State: `{"ID":42}`}
	state, decoded, err := r.DecodeEvent(ev)
	if err != nil || state || decoded != (registryCustom{42}) {
		t.Fatal(state, decoded, err)
	}
	var agg registryAggregate
	agg.SetRegistry(r)
	if got, err := agg.DecodeEvent(ev); err != nil || got != decoded {
		t.Fatal(got, err)
	}
	if _, _, err := NewRegistry().DecodeEvent(ev); err == nil {
		t.Fatal("registry leaked")
	}
	ev.EventType = "registryCreated"
	if state, _, err := r.DecodeEvent(ev); err != nil || !state {
		t.Fatal(state, err)
	}
	ev.State = "{"
	if _, _, err := r.DecodeEvent(ev); err == nil {
		t.Fatal("accepted invalid JSON")
	}
}

func TestRegistryRejectsCollisions(t *testing.T) {
	r := NewRegistry()
	RegisterStateEvent[registryCreated](r)
	for _, register := range []func(){
		func() { RegisterEventAs[registryCustom](r, "registryCreated") },
		func() { RegisterStateEventAs[registryCreated](r, "another") },
		func() { RegisterEventAs[registryCustom](r, "") },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Error("expected registration panic")
				}
			}()
			register()
		}()
	}
}
