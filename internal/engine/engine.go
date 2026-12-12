// Package engine runs a pipeline (spec §4–5). It talks to the outside world
// only through its ports: StageRunner, Store and Clock.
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
	Store  Store
	Clock  Clock
	// Interrupts delivers the name of each SIGINT, SIGTERM or SIGHUP rail
	// receives (§5.7), e.g. "SIGINT". May be nil.
	Interrupts <-chan string
}

// Outcome is how a run ended.
type Outcome struct {
	Status   string
	ExitCode int
}

var exitCodes = map[string]int{
	RunCompleted:   0,
	RunFailed:      1,
	RunNeedsHuman:  3,
	RunInterrupted: 130,
}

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
	state   State
	seq     int
	context map[string]any // what expressions read (§4.1)
	stages  map[string]any // the context's `stages` root

	loopIdx int      // the loop's index in state.Stages, while it runs
	loopIDs []string // stages present from the current iteration (§4.3)

	// runDecided is set once the pipeline's finally starts: `run` then
	// holds the outcome decided so far (§4.2).
	runDecided bool

	// Interrupts (§5.7). The first cancels interrupted, the second closes
	// force. mu guards signals and every event emitted.
	mu          sync.Mutex
	signals     []string
	interrupted context.Context
	interrupt   context.CancelFunc
	force       chan struct{}
	watchErr    error // an event the interrupt watcher could not store
}

// placement is where a stage list runs: in or out of the loop, in or out of a hook.
type placement struct {
	iteration int    // 0 outside the loop
	hook      string // "" outside hooks
}

// listEnd is how a stage list ended (§5.2).
type listEnd struct {
	kind    endKind
	action  string  // endControl: the fired action
	message string  // endControl: the control message
	trigger Trigger // endStop: the stage that stopped the list
}

type endKind int

const (
	endDone      endKind = iota // every stage completed or was skipped
	endControl                  // a control stage fired (or the loop was aborted by one)
	endStop                     // a stage ended needs-human or error
	endInterrupt                // an interrupt was received (§5.7)
)

// Run executes the pipeline: its top-level stages, then its hooks (§5).
func Run(ctx context.Context, cfg Config, ports Ports) (Outcome, error) {
	r := &run{cfg: cfg, ports: ports, stages: map[string]any{}, force: make(chan struct{})}
	r.interrupted, r.interrupt = context.WithCancel(context.Background())
	defer r.interrupt()
	inputs := cfg.Inputs
	if inputs == nil {
		inputs = map[string]any{}
	}
	r.context = map[string]any{
		"inputs": inputs,
		"env":    envMap(cfg.Env),
		"run":    map[string]any{"status": RunRunning, "message": ""},
		"stages": r.stages,
	}
	r.state = State{
		SchemaVersion: SchemaVersion,
		RunID:         cfg.RunID,
		PID:           cfg.PID,
		Pipeline:      PipelineRef{Name: cfg.Pipeline.Name, File: cfg.PipelineFile},
		Status:        RunRunning,
		StartedAt:     FormatTime(cfg.StartedAt),
		Inputs:        inputs,
		Stages:        []StageRecord{},
	}
	if err := r.ports.Store.SaveState(r.state); err != nil {
		return Outcome{}, err
	}
	if err := r.emit(cfg.StartedAt, EventRunStarted,
		Field{"run_id", cfg.RunID},
		Field{"schema_version", SchemaVersion},
		Field{"pipeline", r.state.Pipeline},
		Field{"inputs", r.state.Inputs},
	); err != nil {
		return Outcome{}, err
	}
	stopWatching := r.watchInterrupts()
	defer stopWatching()
	// Stages outside finally stop on the first interrupt.
	stageCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(r.interrupted, cancel)()

	p := cfg.Pipeline
	end, err := r.runList(stageCtx, p.Stages, placement{})
	if err != nil {
		return Outcome{}, err
	}
	status, message := RunCompleted, ""
	switch end.kind {
	case endControl: // only abort is allowed at the top level
		status, message = RunFailed, end.message
	case endStop:
		trig := end.trigger
		r.state.Trigger = &trig
		status, message = RunFailed, trig.Message
		if trig.Status == StatusNeedsHuman {
			status = RunNeedsHuman
		}
		_, hookEnd, err := r.runTriggeredHook(stageCtx, p.OnError, p.OnNeedsHuman, levelPipeline, placement{}, trig)
		if err != nil {
			return Outcome{}, err
		}
		if hookEnd.kind == endStop { // a pipeline hook failure fires nothing
			status, message = RunFailed, hookEnd.trigger.Message
		}
	}

	if r.isInterrupted() {
		status, message = RunInterrupted, r.interruptMessage()
	}

	r.runDecided = true
	r.context["run"] = map[string]any{"status": status, "message": message}
	failed, err := r.runFinally(ctx, p.Finally, levelPipeline, placement{})
	if err != nil {
		return Outcome{}, err
	}
	if failed {
		status = RunFailed
	}
	if r.isInterrupted() { // 130 beats 1 (§2.1)
		status = RunInterrupted
	}
	stopWatching()
	return r.finish(status)
}

