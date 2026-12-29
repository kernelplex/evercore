//go:build !withsqlc

package evercoresqlite

import (
	"context"
	"database/sql"
	"time"

	evercore "github.com/kernelplex/evercore/base"
)

// ---------------- Subscriptions (raw SQL) ----------------

func (s *SqliteStorageEngine) UpsertSubscription(tx evercore.StorageEngineTxInfo, ctx context.Context, name string, aggregateTypeId *int64, eventTypeId *int64, aggregateKey *string, startFrom string, startEventId int64, startTimestamp *time.Time) (int64, error) {
	db := s.maybeWrapTx(tx)
	_, err := db.ExecContext(ctx, `
        INSERT INTO subscriptions (name, aggregate_type_id, event_type_id, aggregate_key, start_from, start_event_id, start_timestamp)
        VALUES (?, ?, ?, ?, ?, ?, ?)
        ON CONFLICT(name) DO UPDATE SET
          aggregate_type_id=excluded.aggregate_type_id,
          event_type_id=excluded.event_type_id,
          aggregate_key=excluded.aggregate_key,
          start_from=excluded.start_from,
          start_event_id=excluded.start_event_id,
          start_timestamp=excluded.start_timestamp,
          updated_at=CURRENT_TIMESTAMP
    `, name, aggregateTypeId, eventTypeId, aggregateKey, startFrom, startEventId, startTimestamp)
	if err != nil {
		return 0, WrapError("failed to upsert subscription", err)
	}
	var id int64
	err = db.QueryRowContext(ctx, `SELECT id FROM subscriptions WHERE name = ?`, name).Scan(&id)
	if err != nil {
		return 0, WrapError("failed to fetch subscription id", err)
	}
	return id, nil
}

func (s *SqliteStorageEngine) AddSubscriptionEventType(tx evercore.StorageEngineTxInfo, ctx context.Context, subscriptionId int64, eventTypeId int64) error {
	db := s.maybeWrapTx(tx)
	_, err := db.ExecContext(ctx, `INSERT OR IGNORE INTO subscription_event_types (subscription_id, event_type_id) VALUES (?, ?)`, subscriptionId, eventTypeId)
	if err != nil {
		return WrapError("failed to add subscription event type", err)
	}
	return nil
}

func (s *SqliteStorageEngine) GetSubscriptionByName(tx evercore.StorageEngineTxInfo, ctx context.Context, name string) (*evercore.Subscription, error) {
	db := s.maybeWrapTx(tx)
	row := db.QueryRowContext(ctx, `
        SELECT id, name, aggregate_type_id, event_type_id, aggregate_key,
               start_from, start_event_id, start_timestamp,
               last_event_id, active, lease_owner, lease_expires_at
        FROM subscriptions WHERE name = ?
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

func (s *SqliteStorageEngine) SetSubscriptionActive(tx evercore.StorageEngineTxInfo, ctx context.Context, id int64, active bool) error {
	db := s.maybeWrapTx(tx)
	_, err := db.ExecContext(ctx, `UPDATE subscriptions SET active = ?, updated_at=CURRENT_TIMESTAMP WHERE id = ?`, active, id)
	if err != nil {
		return WrapError("failed to set subscription active", err)
	}
	return nil
}

func (s *SqliteStorageEngine) ClaimSubscription(tx evercore.StorageEngineTxInfo, ctx context.Context, name string, owner string, lease time.Duration) (bool, error) {
	db := s.maybeWrapTx(tx)
	leaseUntil := time.Now().Add(lease)
	res, err := db.ExecContext(ctx, `
        UPDATE subscriptions
        SET lease_owner = ?, lease_expires_at = ?, updated_at=CURRENT_TIMESTAMP
        WHERE name = ? AND active = 1 AND (lease_owner IS NULL OR lease_expires_at < ?)
    `, owner, leaseUntil, name, time.Now())
	if err != nil {
		return false, WrapError("failed to claim subscription", err)
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

func (s *SqliteStorageEngine) RenewSubscription(tx evercore.StorageEngineTxInfo, ctx context.Context, name string, owner string, lease time.Duration) (bool, error) {
	db := s.maybeWrapTx(tx)
	leaseUntil := time.Now().Add(lease)
	res, err := db.ExecContext(ctx, `
        UPDATE subscriptions
        SET lease_expires_at = ?, updated_at=CURRENT_TIMESTAMP
        WHERE name = ? AND lease_owner = ? AND active = 1
    `, leaseUntil, name, owner)
	if err != nil {
		return false, WrapError("failed to renew subscription", err)
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

func (s *SqliteStorageEngine) ReleaseSubscription(tx evercore.StorageEngineTxInfo, ctx context.Context, name string, owner string) error {
	db := s.maybeWrapTx(tx)
	_, err := db.ExecContext(ctx, `
        UPDATE subscriptions SET lease_owner = NULL, lease_expires_at = NULL, updated_at=CURRENT_TIMESTAMP
        WHERE name = ? AND lease_owner = ?
    `, name, owner)
	if err != nil {
		return WrapError("failed to release subscription", err)
	}
	return nil
}

func (s *SqliteStorageEngine) AdvanceSubscriptionCursor(tx evercore.StorageEngineTxInfo, ctx context.Context, id int64, lastEventId int64) error {
	db := s.maybeWrapTx(tx)
	_, err := db.ExecContext(ctx, `UPDATE subscriptions SET last_event_id = ?, updated_at=CURRENT_TIMESTAMP WHERE id = ?`, lastEventId, id)
	if err != nil {
		return WrapError("failed to advance subscription cursor", err)
	}
	return nil
}
