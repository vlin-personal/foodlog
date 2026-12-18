# foodlog

## Prerequisites

- Go 1.27.5 or later (the version in `go.mod`)
- git

SQLite comes from a pure-Go driver, so you don't need a C compiler or a `sqlite3` install.

## Run

```bash
git clone https://github.com/vlin-personal/foodlog.git
cd foodlog
go run ./cmd/foodlog
```

The server listens on port 8080 and stores data in `foodlog.db` in the current directory. If the file doesn't exist, it is created with the schema and these seeded foods: `apple`, `banana`, `brown_rice`, `greek_yogurt`, `oatmeal`.

| Variable | Default | Meaning |
|---|---|---|
| `FOODLOG_DB` | `foodlog.db` | Path to the SQLite file |
| `PORT` | `8080` | Port to listen on |

```bash
FOODLOG_DB=other.db PORT=8081 go run ./cmd/foodlog
```

Ctrl+C stops the server. In-flight requests finish, then the database is closed.

The API contract is [api/openapi.yaml](api/openapi.yaml).

## Test

```bash
go vet ./... && go test -count=1 ./...
```

CI runs this same command ([.github/workflows/ci.yml](.github/workflows/ci.yml)). The tests create their own SQLite files in temporary directories, so there is nothing to set up.

## Example

Start the server on a database file that doesn't exist yet, so the `id` matches the output below:

```bash
FOODLOG_DB=demo.db go run ./cmd/foodlog
```

In a second terminal, log an entry:

```bash
curl -s -w 'HTTP %{http_code}\n' -X POST http://localhost:8080/v1/entries \
  -H 'Content-Type: application/json' \
  -H 'Idempotency-Key: demo-1' \
  -d '{"food_id":"oatmeal","servings":1.5,"eaten_at":"2026-01-02T00:30:00+01:00"}'
```

Expected output. `created_at` is the time you ran the command.

```
{"id":1,"food_id":"oatmeal","servings":1.5,"eaten_at":"2026-01-02T00:30:00+01:00","created_at":"2026-12-18T05:57:39.9833311Z"}
HTTP 201
```

Run the same command again. This is a retry with the same key and the same values, so it returns the original entry with status 200 and stores nothing new:

```
{"id":1,"food_id":"oatmeal","servings":1.5,"eaten_at":"2026-01-02T00:30:00+01:00","created_at":"2026-12-18T05:57:39.9833311Z"}
HTTP 200
```

Now reuse the key with different servings:

```bash
curl -s -w 'HTTP %{http_code}\n' -X POST http://localhost:8080/v1/entries \
  -H 'Content-Type: application/json' \
  -H 'Idempotency-Key: demo-1' \
  -d '{"food_id":"oatmeal","servings":2,"eaten_at":"2026-01-02T00:30:00+01:00"}'
```

Expected output. `request_id` is different on every request and matches the `X-Request-Id` response header.

```
{"code":"idempotency_conflict","message":"Idempotency-Key was already used with different values.","request_id":"104645b066587b31"}
HTTP 409
```

## Restart check

1. Start the server on a new database file:

   ```bash
   FOODLOG_DB=restart.db go run ./cmd/foodlog
   ```

2. In a second terminal, create an entry and note its `id` and `created_at`:

   ```bash
   curl -s -w 'HTTP %{http_code}\n' -X POST http://localhost:8080/v1/entries \
     -H 'Content-Type: application/json' \
     -H 'Idempotency-Key: restart-1' \
     -d '{"food_id":"oatmeal","servings":1,"eaten_at":"2026-01-02T00:30:00+01:00"}'
   ```

   Expected: `HTTP 201`.

3. Stop the server with Ctrl+C. It logs `shutting down`.
4. Start it again on the same file with the command from step 1.
5. Run the command from step 2 again. Expected: `HTTP 200`, with the same `id` and `created_at` as in step 2.
6. List the day:

   ```bash
   curl -s 'http://localhost:8080/v1/entries?date=2026-01-01'
   ```

   Expected: `entries` contains exactly one entry, the one from step 2. It is listed under 2026-01-01 because `2026-01-02T00:30:00+01:00` is 23:30 on 2026-01-01 in UTC.

   ```
   {"date":"2026-01-01","entries":[{"id":1,"food_id":"oatmeal","servings":1,"eaten_at":"2026-01-02T00:30:00+01:00","created_at":"2026-12-18T05:58:00.0036222Z"}]}
   ```

## Why Go + SQLite
Small stdlib HTTP server, one binary, easy to test concurrency with goroutines. SQLite (pure Go driver) means no setup for reviewers and a real unique constraint to lean on.
Tradeoff: one writer at a time, and one instance only. Fine here, not for scale.

## Design and boundaries
- internal/foodlog: rules. Validation and retry matching. No HTTP, no SQL.
- internal/store: SQLite. The only place duplicates are prevented.
- internal/httpapi: request parsing, status codes, error shape.
- cmd/foodlog: wiring only.

## Where to make a change
New validation rule: internal/foodlog/entry.go + entry_test.go.
New field: contract first (api/openapi.yaml), then foodlog, store schema, httpapi.

## Data model
foods(id, name), seeded. entries(id, idempotency_key UNIQUE, food_id FK, servings, eaten_at as sent, eaten_at_utc fixed width, created_at). The key lives on the entry row since entries never change.

## Assumptions
See NOTES.md. Short version: 1 == 1.0 servings, "Z" != "+00:00", unknown food is 422, keys never expire.

## Reliability
Duplicate prevention is one INSERT ... ON CONFLICT DO NOTHING on a UNIQUE key, never check-then-insert. TestCreateConcurrentSameKey fails if you swap in a SELECT first.

## Before more traffic
Postgres instead of SQLite (same insert works), key expiry, and a fast "in progress" response instead of waiting on the write lock.

## AI use
See NOTES.md "Using AI".
