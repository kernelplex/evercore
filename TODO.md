# Evercore roadmap

Items **1 through 8** are complete. The examples below sketch proposed APIs. Check the current interfaces and tests before implementing each item.

Evercore already has a generic registry, optional code generation, and generic `store.InContext` and `store.InReadonlyContext` methods. Preserve these workflows and the ability to replay existing event streams.

| Order | Improvement | Priority | Estimated effort |
| --- | --- | --- | --- |
| 1 | Generic aggregate loading and creation | High | Small–medium |
| 2 | Simplified event application | High | Small |
| 3 | Transaction and concurrency reliability | High | Medium |
| 4 | Typed subscription handlers | High | Medium |
| 5 | Event versioning and upcasting | High | Medium |
| 6 | Event metadata | High | Medium |
| 7 | Custom aggregate application | Medium–high | Medium |
| 8 | Complete order management example | Medium | Medium |

## 1. Generic aggregate loading and creation

- [x] Add typed helpers for `Create[T](tx)`, `CreateWithKey[T](tx, key)`, `Load[T](tx, id)`, and `LoadByKey[T](tx, key)` that return `(*T, error)`.
- [x] Keep creation exclusive to write contexts. Allow loading in both contexts.
- [x] Use package-level helpers because Go interfaces cannot declare generic methods. Existing callbacks and `Into` methods remain compatible.
- [x] Test pointer receivers, missing aggregates, duplicate keys, snapshot restoration, and replay by ID and key.

## 2. Simplified event application

- [x] Add an `Apply` helper that uses the registry to wrap state payloads and accepts custom events directly.
- [x] Default to the current UTC time and an empty reference. Support `WithEventTime` and `WithReference` overrides.
- [x] Preserve `ApplyEventTo` and share its validation, sequencing, serialization, and snapshot logic.
- [x] Verify that unregistered events fail before state changes and that explicit persisted names survive replay.

### Workflow for items 1 and 2

See the [in-memory quick start](README.md#quick-start) and run the [SQLite workflow](examples/user_example/main.go) with `go run ./examples/user_example`.

```go
userID, err := store.InContext(ctx, func(tx evercore.EventStoreContext) (int64, error) {
    user, err := evercore.CreateWithKey[User](tx, email)
    if err != nil {
        return 0, err
    }
    err = tx.Apply(user, UserCreated{Name: "John", Email: email},
        evercore.WithReference("request-123"))
    if err != nil {
        return 0, err
    }
    return user.GetId(), nil
})
if err != nil {
    return err
}

user, err := store.InReadonlyContext(ctx, func(tx evercore.EventStoreReadonlyContext) (*User, error) {
    return evercore.Load[User](tx, userID)
})
```

## 3. Transaction and concurrency reliability

- [x] Validate registry configuration at startup and prevent mutation after initialization.
- [x] Audit type ID caches for concurrent access and test with the race detector.
- [x] Implement rollback in the memory engine. Verify failed transactions leave no new streams, key changes, events, or snapshots.
- [x] Make optimistic concurrency conflicts identifiable with `errors.Is` or `errors.As` across engines.
- [x] Make snapshot frequency configurable and define how to recover from outdated snapshot schemas.
- [x] Include event ID, event type, and aggregate ID in decoding errors while preserving the cause.
- [x] Add configurable subscription retries and dead-letter handling. Define when a failed event advances the cursor.
- [x] Expand shared behavioral tests across memory, SQLite, and PostgreSQL, including rollback, competing writes, and replay.

## 4. Typed subscription handlers

See the [typed subscription example](examples/typed_subscription_example/main.go) and [delivery rules](README.md#typed-subscription-handlers).

- [x] Resolve persisted event names and decoders through the store registry, including explicit names.
- [x] Offer a payload-only callback and an event envelope with ID, timestamp, payload, and metadata.
- [x] Preserve existing serialized batch handlers, filters, leases, and cursor behavior.
- [x] Test handler failures, decoding errors, redelivery, and durable restart.

```go
err := evercore.Subscribe[UserCreated](store, "welcome-email",
    func(ctx context.Context, event UserCreated) error {
        return sendWelcomeEmail(event.Email)
    })
```

## 5. Event versioning and upcasting

See the [registration rules](README.md#event-versioning-and-upcasting) and [runnable example](examples/upcasting_example/main.go).

- [x] Register typed transformations from historical event names to current payloads.
- [x] Apply transformations during replay and typed subscription decoding. Leave stored events unchanged.
- [x] Define chained upgrades and reject cycles or ambiguous paths.
- [x] Test mixed-version streams, missing transformations, invalid JSON, and conversion errors.

```go
evercore.RegisterStateEventAs[UserCreatedV2](registry, "user.created.v2")
evercore.RegisterUpcaster[UserCreatedV1, UserCreatedV2](
    registry, "user.created.v1",
    func(old UserCreatedV1) (UserCreatedV2, error) {
        return UserCreatedV2{FirstName: old.Name}, nil
    },
)
```

## 6. Event metadata

See [metadata and migration guidance](README.md#event-metadata) and the [typed subscription example](examples/typed_subscription_example/main.go).

- [x] Add correlation ID, causation ID, actor ID, and optional string attributes.
- [x] Inherit metadata from the request context and define precedence for event-specific overrides.
- [x] Persist and retrieve metadata across all storage engines. Plan SQLite and PostgreSQL migrations that preserve historical events.
- [x] Expose metadata to subscribers and verify isolation between requests.

```go
ctx = evercore.WithMetadata(ctx, evercore.EventMetadata{
    CorrelationID: requestID,
    ActorID:       currentUserID,
})
```

## 7. Custom aggregate application

See the [handler rules](README.md#custom-aggregate-application) and [inventory example](examples/custom_aggregate_example/main.go).

- [x] Retain automatic matching-field updates for simple `StateAggregate[T]` use cases.
- [x] Provide a small hook for explicit event handling without reimplementing the full aggregate interface.
- [x] Define how custom handling interacts with automatic updates and unknown event types.
- [x] Verify that applying events live and replaying the same stream produce identical state.

## 8. Complete order management example

See the [orders walkthrough](README.md#order-management-example).

- [x] Build a runnable `examples/orders/` application with domain commands, events, an order summary projection, and a notification subscriber.
- [x] Demonstrate registry setup, validation, typed creation and loading, and multiple events in one transaction.
- [x] Cover optimistic concurrency, durable subscription restart, event upgrades, and snapshot recovery.
- [x] Include tests and README instructions for running the example locally.
