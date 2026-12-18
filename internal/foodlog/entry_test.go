package foodlog_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vlin-personal/foodlog/internal/foodlog"
)

const (
	food    = `"food_id":"oatmeal"`
	serving = `"servings":1`
	eaten   = `"eaten_at":"2026-01-01T10:00:00Z"`
)

func obj(members ...string) string { return "{" + strings.Join(members, ",") + "}" }

func TestValidateAccepts(t *testing.T) {
	tests := []struct {
		name string
		body string
		want foodlog.NewEntry
	}{
		{
			name: "Z offset",
			body: obj(food, serving, eaten),
			want: foodlog.NewEntry{FoodID: "oatmeal", Servings: 1, EatenAt: "2026-01-01T10:00:00Z",
				EatenAtUTC: time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)},
		},
		{
			name: "+00:00 kept as sent",
			body: obj(food, serving, `"eaten_at":"2026-01-01T10:00:00+00:00"`),
			want: foodlog.NewEntry{FoodID: "oatmeal", Servings: 1, EatenAt: "2026-01-01T10:00:00+00:00",
				EatenAtUTC: time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)},
		},
		{
			name: "positive offset lands on previous UTC day",
			body: obj(food, `"servings":1.5`, `"eaten_at":"2026-01-02T00:30:00+01:00"`),
			want: foodlog.NewEntry{FoodID: "oatmeal", Servings: 1.5, EatenAt: "2026-01-02T00:30:00+01:00",
				EatenAtUTC: time.Date(2026, 1, 1, 23, 30, 0, 0, time.UTC)},
		},
		{
			name: "negative offset lands on next UTC day",
			body: obj(food, serving, `"eaten_at":"2026-01-01T21:00:00-05:00"`),
			want: foodlog.NewEntry{FoodID: "oatmeal", Servings: 1, EatenAt: "2026-01-01T21:00:00-05:00",
				EatenAtUTC: time.Date(2026, 1, 2, 2, 0, 0, 0, time.UTC)},
		},
		{
			name: "largest offset +23:59",
			body: obj(food, serving, `"eaten_at":"2026-01-01T10:00:00+23:59"`),
			want: foodlog.NewEntry{FoodID: "oatmeal", Servings: 1, EatenAt: "2026-01-01T10:00:00+23:59",
				EatenAtUTC: time.Date(2025, 12, 31, 10, 1, 0, 0, time.UTC)},
		},
		{
			name: "fractional seconds kept as sent",
			body: obj(food, serving, `"eaten_at":"2026-01-01T10:00:00.123Z"`),
			want: foodlog.NewEntry{FoodID: "oatmeal", Servings: 1, EatenAt: "2026-01-01T10:00:00.123Z",
				EatenAtUTC: time.Date(2026, 1, 1, 10, 0, 0, 123_000_000, time.UTC)},
		},
		{
			name: "servings 1.0 is 1",
			body: obj(food, `"servings":1.0`, eaten),
			want: foodlog.NewEntry{FoodID: "oatmeal", Servings: 1, EatenAt: "2026-01-01T10:00:00Z",
				EatenAtUTC: time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)},
		},
		{
			name: "servings in exponent form",
			body: obj(food, `"servings":25e-1`, eaten),
			want: foodlog.NewEntry{FoodID: "oatmeal", Servings: 2.5, EatenAt: "2026-01-01T10:00:00Z",
				EatenAtUTC: time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)},
		},
		{
			name: "small fractional servings",
			body: obj(food, `"servings":0.001`, eaten),
			want: foodlog.NewEntry{FoodID: "oatmeal", Servings: 0.001, EatenAt: "2026-01-01T10:00:00Z",
				EatenAtUTC: time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)},
		},
		{
			name: "property order does not matter",
			body: obj(eaten, serving, food),
			want: foodlog.NewEntry{FoodID: "oatmeal", Servings: 1, EatenAt: "2026-01-01T10:00:00Z",
				EatenAtUTC: time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)},
		},
		{
			name: "duplicate field, last value wins",
			body: obj(food, serving, `"servings":2`, eaten),
			want: foodlog.NewEntry{FoodID: "oatmeal", Servings: 2, EatenAt: "2026-01-01T10:00:00Z",
				EatenAtUTC: time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)},
		},
		{
			name: "field names match case-insensitively",
			body: obj(food, `"Servings":1`, eaten),
			want: foodlog.NewEntry{FoodID: "oatmeal", Servings: 1, EatenAt: "2026-01-01T10:00:00Z",
				EatenAtUTC: time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)},
		},
		{
			name: "whitespace between tokens",
			body: "\n{ \"food_id\" : \"oatmeal\" ,\n\t\"servings\": 1 , \"eaten_at\":\"2026-01-01T10:00:00Z\" }\n",
			want: foodlog.NewEntry{FoodID: "oatmeal", Servings: 1, EatenAt: "2026-01-01T10:00:00Z",
				EatenAtUTC: time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, errs := foodlog.Validate([]byte(tt.body))
			if errs != nil {
				t.Fatalf("Validate(%s) errors = %v, want none", tt.body, errs)
			}
			if got.FoodID != tt.want.FoodID || got.Servings != tt.want.Servings || got.EatenAt != tt.want.EatenAt {
				t.Errorf("Validate(%s) = %+v, want %+v", tt.body, got, tt.want)
			}
			if !got.EatenAtUTC.Equal(tt.want.EatenAtUTC) || got.EatenAtUTC.Location() != time.UTC {
				t.Errorf("EatenAtUTC = %v, want %v in UTC", got.EatenAtUTC, tt.want.EatenAtUTC)
			}
		})
	}
}

