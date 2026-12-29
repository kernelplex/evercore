package evercore

import (
	"context"
	"fmt"
	"sync"
	"time"
)

const maxKeyLength = 64

// Ephemeral memory storage engine useful for testing without a database.
type MemoryStorageEngine struct {
	writer chan struct{}
	mu     sync.RWMutex
	memoryState
}

type memoryState struct {
	CapturedEvents    []StorageEngineEvent
	CapturedSnapshots []Snapshot

	AggregateTypes     map[string]int64
	AggregateTypesInv  map[int64]string
	EventTypes         map[string]int64
	EventTypesInv      map[int64]string
	CountAggregateType int64
	CountEventTypes    int64
	CountAggregates    int64
	AggregateToTypeId  map[int64]int64
	Aggregates         map[string]int64
	AggregateInv       map[int64]*string

	// Subscriptions (in-memory only)
	Subscriptions          map[string]*Subscription
	SubscriptionByID       map[int64]*Subscription
	SubscriptionEventTypes map[int64]map[int64]bool // subscriptionID -> set(eventTypeID)
	NextSubscriptionID     int64
}

// NewMemoryStorageEngine creates a new in-memory storage engine.
func NewMemoryStorageEngine() *MemoryStorageEngine {
	return &MemoryStorageEngine{
		writer: make(chan struct{}, 1),
		memoryState: memoryState{
			CapturedEvents:         make([]StorageEngineEvent, 0),
			CapturedSnapshots:      make([]Snapshot, 0),
			AggregateTypes:         make(map[string]int64),
			AggregateTypesInv:      make(map[int64]string),
			EventTypes:             make(map[string]int64),
			EventTypesInv:          make(map[int64]string),
			Aggregates:             make(map[string]int64),
			AggregateToTypeId:      make(map[int64]int64),
			AggregateInv:           make(map[int64]*string),
			Subscriptions:          make(map[string]*Subscription),
			SubscriptionByID:       make(map[int64]*Subscription),
			SubscriptionEventTypes: make(map[int64]map[int64]bool),
		},
	}
}

func (stor *MemoryStorageEngine) GetMaxKeyLength() int {
	return maxKeyLength
}

func (stor *MemoryStorageEngine) GetTransactionInfo() (StorageEngineTxInfo, error) {
	return &MemoryStorageEngineTransaction{engine: stor}, nil
}

func (engine *MemoryStorageEngine) GetEventTypeId(tx StorageEngineTxInfo, ctx context.Context, name string) (int64, error) {
	state, release, err := engine.view(ctx, tx, false)
	if err != nil {
		return 0, err
	}
	id, found := state.EventTypes[name]
	release()
	if found {
		return id, nil
	}
	store, done, err := engine.view(ctx, tx, true)
	if err != nil {
		return 0, err
	}
	defer done()

	eventType, exists := store.EventTypes[name]
	if exists {
		return eventType, nil
	}
	store.CountEventTypes++
	store.EventTypes[name] = store.CountEventTypes
	store.EventTypesInv[store.CountEventTypes] = name
	return store.CountEventTypes, nil
}

func (engine *MemoryStorageEngine) GetAggregateTypeId(tx StorageEngineTxInfo, ctx context.Context, name string) (int64, error) {
	state, release, err := engine.view(ctx, tx, false)
	if err != nil {
		return 0, err
	}
	id, found := state.AggregateTypes[name]
	release()
	if found {
		return id, nil
	}
	store, done, err := engine.view(ctx, tx, true)
	if err != nil {
		return 0, err
	}
	defer done()

	aggregateTypeId, exists := store.AggregateTypes[name]
	if exists {
		return aggregateTypeId, nil
	}

	store.CountAggregateType++
	store.AggregateTypes[name] = store.CountAggregateType
	store.AggregateTypesInv[store.CountAggregateType] = name
	return store.CountAggregateType, nil
}

func (engine *MemoryStorageEngine) NewAggregate(tx StorageEngineTxInfo, ctx context.Context, aggregateTypeId int64) (int64, error) {
	store, done, err := engine.view(ctx, tx, true)
	if err != nil {
		return 0, err
	}
	defer done()

	store.CountAggregates++
	store.AggregateInv[store.CountAggregates] = nil
	store.AggregateToTypeId[store.CountAggregates] = aggregateTypeId
	return store.CountAggregates, nil
}

