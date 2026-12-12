package cli

import (
	"testing"

	"github.com/abellagonzalo/rail/internal/engine"
)

func TestEventLines(t *testing.T) {
	timeout := "timeout"
	cases := []struct {
		e    engine.Event
		want string
	}{
		{engine.Event{Type: "run_started", Fields: []engine.Field{{Key: "run_id", Value: "20261212T143005Z-a1b2c3"}}},
			"run 20261212T143005Z-a1b2c3 started"},
		{engine.Event{Type: "stage_started", Fields: []engine.Field{{Key: "stage_id", Value: "setup"}, {Key: "iteration", Value: nil}, {Key: "hook", Value: nil}}},
			"stage setup started"},
		{engine.Event{Type: "stage_finished", Fields: []engine.Field{{Key: "stage_id", Value: "implement"}, {Key: "iteration", Value: 1}, {Key: "hook", Value: nil},
			{Key: "status", Value: "error"}, {Key: "reason", Value: &timeout}, {Key: "duration_ms", Value: int64(2700000)}}},
			"[1] stage implement error (timeout) in 2700000ms"},
		{engine.Event{Type: "stage_started", Fields: []engine.Field{{Key: "stage_id", Value: "comment_error"}, {Key: "iteration", Value: 1}, {Key: "hook", Value: "on_error"}}},
			"[1] stage comment_error [on_error] started"},
		{engine.Event{Type: "stage_finished", Fields: []engine.Field{{Key: "stage_id", Value: "setup"}, {Key: "iteration", Value: nil}, {Key: "hook", Value: nil},
			{Key: "status", Value: "completed"}, {Key: "reason", Value: (*string)(nil)}, {Key: "duration_ms", Value: int64(812)}}},
			"stage setup completed in 812ms"},
		{engine.Event{Type: "interrupt_received", Fields: []engine.Field{{Key: "signal", Value: "SIGINT"}}},
			"interrupt received: SIGINT"},
		{engine.Event{Type: "run_finished", Fields: []engine.Field{{Key: "status", Value: "interrupted"}, {Key: "exit_code", Value: 130}, {Key: "duration_ms", Value: int64(2712000)}}},
			"run finished: interrupted (exit 130) in 2712000ms"},
	}
	for _, c := range cases {
		got, ok := eventLine(c.e)
		if !ok || got != c.want {
			t.Errorf("%s: got %q, want %q", c.e.Type, got, c.want)
		}
	}
	if _, ok := eventLine(engine.Event{Type: "iteration_started"}); ok {
		t.Error("iteration_started must produce no line")
	}
}
