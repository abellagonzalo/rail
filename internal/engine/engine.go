// Package engine runs a pipeline (spec §4–5). It talks to the outside world
// only through its ports: StageRunner, RunDirs (whose run directories are
// Stores), Clock, Interrupts and Progress.
package engine

import (
	"context"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/abellagonzalo/rail/internal/expr"
	"github.com/abellagonzalo/rail/internal/pipeline"
	"github.com/abellagonzalo/rail/internal/records"
)

// Config describes one run.
type Config struct {
	Pipeline     *pipeline.Pipeline
	PipelineFile string // absolute path
	RunID        string
	PID          int
	StartedAt    time.Time      // the clock's first read, which also made the run id
	WorkDir      string         // the directory rail was started from
	Env          []string       // rail's own environment, as KEY=VALUE
	Inputs       map[string]any // every declared input, resolved (§2.2)
}

// Ports are the engine's collaborators.
type Ports struct {
	Runner StageRunner
	// RunDirs makes the run's directory, whose Store the run writes to.
	RunDirs RunDirs
	Clock   Clock
	// Interrupts delivers the name of each SIGINT, SIGTERM or SIGHUP rail
	// receives (§5.7), e.g. "SIGINT". May be nil.
	Interrupts <-chan string
	// Progress hears every event and the first store error. May be nil.
	Progress Progress
}

// Outcome is how a run ended.
type Outcome struct {
	Status   string
	ExitCode int
}

var exitCodes = map[string]int{
	records.RunCompleted:   0,
	records.RunFailed:      1,
	records.RunNeedsHuman:  3,
	records.RunInterrupted: 130,
}

// ExitCode is the exit code of a run that ends with status (§2.1).
func ExitCode(status string) int { return exitCodes[status] }

// Iteration exits and loop exits (§5.4).
const (
	ExitEnd           = "end"
	ExitNextIteration = "next_iteration"
	ExitBreak         = "break"
	ExitMaxIterations = "max_iterations"
	ExitAbort         = "abort"
	ExitInterrupted   = "interrupted"
)

// Hook levels of the hook_triggered event.
const (
	levelLoop     = "loop"
	levelPipeline = "pipeline"
)

type run struct {
	cfg     Config
	ports   Ports
	store   Store // the run directory's
	state   records.State
	seq     int
	context map[string]any // what expressions read (§4.1)
	stages  map[string]any // the context's `stages` root

	loopIdx int      // the loop's index in state.Stages, while it runs
	loopIDs []string // stages present from the current iteration (§4.3)

	// runDecided is set once the pipeline's finally starts: `run` then
	// holds the outcome decided so far (§4.2).
	runDecided bool

	// Interrupts (§5.7). The first cancels interruptCtx, the second closes
	// force. mu guards signals, storeErr and every event emitted, and
	// serializes the calls to Progress.
	mu              sync.Mutex
	signals         []string
	interruptCtx    context.Context
	cancelInterrupt context.CancelFunc
	force           chan struct{}

	storeErr error // the first store error (§5.8), nil until one occurs
}

// placement is where a stage list runs: in or out of the loop, in or out of a hook.
type placement struct {
	iteration int    // 0 outside the loop
	hook      string // "" outside hooks
}

// listEnd is how a stage list ended (§5.2).
type listEnd struct {
	kind    endKind
	action  string          // endControl: the fired action
	message string          // endControl: the control message
	trigger records.Trigger // endStop: the stage that stopped the list
}

type endKind int

const (
	endDone        endKind = iota // every stage completed or was skipped
	endControl                    // a control stage fired (or the loop was aborted by one)
	endStop                       // a stage ended needs-human or error
	endWorkStopped                // an interrupt (§5.7) or a store error (§5.8) stopped the work
)