func (engine *MemoryStorageEngine) NewAggregateWithKey(tx StorageEngineTxInfo, ctx context.Context, aggregateTypeId int64, naturalKey string) (int64, error) {
	store, done, err := engine.view(ctx, tx, true)
	if err != nil {
		return 0, err
	}
	defer done()

	if len(naturalKey) > maxKeyLength {
		return 0, ErrorKeyExceedsMaximumLength
	}
	_, exists := store.Aggregates[naturalKey]
	if exists {
		return 0, fmt.Errorf("Duplicate key violation.")

	}
	store.CountAggregates++
	store.Aggregates[naturalKey] = store.CountAggregates
	store.AggregateToTypeId[store.CountAggregates] = aggregateTypeId
	store.AggregateInv[store.CountAggregates] = &naturalKey
	return store.CountAggregates, nil
}

func (engine *MemoryStorageEngine) ChangeAggregateNaturalKey(tx StorageEngineTxInfo, ctx context.Context, aggregateId int64, naturalKey string) error {
	store, done, err := engine.view(ctx, tx, true)
	if err != nil {
		return err
	}
	defer done()

	if len(naturalKey) > maxKeyLength {
		return ErrorKeyExceedsMaximumLength
	}

	// Try to get existing aggregate first
	aggregateKey, exists := store.AggregateInv[aggregateId]
	if !exists {
		return fmt.Errorf("No aggregate exists with Id of %d", aggregateId)
	}

	// Remove the existing key
	if other, ok := store.Aggregates[naturalKey]; ok && other != aggregateId {
		return fmt.Errorf("duplicate natural key %q", naturalKey)
	}
	if aggregateKey != nil {
		delete(store.Aggregates, *aggregateKey)
	}
	delete(store.AggregateInv, aggregateId)

	// Add the new key
	store.Aggregates[naturalKey] = aggregateId
	store.AggregateInv[aggregateId] = &naturalKey

	return nil
}

func (engine *MemoryStorageEngine) GetAggregateById(tx StorageEngineTxInfo, ctx context.Context, aggregateTypeId int64, aggregateId int64) (int64, *string, error) {
	store, done, err := engine.view(ctx, tx, false)
	if err != nil {
		return 0, nil, err
	}
	defer done()

	aggregateKey, exists := store.AggregateInv[aggregateId]
	if !exists {
		return 0, nil, fmt.Errorf("No aggregate exists with Id of %d", aggregateId)
	}
	if store.AggregateToTypeId[aggregateId] != aggregateTypeId {
		return 0, nil, fmt.Errorf("Aggregate exists, but does not match the type")
	}
	return aggregateId, cloneValue(aggregateKey), nil
}

func (engine *MemoryStorageEngine) GetOrCreateAggregateByKey(tx StorageEngineTxInfo, ctx context.Context, aggregateTypeId int64, naturalKey string) (bool, int64, error) {
	store, done, err := engine.view(ctx, tx, true)
	if err != nil {
		return false, 0, err
	}
	defer done()

	if len(naturalKey) > maxKeyLength {
		return false, 0, ErrorKeyExceedsMaximumLength
	}

	// Try to get existing aggregate first
	aggregateId, exists := store.Aggregates[naturalKey]
	if exists {
		if store.AggregateToTypeId[aggregateId] != aggregateTypeId {
			return false, 0, fmt.Errorf("aggregate exists but has different type")
		}
		return false, aggregateId, nil
	}

	// Create new aggregate if not found
	store.CountAggregates++
	store.Aggregates[naturalKey] = store.CountAggregates
	store.AggregateToTypeId[store.CountAggregates] = aggregateTypeId
	store.AggregateInv[store.CountAggregates] = &naturalKey
	return true, store.CountAggregates, nil
}

