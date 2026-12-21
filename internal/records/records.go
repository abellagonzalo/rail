// Package records holds the shape of a run's records: the run state
// written to state.json (§8.3) and the events of events.jsonl (§8.4).
package records

import (
	"encoding/json"
	"time"
)

// SchemaVersion is the version of state.json and events.jsonl.
const SchemaVersion = 1

// File names of a run's records in its run directory (§8.1).
const (
	StateFile  = "state.json"
	EventsFile = "events.jsonl"
)

// Run statuses (§8.3).
const (
	RunRunning     = "running"
	RunCompleted   = "completed"
	RunFailed      = "failed"
	RunNeedsHuman  = "needs-human"
	RunInterrupted = "interrupted"
)

// FormatTime renders a timestamp as §8.5 requires: RFC3339 UTC, milliseconds, Z.
func FormatTime(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
}

// State is the run state written to state.json (§8.3).
type State struct {
	SchemaVersion int            `json:"schema_version"`
	RunID         string         `json:"run_id"`
	PID           int            `json:"pid"`
	Pipeline      PipelineRef    `json:"pipeline"`
	Status        string         `json:"status"`
	ExitCode      *int           `json:"exit_code"`
	Signal        *string        `json:"signal"`
	StartedAt     string         `json:"started_at"`
	FinishedAt    *string        `json:"finished_at"`
	Inputs        map[string]any `json:"inputs"`
	Trigger       *Trigger       `json:"trigger"` // the pipeline hooks' trigger
	Stages        []StageRecord  `json:"stages"`
}

// PipelineRef names the pipeline a run executes.
type PipelineRef struct {
	Name string `json:"name"`
	File string `json:"file"`
}

// StageRecord is one stage's entry in state.json.
type StageRecord struct {
	ID         string  `json:"id"`
	Hook       *string `json:"hook"`
	StartedAt  string  `json:"started_at"`
	FinishedAt *string `json:"finished_at"`
	DurationMS *int64  `json:"duration_ms"`
	ExitCode   *int    `json:"exit_code"`
	Attempts   *int    `json:"attempts"`
	Result     *Result `json:"result"`
	// Iterations is set for the loop only; nil (null) for every other stage.
	Iterations []IterationRecord `json:"iterations"`
}

// LoopOutput is a loop's result output (§5.4): its iterations,
// completed count and loop exit. It is a map, not a struct, so that it
// reads the same in the expression context, in a hook's trigger and in a
// state.json decoded from disk.
func LoopOutput(iterations, completedCount int, exit string) map[string]any {
	return map[string]any{"iterations": iterations, "completed_count": completedCount, "exit": exit}
}

// LoopExit is the loop exit of a loop's stage record; false for any
// other stage, or a loop that has no result yet.
func (s StageRecord) LoopExit() (string, bool) {
	if s.Iterations == nil || s.Result == nil {
		return "", false
	}
	out, ok := s.Result.Output.(map[string]any)
	if !ok {
		return "", false
	}
	exit, ok := out["exit"].(string)
	return exit, ok
}

// IterationRecord is one iteration of the loop in state.json.
type IterationRecord struct {
	Iteration  int           `json:"iteration"`
	StartedAt  string        `json:"started_at"`
	FinishedAt *string       `json:"finished_at"`
	Exit       *string       `json:"exit"`
	Trigger    *Trigger      `json:"trigger"`
	Stages     []StageRecord `json:"stages"`
}

// Trigger is the stage result that made a hook run, with its stage id
// (§4.1): six keys.
type Trigger struct {
	StageID   string  `json:"stage_id"`
	Status    string  `json:"status"`
	Message   string  `json:"message"`
	Output    any     `json:"output"`
	SessionID *string `json:"session_id"`
	Reason    *string `json:"reason"`
}

// Result is the five-key stage result (§5.1).
type Result struct {
	Status    string  `json:"status"`
	Message   string  `json:"message"`
	Output    any     `json:"output"`
	SessionID *string `json:"session_id"`
	Reason    *string `json:"reason"`
}

// ParseState decodes a run state as written to state.json. It does not
// check schema_version.
func ParseState(b []byte) (State, error) {
	var st State
	if err := json.Unmarshal(b, &st); err != nil {
		return State{}, err
	}
	return st, nil
}
