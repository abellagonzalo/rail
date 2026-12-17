package cli

import (
	"bytes"
	"errors"
	"testing"

	"github.com/abellagonzalo/rail/internal/engine"
	"github.com/abellagonzalo/rail/internal/records"
)

func TestProgressLines(t *testing.T) {
	timeout, onError := "timeout", "on_error"
	one := 1
	cases := []struct {
		e    records.Event
		want string
	}{
		{records.RunStarted{RunID: "20261212T143005Z-a1b2c3"},
			"run 20261212T143005Z-a1b2c3 started"},
		{records.StageStarted{StageID: "setup"},
			"stage setup started"},
		{records.StageFinished{StageID: "implement", Iteration: &one, Status: "error", Reason: &timeout, DurationMS: 2700000},
			"[1] stage implement error (timeout) in 2700000ms"},
		{records.StageStarted{StageID: "comment_error", Iteration: &one, Hook: &onError},
			"[1] stage comment_error [on_error] started"},
		{records.StageFinished{StageID: "setup", Status: "completed", DurationMS: 812},
			"stage setup completed in 812ms"},
		{records.InterruptReceived{Signal: "SIGINT"},
			"interrupt received: SIGINT"},
		{records.RunFinished{Status: "interrupted", ExitCode: 130, DurationMS: 2712000},
			"run finished: interrupted (exit 130) in 2712000ms"},
	}
	for _, c := range cases {
		got, ok := progressLine(c.e)
		if !ok || got != c.want {
			t.Errorf("%s: got %q, want %q", c.e.Type(), got, c.want)
		}
	}
	if _, ok := progressLine(records.IterationStarted{}); ok {
		t.Error("iteration_started must produce no line")
	}
}

// brokenStore fails every write.
type brokenStore struct{ engine.Store }

func (brokenStore) SaveState(records.State) error   { return errors.New("permission denied") }
func (brokenStore) AppendEvent(records.Entry) error { return errors.New("no space left on device") }

func TestReporterPrintsLinesWhenTheStoreFailsAndTheErrorOnce(t *testing.T) {
	var buf bytes.Buffer
	r := &reporter{Store: brokenStore{}, w: &buf}
	if err := r.AppendEvent(records.Entry{Event: records.RunStarted{RunID: "x"}}); err == nil {
		t.Error("AppendEvent hid the store error")
	}
	if err := r.SaveState(records.State{}); err == nil {
		t.Error("SaveState hid the store error")
	}
	r.AppendEvent(records.Entry{Event: records.RunFinished{Status: "failed", ExitCode: 1, DurationMS: 5}})
	want := "rail: cannot write events.jsonl: no space left on device\n" +
		"run x started\n" +
		"run finished: failed (exit 1) in 5ms\n"
	if buf.String() != want {
		t.Errorf("stderr:\n%s\nwant:\n%s", buf.String(), want)
	}
}
