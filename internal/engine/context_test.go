package engine_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/abellagonzalo/rail/internal/engine"
	"github.com/abellagonzalo/rail/internal/pipeline"
	"github.com/abellagonzalo/rail/internal/records"
)

func runWith(t *testing.T, p *pipeline.Pipeline, inputs map[string]any, results map[string]engine.StageResult) (engine.Outcome, harness) {
	t.Helper()
	return runFake(t, p, inputs, &fakeRunner{results: results})
}

func runFake(t *testing.T, p *pipeline.Pipeline, inputs map[string]any, runner *fakeRunner) (engine.Outcome, harness) {
	t.Helper()
	h := harness{runner: runner, store: &fakeStore{}}
	clock := &fakeClock{next: start, step: 100 * time.Millisecond}
	cfg := engine.Config{
		Pipeline:     p,
		PipelineFile: "/work/pipeline.yaml",
		RunID:        "20261212T143005Z-a1b2c3",
		PID:          4242,
		StartedAt:    clock.Now(),
		WorkDir:      "/work",
		Env:          []string{"HOME=/home/u", "SHARED=rail"},
		Inputs:       inputs,
	}
	out := engine.Run(context.Background(), cfg, engine.Ports{Runner: h.runner, RunDirs: dirsOf(h.store), Clock: clock})
	return out, h
}

func demo(stages ...pipeline.Stage) *pipeline.Pipeline {
	return &pipeline.Pipeline{Version: 1, Name: "demo", Stages: stages}
}

func withIf(s pipeline.Stage, cond string) pipeline.Stage {
	s.If = cond
	return s
}

// finalResult is a stage's result and exit code in the last saved state.
func finalResult(t *testing.T, h harness, id string) string {
	t.Helper()
	var st records.State
	if err := json.Unmarshal([]byte(h.store.states[len(h.store.states)-1]), &st); err != nil {
		t.Fatal(err)
	}
	for _, rec := range st.Stages {
		if rec.ID == id {
			b, _ := json.Marshal(rec.Result)
			ec, _ := json.Marshal(rec.ExitCode)
			return string(b) + " exit_code=" + string(ec)
		}
	}
	return "<no record>"
}

func TestFalsePredicateSkipsStage(t *testing.T) {
	out, h := runWith(t, demo(
		shellStage("a", "true"),
		withIf(shellStage("b", "never runs"), `stages.a.output.found`),
		withIf(shellStage("c", "true"), `"b" in stages && stages.b.status == "skipped"`),
	), nil, map[string]engine.StageResult{"a": completed(map[string]any{"found": false}), "c": completed(nil)})

	if out.ExitCode != 0 {
		t.Fatalf("outcome = %+v", out)
	}
	var ran []string
	for _, req := range h.runner.requests {
		ran = append(ran, req.StageID)
	}
	assertEqual(t, "stages run", strings.Join(ran, ","), "a,c")
	assertEqual(t, "b result", finalResult(t, h, "b"),
		`{"status":"skipped","message":"","output":null,"session_id":null,"reason":null} exit_code=null`)
	b, _ := json.Marshal(h.store.events[4])
	assertEqual(t, "b finished", string(b),
		`{"seq":5,"ts":"2026-12-12T14:30:05.523Z","type":"stage_finished","stage_id":"b","iteration":null,"hook":null,"status":"skipped","reason":null,"duration_ms":100}`)
}

func TestPredicateErrorFailsStage(t *testing.T) {
	for _, cond := range []string{`stages.nope.status == "x"`, `inputs.repo`} {
		out, h := runWith(t, demo(withIf(shellStage("a", "true"), cond), shellStage("b", "true")),
			map[string]any{"repo": "org/app"}, nil)
		if out.Status != records.RunFailed || out.ExitCode != 1 {
			t.Fatalf("%s: outcome = %+v", cond, out)
		}
		if len(h.runner.requests) != 0 {
			t.Errorf("%s: runner was called", cond)
		}
		got := finalResult(t, h, "a")
		if !strings.Contains(got, `"reason":"predicate"`) || !strings.Contains(got, `"output":null`) ||
			!strings.HasPrefix(got, `{"status":"error","message":"if: `) {
			t.Errorf("%s: result = %s", cond, got)
		}
	}
}

