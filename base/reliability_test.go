package evercore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestRegistryStartup(t *testing.T) {
	invalid := NewRegistry()
	RegisterStateEventAs[registryCreated](invalid, strings.Repeat("x", 65))
	if invalid.Freeze() == nil {
		t.Fatal("accepted oversized type name")
	}
	r := NewRegistry()
	RegisterStateEvent[registryCreated](r)
	NewEventStore(NewMemoryStorageEngine()).SetRegistry(r)
	if err := r.Freeze(); err != nil {
		t.Fatal(err)
	}
	for _, register := range []func(){
		func() { RegisterAggregate[registryAggregate](r) },
		func() { RegisterStateEventAs[registryUser](r, "another") },
		func() { RegisterEvent[registryCustom](r) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Error("accepted registration after startup")
				}
			}()
			register()
		}()
	}
}

func TestDecodeErrorContext(t *testing.T) {
	r := NewRegistry()
	RegisterStateEventAs[registryCreated](r, "created.v1")
	_, _, err := r.DecodeEvent(SerializedEvent{AggregateId: 123, EventID: 456, EventType: "created.v1", State: "{"})
	var syntax *json.SyntaxError
	if !errors.As(err, &syntax) {
		t.Fatalf("lost JSON error: %v", err)
	}
	for _, part := range []string{"aggregate ID 123", "event ID 456", "created.v1"} {
		if !strings.Contains(err.Error(), part) {
			t.Fatalf("missing %s in %v", part, err)
		}
	}
}

func TestMemoryRollbackAndCache(t *testing.T) {
	engine := NewMemoryStorageEngine()
	store := NewEventStore(engine)
	abort := errors.New("abort")
	err := store.WithContext(t.Context(), func(tx EventStoreContext) error {
		if _, err := tx.NewAggregateIdWithKey("aborted", "temporary"); err != nil {
			return err
		}
		if len(engine.AggregateTypes) != 0 || len(engine.Aggregates) != 0 {
			t.Fatal("uncommitted data visible")
		}
		readCtx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		err := store.WithReadonlyContext(readCtx, func(reader EventStoreReadonlyContext) error {
			_, err := reader.LoadAggregateStateByKey("aborted", "temporary")
			return err
		})
		var missing *StorageEngineError
		if !errors.As(err, &missing) || missing.ErrorType != ErrorNotFound {
			t.Fatalf("uncommitted type lookup: %v", err)
		}
		return abort
	})
	if !errors.Is(err, abort) || len(store.aggregateTypeLookup) != 0 || len(engine.Aggregates) != 0 {
		t.Fatalf("rollback leaked data: %v", err)
	}
	err = store.WithContext(t.Context(), func(tx EventStoreContext) error {
		id, err := tx.NewAggregateId("new")
		if err != nil {
			return err
		}
		for range 2 {
			tx.Publish(&SerializedEvent{AggregateId: id, Sequence: 1, EventType: "collision"})
		}
		return nil
	})
	if !errors.Is(err, ErrConcurrencyConflict) || len(store.eventTypeLookup) != 0 || len(engine.EventTypes) != 0 || len(engine.AggregateInv) != 0 {
		t.Fatalf("failed save leaked data: %v", err)
	}
}

