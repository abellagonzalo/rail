package engine_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/abellagonzalo/rail/internal/engine"
	"github.com/abellagonzalo/rail/internal/pipeline"
	"github.com/abellagonzalo/rail/internal/records"
)

// --- builders ------------------------------------------------------------

func control(id, action, msg string) pipeline.Stage {
	return pipeline.Stage{ID: id, Type: pipeline.TypeControl, Action: action, Message: msg}
}

func loopStage(id string, max int, body ...pipeline.Stage) pipeline.Stage {
	return pipeline.Stage{ID: id, Type: pipeline.TypeLoop, MaxIterations: max, Stages: body}
}

func hook(then string, stages ...pipeline.Stage) *pipeline.Hook {
	if then == "" {
		then = pipeline.ThenAbort
	}
	return &pipeline.Hook{Then: then, Stages: stages}
}

func needsHuman(msg string) engine.StageResult {
	zero := 0
	return engine.StageResult{Result: records.Result{Status: engine.StatusNeedsHuman, Message: msg, Output: map[string]any{}}, ExitCode: &zero}
}

func reported(msg string) engine.StageResult {
	zero := 0
	r := engine.ReasonReported
	return engine.StageResult{Result: records.Result{Status: engine.StatusError, Message: msg, Output: map[string]any{}, Reason: &r}, ExitCode: &zero}
}

// trace is the run's events, one short line each:
//
//	[it] id [hook] status(reason)     stage_finished
//	it N started / it N <exit>        iteration events
//	hook <level>/<hook> trigger=<id>  hook_triggered
//	loop <exit> iterations=N completed=N
//	stop id step/cause                stage_stop
//	interrupt SIG #N                  interrupt_received
//	run <status> <exit code>
func trace(t *testing.T, h harness) string {
	t.Helper()
	var lines []string
	for _, e := range h.store.events {
		get := func(k string) any { v, _ := e.Get(k); return v }
		switch e.Type {
		case records.EventStageFinished:
			line := ""
			if it := get("iteration"); it != nil {
				line = fmt.Sprintf("[%v] ", it)
			}
			line += fmt.Sprint(get("stage_id"))
			if hk := get("hook"); hk != nil {
				line += fmt.Sprintf(" [%v]", hk)
			}
			line += " " + fmt.Sprint(get("status"))
			if r, ok := get("reason").(*string); ok && r != nil {
				line += "(" + *r + ")"
			}
			lines = append(lines, line)
		case records.EventIterationStarted:
			lines = append(lines, fmt.Sprintf("it %v started", get("iteration")))
		case records.EventIterationFinished:
			lines = append(lines, fmt.Sprintf("it %v %v", get("iteration"), get("exit")))
		case records.EventHookTriggered:
			line := fmt.Sprintf("hook %v/%v", get("level"), get("hook"))
			if id, ok := get("trigger_stage_id").(string); ok {
				line += " trigger=" + id
			}
			lines = append(lines, line)
		case records.EventLoopFinished:
			lines = append(lines, fmt.Sprintf("loop %v iterations=%v completed=%v",
				get("exit"), get("iterations"), get("completed_count")))
		case records.EventStageStop:
			lines = append(lines, fmt.Sprintf("stop %v %v/%v", get("stage_id"), get("step"), get("cause")))
		case records.EventInterruptReceived:
			lines = append(lines, fmt.Sprintf("interrupt %v #%v", get("signal"), get("count")))
		case records.EventRunFinished:
			lines = append(lines, fmt.Sprintf("run %v %v", get("status"), get("exit_code")))
		}
	}
	return strings.Join(lines, "\n")
}

// finalState is the last saved state, decoded.
func finalState(t *testing.T, h harness) map[string]any {
	t.Helper()
	var st map[string]any
	if err := json.Unmarshal([]byte(h.store.states[len(h.store.states)-1]), &st); err != nil {
		t.Fatal(err)
	}
	return st
}

