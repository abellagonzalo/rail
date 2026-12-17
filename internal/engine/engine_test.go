package engine_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/abellagonzalo/rail/internal/engine"
	"github.com/abellagonzalo/rail/internal/pipeline"
	"github.com/abellagonzalo/rail/internal/records"
)

// --- fakes ---------------------------------------------------------------

type fakeRunner struct {
	results  map[string]engine.StageResult
	queues   map[string][]engine.StageResult // popped in order; the last repeats
	requests []engine.Request
}

func (r *fakeRunner) Run(_ context.Context, req engine.Request) engine.StageResult {
	r.requests = append(r.requests, req)
	if q := r.queues[req.StageID]; len(q) > 0 {
		if len(q) > 1 {
			r.queues[req.StageID] = q[1:]
		}
		return q[0]
	}
	res, ok := r.results[req.StageID]
	if !ok {
		panic("fakeRunner: no result for " + req.StageID)
	}
	return res
}

// fakeStore keeps each saved state as its indented JSON, the form the real
// store writes, so later mutation by the engine cannot alter a snapshot.
type fakeStore struct {
	states  []string
	events  []records.Entry
	onEvent func(records.Entry) // optional
}

func (s *fakeStore) SaveState(st records.State) error {
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	s.states = append(s.states, string(b))
	return nil
}

func (s *fakeStore) AppendEvent(e records.Entry) error {
	s.events = append(s.events, e)
	if s.onEvent != nil {
		s.onEvent(e)
	}
	return nil
}

func (s *fakeStore) StageFiles(iteration int, stageID string) engine.StageFiles { return nopFiles{} }

// fakeRunDirs hands out one run directory whose Store is store, and
// counts what the engine did with it.
type fakeRunDirs struct {
	store     engine.Store
	createErr error
	removeErr error
	onCreate  func() // optional, called inside Create

	created []string // run ids
	removed int
	closed  int
}

// dirsOf wraps store in a fakeRunDirs.
func dirsOf(store engine.Store) *fakeRunDirs { return &fakeRunDirs{store: store} }

func (d *fakeRunDirs) Create(runID string) (engine.RunDir, error) {
	d.created = append(d.created, runID)
	if d.onCreate != nil {
		d.onCreate()
	}
	if d.createErr != nil {
		return nil, d.createErr
	}
	return fakeRunDir{Store: d.store, dirs: d}, nil
}

type fakeRunDir struct {
	engine.Store
	dirs *fakeRunDirs
}

func (r fakeRunDir) Remove() error {
	r.dirs.removed++
	return r.dirs.removeErr
}

func (r fakeRunDir) Close() error {
	r.dirs.closed++
	return nil
}

type nopFiles struct{}

func (nopFiles) WriteLog(attempt int, stream string, data []byte) error { return nil }

func (nopFiles) WriteSchema(data []byte) (string, error) { return "/run/schemas/s.json", nil }

// fakeClock returns start, then advances by step on every read. Interrupts
// read it from their own goroutine.
type fakeClock struct {
	mu   sync.Mutex
	next time.Time
	step time.Duration
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := c.next
	c.next = c.next.Add(c.step)
	return t
}

// --- helpers -------------------------------------------------------------

var start = time.Date(2026, 12, 12, 14, 30, 5, 123_000_000, time.UTC)

func shellStage(id, run string) pipeline.Stage {
	return pipeline.Stage{ID: id, Type: pipeline.TypeDeterministic, Run: run,
		Timeout: pipeline.DefaultTimeout, ParseJSON: pipeline.ParseJSONAuto}
}

func completed(output any) engine.StageResult {
	zero := 0
	return engine.StageResult{Result: records.Result{Status: engine.StatusCompleted, Output: output}, ExitCode: &zero}
}

func failed(code int, msg string) engine.StageResult {
	r := engine.ReasonExitCode
	return engine.StageResult{Result: records.Result{Status: engine.StatusError, Message: msg, Reason: &r}, ExitCode: &code}
}

