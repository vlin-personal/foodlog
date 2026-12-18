package httpapi

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/vlin-personal/foodlog/internal/foodlog"
	"github.com/vlin-personal/foodlog/internal/store"
)

type handler struct {
	store *store.Store
}

func New(st *store.Store) http.Handler {
	h := handler{store: st}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", healthz)
	mux.HandleFunc("POST /v1/entries", h.createEntry)
	mux.HandleFunc("GET /v1/entries", h.listEntries)
	return withRequestID(mux)
}

func healthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok\n"))
}

func withRequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b := make([]byte, 8)
		rand.Read(b)
		w.Header().Set("X-Request-Id", hex.EncodeToString(b))
		next.ServeHTTP(w, r)
	})
}

// requestID reads the ID back from the response header, which withRequestID
// sets before any handler runs, so it doesn't need to be passed in a context.
func requestID(w http.ResponseWriter) string {
	return w.Header().Get("X-Request-Id")
}

// errorBody mirrors the Error schema in api/openapi.yaml.
type errorBody struct {
	Code      string               `json:"code"`
	Message   string               `json:"message"`
	RequestID string               `json:"request_id"`
	Details   []foodlog.FieldError `json:"details,omitempty"`
}

func writeError(w http.ResponseWriter, status int, code, message string, details []foodlog.FieldError) {
	writeJSON(w, status, errorBody{Code: code, Message: message, RequestID: requestID(w), Details: details})
}

// internalError logs err with the request ID. The client gets only the ID,
// so it can be matched to this log line without exposing the cause.
func internalError(w http.ResponseWriter, r *http.Request, err error) {
	slog.Error("request failed", "request_id", requestID(w), "method", r.Method, "path", r.URL.Path, "err", err)
	writeError(w, http.StatusInternalServerError, "internal_error", "Internal server error.", nil)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Error("write response", "request_id", requestID(w), "err", err)
	}
}