func TestTemplatesAreRenderedBeforeTheRunnerSeesThem(t *testing.T) {
	s := shellStage("b", `echo "${{ inputs.repo }}" ${{ stages.a.output.n }} $${{ x }}`)
	s.Cwd = "wt/${{ stages.a.output.n }}"
	s.Env = map[string]string{"REPO": "${{ inputs.repo }}", "HOME_SEEN": "${{ env.HOME }}", "ST": "${{ run.status }}"}
	_, h := runWith(t, demo(shellStage("a", "true"), s),
		map[string]any{"repo": "org/app"},
		map[string]engine.StageResult{"a": completed(map[string]any{"n": float64(11)}), "b": completed(nil)})

	req := h.runner.requests[1]
	assertEqual(t, "run", req.Run, `echo "org/app" 11 ${{ x }}`)
	assertEqual(t, "cwd", req.Cwd, "/work/wt/11")
	assertEqual(t, "env", strings.Join(req.Env, " "),
		"HOME=/home/u SHARED=rail HOME_SEEN=/home/u REPO=org/app ST=running")
}

func TestRenderErrorFailsStage(t *testing.T) {
	cwd := shellStage("a", "true")
	cwd.Cwd = "${{ stages.x.output }}"
	env := shellStage("a", "true")
	env.Env = map[string]string{"K": "${{ inputs.repo"}
	for name, s := range map[string]pipeline.Stage{
		"run": shellStage("a", `echo ${{ inputs.none }}`),
		"cwd": cwd,
		"env": env,
	} {
		out, h := runWith(t, demo(s), map[string]any{"none": nil, "repo": "r"}, nil)
		if out.ExitCode != 1 || len(h.runner.requests) != 0 {
			t.Errorf("%s: outcome %+v, runner calls %d", name, out, len(h.runner.requests))
		}
		got := finalResult(t, h, "a")
		if !strings.Contains(got, `"reason":"render"`) || !strings.HasPrefix(got, `{"status":"error","message":"`+name) ||
			!strings.HasSuffix(got, "exit_code=null") {
			t.Errorf("%s: result = %s", name, got)
		}
	}
}

func TestInputsAreRecordedAndReadable(t *testing.T) {
	_, h := runWith(t, demo(withIf(shellStage("a", "true"), `inputs.n == 3 && inputs.opt == nil`)),
		map[string]any{"n": float64(3), "opt": nil},
		map[string]engine.StageResult{"a": completed(nil)})
	if len(h.runner.requests) != 1 {
		t.Fatalf("stage a did not run: %s", finalResult(t, h, "a"))
	}
	first, _ := json.Marshal(h.store.events[0])
	if !strings.HasSuffix(string(first), `"inputs":{"n":3,"opt":null}}`) {
		t.Errorf("run_started = %s", first)
	}
	if !strings.Contains(h.store.states[0], `"inputs": {
    "n": 3,
    "opt": null
  },`) {
		t.Errorf("state = %s", h.store.states[0])
	}
}

func TestStageResultsAreVisibleToLaterStages(t *testing.T) {
	_, h := runWith(t, demo(
		shellStage("a", "true"),
		withIf(shellStage("b", "true"), `stages.a.status == "completed" && stages.a.reason == nil && stages.a.session_id == nil && stages.a.message == "hi"`),
	), nil, map[string]engine.StageResult{
		"a": {Result: records.Result{Status: engine.StatusCompleted, Message: "hi"}},
		"b": completed(nil),
	})
	if len(h.runner.requests) != 2 {
		t.Errorf("b did not run: %s", finalResult(t, h, "b"))
	}
}
