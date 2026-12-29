package evercore

import (
	"context"
	"fmt"
	"maps"
	"sync"
	"time"
)

// Used internally to compare time passed in with zerotime.
var zeroTime time.Time

// EventStore is the main entry point for interacting with the event store.
type EventStore struct {
	registry            *Registry
	snapshots           *SnapshotPolicy
	cacheMu             sync.RWMutex
	storageEngine       StorageEngine
	eventTypeLookup     map[string]int64
	aggregateTypeLookup map[string]int64
}

// Methods for the EventStoreContext uses.
type ContextOwner interface {
	eventRegistry() *Registry
	snapshotFrequency(Aggregate) int64
	newAggregate(stx *EventStoreContextType, aggregateType string) (int64, error)
	newAggregateWithKey(stx *EventStoreContextType, aggregateType string, naturalKey string) (int64, error)
	getAggregateIdByKey(stx *EventStoreContextType, aggregateType string, naturalKey string) (int64, error)
	getAggregateById(stx *EventStoreContextType, aggregateType string, aggregateId int64) (int64, *string, error)
	getOrCreateAggregateByKey(stx *EventStoreContextType, aggregateType string, naturalKey string) (bool, int64, error)
	changeAggregateNaturalKey(stx *EventStoreContextType, aggregateId int64, naturalKey string) error
	loadSnapshot(stx *EventStoreContextType, aggregateId int64) (*Snapshot, error)
	loadEvents(stx *EventStoreContextType, aggregateId int64, afterSequence int64) (EventSlice, error)
}

func NewEventStore(storageEngine StorageEngine) *EventStore {
	var eventStore = EventStore{
		storageEngine:       storageEngine,
		eventTypeLookup:     make(map[string]int64, 0),
		aggregateTypeLookup: make(map[string]int64, 0),
	}
	return &eventStore
}

type readonlyContextFunc func(ctx EventStoreReadonlyContext) error
type readonlyContextFuncReturns[T any] func(ctx EventStoreReadonlyContext) (T, error)
type contextFunc func(ctx EventStoreContext) error
type contextFuncReturns[T any] func(ctx EventStoreContext) (T, error)

// InReadonlyContext runs exec with read-only access to the store.
//
// Deprecated: Use store.InReadonlyContext instead.
func InReadonlyContext[T any](ctx context.Context, store *EventStore, exec readonlyContextFuncReturns[T]) (T, error) {
	return store.InReadonlyContext(ctx, exec)
}

// InContext runs exec in a transaction.
//
// Deprecated: Use store.InContext instead.
func InContext[T any](ctx context.Context, store *EventStore, exec contextFuncReturns[T]) (T, error) {
	return store.InContext(ctx, exec)
}

// InReadonlyContext returns the result of exec without starting a write transaction.
func (store *EventStore) InReadonlyContext[T any](ctx context.Context, exec readonlyContextFuncReturns[T]) (T, error) {
	return exec(newEventStoreReadonlyContextType(store, ctx))
}

// InContext runs exec in a transaction and returns its result.
// It commits only if exec and saving the captured events and snapshots succeed.
func (store *EventStore) InContext[T any](ctx context.Context, exec contextFuncReturns[T]) (T, error) {
	transaction, err := store.storageEngine.GetTransactionInfo()
	if err != nil {
		var result T
		return result, fmt.Errorf("failed to get transaction info in InContext: %w", err)
	}
	defer transaction.Rollback()

	// Initialize the context
	context := newEventStoreContextType(store, ctx, transaction)

	// Execute the callback
	result, err := exec(context)
	if err != nil {
		return result, err
	}

	// Write events to storage engine
	err = store.saveState(context.context, transaction, context.capturedEvents, context.snapshots, context.pendingEvents)
	if err != nil {
		return result, fmt.Errorf("failed to save state in InContext: %w", err)
	}
	err = transaction.Commit()
	if err != nil {
		return result, fmt.Errorf("failed to commit transaction in InContext: %w", err)
	}
	store.cacheTypes(context.pendingAggregates, context.pendingEvents)
	return result, nil
}

// WithReadonlyContext runs exec with read-only access to the store.
func (store *EventStore) WithReadonlyContext(ctx context.Context, exec readonlyContextFunc) error {
	_, err := store.InReadonlyContext(ctx, func(etx EventStoreReadonlyContext) (struct{}, error) {
		return struct{}{}, exec(etx)
	})
	return err
}

// WithContext runs exec in a transaction using the same commit rules as InContext.
func (store *EventStore) WithContext(ctx context.Context, exec contextFunc) error {
	_, err := store.InContext(ctx, func(etx EventStoreContext) (struct{}, error) {
		return struct{}{}, exec(etx)
	})
	return err
}

// This is used at the end of a context to save all the events and snapshots
// that happened during the context.
func (store *EventStore) SaveState(ctx context.Context, tx StorageEngineTxInfo, events EventSlice, snapshots SnapshotSlice) error {

	return store.saveState(ctx, tx, events, snapshots, make(NameIdMap))
}

