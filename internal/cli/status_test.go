package cli

import (
	"bytes"
	"os"
	"testing"

	"github.com/abellagonzalo/rail/internal/records"
)

// A running run whose recorded pid is alive prints `status running`,
// without `(process gone)` (§2.4). This test process is the live pid; a
// golden cannot freeze one, so this is a unit test, not a testdata/run case.
// Unfinished stages and iterations read `running`; an unfinished loop has
// no ` exit=`.
func TestWriteStatusRunningLivePID(t *testing.T) {
	end := "end"
	st := records.State{
		RunID:     "20261212T143005Z-a1b2c3",
		PID:       os.Getpid(),
		Pipeline:  records.PipelineRef{Name: "issue-worker"},
		Status:    records.RunRunning,
		StartedAt: "2026-12-12T14:30:05.123Z",
		Stages: []records.StageRecord{
			{ID: "setup", Result: &records.Result{Status: "completed"}},
			{ID: "process_queue", Iterations: []records.IterationRecord{
				{Iteration: 1, Exit: &end},
				{Iteration: 2},
			}},
		},
	}
	var out bytes.Buffer
	writeStatus(&out, st)
	want := "run 20261212T143005Z-a1b2c3 issue-worker\n" +
		"status running\n" +
		"started 2026-12-12T14:30:05.123Z\n" +
		"stage setup completed\n" +
		"stage process_queue running\n" +
		"  iteration 1 end\n" +
		"  iteration 2 running\n"
	if got := out.String(); got != want {
		t.Errorf("writeStatus:\ngot:\n%s\nwant:\n%s", got, want)
	}
}
