package evercore

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"
)

// Registry maps persisted event names to Go types. Finish registration before
// sharing a registry between goroutines. Conflicting registrations panic.
type Registry struct {
	frozen      bool
	upcasters   map[reflect.Type]upcastStep
	targets     map[reflect.Type]reflect.Type // Historical payload to final type, populated at freeze.
	decoders    map[string]EventDecoder
	wrappers    map[reflect.Type]func(any) EventState
	names       map[reflect.Type]string
	customNames map[reflect.Type]string // Exact decoder result type, including pointer receivers.
	aggregates  map[string]reflect.Type
}

// NewRegistry creates an empty registry for an application or test.
func NewRegistry() *Registry {
	return &Registry{
		upcasters:   make(map[reflect.Type]upcastStep),
		decoders:    make(map[string]EventDecoder),
		wrappers:    make(map[reflect.Type]func(any) EventState),
		names:       make(map[reflect.Type]string),
		customNames: make(map[reflect.Type]string),
		aggregates:  make(map[string]reflect.Type),
	}
}

// Validate checks registration constraints shared by the storage engines.
func (r *Registry) Validate() error {
	return r.validate(nil)
}

func (r *Registry) validate(targets map[reflect.Type]reflect.Type) error {
	if r == nil || r.decoders == nil {
		return fmt.Errorf("evercore: initialize the registry with NewRegistry")
	}
	for _, name := range append(r.AggregateTypes(), r.EventTypes()...) {
		if !utf8.ValidString(name) || strings.ContainsRune(name, 0) || utf8.RuneCountInString(name) > 64 {
			return fmt.Errorf("evercore: invalid persisted type name %q (maximum 64 characters)", name)
		}
	}
	for t := range r.wrappers {
		if eventValueType(t).Kind() != reflect.Struct {
			return fmt.Errorf("evercore: state event payload %v must be a struct or pointer to a struct", t)
		}
	}
	for t := range r.names {
		if t.Kind() == reflect.Interface {
			return fmt.Errorf("evercore: event %v must be a concrete type", t)
		}
	}
	for source := range r.upcasters {
		target, err := r.resolveUpcast(source)
		if err != nil {
			return err
		}
		if targets != nil {
			targets[source] = target
		}
	}
	return nil
}

// Freeze validates the registry and permanently closes registration. Call it
// before sharing a standalone registry. SetRegistry does this automatically.
func (r *Registry) Freeze() error {
	if r != nil && r.frozen {
		return nil
	}
	targets := make(map[reflect.Type]reflect.Type, len(r.upcasters))
	if err := r.validate(targets); err != nil {
		return err
	}
	r.targets = targets
	r.frozen = true
	return nil
}

func (r *Registry) requireMutable() {
	if r.frozen {
		panic("evercore: registry is frozen")
	}
}

func (r *Registry) mustFreeze() {
	if r != nil {
		if err := r.Freeze(); err != nil {
			panic(err)
		}
	}
}

// RegisterAggregate records the stream name for Warmup. For aggregate structs
// GetAggregateType must be callable on a pointer to the zero value.
func RegisterAggregate[T any](r *Registry) {
	r.requireMutable()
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
	r.requireMutable()
	registerDecoder(r, name, NewStateEvent[T])
	r.wrappers[reflect.TypeFor[T]()] = func(payload any) EventState { return NewStateEvent(payload.(T)) }
}

// RegisterEvent registers a JSON event implementing EventState.
func RegisterEvent[T EventState](r *Registry) {
	RegisterEventAs[T](r, eventValueType(reflect.TypeFor[T]()).Name())
}

// RegisterEventAs uses name for both ApplyEventTo and replay.
func RegisterEventAs[T EventState](r *Registry, name string) {
	r.requireMutable()
	registerDecoder(r, name, func(event T) T { return event })
	r.customNames[reflect.TypeFor[T]()] = name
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
			return nil, err
		}
		return wrap(payload), nil
	}
}

// EventTypes returns sorted current and historical persisted event names.
func (r *Registry) EventTypes() []string { return slices.Sorted(maps.Keys(r.decoders)) }

// AggregateTypes returns the sorted registered stream names.
func (r *Registry) AggregateTypes() []string { return slices.Sorted(maps.Keys(r.aggregates)) }

// DecodeEvent returns whether the decoded event is a StateEvent, the event, and any error.
func (r *Registry) DecodeEvent(ev SerializedEvent) (bool, EventState, error) {
	decoder := r.decoders[ev.EventType]
	if decoder == nil {
		return false, nil, decodeError(ev, fmt.Errorf("no decoder could handle event type %s", ev.EventType))
	}
	event, err := decoder(ev)
	if err != nil {
		return false, nil, decodeError(ev, err)
	}
	_, state := event.(iStateEvent)
	return state, event, nil
}

// SetRegistry configures writing and replay before the store is used.
// A nil registry restores legacy global decoding.
func (s *EventStore) SetRegistry(r *Registry) {
	r.mustFreeze()
	s.registry = r
}

// SetRegistry configures standalone decoding and contexts without a store registry.
func (a *StateAggregate[T]) SetRegistry(r *Registry) {
	r.mustFreeze()
	a.registry = r
}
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

// DecodeError identifies an unreadable event without including its payload.
type DecodeError struct {
	EventID     int64
	EventType   string
	AggregateID int64
	Err         error
}

func (e *DecodeError) Error() string {
	return fmt.Sprintf("decode event ID %d type %q aggregate ID %d: %v", e.EventID, e.EventType, e.AggregateID, e.Err)
}
func (e *DecodeError) Unwrap() error { return e.Err }

func decodeError(ev SerializedEvent, err error) error {
	var existing *DecodeError
	if errors.As(err, &existing) {
		return err
	}
	return &DecodeError{EventID: ev.EventID, EventType: ev.EventType, AggregateID: ev.AggregateId, Err: err}
}