// Run starts the run, then executes the pipeline: its top-level stages,
// then its hooks (§5).
//
// Starting the run is one place for the rule of §5.7, "an interrupt before
// run_started leaves no run directory". In order:
//   - an interrupt already received: exit 130, creating nothing;
//   - the run directory cannot be created: exit 1, or 130 if an interrupt
//     was received by then;
//   - an interrupt received once it was created: remove it and exit 130,
//     even if the removal fails;
//   - otherwise run_started is written and the run goes on.
//
// RunDirs reports its own failures; Run only decides the exit code. The
// run directory is closed when Run returns, also on a panic.
//
// A store error does not end Run early: it stops the work, lets the
// finally hooks run and fails the run (§5.8).
func Run(ctx context.Context, cfg Config, ports Ports) Outcome {
	if ports.Progress == nil {
		ports.Progress = noProgress{}
	}
	if interruptPending(ports.Interrupts) {
		return outcome(records.RunInterrupted)
	}
	dir, err := ports.RunDirs.Create(cfg.RunID)
	if err != nil {
		if interruptPending(ports.Interrupts) {
			return outcome(records.RunInterrupted)
		}
		return outcome(records.RunFailed)
	}
	defer dir.Close()
	if interruptPending(ports.Interrupts) {
		_ = dir.Remove() // a failed removal keeps the directory; still 130
		return outcome(records.RunInterrupted)
	}
	return runPipeline(ctx, cfg, ports, dir)
}

func outcome(status string) Outcome { return Outcome{Status: status, ExitCode: ExitCode(status)} }

// runPipeline writes run_started to store and runs the pipeline.
func runPipeline(ctx context.Context, cfg Config, ports Ports, store Store) Outcome {
	r := &run{cfg: cfg, ports: ports, store: store, stages: map[string]any{}, force: make(chan struct{})}
	r.interruptCtx, r.cancelInterrupt = context.WithCancel(context.Background())
	defer r.cancelInterrupt()
	inputs := cfg.Inputs
	if inputs == nil {
		inputs = map[string]any{}
	}
	r.context = map[string]any{
		pipeline.RootInputs: inputs,
		pipeline.RootEnv:    envMap(cfg.Env),
		pipeline.RootRun:    runValue(records.RunRunning, ""),
		pipeline.RootStages: r.stages,
	}
	r.state = records.State{
		SchemaVersion: records.SchemaVersion,
		RunID:         cfg.RunID,
		PID:           cfg.PID,
		Pipeline:      records.PipelineRef{Name: cfg.Pipeline.Name, File: cfg.PipelineFile},
		Status:        records.RunRunning,
		StartedAt:     records.FormatTime(cfg.StartedAt),
		Inputs:        inputs,
		Stages:        []records.StageRecord{},
	}
	r.save()
	r.emit(cfg.StartedAt, records.RunStarted{
		RunID: cfg.RunID, SchemaVersion: records.SchemaVersion, Pipeline: r.state.Pipeline, Inputs: r.state.Inputs,
	})
	stopWatching := r.watchInterrupts()
	defer stopWatching()
	// Stages outside finally stop on the first interrupt.
	stageCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(r.interruptCtx, cancel)()

	p := cfg.Pipeline
	end := r.runList(stageCtx, p.Stages, placement{})
	status, message := records.RunCompleted, ""
	switch end.kind {
	case endControl: // only abort is allowed at the top level
		status, message = records.RunFailed, end.message
	case endStop:
		trig := end.trigger
		r.state.Trigger = &trig
		status, message = records.RunFailed, trig.Message
		if trig.Status == StatusNeedsHuman {
			status = records.RunNeedsHuman
		}
		_, hookEnd := r.runTriggeredHook(stageCtx, p.OnError, p.OnNeedsHuman, levelPipeline, placement{}, trig)
		if hookEnd.kind == endStop { // a pipeline hook failure fires nothing
			status, message = records.RunFailed, hookEnd.trigger.Message
		}
	}

	if err := r.storeError(); err != nil {
		status, message = records.RunFailed, storeErrorMessage(err)
	}
	if r.isInterrupted() {
		status, message = records.RunInterrupted, r.interruptMessage()
	}

	r.runDecided = true
	r.context[pipeline.RootRun] = runValue(status, message)
	if r.runFinally(ctx, p.Finally, levelPipeline, placement{}) || r.storeError() != nil {
		status = records.RunFailed
	}
	stopWatching()         // no interrupt is received after this check
	if r.isInterrupted() { // 130 beats 1 (§2.1)
		status = records.RunInterrupted
	}
	return r.finish(status)
}

