package evercore_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	evercore "github.com/kernelplex/evercore/base"
)

func TestTypedSubscriptionValidation(t *testing.T) {
	engine := evercore.NewMemoryStorageEngine()
	store := evercore.NewEventStore(engine)
	handler := func(context.Context, named) error { return nil }
	if err := evercore.Subscribe(store, "unknown", handler); err == nil {
		t.Fatal("missing registry")
	}
	r := evercore.NewRegistry()
	store.SetRegistry(r)
	if err := evercore.Subscribe(store, "unknown", handler); err == nil {
		t.Fatal("missing type")
	}
	r = evercore.NewRegistry()
	evercore.RegisterStateEventAs[named](r, "named.v1")
	store.SetRegistry(r)
	err := store.Subscribe(t.Context(), "unknown", evercore.SubscriptionFilter{EventTypes: []string{"wrong"}}, evercore.StartFrom{}, evercore.Options{}, handler)
	if err == nil || len(engine.Subscriptions) != 0 {
		t.Fatal("invalid subscription persisted")
	}
}

func TestTypedSubscriptionDecodeFailure(t *testing.T) {
	engine := evercore.NewMemoryStorageEngine()
	store := evercore.NewEventStore(engine)
	r := evercore.NewRegistry()
	evercore.RegisterStateEvent[named](r)
	store.SetRegistry(r)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if err := store.WithContext(ctx, func(tx evercore.EventStoreContext) error {
		id, err := tx.NewAggregateId("bad")
		if err != nil {
			return err
		}
		tx.Publish(&evercore.SerializedEvent{AggregateId: id, Sequence: 1, EventType: "named", State: "{"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	err := store.Subscribe(ctx, "broken", evercore.SubscriptionFilter{}, evercore.StartFrom{}, evercore.Options{}, func(context.Context, named) error {
		t.Fatal("called handler for invalid JSON")
		return nil
	})
	var de *evercore.DecodeError
	var syntax *json.SyntaxError
	if !errors.As(err, &de) || de.EventID != 1 || !errors.As(err, &syntax) {
		t.Fatal(err)
	}
	if engine.Subscriptions["broken"].LastEventID != 0 {
		t.Fatal("acknowledged invalid event")
	}
}

func TestTypedCustomEventRetry(t *testing.T) {
	engine := evercore.NewMemoryStorageEngine()
	store := evercore.NewEventStore(engine)
	r := evercore.NewRegistry()
	evercore.RegisterEventAs[*renamed](r, "renamed.v2")
	evercore.RegisterStateEvent[named](r)
	store.SetRegistry(r)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if err := store.WithContext(ctx, func(tx evercore.EventStoreContext) error {
		a, err := evercore.Create[profile](tx)
		if err != nil {
			return err
		}
		if err := tx.Apply(a, named{"skip"}); err != nil {
			return err
		}
		return tx.Apply(a, renamed{"Alice"})
	}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	err := store.Subscribe(ctx, "", evercore.SubscriptionFilter{}, evercore.StartFrom{}, evercore.Options{MaxRetries: 1}, func(_ context.Context, p *renamed) error {
		calls++
		if p.Name != "Alice" {
			t.Fatal(p)
		}
		if calls == 1 {
			p.Name = "modified"
			return errors.New("retry")
		}
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) || calls != 2 || len(engine.Subscriptions) != 0 {
		t.Fatalf("attempts %d: %v", calls, err)
	}
}
