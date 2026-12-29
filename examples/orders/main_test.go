package main

import (
	"bytes"
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	evercore "github.com/kernelplex/evercore/base"
)

func TestWorkflow(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	path := filepath.Join(t.TempDir(), "orders.db")
	var out bytes.Buffer
	if err := run(ctx, path, &out); err != nil {
		t.Fatal(err)
	}
	const want = `Notify order 1: placed
Recovered USD order for Alice
Stale payment rejected
Notify order 1: paid
Notify order 1: shipped
After snapshot and replay: shipped
Notify order 2: placed
Order 1: Alice, USD 25.00, shipped
Order 2: Bob, USD 12.00, placed
`
	if out.String() != want {
		t.Fatalf("unexpected workflow output:\n%s", out.String())
	}
	// Confirm the demo actually wrote both snapshots, leaving shipping for replay.
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM snapshots WHERE aggregate_id = 1 AND sequence IN (2,3)").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("expected two snapshots, got %d", count)
	}
}

func TestOrderCommands(t *testing.T) {
	ctx := t.Context()
	s, err := open(filepath.Join(t.TempDir(), "orders.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, cmd := range []PlaceOrder{{" ", 100}, {"Alice", 0}, {"Bob", -1}} {
		if _, err := s.InContext(ctx, cmd.Execute); err == nil {
			t.Fatalf("accepted invalid order %+v", cmd)
		}
	}
	order, err := s.InContext(ctx, PlaceOrder{"Alice", 100}.Execute)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.WithContext(ctx, order.Ship); err == nil {
		t.Fatal("shipped unpaid order")
	}
	if err := s.WithContext(ctx, func(tx evercore.EventStoreContext) error {
		o, err := evercore.Load[Order](tx, order.Id)
		if err != nil {
			return err
		}
		if err := o.Pay(tx); err != nil {
			return err
		}
		return o.Pay(tx)
	}); err == nil {
		t.Fatal("accepted duplicate payment")
	}
	got, err := load(ctx, s, order.Id)
	if err != nil {
		t.Fatal(err)
	}
	if got.Sequence != 2 || got.State.Status != "placed" {
		t.Fatalf("failed transaction changed order: %+v", got)
	}
}
