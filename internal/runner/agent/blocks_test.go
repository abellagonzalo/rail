package agent_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/abellagonzalo/rail/internal/runner/runnertest"
	"github.com/abellagonzalo/rail/internal/testkit"
)

// golden compares got with testdata/<name>.golden, or rewrites it under -update.
func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name+".golden")
	if *testkit.Update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update to create it)", err)
	}
	if got != string(want) {
		t.Errorf("%s differs\n--- got ---\n%s\n--- want ---\n%s", path, got, want)
	}
}

func TestInjectedBlockFollowsThePrompt(t *testing.T) {
	prof := claudeProfile(t)
	prof.InjectSchema = true
	p := steps(exited(0, reply("s", envelope("completed", "", okSummary)), ""))
	run(t, p, request(prof, runnertest.NewFiles()))
	golden(t, "injected", string(p.Spawns[0].Cmd.Stdin))
}

func TestFreshRepairPromptWithInjection(t *testing.T) {
	prof := claudeProfile(t)
	prof.InjectSchema = true
	prof.ResumeCmd = nil
	p := steps(
		exited(0, "Sure! Here is what I did...\n", ""),
		exited(0, reply("s", envelope("completed", "", okSummary)), ""),
	)
	run(t, p, request(prof, runnertest.NewFiles()))
	prompt := string(p.Spawns[1].Cmd.Stdin)
	golden(t, "repair-fresh", prompt)
	if n := strings.Count(prompt, "It must validate against this JSON Schema:"); n != 1 {
		t.Errorf("fresh repair prompt has the schema %d times, want once", n)
	}
	if !strings.HasSuffix(prompt, "Reply again with a single JSON object and nothing else that fixes the error.\n") {
		t.Errorf("fresh repair prompt does not end with the repair block:\n%s", prompt)
	}
}

func TestResumeRepairPromptWithInjection(t *testing.T) {
	prof := claudeProfile(t)
	prof.InjectSchema = true
	p := steps(
		exited(0, reply("s-1", map[string]any{"status": "done"}), ""),
		exited(0, reply("s-1", envelope("completed", "", okSummary)), ""),
	)
	run(t, p, request(prof, runnertest.NewFiles()))
	golden(t, "repair-resume-injected", string(p.Spawns[1].Cmd.Stdin))
}

func TestResumeRepairPromptQuotesTheExtractedPayload(t *testing.T) {
	p := steps(
		exited(0, reply("s-1", map[string]any{"status": "done", "output": map[string]any{"summary": 3}, "extra": "<&>"}), ""),
		exited(0, reply("s-1", envelope("completed", "", okSummary)), ""),
	)
	run(t, p, request(claudeProfile(t), runnertest.NewFiles()))
	golden(t, "repair-resume", string(p.Spawns[1].Cmd.Stdin))
}

func TestRepairBlockCutsTheReplyAt8KiB(t *testing.T) {
	long := strings.Repeat("é", 5000) // 10000 bytes, two per rune
	prof := claudeProfile(t)
	prof.ResumeCmd = nil
	p := steps(exited(0, long, ""), exited(0, reply("s", envelope("completed", "", okSummary)), ""))
	run(t, p, request(prof, runnertest.NewFiles()))

	prompt := string(p.Spawns[1].Cmd.Stdin)
	quoted := strings.Repeat("é", 4096) + "…[truncated]\n"
	if !strings.Contains(prompt, "Previous reply:\n"+quoted+"Reply again") {
		t.Errorf("prompt does not quote the first 8 KiB:\n%.200s…", prompt)
	}
}
