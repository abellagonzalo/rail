package engine_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/abellagonzalo/rail/internal/engine"
	"github.com/abellagonzalo/rail/internal/pipeline"
	"github.com/abellagonzalo/rail/internal/records"
)

// flakyStore is a fakeStore whose writes fail when fails says so. Writes
// are numbered from 1 in the order they are attempted, states and events
// alike; a failed write is not stored.
type flakyStore struct {
	*fakeStore
	n     int
	fails func(n int, e *records.Entry) bool // e is nil for a state write
}

var errDiskFull = errors.New("disk full")

func (s *flakyStore) SaveState(st records.State) error {
	s.n++
	if s.fails(s.n, nil) {
		return errDiskFull
	}
	return s.fakeStore.SaveState(st)
}

func (s *flakyStore) AppendEvent(e records.Entry) error {
	s.n++
	if s.fails(s.n, &e) {
		return errDiskFull
	}
	return s.fakeStore.AppendEvent(e)
}

// failEvent fails the event of type typ for stageID ("" for any).
func failEvent(typ, stageID string) func(int, *records.Entry) bool {
	return func(_ int, e *records.Entry) bool {
		if e == nil || e.Event.Type() != typ {
			return false
		}
		return stageID == "" || stageIDOf(e.Event) == stageID
	}
}

// stageIDOf is the stage_id of a stage event, "" for any other event.
func stageIDOf(e records.Event) string {
	switch e := e.(type) {
	case records.StageStarted:
		return e.StageID
	case records.StageAttempt:
		return e.StageID
	case records.StageStop:
		return e.StageID
	case records.StageFinished:
		return e.StageID
	}
	return ""
}

// fakeProgress records the Progress calls, one line each: "event <seq>
// <type>" or "store_error <file>: <err>". It takes no lock: the engine
// never calls it concurrently, and the race detector would say otherwise.
type fakeProgress struct{ calls []string }

func (p *fakeProgress) Event(e records.Entry) {
	p.calls = append(p.calls, fmt.Sprintf("event %d %s", e.Seq, e.Event.Type()))
}

func (p *fakeProgress) StoreError(file string, err error) {
	p.calls = append(p.calls, fmt.Sprintf("store_error %s: %v", file, err))
}

// storeErrors is the store_error calls.
func (p *fakeProgress) storeErrors() []string {
	var out []string
	for _, c := range p.calls {
		if strings.HasPrefix(c, "store_error ") {
			out = append(out, c)
		}
	}
	return out
}

// runFlaky runs p with a store that fails the writes fails selects.
func runFlaky(t *testing.T, p *pipe, runner *fakeRunner, fails func(int, *records.Entry) bool) (engine.Outcome, harness) {
	t.Helper()
	inner := &fakeStore{}
	h := harness{runner: runner, store: inner, progress: &fakeProgress{}}
	clock := &fakeClock{next: start, step: 100 * time.Millisecond}
	cfg := engine.Config{
		Pipeline: p.build(t, nil), PipelineFile: "/work/pipeline.yaml", RunID: "20261212T143005Z-a1b2c3",
		PID: 4242, StartedAt: clock.Now(), WorkDir: "/work",
	}
	out := engine.Run(t.Context(), cfg, engine.Ports{Runner: runner, RunDirs: dirsOf(&flakyStore{fakeStore: inner, fails: fails}), Clock: clock, Progress: h.progress})
	return out, h
}

func (r *fakeRunner) ran(id string) *engine.Request {
	for i := range r.requests {
		if r.requests[i].StageID == id {
			return &r.requests[i]
		}
	}
	return nil
}

func TestStoreErrorStopsTheWorkSkipsOnErrorAndRunsFinally(t *testing.T) {
	p := demo(shellStage("a", "false"), shellStage("b", "true"))
	p.OnError = hook("", shellStage("notify", "true"))
	p.Finally = hook("", shellStage("summary", `${{ run.status }}: ${{ run.message }}`))
	r := &fakeRunner{results: map[string]engine.StageResult{"a": failed(1, "boom"), "summary": completed(nil)}}
	out, h := runFlaky(t, p, r, failEvent(records.EventStageFinished, "a"))

	expectOutcome(t, out, records.RunFailed, 1)
	assertEqual(t, "trace", trace(t, h), lines(
		"hook pipeline/finally",
		"summary [finally] completed",
		"run failed 1",
	))
	assertEqual(t, "summary", r.ran("summary").Run, "failed: store error: disk full")
	if r.ran("b") != nil || r.ran("notify") != nil {
		t.Error("b or notify ran after the store error")
	}
	st := finalState(t, h)
	assertEqual(t, "final state", compact(t, []any{st["status"], st["exit_code"], st["finished_at"] != nil}),
		`["failed",1,true]`)
	assertEqual(t, "a", finalResult(t, h, "a"),
		`{"status":"error","message":"boom","output":null,"session_id":null,"reason":"exit_code"} exit_code=1`)
}

