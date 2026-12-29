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
Each store can have its own registry. Registration panics on empty names,
duplicate names within a category, or a second name for the same event type.

| Registration | Purpose |
| --- | --- |
| `RegisterStateEvent[T](r)` | Register the payload passed to `Apply` or `NewStateEvent`. Replay wraps the decoded JSON in `StateEvent[T]`. |
| `RegisterEvent[T](r)` | Register a JSON event implementing `EventState`. The aggregate handles it in `ApplyEventState`. |
| `RegisterStateEventAs[T](r, name)` and `RegisterEventAs[T](r, name)` | Use a stable persisted name for writes and replay. |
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

Run all unit tests:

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

### Examples

- Durable Postgres: `examples/subscription_postgres_example/main.go`
  - Env: `PG_TEST_RUNNER_CONNECTION=postgres://user:pass@host:5432/db?sslmode=disable`
  - Run: `go run examples/subscription_postgres_example/main.go`
- Durable SQLite: `examples/subscription_sqlite_example/main.go`
  - Env (optional): `SQLITE_TEST_RUNNER_CONNECTION=sqlite:///path/to/db.sqlite?cache=shared` (defaults to in-memory)
  - Run: `go run examples/subscription_sqlite_example/main.go`
- Ephemeral: `examples/ephemeral_subscription_example/main.go`
  - Env (optional): `EVERCORE_DSN=postgres://...` or `sqlite:///...`; defaults to in-memory SQLite
  - Run: `go run examples/ephemeral_subscription_example/main.go`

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

- Use `store.Warmup()` as early as possible in your application.
- Keep the list of known aggregate and event types up to date to save database calls during normal operation.
- Use separate databases for your event store and your relational model (especially if using SQLite).
