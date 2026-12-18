// Package store is the SQLite layer: schema, insert, and list.
//
// Duplicate prevention is enforced here by the database through a UNIQUE
// constraint on idempotency_key, never by select-then-insert in Go code.
package store