// runList runs a stage list in order until a stage stops it (§5.2).
//
// An interrupt or a store error ends the list at the next stage boundary,
// whatever the stage's result (§5.7, §5.8).
func (r *run) runList(ctx context.Context, stages []pipeline.Stage, sc placement) listEnd {
	for _, st := range stages {
		if r.workStopped() {
			return listEnd{kind: endWorkStopped}
		}
		res, action, ran := r.runStage(ctx, st, sc)
		if !ran || r.workStopped() {
			return listEnd{kind: endWorkStopped}
		}
		if action != "" {
			return listEnd{kind: endControl, action: action, message: res.Message}
		}
		if res.Status == StatusError || res.Status == StatusNeedsHuman {
			return listEnd{kind: endStop, trigger: triggerOf(st.ID, res.Result)}
		}
	}
	return listEnd{kind: endDone}
}

// runHook runs an on_error or on_needs_human hook. A hook with no stages
// runs nothing and emits nothing.
func (r *run) runHook(ctx context.Context, h *pipeline.Hook, name, level string, sc placement, triggerID *string) listEnd {
	if h == nil || len(h.Stages) == 0 {
		return listEnd{kind: endDone}
	}
	if r.workStopped() { // skipped, so not triggered (§5.7, §5.8)
		return listEnd{kind: endWorkStopped}
	}
	r.emitHookTriggered(level, name, sc, triggerID)
	return r.runList(ctx, h.Stages, placement{iteration: sc.iteration, hook: name})
}

// runTriggeredHook runs onError or onNeedsHuman, whichever the trigger's
// status selects, with `trigger` in the context. It returns the hook it chose.
func (r *run) runTriggeredHook(ctx context.Context, onError, onNeedsHuman *pipeline.Hook, level string, sc placement, t records.Trigger) (*pipeline.Hook, listEnd) {
	hook, name := onError, pipeline.HookOnError
	if t.Status == StatusNeedsHuman {
		hook, name = onNeedsHuman, pipeline.HookOnNeedsHuman
	}
	r.context[pipeline.RootTrigger] = triggerValue(t)
	defer delete(r.context, pipeline.RootTrigger)
	return hook, r.runHook(ctx, hook, name, level, sc, &t.StageID)
}

// runFinally runs every stage of a finally hook, best-effort (§5.6), and
// reports whether any of them failed. Neither a first interrupt nor a store
// error stops it; a second interrupt skips its remaining stages (§5.7, §5.8).
func (r *run) runFinally(ctx context.Context, h *pipeline.Hook, level string, sc placement) bool {
	if h == nil || len(h.Stages) == 0 || r.isForced() {
		return false
	}
	ctx = context.WithoutCancel(ctx)
	r.emitHookTriggered(level, pipeline.HookFinally, sc, nil)
	failed := false
	for _, st := range h.Stages {
		if r.isForced() {
			break
		}
		res, _, _ := r.runStage(ctx, st, placement{iteration: sc.iteration, hook: pipeline.HookFinally})
		if res.Status == StatusError || res.Status == StatusNeedsHuman {
			failed = true
		}
	}
	return failed
}

func (r *run) emitHookTriggered(level, name string, sc placement, triggerID *string) {
	r.emit(r.ports.Clock.Now(), records.HookTriggered{
		Level: level, Hook: name, Iteration: sc.iterationOrNil(), TriggerStageID: triggerID,
	})
}

// records is the record list a stage at sc is appended to.
func (r *run) records(sc placement) *[]records.StageRecord {
	if sc.iteration > 0 {
		return &r.currentIteration().Stages
	}
	return &r.state.Stages
}