func compact(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// topRecord is a top-level stage record of the final state.
func topRecord(t *testing.T, h harness, id string) map[string]any {
	t.Helper()
	for _, s := range finalState(t, h)["stages"].([]any) {
		if rec := s.(map[string]any); rec["id"] == id {
			return rec
		}
	}
	t.Fatalf("no record for %s", id)
	return nil
}

func expectOutcome(t *testing.T, out engine.Outcome, status string, code int) {
	t.Helper()
	if out.Status != status || out.ExitCode != code {
		t.Errorf("outcome = %+v, want %s/%d", out, status, code)
	}
}

func lines(s ...string) string { return strings.Join(s, "\n") }

// runSeq runs p with a runner that answers each stage from its queue; the
// last result of a queue repeats.
func runSeq(t *testing.T, p *pipeline.Pipeline, queues map[string][]engine.StageResult) (engine.Outcome, harness) {
	t.Helper()
	return runFake(t, p, nil, &fakeRunner{queues: queues})
}

// --- control at the top level -----------------------------------------

func TestTopLevelAbortSkipsOnErrorAndRunsFinally(t *testing.T) {
	p := demo(shellStage("a", "true"), control("stop", "abort", "no ${{ inputs.what }}"), shellStage("never", "true"))
	p.OnError = hook("", shellStage("notify", "true"))
	p.Finally = hook("", withIf(shellStage("summary", "true"), `run.status == "failed" && run.message == "no luck"`))
	out, h := runWith(t, p, map[string]any{"what": "luck"},
		map[string]engine.StageResult{"a": completed(nil), "summary": completed(nil)})

	expectOutcome(t, out, records.RunFailed, 1)
	assertEqual(t, "trace", trace(t, h), lines(
		"a completed",
		"stop completed",
		"hook pipeline/finally",
		"summary [finally] completed",
		"run failed 1",
	))
	assertEqual(t, "stop result", compact(t, topRecord(t, h, "stop")["result"]),
		`{"message":"no luck","output":null,"reason":null,"session_id":null,"status":"completed"}`)
	if tr := finalState(t, h)["trigger"]; tr != nil {
		t.Errorf("abort set a trigger: %v", tr)
	}
}

func TestControlNotFiredIsSkipped(t *testing.T) {
	p := demo(withIf(control("stop", "abort", ""), "false"), shellStage("b", "true"))
	out, h := runWith(t, p, nil, map[string]engine.StageResult{"b": completed(nil)})
	expectOutcome(t, out, records.RunCompleted, 0)
	assertEqual(t, "trace", trace(t, h), lines("stop skipped", "b completed", "run completed 0"))
}

func TestControlMessageRenderErrorIsAnError(t *testing.T) {
	p := demo(control("stop", "abort", "${{ stages.nope.message }}"))
	p.OnError = hook("", shellStage("notify", "true"))
	out, h := runWith(t, p, nil, map[string]engine.StageResult{"notify": completed(nil)})
	expectOutcome(t, out, records.RunFailed, 1)
	assertEqual(t, "trace", trace(t, h), lines(
		"stop error(render)",
		"hook pipeline/on_error trigger=stop",
		"notify [on_error] completed",
		"run failed 1",
	))
}

// --- pipeline hooks -------------------------------------------------------

func TestTopLevelErrorRunsOnErrorWithTriggerThenFinally(t *testing.T) {
	notify := shellStage("notify", `notify "${{ trigger.stage_id }} ${{ trigger.reason }} ${{ trigger.message }}"`)
	p := demo(shellStage("a", "exit 2"), shellStage("b", "true"))
	p.OnError = hook("", notify)
	p.OnNeedsHuman = hook("", shellStage("ask", "true"))
	p.Finally = hook("", shellStage("summary", `echo "${{ run.status }}: ${{ run.message }}"`))
	out, h := runWith(t, p, nil, map[string]engine.StageResult{
		"a": failed(2, "exit code 2: boom"), "notify": completed(nil), "summary": completed(nil)})

	expectOutcome(t, out, records.RunFailed, 1)
	assertEqual(t, "trace", trace(t, h), lines(
		"a error(exit_code)",
		"hook pipeline/on_error trigger=a",
		"notify [on_error] completed",
		"hook pipeline/finally",
		"summary [finally] completed",
		"run failed 1",
	))
	assertEqual(t, "notify run", h.runner.requests[1].Run, `notify "a exit_code exit code 2: boom"`)
	assertEqual(t, "summary run", h.runner.requests[2].Run, `echo "failed: exit code 2: boom"`)
	assertEqual(t, "state trigger", compact(t, finalState(t, h)["trigger"]),
		`{"message":"exit code 2: boom","output":null,"reason":"exit_code","session_id":null,"stage_id":"a","status":"error"}`)
	assertEqual(t, "notify hook", compact(t, topRecord(t, h, "notify")["hook"]), `"on_error"`)
}

func TestTopLevelNeedsHumanExits3(t *testing.T) {
	p := demo(shellStage("a", "true"))
	p.OnNeedsHuman = hook("", shellStage("ask", `ask "${{ trigger.message }}"`))
	p.Finally = hook("", shellStage("summary", `echo "${{ run.status }}: ${{ run.message }}"`))
	out, h := runWith(t, p, nil, map[string]engine.StageResult{
		"a": needsHuman("which?"), "ask": completed(nil), "summary": completed(nil)})

	expectOutcome(t, out, records.RunNeedsHuman, 3)
	assertEqual(t, "trace", trace(t, h), lines(
		"a needs-human",
		"hook pipeline/on_needs_human trigger=a",
		"ask [on_needs_human] completed",
		"hook pipeline/finally",
		"summary [finally] completed",
		"run needs-human 3",
	))
	assertEqual(t, "summary run", h.runner.requests[2].Run, `echo "needs-human: which?"`)
}

func TestPipelineHookFailureBeatsNeedsHuman(t *testing.T) {
	p := demo(shellStage("a", "true"))
	p.OnNeedsHuman = hook("", shellStage("ask", "false"), shellStage("ask2", "true"))
	p.Finally = hook("", shellStage("f1", "false"), shellStage("f2", "true"))
	out, h := runWith(t, p, nil, map[string]engine.StageResult{
		"a": needsHuman("which?"), "ask": failed(1, "exit code 1: no"),
		"f1": failed(1, "exit code 1: f"), "f2": completed(nil)})

	expectOutcome(t, out, records.RunFailed, 1)
	assertEqual(t, "trace", trace(t, h), lines(
		"a needs-human",
		"hook pipeline/on_needs_human trigger=a",
		"ask [on_needs_human] error(exit_code)",
		"hook pipeline/finally",
		"f1 [finally] error(exit_code)",
		"f2 [finally] completed",
		"run failed 1",
	))
}

func TestFinallyFailureFailsCompletedRun(t *testing.T) {
	p := demo(shellStage("a", "true"))
	p.Finally = hook("", withIf(shellStage("f", "false"), `run.status == "completed" && run.message == ""`))
	p.OnError = hook("", shellStage("notify", "true"))
	out, h := runWith(t, p, nil, map[string]engine.StageResult{"a": completed(nil), "f": failed(1, "x")})
	expectOutcome(t, out, records.RunFailed, 1)
	assertEqual(t, "trace", trace(t, h), lines(
		"a completed",
		"hook pipeline/finally",
		"f [finally] error(exit_code)",
		"run failed 1",
	))
}

func TestHooksWithNoStagesEmitNothing(t *testing.T) {
	p := demo(shellStage("a", "true"))
	p.OnError = hook("")
	p.Finally = &pipeline.Hook{}
	out, h := runWith(t, p, nil, map[string]engine.StageResult{"a": failed(1, "x")})
	expectOutcome(t, out, records.RunFailed, 1)
	assertEqual(t, "trace", trace(t, h), lines("a error(exit_code)", "run failed 1"))
}

func TestTriggerIsNotAvailableInFinally(t *testing.T) {
	p := demo(shellStage("a", "true"))
	p.Finally = hook("", shellStage("f", "${{ trigger.stage_id }}"))
	_, h := runWith(t, p, nil, map[string]engine.StageResult{"a": failed(1, "x")})
	assertEqual(t, "trace", trace(t, h), lines("a error(exit_code)", "hook pipeline/finally", "f [finally] error(render)", "run failed 1"))
}

// --- the loop --------------------------------------------------------------

func TestLoopBreakAndPresence(t *testing.T) {
	pick := shellStage("pick", "pick")
	stop := withIf(control("stop", "break", "empty after ${{ loop.completed_count }}"), "!stages.pick.output.found")
	work := shellStage("work", `work ${{ loop.id }} ${{ loop.iteration }} ${{ stages.pick.output.n }}`)
	fin := withIf(shellStage("fin", "fin"), `"work" in stages`)
	l := loopStage("q", 5, pick, stop, work)
	l.Finally = hook("", fin)
	after := shellStage("after", `echo ${{ stages.q.output.exit }} ${{ "pick" in stages }} ${{ stages.q.message }}`)
	p := demo(l, after)

	out, h := runSeq(t, p, map[string][]engine.StageResult{
		"pick": {completed(map[string]any{"found": true, "n": 11.0}), completed(map[string]any{"found": true, "n": 12.0}), completed(map[string]any{"found": false})},
		"work": {completed(nil)}, "fin": {completed(nil)}, "after": {completed(nil)},
	})
	expectOutcome(t, out, records.RunCompleted, 0)
	assertEqual(t, "trace", trace(t, h), lines(
		"it 1 started",
		"[1] pick completed",
		"[1] stop skipped",
		"[1] work completed",
		"hook loop/finally",
		"[1] fin [finally] completed",
		"it 1 end",
		"it 2 started",
		"[2] pick completed",
		"[2] stop skipped",
		"[2] work completed",
		"hook loop/finally",
		"[2] fin [finally] completed",
		"it 2 end",
		"it 3 started",
		"[3] pick completed",
		"[3] stop completed",
		"hook loop/finally",
		"[3] fin [finally] skipped",
		"it 3 break",
		"loop break iterations=3 completed=2",
		"q completed",
		"after completed",
		"run completed 0",
	))
	var runs []string
	for _, r := range h.runner.requests {
		runs = append(runs, fmt.Sprintf("%d:%s", r.Iteration, r.Run))
	}
	assertEqual(t, "runs", strings.Join(runs, "\n"), lines(
		"1:pick", "1:work q 1 11", "1:fin",
		"2:pick", "2:work q 2 12", "2:fin",
		"3:pick",
		"0:echo break false empty after 2",
	))
	q := topRecord(t, h, "q")
	assertEqual(t, "loop result", compact(t, q["result"]),
		`{"message":"empty after 2","output":{"completed_count":2,"exit":"break","iterations":3},"reason":null,"session_id":null,"status":"completed"}`)
	its := q["iterations"].([]any)
	if len(its) != 3 {
		t.Fatalf("iterations = %v", its)
	}
	it3 := its[2].(map[string]any)
	var ids []string
	for _, s := range it3["stages"].([]any) {
		rec := s.(map[string]any)
		ids = append(ids, fmt.Sprintf("%v/%v", rec["id"], rec["hook"]))
	}
	assertEqual(t, "it3 stages", strings.Join(ids, " "), "pick/<nil> stop/<nil> fin/finally")
	assertEqual(t, "it3", fmt.Sprint(it3["iteration"], " ", it3["exit"], " ", it3["trigger"], " ", it3["finished_at"] != nil), "3 break <nil> true")
}

func TestLoopReachesMaxIterationsCleanly(t *testing.T) {
	l := loopStage("q", 2, shellStage("a", "true"))
	cap := withIf(control("cap", "abort", "not drained"), `stages.q.output.exit == "max_iterations"`)
	p := demo(l, cap)
	p.OnError = hook("", shellStage("notify", "true"))
	p.Finally = hook("", withIf(shellStage("summary", "true"), `run.status == "failed" && run.message == "not drained"`))
	out, h := runSeq(t, p, map[string][]engine.StageResult{"a": {completed(nil)}, "summary": {completed(nil)}})
	expectOutcome(t, out, records.RunFailed, 1)
	assertEqual(t, "trace", trace(t, h), lines(
		"it 1 started", "[1] a completed", "it 1 end",
		"it 2 started", "[2] a completed", "it 2 end",
		"loop max_iterations iterations=2 completed=2",
		"q completed",
		"cap completed",
		"hook pipeline/finally",
		"summary [finally] completed",
		"run failed 1",
	))
}

func TestLoopNextIterationThenCap(t *testing.T) {
	l := loopStage("q", 2, control("skip", "next_iteration", ""), shellStage("never", "x"))
	out, h := runSeq(t, demo(l), nil)
	expectOutcome(t, out, records.RunCompleted, 0)
	assertEqual(t, "trace", trace(t, h), lines(
		"it 1 started", "[1] skip completed", "it 1 next_iteration",
		"it 2 started", "[2] skip completed", "it 2 next_iteration",
		"loop max_iterations iterations=2 completed=0",
		"q completed",
		"run completed 0",
	))
}

func TestAbortInsideLoopSkipsEveryOnError(t *testing.T) {
	l := loopStage("q", 3, shellStage("a", "true"), control("stop", "abort", "enough"))
	l.OnError = hook("next_iteration", shellStage("loop_err", "true"))
	l.Finally = hook("", shellStage("fin", "true"))
	p := demo(l, shellStage("after", "true"))
	p.OnError = hook("", shellStage("notify", "true"))
	p.Finally = hook("", withIf(shellStage("summary", "true"), `run.status == "failed" && run.message == "enough"`))
	out, h := runSeq(t, p, map[string][]engine.StageResult{"a": {completed(nil)}, "fin": {completed(nil)}, "summary": {completed(nil)}})
	expectOutcome(t, out, records.RunFailed, 1)
	assertEqual(t, "trace", trace(t, h), lines(
		"it 1 started", "[1] a completed", "[1] stop completed",
		"hook loop/finally", "[1] fin [finally] completed",
		"it 1 abort",
		"loop abort iterations=1 completed=0",
		"q error(abort)",
		"hook pipeline/finally", "summary [finally] completed",
		"run failed 1",
	))
	assertEqual(t, "loop result", compact(t, topRecord(t, h, "q")["result"]),
		`{"message":"enough","output":{"completed_count":0,"exit":"abort","iterations":1},"reason":"abort","session_id":null,"status":"error"}`)
}

func TestLoopOnErrorThenNextIteration(t *testing.T) {
	l := loopStage("q", 2, shellStage("a", "true"), shellStage("b", "true"))
	l.OnError = hook("next_iteration", shellStage("comment", `comment ${{ trigger.stage_id }} ${{ trigger.reason }} ${{ stages.a.status }}`))
	l.Finally = hook("", withIf(shellStage("fin", "true"), `"b" in stages`))
	out, h := runSeq(t, demo(l), map[string][]engine.StageResult{
		"a": {failed(1, "boom"), completed(nil)}, "b": {completed(nil)},
		"comment": {completed(nil)}, "fin": {completed(nil)}})
	expectOutcome(t, out, records.RunCompleted, 0)
	assertEqual(t, "trace", trace(t, h), lines(
		"it 1 started", "[1] a error(exit_code)",
		"hook loop/on_error trigger=a", "[1] comment [on_error] completed",
		"hook loop/finally", "[1] fin [finally] skipped",
		"it 1 next_iteration",
		"it 2 started", "[2] a completed", "[2] b completed",
		"hook loop/finally", "[2] fin [finally] completed",
		"it 2 end",
		"loop max_iterations iterations=2 completed=1",
		"q completed",
		"run completed 0",
	))
	assertEqual(t, "comment run", h.runner.requests[1].Run, "comment a exit_code error")
	it1 := topRecord(t, h, "q")["iterations"].([]any)[0].(map[string]any)
	assertEqual(t, "iteration trigger", compact(t, it1["trigger"]),
		`{"message":"boom","output":null,"reason":"exit_code","session_id":null,"stage_id":"a","status":"error"}`)
	if tr := finalState(t, h)["trigger"]; tr != nil {
		t.Errorf("root trigger = %v", tr)
	}
}

func TestLoopOnErrorThenAbortFiresPipelineOnError(t *testing.T) {
	l := loopStage("q", 3, shellStage("a", "true"))
	l.OnError = hook("", shellStage("comment", "true")) // then defaults to abort
	p := demo(l)
	p.OnError = hook("", shellStage("notify", `notify ${{ trigger.stage_id }} ${{ trigger.reason }} ${{ trigger.message }} ${{ trigger.output.exit }}`))
	out, h := runSeq(t, p, map[string][]engine.StageResult{"a": {failed(1, "boom")}, "comment": {completed(nil)}, "notify": {completed(nil)}})
	expectOutcome(t, out, records.RunFailed, 1)
	assertEqual(t, "trace", trace(t, h), lines(
		"it 1 started", "[1] a error(exit_code)",
		"hook loop/on_error trigger=a", "[1] comment [on_error] completed",
		"it 1 abort",
		"loop abort iterations=1 completed=0",
		"q error(exit_code)",
		"hook pipeline/on_error trigger=q", "notify [on_error] completed",
		"run failed 1",
	))
	assertEqual(t, "notify", h.runner.requests[2].Run, "notify q exit_code boom abort")
}

func TestLoopNeedsHumanThenAbortExits3(t *testing.T) {
	l := loopStage("q", 3, shellStage("a", "true"))
	l.OnNeedsHuman = hook("abort")
	p := demo(l)
	p.OnNeedsHuman = hook("", shellStage("ask", "true"))
	out, h := runSeq(t, p, map[string][]engine.StageResult{"a": {needsHuman("which?")}, "ask": {completed(nil)}})
	expectOutcome(t, out, records.RunNeedsHuman, 3)
	assertEqual(t, "trace", trace(t, h), lines(
		"it 1 started", "[1] a needs-human",
		"it 1 abort",
		"loop abort iterations=1 completed=0",
		"q needs-human",
		"hook pipeline/on_needs_human trigger=q", "ask [on_needs_human] completed",
		"run needs-human 3",
	))
	assertEqual(t, "loop result", compact(t, topRecord(t, h, "q")["result"]),
		`{"message":"which?","output":{"completed_count":0,"exit":"abort","iterations":1},"reason":null,"session_id":null,"status":"needs-human"}`)
}

func TestControlInLoopHookOverridesThen(t *testing.T) {
	for _, c := range []struct {
		action, exit, loopLine, qLine, outcome string
	}{
		{"break", "break", "loop break iterations=1 completed=0", "q completed", "run completed 0"},
		{"abort", "abort", "loop abort iterations=1 completed=0", "q error(abort)", "run failed 1"},
	} {
		l := loopStage("q", 3, shellStage("a", "true"))
		l.OnNeedsHuman = hook("next_iteration", control("ctl", c.action, "by hook"))
		l.Finally = hook("", shellStage("fin", "true"))
		p := demo(l)
		p.OnNeedsHuman = hook("", shellStage("ask", "true"))
		p.OnError = hook("", shellStage("notify", "true"))
		_, h := runSeq(t, p, map[string][]engine.StageResult{"a": {needsHuman("which?")}, "fin": {completed(nil)}})
		assertEqual(t, c.action, trace(t, h), lines(
			"it 1 started", "[1] a needs-human",
			"hook loop/on_needs_human trigger=a", "[1] ctl [on_needs_human] completed",
			"hook loop/finally", "[1] fin [finally] completed",
			"it 1 "+c.exit,
			c.loopLine,
			c.qLine,
			c.outcome,
		))
	}

	l := loopStage("q", 2, shellStage("a", "true"))
	l.OnError = hook("abort", control("ctl", "next_iteration", ""))
	_, h := runSeq(t, demo(l), map[string][]engine.StageResult{"a": {failed(1, "x")}})
	assertEqual(t, "next_iteration", trace(t, h), lines(
		"it 1 started", "[1] a error(exit_code)",
		"hook loop/on_error trigger=a", "[1] ctl [on_error] completed", "it 1 next_iteration",
		"it 2 started", "[2] a error(exit_code)",
		"hook loop/on_error trigger=a", "[2] ctl [on_error] completed", "it 2 next_iteration",
		"loop max_iterations iterations=2 completed=0",
		"q completed",
		"run completed 0",
	))
}

func TestLoopHookFailure(t *testing.T) {
	l := loopStage("q", 3, shellStage("a", "true"))
	l.OnError = hook("next_iteration", shellStage("comment", "false"), shellStage("never", "true"))
	l.Finally = hook("", shellStage("fin", "true"))
	p := demo(l, shellStage("after", "true"))
	p.OnError = hook("", shellStage("notify", `notify ${{ trigger.reason }} ${{ trigger.message }}`))
	out, h := runSeq(t, p, map[string][]engine.StageResult{
		"a": {reported("tests fail")}, "comment": {failed(1, "gh: HTTP 502")},
		"fin": {completed(nil)}, "notify": {completed(nil)}})
	expectOutcome(t, out, records.RunFailed, 1)
	assertEqual(t, "trace", trace(t, h), lines(
		"it 1 started", "[1] a error(reported)",
		"hook loop/on_error trigger=a", "[1] comment [on_error] error(exit_code)",
		"hook loop/finally", "[1] fin [finally] completed",
		"it 1 abort",
		"loop abort iterations=1 completed=0",
		"q error(hook_failed)",
		"hook pipeline/on_error trigger=q", "notify [on_error] completed",
		"run failed 1",
	))
	assertEqual(t, "notify", h.runner.requests[3].Run, "notify hook_failed tests fail")
}

func TestLoopFinallyFailureIsBestEffortAndFailsLoop(t *testing.T) {
	l := loopStage("q", 3, shellStage("a", "true"))
	l.Finally = hook("", shellStage("f1", "false"), shellStage("f2", "true"))
	p := demo(l)
	p.OnError = hook("", shellStage("notify", "true"))
	out, h := runSeq(t, p, map[string][]engine.StageResult{
		"a": {completed(nil)}, "f1": {failed(1, "x")}, "f2": {completed(nil)}, "notify": {completed(nil)}})
	expectOutcome(t, out, records.RunFailed, 1)
	assertEqual(t, "trace", trace(t, h), lines(
		"it 1 started", "[1] a completed",
		"hook loop/finally", "[1] f1 [finally] error(exit_code)", "[1] f2 [finally] completed",
		"it 1 abort",
		"loop abort iterations=1 completed=1",
		"q error(hook_failed)",
		"hook pipeline/on_error trigger=q", "notify [on_error] completed",
		"run failed 1",
	))
}

func TestLoopFinallyFailureAfterControlAbortKeepsAbort(t *testing.T) {
	l := loopStage("q", 3, control("stop", "abort", "enough"))
	l.Finally = hook("", shellStage("f1", "false"))
	p := demo(l)
	p.OnError = hook("", shellStage("notify", "true"))
	out, h := runSeq(t, p, map[string][]engine.StageResult{"f1": {failed(1, "x")}})
	expectOutcome(t, out, records.RunFailed, 1)
	assertEqual(t, "trace", trace(t, h), lines(
		"it 1 started", "[1] stop completed",
		"hook loop/finally", "[1] f1 [finally] error(exit_code)",
		"it 1 abort",
		"loop abort iterations=1 completed=0",
		"q error(abort)",
		"run failed 1",
	))
}

func TestLoopNeedsHumanHookFailureBeatsNeedsHuman(t *testing.T) {
	l := loopStage("q", 3, shellStage("a", "true"))
	l.OnNeedsHuman = hook("next_iteration", shellStage("ask", "true"))
	p := demo(l)
	p.OnError = hook("", shellStage("notify", "true"))
	p.OnNeedsHuman = hook("", shellStage("never", "true"))
	out, h := runSeq(t, p, map[string][]engine.StageResult{
		"a": {needsHuman("which?")}, "ask": {needsHuman("me too")}, "notify": {completed(nil)}})
	expectOutcome(t, out, records.RunFailed, 1)
	assertEqual(t, "trace", trace(t, h), lines(
		"it 1 started", "[1] a needs-human",
		"hook loop/on_needs_human trigger=a", "[1] ask [on_needs_human] needs-human",
		"it 1 abort",
		"loop abort iterations=1 completed=0",
		"q error(hook_failed)",
		"hook pipeline/on_error trigger=q", "notify [on_error] completed",
		"run failed 1",
	))
}

func TestLoopContextAndPresenceRules(t *testing.T) {
	body := shellStage("a", `a ${{ loop.iteration }} ${{ loop.completed_count }} ${{ "fin" in stages }}`)
	fin := shellStage("fin", `fin ${{ loop.completed_count }}`)
	l := loopStage("q", 2, body)
	l.Finally = hook("", fin)
	after := shellStage("after", `${{ loop.iteration }}`)
	_, h := runSeq(t, demo(l, after), map[string][]engine.StageResult{"a": {completed(nil)}, "fin": {completed(nil)}})
	var runs []string
	for _, r := range h.runner.requests {
		runs = append(runs, r.Run)
	}
	assertEqual(t, "runs", strings.Join(runs, "\n"), lines("a 1 0 false", "fin 1", "a 2 1 false", "fin 2"))
	if !strings.HasSuffix(trace(t, h), "after error(render)\nrun failed 1") {
		t.Errorf("loop root leaked out of the loop:\n%s", trace(t, h))
	}
}

func TestLoopStageRequestsCarryIteration(t *testing.T) {
	l := loopStage("q", 1, shellStage("a", "true"))
	_, h := runSeq(t, demo(l), map[string][]engine.StageResult{"a": {completed(nil)}})
	if h.runner.requests[0].Iteration != 1 {
		t.Errorf("iteration = %d", h.runner.requests[0].Iteration)
	}
	for _, e := range h.store.events {
		if e.Type == records.EventIterationStarted {
			assertEqual(t, "iteration_started", compact(t, e),
				`{"seq":3,"ts":"2026-12-12T14:30:05.323Z","type":"iteration_started","loop_id":"q","iteration":1}`)
		}
		if e.Type == records.EventLoopFinished {
			b, _ := json.Marshal(e)
			if !strings.Contains(string(b), `"type":"loop_finished","loop_id":"q","exit":"max_iterations","iterations":1,"completed_count":1}`) {
				t.Errorf("loop_finished = %s", b)
			}
		}
	}
}

func TestSkippedLoop(t *testing.T) {
	l := withIf(loopStage("q", 1, shellStage("a", "true")), "false")
	out, h := runSeq(t, demo(l), nil)
	expectOutcome(t, out, records.RunCompleted, 0)
	assertEqual(t, "trace", trace(t, h), lines("q skipped", "run completed 0"))
}

func TestRunStatusInsideLoopFinallyIsRunning(t *testing.T) {
	l := loopStage("q", 1, control("stop", "abort", "x"))
	l.Finally = hook("", shellStage("fin", `${{ run.status }}/${{ run.message }}`))
	_, h := runSeq(t, demo(l), map[string][]engine.StageResult{"fin": {completed(nil)}})
	assertEqual(t, "fin", h.runner.requests[0].Run, "running/")
}

func TestPipelineOnErrorFailureStillRunsFinally(t *testing.T) {
	p := demo(shellStage("a", "true"))
	p.OnError = hook("", shellStage("n1", "false"), shellStage("n2", "true"))
	p.Finally = hook("", shellStage("summary", `echo "${{ run.status }}: ${{ run.message }}"`))
	out, h := runSeq(t, p, map[string][]engine.StageResult{
		"a": {failed(1, "boom")}, "n1": {failed(1, "notify down")}, "summary": {completed(nil)}})
	expectOutcome(t, out, records.RunFailed, 1)
	assertEqual(t, "trace", trace(t, h), lines(
		"a error(exit_code)",
		"hook pipeline/on_error trigger=a",
		"n1 [on_error] error(exit_code)",
		"hook pipeline/finally",
		"summary [finally] completed",
		"run failed 1",
	))
	assertEqual(t, "summary", h.runner.requests[2].Run, `echo "failed: notify down"`)
}
