package records_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/abellagonzalo/rail/internal/records"
)

func TestEntryJSON(t *testing.T) {
	ts := time.Date(2026, 12, 12, 14, 30, 5, 123_000_000, time.UTC)
	str := func(s string) *string { return &s }
	num := func(n int) *int { return &n }
	cases := []struct {
		e    records.Event
		want string
	}{
		{records.RunStarted{RunID: "r1", SchemaVersion: 1, Pipeline: records.PipelineRef{Name: "demo", File: "/w/p.yaml"}, Inputs: map[string]any{"issue": 7}},
			`"type":"run_started","run_id":"r1","schema_version":1,"pipeline":{"name":"demo","file":"/w/p.yaml"},"inputs":{"issue":7}}`},
		{records.StageStarted{StageID: "setup"},
			`"type":"stage_started","stage_id":"setup","iteration":null,"hook":null}`},
		{records.StageStarted{StageID: "tell", Iteration: num(2), Hook: str("on_error")},
			`"type":"stage_started","stage_id":"tell","iteration":2,"hook":"on_error"}`},
		{records.StageAttempt{StageID: "impl", Attempt: 0, Resumed: false},
			`"type":"stage_attempt","stage_id":"impl","iteration":null,"attempt":0,"failure_reason":null,"resumed":false}`},
		{records.StageAttempt{StageID: "impl", Iteration: num(1), Attempt: 1, FailureReason: str("invalid_json"), Resumed: true},
			`"type":"stage_attempt","stage_id":"impl","iteration":1,"attempt":1,"failure_reason":"invalid_json","resumed":true}`},
		{records.StageStop{StageID: "impl", Step: "sigterm", Cause: "timeout"},
			`"type":"stage_stop","stage_id":"impl","iteration":null,"step":"sigterm","cause":"timeout"}`},
		{records.StageFinished{StageID: "setup", Status: "completed", DurationMS: 812},
			`"type":"stage_finished","stage_id":"setup","iteration":null,"hook":null,"status":"completed","reason":null,"duration_ms":812}`},
		{records.StageFinished{StageID: "impl", Iteration: num(1), Hook: str("finally"), Status: "error", Reason: str("timeout"), DurationMS: 2700000},
			`"type":"stage_finished","stage_id":"impl","iteration":1,"hook":"finally","status":"error","reason":"timeout","duration_ms":2700000}`},
		{records.IterationStarted{LoopID: "q", Iteration: 1},
			`"type":"iteration_started","loop_id":"q","iteration":1}`},
		{records.IterationFinished{LoopID: "q", Iteration: 1, Exit: "continue"},
			`"type":"iteration_finished","loop_id":"q","iteration":1,"exit":"continue"}`},
		{records.HookTriggered{Level: "pipeline", Hook: "finally"},
			`"type":"hook_triggered","level":"pipeline","hook":"finally","iteration":null,"trigger_stage_id":null}`},
		{records.HookTriggered{Level: "loop", Hook: "on_error", Iteration: num(3), TriggerStageID: str("impl")},
			`"type":"hook_triggered","level":"loop","hook":"on_error","iteration":3,"trigger_stage_id":"impl"}`},
		{records.LoopFinished{LoopID: "q", Exit: "max_iterations", Iterations: 2, CompletedCount: 1},
			`"type":"loop_finished","loop_id":"q","exit":"max_iterations","iterations":2,"completed_count":1}`},
		{records.InterruptReceived{Signal: "SIGINT", Count: 1},
			`"type":"interrupt_received","signal":"SIGINT","count":1}`},
		{records.RunFinished{Status: "interrupted", ExitCode: 130, DurationMS: 2712000},
			`"type":"run_finished","status":"interrupted","exit_code":130,"duration_ms":2712000}`},
	}
	for _, c := range cases {
		b, err := json.Marshal(records.Entry{Seq: 7, TS: ts, Event: c.e})
		if err != nil {
			t.Fatalf("%s: %v", c.e.Type(), err)
		}
		want := `{"seq":7,"ts":"2026-12-12T14:30:05.123Z",` + c.want
		if string(b) != want {
			t.Errorf("%s:\n got %s\nwant %s", c.e.Type(), b, want)
		}
	}
}

func TestEntryWithoutEventIsAnError(t *testing.T) {
	if _, err := json.Marshal(records.Entry{Seq: 1}); err == nil {
		t.Error("an entry without an event marshalled")
	}
}