func TestConcurrentTypeCaches(t *testing.T) {
	engine := NewMemoryStorageEngine()
	store := NewEventStore(engine)
	var wg sync.WaitGroup
	for i := range 32 {
		wg.Go(func() {
			name := fmt.Sprintf("stream-%d", i%4)
			if i%3 == 0 {
				if err := store.Warmup(t.Context(), []string{name}, []string{"created"}); err != nil {
					t.Error(err)
				}
			}
			if err := store.WithContext(t.Context(), func(tx EventStoreContext) error {
				id, err := tx.NewAggregateId(name)
				if err != nil {
					return err
				}
				tx.Publish(&SerializedEvent{AggregateId: id, Sequence: 1, EventType: "created"})
				return nil
			}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if len(engine.CapturedEvents) != 32 || len(store.aggregateTypeLookup) != 4 || len(store.eventTypeLookup) != 1 {
		t.Fatal("lost type IDs or events")
	}
}

func TestSubscriptionAcknowledgement(t *testing.T) {
	failure := errors.New("handler failed")
	rejected := errors.New("sink failed")
	for _, tc := range []struct {
		name               string
		retries, wantCalls int
		wantCursor         int64
		wantErr            error
	}{
		{"default", 0, 1, 0, failure},
		{"exhausted", 2, 3, 0, failure},
		{"retry succeeds", 2, 2, 1, context.Canceled},
		{"dead letter succeeds", 1, 2, 1, context.Canceled},
		{"dead letter fails", 1, 2, 0, rejected},
	} {
		t.Run(tc.name, func(t *testing.T) {
			engine := NewMemoryStorageEngine()
			store := NewEventStore(engine)
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			if err := engine.WriteState(nil, ctx, []StorageEngineEvent{{AggregateID: 1, Sequence: 1}}, nil); err != nil {
				t.Fatal(err)
			}
			calls := 0
			opts := Options{MaxRetries: tc.retries, RetryDelay: time.Millisecond}
			if strings.HasPrefix(tc.name, "dead letter") {
				opts.DeadLetter = func(_ context.Context, batch []SerializedEvent, err error) error {
					if !errors.Is(err, failure) || batch[0].EventID != 1 {
						t.Fatalf("lost failed batch: %v, %v", batch, err)
					}
					if tc.wantErr == rejected {
						return rejected
					}
					cancel()
					return nil
				}
			}
			err := store.RunSubscription(ctx, "test", SubscriptionFilter{}, StartFrom{Kind: StartBeginning}, opts, func(_ context.Context, batch []SerializedEvent) error {
				calls++
				if batch[0].EventID != 1 {
					t.Fatal("batch mutated across retries")
				}
				if tc.name == "retry succeeds" && calls == 2 {
					cancel()
					return nil
				}
				batch[0].EventID = 99
				return failure
			})
			if !errors.Is(err, tc.wantErr) || calls != tc.wantCalls {
				t.Fatalf("calls %d, error %v", calls, err)
			}
			sub, err := engine.GetSubscriptionByName(nil, t.Context(), "test")
			if err != nil || sub.LastEventID != tc.wantCursor {
				t.Fatalf("subscription %+v, error %v", sub, err)
			}
		})
	}
}

func TestEphemeralRetryCancellation(t *testing.T) {
	engine := NewMemoryStorageEngine()
	store := NewEventStore(engine)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if err := engine.WriteState(nil, ctx, []StorageEngineEvent{{Sequence: 1}}, nil); err != nil {
		t.Fatal(err)
	}
	attempts := 0
	err := store.RunEphemeralSubscription(ctx, SubscriptionFilter{}, StartFrom{Kind: StartBeginning}, Options{MaxRetries: 3}, func(context.Context, []SerializedEvent) error {
		attempts++
		if attempts == 2 {
			cancel()
		}
		return errors.New("failure")
	})
	if attempts != 2 || !errors.Is(err, context.Canceled) {
		t.Fatalf("attempts %d, error %v", attempts, err)
	}
}

func TestConcurrentMemoryWriters(t *testing.T) {
	engine := NewMemoryStorageEngine()
	store := NewEventStore(engine)
	r := NewRegistry()
	RegisterStateEvent[registryCreated](r)
	store.SetRegistry(r)
	id, err := store.InContext(t.Context(), func(tx EventStoreContext) (int64, error) {
		a, err := Create[registryAggregate](tx)
		if err != nil {
			return 0, err
		}
		return a.Id, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// Both writers see the same version before either publishes an event.
	var ready sync.WaitGroup
	ready.Add(2)
	results := make(chan error, 2)
	for _, name := range []string{"Alice", "Bob"} {
		go func() {
			results <- store.WithContext(t.Context(), func(tx EventStoreContext) error {
				a, err := Load[registryAggregate](tx, id)
				ready.Done()
				if err != nil {
					return err
				}
				ready.Wait()
				return tx.Apply(a, registryCreated{Name: name})
			})
		}()
	}
	first, second := <-results, <-results
	if first != nil {
		first, second = second, first
	}
	if first != nil || !errors.Is(second, ErrConcurrencyConflict) || len(engine.CapturedEvents) != 1 {
		t.Fatalf("writer results: %v, %v", first, second)
	}
}

func TestDisabledSnapshots(t *testing.T) {
	engine := NewMemoryStorageEngine()
	store := NewEventStore(engine)
	store.SetSnapshotPolicy(SnapshotPolicy{Frequency: 0})
	err := store.WithContext(t.Context(), func(tx EventStoreContext) error {
		a, err := Create[registryAggregate](tx)
		if err != nil {
			return err
		}
		for range 10 {
			if err := tx.Apply(a, NewStateEvent(registryCreated{Name: "Alice"})); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil || len(engine.CapturedSnapshots) != 0 || len(engine.CapturedEvents) != 10 {
		t.Fatalf("unexpected snapshot or write error: %v", err)
	}
}
