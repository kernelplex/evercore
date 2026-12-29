package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"time"

	evercore "github.com/kernelplex/evercore/base"
	"github.com/kernelplex/evercore/evercoresqlite"
	_ "modernc.org/sqlite"
)

func open(path string, legacy bool) (*evercore.EventStore, error) {
	r, err := registry(legacy)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	if err := evercoresqlite.MigrateUp(db); err != nil {
		db.Close()
		return nil, err
	}
	store := evercore.NewEventStore(evercoresqlite.NewSqliteStorageEngine(db))
	store.SetRegistry(r)
	if legacy {
		store.SetSnapshotPolicy(evercore.SnapshotPolicy{Frequency: 2, Version: 1})
	} else {
		store.SetSnapshotPolicy(evercore.SnapshotPolicy{Frequency: 3, Version: 2})
	}
	return store, nil
}

func load(ctx context.Context, s *evercore.EventStore, id int64) (*Order, error) {
	return s.InReadonlyContext(ctx, func(tx evercore.EventStoreReadonlyContext) (*Order, error) {
		return evercore.Load[Order](tx, id)
	})
}

// Stop after one delivery so the demo can restart the same durable subscriber.
func notify(ctx context.Context, s *evercore.EventStore, out io.Writer) error {
	child, stop := context.WithCancel(ctx)
	defer stop()
	err := s.SubscribeEvent(child, "order-notifications", evercore.SubscriptionFilter{}, evercore.StartFrom{}, evercore.Options{},
		func(_ context.Context, e evercore.Event[StatusChanged]) error {
			if _, err := fmt.Fprintf(out, "Notify order %d: %s\n", e.AggregateID, e.Data.Status); err != nil {
				return err
			}
			stop()
			return nil
		})
	if errors.Is(err, context.Canceled) {
		return ctx.Err()
	}
	return err
}

func seed(ctx context.Context, path string, out io.Writer) (int64, error) {
	s, err := open(path, true)
	if err != nil {
		return 0, err
	}
	defer s.Close()
	id, err := s.InContext(ctx, func(tx evercore.EventStoreContext) (int64, error) {
		o, err := evercore.Create[Order](tx)
		if err != nil {
			return 0, err
		}
		if err := tx.Apply(o, OrderOpenedV1{"Alice", 2500}); err != nil {
			return 0, err
		}
		return o.Id, tx.Apply(o, StatusChanged{"placed"})
	})
	if err != nil {
		return 0, err
	}
	return id, notify(ctx, s, out)
}

func run(ctx context.Context, path string, out io.Writer) error {
	id, err := seed(ctx, path, out)
	if err != nil {
		return err
	}
	s, err := open(path, false)
	if err != nil {
		return err
	}
	defer s.Close()
	// The old snapshot lacks currency. Version 2 forces replay through the upcaster.
	stale, err := load(ctx, s, id)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Recovered %s order for %s\n", stale.State.Currency, stale.State.Customer)
	err = s.WithContext(ctx, func(tx evercore.EventStoreContext) error {
		o, err := evercore.Load[Order](tx, id)
		if err != nil {
			return err
		}
		return o.Pay(tx)
	})
	if err != nil {
		return err
	}
	err = s.WithContext(ctx, stale.Pay)
	if err == nil {
		return errors.New("stale payment unexpectedly succeeded")
	}
	if !errors.Is(err, evercore.ErrConcurrencyConflict) {
		return err
	}
	fmt.Fprintln(out, "Stale payment rejected")
	// Discard the stale instance. The paid order has a new snapshot at sequence 3.
	err = s.WithContext(ctx, func(tx evercore.EventStoreContext) error {
		o, err := evercore.Load[Order](tx, id)
		if err != nil {
			return err
		}
		return o.Ship(tx)
	})
	if err != nil {
		return err
	}
	if err := notify(ctx, s, out); err != nil {
		return err
	}
	if err := notify(ctx, s, out); err != nil {
		return err
	}
	o, err := load(ctx, s, id)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "After snapshot and replay: %s\n", o.State.Status)
	// A new order uses the current event format.
	next, err := s.InContext(ctx, PlaceOrder{"Bob", 1200}.Execute)
	if err != nil {
		return err
	}
	if err := notify(ctx, s, out); err != nil {
		return err
	}
	return project(ctx, s, next.Id, out)
}

func main() {
	dir, err := os.MkdirTemp("", "evercore-orders-*")
	if err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	err = run(ctx, filepath.Join(dir, "orders.db"), os.Stdout)
	cancel()
	os.RemoveAll(dir)
	if err != nil {
		log.Fatal(err)
	}
}
