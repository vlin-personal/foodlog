package foodlog

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
)

type NewEntry struct {
	FoodID   string
	Servings float64
	// EatenAt is kept exactly as sent because retry matching compares the
	// string, not the instant.
	EatenAt    string
	EatenAtUTC time.Time
}

// FieldError mirrors FieldError in api/openapi.yaml.
type FieldError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

// Validate returns every field error it finds, known fields first.
// Food existence is checked by the store, not here.
func Validate(raw []byte) (NewEntry, []FieldError) {
	var body *struct {
		FoodID   json.RawMessage `json:"food_id"`
		Servings json.RawMessage `json:"servings"`
		EatenAt  json.RawMessage `json:"eaten_at"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	err := dec.Decode(&body)
	unknown, isUnknown := unknownField(err)
	// body is nil when the input is the JSON literal null.
	if (err != nil && !isUnknown) || body == nil || !atEOF(dec) {
		return NewEntry{}, []FieldError{{Field: "body", Message: "must be a single JSON object"}}
	}

	var e NewEntry
	var errs []FieldError
	check := func(name string, v json.RawMessage, parse func(json.RawMessage) string) {
		if v == nil {
			errs = append(errs, FieldError{Field: name, Message: "is required"})
			return
		}
		if msg := parse(v); msg != "" {
			errs = append(errs, FieldError{Field: name, Message: msg})
		}
	}
	check("food_id", body.FoodID, func(v json.RawMessage) (msg string) {
		e.FoodID, msg = parseFoodID(v)
		return msg
	})
	check("servings", body.Servings, func(v json.RawMessage) (msg string) {
		e.Servings, msg = parseServings(v)
		return msg
	})
	check("eaten_at", body.EatenAt, func(v json.RawMessage) (msg string) {
		e.EatenAt, e.EatenAtUTC, msg = parseEatenAt(v)
		return msg
	})
	// Decode keeps filling known fields after an unknown one, so both kinds
	// of error can be reported together.
	if isUnknown {
		errs = append(errs, FieldError{Field: truncate(unknown, maxEchoedFieldName), Message: "unknown field"})
	}

	if len(errs) > 0 {
		return NewEntry{}, errs
	}
	return e, nil
}

// Matches compares eaten_at as a string, so "Z" and "+00:00" do not match
// even though they are the same instant. Servings compare as numbers.
func Matches(stored, incoming NewEntry) bool {
	return stored.FoodID == incoming.FoodID &&
		stored.Servings == incoming.Servings &&
		stored.EatenAt == incoming.EatenAt
}

// unknownField parses the error text because encoding/json has no typed
// error for unknown fields.
func unknownField(err error) (string, bool) {
	if err == nil {
		return "", false
	}
	quoted, ok := strings.CutPrefix(err.Error(), "json: unknown field ")
	if !ok {
		return "", false
	}
	name, err := strconv.Unquote(quoted)
	return name, err == nil
}

// maxEchoedFieldName caps how much of a client-chosen field name is sent
// back in an error.
const maxEchoedFieldName = 64

// truncate counts characters, not bytes, so it never splits a UTF-8 sequence.
func truncate(s string, n int) string {
	count := 0
	for i := range s {
		if count == n {
			return s[:i]
		}
		count++
	}
	return s
}

func atEOF(dec *json.Decoder) bool {
	_, err := dec.Token()
	return err == io.EOF
}

func parseFoodID(v json.RawMessage) (string, string) {
	var s string
	if v[0] != '"' || json.Unmarshal(v, &s) != nil {
		return "", "must be a string"
	}
	if s == "" {
		return "", "must not be empty"
	}
	return s, ""
}

func parseServings(v json.RawMessage) (float64, string) {
	if v[0] != '-' && (v[0] < '0' || v[0] > '9') {
		return 0, "must be a number"
	}
	f, err := strconv.ParseFloat(string(v), 64)
	if err != nil && !errors.Is(err, strconv.ErrRange) {
		return 0, "must be a number"
	}
	if math.IsInf(f, 0) {
		return 0, "must be a finite number"
	}
	if !(f > 0) {
		return 0, "must be greater than 0"
	}
	return f, ""
}

func parseEatenAt(v json.RawMessage) (string, time.Time, string) {
	var s string
	if v[0] != '"' || json.Unmarshal(v, &s) != nil {
		return "", time.Time{}, "must be a string"
	}
	if offsetOutOfRange(s) {
		return "", time.Time{}, "offset must be between -23:59 and +23:59"
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return "", time.Time{}, "must be an RFC 3339 timestamp with an offset"
	}
	// The store sorts eaten_at_utc as fixed-width text, which breaks for a
	// negative or five-digit year. An offset can push 9999 or 0000 over the edge.
	if y := t.UTC().Year(); y < 0 || y > 9999 {
		return "", time.Time{}, "must be between year 0000 and 9999 in UTC"
	}
	return s, t.UTC(), ""
}

// offsetOutOfRange exists because time.Parse accepts offsets such as +24:00
// and +01:60.
func offsetOutOfRange(s string) bool {
	if len(s) < 6 {
		return false
	}
	off := s[len(s)-6:]
	if (off[0] != '+' && off[0] != '-') || off[3] != ':' {
		return false
	}
	hh, okH := twoDigits(off[1:3])
	mm, okM := twoDigits(off[4:6])
	return okH && okM && (hh >= 24 || mm >= 60)
}

func twoDigits(s string) (int, bool) {
	if s[0] < '0' || s[0] > '9' || s[1] < '0' || s[1] > '9' {
		return 0, false
	}
	return int(s[0]-'0')*10 + int(s[1]-'0'), true
}
