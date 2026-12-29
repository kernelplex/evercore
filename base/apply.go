package evercore

import (
	"fmt"
	"reflect"
	"time"
)

type applyOptions struct {
	eventTime time.Time
	reference string
}

// ApplyOption configures a single Apply call. Later options take precedence.
type ApplyOption func(*applyOptions)

// WithEventTime supplies the time the event occurred, including its time zone.
func WithEventTime(at time.Time) ApplyOption {
	return func(o *applyOptions) { o.eventTime = at }
}

// WithReference associates a reference with the event.
func WithReference(reference string) ApplyOption {
	return func(o *applyOptions) { o.reference = reference }
}

// Apply accepts a registered state payload or an EventState. It defaults to
// the current UTC time and an empty reference. Use ApplyEventTo for explicit
// control over wrapping when a type is registered both ways.
func (etx *EventStoreContextType) Apply(agg Aggregate, event any, options ...ApplyOption) error {
	v := reflect.ValueOf(event)
	if !v.IsValid() || (v.Kind() == reflect.Pointer && v.IsNil()) {
		return fmt.Errorf("cannot apply nil event")
	}

	state, ok := event.(EventState)
	if r := etx.registryFor(agg); r != nil {
		wrap := r.wrappers[v.Type()]
		if wrap == nil && v.Kind() == reflect.Pointer {
			v = v.Elem()
			wrap = r.wrappers[v.Type()]
		}
		if wrap != nil {
			state = wrap(v.Interface())
		} else if !ok {
			return fmt.Errorf("unregistered event %T", event)
		}
	} else if !ok {
		return fmt.Errorf("applying state payload %T requires a registry", event)
	}

	opts := applyOptions{eventTime: time.Now().UTC()}
	for _, option := range options {
		option(&opts)
	}
	return etx.ApplyEventTo(agg, state, opts.eventTime, opts.reference)
}