func (engine *MemoryStorageEngine) GetAggregateByKey(tx StorageEngineTxInfo, ctx context.Context, aggregateTypeId int64, naturalKey string) (int64, error) {
	store, done, err := engine.view(ctx, tx, false)
	if err != nil {
		return 0, err
	}
	defer done()

	aggregateId, exists := store.Aggregates[naturalKey]
	if !exists {
		return 0, fmt.Errorf("No aggregate exists with key of %s", naturalKey)
	}
	if store.AggregateToTypeId[aggregateId] != aggregateTypeId {
		return 0, fmt.Errorf("Aggregate exists, but does not match the type")
	}
	return aggregateId, nil
}

func (engine *MemoryStorageEngine) GetAggregateTypes(tx StorageEngineTxInfo, ctx context.Context) ([]IdNamePair, error) {
	store, done, err := engine.view(ctx, tx, false)
	if err != nil {
		return nil, err
	}
	defer done()

	aggregateTypes := make([]IdNamePair, 0, len(store.AggregateTypes))
	for name, id := range store.AggregateTypes {
		current := IdNamePair{
			Id:   id,
			Name: name,
		}
		aggregateTypes = append(aggregateTypes, current)
	}
	return aggregateTypes, nil
}

func (engine *MemoryStorageEngine) GetEventTypes(tx StorageEngineTxInfo, ctx context.Context) ([]IdNamePair, error) {
	store, done, err := engine.view(ctx, tx, false)
	if err != nil {
		return nil, err
	}
	defer done()

	eventTypes := make([]IdNamePair, 0, len(store.EventTypes))
	for name, id := range store.EventTypes {
		current := IdNamePair{
			Id:   id,
			Name: name,
		}
		eventTypes = append(eventTypes, current)
	}
	return eventTypes, nil
}

func (engine *MemoryStorageEngine) GetSnapshotForAggregate(tx StorageEngineTxInfo, ctx context.Context, aggregateId int64) (*Snapshot, error) {
	store, done, err := engine.view(ctx, tx, false)
	if err != nil {
		return nil, err
	}
	defer done()

	for i := len(store.CapturedSnapshots) - 1; i >= 0; i-- {
		if store.CapturedSnapshots[i].AggregateId == aggregateId {
			snap := store.CapturedSnapshots[i]
			return &snap, nil
		}
	}
	return nil, nil
}

func (engine *MemoryStorageEngine) GetEventsForAggregate(tx StorageEngineTxInfo, ctx context.Context, aggregateId int64, afterSequence int64) ([]SerializedEvent, error) {
	store, done, err := engine.view(ctx, tx, false)
	if err != nil {
		return nil, err
	}
	defer done()

	aggregateEvents := make([]SerializedEvent, 0, 10)
	for idx, storageEvent := range store.CapturedEvents {
		if storageEvent.AggregateID == aggregateId && storageEvent.Sequence > afterSequence {
			event := SerializedEvent{
				EventID:     int64(idx + 1),
				AggregateId: aggregateId,
				EventType:   store.EventTypesInv[storageEvent.EventTypeID],
				Sequence:    storageEvent.Sequence,
				State:       storageEvent.State,
				Reference:   storageEvent.Reference,
				EventTime:   storageEvent.EventTime,
				Metadata:    storageEvent.Metadata.clone(),
			}
			aggregateEvents = append(aggregateEvents, event)
		}
	}
	return aggregateEvents, nil
}

func (engine *MemoryStorageEngine) WriteState(tx StorageEngineTxInfo, ctx context.Context, events []StorageEngineEvent, snapshot SnapshotSlice) error {
	if len(events) == 0 && len(snapshot) == 0 {
		return ctx.Err()
	}
	store, done, err := engine.view(ctx, tx, true)
	if err != nil {
		return err
	}
	defer done()

	// Check the entire batch before publishing any part of it.
	seen := make(map[[2]int64]bool, len(events))
	for _, event := range events {
		key := [2]int64{event.AggregateID, event.Sequence}
		if seen[key] {
			return sequenceConflict(event)
		}
		seen[key] = true
	}
	for _, old := range store.CapturedEvents {
		if seen[[2]int64{old.AggregateID, old.Sequence}] {
			return sequenceConflict(old)
		}
	}
	for _, event := range events {
		event.Metadata = event.Metadata.clone()
		store.CapturedEvents = append(store.CapturedEvents, event)
	}
	store.CapturedSnapshots = append(store.CapturedSnapshots, snapshot...)
	return nil
}

