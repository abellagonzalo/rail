package records

import (
	"encoding/json"
	"errors"
	"time"
)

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

// Event is the type-specific part of one line of events.jsonl (§8.4).
// Only the structs below implement it. Their fields are written in
// declaration order; a nil pointer is written as null.
type Event interface {
	// Type is the event's "type" key.
	Type() string
	event()
}

// Entry is one line of events.jsonl: seq, ts and type, then the event's
// own fields.
type Entry struct {
	Seq   int
	TS    time.Time
	Event Event
}

// MarshalJSON writes seq, ts and type first, then the event's fields.
func (e Entry) MarshalJSON() ([]byte, error) {
	if e.Event == nil {
		return nil, errors.New("records: entry has no event")
	}
	head, err := json.Marshal(struct {
		Seq  int    `json:"seq"`
		TS   string `json:"ts"`
		Type string `json:"type"`
	}{e.Seq, FormatTime(e.TS), e.Event.Type()})
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(e.Event)
	if err != nil {
		return nil, err
	}
	// Join the two objects; every event has at least one field.
	head[len(head)-1] = ','
	return append(head, body[1:]...), nil
}

// RunStarted is run_started.
type RunStarted struct {
	RunID         string         `json:"run_id"`
	SchemaVersion int            `json:"schema_version"`
	Pipeline      PipelineRef    `json:"pipeline"`
	Inputs        map[string]any `json:"inputs"`
}

// StageStarted is stage_started. Iteration is nil outside the loop, Hook
// outside hooks.
type StageStarted struct {
	StageID   string  `json:"stage_id"`
	Iteration *int    `json:"iteration"`
	Hook      *string `json:"hook"`
}

// StageAttempt is stage_attempt: one attempt of an agent stage, numbered
// from 0. FailureReason is nil on success.
type StageAttempt struct {
	StageID       string  `json:"stage_id"`
	Iteration     *int    `json:"iteration"`
	Attempt       int     `json:"attempt"`
	FailureReason *string `json:"failure_reason"`
	Resumed       bool    `json:"resumed"`
}

// StageStop is stage_stop: one step of the stop sequence.
type StageStop struct {
	StageID   string `json:"stage_id"`
	Iteration *int   `json:"iteration"`
	Step      string `json:"step"`
	Cause     string `json:"cause"`
}

// StageFinished is stage_finished.
type StageFinished struct {
	StageID    string  `json:"stage_id"`
	Iteration  *int    `json:"iteration"`
	Hook       *string `json:"hook"`
	Status     string  `json:"status"`
	Reason     *string `json:"reason"`
	DurationMS int64   `json:"duration_ms"`
}

// IterationStarted is iteration_started.
type IterationStarted struct {
	LoopID    string `json:"loop_id"`
	Iteration int    `json:"iteration"`
}

// IterationFinished is iteration_finished.
type IterationFinished struct {
	LoopID    string `json:"loop_id"`
	Iteration int    `json:"iteration"`
	Exit      string `json:"exit"`
}

// HookTriggered is hook_triggered. TriggerStageID is nil for finally.
type HookTriggered struct {
	Level          string  `json:"level"`
	Hook           string  `json:"hook"`
	Iteration      *int    `json:"iteration"`
	TriggerStageID *string `json:"trigger_stage_id"`
}

// LoopFinished is loop_finished.
type LoopFinished struct {
	LoopID         string `json:"loop_id"`
	Exit           string `json:"exit"`
	Iterations     int    `json:"iterations"`
	CompletedCount int    `json:"completed_count"`
}

// InterruptReceived is interrupt_received.
type InterruptReceived struct {
	Signal string `json:"signal"`
	Count  int    `json:"count"`
}

// RunFinished is run_finished.
type RunFinished struct {
	Status     string `json:"status"`
	ExitCode   int    `json:"exit_code"`
	DurationMS int64  `json:"duration_ms"`
}

func (RunStarted) Type() string        { return EventRunStarted }
func (StageStarted) Type() string      { return EventStageStarted }
func (StageAttempt) Type() string      { return EventStageAttempt }
func (StageStop) Type() string         { return EventStageStop }
func (StageFinished) Type() string     { return EventStageFinished }
func (IterationStarted) Type() string  { return EventIterationStarted }
func (IterationFinished) Type() string { return EventIterationFinished }
func (HookTriggered) Type() string     { return EventHookTriggered }
func (LoopFinished) Type() string      { return EventLoopFinished }
func (InterruptReceived) Type() string { return EventInterruptReceived }
func (RunFinished) Type() string       { return EventRunFinished }

func (RunStarted) event()        {}
func (StageStarted) event()      {}
func (StageAttempt) event()      {}
func (StageStop) event()         {}
func (StageFinished) event()     {}
func (IterationStarted) event()  {}
func (IterationFinished) event() {}
func (HookTriggered) event()     {}
func (LoopFinished) event()      {}
func (InterruptReceived) event() {}
func (RunFinished) event()       {}