// runStage runs one stage and records it. action is set when the stage
// ends its list through control: a fired control stage's action, or abort
// for a loop that a control abort ended.
//
// ran is false when the stage did not run: a stage outside finally whose
// pre-start state write failed. Its record is removed (§5.8).
func (r *run) runStage(ctx context.Context, st pipeline.Stage, sc placement) (res StageResult, action string, ran bool) {
	startedAt := r.ports.Clock.Now()
	rec := records.StageRecord{ID: st.ID, StartedAt: records.FormatTime(startedAt)}
	if sc.hook != "" {
		h := sc.hook
		rec.Hook = &h
	}
	recs := r.records(sc)
	*recs = append(*recs, rec)
	idx := len(*recs) - 1
	if !r.save() && sc.hook != pipeline.HookFinally {
		*recs = (*recs)[:idx]
		return res, "", false
	}
	r.emit(startedAt, records.StageStarted{StageID: st.ID, Iteration: sc.iterationOrNil(), Hook: sc.hookOrNil()})

	if st.Type == pipeline.TypeLoop {
		r.loopIdx = idx
		res, action = r.runLoop(ctx, st)
	} else {
		var fired bool
		res, fired = r.execute(ctx, st, sc)
		if fired {
			action = st.Action
		}
		if res.Reason != nil && *res.Reason == ReasonInterrupted {
			res.Message = r.interruptMessage()
		}
	}
	for i, a := range res.AttemptLog {
		r.emit(r.ports.Clock.Now(), records.StageAttempt{
			StageID: st.ID, Iteration: sc.iterationOrNil(), Attempt: i, FailureReason: a.FailureReason, Resumed: a.Resumed,
		})
	}
	for _, stop := range res.Stops {
		r.emit(r.ports.Clock.Now(), records.StageStop{StageID: st.ID, Iteration: sc.iterationOrNil(), Step: stop.Step, Cause: stop.Cause})
	}

	finishedAt := r.ports.Clock.Now()
	fin := records.FormatTime(finishedAt)
	dur := durationMS(startedAt, finishedAt)
	done := &(*r.records(sc))[idx]
	done.FinishedAt = &fin
	done.DurationMS = &dur
	done.ExitCode = res.ExitCode
	done.Attempts = nil // null for stages that made no agent attempt
	if n := len(res.AttemptLog); n > 0 {
		done.Attempts = &n
	}
	result := res.Result
	done.Result = &result
	r.stages[st.ID] = resultValue(result)
	if sc.iteration > 0 {
		r.loopIDs = append(r.loopIDs, st.ID)
	}
	r.save()
	r.emit(finishedAt, records.StageFinished{
		StageID: st.ID, Iteration: sc.iterationOrNil(), Hook: sc.hookOrNil(), Status: res.Status, Reason: res.Reason, DurationMS: dur,
	})
	return res, action, true
}

// execute evaluates the stage's `if`, renders its templated fields and
// runs it (§5.2 steps 1–3). fired is set when a control stage fired.
func (r *run) execute(ctx context.Context, st pipeline.Stage, sc placement) (res StageResult, fired bool) {
	r.syncRun()
	if ok, res := r.predicate(st); !ok {
		return res, false
	}
	if st.Type == pipeline.TypeControl {
		msg, err := render(st, "message", st.Message != "", st.Compiled.Message, r.context, false)
		if err != nil {
			return failure(ReasonRender, "message: "+err.Error()), false
		}
		return StageResult{Result: records.Result{Status: StatusCompleted, Message: msg}}, true
	}
	req := Request{
		StageID:              st.ID,
		Iteration:            sc.iteration,
		Timeout:              st.Timeout,
		ParseJSON:            st.ParseJSON,
		Envelope:             st.Envelope,
		OutputSchema:         st.OutputSchema,
		CompiledOutputSchema: st.Compiled.OutputSchema,
		Files:                r.store.StageFiles(sc.iteration, st.ID),
		Force:                r.force,
	}
	var err error
	envLayers := []map[string]string{nil}
	if st.Type == pipeline.TypeAgent {
		ar := &AgentRequest{Profile: r.cfg.Pipeline.Agents[st.Agent]}
		if ar.Prompt, err = render(st, "prompt", st.Prompt != "", st.Compiled.Prompt, r.context, false); err != nil {
			return failure(ReasonRender, "prompt: "+err.Error()), false
		}
		if ar.ResumeSession, err = render(st, "resume_session", st.ResumeSession != "", st.Compiled.ResumeSession, r.context, true); err != nil {
			return failure(ReasonRender, "resume_session: "+err.Error()), false
		}
		req.Agent = ar
		envLayers = []map[string]string{ar.Profile.Env}
	} else if req.Run, err = render(st, "run", st.Run != "", st.Compiled.Run, r.context, false); err != nil {
		return failure(ReasonRender, "run: "+err.Error()), false
	}
	cwd, err := render(st, "cwd", st.Cwd != "", st.Compiled.Cwd, r.context, false)
	if err != nil {
		return failure(ReasonRender, "cwd: "+err.Error()), false
	}
	env := make(map[string]string, len(st.Env))
	for _, k := range sortedKeys(st.Env) {
		v, err := render(st, "env."+k, true, st.Compiled.Env[k], r.context, false)
		if err != nil {
			return failure(ReasonRender, "env."+k+": "+err.Error()), false
		}
		env[k] = v
	}
	req.Cwd = r.resolveCwd(cwd)
	req.Env = layerEnv(r.cfg.Env, append(envLayers, env)...)
	return r.ports.Runner.Run(ctx, req), false
}

