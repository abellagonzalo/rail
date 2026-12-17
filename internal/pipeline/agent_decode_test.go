package pipeline_test

import (
	"strings"
	"testing"

	"github.com/abellagonzalo/rail/internal/pipeline"
)

func TestDecodeAgentProfilesAndStages(t *testing.T) {
	p, errs := pipeline.Decode([]byte(`version: 1
name: demo
default_agent: claude
agents:
  claude:
    cmd: ["claude", "-p", "--json-schema", "{{schema}}"]
    resume_cmd: ["claude", "-p", "--resume", "{{session_id}}", "{{schema_file}}"]
    prompt_via: stdin
    inject_schema_in_prompt: true
    env: { CLAUDE_X: "1" }
    extract_path: ".structured_output"
    session_id_path: ".session_id"
    error_if: '.is_error'
    error_message_path: ".result"
    exhausted_patterns: ["You've hit your .* limit"]
    fatal_patterns: ["usage limit reached"]
    max_repair_retries: 2
  plain:
    cmd: [agent, "{{prompt}}"]
stages:
  - id: implement
    type: agent
    prompt: |
      Implement ${{ inputs.n }}
    cwd: sub
    timeout: 45m
    output_schema: { type: object, required: [summary] }
  - id: follow_up
    type: agent
    agent: claude
    prompt: go
    resume_session: "${{ stages.implement.session_id }}"
`))
	if len(errs) != 0 {
		t.Fatalf("errors: %s", render(errs))
	}
	if p.DefaultAgent != "claude" || len(p.Agents) != 2 {
		t.Fatalf("pipeline = %+v", p)
	}
	c := p.Agents["claude"]
	if c.Name != "claude" || strings.Join(c.Cmd, " ") != "claude -p --json-schema {{schema}}" || len(c.ResumeCmd) != 5 ||
		c.PromptVia != "stdin" || !c.InjectSchema || c.Env["CLAUDE_X"] != "1" || c.ExtractPath != ".structured_output" ||
		c.SessionIDPath != ".session_id" || c.ErrorIf != ".is_error" || c.ErrorMessagePath != ".result" ||
		len(c.FatalPatterns) != 1 || c.FatalPatterns[0].Value != "usage limit reached" || c.MaxRepairRetries != 2 ||
		len(c.ExhaustedPatterns) != 1 || c.ExhaustedPatterns[0].Value != "You've hit your .* limit" {
		t.Errorf("claude = %+v", c)
	}
	plain := p.Agents["plain"]
	if plain.PromptVia != "arg" || plain.MaxRepairRetries != 1 || plain.ResumeCmd != nil || plain.InjectSchema {
		t.Errorf("plain defaults = %+v", plain)
	}
	s := p.Stages[0]
	if s.Type != "agent" || s.Agent != "claude" || s.Prompt != "Implement ${{ inputs.n }}\n" || s.Cwd != "sub" ||
		s.OutputSchema["type"] != "object" || s.ResumeSession != "" {
		t.Errorf("implement = %+v", s)
	}
	if s := p.Stages[1]; s.Agent != "claude" || s.ResumeSession != "${{ stages.implement.session_id }}" {
		t.Errorf("follow_up = %+v", s)
	}
}

func TestDecodeAgentErrors(t *testing.T) {
	_, errs := pipeline.Decode([]byte(`version: 1
name: demo
default_agent: nobody
agents:
  a:
    cmd: [a, "{{prompt}}", "{{session_id}}", "{{nope}}"]
    prompt_via: post
    max_repair_retries: -1
  b:
    cmd: [b, "{{prompt}}"]
    resume_cmd: [b, "{{session_id}}"]
    prompt_via: stdin
    colour: red
  c:
    prompt_via: arg
    cmd: [c]
stages:
  - id: s1
    type: agent
    agent: ghost
  - id: s2
    type: agent
    agent: c
    prompt: hi
    resume_session: x
    run: echo
`))
	want := `3:16 unknown-agent default_agent: default_agent "nobody" names no profile
6:28 unknown-placeholder agents.a.cmd[2]: placeholder {{session_id}} is not allowed in cmd
6:46 unknown-placeholder agents.a.cmd[3]: placeholder {{nope}} is not allowed in cmd
7:17 wrong-type agents.a.prompt_via: prompt_via must be one of arg, stdin
8:25 wrong-type agents.a.max_repair_retries: max_repair_retries must be a non-negative integer
10:10 prompt-placeholder agents.b.cmd: {{prompt}} is not allowed with prompt_via: stdin
13:5 unknown-field agents.b.colour: unknown field "colour"
16:10 prompt-placeholder agents.c.cmd: {{prompt}} is required with prompt_via: arg
18:5 missing-field stages[0].prompt: prompt is required
20:12 unknown-agent stages[0].agent: agent "ghost" names no profile
25:21 missing-resume-cmd stages[1].resume_session: resume_session needs a profile with resume_cmd
26:5 unknown-field stages[1].run: unknown field "run"`
	if got := render(errs); got != want {
		t.Errorf("errors:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

func TestDecodeAgentStageNeedsAProfile(t *testing.T) {
	_, errs := pipeline.Decode([]byte("version: 1\nname: x\nstages:\n  - id: a\n    type: agent\n    prompt: hi\n"))
	if got := render(errs); got != "4:5 unknown-agent stages[0].agent: an agent stage needs agent or default_agent" {
		t.Errorf("errors = %s", got)
	}
}
