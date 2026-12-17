// Package records holds the shape of a run's records: the run state
// written to state.json (§8.3) and the events of events.jsonl (§8.4).
package records

import (
	"bytes"
	"encoding/json"
	"time"
)

// SchemaVersion is the version of state.json and events.jsonl.
const SchemaVersion = 1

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

// Event types (§8.4).
const (
	EventRunStarted        = "run_started"
	EventStageStarted      = "stage_started"
	EventStageAttempt      = "stage_attempt"
	EventStageStop         = "stage_stop"
	EventStageFinished     = "stage_finished"
	EventIterationStarted  = "iteration_started"
	EventIterationFinished = "iteration_finished"
	EventHookTriggered     = "hook_triggered"
	EventLoopFinished      = "loop_finished"
	EventInterruptReceived = "interrupt_received"
	EventRunFinished       = "run_finished"
)

// Event is one line of events.jsonl (§8.4).
type Event struct {
	Seq    int
	TS     time.Time
	Type   string
	Fields []Field // in the order they are written
}

// Field is one type-specific key of an event.
type Field struct {
	Key   string
	Value any
}

// Get returns the value of a type-specific field.
func (e Event) Get(key string) (any, bool) {
	for _, f := range e.Fields {
		if f.Key == key {
			return f.Value, true
		}
	}
	return nil, false
}

// MarshalJSON writes seq, ts and type first, then the fields in order.
func (e Event) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	write := func(i int, key string, v any) error {
		if i > 0 {
			buf.WriteByte(',')
		}
		k, _ := json.Marshal(key)
		buf.Write(k)
		buf.WriteByte(':')
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		buf.Write(b)
		return nil
	}
	head := []Field{{"seq", e.Seq}, {"ts", FormatTime(e.TS)}, {"type", e.Type}}
	for i, f := range append(head, e.Fields...) {
		if err := write(i, f.Key, f.Value); err != nil {
			return nil, err
		}
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}
