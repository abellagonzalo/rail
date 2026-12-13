package engine_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/abellagonzalo/rail/internal/engine"
	"github.com/abellagonzalo/rail/internal/pipeline"
)

// How a sigRunner stage behaves.
const (
	// hang blocks like a process that dies on SIGTERM: the run's
	// cancellation stops it with SIGTERM, a force with SIGKILL.
	hang = "hang"
	// hangTERM blocks like a process that ignores SIGTERM: only a force
	// stops it.
	hangTERM = "hangTERM"
	// finishAfterSignal waits for the run's cancellation, then completes:
	// a stage that finished while the interrupt was being received.
	finishAfterSignal = "finishAfterSignal"
	// failAfterSignal waits for the run's cancellation, then fails on its
	// own (not stopped by rail).
	failAfterSignal = "failAfterSignal"
	// awaitReceived completes once rail has received the interrupt: a
	// stage that is not stopped by it.
	awaitReceived = "awaitReceived"
)

// sigRunner plays stages that receive interrupts. A stage listed in
// signals sends those signals to rail when it starts. Other stages answer
// from results, else complete.
type sigRunner struct {
	mu        sync.Mutex
	behaviour map[string]string
	signals   map[string][]string
	results   map[string]engine.StageResult
	requests  []engine.Request
	sigs      chan string
	received  chan struct{} // one per interrupt_received event
}

func (r *sigRunner) Run(ctx context.Context, req engine.Request) engine.StageResult {
	r.mu.Lock()
	r.requests = append(r.requests, req)
	r.mu.Unlock()
	for _, s := range r.signals[req.StageID] {
		r.sigs <- s
	}
	interrupted := func(stops ...engine.Stop) engine.StageResult {
		reason := engine.ReasonInterrupted
		return engine.StageResult{Result: engine.Result{Status: engine.StatusError, Message: "interrupted", Reason: &reason},
			Stops: stops}
	}
	term := engine.Stop{Step: "sigterm", Cause: "interrupt"}
	kill := engine.Stop{Step: "sigkill", Cause: "interrupt"}
	switch r.behaviour[req.StageID] {
	case hang:
		select {
		case <-ctx.Done():
			return interrupted(term)
		case <-req.Force:
			return interrupted(kill)
		}
	case hangTERM:
		<-req.Force
		if ctx.Err() != nil {
			return interrupted(term, kill)
		}
		return interrupted(kill)
	case finishAfterSignal:
		<-ctx.Done()
		return completed("done")
	case failAfterSignal:
		<-ctx.Done()
		return failed(1, "boom")
	case awaitReceived:
		<-r.received
		return completed(nil)
	}
	if res, ok := r.results[req.StageID]; ok {
		return res
	}
	return completed(nil)
}

func (r *sigRunner) ran(id string) *engine.Request {
	for i := range r.requests {
		if r.requests[i].StageID == id {
			return &r.requests[i]
		}
	}
	return nil
}

func runSignals(t *testing.T, p *pipeline.Pipeline, r *sigRunner) (engine.Outcome, harness) {
	t.Helper()
	r.sigs = make(chan string, 8)
	r.received = make(chan struct{}, 8)
	h := harness{store: &fakeStore{onEvent: func(e engine.Event) {
		if e.Type == engine.EventInterruptReceived {
			r.received <- struct{}{}
		}
	}}}
	clock := &fakeClock{next: start, step: 100 * time.Millisecond}
	cfg := engine.Config{
		Pipeline: p, PipelineFile: "/work/pipeline.yaml", RunID: "20261212T143005Z-a1b2c3",
		PID: 4242, StartedAt: clock.Now(), WorkDir: "/work",
	}
	done := make(chan struct{})
	var out engine.Outcome
	go func() {
		defer close(done)
		out = engine.Run(context.Background(), cfg,
			engine.Ports{Runner: r, Store: h.store, Clock: clock, Interrupts: r.sigs})
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return")
	}
	return out, h
}