func TestValidateRejects(t *testing.T) {
	const (
		required = "is required"
		notNum   = "must be a number"
		notPos   = "must be greater than 0"
		notStr   = "must be a string"
		badTime  = "must be an RFC 3339 timestamp with an offset"
		badOff   = "offset must be between -23:59 and +23:59"
		badBody  = "must be a single JSON object"
	)
	fe := func(field, msg string) []foodlog.FieldError {
		return []foodlog.FieldError{{Field: field, Message: msg}}
	}

	tests := []struct {
		name string
		body string
		want []foodlog.FieldError
	}{
		{"servings 0", obj(food, `"servings":0`, eaten), fe("servings", notPos)},
		{"servings -0", obj(food, `"servings":-0`, eaten), fe("servings", notPos)},
		{"servings -1", obj(food, `"servings":-1`, eaten), fe("servings", notPos)},
		{"servings as string", obj(food, `"servings":"1"`, eaten), fe("servings", notNum)},
		{"servings null", obj(food, `"servings":null`, eaten), fe("servings", notNum)},
		{"servings bool", obj(food, `"servings":true`, eaten), fe("servings", notNum)},
		{"servings missing", obj(food, eaten), fe("servings", required)},
		{"servings overflows to infinity", obj(food, `"servings":1e400`, eaten), fe("servings", "must be a finite number")},
		{"servings underflows to 0", obj(food, `"servings":1e-400`, eaten), fe("servings", notPos)},

		{"eaten_at without offset", obj(food, serving, `"eaten_at":"2026-01-01T10:00:00"`), fe("eaten_at", badTime)},
		{"eaten_at offset +24:00", obj(food, serving, `"eaten_at":"2026-01-01T10:00:00+24:00"`), fe("eaten_at", badOff)},
		{"eaten_at offset -24:00", obj(food, serving, `"eaten_at":"2026-01-01T10:00:00-24:00"`), fe("eaten_at", badOff)},
		{"eaten_at offset minutes 60", obj(food, serving, `"eaten_at":"2026-01-01T10:00:00+01:60"`), fe("eaten_at", badOff)},
		{"eaten_at offset without colon", obj(food, serving, `"eaten_at":"2026-01-01T10:00:00+0100"`), fe("eaten_at", badTime)},
		{"eaten_at date only", obj(food, serving, `"eaten_at":"2026-01-01"`), fe("eaten_at", badTime)},
		{"eaten_at space separator", obj(food, serving, `"eaten_at":"2026-01-01 10:00:00Z"`), fe("eaten_at", badTime)},
		{"eaten_at year 10000 in UTC", obj(food, serving, `"eaten_at":"9999-12-31T23:30:00-01:00"`),
			fe("eaten_at", "must be between year 0000 and 9999 in UTC")},
		{"eaten_at impossible date", obj(food, serving, `"eaten_at":"2026-02-30T10:00:00Z"`), fe("eaten_at", badTime)},
		{"eaten_at empty", obj(food, serving, `"eaten_at":""`), fe("eaten_at", badTime)},
		{"eaten_at as number", obj(food, serving, `"eaten_at":1767261600`), fe("eaten_at", notStr)},
		{"eaten_at missing", obj(food, serving), fe("eaten_at", required)},

		// Food existence is checked by the store, so an unknown food_id is not tested here.
		{"food_id empty", obj(`"food_id":""`, serving, eaten), fe("food_id", "must not be empty")},
		{"food_id as number", obj(`"food_id":7`, serving, eaten), fe("food_id", notStr)},
		{"food_id null", obj(`"food_id":null`, serving, eaten), fe("food_id", notStr)},
		{"food_id missing", obj(serving, eaten), fe("food_id", required)},

		{"unknown field", obj(food, serving, eaten, `"user_id":1`), fe("user_id", "unknown field")},
		{"long unknown field name cut to 64 characters", obj(food, serving, eaten, `"`+strings.Repeat("é", 65)+`":1`),
			fe(strings.Repeat("é", 64), "unknown field")},
		{"empty object", "{}", []foodlog.FieldError{
			{Field: "food_id", Message: required},
			{Field: "servings", Message: required},
			{Field: "eaten_at", Message: required},
		}},
		{"every error reported, known fields first", obj(`"extra":true`, `"servings":0`, `"eaten_at":"yesterday"`), []foodlog.FieldError{
			{Field: "food_id", Message: required},
			{Field: "servings", Message: notPos},
			{Field: "eaten_at", Message: badTime},
			{Field: "extra", Message: "unknown field"},
		}},

		{"empty body", "", fe("body", badBody)},
		{"not JSON", "servings=1", fe("body", badBody)},
		{"null", "null", fe("body", badBody)},
		{"array", "[" + obj(food, serving, eaten) + "]", fe("body", badBody)},
		{"string", `"oatmeal"`, fe("body", badBody)},
		{"trailing comma", `{"food_id":"oatmeal",}`, fe("body", badBody)},
		{"truncated", `{"food_id":`, fe("body", badBody)},
		{"two objects", obj(food, serving, eaten) + "{}", fe("body", badBody)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, errs := foodlog.Validate([]byte(tt.body))
			if !slices.Equal(errs, tt.want) {
				t.Errorf("Validate(%s) errors =\n  %v\nwant\n  %v", tt.body, errs, tt.want)
			}
			if got != (foodlog.NewEntry{}) {
				t.Errorf("Validate(%s) = %+v, want zero NewEntry on error", tt.body, got)
			}
		})
	}
}

