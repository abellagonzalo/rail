package jsonx_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/abellagonzalo/rail/internal/jsonx"
)

func TestParseOne(t *testing.T) {
	for name, tc := range map[string]struct {
		in   string
		want any
	}{
		"one document":           {`{"a":1}`, map[string]any{"a": 1.0}},
		"surrounding whitespace": {" \n\t[1, \"x\"]\n ", []any{1.0, "x"}},
		"scalar":                 {`"s"`, "s"},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := jsonx.ParseOne([]byte(tc.in))
			if err != nil {
				t.Fatalf("ParseOne(%q): %v", tc.in, err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("ParseOne(%q) = %#v, want %#v", tc.in, got, tc.want)
			}
		})
	}
}

func TestParseOneEmpty(t *testing.T) {
	for _, in := range []string{"", " \n\t "} {
		if _, err := jsonx.ParseOne([]byte(in)); !errors.Is(err, jsonx.ErrEmpty) {
			t.Errorf("ParseOne(%q) error = %v, want ErrEmpty", in, err)
		}
	}
}

func TestParseOneRejects(t *testing.T) {
	_, err := jsonx.ParseOne([]byte(`{"a":1} {"b":2}`))
	if err == nil || err.Error() != "more than one JSON document" {
		t.Errorf("two documents: error = %v", err)
	}
	if _, err := jsonx.ParseOne([]byte(`{"a":`)); err == nil || errors.Is(err, jsonx.ErrEmpty) {
		t.Errorf("invalid JSON: error = %v, want a decode error", err)
	}
}
