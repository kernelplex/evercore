//go:build !withsqlc

package evercorepostgres

import (
	"context"
	"database/sql"
	"time"

	evercore "github.com/kernelplex/evercore/base"
)

// ---------------- Subscriptions (raw SQL) ----------------

func (s *PostgresStorageEngine) UpsertSubscription(tx evercore.StorageEngineTxInfo, ctx context.Context, name string, aggregateTypeId *int64, eventTypeId *int64, aggregateKey *string, startFrom string, startEventId int64, startTimestamp *time.Time) (int64, error) {
	db := s.maybeWrapTx(tx)
	_, err := db.ExecContext(ctx, `
        INSERT INTO subscriptions (name, aggregate_type_id, event_type_id, aggregate_key, start_from, start_event_id, start_timestamp)
        VALUES ($1, $2, $3, $4, $5, $6, $7)
        ON CONFLICT(name) DO UPDATE SET
          aggregate_type_id=EXCLUDED.aggregate_type_id,
          event_type_id=EXCLUDED.event_type_id,
          aggregate_key=EXCLUDED.aggregate_key,
          start_from=EXCLUDED.start_from,
          start_event_id=EXCLUDED.start_event_id,
          start_timestamp=EXCLUDED.start_timestamp,
          updated_at=now()
    `, name, aggregateTypeId, eventTypeId, aggregateKey, startFrom, startEventId, startTimestamp)
	if err != nil {
		return 0, WrapError("failed to upsert subscription", err)
	}
	var id int64
	if err := db.QueryRowContext(ctx, `SELECT id FROM subscriptions WHERE name = $1`, name).Scan(&id); err != nil {
		return 0, WrapError("failed to fetch subscription id", err)
	}
	return id, nil
}

func (s *PostgresStorageEngine) AddSubscriptionEventType(tx evercore.StorageEngineTxInfo, ctx context.Context, subscriptionId int64, eventTypeId int64) error {
	db := s.maybeWrapTx(tx)
	_, err := db.ExecContext(ctx, `INSERT INTO subscription_event_types (subscription_id, event_type_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, subscriptionId, eventTypeId)
	if err != nil {
		return WrapError("failed to add subscription event type", err)
	}
	return nil
}

func (s *PostgresStorageEngine) GetSubscriptionByName(tx evercore.StorageEngineTxInfo, ctx context.Context, name string) (*evercore.Subscription, error) {
	db := s.maybeWrapTx(tx)
	row := db.QueryRowContext(ctx, `
        SELECT id, name, aggregate_type_id, event_type_id, aggregate_key,
               start_from, start_event_id, start_timestamp,
               last_event_id, active, lease_owner, lease_expires_at
        FROM subscriptions WHERE name = $1
    `, name)

	var sub evercore.Subscription
	var aggTypeId sql.NullInt64
	var evtTypeId sql.NullInt64
	var aggKey sql.NullString
	var startTs sql.NullTime
	var leaseOwner sql.NullString
	var leaseExp sql.NullTime

	if err := row.Scan(&sub.ID, &sub.Name, &aggTypeId, &evtTypeId, &aggKey, &sub.StartFrom, &sub.StartEventID, &startTs, &sub.LastEventID, &sub.Active, &leaseOwner, &leaseExp); err != nil {
		return nil, WrapError("failed to get subscription", err)
	}
	if aggTypeId.Valid {
		v := aggTypeId.Int64
		sub.AggregateTypeID = &v
	}
	if evtTypeId.Valid {
		v := evtTypeId.Int64
		sub.EventTypeID = &v
	}
	if aggKey.Valid {
		v := aggKey.String
		sub.AggregateKey = &v
	}
	if startTs.Valid {
		v := startTs.Time
		sub.StartTimestamp = &v
	}
	if leaseOwner.Valid {
		v := leaseOwner.String
		sub.LeaseOwner = &v
	}
	if leaseExp.Valid {
		v := leaseExp.Time
		sub.LeaseExpiresAt = &v
	}
	return &sub, nil
}

func (s *PostgresStorageEngine) SetSubscriptionActive(tx evercore.StorageEngineTxInfo, ctx context.Context, id int64, active bool) error {
	db := s.maybeWrapTx(tx)
	_, err := db.ExecContext(ctx, `UPDATE subscriptions SET active = $1, updated_at=now() WHERE id = $2`, active, id)
	if err != nil {
		return WrapError("failed to set subscription active", err)
	}
	return nil
}

func (s *PostgresStorageEngine) ClaimSubscription(tx evercore.StorageEngineTxInfo, ctx context.Context, name string, owner string, lease time.Duration) (bool, error) {
	db := s.maybeWrapTx(tx)
	leaseUntil := time.Now().Add(lease)
	res, err := db.ExecContext(ctx, `
        UPDATE subscriptions
        SET lease_owner = $1, lease_expires_at = $2, updated_at=now()
        WHERE name = $3 AND active = TRUE AND (lease_owner IS NULL OR lease_expires_at < $4)
    `, owner, leaseUntil, name, time.Now())
	if err != nil {
		return false, WrapError("failed to claim subscription", err)
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

func (s *PostgresStorageEngine) RenewSubscription(tx evercore.StorageEngineTxInfo, ctx context.Context, name string, owner string, lease time.Duration) (bool, error) {
	db := s.maybeWrapTx(tx)
	leaseUntil := time.Now().Add(lease)
	res, err := db.ExecContext(ctx, `
        UPDATE subscriptions
        SET lease_expires_at = $1, updated_at=now()
        WHERE name = $2 AND lease_owner = $3 AND active = TRUE
    `, leaseUntil, name, owner)
	if err != nil {
		return false, WrapError("failed to renew subscription", err)
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

func (s *PostgresStorageEngine) ReleaseSubscription(tx evercore.StorageEngineTxInfo, ctx context.Context, name string, owner string) error {
	db := s.maybeWrapTx(tx)
	_, err := db.ExecContext(ctx, `
        UPDATE subscriptions SET lease_owner = NULL, lease_expires_at = NULL, updated_at=now()
        WHERE name = $1 AND lease_owner = $2
    `, name, owner)
	if err != nil {
		return WrapError("failed to release subscription", err)
	}
	return nil
}

func (s *PostgresStorageEngine) AdvanceSubscriptionCursor(tx evercore.StorageEngineTxInfo, ctx context.Context, id int64, lastEventId int64) error {
	db := s.maybeWrapTx(tx)
	_, err := db.ExecContext(ctx, `UPDATE subscriptions SET last_event_id = $1, updated_at=now() WHERE id = $2`, lastEventId, id)
	if err != nil {
		return WrapError("failed to advance subscription cursor", err)
	}
	return nil
}
