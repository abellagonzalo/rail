// Package selector wraps gojq (spec §10.3): compile a selector, run it with
// a deadline, and require exactly one result.
package selector

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/itchyny/gojq"
)

// Deadline bounds one run when the caller's context has no earlier one.
const Deadline = 5 * time.Second

// Selector is a compiled gojq program.
type Selector struct {
	src  string
	code *gojq.Code
}

// Compile parses and compiles src.
func Compile(src string) (*Selector, error) {
	q, err := gojq.Parse(src)
	if err != nil {
		return nil, err
	}
	code, err := gojq.Compile(q)
	if err != nil {
		return nil, err
	}
	return &Selector{src: src, code: code}, nil
}

// String is the selector's source.
func (s *Selector) String() string { return s.src }

// Run applies the selector to v, a decoded JSON value, and returns its only
// result. Zero or several results, a runtime error and running past the
// deadline are errors.
func (s *Selector) Run(ctx context.Context, v any) (any, error) {
	ctx, cancel := context.WithTimeout(ctx, Deadline)
	defer cancel()
	iter := s.code.RunWithContext(ctx, v)
	var results []any
	for {
		r, ok := iter.Next()
		if !ok {
			break
		}
		if err, isErr := r.(error); isErr {
			if errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
				return nil, fmt.Errorf("%s: deadline exceeded", s.src)
			}
			return nil, fmt.Errorf("%s: %v", s.src, err)
		}
		results = append(results, r)
		if len(results) > 1 {
			return nil, fmt.Errorf("%s: more than one result", s.src)
		}
	}
	if len(results) == 0 {
		return nil, fmt.Errorf("%s: no result", s.src)
	}
	return results[0], nil
}

// Truth runs the selector as a predicate with jq truthiness: false and null
// are false. A failed run (error, zero or several results) counts as true.
func (s *Selector) Truth(ctx context.Context, v any) bool {
	r, err := s.Run(ctx, v)
	if err != nil {
		return true
	}
	return r != nil && r != false
}
