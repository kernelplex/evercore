package evercore_test

import (
	"errors"
	"testing"
	"time"

	evercore "github.com/kernelplex/evercore/base"
)

type stockState struct {
	Label      string
	Units      int
	LastChange int64
	Reference  string
}
type stock struct {
	evercore.StateAggregate[stockState]
}
type labeled struct{ Label string }
type unitsAdded struct{ Units int }
type stockReset struct{}

func (stockReset) GetEventType() string { return "stockReset" }
func (stockReset) Serialize() string    { return "{}" }

var errInvalidUnits = errors.New("units must be positive")
var _ evercore.StateEventHandler = (*stockState)(nil)

func (s *stockState) HandleEvent(event any, at time.Time, ref string) (bool, error) {
	switch e := event.(type) {
	case unitsAdded:
		if e.Units <= 0 {
			return false, errInvalidUnits
		}
		s.Units += e.Units
	case stockReset:
		s.Units = 0
	default:
		return false, nil
	}
	s.LastChange = at.Unix()
	s.Reference = ref
	return true, nil
}

func TestStateHandlerReplay(t *testing.T) {
	for _, tc := range []struct {
		name      string
		frequency int64
	}{{"full stream", 0}, {"snapshot and tail", 4}} {
		t.Run(tc.name, func(t *testing.T) {
			engine := evercore.NewMemoryStorageEngine()
			store := evercore.NewEventStore(engine)
			store.SetSnapshotPolicy(evercore.SnapshotPolicy{Frequency: tc.frequency})
			r := evercore.NewRegistry()
			evercore.RegisterStateEvent[labeled](r)
			evercore.RegisterStateEvent[unitsAdded](r)
			evercore.RegisterEvent[stockReset](r)
			store.SetRegistry(r)
			ctx := t.Context()
			live, err := store.InContext(ctx, func(tx evercore.EventStoreContext) (*stock, error) {
				a, err := evercore.Create[stock](tx)
				if err != nil {
					return nil, err
				}
				for i, event := range []any{labeled{"widget"}, unitsAdded{10}, stockReset{}, unitsAdded{4}, unitsAdded{3}} {
					if err := tx.Apply(a, event, evercore.WithEventTime(time.Unix(int64(i+1), 0).UTC()), evercore.WithReference("receipt")); err != nil {
						return nil, err
					}
				}
				return a, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			want := stockState{Label: "widget", Units: 7, LastChange: 5, Reference: "receipt"}
			if live.State != want || live.Sequence != 5 {
				t.Fatalf("live: %+v", live)
			}
			if tc.frequency > 0 && len(engine.CapturedSnapshots) != 1 {
				t.Fatal("missing snapshot")
			}
			loaded, err := store.InReadonlyContext(ctx, func(tx evercore.EventStoreReadonlyContext) (*stock, error) {
				return evercore.Load[stock](tx, live.Id)
			})
			if err != nil {
				t.Fatal(err)
			}
			if loaded.State != live.State || loaded.Sequence != live.Sequence || loaded.Id != live.Id {
				t.Fatalf("replay: %+v, live: %+v", loaded, live)
			}
		})
	}
}

func TestStateHandlerErrors(t *testing.T) {
	engine := evercore.NewMemoryStorageEngine()
	store := evercore.NewEventStore(engine)
	r := evercore.NewRegistry()
	evercore.RegisterStateEvent[unitsAdded](r)
	evercore.RegisterEvent[renamed](r)
	store.SetRegistry(r)
	err := store.WithContext(t.Context(), func(tx evercore.EventStoreContext) error {
		a, err := evercore.Create[stock](tx)
		if err != nil {
			return err
		}
		if err := tx.Apply(a, unitsAdded{-1}); !errors.Is(err, errInvalidUnits) {
			t.Fatalf("handler error: %v", err)
		}
		if err := tx.Apply(a, renamed{"unknown"}); !errors.Is(err, evercore.ErrEventStateIsNotAStateEvent) {
			t.Fatalf("unknown event: %v", err)
		}
		if a.Sequence != 0 || a.State != (stockState{}) {
			t.Fatalf("unexpected fallback: %+v", a)
		}
		return nil
	})
	if err != nil || len(engine.CapturedEvents) != 0 {
		t.Fatalf("failed events persisted: %v, %v", engine.CapturedEvents, err)
	}
}

func TestStateHandlerReplayError(t *testing.T) {
	store := evercore.NewEventStore(evercore.NewMemoryStorageEngine())
	r := evercore.NewRegistry()
	evercore.RegisterStateEvent[unitsAdded](r)
	store.SetRegistry(r)
	id, err := store.InContext(t.Context(), func(tx evercore.EventStoreContext) (int64, error) {
		a, err := evercore.Create[stock](tx)
		if err != nil {
			return 0, err
		}
		tx.Publish(&evercore.SerializedEvent{AggregateId: a.Id, Sequence: 1, EventType: "unitsAdded", State: `{"Units":-1}`})
		return a.Id, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := store.InReadonlyContext(t.Context(), func(tx evercore.EventStoreReadonlyContext) (*stock, error) {
		return evercore.Load[stock](tx, id)
	})
	if loaded != nil || !errors.Is(err, errInvalidUnits) {
		t.Fatalf("expected replay to fail: %+v, %v", loaded, err)
	}
}