func TestFirstInterruptStopsTopLevelStageSkipsOnErrorAndRunsFinally(t *testing.T) {
	p := demo(shellStage("a", "sleep"), shellStage("b", "true"))
	p.OnError = hook("", shellStage("notify", "true"))
	p.Finally = hook("", shellStage("summary", `${{ run.status }}: ${{ run.message }}`))
	r := &sigRunner{behaviour: map[string]string{"a": hang}, signals: map[string][]string{"a": {"SIGINT"}}}
	out, h := runSignals(t, p, r)

	expectOutcome(t, out, engine.RunInterrupted, 130)
	assertEqual(t, "trace", trace(t, h), lines(
		"interrupt SIGINT #1",
		"stop a sigterm/interrupt",
		"a error(interrupted)",
		"hook pipeline/finally",
		"summary [finally] completed",
		"run interrupted 130",
	))
	assertEqual(t, "a", finalResult(t, h, "a"),
		`{"status":"error","message":"interrupted by SIGINT","output":null,"session_id":null,"reason":"interrupted"} exit_code=null`)
	assertEqual(t, "summary", r.ran("summary").Run, "interrupted: interrupted by SIGINT")
	st := finalState(t, h)
	assertEqual(t, "signal", compact(t, st["signal"]), `"SIGINT"`)
	assertEqual(t, "status", compact(t, st["status"]), `"interrupted"`)
	if r.ran("b") != nil || r.ran("notify") != nil {
		t.Error("b or notify ran after the interrupt")
	}

	// interrupt_received comes first, then the stopped stage's events.
	assertEqual(t, "events", eventLines(t, h.store.events[2:5]),
		`{"seq":3,"ts":"2026-12-12T14:30:05.323Z","type":"interrupt_received","signal":"SIGINT","count":1}
{"seq":4,"ts":"2026-12-12T14:30:05.423Z","type":"stage_stop","stage_id":"a","iteration":null,"step":"sigterm","cause":"interrupt"}
{"seq":5,"ts":"2026-12-12T14:30:05.523Z","type":"stage_finished","stage_id":"a","iteration":null,"hook":null,"status":"error","reason":"interrupted","duration_ms":300}
`)
}

func TestInterruptBetweenStagesActsAtTheNextBoundary(t *testing.T) {
	p := demo(shellStage("a", "true"), shellStage("b", "true"))
	r := &sigRunner{behaviour: map[string]string{"a": finishAfterSignal}, signals: map[string][]string{"a": {"SIGTERM"}}}
	out, h := runSignals(t, p, r)

	expectOutcome(t, out, engine.RunInterrupted, 130)
	assertEqual(t, "trace", trace(t, h), lines(
		"interrupt SIGTERM #1",
		"a completed",
		"run interrupted 130",
	))
	assertEqual(t, "signal", compact(t, finalState(t, h)["signal"]), `"SIGTERM"`)
}

func TestSecondInterruptKillsFinallyStageAndSkipsTheRest(t *testing.T) {
	p := demo(shellStage("a", "sleep"))
	p.Finally = hook("", shellStage("remove", "sleep"), shellStage("summary", "true"))
	r := &sigRunner{
		behaviour: map[string]string{"a": hang, "remove": hangTERM},
		signals:   map[string][]string{"a": {"SIGINT"}, "remove": {"SIGINT"}},
	}
	out, h := runSignals(t, p, r)

	expectOutcome(t, out, engine.RunInterrupted, 130)
	assertEqual(t, "trace", trace(t, h), lines(
		"interrupt SIGINT #1",
		"stop a sigterm/interrupt",
		"a error(interrupted)",
		"hook pipeline/finally",
		"interrupt SIGINT #2",
		"stop remove sigkill/interrupt",
		"remove [finally] error(interrupted)",
		"run interrupted 130",
	))
	if r.ran("summary") != nil {
		t.Error("summary ran after the second interrupt")
	}
}

