# Evercore - Event Sourcing Framework for Go

Evercore is an event store implementation supporting multiple storage backends
with strong typing and transaction safety.

## Features

- Multiple storage backends:
  - PostgreSQL (production)
  - SQLite (development/testing)
  - In-memory (unit testing)
- Event sourcing fundamentals:
  - Event storage and replay
  - Snapshot support
  - [Event metadata](#event-metadata) for tracing requests, causes, and actors
  - Optimistic concurrency control
- Strong typing:
  - Generic aggregate state support (StateAggregate[T])
  - Type-safe event handling
  - Automatic state validation
- Transactional operations
- Global subscriptions (durable and ephemeral) with leasing, filtering, and cursor controls
- Natural key support
- Migration support via Goose

## Quick Start

Evercore requires Go 1.27 or later.

From a Go module, install the base package with
`go get github.com/kernelplex/evercore/base`. Save this as `main.go` and run
`go run .`. The example writes an event and replays it into a fresh aggregate.

```go
package main

import (
    "context"
    "fmt"
    "log"

    evercore "github.com/kernelplex/evercore/base"
)

type UserState struct{ Name string }
type User struct{ evercore.StateAggregate[UserState] }
type UserCreated struct{ Name string }

func main() {
    registry := evercore.NewRegistry()
    evercore.RegisterAggregate[User](registry)
    evercore.RegisterStateEventAs[UserCreated](registry, "user.created.v1")

    store := evercore.NewEventStore(evercore.NewMemoryStorageEngine())
    store.SetRegistry(registry)

    ctx := context.Background()
    userID, err := store.InContext(ctx, func(tx evercore.EventStoreContext) (int64, error) {
        user, err := evercore.CreateWithKey[User](tx, "alice")
        if err != nil {
            return 0, err
        }
        if err := tx.Apply(user, UserCreated{Name: "Alice"}); err != nil {
            return 0, err
        }
        return user.GetId(), nil
    })
    if err != nil {
        log.Fatal(err)
    }

    user, err := store.InReadonlyContext(ctx, func(tx evercore.EventStoreReadonlyContext) (*User, error) {
        return evercore.Load[User](tx, userID)
    })
    if err != nil {
        log.Fatal(err)
    }
    fmt.Println(user.State.Name) // Alice
}
```

Go infers each method's result type from the callback. Here, `InContext`
returns an `int64` ID. Check the error before using it because saving or
committing can still fail after the callback returns. `InReadonlyContext`
returns a `*User` without starting a write transaction. For callbacks that
return only an error, use `WithContext` or `WithReadonlyContext`.

## Runnable examples

Run these from the repository root. Each demo exits on its own. The orders demo uses a temporary SQLite file.
The other demos use in-memory storage by default. Leave `EVERCORE_DSN` unset for the cache demo
unless you want it to write sample data to a separate test database.

| Command | What to look for |
| --- | --- |
| `go run ./examples/orders` | [Follow two orders](#order-management-example) through a SQLite restart, replay, and projection. |
| `go run ./examples/user_example` | Create a user, update by email, and reload by ID in SQLite. |
| `go run ./examples/custom_aggregate_example` | Combine automatic label updates with a running inventory total and replay the stream. |
| `go run ./examples/typed_subscription_example` | Two durable handlers read the same event, one with metadata. |
| `go run ./examples/subscription_example` | Read raw JSON for the two shipped orders in a filtered batch. |
| `go run ./examples/ephemeral_subscription_example` | Rebuild a cache from creates, an update, and a deletion. |
| `go run ./examples/upcasting_example` | Read V1 and V2 records through a single V2 handler. |

## Order management example

Run the [orders application](examples/orders/main.go) and its tests from the
repository root. Each run creates and removes its own SQLite database.

```bash
go run ./examples/orders
go test ./examples/orders
```

1. Alice places an order under the original schema. The notification subscriber
   prints `placed`, saves its cursor, and the application closes the store.
2. The application reopens the database with snapshot version 2. Replay skips
   the old snapshot and [upcasts](examples/orders/order.go) Alice’s original
   event to include USD. A competing payment from a stale copy fails with
   `ErrConcurrencyConflict`. Reloading the paid order allows shipping.
3. Notifications resume at `paid`, followed by `shipped`. Reloading restores
   the payment snapshot at sequence 3 and replays shipping at sequence 4.
4. Bob’s validated placement command writes two events in one transaction.
   The [summary projection](examples/orders/projection.go) reads both event
   versions from the beginning and prints Alice’s shipped USD 25.00 order
   and Bob’s newly placed USD 12.00 order.

The demo stops the durable subscriber after each notification. Delivery is
at least once, so a real notification service should deduplicate by event ID.
The in-memory summary uses an independent ephemeral subscription and rebuilds
on each run.

## Migrating an existing application

For the event metadata release, [upgrade your database](#metadata-migration)
before deploying readers and writers that use the new column.

1. Record the exact event names already stored. Keep those names with
   `RegisterStateEventAs` or `RegisterEventAs` when only the Go type changes.
   For a schema change, [add an upcaster](#event-versioning-and-upcasting).
2. Register every event the store reads or writes before calling
   `store.SetRegistry`. This freezes the registry. A configured store uses
   its own decoders exclusively, so test replay against historical data.
3. Keep existing `Into` and `ApplyEventTo` calls while migrating. You can
   adopt the [typed helpers](#typed-aggregate-helpers) independently.
4. Reuse a durable subscription name to resume its saved cursor. Choose a
   new name to rebuild a projection from the beginning. Typed handlers
   acknowledge one event at a time by default.

## Applying events

`tx.Apply` wraps a registered state payload in `StateEvent[T]` automatically.
Pass custom events implementing `EventState` directly. The default event time
is the current UTC time and the default reference is empty. Options apply to
one event. For example, to update an existing user by email in a write callback:

```go
user, err := evercore.LoadByKey[UserAggregate](tx, email)
if err != nil {
    return err
}
return tx.Apply(user, UserUpdatedEvent{Username: &updatedName},
    evercore.WithEventTime(changedAt),
    evercore.WithReference("request-124"))
```

Run `go run ./examples/user_example` for the [SQLite workflow](examples/user_example/main.go).
It creates a user with an email key, updates the username in a second transaction,
then loads by ID and checks that the other fields survived replay.

Use `ApplyEventTo` for explicit wrapping and positional time and reference
arguments. Both paths share event validation, sequencing, and snapshots.
Without a registry, `Apply` requires an `EventState` such as `NewStateEvent(payload)`.
If you implement `EventStoreContext` yourself, add the new `Apply` method
to your implementation or mock.

## Custom aggregate application

By default, `StateAggregate[T]` copies matching fields from a state event into
`State`. For operations such as adding inventory, implement
`evercore.StateEventHandler` on **the state type**. The same method runs on a
freshly created aggregate, during replay, and for events after a snapshot.

```go
type StockState struct {
    Label string
    Units int
}

type Stock struct{ evercore.StateAggregate[StockState] }
type Labeled struct{ Label string }
type UnitsAdded struct{ Units int }

func (s *StockState) HandleEvent(event any, at time.Time, ref string) (bool, error) {
    switch e := event.(type) {
    case UnitsAdded:
        s.Units += e.Units
        return true, nil
    default:
        return false, nil
    }
}
```

Register both payloads with `RegisterStateEvent`. The hook receives the
unwrapped payload, so two additions of 4 and 3 leave 7 units. Returning
`false, nil` for `Labeled` lets Evercore copy the label automatically.

| Handler result | Behavior |
| --- | --- |
| `true, nil` | The handler completed the update. Evercore skips field copying. |
| `false, nil` | State events use matching-field updates. Unhandled custom events return `ErrEventStateIsNotAStateEvent`. |
| Any non-nil error | Application or replay stops. A failed write does not advance the sequence or stage the event. |

Custom events registered with `RegisterEvent` reach the hook directly. Pass the
same concrete type you registered, including pointer receivers. Unknown
persisted names fail decoding before the hook runs. To reject an unexpected
state payload, return an error in the default branch.

Use the supplied event time and reference for deterministic updates. Validate
before mutating state, since errors do not undo in-memory changes. Keep
external effects in subscribers. Existing aggregate overrides of
`ApplyEventState` retain control and can delegate to the embedded method.

Run the [inventory example](examples/custom_aggregate_example/main.go) with
`go run ./examples/custom_aggregate_example`.

## Event metadata

Attach request defaults with `WithMetadata` and pass the returned context
to the write transaction. Use `WithEventMetadata` to override individual
fields for one event. The event payload and `Reference` remain separate.

```go
ctx = evercore.WithMetadata(ctx, evercore.EventMetadata{
    CorrelationID: "request-42",
    ActorID:       "customer-7",
    Attributes:    map[string]string{"channel": "web"},
})

err := store.WithContext(ctx, func(tx evercore.EventStoreContext) error {
    account, err := evercore.Create[Account](tx)
    if err != nil {
        return err
    }
    return tx.Apply(account, AccountOpened{Email: "alice@example.com"},
        evercore.WithEventMetadata(evercore.EventMetadata{
            CausationID: "signup-command-9",
            Attributes:  map[string]string{"plan": "trial"},
        }))
})
```

This event retains the request and actor IDs and both attributes. A child
context inherits its parent's defaults. Nonempty IDs override earlier values,
and attributes merge by key. For repeated options, the last supplied value
for each key wins. Empty IDs inherit the earlier value. Use
`evercore.MetadataFromContext(ctx)` to read a copy of the defaults.

- `ApplyEventTo` inherits the request defaults. For `Publish` or `SaveState`,
  set `SerializedEvent.Metadata` for event-specific overrides.
- Read `event.Metadata` from a serialized event or a typed `Event[T]` envelope.
  Upcasting changes only the payload. A subscriber's context belongs to the
  runner, so pass correlation and causation IDs explicitly to follow-up writes.
- Metadata is persisted with the event. Keep secrets out of attributes and
  derive actor IDs from trusted application state.

Run `go run ./examples/typed_subscription_example` to see the stored values
in the [audit handler](examples/typed_subscription_example/main.go).

### Metadata migration

SQLite and PostgreSQL migration `20261229000000_event_metadata.sql` adds
`events.metadata` as JSON text with a default of `{}`. Existing events load with
empty metadata. The URI connector runs migrations automatically and returns
migration failures. If you manage the database directly, call the engine
package's `MigrateUp(db)` and check its error before opening the store.
A downgrade drops the metadata column and discards its contents.

The attributes map makes `SerializedEvent` and `StorageEngineEvent` non-comparable
in Go. Use keyed struct literals and compare persisted events by ID, or compare
individual fields and use `maps.Equal` for attributes.

## Typed aggregate helpers

Pass the struct type, such as `User`, when `*User` implements `Aggregate`.
Each helper allocates a fresh value and returns `(*User, error)`. On failure
the pointer is nil and the original context error is returned.

| Helper | Context | Operation |
| --- | --- | --- |
| `evercore.Create[User](tx)` | Write | Create a stream without a key |
| `evercore.CreateWithKey[User](tx, "alice")` | Write | Create a stream with a unique natural key |
| `evercore.Load[User](tx, userID)` | Read or write | Restore by ID |
| `evercore.LoadByKey[User](tx, "alice")` | Read or write | Restore by natural key |

Loading restores the latest snapshot and replays subsequent events. If your
aggregate requires a constructor, pass the initialized instance to the existing
`CreateAggregateInto`, `CreateAggregateWithKeyInto`, `LoadStateInto`, or
`LoadStateByKeyInto` method.

## Registries

Configure the registry and store at startup before sharing them across goroutines.
Each store can have its own registry. `SetRegistry` validates and freezes the
registry. Call `registry.Freeze()` first if you want to handle validation
errors explicitly. `registry.Validate()` checks the configuration without
freezing it. Persisted names must fit 64 characters, and state payloads must
be structs or pointers to structs. Registration panics after freezing or on empty names,
duplicate names within a category, or a second name for the same event type.

| Registration | Purpose |
| --- | --- |
| `RegisterStateEvent[T](r)` | Register the payload passed to `Apply` or `NewStateEvent`. Replay wraps the decoded JSON in `StateEvent[T]`. |
| `RegisterEvent[T](r)` | Register a JSON event implementing `EventState`. The aggregate handles it in `ApplyEventState`. |
| `RegisterStateEventAs[T](r, name)` and `RegisterEventAs[T](r, name)` | Use a stable persisted name for writes and replay. |
| `RegisterUpcaster[From, To](r, name, convert)` | Decode a historical payload and convert it toward the current type. |
| `RegisterAggregate[T](r)` | Include the stream name in `r.AggregateTypes()` for optional warmup. Pass the aggregate struct type. |

By default the persisted event name is the Go type name. **When migrating an
existing store, preserve its exact event names.** If you rename a Go type or
previously used a custom `GetEventType()`, use the matching `As` function with
the original stored name. Use that name in subscription filters too.
With a registry, `Apply` and `ApplyEventTo` reject unregistered events before applying them. Low-level
`Publish` accepts an already serialized event and keeps its supplied name.

For standalone decoding, use `isState, event, err := registry.DecodeEvent(serialized)`.
You can also call `user.SetRegistry(registry)` for `user.DecodeEvent` and for
contexts whose store has no registry. A store registry takes precedence during
writes and replay. Without either registry, Evercore uses the legacy global
decoders. The global `RegisterEventDecoder` and `DecodeEvent` functions are deprecated.

To preload type IDs, call `store.Warmup(ctx, registry.AggregateTypes(), registry.EventTypes())`
and check the returned error. Aggregate registration uses `GetAggregateType()`
on a pointer to the zero value when available. For `StateAggregate[UserState]`
the default stream name is `UserState`.

## Event versioning and upcasting

When the shape of an event changes, give the new version its own persisted
name. Register the current payload for writes and an upcaster for each older
name. The following example converts two historical versions to V3.

```go
type NameV1 struct{ Name string }
type NameV2 struct{ DisplayName string }
type NameV3 struct{ DisplayName, Source string }

r := evercore.NewRegistry()
evercore.RegisterStateEventAs[NameV3](r, "name.changed.v3")
evercore.RegisterUpcaster(r, "name.changed.v1", func(v NameV1) (NameV2, error) {
    return NameV2{DisplayName: v.Name}, nil
})
evercore.RegisterUpcaster(r, "name.changed.v2", func(v NameV2) (NameV3, error) {
    return NameV3{DisplayName: v.DisplayName, Source: "legacy"}, nil
})
if err := r.Freeze(); err != nil {
    return err
}
store.SetRegistry(r)
```

Evercore decodes V1 JSON once and passes Go values through V2 to V3. V2
records start at the second conversion. V3 records bypass both conversions.
Aggregate replay and typed subscribers receive V3. For custom events, use
`RegisterEventAs` for the final type and return that exact type from the
last conversion. Raw subscriptions and stored records keep the original JSON.

- Use a distinct Go type for each version. Registration order is flexible.
  Each historical type has one outgoing conversion and one persisted name.
  Duplicate registrations panic. `Validate` and `Freeze` reject cycles,
  missing destinations, and ambiguous current types.
- Keep conversions deterministic and safe to repeat. A failed conversion
  wraps its cause in `*evercore.DecodeError` with the original event details.
  Typed subscriptions use the usual retry and dead-letter rules.
- `EventTypes()` includes historical names. Typed subscriptions automatically
  include all versions leading to the requested payload. `Event[T].EventType`
  identifies the original stored version. Existing durable cursors keep their
  positions. Use a new subscription name to read earlier events again.
- If the aggregate's snapshot format also changed, bump the
  [snapshot version](#snapshot-recovery) so replay includes older events.

Run `go run ./examples/upcasting_example` to [try the upgrade](examples/upcasting_example/main.go)
against an in-memory stream written by two releases.

## Transactions, conflicts, and replay

Return an error from the write callback to roll back. The in-memory engine
serializes writers from their first mutation until commit or rollback. Readers
can access committed data during a write. Keep transactions short and avoid
nested writes. Use engine methods for concurrent access to memory storage.

A failed transaction leaves any Go objects modified by the callback in memory.
Discard them and reload before retrying. With all three engines, a competing
write to the same aggregate sequence satisfies
`errors.Is(err, evercore.ErrConcurrencyConflict)`. Reload the aggregate in a
fresh transaction and recheck business rules before applying the command again.
Duplicate natural keys are separate errors.

Replay errors from event decoding expose `*evercore.DecodeError` through
`errors.As`. Its `EventID`, `EventType`, and `AggregateID` locate the stored
record. The original decoder error remains available through unwrapping.

### Snapshot recovery

By default, the aggregate controls snapshot frequency. `StateAggregate` takes
a snapshot every ten events. To override this for a store, configure it before use.

```go
store.SetSnapshotPolicy(evercore.SnapshotPolicy{Frequency: 50, Version: 2})
```

A frequency of zero disables automatic snapshot writes. Version zero uses the
original unversioned format. A positive version adds a marker to snapshot text.
Bump the version when changing the schema. If the latest snapshot has another
version, Evercore replays the full stream and writes a replacement at the next
snapshot interval. Keep historical events and their decoders available.
Deploy readers that understand versioning before enabling versioned writes.

## Storage Backends

### PostgreSQL

```bash
just integration-test-postgres
```

### SQLite

```bash
just integration-test-sqlite
```

### In-Memory

```go
engine := evercore.NewMemoryStorageEngine()
```

## Optional code generation

For larger projects, `evercoregen` discovers exported structs in importable
packages and generates `RegisterAll` plus event and aggregate constants and lists.
Place directives in the struct's documentation comment.

```go
// evercore:aggregate
type User struct{ evercore.StateAggregate[UserState] }

// evercore:state-event
type UserCreated struct{ Name string }
```

Use `// evercore:event` for a custom struct implementing `EventState`.
Leave events with explicit persisted names unannotated and register those
manually alongside the generated registrations.

From the module root, install the tool once and rerun generation after changing
annotated types.

```bash
go get -tool github.com/kernelplex/evercore/cmd/evercoregen
go tool evercoregen -output-dir=internal/generated -output-pkg=generated -legacy-init=false
```

Import your module's `internal/generated` package and configure the store.

```go
registry := evercore.NewRegistry()
generated.RegisterAll(registry)
store.SetRegistry(registry)
```

The default `-legacy-init=true` keeps existing blank imports working by
registering generated decoders globally. Use `-legacy-init=false` for explicit
registration only. Generated aggregate constants retain struct names.
Use `registry.AggregateTypes()` for warmup when the stream name differs.

## Testing

For a local check without Docker, run the core tests and SQLite integration suite.

```bash
go test ./base ./cmd/... ./enginetests
go test -tags=integration ./evercoresqlite
```

The full suite uses Testcontainers for PostgreSQL and requires a running Docker daemon.

```bash
just test
```

Run integration tests:

```bash
just integration-test  # All databases
just integration-test-sqlite  # SQLite only
just integration-test-postgres  # PostgreSQL only
```

## Subscriptions

Evercore streams events in global order and supports two complementary modes:

- **Durable subscriptions**: stored in the database with a persisted cursor (`last_event_id`) and a lease so only one worker processes a subscription at a time. Survives process restarts.
- **Ephemeral subscriptions**: run entirely in-process with no DB rows or leases. They stop when your service stops, making them ideal for caches or materialized views that can rebuild.

Common building blocks
- `SubscriptionFilter`: narrow by aggregate type, event types (one or many), and optionally a specific aggregate key.
- `StartFrom`: control the starting cursor. Built-ins are `StartBeginning`, `StartEnd`, `StartEventID`, and `StartTimestamp`.
- `Options`: tune batch size, poll interval, lease length (durable only), and owner name.
- Delivery is at-least-once; keep handlers idempotent and persist side effects before returning.

### Typed subscription handlers

Register the event on the store before subscribing. Evercore uses its persisted
name, including names supplied to `RegisterStateEventAs` or `RegisterEventAs`.
For a state event, subscribe to the payload passed to `Apply`. For a custom
event, use the exact registered type, including any pointer.

```go
err := evercore.Subscribe[AccountOpened](store, "welcome-email",
    func(ctx context.Context, opened AccountOpened) error {
        return sendWelcomeEmail(ctx, opened.Email)
    })
```

This blocking helper starts a durable subscription from the beginning or its
saved cursor. `evercore.SubscribeEvent` accepts an `evercore.Event[T]` handler
when you also need metadata. Both package helpers use a background context.
Use the store methods to control cancellation, filtering, starting position,
and retries.

```go
err := store.SubscribeEvent(ctx, "account-audit",
    evercore.SubscriptionFilter{AggregateType: "AccountState"},
    evercore.StartFrom{Kind: evercore.StartBeginning},
    evercore.Options{MaxRetries: 2, RetryDelay: time.Second},
    func(ctx context.Context, event evercore.Event[AccountOpened]) error {
        return recordOpening(ctx, event.ID, event.Timestamp, event.Data.Email, event.Reference)
    })
```

- `store.Subscribe` takes the same arguments and delivers just the payload.
  Both store methods use an empty subscription name for ephemeral delivery.
- The envelope also carries `AggregateID`, `Sequence`, `EventType`, and [`Metadata`](#event-metadata).
  Use `ID` to deduplicate work. Each durable handler needs its own cursor name.
- Omit `EventTypes` to receive all compatible versions. To select one stored
  version, supply its exact current or historical name. Aggregate type and
  natural key filters still apply.
- Typed handlers default to one event per batch. A decoding or handler error
  follows the same retry and dead-letter rules as a serialized batch. If you
  increase `BatchSize`, earlier callbacks in a failed batch can run again.
- Use `RunSubscription` or `RunEphemeralSubscription` for serialized batches
  or multiple event types.

Run the [typed example](examples/typed_subscription_example/main.go) with
`go run ./examples/typed_subscription_example` to see both handlers in action.

### Durable subscriptions

Use `EventStore.RunSubscription(ctx, name, filter, start, opts, handler)` to create or update the subscription metadata, claim the lease, and stream events:

```go
ctx := context.Background()
opts := evercore.Options{
    BatchSize:    200,
    PollInterval: 300 * time.Millisecond,
    Lease:        15 * time.Second,
}
filter := evercore.SubscriptionFilter{
    AggregateType: "PaymentState",
    EventTypes:    []string{"PaymentSettled"},
}
err := store.RunSubscription(
    ctx,
    "payments-settled",
    filter,
    evercore.StartFrom{Kind: evercore.StartBeginning},
    opts,
    func(_ context.Context, events []evercore.SerializedEvent) error {
        for _, event := range events {
            // process and persist side effects
        }
        return nil
    },
)
if errors.Is(err, evercore.ErrSubscriptionAlreadyOwned) {
    // Another worker holds the lease. Wait for half the lease duration and retry.
}
```

Tips
- Always wrap the call in a retry loop to handle `evercore.ErrSubscriptionAlreadyOwned`.
- Renewing leases and advancing the cursor are handled for you; only return `nil` when your work is durable.
- Toggle `Active` in the `subscriptions` table to pause a runner without code changes.

### Retries and dead letters

Both runners stop on the first handler error by default. Configure retries
on `Options` to redeliver the entire batch. For example, the following allows
three attempts in total and sends failures to an application-provided sink.

```go
opts := evercore.Options{
    BatchSize:  1,
    MaxRetries: 2,
    RetryDelay: time.Second,
    DeadLetter: func(ctx context.Context, batch []evercore.SerializedEvent, cause error) error {
        return saveFailedBatch(ctx, batch, cause)
    },
}
```

A durable cursor advances past a batch only after the handler or dead-letter
callback returns nil. If retries run out and the callback is absent or fails,
the runner returns an error and leaves the batch unacknowledged. Cancellation
interrupts retry waits. Ephemeral runners keep no durable cursor.

Use `BatchSize: 1` to isolate individual failures. With larger batches, make
both callbacks idempotent by event ID, including when only part of a batch
succeeded. Persist failed events before acknowledging them. Set the durable
lease longer than a handler or sink call. The runner renews during retry waits.

### Ephemeral subscriptions

Use `EventStore.RunEphemeralSubscription(ctx, filter, start, opts, handler)` when you want the same filtering/query pipeline without persisting subscription metadata. The API is identical except there is no `name`, `Lease`, or DB writes:

```go
_ = store.RunEphemeralSubscription(
    ctx,
    evercore.SubscriptionFilter{EventTypes: []string{"CacheInvalidated"}},
    evercore.StartFrom{Kind: evercore.StartEnd},
    evercore.Options{BatchSize: 50, PollInterval: 250 * time.Millisecond},
    func(_ context.Context, batch []evercore.SerializedEvent) error {
        invalidate(batch)
        return nil
    },
)
```

### Database subscription examples

Use a test database. These examples seed sample events and stop after delivery or a timeout.

- Durable Postgres: `examples/subscription_postgres_example/main.go`
  - Env: `PG_TEST_RUNNER_CONNECTION=postgres://user:pass@host:5432/db?sslmode=disable`
  - Run: `go run examples/subscription_postgres_example/main.go`
- Durable SQLite: `examples/subscription_sqlite_example/main.go`
  - Env (optional): `SQLITE_TEST_RUNNER_CONNECTION=sqlite:///path/to/db.sqlite?cache=shared` (defaults to in-memory)
  - Run: `go run examples/subscription_sqlite_example/main.go`

## Development

Install [just](https://just.systems/) and run `just --list` to see the available recipes. Running `just` builds evercoregen, generates the integration test code, and runs the unit tests.

Use the scratch directory for experimentation:

```bash
just scratch  # Runs scratch/main.go
```

## Architecture

Key components:

- `EventStore`: Core coordinator
- `StorageEngine`: Pluggable storage interface
- `Aggregate`: Domain object interface
- `EventState`: Event interface
- `StateAggregate`: Generic state container

## Hints

- To preload type IDs at startup, call `store.Warmup(ctx, registry.AggregateTypes(), registry.EventTypes())` and check the returned error.
- Use separate databases for your event store and your relational model (especially if using SQLite).