func (store *MemoryStorageEngine) Close() error {
	// Nothing to do
	return nil
}

// ---------------- Subscriptions (memory) ----------------

func (engine *MemoryStorageEngine) UpsertSubscription(tx StorageEngineTxInfo, ctx context.Context, name string, aggregateTypeId *int64, eventTypeId *int64, aggregateKey *string, startFrom string, startEventId int64, startTimestamp *time.Time) (int64, error) {
	aggregateTypeId = cloneValue(aggregateTypeId)
	eventTypeId = cloneValue(eventTypeId)
	aggregateKey = cloneValue(aggregateKey)
	startTimestamp = cloneValue(startTimestamp)
	store, done, err := engine.view(ctx, tx, true)
	if err != nil {
		return 0, err
	}
	defer done()

	if s, ok := store.Subscriptions[name]; ok {
		s.AggregateTypeID = aggregateTypeId
		s.EventTypeID = eventTypeId
		s.AggregateKey = aggregateKey
		s.StartFrom = startFrom
		s.StartEventID = startEventId
		s.StartTimestamp = startTimestamp
		return s.ID, nil
	}
	store.NextSubscriptionID++
	sub := &Subscription{
		ID:              store.NextSubscriptionID,
		Name:            name,
		AggregateTypeID: aggregateTypeId,
		EventTypeID:     eventTypeId,
		AggregateKey:    aggregateKey,
		StartFrom:       startFrom,
		StartEventID:    startEventId,
		StartTimestamp:  startTimestamp,
		LastEventID:     0,
		Active:          true,
		LeaseOwner:      nil,
		LeaseExpiresAt:  nil,
	}
	store.Subscriptions[name] = sub
	store.SubscriptionByID[sub.ID] = sub
	return sub.ID, nil
}

func (engine *MemoryStorageEngine) AddSubscriptionEventType(tx StorageEngineTxInfo, ctx context.Context, subscriptionId int64, eventTypeId int64) error {
	store, done, err := engine.view(ctx, tx, true)
	if err != nil {
		return err
	}
	defer done()

	set, ok := store.SubscriptionEventTypes[subscriptionId]
	if !ok {
		set = make(map[int64]bool)
		store.SubscriptionEventTypes[subscriptionId] = set
	}
	set[eventTypeId] = true
	return nil
}

func (engine *MemoryStorageEngine) GetSubscriptionByName(tx StorageEngineTxInfo, ctx context.Context, name string) (*Subscription, error) {
	store, done, err := engine.view(ctx, tx, false)
	if err != nil {
		return nil, err
	}
	defer done()

	s, ok := store.Subscriptions[name]
	if !ok {
		return nil, fmt.Errorf("subscription not found")
	}
	// return a copy to prevent accidental mutation
	c := *s
	c.AggregateTypeID = cloneValue(c.AggregateTypeID)
	c.EventTypeID = cloneValue(c.EventTypeID)
	c.AggregateKey = cloneValue(c.AggregateKey)
	c.StartTimestamp = cloneValue(c.StartTimestamp)
	c.LeaseOwner = cloneValue(c.LeaseOwner)
	c.LeaseExpiresAt = cloneValue(c.LeaseExpiresAt)
	return &c, nil
}

func (engine *MemoryStorageEngine) SetSubscriptionActive(tx StorageEngineTxInfo, ctx context.Context, id int64, active bool) error {
	store, done, err := engine.view(ctx, tx, true)
	if err != nil {
		return err
	}
	defer done()

	s, ok := store.SubscriptionByID[id]
	if !ok {
		return fmt.Errorf("subscription not found")
	}
	s.Active = active
	return nil
}

func (engine *MemoryStorageEngine) ClaimSubscription(tx StorageEngineTxInfo, ctx context.Context, name string, owner string, lease time.Duration) (bool, error) {
	store, done, err := engine.view(ctx, tx, true)
	if err != nil {
		return false, err
	}
	defer done()

	s, ok := store.Subscriptions[name]
	if !ok || !s.Active {
		return false, nil
	}
	now := time.Now()
	if s.LeaseOwner == nil || s.LeaseExpiresAt == nil || s.LeaseExpiresAt.Before(now) {
		s.LeaseOwner = &owner
		exp := now.Add(lease)
		s.LeaseExpiresAt = &exp
		return true, nil
	}
	return false, nil
}