// watchInterrupts receives interrupts until the returned function is
// called (§5.7): each emits interrupt_received; the first cancels
// r.interrupted, the second closes r.force.
func (r *run) watchInterrupts() (stop func()) {
	quit, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-quit:
				return
			case sig, ok := <-r.ports.Interrupts:
				if !ok {
					return
				}
				r.mu.Lock()
				r.signals = append(r.signals, sig)
				n := len(r.signals)
				if err := r.emitLocked(r.ports.Clock.Now(), EventInterruptReceived,
					Field{"signal", sig}, Field{"count", n}); err != nil && r.watchErr == nil {
					r.watchErr = err
				}
				switch n {
				case 1:
					r.interrupt()
				case 2:
					close(r.force)
				}
				r.mu.Unlock()
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			close(quit)
			<-done
		})
	}
}

func (r *run) isInterrupted() bool { return r.interrupted.Err() != nil }

func (r *run) isForced() bool {
	select {
	case <-r.force:
		return true
	default:
		return false
	}
}

// interruptMessage is "interrupted by <SIG>", naming the signal that
// stopped the stage: the second once the run was forced, else the first.
func (r *run) interruptMessage() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch {
	case len(r.signals) == 0:
		return "interrupted"
	case len(r.signals) >= 2 && r.isForced():
		return "interrupted by " + r.signals[1]
	default:
		return "interrupted by " + r.signals[0]
	}
}

// interruptedResult is the result of a loop an interrupt ended.
func (r *run) interruptedResult() Result {
	reason := ReasonInterrupted
	return Result{Status: StatusError, Message: r.interruptMessage(), Reason: &reason}
}

// syncRun refreshes `run` before an expression is read (§4.2): outside the
// pipeline's finally it is running, or interrupted once an interrupt was
// received.
func (r *run) syncRun() {
	if r.runDecided {
		return
	}
	status := RunRunning
	if r.isInterrupted() {
		status = RunInterrupted
	}
	r.context["run"] = map[string]any{"status": status, "message": ""}
}

// runList runs a stage list in order until a stage stops it (§5.2).
//
// An interrupt ends the list at the next stage boundary, whatever the
// stage's result (§5.7).
func (r *run) runList(ctx context.Context, stages []pipeline.Stage, sc placement) (listEnd, error) {
	for _, st := range stages {
		if r.isInterrupted() {
			return listEnd{kind: endInterrupt}, nil
		}
		res, action, err := r.runStage(ctx, st, sc)
		if err != nil {
			return listEnd{}, err
		}
		if r.isInterrupted() {
			return listEnd{kind: endInterrupt}, nil
		}
		if action != "" {
			return listEnd{kind: endControl, action: action, message: res.Message}, nil
		}
		if res.Status == StatusError || res.Status == StatusNeedsHuman {
			return listEnd{kind: endStop, trigger: triggerOf(st.ID, res.Result)}, nil
		}
	}
	return listEnd{kind: endDone}, nil
}

