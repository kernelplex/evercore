package main

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"time"

	"github.com/kernelplex/evercore/base"
	"github.com/kernelplex/evercore/evercoreuri"
	"modernc.org/sqlite"
)

func init() {
	// Register the modernc.org/sqlite driver under the name "sqlite3"
	sql.Register("sqlite3", &sqlite.Driver{})
}

// UserState represents the state of our User aggregate
type UserState struct {
	Username string
	Email    string
	IsActive bool
}

type UserAggregate struct {
	evercore.StateAggregate[UserState]
}

// UserCreatedEvent represents the initial creation of a user
type UserCreatedEvent struct {
	Username string
	Email    string
	IsActive bool
}

// UserUpdatedEvent represents updates to a user
type UserUpdatedEvent struct {
	Username *string
	Email    *string
	IsActive *bool
}

func main() {
	// Initialize SQLite in-memory database
	connectionString := "sqlite://:memory:?cache=shared"
	store, err := evercoreuri.Connect(connectionString)
	if err != nil {
		log.Fatalf("Failed to connect to event store: %v", err)
	}

	registry := evercore.NewRegistry()
	evercore.RegisterAggregate[UserAggregate](registry)
	evercore.RegisterStateEvent[UserCreatedEvent](registry)
	evercore.RegisterStateEvent[UserUpdatedEvent](registry)
	store.SetRegistry(registry)

	ctx := context.Background()
	created := UserCreatedEvent{Username: "John", Email: "john@example.com", IsActive: true}

	// Go infers int64 from the callback's return type.
	userID, err := store.InContext(ctx, func(tx evercore.EventStoreContext) (int64, error) {
		user, err := evercore.CreateWithKey[UserAggregate](tx, created.Email)
		if err != nil {
			return 0, err
		}
		if err := tx.Apply(user, created, evercore.WithReference("request-123")); err != nil {
			return 0, err
		}
		return user.GetId(), nil
	})
	if err != nil {
		log.Fatalf("Create user: %v", err)
	}

	// Load by natural key in a second transaction and update just the username.
	updatedName := "John Smith"
	changedAt := time.Now().UTC()
	err = store.WithContext(ctx, func(tx evercore.EventStoreContext) error {
		user, err := evercore.LoadByKey[UserAggregate](tx, created.Email)
		if err != nil {
			return err
		}
		return tx.Apply(user, UserUpdatedEvent{Username: &updatedName},
			evercore.WithEventTime(changedAt),
			evercore.WithReference("request-124"))
	})
	if err != nil {
		log.Fatalf("Update user: %v", err)
	}

	// Replay the committed events into a fresh aggregate and return its state.
	state, err := store.InReadonlyContext(ctx, func(tx evercore.EventStoreReadonlyContext) (UserState, error) {
		user, err := evercore.Load[UserAggregate](tx, userID)
		if err != nil {
			return UserState{}, err
		}
		return user.State, nil
	})
	if err != nil {
		log.Fatalf("Load user: %v", err)
	}
	want := UserState(created)
	want.Username = updatedName
	if state != want {
		log.Fatalf("Unexpected user state: %+v", state)
	}
	fmt.Printf("User %d: %s <%s> (active: %t)\n", userID, state.Username, state.Email, state.IsActive)
}