// failWrites fails the writes numbered from to to, inclusive.
func failWrites(from, to int) func(int, *records.Entry) bool {
	return func(n int, _ *records.Entry) bool { return n >= from && n <= to }
}

func TestRecordsRecoverOnceTheStoreWorksAgain(t *testing.T) {
	p := demo(shellStage("a", "true"), shellStage("b", "true"))
	p.Finally = hook("", shellStage("cleanup", "true"))
	r := &fakeRunner{results: map[string]engine.StageResult{"a": completed(nil), "b": completed(nil), "cleanup": completed(nil)}}
	// Writes: 1 state, 2 run_started, 3 state (a starts), 4 stage_started a,
	// 5 state (a finished), 6 stage_finished a. 5 and 6 fail.
	out, h := runFlaky(t, p, r, failWrites(5, 6))

	expectOutcome(t, out, records.RunFailed, 1)
	if r.ran("b") != nil {
		t.Error("b ran after the store error")
	}
	var seqs []int
	for _, e := range h.store.events {
		seqs = append(seqs, e.Seq)
	}
	assertEqual(t, "seqs", compact(t, seqs), `[1,2,4,5,6,7]`)
	assertEqual(t, "trace", trace(t, h), lines(
		"hook pipeline/finally",
		"cleanup [finally] completed",
		"run failed 1",
	))
	st := finalState(t, h)
	assertEqual(t, "final state", compact(t, []any{st["status"], st["exit_code"], st["finished_at"]}),
		`["failed",1,"2026-12-12T14:30:05.723Z"]`)
	// The lost write of a's result is repaired by the next one.
	assertEqual(t, "a", finalResult(t, h, "a"),
		`{"status":"completed","message":"","output":null,"session_id":null,"reason":null} exit_code=0`)
}

func TestStoreErrorInLoopAbortsTheIterationAndRunsBothFinallys(t *testing.T) {
	l := loopStage("q", 5, shellStage("work", "true"), shellStage("next", "true"))
	l.OnError = hook(pipeline.ThenNextIteration, shellStage("comment", "true"))
	l.Finally = hook("", shellStage("remove", `${{ run.status }}`))
	p := demo(l, shellStage("after", "true"))
	p.OnError = hook("", shellStage("notify", "true"))
	p.Finally = hook("", shellStage("summary", `${{ run.status }}: ${{ run.message }}`))
	r := &fakeRunner{results: map[string]engine.StageResult{"work": failed(1, "boom"),
		"remove": completed(nil), "summary": completed(nil)}}
	out, h := runFlaky(t, p, r, failEvent(records.EventStageFinished, "work"))

	expectOutcome(t, out, records.RunFailed, 1)
	assertEqual(t, "trace", trace(t, h), lines(
		"it 1 started",
		"hook loop/finally",
		"[1] remove [finally] completed",
		"it 1 abort",
		"loop abort iterations=1 completed=0",
		"q error(store_error)",
		"hook pipeline/finally",
		"summary [finally] completed",
		"run failed 1",
	))
	assertEqual(t, "run.status in loop finally", r.ran("remove").Run, "running")
	assertEqual(t, "summary", r.ran("summary").Run, "failed: store error: disk full")
	for _, id := range []string{"next", "comment", "after", "notify"} {
		if r.ran(id) != nil {
			t.Errorf("%s ran after the store error", id)
		}
	}
	q := topRecord(t, h, "q")
	assertEqual(t, "loop", compact(t, q["result"]),
		`{"message":"store error: disk full","output":{"completed_count":0,"exit":"abort","iterations":1},"reason":"store_error","session_id":null,"status":"error"}`)
	work := q["iterations"].([]any)[0].(map[string]any)["stages"].([]any)[0].(map[string]any)
	assertEqual(t, "work keeps its result", compact(t, work["result"]),
		`{"message":"boom","output":null,"reason":"exit_code","session_id":null,"status":"error"}`)
}

// failStateAfter fails the first state write after the event of type typ
// (for stageID, "" for any) is stored.
func failStateAfter(typ, stageID string) func(int, *records.Entry) bool {
	armed, done := false, false
	match := failEvent(typ, stageID)
	return func(n int, e *records.Entry) bool {
		switch {
		case e != nil:
			armed = armed || (!done && match(n, e))
		case armed:
			armed, done = false, true
			return true
		}
		return false
	}
}

