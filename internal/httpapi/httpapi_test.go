package httpapi

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vlin-personal/foodlog/internal/store"
)

// Response shapes from api/openapi.yaml, kept separate from the production
// types so a wrong JSON tag there fails these tests.
type apiEntry struct {
	ID        int64   `json:"id"`
	FoodID    string  `json:"food_id"`
	Servings  float64 `json:"servings"`
	EatenAt   string  `json:"eaten_at"`
	CreatedAt string  `json:"created_at"`
}

type apiDay struct {
	Date    string     `json:"date"`
	Entries []apiEntry `json:"entries"`
}

type apiFieldError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

type apiError struct {
	Code      string          `json:"code"`
	Message   string          `json:"message"`
	RequestID string          `json:"request_id"`
	Details   []apiFieldError `json:"details"`
}

const eaten = "2026-01-01T10:00:00Z"

type testAPI struct {
	h  http.Handler
	st *store.Store
	db *sql.DB // a second handle on the same file, to check what was stored
}

func newTestAPI(t *testing.T) testAPI {
	t.Helper()
	path := filepath.Join(t.TempDir(), "foodlog.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return testAPI{h: New(st), st: st, db: db}
}

func (a testAPI) serve(t *testing.T, req *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	a.h.ServeHTTP(rec, req)
	if rec.Header().Get("X-Request-Id") == "" {
		t.Errorf("%s %s: response has no X-Request-Id", req.Method, req.URL)
	}
	return rec
}

func (a testAPI) post(t *testing.T, key, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/v1/entries", strings.NewReader(body))
	req.Header.Set("Idempotency-Key", key)
	return a.serve(t, req)
}

func (a testAPI) list(t *testing.T, query string) *httptest.ResponseRecorder {
	t.Helper()
	return a.serve(t, httptest.NewRequest(http.MethodGet, "/v1/entries"+query, nil))
}

func (a testAPI) countEntries(t *testing.T) int {
	t.Helper()
	var n int
	if err := a.db.QueryRow(`SELECT COUNT(*) FROM entries`).Scan(&n); err != nil {
		t.Fatalf("count entries: %v", err)
	}
	return n
}

func (a testAPI) storedValues(t *testing.T, key string) string {
	t.Helper()
	var food, eatenAt string
	var servings float64
	err := a.db.QueryRow(`SELECT food_id, servings, eaten_at FROM entries WHERE idempotency_key = ?`, key).
		Scan(&food, &servings, &eatenAt)
	if err != nil {
		t.Fatalf("read entry %q: %v", key, err)
	}
	return fmt.Sprintf("%s|%v|%s", food, servings, eatenAt)
}

func entryJSON(foodID, servings, eatenAt string) string {
	return fmt.Sprintf(`{"food_id":%q,"servings":%s,"eaten_at":%q}`, foodID, servings, eatenAt)
}

func wantStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("status = %d, want %d; body: %s", rec.Code, want, rec.Body)
	}
}

// decode rejects fields the contract does not define.
func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	var v T
	dec := json.NewDecoder(bytes.NewReader(rec.Body.Bytes()))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("decode %T from %s: %v", v, rec.Body, err)
	}
	return v
}

func decodeError(t *testing.T, rec *httptest.ResponseRecorder) apiError {
	t.Helper()
	e := decode[apiError](t, rec)
	if id := rec.Header().Get("X-Request-Id"); e.RequestID != id {
		t.Errorf("request_id = %q, X-Request-Id = %q, want equal", e.RequestID, id)
	}
	return e
}

