// Package jsonx holds the JSON parsing and JSON Schema compiling shared by
// the stage runners, validation and the CLI.
package jsonx

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

// ErrEmpty is returned by ParseOne for input holding no JSON document at
// all (empty or only whitespace). Callers word it for their own context.
var ErrEmpty = errors.New("empty input")

// ParseOne parses b as exactly one JSON document, optionally surrounded by
// whitespace. Empty input yields ErrEmpty; a second document is an error.
func ParseOne(b []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	var v any
	if err := dec.Decode(&v); err != nil {
		if err == io.EOF {
			return nil, ErrEmpty
		}
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("more than one JSON document")
	}
	return v, nil
}
