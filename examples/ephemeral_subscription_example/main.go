package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"time"

	evercore "github.com/kernelplex/evercore/base"
	"github.com/kernelplex/evercore/evercoreuri"
	"modernc.org/sqlite"
)

// Register modernc sqlite under driver name "sqlite3" for dburl if used
func init() {
	sql.Register("sqlite3", &sqlite.Driver{})
}

// Cache item aggregate and events
type CacheItemState struct {
	Key   string
	Value string
}
type CacheItemAggregate struct {
	evercore.StateAggregate[CacheItemState]
}

type CacheItemCreated struct {
	Key   string
	Value string
}
type CacheItemUpdated struct{ Value string }
type CacheItemDeleted struct{}

func main() {
	// Generic DSN: if not provided, default to in-memory sqlite
	dsn := os.Getenv("EVERCORE_DSN")
	if dsn == "" {
		dsn = "sqlite://:memory:?cache=shared"
	}

	store, err := evercoreuri.Connect(dsn)
	if err != nil {
		log.Fatalf("connect: %v", err)
	}

	registry := evercore.NewRegistry()
	evercore.RegisterAggregate[CacheItemAggregate](registry)
	evercore.RegisterStateEvent[CacheItemCreated](registry)
	evercore.RegisterStateEvent[CacheItemUpdated](registry)
	evercore.RegisterStateEvent[CacheItemDeleted](registry)
	store.SetRegistry(registry)

	defer store.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Keep the IDs so a persistent database can contain earlier demo runs.
	ids, err := store.InContext(ctx, func(tx evercore.EventStoreContext) ([]int64, error) {
		var ids []int64
		for i := 1; i <= 3; i++ {
			item, err := evercore.Create[CacheItemAggregate](tx)
			if err != nil {
				return nil, err
			}
			created := CacheItemCreated{Key: fmt.Sprintf("K-%d", i), Value: fmt.Sprintf("V-%d", i)}
			if err := tx.Apply(item, created); err != nil {
				return nil, err
			}
			ids = append(ids, item.GetId())
		}
		return ids, nil
	})
	if err != nil {
		log.Fatal(err)
	}

	err = store.WithContext(ctx, func(tx evercore.EventStoreContext) error {
		first, err := evercore.Load[CacheItemAggregate](tx, ids[0])
		if err != nil {
			return err
		}
		if err := tx.Apply(first, CacheItemUpdated{Value: "V-1-upd"}); err != nil {
			return err
		}
		second, err := evercore.Load[CacheItemAggregate](tx, ids[1])
		if err != nil {
			return err
		}
		return tx.Apply(second, CacheItemDeleted{})
	})
	if err != nil {
		log.Fatal(err)
	}

	// Rebuild from the event log. This reader keeps no durable cursor.
	cache := make(map[int64]string)
	err = store.RunEphemeralSubscription(ctx,
		evercore.SubscriptionFilter{AggregateType: "CacheItemState", EventTypes: registry.EventTypes()},
		evercore.StartFrom{Kind: evercore.StartBeginning}, evercore.Options{},
		func(_ context.Context, batch []evercore.SerializedEvent) error {
			for _, event := range batch {
				id := event.AggregateId
				if id != ids[0] && id != ids[1] && id != ids[2] {
					continue
				}
				_, decoded, err := registry.DecodeEvent(event)
				if err != nil {
					return err
				}
				switch change := decoded.(type) {
				case evercore.StateEvent[CacheItemCreated]:
					cache[id] = change.State.Value
				case evercore.StateEvent[CacheItemUpdated]:
					cache[id] = change.State.Value
				case evercore.StateEvent[CacheItemDeleted]:
					delete(cache, id)
					// The delete is the last event written by this example.
					cancel()
					return nil
				}
			}
			return nil
		})
	if !errors.Is(err, context.Canceled) {
		log.Fatal(err)
	}
	fmt.Printf("final cache: %+v\n", cache)
}
