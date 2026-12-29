package evercore

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
)

// Registry maps persisted event names to Go types. Finish registration before
// sharing a registry between goroutines. Conflicting registrations panic.
type Registry struct {
	decoders   map[string]EventDecoder
	wrappers   map[reflect.Type]func(any) EventState
	names      map[reflect.Type]string
	aggregates map[string]reflect.Type
}

// NewRegistry creates an empty registry for an application or test.
func NewRegistry() *Registry {
	return &Registry{
		decoders:   make(map[string]EventDecoder),
		wrappers:   make(map[reflect.Type]func(any) EventState),
		names:      make(map[reflect.Type]string),
		aggregates: make(map[string]reflect.Type),
	}
}

// RegisterAggregate records the stream name for Warmup. For aggregate structs
// GetAggregateType must be callable on a pointer to the zero value.
func RegisterAggregate[T any](r *Registry) {
	t := reflect.TypeFor[T]()
	name := t.Name()
	if agg, ok := any(new(T)).(interface{ GetAggregateType() string }); ok {
		name = agg.GetAggregateType()
	}
	if strings.TrimSpace(name) == "" || r.aggregates[name] != nil {
		panic(fmt.Sprintf("evercore: invalid or duplicate aggregate name %q", name))
	}
	r.aggregates[name] = t
}

// RegisterStateEvent registers a payload wrapped by NewStateEvent.
func RegisterStateEvent[T any](r *Registry) {
	RegisterStateEventAs[T](r, reflect.TypeFor[T]().Name())
}

// RegisterStateEventAs uses name for both ApplyEventTo and replay.
func RegisterStateEventAs[T any](r *Registry, name string) {
	registerDecoder(r, name, NewStateEvent[T])
	r.wrappers[reflect.TypeFor[T]()] = func(payload any) EventState { return NewStateEvent(payload.(T)) }
}

// RegisterEvent registers a JSON event implementing EventState.
func RegisterEvent[T EventState](r *Registry) {
	RegisterEventAs[T](r, eventValueType(reflect.TypeFor[T]()).Name())
}

// RegisterEventAs uses name for both ApplyEventTo and replay.
func RegisterEventAs[T EventState](r *Registry, name string) {
	registerDecoder(r, name, func(event T) T { return event })
}

func eventValueType(t reflect.Type) reflect.Type {
	if t != nil && t.Kind() == reflect.Pointer {
		return t.Elem()
	}
	return t
}

func registerDecoder[T any, E EventState](r *Registry, name string, wrap func(T) E) {
	typ := eventValueType(reflect.TypeFor[E]())
	if strings.TrimSpace(name) == "" || r.decoders[name] != nil {
		panic(fmt.Sprintf("evercore: invalid or duplicate event name %q", name))
	}
	if previous, ok := r.names[typ]; ok {
		panic(fmt.Sprintf("evercore: %v already registered as %q", typ, previous))
	}
	r.names[typ] = name
	r.decoders[name] = func(ev SerializedEvent) (EventState, error) {
		var payload T
		if err := DecodeEventStateTo(ev, &payload); err != nil {
			return nil, fmt.Errorf("decode %q: %w", name, err)
		}
		return wrap(payload), nil
	}
}

// EventTypes returns the sorted persisted event names.
func (r *Registry) EventTypes() []string { return slices.Sorted(maps.Keys(r.decoders)) }

// AggregateTypes returns the sorted registered stream names.
func (r *Registry) AggregateTypes() []string { return slices.Sorted(maps.Keys(r.aggregates)) }

// DecodeEvent returns whether the decoded event is a StateEvent, the event, and any error.
func (r *Registry) DecodeEvent(ev SerializedEvent) (bool, EventState, error) {
	decoder := r.decoders[ev.EventType]
	if decoder == nil {
		return false, nil, fmt.Errorf("no decoder could handle event type %s", ev.EventType)
	}
	event, err := decoder(ev)
	_, state := event.(iStateEvent)
	return state, event, err
}

// SetRegistry configures writing and replay before the store is used.
// A nil registry restores legacy global decoding.
func (s *EventStore) SetRegistry(r *Registry) { s.registry = r }

// SetRegistry configures standalone decoding and contexts without a store registry.
func (a *StateAggregate[T]) SetRegistry(r *Registry)  { a.registry = r }
func (a *StateAggregate[T]) eventRegistry() *Registry { return a.registry }
func (s *EventStore) eventRegistry() *Registry        { return s.registry }

func (etx *EventStoreContextType) registryFor(agg Aggregate) *Registry {
	if r := etx.store.eventRegistry(); r != nil {
		return r
	}
	if a, ok := agg.(interface{ eventRegistry() *Registry }); ok {
		return a.eventRegistry()
	}
	return nil
}