// predicate evaluates the stage's `if` (§4.5). When the stage must not run,
// ok is false and res is its result.
func (r *run) predicate(st pipeline.Stage) (ok bool, res StageResult) {
	if st.Compiled.If == nil {
		mustBeUnset(st, "if", st.If != "")
		return true, res
	}
	holds, err := st.Compiled.If.EvalBool(r.context)
	if err != nil {
		return false, failure(ReasonPredicate, "if: "+err.Error())
	}
	if !holds {
		return false, StageResult{Result: records.Result{Status: StatusSkipped}}
	}
	return true, res
}

// render renders the stage's templated field key, compiled as t; set is
// whether the stage sets it. An unset field renders as "". session renders
// it as a resume_session (§4.6).
func render(st pipeline.Stage, key string, set bool, t *expr.Text, context map[string]any, session bool) (string, error) {
	switch {
	case t == nil:
		mustBeUnset(st, key, set)
		return "", nil
	case session:
		return t.RenderSession(context)
	}
	return t.Render(context)
}

// mustBeUnset panics when the stage sets the field key but carries no
// compiled form of it: only validate.Validate makes a runnable pipeline,
// and there is no compiling at run time.
func mustBeUnset(st pipeline.Stage, key string, set bool) {
	if set {
		panic("rail bug: stage " + st.ID + ": " + key + " is not compiled: the pipeline was not compiled by validate.Validate")
	}
}

