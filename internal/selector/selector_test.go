package selector_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/abellagonzalo/rail/internal/selector"
)

func input() any {
	return map[string]any{"a": map[string]any{"b": "x"}, "n": nil, "list": []any{1.0, 2.0}, "flag": false}
}

func TestRunReturnsTheSingleResult(t *testing.T) {
	s, err := selector.Compile(".a.b")
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Run(context.Background(), input())
	if err != nil || got != "x" {
		t.Fatalf("got %v, %v; want x", got, err)
	}
}

func TestRunRejectsZeroOrSeveralResults(t *testing.T) {
	for _, src := range []string{"empty", ".list[]"} {
		s, err := selector.Compile(src)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Run(context.Background(), input()); err == nil {
			t.Errorf("%s: want an error", src)
		}
	}
}

func TestRunReportsRuntimeErrors(t *testing.T) {
	s, _ := selector.Compile(".a.b.c")
	if _, err := s.Run(context.Background(), input()); err == nil {
		t.Fatal("want an error indexing a string")
	}
}

func TestRunStopsAtTheDeadline(t *testing.T) {
	s, _ := selector.Compile("def f: f; f")
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := s.Run(ctx, input())
	if err == nil || !strings.Contains(err.Error(), "deadline") {
		t.Fatalf("got %v; want a deadline error", err)
	}
}

func TestCompileRejectsBadSyntax(t *testing.T) {
	if _, err := selector.Compile(".a |"); err == nil {
		t.Fatal("want a syntax error")
	}
}

func TestTruthUsesJqTruthinessAndCountsFailuresAsTrue(t *testing.T) {
	cases := map[string]bool{
		".flag":     false,
		".n":        false,
		".a":        true,
		".list[0]":  true,
		".list[]":   true, // two results
		"empty":     true, // no result
		".a.b.c":    true, // runtime error
		".flag | 0": true,
	}
	for src, want := range cases {
		s, err := selector.Compile(src)
		if err != nil {
			t.Fatal(err)
		}
		if got := s.Truth(context.Background(), input()); got != want {
			t.Errorf("%s: got %v, want %v", src, got, want)
		}
	}
}
