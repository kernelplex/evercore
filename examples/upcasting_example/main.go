package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	evercore "github.com/kernelplex/evercore/base"
)

type UserState struct{ DisplayName string }
type User struct {
	evercore.StateAggregate[UserState]
}
type NameChangedV1 struct {
	DisplayName string `json:"Name"`
}
type NameChangedV2 struct{ DisplayName string }

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	engine := evercore.NewMemoryStorageEngine()

	// Simulate the first release writing a single event.
	original := evercore.NewRegistry()
	evercore.RegisterStateEventAs[NameChangedV1](original, "name.changed.v1")
	oldStore := evercore.NewEventStore(engine)
	oldStore.SetRegistry(original)
	id, err := oldStore.InContext(ctx, func(tx evercore.EventStoreContext) (int64, error) {
		user, err := evercore.Create[User](tx)
		if err != nil {
			return 0, err
		}
		return user.Id, tx.Apply(user, NameChangedV1{DisplayName: "Alice"})
	})
	if err != nil {
		log.Fatal(err)
	}

	// A later release reads the same stream and writes only V2.
	current := evercore.NewRegistry()
	evercore.RegisterStateEventAs[NameChangedV2](current, "name.changed.v2")
	evercore.RegisterUpcaster(current, "name.changed.v1", func(old NameChangedV1) (NameChangedV2, error) {
		return NameChangedV2{DisplayName: old.DisplayName}, nil
	})
	store := evercore.NewEventStore(engine)
	defer store.Close()
	store.SetRegistry(current)
	err = store.WithContext(ctx, func(tx evercore.EventStoreContext) error {
		user, err := evercore.Load[User](tx, id)
		if err != nil {
			return err
		}
		fmt.Println("Replayed display name:", user.State.DisplayName)
		return tx.Apply(user, NameChangedV2{DisplayName: "Alicia"})
	})
	if err != nil {
		log.Fatal(err)
	}

	// Both versions arrive as V2. EventType identifies the original stored format.
	err = store.SubscribeEvent(ctx, "display-names", evercore.SubscriptionFilter{}, evercore.StartFrom{}, evercore.Options{},
		func(_ context.Context, event evercore.Event[NameChangedV2]) error {
			fmt.Printf("%s -> %s\n", event.EventType, event.Data.DisplayName)
			if event.Sequence == 2 {
				cancel()
			}
			return nil
		})
	if !errors.Is(err, context.Canceled) {
		log.Fatal(err)
	}
}