// runLoop runs the loop's iterations (§5.4) and returns the loop's own
// result. action is abort when a control abort ended the loop.
func (r *run) runLoop(ctx context.Context, st pipeline.Stage) (StageResult, string) {
	r.syncRun()
	if ok, res := r.predicate(st); !ok {
		return res, ""
	}
	iterations, completedCount := 0, 0
	loopExit := ""
	var result records.Result // the loop's result, but for its output
	controlAbort := false

	for loopExit == "" {
		if r.isInterrupted() { // start no further iterations
			loopExit, result = ExitInterrupted, r.interruptedResult()
			break
		}
		if err := r.storeError(); err != nil {
			loopExit, result = ExitAbort, storeErrorResult(err)
			break
		}
		if iterations == st.MaxIterations {
			loopExit = ExitMaxIterations
			result = records.Result{Status: StatusCompleted}
			break
		}
		iterations++
		r.clearLoopStages()
		loopCtx := map[string]any{pipeline.KeyID: st.ID, pipeline.KeyIteration: iterations, pipeline.KeyCompletedCount: completedCount}
		r.context[pipeline.RootLoop] = loopCtx

		startedAt := r.ports.Clock.Now()
		rec := &r.state.Stages[r.loopIdx]
		rec.Iterations = append(rec.Iterations, records.IterationRecord{
			Iteration: iterations, StartedAt: records.FormatTime(startedAt), Stages: []records.StageRecord{},
		})
		r.save()
		r.emit(startedAt, records.IterationStarted{LoopID: st.ID, Iteration: iterations})
		sc := placement{iteration: iterations}

		itExit := ""
		var trig *records.Trigger
		// control applies a fired break, next_iteration or abort (§5.3).
		control := func(action, msg string) {
			switch action {
			case pipeline.ActionBreak:
				itExit, loopExit = ExitBreak, ExitBreak
				result = records.Result{Status: StatusCompleted, Message: msg}
			case pipeline.ActionNextIteration:
				itExit = ExitNextIteration
			case pipeline.ActionAbort:
				itExit, loopExit, controlAbort = ExitAbort, ExitAbort, true
				reason := ReasonAbort
				result = records.Result{Status: StatusError, Message: msg, Reason: &reason}
			}
		}
		hookFailed := func() {
			itExit, loopExit = ExitAbort, ExitAbort
			reason := ReasonHookFailed
			msg := ""
			if trig != nil {
				msg = trig.Message
			}
			result = records.Result{Status: StatusError, Message: msg, Reason: &reason}
		}

		end := r.runList(ctx, st.Stages, sc)
		switch end.kind {
		case endDone:
			itExit = ExitEnd
			completedCount++
			loopCtx[pipeline.KeyCompletedCount] = completedCount
		case endControl:
			control(end.action, end.message)
		case endStop:
			t := end.trigger
			trig = &t
			r.currentIteration().Trigger = trig
			hook, hookEnd := r.runTriggeredHook(ctx, st.OnError, st.OnNeedsHuman, levelLoop, sc, t)
			switch {
			case hookEnd.kind == endStop:
				hookFailed()
			case hookEnd.kind == endControl: // replaces then
				control(hookEnd.action, hookEnd.message)
			case hook != nil && hook.Then == pipeline.ThenNextIteration:
				itExit = ExitNextIteration
			default: // then: abort
				itExit, loopExit = ExitAbort, ExitAbort
				result = records.Result{Status: t.Status, Message: t.Message, Reason: t.Reason}
			}
		}

		if r.runFinally(ctx, st.Finally, levelLoop, sc) && !controlAbort {
			hookFailed()
		}
		if r.isInterrupted() {
			itExit, loopExit, controlAbort = ExitInterrupted, ExitInterrupted, false
			result = r.interruptedResult()
		} else if err := r.storeError(); err != nil {
			itExit, loopExit, controlAbort = ExitAbort, ExitAbort, false
			result = storeErrorResult(err)
		}

		finishedAt := r.ports.Clock.Now()
		fin := records.FormatTime(finishedAt)
		it := r.currentIteration()
		it.FinishedAt = &fin
		it.Exit = &itExit
		r.save()
		r.emit(finishedAt, records.IterationFinished{LoopID: st.ID, Iteration: iterations, Exit: itExit})
	}

	r.clearLoopStages()
	delete(r.context, pipeline.RootLoop)
	result.Output = records.LoopOutput(iterations, completedCount, loopExit)
	r.emit(r.ports.Clock.Now(), records.LoopFinished{
		LoopID: st.ID, Exit: loopExit, Iterations: iterations, CompletedCount: completedCount,
	})
	action := ""
	if controlAbort {
		action = pipeline.ActionAbort
	}
	return StageResult{Result: result}, action
}

func (r *run) currentIteration() *records.IterationRecord {
	its := r.state.Stages[r.loopIdx].Iterations
	return &its[len(its)-1]
}

// clearLoopStages removes loop-body and loop-hook results from the context
// (§4.3).
func (r *run) clearLoopStages() {
	for _, id := range r.loopIDs {
		delete(r.stages, id)
	}
	r.loopIDs = nil
}

func triggerOf(id string, res records.Result) records.Trigger {
	return records.Trigger{StageID: id, Status: res.Status, Message: res.Message, Output: res.Output,
		SessionID: res.SessionID, Reason: res.Reason}
}

