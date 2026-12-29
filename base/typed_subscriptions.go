package evercore

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"time"
)

// Event carries the decoded payload and the metadata persisted with it.
type Event[T any] struct {
	ID          int64
	Timestamp   time.Time
	Data        T
	EventType   string
	AggregateID int64
	Sequence    int64
	Reference   string
	Metadata    EventMetadata
}

// Subscribe runs a durable payload handler from the beginning or its saved
// cursor. Use store.Subscribe for cancellation, filters, or retry settings.
func Subscribe[T any](store *EventStore, name string, handler func(context.Context, T) error) error {
	if name == "" {
		return fmt.Errorf("durable subscription name is required")
	}
	return store.Subscribe(context.Background(), name, SubscriptionFilter{}, StartFrom{}, Options{}, handler)
}

// SubscribeEvent is like Subscribe but also provides event metadata.
func SubscribeEvent[T any](store *EventStore, name string, handler func(context.Context, Event[T]) error) error {
	if name == "" {
		return fmt.Errorf("durable subscription name is required")
	}
	return store.SubscribeEvent(context.Background(), name, SubscriptionFilter{}, StartFrom{}, Options{}, handler)
}

// Subscribe delivers a registered state payload or custom event. A nonempty
// name selects a durable subscription. An empty name selects ephemeral delivery.
func (s *EventStore) Subscribe[T any](ctx context.Context, name string, filter SubscriptionFilter, start StartFrom, opts Options, handler func(context.Context, T) error) error {
	if handler == nil {
		return fmt.Errorf("subscription handler is required")
	}
	return s.SubscribeEvent(ctx, name, filter, start, opts, func(ctx context.Context, ev Event[T]) error { return handler(ctx, ev.Data) })
}

// SubscribeEvent delivers events in order using the existing batch runners.
// By default each callback is its own batch. If BatchSize exceeds one, a
// failure retries the entire batch, including earlier successful callbacks.
func (s *EventStore) SubscribeEvent[T any](ctx context.Context, name string, filter SubscriptionFilter, start StartFrom, opts Options, handler func(context.Context, Event[T]) error) error {
	if handler == nil {
		return fmt.Errorf("subscription handler is required")
	}
	if s == nil || s.registry == nil {
		return fmt.Errorf("typed subscriptions require a store registry")
	}
	r := s.registry
	typ := reflect.TypeFor[T]()
	eventName := r.customNames[typ]
	if r.wrappers[typ] != nil {
		if eventName != "" {
			return fmt.Errorf("ambiguous subscription: %v registered as both state payload and custom event", typ)
		}
		eventName = r.names[reflect.TypeFor[StateEvent[T]]()]
	}
	if eventName == "" {
		return fmt.Errorf("unregistered subscription payload %v", typ)
	}
	// A typed subscription follows the payload across persisted versions.
	// A single explicit name selects just that stored version.
	versions := []string{eventName}
	for source, target := range r.targets {
		if target == typ {
			versions = append(versions, r.upcasters[source].name)
		}
	}
	if len(filter.EventTypes) == 0 {
		slices.Sort(versions)
		filter.EventTypes = versions
	} else if len(filter.EventTypes) != 1 || !slices.Contains(versions, filter.EventTypes[0]) {
		return fmt.Errorf("subscription for %v requires one of %q", typ, versions)
	}
	if start.Kind == "" {
		start.Kind = StartBeginning
	}
	if opts.BatchSize <= 0 {
		opts.BatchSize = 1
	}
	deliver := func(ctx context.Context, batch []SerializedEvent) error {
		for _, raw := range batch {
			if err := ctx.Err(); err != nil {
				return err
			}
			if !slices.Contains(filter.EventTypes, raw.EventType) {
				return decodeError(raw, fmt.Errorf("expected one of %q", filter.EventTypes))
			}
			_, decoded, err := r.DecodeEvent(raw)
			if err != nil {
				return err
			}
			var payload any = decoded
			if wrapped, ok := decoded.(StateEvent[T]); ok {
				payload = wrapped.State
			}
			data, ok := payload.(T)
			if !ok {
				return decodeError(raw, fmt.Errorf("expected %v, got %T", typ, payload))
			}
			if typ.Kind() == reflect.Pointer && reflect.ValueOf(data).IsNil() {
				return decodeError(raw, fmt.Errorf("null payload for %v", typ))
			}
			event := Event[T]{
				ID:          raw.EventID,
				Timestamp:   raw.EventTime,
				Data:        data,
				EventType:   raw.EventType,
				AggregateID: raw.AggregateId,
				Sequence:    raw.Sequence,
				Reference:   raw.Reference,
				Metadata:    raw.Metadata,
			}
			if err := handler(ctx, event); err != nil {
				return fmt.Errorf("handle %q event %d: %w", raw.EventType, raw.EventID, err)
			}
		}
		return nil
	}
	if name == "" {
		return s.RunEphemeralSubscription(ctx, filter, start, opts, deliver)
	}
	return s.RunSubscription(ctx, name, filter, start, opts, deliver)
}
