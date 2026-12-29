package evercoresqlite

import (
	"context"
	"database/sql"
	"errors"
	"time"

	evercore "github.com/kernelplex/evercore/base"
)

func (s *SqliteStorageEngine) hasMultiEventTypes(ctx context.Context, db DBTX, subscriptionId int64) (bool, error) {
	row := db.QueryRowContext(ctx, `SELECT 1 FROM subscription_event_types WHERE subscription_id = ? LIMIT 1`, subscriptionId)
	var one int
	err := row.Scan(&one)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func (s *SqliteStorageEngine) GetEventsForSubscription(tx evercore.StorageEngineTxInfo, ctx context.Context, sub *evercore.Subscription, limit int) ([]evercore.SerializedEvent, error) {
	db := s.maybeWrapTx(tx)

	var multi bool
	if sub.EventTypeID == nil && sub.ID != 0 {
		var err error
		multi, err = s.hasMultiEventTypes(ctx, db, sub.ID)
		if err != nil {
			return nil, WrapError("failed to check subscription event types", err)
		}
	}

	q := `SELECT e.id, e.aggregate_id, e.sequence, et.name, e.event_time, e.state, e.reference, e.metadata
          FROM events e
          JOIN aggregates a ON a.id = e.aggregate_id
          JOIN event_types et ON et.id = e.event_type_id
          WHERE e.id > ?`
	args := []any{sub.LastEventID}

	if sub.AggregateTypeID != nil {
		q += " AND a.aggregate_type_id = ?"
		args = append(args, *sub.AggregateTypeID)
	}
	if sub.AggregateKey != nil {
		q += " AND a.natural_key = ?"
		args = append(args, *sub.AggregateKey)
	}
	if multi {
		q += " AND e.event_type_id IN (SELECT event_type_id FROM subscription_event_types WHERE subscription_id = ?)"
		args = append(args, sub.ID)
	} else if sub.EventTypeID != nil {
		q += " AND e.event_type_id = ?"
		args = append(args, *sub.EventTypeID)
	}

	q += " ORDER BY e.id ASC LIMIT ?"
	args = append(args, limit)

	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return []evercore.SerializedEvent{}, nil
		}
		return nil, WrapError("failed to query events for subscription", err)
	}
	defer rows.Close()

	results := make([]evercore.SerializedEvent, 0, limit)
	for rows.Next() {
		var event evercore.SerializedEvent
		if err := rows.Scan(&event.EventID, &event.AggregateId, &event.Sequence, &event.EventType, &event.EventTime, &event.State, &event.Reference, &event.Metadata); err != nil {
			return nil, WrapError("failed to scan subscription event", err)
		}
		results = append(results, event)
	}
	if err := rows.Err(); err != nil {
		return nil, WrapError("failed to read subscription events", err)
	}
	return results, nil
}

func (s *SqliteStorageEngine) GetMaxEventId(tx evercore.StorageEngineTxInfo, ctx context.Context) (int64, error) {
	db := s.maybeWrapTx(tx)
	var id sql.NullInt64
	if err := db.QueryRowContext(ctx, `SELECT MAX(id) FROM events`).Scan(&id); err != nil {
		return 0, WrapError("failed to get max event id", err)
	}
	if !id.Valid {
		return 0, nil
	}
	return id.Int64, nil
}

func (s *SqliteStorageEngine) GetFirstEventIdFromTimestamp(tx evercore.StorageEngineTxInfo, ctx context.Context, ts time.Time) (int64, error) {
	db := s.maybeWrapTx(tx)
	var id sql.NullInt64
	if err := db.QueryRowContext(ctx, `SELECT id FROM events WHERE event_time >= ? ORDER BY id ASC LIMIT 1`, ts).Scan(&id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, nil
		}
		return 0, WrapError("failed to get first event id from timestamp", err)
	}
	if !id.Valid {
		return 0, nil
	}
	return id.Int64, nil
}
