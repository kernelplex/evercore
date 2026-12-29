package evercore

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"sync"
)

// MemoryStorageEngineTransaction reads committed state until its first write.
// A single writer owns a private copy until commit. Readers can still access
// the last committed state, including during a user callback.
type MemoryStorageEngineTransaction struct {
	engine  *MemoryStorageEngine
	mu      sync.Mutex
	pending *memoryState
	closed  bool
}

func (tx *MemoryStorageEngineTransaction) Commit() error   { return tx.finish(true) }
func (tx *MemoryStorageEngineTransaction) Rollback() error { return tx.finish(false) }

func (tx *MemoryStorageEngineTransaction) finish(commit bool) error {
	tx.mu.Lock()
	defer tx.mu.Unlock()
	if tx.closed {
		return sql.ErrTxDone
	}
	tx.closed = true
	if tx.pending != nil {
		e := tx.engine
		if commit {
			e.mu.Lock()
			e.memoryState = *tx.pending
			e.mu.Unlock()
		}
		tx.pending = nil
		<-e.writer
	}
	return nil
}

// The event and snapshot logs are append-only. Only their lengths change
// before commit, so existing entries can be shared with concurrent readers.
func (s memoryState) clone() *memoryState {
	s.AggregateTypes = maps.Clone(s.AggregateTypes)
	s.AggregateTypesInv = maps.Clone(s.AggregateTypesInv)
	s.EventTypes = maps.Clone(s.EventTypes)
	s.EventTypesInv = maps.Clone(s.EventTypesInv)
	s.AggregateToTypeId = maps.Clone(s.AggregateToTypeId)
	s.Aggregates = maps.Clone(s.Aggregates)
	s.AggregateInv = maps.Clone(s.AggregateInv)
	s.Subscriptions = maps.Clone(s.Subscriptions)
	s.SubscriptionByID = maps.Clone(s.SubscriptionByID)
	for name, sub := range s.Subscriptions {
		c := *sub
		s.Subscriptions[name] = &c
		s.SubscriptionByID[c.ID] = &c
	}
	s.SubscriptionEventTypes = maps.Clone(s.SubscriptionEventTypes)
	for id, set := range s.SubscriptionEventTypes {
		s.SubscriptionEventTypes[id] = maps.Clone(set)
	}
	return &s
}

// view returns the appropriate state and a release function for one operation.
func (e *MemoryStorageEngine) view(ctx context.Context, info StorageEngineTxInfo, write bool) (*memoryState, func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if info == nil {
		if write {
			select {
			case e.writer <- struct{}{}:
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			}
			e.mu.Lock()
			return &e.memoryState, func() { e.mu.Unlock(); <-e.writer }, nil
		}
		e.mu.RLock()
		return &e.memoryState, e.mu.RUnlock, nil
	}
	tx, ok := info.(*MemoryStorageEngineTransaction)
	if !ok || tx.engine != e {
		return nil, nil, fmt.Errorf("invalid memory transaction")
	}
	tx.mu.Lock()
	if tx.closed {
		tx.mu.Unlock()
		return nil, nil, sql.ErrTxDone
	}
	if tx.pending == nil && write {
		select {
		case e.writer <- struct{}{}:
		case <-ctx.Done():
			tx.mu.Unlock()
			return nil, nil, ctx.Err()
		}
		e.mu.RLock()
		tx.pending = e.memoryState.clone()
		e.mu.RUnlock()
	}
	if tx.pending != nil {
		return tx.pending, tx.mu.Unlock, nil
	}
	e.mu.RLock()
	return &e.memoryState, func() { e.mu.RUnlock(); tx.mu.Unlock() }, nil
}