func TestHealthz(t *testing.T) {
	a := newTestAPI(t)
	first := a.serve(t, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	wantStatus(t, first, http.StatusOK)
	second := a.serve(t, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if first.Header().Get("X-Request-Id") == second.Header().Get("X-Request-Id") {
		t.Errorf("two requests got the same X-Request-Id %q", first.Header().Get("X-Request-Id"))
	}
	wantStatus(t, a.serve(t, httptest.NewRequest(http.MethodPost, "/healthz", nil)), http.StatusMethodNotAllowed)
}

func TestCreateThenList(t *testing.T) {
	a := newTestAPI(t)

	rec := a.post(t, "k1", entryJSON("oatmeal", "1.5", eaten))
	wantStatus(t, rec, http.StatusCreated)
	created := decode[apiEntry](t, rec)
	if created.ID == 0 || created.FoodID != "oatmeal" || created.Servings != 1.5 || created.EatenAt != eaten {
		t.Errorf("created = %+v", created)
	}
	if _, err := time.Parse(time.RFC3339, created.CreatedAt); err != nil {
		t.Errorf("created_at %q is not RFC 3339: %v", created.CreatedAt, err)
	}

	rec = a.list(t, "?date=2026-01-01")
	wantStatus(t, rec, http.StatusOK)
	day := decode[apiDay](t, rec)
	if day.Date != "2026-01-01" || !slices.Equal(day.Entries, []apiEntry{created}) {
		t.Errorf("list = %+v, want date 2026-01-01 with [%+v]", day, created)
	}
}

func TestListUsesUTCDay(t *testing.T) {
	a := newTestAPI(t)
	wantStatus(t, a.post(t, "k1", entryJSON("oatmeal", "1", "2026-01-02T00:30:00+01:00")), http.StatusCreated)

	rec := a.list(t, "?date=2026-01-01")
	wantStatus(t, rec, http.StatusOK)
	if got := decode[apiDay](t, rec).Entries; len(got) != 1 || got[0].EatenAt != "2026-01-02T00:30:00+01:00" {
		t.Errorf("2026-01-01 entries = %+v, want the +01:00 entry exactly as sent", got)
	}

	rec = a.list(t, "?date=2026-01-02")
	wantStatus(t, rec, http.StatusOK)
	if got := decode[apiDay](t, rec).Entries; len(got) != 0 {
		t.Errorf("2026-01-02 entries = %+v, want none", got)
	}
}

func TestListEmptyDayIsEmptyArray(t *testing.T) {
	a := newTestAPI(t)
	rec := a.list(t, "?date=2026-03-01")
	wantStatus(t, rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), `"entries":[]`) {
		t.Errorf("body = %s, want entries to be [] not null", rec.Body)
	}
}

func TestListInvalidDate(t *testing.T) {
	a := newTestAPI(t)
	for _, query := range []string{"", "?date=", "?date=2026-1-1", "?date=2026-02-30", "?date=01/01/2026", "?date=2026-01-01T00:00:00Z"} {
		t.Run(query, func(t *testing.T) {
			rec := a.list(t, query)
			wantStatus(t, rec, http.StatusBadRequest)
			if e := decodeError(t, rec); e.Code != "invalid_date" || e.Details != nil {
				t.Errorf("error = %+v, want invalid_date without details", e)
			}
		})
	}
}

func TestInvalidBodyStoresNothingAndKeyStaysFree(t *testing.T) {
	tests := []struct {
		name string
		body string
		want []apiFieldError
	}{
		{"servings 0", entryJSON("oatmeal", "0", eaten),
			[]apiFieldError{{"servings", "must be greater than 0"}}},
		{"no offset", entryJSON("oatmeal", "1", "2026-01-01T10:00:00"),
			[]apiFieldError{{"eaten_at", "must be an RFC 3339 timestamp with an offset"}}},
		{"unknown field", `{"food_id":"oatmeal","servings":1,"eaten_at":"` + eaten + `","note":"x"}`,
			[]apiFieldError{{"note", "unknown field"}}},
		{"malformed JSON", `{"food_id":"oatmeal",`,
			[]apiFieldError{{"body", "must be a single JSON object"}}},
		{"over 1 MB", `{"food_id":"` + strings.Repeat("a", maxBodyBytes) + `"}`,
			[]apiFieldError{{"body", "must be at most 1 MB"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := newTestAPI(t)
			rec := a.post(t, "k1", tt.body)
			wantStatus(t, rec, http.StatusBadRequest)
			if e := decodeError(t, rec); e.Code != "invalid_request" || !slices.Equal(e.Details, tt.want) {
				t.Errorf("error = %+v, want invalid_request with %+v", e, tt.want)
			}
			if n := a.countEntries(t); n != 0 {
				t.Fatalf("entries after rejection = %d, want 0", n)
			}

			wantStatus(t, a.post(t, "k1", entryJSON("oatmeal", "1", eaten)), http.StatusCreated)
			if n := a.countEntries(t); n != 1 {
				t.Errorf("entries = %d, want 1", n)
			}
		})
	}
}

func TestUnknownFoodStoresNothingAndKeyStaysFree(t *testing.T) {
	a := newTestAPI(t)

	rec := a.post(t, "k1", entryJSON("pizza", "1", eaten))
	wantStatus(t, rec, http.StatusUnprocessableEntity)
	want := []apiFieldError{{"food_id", "no food with this ID"}}
	if e := decodeError(t, rec); e.Code != "unknown_food" || !slices.Equal(e.Details, want) {
		t.Errorf("error = %+v, want unknown_food with %+v", e, want)
	}
	if n := a.countEntries(t); n != 0 {
		t.Fatalf("entries = %d, want 0", n)
	}

	wantStatus(t, a.post(t, "k1", entryJSON("oatmeal", "1", eaten)), http.StatusCreated)
	if n := a.countEntries(t); n != 1 {
		t.Errorf("entries = %d, want 1", n)
	}
}

func TestIdempotencyKeyHeader(t *testing.T) {
	tests := []struct {
		name    string
		key     string
		setKey  bool
		want    int
		wantMsg string
	}{
		{name: "missing", setKey: false, want: http.StatusBadRequest, wantMsg: "is required"},
		{name: "empty", key: "", setKey: true, want: http.StatusBadRequest, wantMsg: "is required"},
		{name: "256 characters", key: strings.Repeat("k", 256), setKey: true, want: http.StatusBadRequest, wantMsg: "must be at most 255 characters"},
		{name: "255 characters", key: strings.Repeat("k", 255), setKey: true, want: http.StatusCreated},
		{name: "255 two-byte characters", key: strings.Repeat("é", 255), setKey: true, want: http.StatusCreated},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := newTestAPI(t)
			req := httptest.NewRequest(http.MethodPost, "/v1/entries", strings.NewReader(entryJSON("oatmeal", "1", eaten)))
			if tt.setKey {
				req.Header.Set("Idempotency-Key", tt.key)
			}
			rec := a.serve(t, req)
			wantStatus(t, rec, tt.want)
			if tt.want != http.StatusBadRequest {
				return
			}
			want := []apiFieldError{{"Idempotency-Key", tt.wantMsg}}
			if e := decodeError(t, rec); e.Code != "invalid_request" || !slices.Equal(e.Details, want) {
				t.Errorf("error = %+v, want invalid_request with %+v", e, want)
			}
			if n := a.countEntries(t); n != 0 {
				t.Errorf("entries = %d, want 0", n)
			}
		})
	}
}