func TestStageWhosePreStartWriteFailsDoesNotRunAndHasNoRecord(t *testing.T) {
	p := demo(shellStage("a", "true"), shellStage("b", "true"))
	p.Finally = hook("", shellStage("cleanup", "true"))
	r := &fakeRunner{results: map[string]engine.StageResult{"a": completed(nil), "cleanup": completed(nil)}}
	out, h := runFlaky(t, p, r, failStateAfter(records.EventStageFinished, "a"))

	expectOutcome(t, out, records.RunFailed, 1)
	assertEqual(t, "trace", trace(t, h), lines(
		"a completed",
		"hook pipeline/finally",
		"cleanup [finally] completed",
		"run failed 1",
	))
	if r.ran("b") != nil {
		t.Error("b ran")
	}
	var ids []any
	for _, s := range finalState(t, h)["stages"].([]any) {
		ids = append(ids, s.(map[string]any)["id"])
	}
	assertEqual(t, "records", compact(t, ids), `["a","cleanup"]`)
}

func TestFinallyStageWhoseStartWriteFailsStillRuns(t *testing.T) {
	p := demo(shellStage("a", "true"))
	p.Finally = hook("", shellStage("cleanup", "true"), shellStage("more", "true"))
	r := &fakeRunner{results: map[string]engine.StageResult{"a": completed(nil), "cleanup": completed(nil), "more": completed(nil)}}
	out, h := runFlaky(t, p, r, failStateAfter(records.EventHookTriggered, ""))

	expectOutcome(t, out, records.RunFailed, 1)
	assertEqual(t, "trace", trace(t, h), lines(
		"a completed",
		"hook pipeline/finally",
		"cleanup [finally] completed",
		"more [finally] completed",
		"run failed 1",
	))
	assertEqual(t, "cleanup", finalResult(t, h, "cleanup"),
		`{"status":"completed","message":"","output":null,"session_id":null,"reason":null} exit_code=0`)
}

func TestStoreErrorInFinallyDoesNotStopTheRemainingFinallyStages(t *testing.T) {
	p := demo(shellStage("a", "true"))
	p.Finally = hook("", shellStage("cleanup", "true"), shellStage("more", "true"))
	r := &fakeRunner{results: map[string]engine.StageResult{"a": completed(nil), "cleanup": completed(nil), "more": completed(nil)}}
	out, h := runFlaky(t, p, r, failEvent(records.EventStageFinished, "cleanup"))

	expectOutcome(t, out, records.RunFailed, 1)
	assertEqual(t, "trace", trace(t, h), lines(
		"a completed",
		"hook pipeline/finally",
		"more [finally] completed",
		"run failed 1",
	))
}

func TestFirstStateWriteFailsRunsOnlyFinally(t *testing.T) {
	p := demo(shellStage("a", "true"))
	p.Finally = hook("", shellStage("cleanup", `${{ run.message }}`))
	r := &fakeRunner{results: map[string]engine.StageResult{"cleanup": completed(nil)}}
	out, h := runFlaky(t, p, r, failWrites(1, 1))

	expectOutcome(t, out, records.RunFailed, 1)
	assertEqual(t, "trace", trace(t, h), lines(
		"hook pipeline/finally",
		"cleanup [finally] completed",
		"run failed 1",
	))
	assertEqual(t, "cleanup", r.ran("cleanup").Run, "store error: disk full")
	if r.ran("a") != nil {
		t.Error("a ran")
	}
}

func TestStoreErrorDuringNeedsHumanHaltExits1(t *testing.T) {
	p := demo(shellStage("a", "ask"))
	p.OnNeedsHuman = hook("", shellStage("tell", "true"), shellStage("more", "true"))
	r := &fakeRunner{results: map[string]engine.StageResult{"a": needsHuman("help"), "tell": completed(nil)}}
	out, h := runFlaky(t, p, r, failEvent(records.EventStageFinished, "tell"))

	expectOutcome(t, out, records.RunFailed, 1)
	assertEqual(t, "trace", trace(t, h), lines(
		"a needs-human",
		"hook pipeline/on_needs_human trigger=a",
		"run failed 1",
	))
	if r.ran("more") != nil {
		t.Error("the rest of on_needs_human ran after the store error")
	}
}

func TestStoreErrorThenInterruptExits130(t *testing.T) {
	p := demo(shellStage("a", "sleep"), shellStage("b", "true"))
	p.Finally = hook("", shellStage("summary", `${{ run.status }}: ${{ run.message }}`))
	r := &sigRunner{behaviour: map[string]string{"a": hang}, signals: map[string][]string{"a": {"SIGINT"}}}
	r.sigs = make(chan string, 8)
	inner := &fakeStore{}
	clock := &fakeClock{next: start, step: 100 * time.Millisecond}
	cfg := engine.Config{Pipeline: p.build(t, nil), PipelineFile: "/work/pipeline.yaml", RunID: "20261212T143005Z-a1b2c3",
		PID: 4242, StartedAt: clock.Now(), WorkDir: "/work"}
	// a's stage_started is lost, then a receives SIGINT while it runs.
	store := &flakyStore{fakeStore: inner, fails: failEvent(records.EventStageStarted, "a")}
	out := engine.Run(t.Context(), cfg, engine.Ports{Runner: r, RunDirs: dirsOf(store), Clock: clock, Interrupts: r.sigs})

	expectOutcome(t, out, records.RunInterrupted, 130)
	h := harness{store: inner}
	assertEqual(t, "trace", trace(t, h), lines(
		"interrupt SIGINT #1",
		"stop a sigterm/interrupt",
		"a error(interrupted)",
		"hook pipeline/finally",
		"summary [finally] completed",
		"run interrupted 130",
	))
	assertEqual(t, "summary", r.ran("summary").Run, "interrupted: interrupted by SIGINT")
}

