package engine

import (
	"context"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/abellagonzalo/rail/internal/pipeline"
	"github.com/abellagonzalo/rail/internal/records"
)

// StageRunner runs one stage whose templated fields are already rendered.
type StageRunner interface {
	Run(ctx context.Context, req Request) StageResult
}

// Store persists the run state and the event log (spec §8).
type Store interface {
	SaveState(records.State) error
	AppendEvent(records.Entry) error
	// StageFiles returns the sink for the files one stage leaves in the
	// run directory: its logs (§8.2) and the schema it gives the agent
	// CLI (§6.1).
	StageFiles(iteration int, stageID string) StageFiles
}

// Progress hears what a run emits, for the stderr progress lines (§2.3).
// The engine never calls it concurrently.
type Progress interface {
	// Event receives every entry the engine emits, whether or not the
	// store accepted it.
	Event(records.Entry)
	// StoreError receives the run's first store error (§5.8), once: file
	// is records.StateFile or records.EventsFile, err the store's error.
	StoreError(file string, err error)
}

// noProgress is the Progress of a run whose Ports have none.
type noProgress struct{}

func (noProgress) Event(records.Entry)      {}
func (noProgress) StoreError(string, error) {}

// RunDirs makes run directories (§8.1).
type RunDirs interface {
	// Create makes the run directory for runID and returns it.
	Create(runID string) (RunDir, error)
}

// RunDir is one run's directory: the Store the run writes to, which can
// also be removed (a run interrupted before run_started, §5.7) and closed.
type RunDir interface {
	Store
	// Remove deletes the directory of a run that did not start (§5.7).
	Remove() error
	// Close releases the directory. It may be called after Remove.
	Close() error
}

// StageFiles receives the files one stage leaves in the run directory.
type StageFiles interface {
	// WriteLog stores one log stream ("prompt", "stdout" or "stderr") of
	// one attempt.
	WriteLog(attempt int, stream string, data []byte) error
	// WriteSchema stores the schema an agent stage gives its CLI (the
	// base envelope schema, §6.2) as schemas/<stage_id>.json and returns
	// that file's path (§6.1).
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
	// CompiledOutputSchema is OutputSchema compiled by validate; nil when
	// OutputSchema is.
	CompiledOutputSchema *jsonschema.Schema

	// Agent is set for agent stages only (§6), nil for every other stage.
	// Env already layers the profile's env.
	Agent *AgentRequest

	Files StageFiles
	// Force is closed on a second interrupt: the runner SIGKILLs its
	// subprocess at once (§5.7).
	Force <-chan struct{}
}

// AgentRequest is the part of a Request only agent stages have.
type AgentRequest struct {
	Profile *pipeline.AgentProfile
	Prompt  string // rendered
	// ResumeSession is the session to resume when it selects resume_cmd
	// (§4.6); empty otherwise.
	ResumeSession string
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
	ReasonExitCode       = "exit_code"
	ReasonTimeout        = "timeout"
	ReasonUsageExhausted = "usage_exhausted"
	ReasonFatalPattern   = "fatal_pattern"
	ReasonCLIError       = "cli_error"
	ReasonInvalidOutput  = "invalid_output"
	ReasonRender         = "render"
	ReasonPredicate      = "predicate"
	ReasonReported       = "reported"
	ReasonHookFailed     = "hook_failed"
	ReasonAbort          = "abort"
	ReasonInterrupted    = "interrupted"
	ReasonStoreError     = "store_error"
)

// StageResult is what a runner returns: the five-key stage result (§5.1)
// plus the record-only fields of §8.3.
type StageResult struct {
	records.Result

	ExitCode *int // subprocess stages only; nil when killed by a signal
	// AttemptLog has one entry per agent attempt, each a stage_attempt
	// event. Its length is the record's attempts.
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
