package records_test

import (
	"encoding/json"
	"testing"

	"github.com/abellagonzalo/rail/internal/records"
)

func TestLoopExit(t *testing.T) {
	loop := records.StageRecord{
		ID:         "loop",
		Result:     &records.Result{Status: "completed", Output: records.LoopOutput(3, 2, "break")},
		Iterations: []records.IterationRecord{},
	}
	roundTripped := func() records.StageRecord {
		b, err := json.Marshal(records.State{Stages: []records.StageRecord{loop}})
		if err != nil {
			t.Fatal(err)
		}
		st, err := records.ParseState(b)
		if err != nil {
			t.Fatal(err)
		}
		return st.Stages[0]
	}()
	plain := records.StageRecord{ID: "s", Result: &records.Result{Status: "completed", Output: map[string]any{"exit": "x"}}}
	running := records.StageRecord{ID: "loop", Iterations: []records.IterationRecord{}}

	for _, tc := range []struct {
		name  string
		stage records.StageRecord
		exit  string
		ok    bool
	}{
		{"built from LoopOutput", loop, "break", true},
		{"after a JSON round trip", roundTripped, "break", true},
		{"non-loop stage", plain, "", false},
		{"loop with no result yet", running, "", false},
	} {
		exit, ok := tc.stage.LoopExit()
		if exit != tc.exit || ok != tc.ok {
			t.Errorf("%s: LoopExit() = %q, %v; want %q, %v", tc.name, exit, ok, tc.exit, tc.ok)
		}
	}
}
