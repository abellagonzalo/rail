package cli

import (
	"bytes"
	"errors"
	"testing"

	"github.com/abellagonzalo/rail/internal/engine"
	"github.com/abellagonzalo/rail/internal/records"
)

func TestEventLines(t *testing.T) {
	timeout := "timeout"
	cases := []struct {
		e    records.Event
		want string
	}{
		{records.Event{Type: "run_started", Fields: []records.Field{{Key: "run_id", Value: "20261212T143005Z-a1b2c3"}}},
			"run 20261212T143005Z-a1b2c3 started"},
		{records.Event{Type: "stage_started", Fields: []records.Field{{Key: "stage_id", Value: "setup"}, {Key: "iteration", Value: nil}, {Key: "hook", Value: nil}}},
			"stage setup started"},
		{records.Event{Type: "stage_finished", Fields: []records.Field{{Key: "stage_id", Value: "implement"}, {Key: "iteration", Value: 1}, {Key: "hook", Value: nil},
			{Key: "status", Value: "error"}, {Key: "reason", Value: &timeout}, {Key: "duration_ms", Value: int64(2700000)}}},
			"[1] stage implement error (timeout) in 2700000ms"},
		{records.Event{Type: "stage_started", Fields: []records.Field{{Key: "stage_id", Value: "comment_error"}, {Key: "iteration", Value: 1}, {Key: "hook", Value: "on_error"}}},
			"[1] stage comment_error [on_error] started"},
		{records.Event{Type: "stage_finished", Fields: []records.Field{{Key: "stage_id", Value: "setup"}, {Key: "iteration", Value: nil}, {Key: "hook", Value: nil},
			{Key: "status", Value: "completed"}, {Key: "reason", Value: (*string)(nil)}, {Key: "duration_ms", Value: int64(812)}}},
			"stage setup completed in 812ms"},
		{records.Event{Type: "interrupt_received", Fields: []records.Field{{Key: "signal", Value: "SIGINT"}}},
			"interrupt received: SIGINT"},
		{records.Event{Type: "run_finished", Fields: []records.Field{{Key: "status", Value: "interrupted"}, {Key: "exit_code", Value: 130}, {Key: "duration_ms", Value: int64(2712000)}}},
			"run finished: interrupted (exit 130) in 2712000ms"},
	}
	for _, c := range cases {
		got, ok := eventLine(c.e)
		if !ok || got != c.want {
			t.Errorf("%s: got %q, want %q", c.e.Type, got, c.want)
		}
	}
	if _, ok := eventLine(records.Event{Type: "iteration_started"}); ok {
		t.Error("iteration_started must produce no line")
	}
}

// brokenStore fails every write.
type brokenStore struct{ engine.Store }

func (brokenStore) SaveState(records.State) error   { return errors.New("permission denied") }
func (brokenStore) AppendEvent(records.Event) error { return errors.New("no space left on device") }

func TestReporterPrintsLinesWhenTheStoreFailsAndTheErrorOnce(t *testing.T) {
	var buf bytes.Buffer
	r := &reporter{Store: brokenStore{}, w: &buf}
	if err := r.AppendEvent(records.Event{Type: "run_started", Fields: []records.Field{{Key: "run_id", Value: "x"}}}); err == nil {
		t.Error("AppendEvent hid the store error")
	}
	if err := r.SaveState(records.State{}); err == nil {
		t.Error("SaveState hid the store error")
	}
	r.AppendEvent(records.Event{Type: "run_finished", Fields: []records.Field{{Key: "status", Value: "failed"},
		{Key: "exit_code", Value: 1}, {Key: "duration_ms", Value: int64(5)}}})
	want := "rail: cannot write events.jsonl: no space left on device\n" +
		"run x started\n" +
		"run finished: failed (exit 1) in 5ms\n"
	if buf.String() != want {
		t.Errorf("stderr:\n%s\nwant:\n%s", buf.String(), want)
	}
}
