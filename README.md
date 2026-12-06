<p align="center">
  <img src="assets/logo.svg" alt="Flagship logo: a ship carrying a Go-gopher-style mascot, flying a toggle-switch flag from its mast" width="220">
</p>

<h1 align="center">Flagship</h1>

<p align="center">
  <a href="https://github.com/hrtsegv/flagship/actions/workflows/ci.yml"><img src="https://github.com/hrtsegv/flagship/actions/workflows/ci.yml/badge.svg" alt="CI status"></a>
</p>

Flagship is a self-hosted feature-flag platform written in Go. It lets a team
change application behavior at runtime — enabling a feature, rolling it back,
ramping it out gradually — without redeploying.

> **Status:** actively in development. The control plane (projects,
> environments, boolean flags) is backed by PostgreSQL, a local-evaluation Go
> SDK and a versioned config-sync protocol with a live SSE push transport are
> working end-to-end — server and SDK client both. See
> [Roadmap](#roadmap) for what's next.

## Project goal and scope

Build a complete, reliable, self-hosted feature-flag platform that a team can
deploy and operate as **one Flagship server backed by PostgreSQL**. Completion
means the flag-management workflow, local Go SDK evaluation, synchronization,
access control, and day-to-day operations work end to end.

The supported deployment has one active control-plane instance. PostgreSQL
holds durable state; live event delivery stays within the server process.
Multiple applications and application instances can each use the Go SDK,
evaluate flags locally, and keep their configuration current from that server.

Horizontal scaling, clustered control planes, cross-instance event delivery,
leader election, and multi-region coordination are outside the project scope.
They are not prerequisites for completion or deferred roadmap milestones.

The project is complete when:

- Teams can manage projects, environments, and boolean flags through the API
  and a dashboard, with authenticated administration and scoped SDK read access.
- Targeting rules and deterministic percentage rollouts evaluate locally with
  documented behavior for missing attributes and fallback values.
- Configuration survives server restarts. SDKs retain their last-known-good
  configuration during outages and converge after reconnects, expired replay
  history, or slow-consumer event loss, even without another flag mutation.
- Durable audit history records changes and supports rollback through a new
  versioned mutation, preserving the configuration-version invariants.
- Operators have health/readiness checks, useful logs and metrics, graceful
  shutdown, and documented deployment, upgrade, backup, and restore procedures.
- End-to-end, PostgreSQL, and concurrency tests verify these workflows, with
  documented capacity limits for the single-instance deployment.

## Why

Feature flags are often evaluated in hot request paths, so a flag check
should never cost a network round-trip or become a new point of failure.
Flagship's core design constraint is:

> Flag evaluation happens **locally**, inside the application process — never
> as a request to the Flagship server.

The control plane's job is to manage configuration. The SDK's job is to hold
a local copy of that configuration and evaluate it in memory, so the
application keeps working — serving its last-known-good configuration —
even if Flagship itself is temporarily unreachable.

```text
Control Plane                          Application
┌─────────────────────┐                ┌───────────────────────────┐
│ Flagship HTTP API   │  configuration │ Flagship Go SDK           │
│ Projects/Envs/Flags │ ─────────────►  │ Snapshot (version+flags)  │
│ PostgreSQL storage  │                │ client.Bool(key, default) │
└─────────────────────┘                └───────────────────────────┘
```

## What's implemented

**Control plane** — an HTTP API backed by a PostgreSQL repository (an
in-memory implementation of the same interfaces also exists and is what the
fast unit test suite uses, but the server binary requires PostgreSQL):

- Create/list **projects**
- Create/list **environments** (scoped to a project)
- Create/list/get/update/delete **boolean feature flags** (scoped to an
  environment) — a deleted flag's key becomes reusable
- Authenticated administration and environment-scoped SDK tokens for
  snapshot and stream access, with issuance, rotation, and revocation
- Server-generated IDs, enforced key-uniqueness invariants, and a
  version counter that increments on every flag mutation, including deletes
- `GET .../configuration` — an environment's full current config plus a
  configuration version (its own counter, independent of any single flag's
  version) — the sync protocol's authoritative recovery endpoint, below
- `GET .../stream` — a live Server-Sent Events feed of that environment's
  configuration changes, with resume-after-disconnect via `Last-Event-ID`
  and no gap or duplicate at the replay→live handoff
- Consistent JSON error responses (`404` for missing resources, `409` for
  key conflicts, `400` for validation failures, `413` for oversized bodies)
- Configurable listening, graceful shutdown, structured lifecycle and request
  logs, health probes, and HTTP and SSE metrics. SSE writes have a renewable
  timeout. See [Observability](#observability).

**Go SDK** (root package, `flagship`) — local, concurrency-safe boolean flag
evaluation, plus the client-side half of the versioned sync protocol:

- `client.Bool(key, default)` never makes a network call and never returns a
  zero value in place of your fallback
- An immutable, versioned configuration `Snapshot` that the client holds
  behind an atomic pointer — safe to read from many goroutines while a new
  snapshot is being installed
- `Client.ApplyEvent` applies one versioned `ConfigEvent` at a time, strictly
  sequentially: stale/duplicate events are ignored, and any gap (or no
  snapshot yet) reports `ErrVersionGap` instead of guessing
- `FetchSnapshot` — the one recovery mechanism for every kind of gap: fetch
  the authoritative configuration and install it wholesale; incomplete or
  malformed snapshots are rejected
- `flagship.Sync` — run it in a goroutine and it connects to `/stream`,
  applies events as they arrive, recovers from a gap on the *same*
  connection (no reconnect needed), and reconnects with jittered
  exponential backoff if the connection drops
- Unavailable replay history triggers a `configuration.reset` frame and an
  immediate snapshot fetch on the same connection. A slow subscriber whose
  buffer fills is disconnected so it reconnects and catches up, even when
  there are no further flag changes.
- Sync retries timed-out snapshot requests, stream connections, and stalled
  streams while local reads continue using the last valid snapshot.

**Still to build:** project and environment lifecycle management and release readiness. See [Roadmap](#roadmap). Multi-instance control-plane operation
is outside the [project scope](#project-goal-and-scope).

## Quick start

The server requires PostgreSQL and an administrator bearer token. Set
`DATABASE_URL` and generate a random 32-byte secret encoded as 64 hexadecimal
characters. Pending schema migrations run on startup.

After starting the server, open [the admin console](http://localhost:8080/dashboard/)
and sign in with `FLAGSHIP_ADMIN_TOKEN`. The console is shipped in the Go
binary and talks to the API on the same origin.

```bash
export DATABASE_URL=postgres://user:pass@localhost:5432/flagship?sslmode=disable
export FLAGSHIP_ADMIN_TOKEN="$(openssl rand -hex 32)"
go run ./cmd/flagship
```

The default listen address is `:8080`; set `HTTP_ADDR` to override it.
`SHUTDOWN_TIMEOUT` defaults to `10s` and must be a positive Go duration.
SIGINT/SIGTERM cancels active streams, stops accepting requests, and gives
handlers up to that timeout to finish before closing remaining connections.

`GET /healthz` reports process liveness. `GET /readyz` checks PostgreSQL with
a two-second deadline and returns `503` when the database is unavailable.
Normal HTTP requests have a five-second header timeout, a 15-second read
timeout, and a 30-second write timeout. SSE renews the write deadline for
every frame, so healthy streams can stay open while stalled writes time out.

Create a project, an environment, and a flag, then read it back. Run the
commands with the same `FLAGSHIP_ADMIN_TOKEN` set in your shell.

Mutation requests accept one JSON object containing only supported fields,
with a 1 MiB body limit. Unknown fields, trailing JSON/data, and a `null` body
are rejected before any mutation. An empty flag patch (`{}`) remains valid
and increments versions as usual.

```bash
curl -s -X POST localhost:8080/api/v1/projects \
  -H "Authorization: Bearer $FLAGSHIP_ADMIN_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"key":"ecommerce","name":"Ecommerce"}'

# Set PROJECT_ID to the ID in the project response.
curl -s -X POST "localhost:8080/api/v1/projects/$PROJECT_ID/environments" \
  -H "Authorization: Bearer $FLAGSHIP_ADMIN_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"key":"production","name":"Production"}'

# Set ENVIRONMENT_ID to the ID in the environment response.
curl -s -X POST "localhost:8080/api/v1/environments/$ENVIRONMENT_ID/flags" \
  -H "Authorization: Bearer $FLAGSHIP_ADMIN_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"key":"new-checkout","name":"New Checkout","enabled":false}'

# Set FLAG_ID to the ID in the flag response.
curl -s -X PATCH "localhost:8080/api/v1/flags/$FLAG_ID" \
  -H "Authorization: Bearer $FLAGSHIP_ADMIN_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"enabled":true}'

curl -s -X POST "localhost:8080/api/v1/environments/$ENVIRONMENT_ID/sdk-tokens" \
  -H "Authorization: Bearer $FLAGSHIP_ADMIN_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"name":"checkout-service"}'
# Enter the response's token value, then press Enter.
read -rs FLAGSHIP_SDK_TOKEN
export FLAGSHIP_SDK_TOKEN

curl -s "localhost:8080/api/v1/environments/$ENVIRONMENT_ID/configuration" \
  -H "Authorization: Bearer $FLAGSHIP_SDK_TOKEN"
# {"version":2,"environment":"production","flags":[{"key":"new-checkout","enabled":true}]}

curl -s -N "localhost:8080/api/v1/environments/$ENVIRONMENT_ID/stream" \
  -H "Authorization: Bearer $FLAGSHIP_SDK_TOKEN"
# id: 1
# event: configuration.updated
# data: {"environment":"production","version":1,"type":"flag_created","flag_key":"new-checkout","enabled":false}
#
# (stays open; further flag changes appear here live, in real time)
```

From a Go application, `flagship.Sync` is the client for that stream —
bootstrap, connect, and keep applying events, all in one call:

```go
client := flagship.NewClient(nil)
go flagship.Sync(ctx, client, flagship.SyncConfig{
	BaseURL:       "http://localhost:8080",
	EnvironmentID: environmentID,
	Token:         os.Getenv("FLAGSHIP_SDK_TOKEN"),
})
// client.Bool("new-checkout", false) now reflects live changes to the
// flag, made through the API above, with no restart and no polling.
```

`SyncConfig.SnapshotTimeout` and `StreamConnectTimeout` each default to
10 seconds. The first covers the full snapshot fetch, including its body.
The second covers the wait for SSE response headers. `StreamIdleTimeout`
defaults to 60 seconds per complete SSE frame, including server heartbeats,
which arrive every 20 seconds. Snapshot bodies are capped at 32 MiB and
individual SSE frames at 16 MiB. The standalone `FetchSnapshotWithToken` uses
the same size cap and a 10-second deadline.

[`example/`](example/) is a small, runnable version of exactly this: it
connects, prints a flag's value, and keeps printing it live as you flip it
through the API — no restart, no polling.

```bash
go run ./example -environment="$ENVIRONMENT_ID"
# In another terminal, use the authenticated PATCH command above to flip the flag.
# the running example prints the new value immediately
```

A `Snapshot` can also be constructed directly to evaluate flags locally
without a server:

```go
package main

import (
	"fmt"

	"github.com/hrtsegv/flagship"
)

func main() {
	snapshot := flagship.NewSnapshot("production", 1, []flagship.Flag{
		{Key: "new-checkout", Enabled: true},
	})
	client := flagship.NewClient(snapshot)

	fmt.Println(client.Bool("new-checkout", false)) // true
	fmt.Println(client.Bool("does-not-exist", false)) // false (fallback)
}
```

## Targeting rules

A flag's `enabled` value is its default. To enable a feature for the pro plan while keeping it off for other callers, send this JSON in an authenticated flag create or patch request.

```json
{
  "enabled": false,
  "rules": [{"attribute": "plan", "equals": "pro", "enabled": true}]
}
```

```go
enabled := client.BoolWithAttributes("new-checkout", false, map[string]string{"plan": "pro"})
```

Rules run locally in array order. The first exact, case-sensitive string match supplies the result. A missing attribute skips that rule. An explicitly supplied empty string can match an empty `equals` value. When no rule matches, a caller with a subject ID can participate in a percentage rollout. Other calls return the flag’s configured default. An unknown flag or missing snapshot returns the caller's fallback.

Patching with `rules` replaces the full list. Omit the field to preserve it or send `"rules":[]` to clear it. To turn a feature off for everyone, patch the flag with `{"rules":[],"rollout_percent":null,"enabled":false}`.

## Percentage rollouts

Set `{"rollout_percent":25}` in a flag patch to enable the feature for approximately 25% of identified subjects. Pass a stable identifier such as an account ID to the Go SDK. The SDK evaluates it locally.

```go
enabled := client.BoolForSubject("new-checkout", false, accountID, attributes)
```

A matching targeting rule wins. Otherwise, a configured rollout returns true for subjects whose bucket is below the percentage and false for the rest. Increasing the percentage keeps existing participants enabled. With an empty subject ID or an unset rollout, the SDK uses the flag’s `enabled` value. A missing flag or snapshot uses the caller’s fallback. `Bool` and `BoolWithAttributes` supply no subject ID.

The API accepts integers from 0 through 100. On a patch, omit `rollout_percent` to preserve the setting or send `null` to clear it. A configured 0% disables participation even when the flag default is true. At 100%, every identified subject participates unless a targeting rule overrides it.

**Bucket calculation.** Hash the ASCII prefix `flagship.rollout.v1` followed by a NUL byte with SHA-256, then feed the environment key, flag key, and subject ID into the same hash in that order. Encode each string as its eight-byte unsigned big-endian byte length followed by its UTF-8 bytes, without normalization. Interpret the first eight digest bytes as an unsigned big-endian integer and take its remainder modulo 100. For environment `production` and flag `target`, subject `bob` is in bucket 27 and starts participating at 28%.

## Admin console

Open `/dashboard/` on the Flagship server. The console uses the operator
credential and keeps it in memory for the current page. Reloading or signing
out clears it. Serve the console over HTTPS when accessing it remotely.

- Create projects and environments and switch between them in the sidebar.
- Search, create, edit, and delete flags. Edit ordered targeting rules and
  rollout percentages in the flag editor.
- Inspect before and after states in Change history. Look up a deleted flag
  by ID, or use the history view opened immediately after deletion.
- Issue and revoke scoped SDK tokens. Copy the token from the issuance dialog.

## Flag history and rollback

Use the operator credential to read a flag's history, including after deletion. Keep the flag ID to look up its history if it is deleted.

```bash
curl -sS -H "Authorization: Bearer $FLAGSHIP_ADMIN_TOKEN" \
  "http://localhost:8080/api/v1/flags/$FLAG_ID/history"
```

The endpoint returns up to 50 entries in descending configuration version order. To read the next page, append `?before_version=<last config_version>`. An empty array means there are no entries for that flag and cursor. Each entry records its `config_version`, operation, actor, timestamp, and the full flag state before and after. A null state indicates the flag was absent. Admin API changes are attributed to `operator`, the shared administrator identity. History starts with the first change recorded after migration 0005.

To restore the state immediately before a change, send its environment configuration version from the history response.

```bash
curl -sS -X POST \
  -H "Authorization: Bearer $FLAGSHIP_ADMIN_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"config_version":12}' \
  "http://localhost:8080/api/v1/flags/$FLAG_ID/rollback"
```

Rollback restores the full recorded state, so it also replaces any intervening edits to that flag. Rolling back a creation removes the flag. Rolling back a deletion can restore the original flag ID and key with a new flag version. The API returns 409 if another flag owns that key or the requested removal targets an already absent flag, and 404 if the selected change does not belong to that flag. A successful response contains the new history entry with `operation: "rollback"` and `rollback_of` pointing to the selected change. SDKs receive an ordinary create, update, or delete event at the new configuration version.

## Access control

The operator token in `FLAGSHIP_ADMIN_TOKEN` grants access to all API routes.
Use `Authorization: Bearer <token>` for API requests. Missing, invalid, and
revoked credentials return HTTP 401. Valid tokens with insufficient scope
return HTTP 403. The health and metrics endpoints remain available to
infrastructure probes and scrapers. Use HTTPS at the deployment ingress
when credentials travel over a network. [Bearer token usage](https://www.rfc-editor.org/rfc/rfc6750.html)

Administrators issue and list credentials at
`/api/v1/environments/{environmentID}/sdk-tokens`. A token grants read access
to `/configuration` and `/stream` for that environment ID. It cannot list or
change flags, discover other environments, or manage credentials.
The creation response returns the secret once. PostgreSQL stores its digest
and the list response contains metadata only.

To rotate an SDK credential, issue a replacement, update the application
and restart its sync loop with the new token, then send an authenticated
`DELETE /api/v1/environments/{environmentID}/sdk-tokens/{tokenID}` for
the old ID. Deletion is idempotent and cancels open streams using that
credential on the active server. To rotate the operator token, change
`FLAGSHIP_ADMIN_TOKEN` and restart the server.

The SDK supplies `SyncConfig.Token` on bootstrap, recovery, and stream
requests. `FetchSnapshotWithToken` supplies it for one-shot requests.
Requests using those token options stop at redirects. `Sync` stops on a
returned redirect, 401, 403, or 404 and leaves the last valid snapshot
available for local evaluation. Inspect `*flagship.HTTPStatusError` with
`errors.As` to handle those responses.

## Observability

`GET /metrics` serves [Prometheus text metrics](https://prometheus.io/docs/instrumenting/exposition_formats/)
on the same listener as the API. Scrape that path from Prometheus or inspect
it locally with `curl -fsS http://localhost:8080/metrics`. Keep the listener,
including metrics and health probes, on the network used by your applications
and operators.

| Metric | What to look for |
| --- | --- |
| `flagship_http_requests_total` | Completed requests grouped by registered route and status. Filter `status=~"5.."` to identify failing endpoints. |
| `flagship_http_request_duration_seconds_total` | Cumulative request time by the same labels. Divide its rate by the request-count rate to get mean duration. For the stream route this measures session length. |
| `flagship_sse_active_streams` | Open stream handlers, including streams still replaying. |
| `flagship_sse_starts_total` | Streams started in `live`, `replay`, or `reset` mode. Rising reset counts indicate clients need full snapshots after missing retained history or requesting a version ahead of the server. |
| `flagship_sse_setup_errors_total` | Stream setup failures, including replay database errors. Those errors return HTTP 500 before SSE starts. |
| `flagship_sse_write_errors_total` | Streams ended by a write or flush failure, including disconnects observed during writes. |
| `flagship_sse_subscriber_overflows_total` | Slow subscribers evicted when their delivery buffers filled. A rejected delivery affects that subscriber, and it can recover by reconnecting. |

The server emits one JSON request log on completion with the route pattern,
status, and duration. Responses with a 5xx status log at error level. Paths
with resource IDs, headers, query strings, and bodies are omitted from request
telemetry. Counters reset when the server process restarts.

For a stale SDK, check its `SyncConfig.OnError` output and the error returned
by `Sync`. On the server, check `/readyz`, configuration and stream status
counts, and the SSE setup, reset, and overflow counters. A successful
configuration fetch or stream write confirms server delivery. The SDK still
has to validate and install the configuration locally.

## Architecture

The control plane follows a straightforward layered structure:

```text
HTTP transport  →  application/use cases  →  domain  →  repository
(internal/httpapi) (internal/app)            (internal/domain) (internal/postgres, internal/memory)
```

- **`internal/domain`** — `Project`, `Environment`, `Flag`, and the
  invariants that must hold regardless of transport or storage (unique keys,
  a flag versions up on every update, etc).
- **`internal/postgres`** — the repository implementation the server binary
  actually runs on: schema migrations, a connection pool, and one repository
  per aggregate, each mutation and its config-event/version bump committed
  in a single transaction.
- **`internal/memory`** — a mutex-guarded, in-memory implementation of the
  same repository interfaces, kept around because it's what the fast,
  DB-free unit test suite (and `internal/app`/`internal/httpapi`'s own
  tests) constructs directly.
- **`internal/app`** — orchestrates use cases: validates input, checks that
  a parent resource exists before creating a child, assigns server-side IDs.
  Depends only on the repository interfaces, not on either implementation.
- **`internal/httpapi`** — decodes/encodes JSON and maps domain errors to
  HTTP status codes. No domain logic lives here.

The **SDK** (root package) is deliberately independent of all of the above —
it has no import of `internal/httpapi` or `internal/memory`, and never will.
It's the data-plane half of the system: give it a `Snapshot`, and it
evaluates flags against it in memory. How that snapshot gets there —
constructed directly, fetched once with `FetchSnapshot`, or kept live with
`Sync` — is a separate concern the SDK doesn't need to know about.

## Design decisions worth knowing about

- **Local evaluation is non-negotiable.** `Client.Bool` reads from an
  in-memory snapshot; there is no code path from it to the network. This is
  the whole point of the project, not an optimization.
- **Snapshots are immutable and replaced atomically.** Rather than mutating
  individual flags, the SDK holds a snapshot behind an `atomic.Pointer` and
  swaps it wholesale via compare-and-swap. This means concurrent
  `Bool()` calls never observe a half-updated configuration, and there's no
  lock contention on the read path.
- **Versions are compared, not trusted.** Installing a snapshot only
  succeeds if its version is strictly newer than what's currently held. An
  older or equal-version snapshot is silently rejected, whether it arrives
  via a full fetch or as one `ConfigEvent` in a sequence. A configured client
  also rejects snapshots from a different environment. Unsupported next-version
  mutation types or empty flag keys return `ErrInvalidEvent` without advancing
  state; `Sync` recovers through an authoritative snapshot.
- **A gap is a gap, however it happened.** `ApplyEvent` doesn't distinguish
  "missed one update" from "brand new client" — both fail the same
  sequential check and get the same fix: fetch a full snapshot and install
  it. One recovery path instead of special-casing every way sync can fall
  behind.
- **Replay and going live are one atomic operation, not two.** A naive
  "read history, then subscribe" has a race: something can be recorded in
  between and land in neither. The server instead registers a live
  subscriber and reads replay history under the same lock recording an
  event uses, so there's no window for a gap or a duplicate at that
  handoff — by construction, not by careful timing.
- **IDs are server-generated**, using a small `crypto/rand`-based generator
  rather than a UUID dependency, since nothing beyond uniqueness and an
  opaque string was needed.

## Running tests

```bash
go test ./...
go test -race ./...   # requires cgo
go vet ./...
```

The PostgreSQL repository tests skip themselves unless `FLAGSHIP_TEST_DATABASE_URL`
points at a real database:

```bash
export FLAGSHIP_TEST_DATABASE_URL=postgres://user:pass@localhost:5432/flagship_test?sslmode=disable
go test ./internal/postgres/...
```

CI runs `go vet`, `gofmt`, `golangci-lint`, and the full test suite
(including the PostgreSQL tests, against a real Postgres service container)
on every push and pull request to `main`.

Tests cover: domain invariants (duplicate keys, version increments),
concurrency safety of the in-memory repositories, the full HTTP
create/get/list/update/delete flow and its error responses, the SDK's
evaluation/fallback/versioning/concurrency behavior (including snapshot
replacement racing against concurrent reads), the sync protocol
(sequential apply, stale/duplicate/gap handling, and gap recovery against
a real running server, not just a mock), the SSE transport (replay, live
delivery, the replay→live handoff proven gap/duplicate-free with a
deterministic concurrency test, slow-consumer non-blocking behavior, and
an end-to-end run against a real streamed HTTP connection), and `Sync`
itself (reconnect-after-drop with backoff, in-place gap recovery proven to
need exactly one connection, failing fast instead of retrying on a
wrong-environment event, and applying a real flag update end-to-end
against the real control plane with no polling).

## Roadmap

The goal is a complete single-instance platform as defined in
[Project goal and scope](#project-goal-and-scope). The existing foundation is:

- [x] Versioned sync protocol foundation (`ApplyEvent`, gap detection, snapshot recovery)
- [x] Server-side SSE transport (`/stream`, event log, replay-on-reconnect)
- [x] SDK-side SSE client (`flagship.Sync` — connect, apply events, reconnect with backoff)
- [x] PostgreSQL persistence for the control plane
- [x] Example application demonstrating the full loop end-to-end

Completion checklist, roughly in order:

- [x] Synchronization recovery: recover from expired replay history and
  slow-consumer event loss without waiting for another mutation; verify
  durable state across repository restarts and reconnect behavior end to end
- [x] Server operational hardening: configurable listen address, graceful
  shutdown, and HTTP timeouts compatible with long-lived SSE connections
- [x] SDK state validation and bounded, strict JSON mutation requests
- [x] SDK transport hardening: bounded bootstrap/recovery requests, stalled
  stream detection, and validation/size limits for SSE payloads
- [x] Observability: request/error and synchronization metrics, structured
  request logs, and operator guidance
- [x] Authentication/authorization: protected administration and scoped,
  read-only SDK credentials for configuration fetches and streams
- [x] Targeting rules: evaluate against application-supplied attributes such
  as country or plan, with explicit rule ordering and fallback semantics
- [x] Deterministic percentage rollouts using stable subject identifiers
- [x] Durable audit history, separate from the bounded sync event log, and
  rollback that creates a new configuration version
- [x] Dashboard for creating and browsing projects and environments, managing
  flags, targeting, rollouts, SDK tokens, and change history
- [ ] Project and environment lifecycle management, including metadata edits
  and archival
- [ ] Release readiness: deployment and upgrade instructions, backup/restore
  verification, full workflow tests, and documented single-instance capacity

See [the completion audit](docs/COMPLETION_AUDIT.md) for implementation evidence,
remaining gaps, and the acceptance checks for these milestones.

## Project layout

```text
cmd/flagship/       entrypoint — go run ./cmd/flagship
example/            runnable demo of the full sync loop — go run ./example
internal/domain/    entities + invariants
internal/postgres/  PostgreSQL repositories, schema migrations
internal/memory/    in-memory repositories (used by the fast test suite)
internal/app/       use cases / services
internal/httpapi/   HTTP handlers, routing, JSON (de)serialization
  dashboard/        embedded admin console
internal/idgen/     ID generation
client.go           SDK: Client, Bool(), ApplyEvent()
snapshot.go         SDK: Snapshot, Flag
event.go            SDK: ConfigEvent, the sync protocol's wire event
fetch.go            SDK: FetchSnapshot — bootstrap + gap recovery
sse.go              SDK: Server-Sent Events frame parsing
backoff.go          SDK: jittered exponential backoff for reconnects
sync.go             SDK: Sync — the SSE client, wired to ApplyEvent
```

See [CONTRIBUTING.md](CONTRIBUTING.md) for a fuller tour of the codebase and
how to get a local dev environment running.
