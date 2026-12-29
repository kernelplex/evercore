package main

import (
	"errors"
	"strings"

	evercore "github.com/kernelplex/evercore/base"
)

type OrderState struct {
	Customer   string
	TotalCents int64
	Currency   string
	Status     string
}
type Order struct {
	evercore.StateAggregate[OrderState]
}

type OrderOpenedV1 struct {
	Customer   string
	TotalCents int64
}
type OrderOpened struct {
	Customer   string
	TotalCents int64
	Currency   string
}
type StatusChanged struct{ Status string }

func registry(legacy bool) (*evercore.Registry, error) {
	r := evercore.NewRegistry()
	evercore.RegisterAggregate[Order](r)
	evercore.RegisterStateEventAs[StatusChanged](r, "order.status.v1")
	if legacy {
		evercore.RegisterStateEventAs[OrderOpenedV1](r, "order.opened.v1")
	} else {
		evercore.RegisterStateEventAs[OrderOpened](r, "order.opened.v2")
		evercore.RegisterUpcaster(r, "order.opened.v1", func(old OrderOpenedV1) (OrderOpened, error) {
			// The first release only accepted USD.
			return OrderOpened{Customer: old.Customer, TotalCents: old.TotalCents, Currency: "USD"}, nil
		})
	}
	return r, r.Validate()
}

type PlaceOrder struct {
	Customer   string
	TotalCents int64
}

func (cmd PlaceOrder) Execute(tx evercore.EventStoreContext) (*Order, error) {
	if strings.TrimSpace(cmd.Customer) == "" || cmd.TotalCents <= 0 {
		return nil, errors.New("a customer and positive order total are required")
	}
	order, err := evercore.Create[Order](tx)
	if err != nil {
		return nil, err
	}
	if err := tx.Apply(order, OrderOpened{Customer: cmd.Customer, TotalCents: cmd.TotalCents, Currency: "USD"}); err != nil {
		return nil, err
	}
	return order, tx.Apply(order, StatusChanged{"placed"})
}

func (o *Order) Pay(tx evercore.EventStoreContext) error {
	if o.State.Status != "placed" {
		return errors.New("only placed orders can be paid")
	}
	return tx.Apply(o, StatusChanged{"paid"})
}

func (o *Order) Ship(tx evercore.EventStoreContext) error {
	if o.State.Status != "paid" {
		return errors.New("payment required before shipping")
	}
	return tx.Apply(o, StatusChanged{"shipped"})
}
