package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	evercore "github.com/kernelplex/evercore/base"
)

type AccountState struct{ Email string }
type Account struct {
	evercore.StateAggregate[AccountState]
}
type AccountOpened struct{ Email string }

func main() {
	registry := evercore.NewRegistry()
	evercore.RegisterStateEventAs[AccountOpened](registry, "account.opened.v1")
	store := evercore.NewEventStore(evercore.NewMemoryStorageEngine())
	defer store.Close()
	store.SetRegistry(registry)

	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	request := evercore.WithMetadata(ctx, evercore.EventMetadata{
		CorrelationID: "request-42", ActorID: "customer-7", Attributes: map[string]string{"channel": "web"},
	})
	err := store.WithContext(request, func(tx evercore.EventStoreContext) error {
		account, err := evercore.Create[Account](tx)
		if err != nil {
			return err
		}
		return tx.Apply(account, AccountOpened{Email: "alice@example.com"}, evercore.WithReference("signup-42"),
			evercore.WithEventMetadata(evercore.EventMetadata{CausationID: "signup-command-9"}))
	})
	if err != nil {
		log.Fatal(err)
	}

	// Each handler stops after one event so this example exits on its own.
	welcome, cancelWelcome := context.WithCancel(ctx)
	defer cancelWelcome()
	err = store.Subscribe(welcome, "welcome-email", evercore.SubscriptionFilter{}, evercore.StartFrom{}, evercore.Options{},
		func(_ context.Context, opened AccountOpened) error {
			fmt.Println("Welcome", opened.Email)
			cancelWelcome()
			return nil
		})
	if !errors.Is(err, context.Canceled) {
		log.Fatal(err)
	}

	// An independent cursor lets this handler read the same event with metadata.
	audit, cancelAudit := context.WithCancel(ctx)
	defer cancelAudit()
	err = store.SubscribeEvent(audit, "audit", evercore.SubscriptionFilter{}, evercore.StartFrom{}, evercore.Options{},
		func(_ context.Context, event evercore.Event[AccountOpened]) error {
			fmt.Printf("Event %d (%s), account %d, reference %s, email %s\n", event.ID, event.EventType, event.AggregateID, event.Reference, event.Data.Email)
			m := event.Metadata
			fmt.Printf("Request %s, cause %s, actor %s, channel %s\n", m.CorrelationID, m.CausationID, m.ActorID, m.Attributes["channel"])
			cancelAudit()
			return nil
		})
	if !errors.Is(err, context.Canceled) {
		log.Fatal(err)
	}
}
