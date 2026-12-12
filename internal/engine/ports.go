package engine

import (
	"context"
	"time"
)

// StageRunner runs one stage whose templated fields are already rendered.
type StageRunner interface {
	Run(ctx context.Context, req Request) StageResult
}

// Store persists the run state and the event log (spec §8).
type Store interface {
	SaveState(State) error
	AppendEvent(Event) error
	// StageLogs returns the sink for one stage's log files (§8.2).
	StageLogs(iteration int, stageID string) Logs
}

// Logs receives a stage's raw streams.
type Logs interface {
	// Write stores one stream ("prompt", "stdout" or "stderr") of one attempt.
	Write(attempt int, stream string, data []byte) error
}

// Clock is the single clock that run ids, state and events read (§8.5).
type Clock interface{ Now() time.Time }

// Request is what a StageRunner receives: the stage's fields, already rendered.
type Request struct {
	StageID   string
	Iteration int // 0 outside the loop
	Run       string
	Cwd       string   // absolute
	Env       []string // rail's environment layered with the stage's env
	Timeout   time.Duration
	ParseJSON string
	// Envelope makes stdout an envelope (§3.2), checked against the base
	// schema with OutputSchema (when set) replacing `output`.
	Envelope     bool
	OutputSchema map[string]any
	Logs         Logs
	// Force is closed on a second interrupt: the runner SIGKILLs its
	// subprocess at once (§5.7).
	Force <-chan struct{}
}

// Stage statuses (§5.1).
const (
	StatusCompleted  = "completed"
	StatusSkipped    = "skipped"
	StatusNeedsHuman = "needs-human"
	StatusError      = "error"
)

// Reasons (§5.1) produced by the runners built so far.
const (
	ReasonExitCode      = "exit_code"
	ReasonTimeout       = "timeout"
	ReasonInvalidOutput = "invalid_output"
	ReasonRender        = "render"
	ReasonPredicate     = "predicate"
	ReasonReported      = "reported"
	ReasonHookFailed    = "hook_failed"
	ReasonAbort         = "abort"
	ReasonInterrupted   = "interrupted"
)

// StageResult is what a runner returns: the five-key stage result (§5.1)
// plus the record-only fields of §8.3.
type StageResult struct {
	Result

	ExitCode *int // subprocess stages only; nil when killed by a signal
	Attempts *int // agent stages only
	// Stops are the stop-sequence steps rail took, each a stage_stop event.
	Stops []Stop
}

// Stop is one stop-sequence step (§7.2): step sigterm or sigkill, cause
// timeout or interrupt.
type Stop struct {
	Step  string
	Cause string
}
