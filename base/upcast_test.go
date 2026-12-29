package evercore_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	evercore "github.com/kernelplex/evercore/base"
)

type nameV1 struct{ Old string }
type nameV2 struct{ Value string }

func toV2(v nameV1) (nameV2, error)     { return nameV2{Value: v.Old}, nil }
func toCurrent(v nameV2) (named, error) { return named{Name: v.Value}, nil }

func TestUpcastValidation(t *testing.T) {
	r := evercore.NewRegistry()
	evercore.RegisterUpcaster(r, "a", toV2)
	if err := r.Freeze(); err == nil {
		t.Fatal("missing destination accepted")
	}
	if _, _, err := r.DecodeEvent(evercore.SerializedEvent{EventType: "a", State: "{}"}); err == nil {
		t.Fatal("decoded incomplete chain")
	}
	evercore.RegisterUpcaster(r, "b", toCurrent)
	evercore.RegisterStateEventAs[named](r, "c")
	if err := r.Freeze(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(r.EventTypes(), []string{"a", "b", "c"}) {
		t.Fatal(r.EventTypes())
	}

	cycle := evercore.NewRegistry()
	evercore.RegisterUpcaster(cycle, "a", toV2)
	evercore.RegisterUpcaster(cycle, "b", func(nameV2) (nameV1, error) { return nameV1{}, nil })
	if err := cycle.Validate(); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("cycle: %v", err)
	}

	ambiguous := evercore.NewRegistry()
	evercore.RegisterUpcaster(ambiguous, "a", toV2)
	evercore.RegisterStateEventAs[nameV1](ambiguous, "new")
	evercore.RegisterStateEventAs[nameV2](ambiguous, "b")
	if err := ambiguous.Validate(); err == nil {
		t.Fatal("accepted current type with an outgoing conversion")
	}
	for _, register := range []func(){
		func() { evercore.RegisterUpcaster(r, "extra", toV2) },
		func() { evercore.RegisterUpcaster(ambiguous, "other", toV2) },
		func() { evercore.RegisterUpcaster(ambiguous, "a", toCurrent) },
		func() { evercore.RegisterUpcaster[nameV2, named](ambiguous, "other", nil) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Error("invalid registration accepted")
				}
			}()
			register()
		}()
	}
}

func TestUpcastToCustomEvent(t *testing.T) {
	r := evercore.NewRegistry()
	evercore.RegisterEventAs[*renamed](r, "new")
	evercore.RegisterUpcaster(r, "old", func(v nameV1) (*renamed, error) { return &renamed{Name: v.Old}, nil })
	state, ev, err := r.DecodeEvent(evercore.SerializedEvent{EventType: "old", State: `{"Old":"Alice"}`})
	if err != nil || state || ev.(*renamed).Name != "Alice" {
		t.Fatal(state, ev, err)
	}
}

func TestUpcastFailures(t *testing.T) {
	failure := errors.New("name missing")
	r := evercore.NewRegistry()
	evercore.RegisterUpcaster(r, "a", toV2)
	evercore.RegisterUpcaster(r, "b", func(nameV2) (named, error) { return named{}, failure })
	evercore.RegisterStateEventAs[named](r, "c")
	engine := evercore.NewMemoryStorageEngine()
	store := evercore.NewEventStore(engine)
	store.SetRegistry(r)
	raw := evercore.SerializedEvent{EventType: "a", State: "{"}
	_, _, err := r.DecodeEvent(raw)
	var syntax *json.SyntaxError
	if !errors.As(err, &syntax) {
		t.Fatalf("expected syntax error: %v", err)
	}
	raw.State = "{}"
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if err := store.WithContext(ctx, func(tx evercore.EventStoreContext) error {
		a, err := evercore.Create[account](tx)
		if err != nil {
			return err
		}
		raw.AggregateId = a.Id
		raw.Sequence = 1
		tx.Publish(&raw)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	check := func(err error) {
		t.Helper()
		var de *evercore.DecodeError
		if !errors.Is(err, failure) || !errors.As(err, &de) || de.EventType != "a" || de.EventID != 1 || de.AggregateID != raw.AggregateId {
			t.Fatalf("lost historical context: %v", err)
		}
	}
	check(store.WithReadonlyContext(ctx, func(tx evercore.EventStoreReadonlyContext) error {
		_, err := evercore.Load[account](tx, raw.AggregateId)
		return err
	}))
	check(store.Subscribe(ctx, "names", evercore.SubscriptionFilter{}, evercore.StartFrom{}, evercore.Options{MaxRetries: 1}, func(context.Context, named) error { t.Fatal("handler ran"); return nil }))
	if engine.Subscriptions["names"].LastEventID != 0 {
		t.Fatal("acknowledged failed upgrade")
	}
}

func TestUpcastVersionFilter(t *testing.T) {
	r := evercore.NewRegistry()
	evercore.RegisterUpcaster(r, "old", toCurrent)
	evercore.RegisterStateEventAs[named](r, "new")
	store := evercore.NewEventStore(evercore.NewMemoryStorageEngine())
	store.SetRegistry(r)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if err := store.WithContext(ctx, func(tx evercore.EventStoreContext) error {
		id, err := tx.NewAggregateId("account")
		if err != nil {
			return err
		}
		tx.Publish(&evercore.SerializedEvent{AggregateId: id, Sequence: 1, EventType: "new", State: `{"Name":"new"}`})
		tx.Publish(&evercore.SerializedEvent{AggregateId: id, Sequence: 2, EventType: "old", State: `{"Value":"old"}`})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	err := store.Subscribe(ctx, "", evercore.SubscriptionFilter{EventTypes: []string{"old"}}, evercore.StartFrom{}, evercore.Options{}, func(_ context.Context, payload named) error {
		if payload.Name != "old" {
			t.Fatalf("unexpected version: %+v", payload)
		}
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
