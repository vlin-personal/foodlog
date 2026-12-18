// Package foodlog holds the domain rules: request validation and deciding
// whether a retry with a known idempotency key matches the original entry.
//
// No HTTP and no SQL here, and no imports of other internal packages.
// httpapi and store import this package, never the other way round.
package foodlog