// runHook runs an on_error or on_needs_human hook. A hook with no stages
// runs nothing and emits nothing.
func (r *run) runHook(ctx context.Context, h *pipeline.Hook, name, level string, sc placement, triggerID *string) (listEnd, error) {
	if h == nil || len(h.Stages) == 0 {
		return listEnd{kind: endDone}, nil
	}
	if err := r.emitHookTriggered(level, name, sc, triggerID); err != nil {
		return listEnd{}, err
	}
	return r.runList(ctx, h.Stages, placement{iteration: sc.iteration, hook: name})
}

// runTriggeredHook runs onError or onNeedsHuman, whichever the trigger's
// status selects, with `trigger` in the context. It returns the hook it chose.
func (r *run) runTriggeredHook(ctx context.Context, onError, onNeedsHuman *pipeline.Hook, level string, sc placement, t Trigger) (*pipeline.Hook, listEnd, error) {
	hook, name := onError, pipeline.HookOnError
	if t.Status == StatusNeedsHuman {
		hook, name = onNeedsHuman, pipeline.HookOnNeedsHuman
	}
	r.context["trigger"] = triggerValue(t)
	defer delete(r.context, "trigger")
	end, err := r.runHook(ctx, hook, name, level, sc, &t.StageID)
	return hook, end, err
}

// runFinally runs every stage of a finally hook, best-effort (§5.6), and
// reports whether any of them failed. A first interrupt does not stop it;
// a second one skips its remaining stages (§5.7).
func (r *run) runFinally(ctx context.Context, h *pipeline.Hook, level string, sc placement) (bool, error) {
	if h == nil || len(h.Stages) == 0 || r.isForced() {
		return false, nil
	}
	ctx = context.WithoutCancel(ctx)
	if err := r.emitHookTriggered(level, pipeline.HookFinally, sc, nil); err != nil {
		return false, err
	}
	failed := false
	for _, st := range h.Stages {
		if r.isForced() {
			break
		}
		res, _, err := r.runStage(ctx, st, placement{iteration: sc.iteration, hook: pipeline.HookFinally})
		if err != nil {
			return false, err
		}
		if res.Status == StatusError || res.Status == StatusNeedsHuman {
			failed = true
		}
	}
	return failed, nil
}

func (r *run) emitHookTriggered(level, name string, sc placement, triggerID *string) error {
	var trig any
	if triggerID != nil {
		trig = *triggerID
	}
	return r.emit(r.ports.Clock.Now(), EventHookTriggered,
		Field{"level", level}, Field{"hook", name}, Field{"iteration", iterationValue(sc)},
		Field{"trigger_stage_id", trig})
}

// records is the record list a stage at sc is appended to.
func (r *run) records(sc placement) *[]StageRecord {
	if sc.iteration > 0 {
		return &r.currentIteration().Stages
	}
	return &r.state.Stages
}