// triggerValue is a trigger as expressions see it (§4.1).
func triggerValue(t records.Trigger) map[string]any {
	v := resultValue(records.Result{Status: t.Status, Message: t.Message, Output: t.Output, SessionID: t.SessionID, Reason: t.Reason})
	v[pipeline.KeyStageID] = t.StageID
	return v
}

func failure(reason, msg string) StageResult {
	return StageResult{Result: records.Result{Status: StatusError, Message: msg, Reason: &reason}}
}

// resultValue is a stage result as expressions see it: the five keys, with
// null for absent session ids and reasons.
func resultValue(res records.Result) map[string]any {
	v := map[string]any{
		pipeline.KeyStatus:    res.Status,
		pipeline.KeyMessage:   res.Message,
		pipeline.KeyOutput:    res.Output,
		pipeline.KeySessionID: nil,
		pipeline.KeyReason:    nil,
	}
	if res.SessionID != nil {
		v[pipeline.KeySessionID] = *res.SessionID
	}
	if res.Reason != nil {
		v[pipeline.KeyReason] = *res.Reason
	}
	return v
}

// runValue is `run` as expressions see it (§4.1).
func runValue(status, message string) map[string]any {
	return map[string]any{pipeline.KeyStatus: status, pipeline.KeyMessage: message}
}

// envMap is rail's environment as the `env` root: a map of strings.
func envMap(env []string) map[string]any {
	out := make(map[string]any, len(env))
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok {
			out[k] = v
		}
	}
	return out
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// iterationOrNil is an event's iteration: nil (null) outside the loop.
func (sc placement) iterationOrNil() *int {
	if sc.iteration == 0 {
		return nil
	}
	it := sc.iteration
	return &it
}

// hookOrNil is an event's hook: nil (null) outside hooks.
func (sc placement) hookOrNil() *string {
	if sc.hook == "" {
		return nil
	}
	h := sc.hook
	return &h
}

// finish writes the run's final state and run_finished. A failed final
// state write still fails the run, unless it was interrupted; losing only
// run_finished does not change the outcome state.json recorded (§5.8).
func (r *run) finish(status string) Outcome {
	finishedAt := r.ports.Clock.Now()
	fin := records.FormatTime(finishedAt)
	code := ExitCode(status)
	if r.isInterrupted() {
		r.mu.Lock()
		sig := r.signals[0]
		r.mu.Unlock()
		r.state.Signal = &sig
	}
	r.state.Status = status
	r.state.ExitCode = &code
	r.state.FinishedAt = &fin
	if !r.save() && status != records.RunInterrupted {
		status, code = records.RunFailed, ExitCode(records.RunFailed)
		r.state.Status, r.state.ExitCode = status, &code
	}
	r.emit(finishedAt, records.RunFinished{Status: status, ExitCode: code, DurationMS: durationMS(r.cfg.StartedAt, finishedAt)})
	return Outcome{Status: status, ExitCode: code}
}

// resolveCwd applies §3.2: default to the start directory; relative paths
// resolve against it.
func (r *run) resolveCwd(cwd string) string {
	if cwd == "" {
		return r.cfg.WorkDir
	}
	if filepath.IsAbs(cwd) {
		return filepath.Clean(cwd)
	}
	return filepath.Join(r.cfg.WorkDir, cwd)
}

// layerEnv overlays each layer on rail's environment in turn, key by key
// (§6.1): the profile's env, then the stage's.
func layerEnv(base []string, layers ...map[string]string) []string {
	overlay := map[string]string{}
	for _, l := range layers {
		for k, v := range l {
			overlay[k] = v
		}
	}
	out := make([]string, 0, len(base)+len(overlay))
	for _, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		if _, replaced := overlay[k]; !replaced {
			out = append(out, kv)
		}
	}
	for _, k := range sortedKeys(overlay) {
		out = append(out, k+"="+overlay[k])
	}
	return out
}

func durationMS(from, to time.Time) int64 {
	return to.Sub(from).Milliseconds()
}