func (engine *MemoryStorageEngine) RenewSubscription(tx StorageEngineTxInfo, ctx context.Context, name string, owner string, lease time.Duration) (bool, error) {
	store, done, err := engine.view(ctx, tx, true)
	if err != nil {
		return false, err
	}
	defer done()

	s, ok := store.Subscriptions[name]
	if !ok || !s.Active || s.LeaseOwner == nil || *s.LeaseOwner != owner {
		return false, nil
	}
	exp := time.Now().Add(lease)
	s.LeaseExpiresAt = &exp
	return true, nil
}

func (engine *MemoryStorageEngine) ReleaseSubscription(tx StorageEngineTxInfo, ctx context.Context, name string, owner string) error {
	store, done, err := engine.view(ctx, tx, true)
	if err != nil {
		return err
	}
	defer done()

	s, ok := store.Subscriptions[name]
	if !ok || s.LeaseOwner == nil || *s.LeaseOwner != owner {
		return nil
	}
	s.LeaseOwner = nil
	s.LeaseExpiresAt = nil
	return nil
}

func (engine *MemoryStorageEngine) GetEventsForSubscription(tx StorageEngineTxInfo, ctx context.Context, sub *Subscription, limit int) ([]SerializedEvent, error) {
	store, done, err := engine.view(ctx, tx, false)
	if err != nil {
		return nil, err
	}
	defer done()

	results := make([]SerializedEvent, 0, limit)
	haveMulti := false
	if set, ok := store.SubscriptionEventTypes[sub.ID]; ok && len(set) > 0 {
		haveMulti = true
	}
	// EventID is 1-based index into CapturedEvents
	for idx, e := range store.CapturedEvents {
		id := int64(idx + 1)
		if id <= sub.LastEventID {
			continue
		}
		if sub.AggregateTypeID != nil {
			if store.AggregateToTypeId[e.AggregateID] != *sub.AggregateTypeID {
				continue
			}
		}
		if sub.AggregateKey != nil {
			key, ok := store.AggregateInv[e.AggregateID]
			if !ok || key == nil || *key != *sub.AggregateKey {
				continue
			}
		}
		if haveMulti && sub.EventTypeID == nil {
			if !store.SubscriptionEventTypes[sub.ID][e.EventTypeID] {
				continue
			}
		} else if sub.EventTypeID != nil {
			if e.EventTypeID != *sub.EventTypeID {
				continue
			}
		}
		results = append(results, SerializedEvent{
			EventID:     id,
			AggregateId: e.AggregateID,
			EventType:   store.EventTypesInv[e.EventTypeID],
			State:       e.State,
			Sequence:    e.Sequence,
			Reference:   e.Reference,
			EventTime:   e.EventTime,
			Metadata:    e.Metadata.clone(),
		})
		if len(results) >= limit {
			break
		}
	}
	return results, nil
}

func (engine *MemoryStorageEngine) AdvanceSubscriptionCursor(tx StorageEngineTxInfo, ctx context.Context, id int64, lastEventId int64) error {
	store, done, err := engine.view(ctx, tx, true)
	if err != nil {
		return err
	}
	defer done()

	s, ok := store.SubscriptionByID[id]
	if !ok {
		return fmt.Errorf("subscription not found")
	}
	s.LastEventID = lastEventId
	return nil
}

func (engine *MemoryStorageEngine) GetMaxEventId(tx StorageEngineTxInfo, ctx context.Context) (int64, error) {
	store, done, err := engine.view(ctx, tx, false)
	if err != nil {
		return 0, err
	}
	defer done()

	return int64(len(store.CapturedEvents)), nil
}

func (engine *MemoryStorageEngine) GetFirstEventIdFromTimestamp(tx StorageEngineTxInfo, ctx context.Context, ts time.Time) (int64, error) {
	store, done, err := engine.view(ctx, tx, false)
	if err != nil {
		return 0, err
	}
	defer done()

	for idx, e := range store.CapturedEvents {
		if e.EventTime.After(ts) || e.EventTime.Equal(ts) {
			return int64(idx + 1), nil
		}
	}
	return 0, nil
}

func cloneValue[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
