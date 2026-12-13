package shell_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/abellagonzalo/rail/internal/engine"
	"github.com/abellagonzalo/rail/internal/runner"
	"github.com/abellagonzalo/rail/internal/runner/shell"
)

// fakeProcess returns a scripted result, or blocks until ctx is done when
// hang is set (as a real process stopped with SIGTERM would).
type fakeProcess struct {
	result runner.ProcResult
	err    error
	hang   bool
	calls  []runner.Command
}

func (p *fakeProcess) Spawn(ctx context.Context, cmd runner.Command) (runner.ProcResult, error) {
	p.calls = append(p.calls, cmd)
	if p.hang {
		<-ctx.Done()
		cause := runner.CauseInterrupt
		if ctx.Err() == context.DeadlineExceeded {
			cause = runner.CauseTimeout
		}
		return runner.ProcResult{Stdout: []byte(`{"partial": true}`), ExitCode: nil,
			Stops: []runner.Stop{{Step: runner.StepSIGTERM, Cause: cause}}}, nil
	}
	return p.result, p.err
}

type memFiles map[string]string

func (l memFiles) WriteSchema(data []byte) (string, error) { return "", nil }

func (l memFiles) WriteLog(attempt int, stream string, data []byte) error {
	l[strings.Join([]string{itoa(attempt), stream}, ".")] = string(data)
	return nil
}

func itoa(i int) string { b, _ := json.Marshal(i); return string(b) }

func exited(code int, stdout, stderr string) runner.ProcResult {
	return runner.ProcResult{Stdout: []byte(stdout), Stderr: []byte(stderr), ExitCode: &code}
}

func request(parseJSON string, files engine.StageFiles) engine.Request {
	return engine.Request{StageID: "s", Run: "echo hi", Cwd: "/work", Env: []string{"A=1"},
		Timeout: time.Minute, ParseJSON: parseJSON, Files: files}
}

func runWith(t *testing.T, p *fakeProcess, parseJSON string) (engine.StageResult, memFiles) {
	t.Helper()
	logs := memFiles{}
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
	p := &fakeProcess{result: exited(0, "", "")}
	runWith(t, p, "auto")
	if len(p.calls) != 1 {
		t.Fatalf("calls = %d", len(p.calls))
	}
	c := p.calls[0]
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
			res, _ := runWith(t, &fakeProcess{result: exited(0, tc.stdout, "")}, tc.mode)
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
		res, _ := runWith(t, &fakeProcess{result: exited(0, stdout, "")}, "always")
		if res.Status != engine.StatusError || reason(res) != engine.ReasonInvalidOutput || res.Output != nil {
			t.Errorf("stdout %q: result = %+v reason %s", stdout, res, reason(res))
		}
		if !strings.Contains(res.Message, "invalid JSON") {
			t.Errorf("stdout %q: message = %q", stdout, res.Message)
		}
	}
}

func TestNonZeroExitIsExitCodeError(t *testing.T) {
	res, _ := runWith(t, &fakeProcess{result: exited(3, "{\"a\":1}", "boom\nmore\n")}, "always")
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
	res, _ = runWith(t, &fakeProcess{result: exited(1, "first\nsecond", "")}, "auto")
	if res.Message != "exit code 1: first" {
		t.Errorf("message = %q", res.Message)
	}
}

func TestWritesStdoutAndStderrLogsForAttemptZero(t *testing.T) {
	_, logs := runWith(t, &fakeProcess{result: exited(2, "out\n", "err\n")}, "auto")
	want := map[string]string{"0.stdout": "out\n", "0.stderr": "err\n"}
	if outputJSON(t, logs) != outputJSON(t, want) {
		t.Errorf("logs = %v, want %v", logs, want)
	}
}

func TestTimeoutStopsTheStage(t *testing.T) {
	logs := memFiles{}
	req := request("auto", logs)
	req.Timeout = 20 * time.Millisecond
	res := shell.New(&fakeProcess{hang: true}).Run(context.Background(), req)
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
	req := request("auto", memFiles{})
	req.Timeout = 20 * time.Millisecond
	res := shell.New(&fakeProcess{hang: true}).Run(context.Background(), req)
	want := []runner.Stop{{Step: runner.StepSIGTERM, Cause: runner.CauseTimeout}}
	if outputJSON(t, res.Stops) != outputJSON(t, want) {
		t.Errorf("stops = %+v", res.Stops)
	}
}

func TestInterruptedStageIsAnErrorWithoutParsingStdout(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res := shell.New(&fakeProcess{hang: true}).Run(ctx, request("auto", memFiles{}))
	if res.Status != engine.StatusError || reason(res) != engine.ReasonInterrupted || res.Output != nil {
		t.Fatalf("result = %+v reason %s", res, reason(res))
	}
	if len(res.Stops) != 1 || res.Stops[0].Cause != runner.CauseInterrupt {
		t.Errorf("stops = %+v", res.Stops)
	}
}

func TestSecondInterruptForceKillsAFinishedTimeoutAsInterrupted(t *testing.T) {
	// A timeout's grace cut short by a second interrupt: the last cause wins.
	p := &fakeProcess{result: runner.ProcResult{Stops: []runner.Stop{
		{Step: runner.StepSIGTERM, Cause: runner.CauseTimeout},
		{Step: runner.StepSIGKILL, Cause: runner.CauseInterrupt},
	}}}
	res, _ := runWith(t, p, "auto")
	if reason(res) != engine.ReasonInterrupted {
		t.Errorf("reason = %s, want interrupted", reason(res))
	}
}

func TestForceChannelIsPassedToTheProcess(t *testing.T) {
	force := make(chan struct{})
	p := &fakeProcess{result: exited(0, "", "")}
	req := request("auto", memFiles{})
	req.Force = force
	shell.New(p).Run(context.Background(), req)
	if p.calls[0].Force != (<-chan struct{})(force) {
		t.Error("Force not passed through")
	}
}