func TestMatches(t *testing.T) {
	tests := []struct {
		name     string
		stored   string
		incoming string
		want     bool
	}{
		{"identical", obj(food, serving, eaten), obj(food, serving, eaten), true},
		{"property order does not matter", obj(food, serving, eaten), obj(eaten, food, serving), true},
		{"servings 1 and 1.0", obj(food, `"servings":1`, eaten), obj(food, `"servings":1.0`, eaten), true},
		{"servings 1.5 and 15e-1", obj(food, `"servings":1.5`, eaten), obj(food, `"servings":15e-1`, eaten), true},
		{"different food_id", obj(food, serving, eaten), obj(`"food_id":"banana"`, serving, eaten), false},
		{"different servings", obj(food, serving, eaten), obj(food, `"servings":2`, eaten), false},
		{"Z vs +00:00, same instant", obj(food, serving, `"eaten_at":"2026-01-01T10:00:00Z"`),
			obj(food, serving, `"eaten_at":"2026-01-01T10:00:00+00:00"`), false},
		{"different offsets, same instant", obj(food, serving, `"eaten_at":"2026-01-02T00:30:00+01:00"`),
			obj(food, serving, `"eaten_at":"2026-01-01T23:30:00Z"`), false},
		{"extra fractional seconds, same instant", obj(food, serving, `"eaten_at":"2026-01-01T10:00:00Z"`),
			obj(food, serving, `"eaten_at":"2026-01-01T10:00:00.000Z"`), false},
		{"different instant", obj(food, serving, `"eaten_at":"2026-01-01T10:00:00Z"`),
			obj(food, serving, `"eaten_at":"2026-01-01T10:00:01Z"`), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stored := mustValidate(t, tt.stored)
			incoming := mustValidate(t, tt.incoming)
			if got := foodlog.Matches(stored, incoming); got != tt.want {
				t.Errorf("Matches(%s, %s) = %v, want %v", tt.stored, tt.incoming, got, tt.want)
			}
			if got := foodlog.Matches(incoming, stored); got != tt.want {
				t.Errorf("Matches(%s, %s) = %v, want %v (reversed)", tt.incoming, tt.stored, got, tt.want)
			}
		})
	}
}

func mustValidate(t *testing.T, body string) foodlog.NewEntry {
	t.Helper()
	e, errs := foodlog.Validate([]byte(body))
	if errs != nil {
		t.Fatalf("Validate(%s) errors = %v", body, errs)
	}
	return e
}