func TestMatchingRetryReturnsOriginal(t *testing.T) {
	a := newTestAPI(t)

	first := a.post(t, "k1", entryJSON("oatmeal", "1", eaten))
	wantStatus(t, first, http.StatusCreated)

	retry := a.post(t, "k1", `{"eaten_at":"`+eaten+`", "servings":1.0, "food_id":"oatmeal"}`)
	wantStatus(t, retry, http.StatusOK)
	if retry.Body.String() != first.Body.String() {
		t.Errorf("retry body = %s, want original %s", retry.Body, first.Body)
	}
	if n := a.countEntries(t); n != 1 {
		t.Errorf("entries = %d, want 1", n)
	}
}

func TestConflictingRetryLeavesOriginal(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{"different servings", entryJSON("oatmeal", "2", eaten)},
		{"+00:00 instead of Z", entryJSON("oatmeal", "1", "2026-01-01T10:00:00+00:00")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := newTestAPI(t)
			wantStatus(t, a.post(t, "k1", entryJSON("oatmeal", "1", eaten)), http.StatusCreated)
			before := a.storedValues(t, "k1")

			rec := a.post(t, "k1", tt.body)
			wantStatus(t, rec, http.StatusConflict)
			if e := decodeError(t, rec); e.Code != "idempotency_conflict" || e.Details != nil {
				t.Errorf("error = %+v, want idempotency_conflict without details", e)
			}
			if n := a.countEntries(t); n != 1 {
				t.Errorf("entries = %d, want 1", n)
			}
			if after := a.storedValues(t, "k1"); after != before {
				t.Errorf("stored values changed: %s -> %s", before, after)
			}
		})
	}
}

