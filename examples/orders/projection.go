package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"

	evercore "github.com/kernelplex/evercore/base"
)

type Summary struct {
	Customer   string
	TotalCents int64
	Currency   string
	Status     string
}

// Rebuild an in-memory read model from the beginning, independently of notifications.
func project(ctx context.Context, s *evercore.EventStore, lastID int64, out io.Writer) error {
	r, err := registry(false)
	if err != nil {
		return err
	}
	rows := map[int64]Summary{}
	child, stop := context.WithCancel(ctx)
	defer stop()
	err = s.RunEphemeralSubscription(child, evercore.SubscriptionFilter{AggregateType: (&Order{}).GetAggregateType()}, evercore.StartFrom{Kind: evercore.StartBeginning}, evercore.Options{},
		func(_ context.Context, batch []evercore.SerializedEvent) error {
			for _, raw := range batch {
				_, event, err := r.DecodeEvent(raw)
				if err != nil {
					return err
				}
				row := rows[raw.AggregateId]
				switch e := event.(type) {
				case evercore.StateEvent[OrderOpened]:
					row = Summary{Customer: e.State.Customer, TotalCents: e.State.TotalCents, Currency: e.State.Currency}
				case evercore.StateEvent[StatusChanged]:
					row.Status = e.State.Status
				default:
					return fmt.Errorf("unexpected event %T", event)
				}
				rows[raw.AggregateId] = row
				if raw.AggregateId == lastID && row.Status == "placed" {
					stop()
				}
			}
			return nil
		})
	if !errors.Is(err, context.Canceled) {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	for _, id := range slices.Sorted(maps.Keys(rows)) {
		row := rows[id]
		fmt.Fprintf(out, "Order %d: %s, %s %d.%02d, %s\n", id, row.Customer, row.Currency, row.TotalCents/100, row.TotalCents%100, row.Status)
	}
	return nil
}
