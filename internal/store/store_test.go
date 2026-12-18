package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/vlin-personal/foodlog/internal/foodlog"
)

func openTestStore(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open(%s): %v", path, err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func tempStore(t *testing.T) *Store {
	t.Helper()
	return openTestStore(t, filepath.Join(t.TempDir(), "foodlog.db"))
}

// newEntry goes through foodlog.Validate so tests store what a real request would.
func newEntry(t *testing.T, foodID, servings, eatenAt string) foodlog.NewEntry {
	t.Helper()
	body := fmt.Sprintf(`{"food_id":%q,"servings":%s,"eaten_at":%q}`, foodID, servings, eatenAt)
	e, errs := foodlog.Validate([]byte(body))
	if errs != nil {
		t.Fatalf("Validate(%s): %v", body, errs)
	}
	return e
}

func countEntries(t *testing.T, s *Store) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM entries`).Scan(&n); err != nil {
		t.Fatalf("count entries: %v", err)
	}
	return n
}

type storedRow struct {
	foodID     string
	servings   float64
	eatenAt    string
	eatenAtUTC string
	createdAt  string
}

func readRow(t *testing.T, s *Store, key string) storedRow {
	t.Helper()
	var r storedRow
	err := s.db.QueryRow(`SELECT food_id, servings, eaten_at, eaten_at_utc, created_at FROM entries WHERE idempotency_key = ?`, key).
		Scan(&r.foodID, &r.servings, &r.eatenAt, &r.eatenAtUTC, &r.createdAt)
	if err != nil {
		t.Fatalf("read row for key %q: %v", key, err)
	}
	return r
}

func TestCreateStoresEntry(t *testing.T) {
	s := tempStore(t)
	ctx := context.Background()

	got, replayed, err := s.Create(ctx, "k1", newEntry(t, "oatmeal", "1.5", "2026-01-02T00:30:00+01:00"))
	if err != nil || replayed {
		t.Fatalf("Create: replayed=%v err=%v, want false, nil", replayed, err)
	}
	if got.ID == 0 || got.FoodID != "oatmeal" || got.Servings != 1.5 || got.EatenAt != "2026-01-02T00:30:00+01:00" || got.CreatedAt.IsZero() {
		t.Errorf("Create returned %+v", got)
	}

	want := storedRow{
		foodID:     "oatmeal",
		servings:   1.5,
		eatenAt:    "2026-01-02T00:30:00+01:00",
		eatenAtUTC: "2026-01-01T23:30:00.000000000Z",
		createdAt:  got.CreatedAt.Format(utcLayout),
	}
	if row := readRow(t, s, "k1"); row != want {
		t.Errorf("stored row = %+v, want %+v", row, want)
	}
}

func TestCreateReplay(t *testing.T) {
	s := tempStore(t)
	ctx := context.Background()

	first, _, err := s.Create(ctx, "k1", newEntry(t, "oatmeal", "1", "2026-01-01T10:00:00Z"))
	if err != nil {
		t.Fatalf("first Create: %v", err)
	}
	before := readRow(t, s, "k1")

	// 1.0 matches 1: servings compare as numbers.
	again, replayed, err := s.Create(ctx, "k1", newEntry(t, "oatmeal", "1.0", "2026-01-01T10:00:00Z"))
	if err != nil || !replayed {
		t.Fatalf("replay Create: replayed=%v err=%v, want true, nil", replayed, err)
	}
	if again != first {
		t.Errorf("replay returned %+v, want original %+v", again, first)
	}
	if n := countEntries(t, s); n != 1 {
		t.Errorf("entries = %d, want 1", n)
	}
	if after := readRow(t, s, "k1"); after != before {
		t.Errorf("stored row changed: %+v -> %+v", before, after)
	}
}

func TestCreateConflict(t *testing.T) {
	tests := []struct {
		name  string
		retry foodlog.NewEntry
	}{
		{"different servings", newEntry(t, "oatmeal", "2", "2026-01-01T10:00:00Z")},
		{"different food", newEntry(t, "banana", "1", "2026-01-01T10:00:00Z")},
		{"+00:00 vs Z, same instant", newEntry(t, "oatmeal", "1", "2026-01-01T10:00:00+00:00")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := tempStore(t)
			ctx := context.Background()
			if _, _, err := s.Create(ctx, "k1", newEntry(t, "oatmeal", "1", "2026-01-01T10:00:00Z")); err != nil {
				t.Fatalf("first Create: %v", err)
			}
			before := readRow(t, s, "k1")

			_, _, err := s.Create(ctx, "k1", tt.retry)
			if !errors.Is(err, ErrConflict) {
				t.Fatalf("conflicting Create err = %v, want ErrConflict", err)
			}
			if n := countEntries(t, s); n != 1 {
				t.Errorf("entries = %d, want 1", n)
			}
			if after := readRow(t, s, "k1"); after != before {
				t.Errorf("stored row changed: %+v -> %+v", before, after)
			}
		})
	}
}

func TestCreateUnknownFoodLeavesKeyFree(t *testing.T) {
	s := tempStore(t)
	ctx := context.Background()

	_, _, err := s.Create(ctx, "k1", newEntry(t, "pizza", "1", "2026-01-01T10:00:00Z"))
	if !errors.Is(err, ErrUnknownFood) {
		t.Fatalf("Create with unknown food err = %v, want ErrUnknownFood", err)
	}
	if n := countEntries(t, s); n != 0 {
		t.Fatalf("entries = %d, want 0", n)
	}

	_, replayed, err := s.Create(ctx, "k1", newEntry(t, "oatmeal", "1", "2026-01-01T10:00:00Z"))
	if err != nil || replayed {
		t.Fatalf("Create after unknown food: replayed=%v err=%v, want false, nil", replayed, err)
	}
	if n := countEntries(t, s); n != 1 {
		t.Errorf("entries = %d, want 1", n)
	}
}

// With select-then-insert this fails: several goroutines see no row, and
// all but one hit the UNIQUE constraint as an error.
func TestCreateConcurrentSameKey(t *testing.T) {
	s := tempStore(t)
	ctx := context.Background()
	e := newEntry(t, "oatmeal", "1", "2026-01-01T10:00:00Z")

	const n = 20
	warmPool(t, s, n)
	ids := make([]int64, n)
	replays := make([]bool, n)
	errs := make([]error, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			<-start
			got, replayed, err := s.Create(ctx, "same-key", e)
			ids[i], replays[i], errs[i] = got.ID, replayed, err
		})
	}
	close(start)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("goroutine %d: %v", i, err)
		}
	}
	for i, id := range ids {
		if id != ids[0] {
			t.Errorf("goroutine %d got id %d, goroutine 0 got %d", i, id, ids[0])
		}
	}
	if created := n - countTrue(replays); created != 1 {
		t.Errorf("%d goroutines created the entry, want exactly 1", created)
	}
	if got := countEntries(t, s); got != 1 {
		t.Errorf("entries = %d, want 1", got)
	}
}

// warmPool opens n connections up front. Otherwise database/sql keeps only 2
// idle, each goroutine waits to open its own, and the first one finishes
// before the rest start, so a select-then-insert bug never shows.
func warmPool(t *testing.T, s *Store, n int) {
	t.Helper()
	s.db.SetMaxIdleConns(n)
	conns := make([]*sql.Conn, n)
	for i := range conns {
		c, err := s.db.Conn(context.Background())
		if err != nil {
			t.Fatalf("open connection %d: %v", i, err)
		}
		conns[i] = c
	}
	for _, c := range conns {
		c.Close()
	}
}

func countTrue(bs []bool) int {
	n := 0
	for _, b := range bs {
		if b {
			n++
		}
	}
	return n
}

func TestReplayAfterReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "foodlog.db")
	ctx := context.Background()
	e := newEntry(t, "oatmeal", "1", "2026-01-01T10:00:00Z")

	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	first, _, err := s.Create(ctx, "k1", e)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	s = openTestStore(t, path)
	again, replayed, err := s.Create(ctx, "k1", e)
	if err != nil || !replayed {
		t.Fatalf("Create after reopen: replayed=%v err=%v, want true, nil", replayed, err)
	}
	if again != first {
		t.Errorf("after reopen got %+v, want %+v", again, first)
	}
	if n := countEntries(t, s); n != 1 {
		t.Errorf("entries = %d, want 1", n)
	}
}

func TestListByDayUTCBoundary(t *testing.T) {
	s := tempStore(t)
	ctx := context.Background()

	// Insertion order differs from time order, so ordering by id alone fails.
	// .5Z goes in before Z: as raw strings ".5Z" sorts first, but it is later.
	for i, eatenAt := range []string{
		"2026-01-01T23:59:59.999999999Z",
		"2026-01-01T10:00:00.5Z",
		"2026-01-02T00:00:00Z",
		"2026-01-01T10:00:00Z",
		"2025-12-31T23:59:59.999999999Z",
		"2026-01-01T12:00:00+02:00", // same instant as 10:00:00Z, created later
		"2026-01-02T00:30:00+01:00", // 2026-01-01T23:30Z
		"2026-01-01T00:00:00Z",
	} {
		if _, _, err := s.Create(ctx, fmt.Sprintf("k%d", i), newEntry(t, "oatmeal", "1", eatenAt)); err != nil {
			t.Fatalf("Create %s: %v", eatenAt, err)
		}
	}

	tests := []struct {
		day  string
		want []string
	}{
		{"2026-01-01", []string{
			"2026-01-01T00:00:00Z",
			"2026-01-01T10:00:00Z",
			"2026-01-01T12:00:00+02:00",
			"2026-01-01T10:00:00.5Z",
			"2026-01-02T00:30:00+01:00",
			"2026-01-01T23:59:59.999999999Z",
		}},
		{"2025-12-31", []string{"2025-12-31T23:59:59.999999999Z"}},
		{"2026-01-02", []string{"2026-01-02T00:00:00Z"}},
		{"2026-03-01", []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.day, func(t *testing.T) {
			day, err := time.Parse(time.DateOnly, tt.day)
			if err != nil {
				t.Fatal(err)
			}
			entries, err := s.ListByDay(ctx, day)
			if err != nil {
				t.Fatalf("ListByDay: %v", err)
			}
			if entries == nil {
				t.Fatal("ListByDay returned nil, want non-nil slice")
			}
			got := []string{}
			for _, e := range entries {
				got = append(got, e.EatenAt)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("ListByDay(%s) =\n  %q\nwant\n  %q", tt.day, got, tt.want)
			}
		})
	}
}
