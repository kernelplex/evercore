package evercoreenginetests

import (
	"context"
	"errors"
	"testing"
	"time"

	evercore "github.com/kernelplex/evercore/base"
)

type dollars struct{ Amount int }
type cents struct{ Total int }

func (s *StorageEngineTestSuite) upcasting(t *testing.T) {
	ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	store := evercore.NewEventStore(s.iut)
	r := evercore.NewRegistry()
	// Register out of order to exercise startup resolution.
	evercore.RegisterUpcaster(r, "amount.v2", func(old cents) (balanceChanged, error) {
		return balanceChanged{Balance: old.Total + 1}, nil
	})
	evercore.RegisterStateEventAs[balanceChanged](r, "amount.v3")
	evercore.RegisterUpcaster(r, "amount.v1", func(old dollars) (cents, error) {
		return cents{Total: old.Amount * 100}, nil
	})
	store.SetRegistry(r)
	id, err := store.InContext(ctx, func(tx evercore.EventStoreContext) (int64, error) {
		a, err := evercore.Create[ledger](tx)
		if err != nil {
			return 0, err
		}
		tx.Publish(&evercore.SerializedEvent{AggregateId: a.Id, Sequence: 1, EventType: "amount.v1", State: `{"Amount":2}`, Reference: "old"})
		tx.Publish(&evercore.SerializedEvent{AggregateId: a.Id, Sequence: 2, EventType: "amount.v2", State: `{"Total":300}`})
		return a.Id, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	err = store.WithContext(ctx, func(tx evercore.EventStoreContext) error {
		a, err := evercore.Load[ledger](tx, id)
		if err != nil {
			return err
		}
		if a.State.Balance != 301 || a.Sequence != 2 {
			t.Fatalf("historical replay: %+v", a)
		}
		if err := tx.Apply(a, dollars{1}); err == nil {
			t.Fatal("historical payload accepted for writing")
		}
		return tx.Apply(a, balanceChanged{400})
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"amount-reader", ""} {
		run, cancel := context.WithCancel(ctx)
		count := 0
		err = store.SubscribeEvent(run, name, evercore.SubscriptionFilter{}, evercore.StartFrom{}, evercore.Options{}, func(_ context.Context, ev evercore.Event[balanceChanged]) error {
			want := []int{201, 301, 400}
			types := []string{"amount.v1", "amount.v2", "amount.v3"}
			if count >= len(want) || ev.Data.Balance != want[count] || ev.EventType != types[count] || ev.AggregateID != id || ev.Sequence != int64(count+1) || ev.ID == 0 {
				t.Fatalf("unexpected delivery %d: %+v", count, ev)
			}
			if count == 0 && ev.Reference != "old" {
				t.Fatal("lost reference")
			}
			count++
			if count == 3 {
				cancel()
			}
			return nil
		})
		cancel()
		if !errors.Is(err, context.Canceled) || count != 3 {
			t.Fatalf("subscription %q got %d events: %v", name, count, err)
		}
	}
	raw, err := s.iut.GetEventsForAggregate(nil, ctx, id, 0)
	if err != nil || len(raw) != 3 || raw[0].EventType != "amount.v1" || raw[0].State != `{"Amount":2}` || raw[1].State != `{"Total":300}` || raw[2].EventType != "amount.v3" {
		t.Fatalf("stored events: %+v %v", raw, err)
	}
}
