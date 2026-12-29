package evercore

// Go infers P from T, so callers can specify the struct type even when
// its Aggregate methods have pointer receivers.
type aggregatePointer[T any] interface {
	*T
	Aggregate
}

// Create allocates a zero-valued T and creates its stream in the write context.
// Use CreateAggregateInto instead if the aggregate needs custom initialization.
func Create[T any, P aggregatePointer[T]](tx EventStoreContext) (*T, error) {
	agg := new(T)
	if err := tx.CreateAggregateInto(P(agg)); err != nil {
		return nil, err
	}
	return agg, nil
}

// CreateWithKey creates a stream with a natural key and returns its aggregate.
func CreateWithKey[T any, P aggregatePointer[T]](tx EventStoreContext, key string) (*T, error) {
	agg := new(T)
	if err := tx.CreateAggregateWithKeyInto(P(agg), key); err != nil {
		return nil, err
	}
	return agg, nil
}

// Load restores a fresh aggregate by ID in a read or write context.
func Load[T any, P aggregatePointer[T]](tx EventStoreReadonlyContext, id int64) (*T, error) {
	agg := new(T)
	if err := tx.LoadStateInto(P(agg), id); err != nil {
		return nil, err
	}
	return agg, nil
}

// LoadByKey restores a fresh aggregate by natural key in a read or write context.
func LoadByKey[T any, P aggregatePointer[T]](tx EventStoreReadonlyContext, key string) (*T, error) {
	agg := new(T)
	if err := tx.LoadStateByKeyInto(P(agg), key); err != nil {
		return nil, err
	}
	return agg, nil
}