func TestConcurrentSameKeyCreatesOne(t *testing.T) {
	a := newTestAPI(t)
	const n = 10
	if err := a.st.WarmPool(context.Background(), n); err != nil {
		t.Fatal(err)
	}
	body := entryJSON("oatmeal", "1", eaten)

	recs := make([]*httptest.ResponseRecorder, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range n {
		req := httptest.NewRequest(http.MethodPost, "/v1/entries", strings.NewReader(body))
		req.Header.Set("Idempotency-Key", "same-key")
		recs[i] = httptest.NewRecorder()
		wg.Go(func() {
			<-start
			a.h.ServeHTTP(recs[i], req)
		})
	}
	close(start)
	wg.Wait()

	created := 0
	firstID := int64(0)
	for i, rec := range recs {
		switch rec.Code {
		case http.StatusCreated:
			created++
		case http.StatusOK:
		default:
			t.Fatalf("request %d: status %d, body %s", i, rec.Code, rec.Body)
		}
		id := decode[apiEntry](t, rec).ID
		if i == 0 {
			firstID = id
		} else if id != firstID {
			t.Errorf("request %d got id %d, request 0 got %d", i, id, firstID)
		}
	}
	if created != 1 {
		t.Errorf("%d requests got 201, want exactly 1", created)
	}
	if got := a.countEntries(t); got != 1 {
		t.Errorf("entries = %d, want 1", got)
	}
}

func TestDifferentKeysSameBodyCreateTwo(t *testing.T) {
	a := newTestAPI(t)
	body := entryJSON("oatmeal", "1", eaten)

	first := a.post(t, "k1", body)
	wantStatus(t, first, http.StatusCreated)
	second := a.post(t, "k2", body)
	wantStatus(t, second, http.StatusCreated)

	if decode[apiEntry](t, first).ID == decode[apiEntry](t, second).ID {
		t.Error("two keys returned the same entry ID")
	}
	if n := a.countEntries(t); n != 2 {
		t.Errorf("entries = %d, want 2", n)
	}
}

// goErrorText is text that would only appear if an internal error leaked.
var goErrorText = []string{"sql", "json:", "constraint", "strconv", "goroutine", ".go:"}

func checkNoLeak(t *testing.T, rec *httptest.ResponseRecorder, secret string) {
	t.Helper()
	body := rec.Body.String()
	for _, s := range append(goErrorText, secret) {
		if s != "" && strings.Contains(body, s) {
			t.Errorf("error body contains %q: %s", s, body)
		}
	}
}

func TestErrorBodiesCarryRequestIDAndNoInternals(t *testing.T) {
	const secret = "SECRET-7f3a"
	a := newTestAPI(t)
	wantStatus(t, a.post(t, "used", entryJSON("oatmeal", "1", eaten)), http.StatusCreated)

	tests := []struct {
		name   string
		rec    func() *httptest.ResponseRecorder
		status int
	}{
		{"missing key", func() *httptest.ResponseRecorder {
			return a.post(t, "", entryJSON(secret, "1", eaten))
		}, http.StatusBadRequest},
		{"invalid field", func() *httptest.ResponseRecorder {
			return a.post(t, "k1", entryJSON(secret, "0", eaten))
		}, http.StatusBadRequest},
		{"malformed JSON", func() *httptest.ResponseRecorder {
			return a.post(t, "k1", `{"food_id":"`+secret+`",`)
		}, http.StatusBadRequest},
		{"unknown food", func() *httptest.ResponseRecorder {
			return a.post(t, "k1", entryJSON(secret, "1", eaten))
		}, http.StatusUnprocessableEntity},
		{"conflict", func() *httptest.ResponseRecorder {
			return a.post(t, "used", entryJSON("oatmeal", "2", eaten))
		}, http.StatusConflict},
		{"invalid date", func() *httptest.ResponseRecorder {
			return a.list(t, "?date="+secret)
		}, http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := tt.rec()
			wantStatus(t, rec, tt.status)
			if e := decodeError(t, rec); e.RequestID == "" {
				t.Error("request_id is empty")
			}
			checkNoLeak(t, rec, secret)
		})
	}
}

func TestInternalErrorIsLoggedNotReturned(t *testing.T) {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	a := newTestAPI(t)
	a.st.Close() // every store call now fails with "sql: database is closed"

	for _, rec := range []*httptest.ResponseRecorder{
		a.post(t, "k1", entryJSON("oatmeal", "1", eaten)),
		a.list(t, "?date=2026-01-01"),
	} {
		wantStatus(t, rec, http.StatusInternalServerError)
		e := decodeError(t, rec)
		if e.Code != "internal_error" || e.Details != nil {
			t.Errorf("error = %+v, want internal_error without details", e)
		}
		checkNoLeak(t, rec, "database is closed")
		if !strings.Contains(logs.String(), "request_id="+e.RequestID) {
			t.Errorf("log has no line for request %s:\n%s", e.RequestID, logs.String())
		}
	}
	if !strings.Contains(logs.String(), "database is closed") {
		t.Errorf("log does not contain the real error:\n%s", logs.String())
	}
}