func (store *EventStore) saveState(ctx context.Context, tx StorageEngineTxInfo, events EventSlice, snapshots SnapshotSlice, pending NameIdMap) error {
	defaults := contextMetadata(ctx)
	var storageEvents = make([]StorageEngineEvent, 0, len(events))
	for _, event := range events {
		eventTypeId, err := store.resolveType(tx, ctx, event.EventType, store.eventTypeLookup, pending, store.storageEngine.GetEventTypeId)
		if err != nil {
			return fmt.Errorf("failed to get event type ID in SaveState: %w", err)
		}

		if event.EventTime == zeroTime {
			event.EventTime = time.Now().UTC()
		}

		storageEvent := StorageEngineEvent{
			AggregateID: event.AggregateId,
			Sequence:    event.Sequence,
			EventTypeID: eventTypeId,
			State:       event.State,
			EventTime:   event.EventTime,
			Reference:   event.Reference,
			Metadata:    defaults.merge(event.Metadata),
		}
		storageEvents = append(storageEvents, storageEvent)
	}

	if policy := store.snapshots; policy != nil && policy.Version != 0 && len(snapshots) > 0 {
		snapshots = append(SnapshotSlice(nil), snapshots...)
		for i := range snapshots {
			snapshots[i].State = policy.encode(snapshots[i].State)
		}
	}
	return store.storageEngine.WriteState(tx, ctx, storageEvents, snapshots)
}

// Warmup pre-loads aggregate and event types into memory to avoid database calls during contexts.
// This is intended to be called during application startup.
//
// Parameters:
//   - knownAggregateTypes: List of aggregate type names to pre-load
//   - knownEventTypes: List of event type names to pre-load
//
// This memoizes the type IDs in an internal map, saving database calls during normal operation.
// Should be called as early as possible in application startup.
func (store *EventStore) Warmup(ctx context.Context, knownAggregateTypes []string, knownEventTypes []string) error {

	tx, err := store.storageEngine.GetTransactionInfo()
	if err != nil {
		return fmt.Errorf("begin warmup: %w", err)
	}
	defer tx.Rollback()
	aggregates, err := store.storageEngine.GetAggregateTypes(tx, ctx)
	if err != nil {
		return fmt.Errorf("load aggregate types: %w", err)
	}
	events, err := store.storageEngine.GetEventTypes(tx, ctx)
	if err != nil {
		return fmt.Errorf("load event types: %w", err)
	}
	a, e := MapNameToId(aggregates), MapNameToId(events)
	for _, name := range knownAggregateTypes {
		if _, err := store.resolveType(tx, ctx, name, store.aggregateTypeLookup, a, store.storageEngine.GetAggregateTypeId); err != nil {
			return err
		}
	}
	for _, name := range knownEventTypes {
		if _, err := store.resolveType(tx, ctx, name, store.eventTypeLookup, e, store.storageEngine.GetEventTypeId); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit warmup: %w", err)
	}
	store.cacheTypes(a, e)
	return nil
}

func (store *EventStore) cacheTypes(aggregates, events NameIdMap) {
	if len(aggregates)+len(events) == 0 {
		return
	}
	store.cacheMu.Lock()
	defer store.cacheMu.Unlock()
	maps.Copy(store.aggregateTypeLookup, aggregates)
	maps.Copy(store.eventTypeLookup, events)
}

// Never hold cacheMu during storage calls. A transactional miss stays local
// until commit, so a rolled-back ID cannot escape into a later transaction.
func (store *EventStore) resolveType(tx StorageEngineTxInfo, ctx context.Context, name string, cache, pending NameIdMap, lookup func(StorageEngineTxInfo, context.Context, string) (int64, error)) (int64, error) {
	if id, ok := pending[name]; ok {
		return id, nil
	}
	store.cacheMu.RLock()
	id, ok := cache[name]
	store.cacheMu.RUnlock()
	if ok {
		return id, nil
	}
	id, err := lookup(tx, ctx, name)
	if err != nil {
		return 0, fmt.Errorf("resolve type %q: %w", name, err)
	}
	if tx == nil {
		store.cacheMu.Lock()
		cache[name] = id
		store.cacheMu.Unlock()
	} else {
		pending[name] = id
	}
	return id, nil
}

func (store *EventStore) aggregateTypeID(ctx context.Context, name string) (int64, error) {
	return store.resolveType(nil, ctx, name, store.aggregateTypeLookup, nil, store.storageEngine.GetAggregateTypeId)
}

func (store *EventStore) eventTypeID(ctx context.Context, name string) (int64, error) {
	return store.resolveType(nil, ctx, name, store.eventTypeLookup, nil, store.storageEngine.GetEventTypeId)
}

func (store *EventStore) aggregateTypeIDFor(stx *EventStoreContextType, name string) (int64, error) {
	lookup := store.storageEngine.GetAggregateTypeId
	if stx.Transaction == nil {
		// GetAggregateTypeId inserts missing names. Read-only contexts must not
		// acquire a write lock when another transaction is creating a type.
		lookup = store.findAggregateType
	}
	return store.resolveType(stx.Transaction, stx.context, name, store.aggregateTypeLookup, stx.pendingAggregates, lookup)
}