type harness struct {
	runner *fakeRunner
	store  *fakeStore
}

func run(t *testing.T, stages []pipeline.Stage, results map[string]engine.StageResult) (engine.Outcome, harness) {
	t.Helper()
	h := harness{runner: &fakeRunner{results: results}, store: &fakeStore{}}
	clock := &fakeClock{next: start, step: 100 * time.Millisecond}
	cfg := engine.Config{
		Pipeline:     &pipeline.Pipeline{Version: 1, Name: "demo", Stages: stages},
		PipelineFile: "/work/pipeline.yaml",
		RunID:        "20261212T143005Z-a1b2c3",
		PID:          4242,
		StartedAt:    clock.Now(),
		WorkDir:      "/work",
		Env:          []string{"HOME=/home/u", "SHARED=rail"},
	}
	out := engine.Run(context.Background(), cfg, engine.Ports{Runner: h.runner, RunDirs: dirsOf(h.store), Clock: clock})
	return out, h
}

func eventLines(t *testing.T, events []records.Entry) string {
	t.Helper()
	var sb strings.Builder
	for _, e := range events {
		b, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		sb.Write(b)
		sb.WriteByte('\n')
	}
	return sb.String()
}

func assertEqual(t *testing.T, name, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s mismatch\n--- got ---\n%s\n--- want ---\n%s", name, got, want)
	}
}

// --- tests ---------------------------------------------------------------

func TestSingleStageCompletes(t *testing.T) {
	out, h := run(t, []pipeline.Stage{shellStage("setup", "echo hi")},
		map[string]engine.StageResult{"setup": completed("hi")})

	if out.Status != records.RunCompleted || out.ExitCode != 0 {
		t.Fatalf("outcome = %+v, want completed/0", out)
	}

	assertEqual(t, "events", eventLines(t, h.store.events),
		`{"seq":1,"ts":"2026-12-12T14:30:05.123Z","type":"run_started","run_id":"20261212T143005Z-a1b2c3","schema_version":1,"pipeline":{"name":"demo","file":"/work/pipeline.yaml"},"inputs":{}}
{"seq":2,"ts":"2026-12-12T14:30:05.223Z","type":"stage_started","stage_id":"setup","iteration":null,"hook":null}
{"seq":3,"ts":"2026-12-12T14:30:05.323Z","type":"stage_finished","stage_id":"setup","iteration":null,"hook":null,"status":"completed","reason":null,"duration_ms":100}
{"seq":4,"ts":"2026-12-12T14:30:05.423Z","type":"run_finished","status":"completed","exit_code":0,"duration_ms":300}
`)

	final := h.store.states[len(h.store.states)-1]
	assertEqual(t, "final state", final, `{
  "schema_version": 1,
  "run_id": "20261212T143005Z-a1b2c3",
  "pid": 4242,
  "pipeline": {
    "name": "demo",
    "file": "/work/pipeline.yaml"
  },
  "status": "completed",
  "exit_code": 0,
  "signal": null,
  "started_at": "2026-12-12T14:30:05.123Z",
  "finished_at": "2026-12-12T14:30:05.423Z",
  "inputs": {},
  "trigger": null,
  "stages": [
    {
      "id": "setup",
      "hook": null,
      "started_at": "2026-12-12T14:30:05.223Z",
      "finished_at": "2026-12-12T14:30:05.323Z",
      "duration_ms": 100,
      "exit_code": 0,
      "attempts": null,
      "result": {
        "status": "completed",
        "message": "",
        "output": "hi",
        "session_id": null,
        "reason": null
      },
      "iterations": null
    }
  ]
}`)
}

