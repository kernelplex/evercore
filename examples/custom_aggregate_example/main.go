package main

import (
	"context"
	"fmt"
	"log"
	"time"

	evercore "github.com/kernelplex/evercore/base"
)

type StockState struct {
	Label string
	Units int
}

type Stock struct {
	evercore.StateAggregate[StockState]
}
type Labeled struct{ Label string }
type UnitsAdded struct{ Units int }

// HandleEvent adds quantities. Other state events use matching-field updates.
func (s *StockState) HandleEvent(event any, _ time.Time, _ string) (bool, error) {
	added, ok := event.(UnitsAdded)
	if !ok {
		return false, nil
	}
	s.Units += added.Units
	return true, nil
}

func main() {
	registry := evercore.NewRegistry()
	evercore.RegisterStateEvent[Labeled](registry)
	evercore.RegisterStateEvent[UnitsAdded](registry)
	store := evercore.NewEventStore(evercore.NewMemoryStorageEngine())
	defer store.Close()
	store.SetRegistry(registry)

	ctx := context.Background()
	live, err := store.InContext(ctx, func(tx evercore.EventStoreContext) (*Stock, error) {
		stock, err := evercore.Create[Stock](tx)
		if err != nil {
			return nil, err
		}
		if err := tx.Apply(stock, Labeled{Label: "Bolts"}); err != nil {
			return nil, err
		}
		for _, units := range []int{4, 3} {
			if err := tx.Apply(stock, UnitsAdded{Units: units}); err != nil {
				return nil, err
			}
		}
		return stock, nil
	})
	if err != nil {
		log.Fatal(err)
	}
	loaded, err := store.InReadonlyContext(ctx, func(tx evercore.EventStoreReadonlyContext) (*Stock, error) {
		return evercore.Load[Stock](tx, live.Id)
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%s: %d units live, %d after replay\n", loaded.State.Label, live.State.Units, loaded.State.Units)
}
