package evercore

import (
	"context"
	"errors"
	"testing"
)

const (
	AggregateTypeUser    = "user"
	AggregateTypeProfile = "profile"
)

const (
	EventTypeCreated = "created"
	EventTypeUpdated = "updated"
)

func TestEventStore(t *testing.T) {
	storage := NewMemoryStorageEngine()
	eventStore := NewEventStore(storage)
	testScenarios := NewEventStoreTestScenarios(eventStore)
	testScenarios.RunScenarios(t)
}

type EventStoreTestScenarios struct {
	iut          *EventStore
	newProfileId int64
}

func NewEventStoreTestScenarios(iut *EventStore) EventStoreTestScenarios {
	return EventStoreTestScenarios{
		iut: iut,
	}
}

func (s *EventStoreTestScenarios) RunScenarios(t *testing.T) {
	t.Run("", s.WarmupWorks)
	t.Run("", s.CreateProfileAggregate)
	t.Run("", s.CreateUserAggregate)
}

func (s *EventStoreTestScenarios) WarmupWorks(t *testing.T) {
	ctx := context.Background()
	s.iut.Warmup(ctx, []string{AggregateTypeProfile}, []string{EventTypeCreated})
}

func (s *EventStoreTestScenarios) CreateProfileAggregate(t *testing.T) {
	ctx := context.Background()
	err := s.iut.WithContext(ctx, func(etx EventStoreContext) error {
		id, err := etx.NewAggregateId(AggregateTypeProfile)
		if err != nil {
			t.Errorf("Failed to create aggregate: %v", err)
			return err
		}
		s.newProfileId = id

		ev := SerializedEvent{
			AggregateId: id,
			EventType:   EventTypeCreated,
			State:       "{}",
			Reference:   "{}",
		}
		etx.Publish(&ev)

		return nil
	})

	if err != nil {
		t.Errorf("Unexpected error: %v", err)
	}
}

func (s *EventStoreTestScenarios) CreateUserAggregate(t *testing.T) {
	ctx := context.Background()
	err := s.iut.WithContext(ctx, func(etx EventStoreContext) error {
		id, err := etx.NewAggregateIdWithKey(AggregateTypeUser, "chavez@example.com")
		if err != nil {
			t.Errorf("Failed to create aggregate: %v", err)
			return err
		}
		s.newProfileId = id

		ev := SerializedEvent{
			AggregateId: id,
			EventType:   EventTypeCreated,
			State:       "{}",
			Reference:   "{}",
		}
		etx.Publish(&ev)
		return nil
	})

	if err != nil {
		t.Errorf("Unexpected error: %v", err)
	}
}

type failingTransactionEngine struct {
	StorageEngine
	err error
}

func (e failingTransactionEngine) GetTransactionInfo() (StorageEngineTxInfo, error) {
	return nil, e.err
}

func TestInContextTransactionFailure(t *testing.T) {
	want := errors.New("transaction unavailable")
	store := NewEventStore(failingTransactionEngine{err: want})
	result, err := store.InContext(t.Context(), func(EventStoreContext) (int, error) {
		t.Fatal("callback ran without a transaction")
		return 1, nil
	})
	if result != 0 || !errors.Is(err, want) {
		t.Fatalf("got (%d, %v), want zero and transaction error", result, err)
	}

	value, err := store.InReadonlyContext(t.Context(), func(EventStoreReadonlyContext) (string, error) {
		return "ok", nil
	})
	if err != nil || value != "ok" {
		t.Fatalf("read-only callback returned (%q, %v)", value, err)
	}
}
