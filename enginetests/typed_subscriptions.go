package evercoreenginetests

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	evercore "github.com/kernelplex/evercore/base"
)

func (s *StorageEngineTestSuite) typedSubscriptions(t *testing.T) {
	ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	registry := evercore.NewRegistry()
	evercore.RegisterStateEventAs[balanceChanged](registry, "balance.changed.v2")
	store := evercore.NewEventStore(s.iut)
	store.SetRegistry(registry)
	const name = "typed-balances"
	key := "typed-main"
	at := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	defaults := evercore.EventMetadata{
		CorrelationID: "checkout-12", ActorID: "customer", CausationID: "cart-9",
		Attributes: map[string]string{"channel": "web", "locale": "fr-CA"},
	}
	override := evercore.EventMetadata{ActorID: "worker", Attributes: map[string]string{"channel": "queue"}}
	expected := []evercore.EventMetadata{
		{CorrelationID: "checkout-12", ActorID: "worker", CausationID: "cart-9", Attributes: map[string]string{"channel": "queue", "locale": "fr-CA"}},
		defaults,
	}
	id, err := store.InContext(evercore.WithMetadata(ctx, defaults), func(tx evercore.EventStoreContext) (int64, error) {
		other, err := evercore.CreateWithKey[ledger](tx, "typed-other")
		if err != nil {
			return 0, err
		}
		if err := tx.Apply(other, balanceChanged{99}); err != nil {
			return 0, err
		}
		a, err := evercore.CreateWithKey[ledger](tx, key)
		if err != nil {
			return 0, err
		}
		if err := tx.Apply(a, balanceChanged{1}, evercore.WithReference("checkout"), evercore.WithEventTime(at), evercore.WithEventMetadata(override)); err != nil {
			return 0, err
		}
		if err := tx.ApplyEventTo(a, evercore.NewStateEvent(balanceChanged{2}), at, "checkout"); err != nil {
			return 0, err
		}
		return a.GetId(), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	events, err := s.iut.GetEventsForAggregate(nil, ctx, id, 0)
	if err != nil || len(events) != 2 {
		t.Fatalf("load events: %v %v", events, err)
	}
	for i, event := range events {
		if !reflect.DeepEqual(event.Metadata, expected[i]) {
			t.Fatalf("stored metadata %d: %+v", i, event.Metadata)
		}
		event.Metadata.Attributes["channel"] = "changed by reader"
	}
	filter := evercore.SubscriptionFilter{AggregateKey: &key, AggregateType: "ledgerState"}
	failure := errors.New("handler failed")
	var ids []int64
	err = store.SubscribeEvent(ctx, name, filter, evercore.StartFrom{}, evercore.Options{}, func(_ context.Context, event evercore.Event[balanceChanged]) error {
		ids = append(ids, event.ID)
		if event.ID <= 0 || event.AggregateID != id || event.Sequence != int64(len(ids)) || event.Data.Balance != len(ids) || event.EventType != "balance.changed.v2" || event.Reference != "checkout" || !event.Timestamp.Equal(at) {
			t.Fatalf("wrong event: %+v", event)
		}
		if !reflect.DeepEqual(event.Metadata, expected[len(ids)-1]) {
			t.Fatalf("typed metadata: %+v", event.Metadata)
		}
		if len(ids) == 2 {
			return failure
		}
		return nil
	})
	if !errors.Is(err, failure) || len(ids) != 2 {
		t.Fatalf("first run: %v, %v", ids, err)
	}
	sub, err := s.iut.GetSubscriptionByName(nil, ctx, name)
	if err != nil || sub.LastEventID != ids[0] || sub.LeaseOwner != nil {
		t.Fatalf("after failure: %+v %v", sub, err)
	}

	// Recreate the store and resume with a payload-only handler.
	restarted := evercore.NewEventStore(s.iut)
	restarted.SetRegistry(registry)
	run, cancel := context.WithCancel(ctx)
	defer cancel()
	err = restarted.Subscribe(run, name, filter, evercore.StartFrom{}, evercore.Options{}, func(_ context.Context, payload balanceChanged) error {
		if payload.Balance != 2 {
			t.Fatalf("unexpected redelivery: %+v", payload)
		}
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	sub, err = s.iut.GetSubscriptionByName(nil, ctx, name)
	if err != nil || sub.LastEventID != ids[1] || sub.LeaseOwner != nil {
		t.Fatalf("after restart: %+v %v", sub, err)
	}
}
