// Package engine runs a pipeline (spec §4–5). It talks to the outside world
// only through its ports: StageRunner, Store and Clock.
package engine

import (
	"context"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/abellagonzalo/rail/internal/pipeline"
)

// Config describes one run.
type Config struct {
	Pipeline     *pipeline.Pipeline
	PipelineFile string // absolute path
	RunID        string
	PID          int
	StartedAt    time.Time // the clock's first read, which also made the run id
	WorkDir      string    // the directory rail was started from
	Env          []string  // rail's own environment, as KEY=VALUE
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
	cfg   Config
	ports Ports
	state State
	seq   int
}

// Run executes the pipeline's top-level stages in order.
func Run(ctx context.Context, cfg Config, ports Ports) (Outcome, error) {
	r := &run{cfg: cfg, ports: ports}
	r.state = State{
		SchemaVersion: SchemaVersion,
		RunID:         cfg.RunID,
		PID:           cfg.PID,
		Pipeline:      PipelineRef{Name: cfg.Pipeline.Name, File: cfg.PipelineFile},
		Status:        RunRunning,
		StartedAt:     FormatTime(cfg.StartedAt),
		Inputs:        map[string]any{},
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

	res := r.ports.Runner.Run(ctx, Request{
		StageID:   st.ID,
		Iteration: 0,
		Run:       st.Run,
		Cwd:       r.resolveCwd(st.Cwd),
		Env:       layerEnv(r.cfg.Env, st.Env),
		Timeout:   st.Timeout,
		ParseJSON: st.ParseJSON,
		Logs:      r.ports.Store.StageLogs(0, st.ID),
	})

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
	if err := r.ports.Store.SaveState(r.state); err != nil {
		return StageResult{}, err
	}
	err := r.emit(finishedAt, EventStageFinished, append(stageFields(st.ID),
		Field{"status", res.Status}, Field{"reason", res.Reason}, Field{"duration_ms", dur})...)
	return res, err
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
	keys := make([]string, 0, len(overlay))
	for k := range overlay {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		out = append(out, k+"="+overlay[k])
	}
	return out
}
