//go:build withsqlc

package evercorepostgres

import (
	"context"
	"database/sql"
	"time"

	evercore "github.com/kernelplex/evercore/base"
)

// ---------------- Subscriptions (sqlc) ----------------

func (s *PostgresStorageEngine) UpsertSubscription(tx evercore.StorageEngineTxInfo, ctx context.Context, name string, aggregateTypeId *int64, eventTypeId *int64, aggregateKey *string, startFrom string, startEventId int64, startTimestamp *time.Time) (int64, error) {
	db := s.maybeWrapTx(tx)
	q := New(db)
	id, err := q.UpsertSubscription(ctx, UpsertSubscriptionParams{
		Name:            name,
		AggregateTypeID: sql.NullInt64{Int64: valueOrZero(aggregateTypeId), Valid: aggregateTypeId != nil},
		EventTypeID:     sql.NullInt64{Int64: valueOrZero(eventTypeId), Valid: eventTypeId != nil},
		AggregateKey:    sql.NullString{String: valueOrEmpty(aggregateKey), Valid: aggregateKey != nil},
		StartFrom:       startFrom,
		StartEventID:    startEventId,
		StartTimestamp:  sql.NullTime{Time: valueOrZeroTime(startTimestamp), Valid: startTimestamp != nil},
	})
	if err != nil {
		return 0, WrapError("failed to upsert subscription", err)
	}
	return id, nil
}

func (s *PostgresStorageEngine) AddSubscriptionEventType(tx evercore.StorageEngineTxInfo, ctx context.Context, subscriptionId int64, eventTypeId int64) error {
	db := s.maybeWrapTx(tx)
	q := New(db)
	if err := q.AddSubscriptionEventType(ctx, AddSubscriptionEventTypeParams{SubscriptionID: subscriptionId, EventTypeID: eventTypeId}); err != nil {
		return WrapError("failed to add subscription event type", err)
	}
	return nil
}

func (s *PostgresStorageEngine) GetSubscriptionByName(tx evercore.StorageEngineTxInfo, ctx context.Context, name string) (*evercore.Subscription, error) {
	db := s.maybeWrapTx(tx)
	q := New(db)
	row, err := q.GetSubscriptionByName(ctx, name)
	if err != nil {
		return nil, WrapError("failed to get subscription", err)
	}
	sub := toBaseSubscription(row)
	return &sub, nil
}

func (s *PostgresStorageEngine) SetSubscriptionActive(tx evercore.StorageEngineTxInfo, ctx context.Context, id int64, active bool) error {
	db := s.maybeWrapTx(tx)
	q := New(db)
	if err := q.SetSubscriptionActive(ctx, SetSubscriptionActiveParams{ID: id, Active: active}); err != nil {
		return WrapError("failed to set subscription active", err)
	}
	return nil
}

func (s *PostgresStorageEngine) ClaimSubscription(tx evercore.StorageEngineTxInfo, ctx context.Context, name string, owner string, lease time.Duration) (bool, error) {
	db := s.maybeWrapTx(tx)
	q := New(db)
	n, err := q.ClaimSubscription(ctx, ClaimSubscriptionParams{Name: name, Owner: sql.NullString{String: owner, Valid: true}, LeaseExpiresAt: sql.NullTime{Time: time.Now().Add(lease), Valid: true}, Now: sql.NullTime{Time: time.Now(), Valid: true}})
	if err != nil {
		return false, WrapError("failed to claim subscription", err)
	}
	return n == 1, nil
}

func (s *PostgresStorageEngine) RenewSubscription(tx evercore.StorageEngineTxInfo, ctx context.Context, name string, owner string, lease time.Duration) (bool, error) {
	db := s.maybeWrapTx(tx)
	q := New(db)
	n, err := q.RenewSubscription(ctx, RenewSubscriptionParams{Name: name, Owner: sql.NullString{String: owner, Valid: true}, LeaseExpiresAt: sql.NullTime{Time: time.Now().Add(lease), Valid: true}})
	if err != nil {
		return false, WrapError("failed to renew subscription", err)
	}
	return n == 1, nil
}

func (s *PostgresStorageEngine) ReleaseSubscription(tx evercore.StorageEngineTxInfo, ctx context.Context, name string, owner string) error {
	db := s.maybeWrapTx(tx)
	q := New(db)
	if err := q.ReleaseSubscription(ctx, ReleaseSubscriptionParams{Name: name, Owner: sql.NullString{String: owner, Valid: true}}); err != nil {
		return WrapError("failed to release subscription", err)
	}
	return nil
}

func (s *PostgresStorageEngine) AdvanceSubscriptionCursor(tx evercore.StorageEngineTxInfo, ctx context.Context, id int64, lastEventId int64) error {
	db := s.maybeWrapTx(tx)
	q := New(db)
	if err := q.AdvanceSubscriptionCursor(ctx, AdvanceSubscriptionCursorParams{ID: id, LastEventID: lastEventId}); err != nil {
		return WrapError("failed to advance subscription cursor", err)
	}
	return nil
}

// helpers
func valueOrZero(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}
func valueOrEmpty(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
func valueOrZeroTime(p *time.Time) time.Time {
	if p == nil {
		return time.Time{}
	}
	return *p
}

func toBaseSubscription(row GetSubscriptionByNameRow) evercore.Subscription {
	sub := evercore.Subscription{ID: row.ID, Name: row.Name, StartFrom: row.StartFrom, StartEventID: row.StartEventID, LastEventID: row.LastEventID, Active: row.Active}
	if row.AggregateTypeID.Valid {
		v := row.AggregateTypeID.Int64
		sub.AggregateTypeID = &v
	}
	if row.EventTypeID.Valid {
		v := row.EventTypeID.Int64
		sub.EventTypeID = &v
	}
	if row.AggregateKey.Valid {
		v := row.AggregateKey.String
		sub.AggregateKey = &v
	}
	if row.StartTimestamp.Valid {
		v := row.StartTimestamp.Time
		sub.StartTimestamp = &v
	}
	if row.LeaseOwner.Valid {
		v := row.LeaseOwner.String
		sub.LeaseOwner = &v
	}
	if row.LeaseExpiresAt.Valid {
		v := row.LeaseExpiresAt.Time
		sub.LeaseExpiresAt = &v
	}
	return sub
}
