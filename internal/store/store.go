package store

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"time"

	_ "modernc.org/sqlite"

	"github.com/vlin-personal/foodlog/internal/foodlog"
)

//go:embed schema.sql
var schema string

var (
	ErrUnknownFood = errors.New("unknown food")
	ErrConflict    = errors.New("idempotency key already used with different values")
)

// utcLayout is fixed width so comparing the text compares the time.
// RFC 3339 output trims fractional zeros, which would sort 10:00:00.5Z
// before 10:00:00Z.
const utcLayout = "2006-01-02T15:04:05.000000000Z"

// Entry mirrors the Entry schema in api/openapi.yaml.
type Entry struct {
	ID        int64     `json:"id"`
	FoodID    string    `json:"food_id"`
	Servings  float64   `json:"servings"`
	EatenAt   string    `json:"eaten_at"`
	CreatedAt time.Time `json:"created_at"`
}

type Store struct {
	db *sql.DB
}

// Open sets the pragmas in the DSN so that every pooled connection gets
// them, not only the first.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(on)")
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("apply schema: %w", err)
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

// WarmPool opens n connections and keeps them idle. database/sql keeps only
// 2 idle by default, so a burst of requests otherwise waits on new
// connections and runs one after another. Concurrency tests need it so that
// same-key writes actually overlap.
func (s *Store) WarmPool(ctx context.Context, n int) error {
	s.db.SetMaxIdleConns(n)
	conns := make([]*sql.Conn, 0, n)
	defer func() {
		for _, c := range conns {
			c.Close()
		}
	}()
	for range n {
		c, err := s.db.Conn(ctx)
		if err != nil {
			return fmt.Errorf("warm pool: %w", err)
		}
		conns = append(conns, c)
	}
	return nil
}

const entryColumns = "id, food_id, servings, eaten_at, created_at"

// Create stores e under key. If key was already used with matching values it
// returns the stored entry with replayed set. The key is never read before
// the insert: the UNIQUE constraint decides which of two concurrent requests
// wins, and the loser reads the winner's row.
func (s *Store) Create(ctx context.Context, key string, e foodlog.NewEntry) (Entry, bool, error) {
	var foodExists bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM foods WHERE id = ?)`, e.FoodID).Scan(&foodExists)
	if err != nil {
		return Entry{}, false, fmt.Errorf("check food: %w", err)
	}
	if !foodExists {
		return Entry{}, false, ErrUnknownFood
	}

	row := s.db.QueryRowContext(ctx, `
		INSERT INTO entries (idempotency_key, food_id, servings, eaten_at, eaten_at_utc, created_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (idempotency_key) DO NOTHING
		RETURNING `+entryColumns,
		key, e.FoodID, e.Servings, e.EatenAt, formatUTC(e.EatenAtUTC), formatUTC(time.Now()))
	created, err := scanEntry(row.Scan)
	if err == nil {
		return created, false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Entry{}, false, fmt.Errorf("insert entry: %w", err)
	}

	row = s.db.QueryRowContext(ctx, `SELECT `+entryColumns+` FROM entries WHERE idempotency_key = ?`, key)
	stored, err := scanEntry(row.Scan)
	if err != nil {
		return Entry{}, false, fmt.Errorf("read entry for existing key: %w", err)
	}
	if !foodlog.Matches(foodlog.NewEntry{FoodID: stored.FoodID, Servings: stored.Servings, EatenAt: stored.EatenAt}, e) {
		return Entry{}, false, ErrConflict
	}
	return stored, true, nil
}

// ListByDay uses only the calendar date of day, read as a UTC day. It returns
// an empty, non-nil slice when nothing was logged, so JSON encodes it as [].
func (s *Store) ListByDay(ctx context.Context, day time.Time) ([]Entry, error) {
	y, m, d := day.Date()
	start := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+entryColumns+` FROM entries
		WHERE eaten_at_utc >= ? AND eaten_at_utc < ?
		ORDER BY eaten_at_utc, id`,
		formatUTC(start), formatUTC(start.AddDate(0, 0, 1)))
	if err != nil {
		return nil, fmt.Errorf("list entries: %w", err)
	}
	defer rows.Close()

	entries := []Entry{}
	for rows.Next() {
		e, err := scanEntry(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("list entries: %w", err)
		}
		entries = append(entries, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list entries: %w", err)
	}
	return entries, nil
}

func scanEntry(scan func(dest ...any) error) (Entry, error) {
	var e Entry
	var createdAt string
	if err := scan(&e.ID, &e.FoodID, &e.Servings, &e.EatenAt, &createdAt); err != nil {
		return Entry{}, err
	}
	t, err := time.Parse(utcLayout, createdAt)
	if err != nil {
		return Entry{}, fmt.Errorf("parse created_at %q: %w", createdAt, err)
	}
	e.CreatedAt = t
	return e, nil
}

func formatUTC(t time.Time) string {
	return t.UTC().Format(utcLayout)
}
