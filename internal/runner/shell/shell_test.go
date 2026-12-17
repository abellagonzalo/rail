package shell_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/abellagonzalo/rail/internal/engine"
	"github.com/abellagonzalo/rail/internal/runner"
	"github.com/abellagonzalo/rail/internal/runner/runnertest"
	"github.com/abellagonzalo/rail/internal/runner/shell"
)

// steps is a fake process scripted with the given steps.
func steps(s ...runnertest.Scripted) *runnertest.Process { return &runnertest.Process{Script: s} }

// hung is a process that runs until ctx ends, as one stopped with the stop
// sequence would.
func hung() runnertest.Scripted { return runnertest.Hung(`{"partial": true}`) }

func exited(code int, stdout, stderr string) runnertest.Scripted {
	return runnertest.Exited(code, stdout, stderr)
}

func request(parseJSON string, files engine.StageFiles) engine.Request {
	return engine.Request{StageID: "s", Run: "echo hi", Cwd: "/work", Env: []string{"A=1"},
		Timeout: time.Minute, ParseJSON: parseJSON, Files: files}
}

func runWith(t *testing.T, p *runnertest.Process, parseJSON string) (engine.StageResult, *runnertest.Files) {
	t.Helper()
	logs := runnertest.NewFiles()
	res := shell.New(p).Run(context.Background(), request(parseJSON, logs))
	return res, logs
}

func outputJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func reason(r engine.StageResult) string {
	if r.Reason == nil {
		return "<nil>"
	}
	return *r.Reason
}

func TestSpawnsShWithRenderedFields(t *testing.T) {
	p := steps(exited(0, "", ""))
	runWith(t, p, "auto")
	if len(p.Spawns) != 1 {
		t.Fatalf("calls = %d", len(p.Spawns))
	}
	c := p.Spawns[0].Cmd
	if strings.Join(c.Args, "|") != "sh|-c|echo hi" || c.Cwd != "/work" ||
		strings.Join(c.Env, " ") != "A=1" || len(c.Stdin) != 0 {
		t.Errorf("spawn = %+v", c)
	}
}

func TestCompletedOutputByParseJSON(t *testing.T) {
	cases := []struct {
		mode, stdout, want string
	}{
		{"auto", "{\"n\": 1, \"ok\": true}\n", `{"n":1,"ok":true}`},
		{"auto", "  42 \n", `42`},
		{"auto", "hello world\r\n", `"hello world"`},
		{"auto", "", `""`},
		{"auto", "{} {}\n", `"{} {}"`},
		{"always", "[1, \"two\"]\n", `[1,"two"]`},
		{"never", "{\"n\": 1}\n", `"{\"n\": 1}"`},
		{"never", "line1\nline2\n\n", `"line1\nline2\n"`},
	}
	for _, tc := range cases {
		t.Run(tc.mode+"/"+tc.stdout, func(t *testing.T) {
			res, _ := runWith(t, steps(exited(0, tc.stdout, "")), tc.mode)
			if res.Status != engine.StatusCompleted || res.Reason != nil || res.Message != "" {
				t.Fatalf("result = %+v", res)
			}
			if got := outputJSON(t, res.Output); got != tc.want {
				t.Errorf("output = %s, want %s", got, tc.want)
			}
			if res.ExitCode == nil || *res.ExitCode != 0 {
				t.Errorf("exit code = %v", res.ExitCode)
			}
		})
	}
}

func TestParseJSONAlwaysRejectsNonJSON(t *testing.T) {
	for _, stdout := range []string{"not json\n", "", "{} {}"} {
		res, _ := runWith(t, steps(exited(0, stdout, "")), "always")
		if res.Status != engine.StatusError || reason(res) != engine.ReasonInvalidOutput || res.Output != nil {
			t.Errorf("stdout %q: result = %+v reason %s", stdout, res, reason(res))
		}
		if !strings.Contains(res.Message, "invalid JSON") {
			t.Errorf("stdout %q: message = %q", stdout, res.Message)
		}
	}
}

