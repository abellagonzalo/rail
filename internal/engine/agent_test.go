package engine_test

import (
	"strings"
	"testing"

	"github.com/abellagonzalo/rail/internal/engine"
	"github.com/abellagonzalo/rail/internal/pipeline"
)

// claude is the agent profile of agentPipeline.
var claude = map[string]any{
	"cmd": []string{"claude"}, "resume_cmd": []string{"claude", "--resume={{session_id}}"}, "prompt_via": "stdin",
	"env": map[string]string{"CLAUDE_FLAG": "profile", "SHARED": "profile"},
}

func agentStage(id, prompt string) stage {
	return stage{ID: id, Type: pipeline.TypeAgent, Agent: "claude", Prompt: prompt}
}

func agentPipeline(stages ...stage) *pipe {
	p := demo(stages...)
	p.Agents = map[string]map[string]any{"claude": claude}
	return p
}

func withSession(res engine.StageResult, id string) engine.StageResult {
	res.SessionID = &id
	return res
}

func TestAgentStageGetsItsRenderedFieldsAndProfile(t *testing.T) {
	impl := agentStage("implement", "Implement #${{ inputs.n }}\n")
	impl.Env = map[string]string{"SHARED": "stage-${{ inputs.n }}"}
	impl.OutputSchema = map[string]any{"type": "object"}
	follow := agentStage("open_pr", "Open a PR")
	follow.ResumeSession = "${{ stages.implement.session_id }}"
	_, h := runWith(t, agentPipeline(impl, follow), map[string]any{"n": 11.0},
		map[string]engine.StageResult{"implement": withSession(completed(map[string]any{}), "s-1"), "open_pr": completed(map[string]any{})})

	req := h.runner.requests[0]
	if req.Agent == nil || req.Agent.Profile.Name != "claude" || req.Agent.Prompt != "Implement #11\n" || req.Agent.ResumeSession != "" || req.OutputSchema["type"] != "object" || req.CompiledOutputSchema == nil {
		t.Errorf("implement request = %+v", req)
	}
	// rail's environment, then the profile's env, then the stage's (§6.1).
	assertEqual(t, "env", strings.Join(req.Env, " "), "HOME=/home/u CLAUDE_FLAG=profile SHARED=stage-11")
	if got := h.runner.requests[1].Agent.ResumeSession; got != "s-1" {
		t.Errorf("open_pr resume_session = %q", got)
	}
}

func TestResumeSessionOfANonStringIsARenderError(t *testing.T) {
	s := agentStage("open_pr", "go")
	s.ResumeSession = "${{ inputs.n }}"
	out, h := runWith(t, agentPipeline(s), map[string]any{"n": 11.0}, nil)
	got := finalResult(t, h, "open_pr")
	if out.ExitCode != 1 || len(h.runner.requests) != 0 ||
		!strings.HasPrefix(got, `{"status":"error","message":"resume_session: `) || !strings.Contains(got, `"reason":"render"`) {
		t.Errorf("outcome %+v, result %s", out, got)
	}
}

func TestAgentAttemptsAreRecordedAndEachEmitsAnEvent(t *testing.T) {
	invalid := engine.ReasonInvalidOutput
	res := withSession(completed(map[string]any{}), "s-1")
	res.AttemptLog = []engine.Attempt{{FailureReason: &invalid}, {Resumed: true}}
	_, h := runWith(t, agentPipeline(agentStage("implement", "go")), nil, map[string]engine.StageResult{"implement": res})

	var lines []string
	for _, l := range strings.Split(strings.TrimSpace(eventLines(t, h.store.events)), "\n")[1:4] {
		lines = append(lines, l[strings.Index(l, `"type"`):])
	}
	assertEqual(t, "events", strings.Join(lines, "\n"),
		`"type":"stage_started","stage_id":"implement","iteration":null,"hook":null}
"type":"stage_attempt","stage_id":"implement","iteration":null,"attempt":0,"failure_reason":"invalid_output","resumed":false}
"type":"stage_attempt","stage_id":"implement","iteration":null,"attempt":1,"failure_reason":null,"resumed":true}`)
	if !strings.Contains(h.store.states[len(h.store.states)-1], `"attempts": 2,`) {
		t.Errorf("attempts not recorded:\n%s", h.store.states[len(h.store.states)-1])
	}
	if got := finalResult(t, h, "implement"); !strings.Contains(got, `"session_id":"s-1"`) {
		t.Errorf("result = %s", got)
	}
}
