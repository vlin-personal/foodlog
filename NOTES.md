# Notes

Thinking through the spec before writing code.

## What has to stay true

1. New key + valid request = exactly one entry, key and entry saved together or not at all.
2. Same key, same food / servings / timestamp -> return the original entry, store nothing.
3. Same key, different values -> 409. Original untouched.
4. Missing key, bad input, unknown food -> nothing stored, key still free to use.
5. Two requests racing with the same key -> one row. Want the DB to decide this, not my code.
6. Survives restart.
7. Entry belongs to the UTC day of its timestamp, [00:00Z, next 00:00Z).
8. Errors: stable code + request ID. No stack traces, no echoing the body back.

2-5 is the real exercise. The rest is normal CRUD.

## Decisions

**Matching a retry.** Spec says "numeric servings" and "timestamp string". So `1` = `1.0`, but `Z` is not `+00:00` even though it's the same instant. Going with what the spec literally says. A retrying client sends the same bytes anyway.

**Status codes.** 400 for bad JSON / bad fields, and say which field. 422 `unknown_food` when the request is fine but the food doesn't exist. Thought about 404 but that reads like the URL is wrong. 201 on create, 200 + same body on replay.

**Key** in an `Idempotency-Key` header, not the body. Body stays just food log data. Same as Stripe.

**Timestamps.** RFC 3339, `Z` or `+/-hh:mm`. No offset -> 400. Keep the raw string for matching, plus a UTC copy for the day query. Future times OK.

**Schema.** Leaning toward one table with the key as a UNIQUE column on entries, instead of a separate keys table. Entries never change and keys never expire, so the entry row is the replay answer. Not 100% sure yet, will see when I write the store.
-> Went with one table. Held up fine, see internal/store/schema.sql.

**Write.** Single `INSERT ... ON CONFLICT DO NOTHING RETURNING id`, then on conflict read the row and compare. Avoids a check-then-insert gap. Should also work on Postgres if this ever needs more than one instance.

**Order of checks:** key -> JSON -> fields -> food exists -> insert. All rejections before the write, so bad requests can't reserve a key.

**Entry ID** is an integer from SQLite. Stable and simple. It leaks the entry count, which doesn't matter for one user.

Field names match case-insensitively (stdlib json behavior). "Servings" is accepted as servings. Not worth custom parsing to reject it.

Unknown field name is read from the json error text (no typed error in encoding/json). Brittle if Go changes the wording, but a test catches it. Long names are cut to 64 characters so the error never echoes much of the body.

Smaller: no max on servings (spec only says positive). Reject unknown JSON fields. Foods as a seeded table.

## Tests the spec wants

- Rule tests: validation, retry matching (`1`/`1.0`, `Z`/`+00:00`, field order).
- API: create + list, UTC boundary (`2026-01-02T00:30:00+01:00` -> 01-01), empty day -> `[]`, bad input, unknown food.
- Real SQLite: matching retry, conflicting retry (stored values unchanged), overlapping same-key writes -> 1 row.
- Bad input / unknown food -> 0 rows, same key still works after.
- Restart: reopen the DB file, replay -> same ID, 1 row. Manual steps in README too.

## What changed while building

**SQLite driver:** modernc (pure Go). Reviewers don't need a C compiler. Slower than the cgo driver, doesn't matter here.

**Concurrency test:** at first it passed even with select-then-insert, because database/sql only kept 2 idle connections and the goroutines never overlapped. warmPool opens 20 connections first. Now the broken version fails and the real one passes.

**Fixed-width UTC time.** Go's RFC 3339 output drops trailing zeros, so `10:00:00.5Z` sorted before `10:00:00Z` as text. Store uses a fixed 9-digit fraction instead. TestListByDayUTCBoundary covers it.

**Year range.** Found that a timestamp like `9999-12-31T23:30:00-01:00` becomes year 10000 in UTC and breaks the fixed-width sort. Validate now rejects anything outside year 0000-9999 in UTC.

## Using AI

Each step I gave it CLAUDE.md, NOTES.md and api/openapi.yaml, and asked for a plan before code.

- Contract: no 500 response, healthz missing X-Request-Id. Caught by checking against the spec, had it add both.
- Comments were too long and repeated what the names already said. Added a comment rule to CLAUDE.md so it applies to every step, not just this file.
- Validation: first version hand-parsed JSON tokens (~70 lines) to catch duplicate keys. Too much for the value. Switched to json.Decoder + DisallowUnknownFields, accepted last-value-wins for duplicates. Kept its test table, then broke the offset and servings checks by hand to confirm tests fail.
- Store: the agent noticed its own concurrency test passed with select-then-insert and added warmPool. I re-ran the broken version myself to confirm it fails. (TestCreateConcurrentSameKey, TestConcurrentSameKeyCreatesOne)

## Known gaps

- 404/405 come back as Go's plain text, not the Error schema. The contract doesn't define them.
- A panic drops the connection instead of returning a JSON 500. Nothing leaks.
- Keys never expire.
- Store.WarmPool exists only so concurrency tests really overlap.