func TestFinallyStageRunsToCompletionAfterFirstInterrupt(t *testing.T) {
	// The finally stage is not cancelled by the first interrupt: a hang
	// stage there would block for ever, so it finishes after a signal.
	p := demo(shellStage("a", "true"))
	p.Finally = hook("", shellStage("cleanup", "true"), shellStage("after", "true"))
	r := &sigRunner{behaviour: map[string]string{"cleanup": awaitReceived},
		signals: map[string][]string{"cleanup": {"SIGHUP"}}}
	out, h := runSignals(t, p, r)
	expectOutcome(t, out, engine.RunInterrupted, 130)
	assertEqual(t, "trace", trace(t, h), lines(
		"a completed",
		"hook pipeline/finally",
		"interrupt SIGHUP #1",
		"cleanup [finally] completed",
		"after [finally] completed",
		"run interrupted 130",
	))
}

func TestFailingFinallyAfterInterruptStillExits130(t *testing.T) {
	p := demo(shellStage("a", "sleep"))
	p.Finally = hook("", shellStage("cleanup", "false"))
	r := &sigRunner{behaviour: map[string]string{"a": hang}, signals: map[string][]string{"a": {"SIGINT"}},
		results: map[string]engine.StageResult{"cleanup": failed(1, "boom")}}
	out, _ := runSignals(t, p, r)
	expectOutcome(t, out, engine.RunInterrupted, 130)
}

func TestInterruptInLoopBody(t *testing.T) {
	l := loopStage("q", 5, shellStage("work", "sleep"), shellStage("next", "true"))
	l.OnError = hook(pipeline.ThenNextIteration, shellStage("comment", "true"))
	l.Finally = hook("", shellStage("remove", `${{ run.status }}`))
	p := demo(l, shellStage("after", "true"))
	p.OnError = hook("", shellStage("notify", "true"))
	p.Finally = hook("", shellStage("summary", "true"))
	r := &sigRunner{behaviour: map[string]string{"work": hang}, signals: map[string][]string{"work": {"SIGINT"}}}
	out, h := runSignals(t, p, r)

	expectOutcome(t, out, engine.RunInterrupted, 130)
	assertEqual(t, "trace", trace(t, h), lines(
		"it 1 started",
		"interrupt SIGINT #1",
		"stop work sigterm/interrupt",
		"[1] work error(interrupted)",
		"hook loop/finally",
		"[1] remove [finally] completed",
		"it 1 interrupted",
		"loop interrupted iterations=1 completed=0",
		"q error(interrupted)",
		"hook pipeline/finally",
		"summary [finally] completed",
		"run interrupted 130",
	))
	assertEqual(t, "run.status in loop finally", r.ran("remove").Run, "interrupted")
	assertEqual(t, "loop", compact(t, topRecord(t, h, "q")["result"]),
		`{"message":"interrupted by SIGINT","output":{"completed_count":0,"exit":"interrupted","iterations":1},"reason":"interrupted","session_id":null,"status":"error"}`)
}

func TestInterruptDuringLoopOnErrorSkipsTheRestAndThen(t *testing.T) {
	l := loopStage("q", 5, shellStage("work", "false"))
	l.OnError = hook(pipeline.ThenNextIteration, shellStage("comment", "sleep"), shellStage("more", "true"))
	l.Finally = hook("", shellStage("remove", "true"))
	r := &sigRunner{behaviour: map[string]string{"comment": hang}, signals: map[string][]string{"comment": {"SIGINT"}},
		results: map[string]engine.StageResult{"work": failed(1, "boom")}}
	out, h := runSignals(t, demo(l), r)

	expectOutcome(t, out, engine.RunInterrupted, 130)
	assertEqual(t, "trace", trace(t, h), lines(
		"it 1 started",
		"[1] work error(exit_code)",
		"hook loop/on_error trigger=work",
		"interrupt SIGINT #1",
		"stop comment sigterm/interrupt",
		"[1] comment [on_error] error(interrupted)",
		"hook loop/finally",
		"[1] remove [finally] completed",
		"it 1 interrupted",
		"loop interrupted iterations=1 completed=0",
		"q error(interrupted)",
		"run interrupted 130",
	))
}