func (store *EventStore) findAggregateType(tx StorageEngineTxInfo, ctx context.Context, name string) (int64, error) {
	types, err := store.storageEngine.GetAggregateTypes(tx, ctx)
	if err != nil {
		return 0, err
	}
	for _, typ := range types {
		if typ.Name == name {
			return typ.Id, nil
		}
	}
	return 0, &StorageEngineError{ErrorType: ErrorNotFound, Message: fmt.Sprintf("unknown aggregate type %q", name)}
}

func (store *EventStore) newAggregate(stx *EventStoreContextType, aggregateType string) (int64, error) {

	aggregateTypeId, err := store.aggregateTypeIDFor(stx, aggregateType)
	if err != nil {
		return 0, fmt.Errorf("failed to get aggregate type ID in newAggregate: %w", err)
	}
	return store.storageEngine.NewAggregate(stx.Transaction, stx.context, aggregateTypeId)
}

func (store *EventStore) newAggregateWithKey(stx *EventStoreContextType, aggregateType string, naturalKey string) (int64, error) {
	aggregateTypeId, err := store.aggregateTypeIDFor(stx, aggregateType)
	if err != nil {
		return 0, fmt.Errorf("failed to get aggregate type ID in newAggregateWithKey: %w", err)
	}
	return store.storageEngine.NewAggregateWithKey(stx.Transaction, stx.context, aggregateTypeId, naturalKey)
}

// Retrieves an aggregate id by its natural key instead of its id.
func (store *EventStore) getAggregateIdByKey(stx *EventStoreContextType, aggregateTypeName string, naturalKey string) (int64, error) {
	aggregateTypeId, err := store.aggregateTypeIDFor(stx, aggregateTypeName)
	if err != nil {
		return 0, fmt.Errorf("failed to get aggregate type ID in getAggregateIdByKey: %w", err)
	}

	aggregateId, err := store.storageEngine.GetAggregateByKey(stx.Transaction, stx.context, aggregateTypeId, naturalKey)
	if err != nil {
		return 0, fmt.Errorf("failed to get aggregate by key in getAggregateIdByKey: %w", err)
	}
	return aggregateId, nil
}

func (store *EventStore) getAggregateById(stx *EventStoreContextType, aggregateTypeName string, aggregateId int64) (int64, *string, error) {

	aggregateTypeId, err := store.aggregateTypeIDFor(stx, aggregateTypeName)
	if err != nil {
		return 0, nil, fmt.Errorf("failed to get aggregate type ID in getAggregateById: %w", err)
	}

	id, key, err := store.storageEngine.GetAggregateById(stx.Transaction, stx.context, aggregateTypeId, aggregateId)
	if err != nil {
		return 0, nil, fmt.Errorf("failed to get aggregate by ID in getAggregateById: %w", err)
	}
	return id, key, nil
}

func (store *EventStore) getOrCreateAggregateByKey(stx *EventStoreContextType, aggregateTypeName string, naturalKey string) (bool, int64, error) {

	aggregateTypeId, err := store.aggregateTypeIDFor(stx, aggregateTypeName)
	if err != nil {
		return false, 0, fmt.Errorf("failed to get aggregate type ID in getOrCreateAggregateByKey: %w", err)
	}

	return store.storageEngine.GetOrCreateAggregateByKey(stx.Transaction, stx.context, aggregateTypeId, naturalKey)
}

// z Changes the natural key of an aggregate.
func (store *EventStore) changeAggregateNaturalKey(stx *EventStoreContextType, aggregateId int64, naturalKey string) error {
	return store.storageEngine.ChangeAggregateNaturalKey(stx.Transaction, stx.context, aggregateId, naturalKey)
}

// Retrieves the most recent snapshot for the aggregate.
func (store *EventStore) loadSnapshot(stx *EventStoreContextType, aggregateId int64) (*Snapshot, error) {
	snapshot, err := store.storageEngine.GetSnapshotForAggregate(stx.Transaction, stx.context, aggregateId)
	if err != nil {
		return nil, fmt.Errorf("failed to get snapshot for aggregate in loadSnapshot: %w", err)
	}
	return store.snapshots.restore(snapshot), nil
}

// Using the afterSequence allows us to only pick events going forward from a
// particular sequence.  This is so if we have a snapshot, we only have to load
// events after that snapshot's sequence.
func (store *EventStore) loadEvents(stx *EventStoreContextType, aggregateId int64, afterSequence int64) (EventSlice, error) {
	events, err := store.storageEngine.GetEventsForAggregate(stx.Transaction, stx.context, aggregateId, afterSequence)
	if err != nil {
		return nil, fmt.Errorf("failed to get events for aggregate in loadEvents: %w", err)
	}
	return events, nil
}

// Closes the storage engine.
func (store *EventStore) Close() error {
	return store.storageEngine.Close()
}
