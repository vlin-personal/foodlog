# CLAUDE.md

Food log backend for a take-home. Go + SQLite. Read NOTES.md first, the rules there matter more than anything here.

## Layout

- cmd/foodlog - main, wiring only
- internal/foodlog - domain rules (validation, retry matching). No HTTP, no SQL.
- internal/store - SQLite. Schema, insert, list.
- internal/httpapi - handlers, error responses, request ID.
- api/openapi.yaml - the contract. Update it when a route or response changes.

httpapi and store can import foodlog. foodlog imports nothing internal.

## Rules

- Duplicate prevention happens in the DB (UNIQUE on idempotency_key). Never do select-then-insert to check a key.
- All validation happens before the insert. A bad request must not touch the DB.
- Tests use a real SQLite file in t.TempDir(), not :memory: and not mocks.
- Tests check what got stored, not just the status code.
- Stdlib first. Ask me before adding a dependency.
- No interfaces with only one implementation. No extra layers.
- Don't edit NOTES.md or README "why" sections, I write those.
- Comments: brief. Don't restate what a good name already says. Comment only to explain a design decision or something a teammate would trip on (like Z vs +00:00).

## Commands

- make test  (go vet + go test ./...)
- make run