// runStage runs one stage and records it. action is set when the stage
// ends its list through control: a fired control stage's action, or abort
// for a loop that a control abort ended.
func (r *run) runStage(ctx context.Context, st pipeline.Stage, sc placement) (res StageResult, action string, err error) {
	startedAt := r.ports.Clock.Now()
	rec := StageRecord{ID: st.ID, StartedAt: FormatTime(startedAt)}
	if sc.hook != "" {
		h := sc.hook
		rec.Hook = &h
	}
	recs := r.records(sc)
	*recs = append(*recs, rec)
	idx := len(*recs) - 1
	if err := r.ports.Store.SaveState(r.state); err != nil {
		return res, "", err
	}
	if err := r.emit(startedAt, EventStageStarted, stageFields(st.ID, sc)...); err != nil {
		return res, "", err
	}

	if st.Type == pipeline.TypeLoop {
		r.loopIdx = idx
		res, action, err = r.runLoop(ctx, st)
		if err != nil {
			return res, "", err
		}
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
	for _, stop := range res.Stops {
		if err := r.emit(r.ports.Clock.Now(), EventStageStop,
			Field{"stage_id", st.ID}, Field{"iteration", iterationValue(sc)},
			Field{"step", stop.Step}, Field{"cause", stop.Cause}); err != nil {
			return res, "", err
		}
	}

	finishedAt := r.ports.Clock.Now()
	fin := FormatTime(finishedAt)
	dur := durationMS(startedAt, finishedAt)
	done := &(*r.records(sc))[idx]
	done.FinishedAt = &fin
	done.DurationMS = &dur
	done.ExitCode = res.ExitCode
	done.Attempts = res.Attempts
	result := res.Result
	done.Result = &result
	r.stages[st.ID] = resultValue(result)
	if sc.iteration > 0 {
		r.loopIDs = append(r.loopIDs, st.ID)
	}
	if err := r.ports.Store.SaveState(r.state); err != nil {
		return res, "", err
	}
	err = r.emit(finishedAt, EventStageFinished, append(stageFields(st.ID, sc),
		Field{"status", res.Status}, Field{"reason", res.Reason}, Field{"duration_ms", dur})...)
	return res, action, err
}

// execute evaluates the stage's `if`, renders its templated fields and
// runs it (§5.2 steps 1–3). fired is set when a control stage fired.
func (r *run) execute(ctx context.Context, st pipeline.Stage, sc placement) (res StageResult, fired bool) {
	r.syncRun()
	if ok, res := r.predicate(st); !ok {
		return res, false
	}
	if st.Type == pipeline.TypeControl {
		msg, err := expr.Render(st.Message, r.context)
		if err != nil {
			return failure(ReasonRender, "message: "+err.Error()), false
		}
		return StageResult{Result: Result{Status: StatusCompleted, Message: msg}}, true
	}
	run, err := expr.Render(st.Run, r.context)
	if err != nil {
		return failure(ReasonRender, "run: "+err.Error()), false
	}
	cwd, err := expr.Render(st.Cwd, r.context)
	if err != nil {
		return failure(ReasonRender, "cwd: "+err.Error()), false
	}
	env := make(map[string]string, len(st.Env))
	for _, k := range sortedKeys(st.Env) {
		v, err := expr.Render(st.Env[k], r.context)
		if err != nil {
			return failure(ReasonRender, "env."+k+": "+err.Error()), false
		}
		env[k] = v
	}
	return r.ports.Runner.Run(ctx, Request{
		StageID:      st.ID,
		Iteration:    sc.iteration,
		Run:          run,
		Cwd:          r.resolveCwd(cwd),
		Env:          layerEnv(r.cfg.Env, env),
		Timeout:      st.Timeout,
		ParseJSON:    st.ParseJSON,
		Envelope:     st.Envelope,
		OutputSchema: st.OutputSchema,
		Logs:         r.ports.Store.StageLogs(sc.iteration, st.ID),
		Force:        r.force,
	}), false
}

// predicate evaluates the stage's `if` (§4.5). When the stage must not run,
// ok is false and res is its result.
func (r *run) predicate(st pipeline.Stage) (ok bool, res StageResult) {
	if st.If == "" {
		return true, res
	}
	holds, err := expr.EvalBool(st.If, r.context)
	if err != nil {
		return false, failure(ReasonPredicate, "if: "+err.Error())
	}
	if !holds {
		return false, StageResult{Result: Result{Status: StatusSkipped}}
	}
	return true, res
}

// runLoop runs the loop's iterations (§5.4) and returns the loop's own
// result. action is abort when a control abort ended the loop.
func (r *run) runLoop(ctx context.Context, st pipeline.Stage) (StageResult, string, error) {
	r.syncRun()
	if ok, res := r.predicate(st); !ok {
		return res, "", nil
	}
	iterations, completedCount := 0, 0
	loopExit := ""
	var result Result // the loop's result, but for its output
	controlAbort := false

	for loopExit == "" {
		if r.isInterrupted() { // start no further iterations
			loopExit, result = ExitInterrupted, r.interruptedResult()
			break
		}
		if iterations == st.MaxIterations {
			loopExit = ExitMaxIterations
			result = Result{Status: StatusCompleted}
			break
		}
		iterations++
		r.clearLoopStages()
		loopCtx := map[string]any{"id": st.ID, "iteration": iterations, "completed_count": completedCount}
		r.context["loop"] = loopCtx

		startedAt := r.ports.Clock.Now()
		rec := &r.state.Stages[r.loopIdx]
		rec.Iterations = append(rec.Iterations, IterationRecord{
			Iteration: iterations, StartedAt: FormatTime(startedAt), Stages: []StageRecord{},
		})
		if err := r.ports.Store.SaveState(r.state); err != nil {
			return StageResult{}, "", err
		}
		if err := r.emit(startedAt, EventIterationStarted, Field{"loop_id", st.ID}, Field{"iteration", iterations}); err != nil {
			return StageResult{}, "", err
		}
		sc := placement{iteration: iterations}

		itExit := ""
		var trig *Trigger
		// control applies a fired break, next_iteration or abort (§5.3).
		control := func(action, msg string) {
			switch action {
			case pipeline.ActionBreak:
				itExit, loopExit = ExitBreak, ExitBreak
				result = Result{Status: StatusCompleted, Message: msg}
			case pipeline.ActionNextIteration:
				itExit = ExitNextIteration
			case pipeline.ActionAbort:
				itExit, loopExit, controlAbort = ExitAbort, ExitAbort, true
				reason := ReasonAbort
				result = Result{Status: StatusError, Message: msg, Reason: &reason}
			}
		}
		hookFailed := func() {
			itExit, loopExit = ExitAbort, ExitAbort
			reason := ReasonHookFailed
			msg := ""
			if trig != nil {
				msg = trig.Message
			}
			result = Result{Status: StatusError, Message: msg, Reason: &reason}
		}

		end, err := r.runList(ctx, st.Stages, sc)
		if err != nil {
			return StageResult{}, "", err
		}
		switch end.kind {
		case endDone:
			itExit = ExitEnd
			completedCount++
			loopCtx["completed_count"] = completedCount
		case endControl:
			control(end.action, end.message)
		case endStop:
			t := end.trigger
			trig = &t
			r.currentIteration().Trigger = trig
			hook, hookEnd, err := r.runTriggeredHook(ctx, st.OnError, st.OnNeedsHuman, levelLoop, sc, t)
			if err != nil {
				return StageResult{}, "", err
			}
			switch {
			case hookEnd.kind == endStop:
				hookFailed()
			case hookEnd.kind == endControl: // replaces then
				control(hookEnd.action, hookEnd.message)
			case hook != nil && hook.Then == pipeline.ThenNextIteration:
				itExit = ExitNextIteration
			default: // then: abort
				itExit, loopExit = ExitAbort, ExitAbort
				result = Result{Status: t.Status, Message: t.Message, Reason: t.Reason}
			}
		}

		failed, err := r.runFinally(ctx, st.Finally, levelLoop, sc)
		if err != nil {
			return StageResult{}, "", err
		}
		if failed && !controlAbort {
			hookFailed()
		}
		if r.isInterrupted() {
			itExit, loopExit, controlAbort = ExitInterrupted, ExitInterrupted, false
			result = r.interruptedResult()
		}

		finishedAt := r.ports.Clock.Now()
		fin := FormatTime(finishedAt)
		it := r.currentIteration()
		it.FinishedAt = &fin
		it.Exit = &itExit
		if err := r.ports.Store.SaveState(r.state); err != nil {
			return StageResult{}, "", err
		}
		if err := r.emit(finishedAt, EventIterationFinished,
			Field{"loop_id", st.ID}, Field{"iteration", iterations}, Field{"exit", itExit}); err != nil {
			return StageResult{}, "", err
		}
	}

	r.clearLoopStages()
	delete(r.context, "loop")
	result.Output = map[string]any{"iterations": iterations, "completed_count": completedCount, "exit": loopExit}
	if err := r.emit(r.ports.Clock.Now(), EventLoopFinished,
		Field{"loop_id", st.ID}, Field{"exit", loopExit},
		Field{"iterations", iterations}, Field{"completed_count", completedCount}); err != nil {
		return StageResult{}, "", err
	}
	action := ""
	if controlAbort {
		action = pipeline.ActionAbort
	}
	return StageResult{Result: result}, action, nil
}

func (r *run) currentIteration() *IterationRecord {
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

func triggerOf(id string, res Result) Trigger {
	return Trigger{StageID: id, Status: res.Status, Message: res.Message, Output: res.Output,
		SessionID: res.SessionID, Reason: res.Reason}
}

// triggerValue is a trigger as expressions see it (§4.1).
func triggerValue(t Trigger) map[string]any {
	v := resultValue(Result{Status: t.Status, Message: t.Message, Output: t.Output, SessionID: t.SessionID, Reason: t.Reason})
	v["stage_id"] = t.StageID
	return v
}

func failure(reason, msg string) StageResult {
	return StageResult{Result: Result{Status: StatusError, Message: msg, Reason: &reason}}
}

// resultValue is a stage result as expressions see it: the five keys, with
// null for absent session ids and reasons.
func resultValue(res Result) map[string]any {
	v := map[string]any{
		"status":     res.Status,
		"message":    res.Message,
		"output":     res.Output,
		"session_id": nil,
		"reason":     nil,
	}
	if res.SessionID != nil {
		v["session_id"] = *res.SessionID
	}
	if res.Reason != nil {
		v["reason"] = *res.Reason
	}
	return v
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

// stageFields are the fields every stage event starts with. Iteration is
// null outside the loop, hook outside hooks.
func stageFields(id string, sc placement) []Field {
	var hook any
	if sc.hook != "" {
		hook = sc.hook
	}
	return []Field{{"stage_id", id}, {"iteration", iterationValue(sc)}, {"hook", hook}}
}

func iterationValue(sc placement) any {
	if sc.iteration == 0 {
		return nil
	}
	return sc.iteration
}

func (r *run) finish(status string) (Outcome, error) {
	finishedAt := r.ports.Clock.Now()
	fin := FormatTime(finishedAt)
	if r.watchErr != nil {
		return Outcome{}, r.watchErr
	}
	code := exitCodes[status]
	if r.isInterrupted() {
		r.mu.Lock()
		sig := r.signals[0]
		r.mu.Unlock()
		r.state.Signal = &sig
	}
	r.state.Status = status
	r.state.ExitCode = &code
	r.state.FinishedAt = &fin
	if err := r.ports.Store.SaveState(r.state); err != nil {
		return Outcome{}, err
	}
	err := r.emit(finishedAt, EventRunFinished,
		Field{"status", status}, Field{"exit_code", code},
		Field{"duration_ms", durationMS(r.cfg.StartedAt, finishedAt)},
	)
	return Outcome{Status: status, ExitCode: code}, err
}

func (r *run) emit(ts time.Time, typ string, fields ...Field) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.emitLocked(ts, typ, fields...)
}

func (r *run) emitLocked(ts time.Time, typ string, fields ...Field) error {
	r.seq++
	return r.ports.Store.AppendEvent(Event{Seq: r.seq, TS: ts, Type: typ, Fields: fields})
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

// layerEnv overlays a stage's env on rail's environment, key by key (§6.1).
func layerEnv(base []string, overlay map[string]string) []string {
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
