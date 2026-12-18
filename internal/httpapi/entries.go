package httpapi

import (
	"errors"
	"io"
	"net/http"
	"time"
	"unicode/utf8"

	"github.com/vlin-personal/foodlog/internal/foodlog"
	"github.com/vlin-personal/foodlog/internal/store"
)

const (
	maxBodyBytes = 1 << 20
	maxKeyChars  = 255
)

// createEntry checks in the order key, body, fields, food, insert. Every
// rejection happens before the insert, so a rejected request never reserves
// its key.
func (h handler) createEntry(w http.ResponseWriter, r *http.Request) {
	key := r.Header.Get("Idempotency-Key")
	if msg := checkKey(key); msg != "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "Idempotency-Key header is missing or invalid.",
			[]foodlog.FieldError{{Field: "Idempotency-Key", Message: msg}})
		return
	}

	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err != nil {
		msg := "could not be read"
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			msg = "must be at most 1 MB"
		}
		writeError(w, http.StatusBadRequest, "invalid_request", "Request body is invalid.",
			[]foodlog.FieldError{{Field: "body", Message: msg}})
		return
	}

	entry, fieldErrs := foodlog.Validate(raw)
	if fieldErrs != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "Request has invalid fields.", fieldErrs)
		return
	}

	created, replayed, err := h.store.Create(r.Context(), key, entry)
	switch {
	case errors.Is(err, store.ErrUnknownFood):
		writeError(w, http.StatusUnprocessableEntity, "unknown_food", "Food not found.",
			[]foodlog.FieldError{{Field: "food_id", Message: "no food with this ID"}})
	case errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, "idempotency_conflict", "Idempotency-Key was already used with different values.", nil)
	case err != nil:
		internalError(w, r, err)
	case replayed:
		writeJSON(w, http.StatusOK, created)
	default:
		writeJSON(w, http.StatusCreated, created)
	}
}

// checkKey counts characters, not bytes, to match maxLength in the contract.
func checkKey(key string) string {
	switch {
	case key == "":
		return "is required"
	case utf8.RuneCountInString(key) > maxKeyChars:
		return "must be at most 255 characters"
	}
	return ""
}

type dayEntries struct {
	Date    string        `json:"date"`
	Entries []store.Entry `json:"entries"`
}

func (h handler) listEntries(w http.ResponseWriter, r *http.Request) {
	day, err := time.Parse(time.DateOnly, r.URL.Query().Get("date"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_date", "date must be a calendar date in YYYY-MM-DD format.", nil)
		return
	}
	entries, err := h.store.ListByDay(r.Context(), day)
	if err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, dayEntries{Date: day.Format(time.DateOnly), Entries: entries})
}
