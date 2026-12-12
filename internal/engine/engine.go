// Package engine runs a pipeline (spec §4–5). It talks to the outside world
// only through its ports: StageRunner, Store and Clock.
package engine

import (
	"context"
	"path/filepath"
	"sort"
	"strings"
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

type run struct {
	cfg     Config
	ports   Ports
	state   State
	seq     int
	context map[string]any // what expressions read (§4.1)
	stages  map[string]any // the context's `stages` root
}

// Run executes the pipeline's top-level stages in order.
func Run(ctx context.Context, cfg Config, ports Ports) (Outcome, error) {
	r := &run{cfg: cfg, ports: ports, stages: map[string]any{}}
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

	status := RunCompleted
	for _, st := range cfg.Pipeline.Stages {
		res, err := r.runStage(ctx, st)
		if err != nil {
			return Outcome{}, err
		}
		if res.Status == StatusError {
			status = RunFailed
			break
		}
		if res.Status == StatusNeedsHuman {
			status = RunNeedsHuman
			break
		}
	}

	return r.finish(status)
}

func (r *run) runStage(ctx context.Context, st pipeline.Stage) (StageResult, error) {
	startedAt := r.ports.Clock.Now()
	r.state.Stages = append(r.state.Stages, StageRecord{ID: st.ID, StartedAt: FormatTime(startedAt)})
	idx := len(r.state.Stages) - 1
	if err := r.ports.Store.SaveState(r.state); err != nil {
		return StageResult{}, err
	}
	if err := r.emit(startedAt, EventStageStarted, stageFields(st.ID)...); err != nil {
		return StageResult{}, err
	}

	res := r.execute(ctx, st)

	finishedAt := r.ports.Clock.Now()
	fin := FormatTime(finishedAt)
	dur := durationMS(startedAt, finishedAt)
	rec := &r.state.Stages[idx]
	rec.FinishedAt = &fin
	rec.DurationMS = &dur
	rec.ExitCode = res.ExitCode
	rec.Attempts = res.Attempts
	result := res.Result
	rec.Result = &result
	r.stages[st.ID] = resultValue(result)
	if err := r.ports.Store.SaveState(r.state); err != nil {
		return StageResult{}, err
	}
	err := r.emit(finishedAt, EventStageFinished, append(stageFields(st.ID),
		Field{"status", res.Status}, Field{"reason", res.Reason}, Field{"duration_ms", dur})...)
	return res, err
}

// execute evaluates the stage's `if`, renders its templated fields and
// runs it (§5.2 steps 1–3).
func (r *run) execute(ctx context.Context, st pipeline.Stage) StageResult {
	if st.If != "" {
		ok, err := expr.EvalBool(st.If, r.context)
		if err != nil {
			return failure(ReasonPredicate, "if: "+err.Error())
		}
		if !ok {
			return StageResult{Result: Result{Status: StatusSkipped}}
		}
	}
	run, err := expr.Render(st.Run, r.context)
	if err != nil {
		return failure(ReasonRender, "run: "+err.Error())
	}
	cwd, err := expr.Render(st.Cwd, r.context)
	if err != nil {
		return failure(ReasonRender, "cwd: "+err.Error())
	}
	env := make(map[string]string, len(st.Env))
	for _, k := range sortedKeys(st.Env) {
		v, err := expr.Render(st.Env[k], r.context)
		if err != nil {
			return failure(ReasonRender, "env."+k+": "+err.Error())
		}
		env[k] = v
	}
	return r.ports.Runner.Run(ctx, Request{
		StageID:   st.ID,
		Iteration: 0,
		Run:       run,
		Cwd:       r.resolveCwd(cwd),
		Env:       layerEnv(r.cfg.Env, env),
		Timeout:   st.Timeout,
		ParseJSON: st.ParseJSON,
		Logs:      r.ports.Store.StageLogs(0, st.ID),
	})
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

// stageFields are the fields every stage event starts with. Iteration and
// hook are null for top-level stages.
func stageFields(id string) []Field {
	return []Field{{"stage_id", id}, {"iteration", nil}, {"hook", nil}}
}

func (r *run) finish(status string) (Outcome, error) {
	finishedAt := r.ports.Clock.Now()
	fin := FormatTime(finishedAt)
	code := exitCodes[status]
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
