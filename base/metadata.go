package evercore

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"maps"
)

// EventMetadata accompanies a stored event independently of its payload.
type EventMetadata struct {
	CorrelationID string            `json:"correlation_id,omitempty"`
	CausationID   string            `json:"causation_id,omitempty"`
	ActorID       string            `json:"actor_id,omitempty"`
	Attributes    map[string]string `json:"attributes,omitempty"`
}

type metadataKey struct{}

// WithMetadata adds request defaults. Nonempty IDs and individual attribute
// keys override inherited values without modifying the parent context.
func WithMetadata(ctx context.Context, metadata EventMetadata) context.Context {
	return context.WithValue(ctx, metadataKey{}, contextMetadata(ctx).merge(metadata))
}

// MetadataFromContext returns an independent copy of the request defaults.
func MetadataFromContext(ctx context.Context) EventMetadata {
	return contextMetadata(ctx).clone()
}

func contextMetadata(ctx context.Context) EventMetadata {
	m, _ := ctx.Value(metadataKey{}).(EventMetadata)
	return m
}

func (m EventMetadata) clone() EventMetadata {
	m.Attributes = maps.Clone(m.Attributes)
	return m
}

func (m EventMetadata) merge(override EventMetadata) EventMetadata {
	if override.CorrelationID != "" {
		m.CorrelationID = override.CorrelationID
	}
	if override.CausationID != "" {
		m.CausationID = override.CausationID
	}
	if override.ActorID != "" {
		m.ActorID = override.ActorID
	}
	if len(m.Attributes) == 0 {
		m.Attributes = maps.Clone(override.Attributes)
		return m
	}
	m = m.clone()
	maps.Copy(m.Attributes, override.Attributes)
	return m
}

// WithEventMetadata overrides request defaults for a single Apply call.
func WithEventMetadata(metadata EventMetadata) ApplyOption {
	metadata = metadata.clone()
	return func(o *applyOptions) { o.metadata = o.metadata.merge(metadata) }
}

// Value encodes metadata as JSON text for both SQL engines.
func (m EventMetadata) Value() (driver.Value, error) {
	data, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	return string(data), nil
}

// Scan decodes a metadata column without reusing a prior row's attributes.
func (m *EventMetadata) Scan(src any) error {
	var data []byte
	switch v := src.(type) {
	case string:
		data = []byte(v)
	case []byte:
		data = v
	default:
		return fmt.Errorf("unexpected event metadata column type %T", src)
	}
	var decoded EventMetadata
	if err := json.Unmarshal(data, &decoded); err != nil {
		return fmt.Errorf("decode event metadata: %w", err)
	}
	*m = decoded
	return nil
}