func TestInterruptDuringLoopFinallyStartsNoFurtherIteration(t *testing.T) {
	l := loopStage("q", 5, shellStage("work", "true"))
	l.Finally = hook("", shellStage("remove", "true"))
	r := &sigRunner{behaviour: map[string]string{"remove": awaitReceived},
		signals: map[string][]string{"remove": {"SIGINT"}}}
	out, h := runSignals(t, demo(l), r)

	expectOutcome(t, out, engine.RunInterrupted, 130)
	assertEqual(t, "trace", trace(t, h), lines(
		"it 1 started",
		"[1] work completed",
		"hook loop/finally",
		"interrupt SIGINT #1",
		"[1] remove [finally] completed",
		"it 1 interrupted",
		"loop interrupted iterations=1 completed=1",
		"q error(interrupted)",
		"run interrupted 130",
	))
}

func TestTimeoutStopsAreEmittedBeforeStageFinished(t *testing.T) {
	r := engine.ReasonTimeout
	res := engine.StageResult{Result: engine.Result{Status: engine.StatusError, Message: "timed out after 1s", Reason: &r},
		Stops: []engine.Stop{{Step: "sigterm", Cause: "timeout"}, {Step: "sigkill", Cause: "timeout"}}}
	out, h := runWith(t, demo(shellStage("a", "sleep")), nil, map[string]engine.StageResult{"a": res})
	expectOutcome(t, out, engine.RunFailed, 1)
	assertEqual(t, "trace", trace(t, h), lines(
		"stop a sigterm/timeout",
		"stop a sigkill/timeout",
		"a error(timeout)",
		"run failed 1",
	))
	assertEqual(t, "a", finalResult(t, h, "a"),
		`{"status":"error","message":"timed out after 1s","output":null,"session_id":null,"reason":"timeout"} exit_code=null`)
}

func TestHookSkippedByInterruptIsNotTriggered(t *testing.T) {
	p := demo(shellStage("a", "false"))
	p.OnError = hook("", shellStage("notify", "true"))
	r := &sigRunner{behaviour: map[string]string{"a": failAfterSignal}, signals: map[string][]string{"a": {"SIGINT"}}}
	out, h := runSignals(t, p, r)
	expectOutcome(t, out, engine.RunInterrupted, 130)
	assertEqual(t, "trace", trace(t, h), lines(
		"interrupt SIGINT #1",
		"a error(exit_code)",
		"run interrupted 130",
	))
}

func TestInterruptBeforeRunStartedWritesNothingAndRunsNothing(t *testing.T) {
	p := demo(shellStage("a", "true"))
	p.Finally = hook("", shellStage("summary", "true"))
	r := &sigRunner{}
	store := &fakeStore{}
	sigs := make(chan string, 1)
	sigs <- "SIGINT" // received before Run: before run_started (§5.7)
	clock := &fakeClock{next: start, step: 100 * time.Millisecond}
	cfg := engine.Config{
		Pipeline: p, PipelineFile: "/work/pipeline.yaml", RunID: "20261212T143005Z-a1b2c3",
		PID: 4242, StartedAt: clock.Now(), WorkDir: "/work",
	}
	out := engine.Run(context.Background(), cfg,
		engine.Ports{Runner: r, Store: store, Clock: clock, Interrupts: sigs})

	expectOutcome(t, out, engine.RunInterrupted, 130)
	if !out.NotStarted {
		t.Error("outcome not marked not started")
	}
	if len(store.states) != 0 || len(store.events) != 0 {
		t.Errorf("wrote %d states and %d events, want none", len(store.states), len(store.events))
	}
	if len(r.requests) != 0 {
		t.Errorf("ran %d stages, want none", len(r.requests))
	}
}

func TestRunThatStartsIsNotMarkedNotStarted(t *testing.T) {
	r := &sigRunner{behaviour: map[string]string{"a": hang}, signals: map[string][]string{"a": {"SIGINT"}}}
	out, _ := runSignals(t, demo(shellStage("a", "sleep")), r)
	expectOutcome(t, out, engine.RunInterrupted, 130)
	if out.NotStarted {
		t.Error("an interrupt after run_started marked the outcome not started")
	}
}
