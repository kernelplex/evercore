package evercore

import (
	"fmt"
	"reflect"
	"strings"
)

// Each historical Go type has one outgoing conversion. The target can be
// another historical type or the payload of a registered current event.
type upcastStep struct {
	name    string
	to      reflect.Type
	convert func(any) (any, error)
}

// RegisterUpcaster reads historical JSON stored under name as From, then
// upgrades it to To. Register only the final payload for writes. Registration
// order is immaterial. Validate or Freeze checks the complete chain.
func RegisterUpcaster[From, To any](r *Registry, name string, upgrade func(From) (To, error)) {
	r.requireMutable()
	source, target := reflect.TypeFor[From](), reflect.TypeFor[To]()
	if strings.TrimSpace(name) == "" || r.decoders[name] != nil {
		panic(fmt.Sprintf("evercore: invalid or duplicate event name %q", name))
	}
	if upgrade == nil || source.Kind() == reflect.Interface || target.Kind() == reflect.Interface {
		panic(fmt.Sprintf("evercore: %q requires a conversion between concrete types", name))
	}
	if previous, ok := r.upcasters[source]; ok {
		panic(fmt.Sprintf("evercore: %v already has an upcaster for %q", source, previous.name))
	}
	r.upcasters[source] = upcastStep{name: name, to: target, convert: func(value any) (any, error) {
		return upgrade(value.(From))
	}}
	r.decoders[name] = func(ev SerializedEvent) (EventState, error) {
		var old From
		if err := DecodeEventStateTo(ev, &old); err != nil {
			return nil, err
		}
		return r.upcast(source, old)
	}
}

// resolveUpcast also runs for standalone registries before Freeze. Never invoke
// user conversions until the complete path has been checked.
func (r *Registry) resolveUpcast(source reflect.Type) (reflect.Type, error) {
	t := source
	for hops := 0; ; hops++ {
		step, more := r.upcasters[t]
		state, custom := r.wrappers[t] != nil, r.customNames[t] != ""
		if !more {
			if state && custom {
				return nil, fmt.Errorf("evercore: ambiguous upcast target %v registered as state and custom event", t)
			}
			if !state && !custom {
				return nil, fmt.Errorf("evercore: no upcaster or current event for %v (from %v)", t, source)
			}
			return t, nil
		}
		if state || custom {
			return nil, fmt.Errorf("evercore: %v is both a historical and current event", t)
		}
		if hops >= len(r.upcasters) {
			return nil, fmt.Errorf("evercore: upcaster cycle from %v through %v", source, t)
		}
		t = step.to
	}
}

func (r *Registry) upcast(source reflect.Type, value any) (EventState, error) {
	target := r.targets[source]
	if target == nil {
		var err error
		target, err = r.resolveUpcast(source)
		if err != nil {
			return nil, err
		}
	}
	for t := source; ; {
		if t.Kind() == reflect.Pointer && reflect.ValueOf(value).IsNil() {
			return nil, fmt.Errorf("null upcast payload for %v", t)
		}
		if t == target {
			if wrap := r.wrappers[t]; wrap != nil {
				return wrap(value), nil
			}
			return value.(EventState), nil
		}
		step := r.upcasters[t]
		next, err := step.convert(value)
		if err != nil {
			return nil, fmt.Errorf("upcast %q from %v to %v: %w", step.name, t, step.to, err)
		}
		value, t = next, step.to
	}
}
