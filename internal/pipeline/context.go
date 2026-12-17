package pipeline

// The context roots (§4.1): the names an expression reads from.
const (
	RootInputs  = "inputs"
	RootEnv     = "env"
	RootRun     = "run"
	RootLoop    = "loop"
	RootStages  = "stages"
	RootTrigger = "trigger"
)

// Keys of the fixed context roots (§4.1).
const (
	KeyStatus         = "status"
	KeyMessage        = "message"
	KeyOutput         = "output"
	KeySessionID      = "session_id"
	KeyReason         = "reason"
	KeyStageID        = "stage_id"
	KeyID             = "id"
	KeyIteration      = "iteration"
	KeyCompletedCount = "completed_count"
)

// These lists are the one declaration of the context's fixed shape: validate
// checks reads against them and the engine's context is tested against them.
// They are read-only.
var (
	// Roots are the context roots, in the order messages list them.
	Roots = []string{RootInputs, RootEnv, RootRun, RootLoop, RootStages, RootTrigger}
	// RunKeys are the keys of `run`.
	RunKeys = []string{KeyStatus, KeyMessage}
	// LoopKeys are the keys of `loop`.
	LoopKeys = []string{KeyID, KeyIteration, KeyCompletedCount}
	// ResultKeys are the keys of a stage result, `stages.<id>`.
	ResultKeys = []string{KeyStatus, KeyMessage, KeyOutput, KeySessionID, KeyReason}
	// TriggerKeys are the keys of `trigger`: a stage result's and stage_id.
	TriggerKeys = append(append([]string(nil), ResultKeys...), KeyStageID)
)
