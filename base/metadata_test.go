package evercore_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	evercore "github.com/kernelplex/evercore/base"
)

func TestMetadataRequestIsolation(t *testing.T) {
	store := evercore.NewEventStore(evercore.NewMemoryStorageEngine())
	attributes := map[string]string{"source": "parent"}
	parent := evercore.WithMetadata(t.Context(), evercore.EventMetadata{CorrelationID: "flow", Attributes: attributes})
	attributes["source"] = "mutated"
	evercore.MetadataFromContext(parent).Attributes["source"] = "mutated again"
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Go(func() {
			actor := fmt.Sprintf("actor-%d", i)
			ctx := evercore.WithMetadata(parent, evercore.EventMetadata{ActorID: actor})
			id, err := store.InContext(ctx, func(tx evercore.EventStoreContext) (int64, error) {
				id, err := tx.NewAggregateId("test")
				if err != nil {
					return 0, err
				}
				event := evercore.SerializedEvent{AggregateId: id, Sequence: 1, EventType: "test", Metadata: evercore.EventMetadata{
					Attributes: map[string]string{"id": actor}, CausationID: "cause",
				}}
				tx.Publish(&event)
				event.Metadata.Attributes["id"] = "changed after publish"
				return id, nil
			})
			if err != nil {
				t.Error(err)
				return
			}
			state, err := store.InReadonlyContext(t.Context(), func(tx evercore.EventStoreReadonlyContext) (*evercore.AggregateState, error) {
				return tx.LoadAggregateState("test", id)
			})
			if err != nil {
				t.Error(err)
				return
			}
			m := state.Events[0].Metadata
			if m.CorrelationID != "flow" || m.CausationID != "cause" || m.ActorID != actor || m.Attributes["id"] != actor || m.Attributes["source"] != "parent" {
				t.Errorf("metadata for %s: %+v", actor, m)
			}
		})
	}
	wg.Wait()
	if m := evercore.MetadataFromContext(parent); m.ActorID != "" || len(m.Attributes) != 1 {
		t.Fatalf("parent changed: %+v", m)
	}
}

func TestMetadataRetryIsolation(t *testing.T) {
	engine := evercore.NewMemoryStorageEngine()
	store := evercore.NewEventStore(engine)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	attrs := map[string]string{"x": "original"}
	if err := engine.WriteState(nil, ctx, []evercore.StorageEngineEvent{{AggregateID: 1, Sequence: 1, Metadata: evercore.EventMetadata{Attributes: attrs}}}, nil); err != nil {
		t.Fatal(err)
	}
	attrs["x"] = "changed by writer"
	attempts := 0
	err := store.RunEphemeralSubscription(ctx, evercore.SubscriptionFilter{}, evercore.StartFrom{Kind: evercore.StartBeginning}, evercore.Options{
		MaxRetries: 1,
		DeadLetter: func(_ context.Context, batch []evercore.SerializedEvent, _ error) error {
			if batch[0].Metadata.Attributes["x"] != "original" {
				t.Fatal("dead letter saw mutated attributes")
			}
			cancel()
			return nil
		},
	}, func(_ context.Context, batch []evercore.SerializedEvent) error {
		attempts++
		if batch[0].Metadata.Attributes["x"] != "original" {
			t.Fatal("handler saw mutated attributes")
		}
		batch[0].Metadata.Attributes["x"] = "corrupted"
		return errors.New("retry")
	})
	if !errors.Is(err, context.Canceled) || attempts != 2 {
		t.Fatalf("attempts %d: %v", attempts, err)
	}
	if engine.CapturedEvents[0].Metadata.Attributes["x"] != "original" {
		t.Fatal("handler changed storage")
	}
}