func TestNonZeroExitIsExitCodeError(t *testing.T) {
	res, _ := runWith(t, steps(exited(3, "{\"a\":1}", "boom\nmore\n")), "always")
	if res.Status != engine.StatusError || reason(res) != engine.ReasonExitCode || res.Output != nil {
		t.Fatalf("result = %+v reason %s", res, reason(res))
	}
	if res.Message != "exit code 3: boom" {
		t.Errorf("message = %q", res.Message)
	}
	if res.ExitCode == nil || *res.ExitCode != 3 {
		t.Errorf("exit code = %v", res.ExitCode)
	}

	// With empty stderr, the message falls back to stdout's first line.
	res, _ = runWith(t, steps(exited(1, "first\nsecond", "")), "auto")
	if res.Message != "exit code 1: first" {
		t.Errorf("message = %q", res.Message)
	}
}

func TestWritesStdoutAndStderrLogsForAttemptZero(t *testing.T) {
	_, logs := runWith(t, steps(exited(2, "out\n", "err\n")), "auto")
	want := map[string]string{"0.stdout": "out\n", "0.stderr": "err\n"}
	if outputJSON(t, logs.Logs) != outputJSON(t, want) {
		t.Errorf("logs = %v, want %v", logs.Logs, want)
	}
}

func TestTimeoutStopsTheStage(t *testing.T) {
	logs := runnertest.NewFiles()
	req := request("auto", logs)
	req.Timeout = 20 * time.Millisecond
	res := shell.New(steps(hung())).Run(context.Background(), req)
	if res.Status != engine.StatusError || reason(res) != engine.ReasonTimeout || res.Output != nil {
		t.Fatalf("result = %+v reason %s", res, reason(res))
	}
	if res.ExitCode != nil {
		t.Errorf("exit code = %v, want nil (killed)", *res.ExitCode)
	}
	if !strings.Contains(res.Message, "timed out after 20ms") {
		t.Errorf("message = %q", res.Message)
	}
}

func TestTimeoutReportsItsStopSteps(t *testing.T) {
	req := request("auto", runnertest.NewFiles())
	req.Timeout = 20 * time.Millisecond
	res := shell.New(steps(hung())).Run(context.Background(), req)
	want := []runner.Stop{{Step: runner.StepSIGTERM, Cause: runner.CauseTimeout}}
	if outputJSON(t, res.Stops) != outputJSON(t, want) {
		t.Errorf("stops = %+v", res.Stops)
	}
}

func TestInterruptedStageIsAnErrorWithoutParsingStdout(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res := shell.New(steps(hung())).Run(ctx, request("auto", runnertest.NewFiles()))
	if res.Status != engine.StatusError || reason(res) != engine.ReasonInterrupted || res.Output != nil {
		t.Fatalf("result = %+v reason %s", res, reason(res))
	}
	if len(res.Stops) != 1 || res.Stops[0].Cause != runner.CauseInterrupt {
		t.Errorf("stops = %+v", res.Stops)
	}
}

func TestSecondInterruptForceKillsAFinishedTimeoutAsInterrupted(t *testing.T) {
	// A timeout's grace cut short by a second interrupt: the last cause wins.
	p := steps(runnertest.Scripted{Result: runner.ProcResult{Stops: []runner.Stop{
		{Step: runner.StepSIGTERM, Cause: runner.CauseTimeout},
		{Step: runner.StepSIGKILL, Cause: runner.CauseInterrupt},
	}}})
	res, _ := runWith(t, p, "auto")
	if reason(res) != engine.ReasonInterrupted {
		t.Errorf("reason = %s, want interrupted", reason(res))
	}
}

func TestForceChannelIsPassedToTheProcess(t *testing.T) {
	force := make(chan struct{})
	p := steps(exited(0, "", ""))
	req := request("auto", runnertest.NewFiles())
	req.Force = force
	shell.New(p).Run(context.Background(), req)
	if p.Spawns[0].Cmd.Force != (<-chan struct{})(force) {
		t.Error("Force not passed through")
	}
}

func TestEmptyStdoutReadsEmptyOutput(t *testing.T) {
	res, _ := runWith(t, steps(exited(0, " \n", "")), "always")
	if res.Message != "invalid JSON on stdout: empty output" {
		t.Errorf("message = %q", res.Message)
	}
}
