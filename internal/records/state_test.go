package records_test

import (
	"reflect"
	"testing"

	"github.com/abellagonzalo/rail/internal/records"
)

func TestParseState(t *testing.T) {
	raw := `{"schema_version": 1, "run_id": "r", "pid": 7, "pipeline": {"name": "p", "file": "/p.yaml"},
"status": "completed", "exit_code": 0, "signal": null, "started_at": "s", "finished_at": null,
"inputs": {"issue": 7}, "trigger": null, "stages": []}`
	got, err := records.ParseState([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	zero := 0
	want := records.State{SchemaVersion: 1, RunID: "r", PID: 7, Pipeline: records.PipelineRef{Name: "p", File: "/p.yaml"},
		Status: "completed", ExitCode: &zero, StartedAt: "s", Inputs: map[string]any{"issue": 7.0}, Stages: []records.StageRecord{}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ParseState = %+v, want %+v", got, want)
	}
}

// ParseState does not check schema_version: a reader of another version
// still gets what it can decode.
func TestParseStateIgnoresSchemaVersion(t *testing.T) {
	got, err := records.ParseState([]byte(`{"schema_version": 99, "run_id": "r"}`))
	if err != nil || got.SchemaVersion != 99 {
		t.Errorf("ParseState = %+v, %v", got, err)
	}
}

func TestParseStateRejectsMalformedJSON(t *testing.T) {
	for _, in := range []string{"", "{", "[]", `{"run_id": 1}`} {
		if _, err := records.ParseState([]byte(in)); err == nil {
			t.Errorf("ParseState(%q) succeeded", in)
		}
	}
}
