package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	evercore "github.com/kernelplex/evercore/base"
)

// OrderState defines the aggregate state for orders
type OrderState struct {
	ID     string
	Status string
}

type OrderCreatedEvent struct {
	ID     string
	Status string
}

type OrderShippedEvent struct {
	Status string
}

// OrderAggregate using StateAggregate
type OrderAggregate struct {
	evercore.StateAggregate[OrderState]
}

func main() {
	// Use in-memory storage engine for a simple demo
	store := evercore.NewEventStore(evercore.NewMemoryStorageEngine())

	registry := evercore.NewRegistry()
	evercore.RegisterAggregate[OrderAggregate](registry)
	evercore.RegisterStateEvent[OrderCreatedEvent](registry)
	evercore.RegisterStateEvent[OrderShippedEvent](registry)
	store.SetRegistry(registry)

	defer store.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	err := store.WithContext(ctx, func(tx evercore.EventStoreContext) error {
		for i := 1; i <= 3; i++ {
			order, err := evercore.Create[OrderAggregate](tx)
			if err != nil {
				return err
			}
			created := OrderCreatedEvent{ID: fmt.Sprintf("O-%d", i), Status: "Created"}
			if err := tx.Apply(order, created); err != nil {
				return err
			}
			if i >= 2 {
				if err := tx.Apply(order, OrderShippedEvent{Status: "Shipped"}); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		log.Fatal(err)
	}

	// The serialized batch API exposes the persisted event name and raw JSON.
	delivered := 0
	err = store.RunSubscription(ctx, "orders-shipped",
		evercore.SubscriptionFilter{AggregateType: "OrderState", EventTypes: []string{"OrderShippedEvent"}},
		evercore.StartFrom{Kind: evercore.StartBeginning}, evercore.Options{BatchSize: 10},
		func(_ context.Context, batch []evercore.SerializedEvent) error {
			for _, event := range batch {
				fmt.Printf("Event %d, order %d: %s %s\n", event.EventID, event.AggregateId, event.EventType, event.State)
				delivered++
			}
			if delivered == 2 {
				cancel()
			}
			return nil
		})
	if !errors.Is(err, context.Canceled) {
		log.Fatal(err)
	}
}