func TestLosingOnlyRunFinishedKeepsTheRecordedOutcome(t *testing.T) {
	r := &fakeRunner{results: map[string]engine.StageResult{"a": completed(nil)}}
	out, h := runFlaky(t, demo(shellStage("a", "true")), r, failEvent(records.EventRunFinished, ""))

	expectOutcome(t, out, records.RunCompleted, 0)
	st := finalState(t, h)
	assertEqual(t, "final state", compact(t, []any{st["status"], st["exit_code"]}), `["completed",0]`)
}

func TestFailedFinalStateWriteFailsTheRun(t *testing.T) {
	r := &fakeRunner{results: map[string]engine.StageResult{"a": completed(nil)}}
	// Writes: 1 state, 2 run_started, 3 state, 4 stage_started, 5 state,
	// 6 stage_finished, 7 the final state.
	out, h := runFlaky(t, demo(shellStage("a", "true")), r, failWrites(7, 7))

	expectOutcome(t, out, records.RunFailed, 1)
	assertEqual(t, "trace", trace(t, h), lines("a completed", "run failed 1"))
}

// assertLostEventsReachProgress checks that Progress heard seq 1..n with
// no gap up to run_finished, n being the last seq the run emitted, and
// more events than the store kept: the lost ones reached it too.
func assertLostEventsReachProgress(t *testing.T, h harness) {
	t.Helper()
	n := 0
	for _, c := range h.progress.calls {
		var seq int
		var typ string
		if _, err := fmt.Sscanf(c, "event %d %s", &seq, &typ); err != nil {
			continue
		}
		n++
		if seq != n {
			t.Fatalf("Progress heard seq %d, want %d; calls:\n%s", seq, n, strings.Join(h.progress.calls, "\n"))
		}
	}
	if n == 0 || n == len(h.store.events) {
		t.Fatalf("Progress heard %d events, the store kept %d: a lost event must still reach Progress", n, len(h.store.events))
	}
	if last := h.progress.calls[len(h.progress.calls)-1]; !strings.HasSuffix(last, " "+records.EventRunFinished) {
		t.Errorf("last Progress call %q, want run_finished", last)
	}
}

func TestProgressHearsTheFirstStoreErrorOnceForAFailedStateWrite(t *testing.T) {
	p := demo(shellStage("a", "true"), shellStage("b", "true"))
	r := &fakeRunner{results: map[string]engine.StageResult{"a": completed(nil), "b": completed(nil)}}
	// Every write fails; the first is the run's first state.json write.
	_, h := runFlaky(t, p, r, failWrites(1, 1<<30))

	assertEqual(t, "store errors", strings.Join(h.progress.storeErrors(), "\n"), "store_error state.json: disk full")
	if len(h.progress.calls) == 0 || h.progress.calls[0] != "store_error state.json: disk full" {
		t.Fatalf("Progress calls:\n%s\nwant the store error first", strings.Join(h.progress.calls, "\n"))
	}
	assertLostEventsReachProgress(t, h)
}

func TestProgressHearsAFailedEventAppendBeforeItsEvent(t *testing.T) {
	p := demo(shellStage("a", "true"), shellStage("b", "true"))
	r := &fakeRunner{results: map[string]engine.StageResult{"a": completed(nil), "b": completed(nil)}}
	// a's stage_finished is lost, and so is every write after it.
	lost := false
	_, h := runFlaky(t, p, r, func(n int, e *records.Entry) bool {
		lost = lost || failEvent(records.EventStageFinished, "a")(n, e)
		return lost
	})

	assertEqual(t, "store errors", strings.Join(h.progress.storeErrors(), "\n"), "store_error events.jsonl: disk full")
	i := slices.Index(h.progress.calls, "store_error events.jsonl: disk full")
	if i < 0 || i+1 == len(h.progress.calls) {
		t.Fatalf("no call after the store error:\n%s", strings.Join(h.progress.calls, "\n"))
	}
	if next := h.progress.calls[i+1]; !strings.HasSuffix(next, " "+records.EventStageFinished) {
		t.Errorf("after the store error Progress heard %q, want a's stage_finished", next)
	}
	assertLostEventsReachProgress(t, h)
}