func TestErrorStopsLaterStagesAndFailsRun(t *testing.T) {
	out, h := run(t,
		[]pipeline.Stage{shellStage("a", "true"), shellStage("b", "exit 3"), shellStage("c", "true")},
		map[string]engine.StageResult{"a": completed(""), "b": failed(3, "exit code 3: boom")})

	if out.Status != records.RunFailed || out.ExitCode != 1 {
		t.Fatalf("outcome = %+v, want failed/1", out)
	}
	var ran []string
	for _, req := range h.runner.requests {
		ran = append(ran, req.StageID)
	}
	assertEqual(t, "stages run", strings.Join(ran, ","), "a,b")

	var types []string
	for _, e := range h.store.events {
		types = append(types, e.Event.Type())
	}
	assertEqual(t, "event types", strings.Join(types, ","),
		"run_started,stage_started,stage_finished,stage_started,stage_finished,run_finished")

	b, _ := json.Marshal(h.store.events[4])
	assertEqual(t, "b finished", string(b),
		`{"seq":5,"ts":"2026-12-12T14:30:05.523Z","type":"stage_finished","stage_id":"b","iteration":null,"hook":null,"status":"error","reason":"exit_code","duration_ms":100}`)
	last, _ := json.Marshal(h.store.events[5])
	assertEqual(t, "run finished", string(last),
		`{"seq":6,"ts":"2026-12-12T14:30:05.623Z","type":"run_finished","status":"failed","exit_code":1,"duration_ms":500}`)

	final := h.store.states[len(h.store.states)-1]
	for _, want := range []string{
		`"status": "failed",
  "exit_code": 1,`,
		`"exit_code": 3,`,
		`"message": "exit code 3: boom",`,
		`"reason": "exit_code"`,
	} {
		if !strings.Contains(final, want) {
			t.Errorf("final state lacks %q:\n%s", want, final)
		}
	}
	if strings.Contains(final, `"id": "c"`) {
		t.Errorf("stage c was never reached but has a record:\n%s", final)
	}
}

func TestStateIsSavedWhileStageRuns(t *testing.T) {
	_, h := run(t, []pipeline.Stage{shellStage("a", "true")},
		map[string]engine.StageResult{"a": completed(nil)})

	// The state saved before the runner is called shows the stage running.
	var running string
	for _, s := range h.store.states {
		if strings.Contains(s, `"id": "a"`) {
			running = s
			break
		}
	}
	for _, want := range []string{`"status": "running"`, `"finished_at": null,
      "duration_ms": null`, `"result": null`} {
		if !strings.Contains(running, want) {
			t.Errorf("running state lacks %q:\n%s", want, running)
		}
	}
}

func TestRequestCarriesResolvedCwdAndLayeredEnv(t *testing.T) {
	abs := shellStage("abs", "true")
	abs.Cwd = "/elsewhere/x"
	rel := shellStage("rel", "true")
	rel.Cwd = "sub/dir"
	rel.Env = map[string]string{"SHARED": "stage", "ONLY": "1"}
	rel.Timeout = 30 * time.Second
	rel.ParseJSON = pipeline.ParseJSONNever
	def := shellStage("def", "echo ok")

	_, h := run(t, []pipeline.Stage{abs, rel, def},
		map[string]engine.StageResult{"abs": completed(nil), "rel": completed(nil), "def": completed(nil)})

	got := h.runner.requests
	assertEqual(t, "abs cwd", got[0].Cwd, "/elsewhere/x")
	assertEqual(t, "rel cwd", got[1].Cwd, "/work/sub/dir")
	assertEqual(t, "default cwd", got[2].Cwd, "/work")
	assertEqual(t, "rel env", strings.Join(got[1].Env, " "), "HOME=/home/u ONLY=1 SHARED=stage")
	assertEqual(t, "default env", strings.Join(got[2].Env, " "), "HOME=/home/u SHARED=rail")
	if got[1].Timeout != 30*time.Second || got[1].ParseJSON != "never" || got[1].Iteration != 0 {
		t.Errorf("rel request = %+v", got[1])
	}
	assertEqual(t, "run", got[2].Run, "echo ok")
	if got[2].Files == nil {
		t.Error("request has no Files sink")
	}
}
