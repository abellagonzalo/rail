package engine

import (
	"context"
	"time"

	"github.com/abellagonzalo/rail/internal/pipeline"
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

// Logs receives the files one stage leaves in the run directory.
type Logs interface {
	// Write stores one stream ("prompt", "stdout" or "stderr") of one attempt.
	Write(attempt int, stream string, data []byte) error
	// WriteSchema stores an agent stage's merged schema as
	// schemas/<stage_id>.json and returns that file's path (§6.1).
	WriteSchema(data []byte) (path string, err error)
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

	// Agent stages (§6): the profile, the rendered prompt and, when it
	// selects resume_cmd, the session to resume (§4.6). Agent is nil for
	// every other stage. Env already layers the profile's env.
	Agent         *pipeline.AgentProfile
	Prompt        string
	ResumeSession string

	Logs Logs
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

// Reasons (§5.1).
const (
	ReasonExitCode      = "exit_code"
	ReasonTimeout       = "timeout"
	ReasonFatalPattern  = "fatal_pattern"
	ReasonCLIError      = "cli_error"
	ReasonInvalidOutput = "invalid_output"
	ReasonRender        = "render"
	ReasonPredicate     = "predicate"
	ReasonReported      = "reported"
	ReasonHookFailed    = "hook_failed"
	ReasonAbort         = "abort"
	ReasonInterrupted   = "interrupted"
	ReasonStoreError    = "store_error"
)

// StageResult is what a runner returns: the five-key stage result (§5.1)
// plus the record-only fields of §8.3.
type StageResult struct {
	Result

	ExitCode *int // subprocess stages only; nil when killed by a signal
	Attempts *int // agent stages only
	// AttemptLog has one entry per agent attempt, each a stage_attempt event.
	AttemptLog []Attempt
	// Stops are the stop-sequence steps rail took, each a stage_stop event.
	Stops []Stop
}

// Attempt is one attempt of an agent stage (§6.3).
type Attempt struct {
	FailureReason *string // nil when the attempt produced a valid envelope
	Resumed       bool    // the attempt ran resume_cmd
}

// Stop is one stop-sequence step (§7.2): step sigterm or sigkill, cause
// timeout or interrupt.
type Stop struct {
	Step  string
	Cause string
}
