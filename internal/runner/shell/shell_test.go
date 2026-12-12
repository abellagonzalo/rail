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

type spawnCall struct {
	cmd   []string
	cwd   string
	env   []string
	stdin []byte
}

// fakeProcess returns a scripted result, or blocks until ctx is done when
// hang is set (as a real process killed at its deadline would).
type fakeProcess struct {
	result runner.ProcResult
	err    error
	hang   bool
	calls  []spawnCall
}

func (p *fakeProcess) Spawn(ctx context.Context, cmd []string, cwd string, env []string, stdin []byte) (runner.ProcResult, error) {
	p.calls = append(p.calls, spawnCall{cmd, cwd, env, stdin})
	if p.hang {
		<-ctx.Done()
		return runner.ProcResult{Stdout: []byte("partial"), ExitCode: nil}, nil
	}
	return p.result, p.err
}

type memLogs map[string]string

func (l memLogs) Write(attempt int, stream string, data []byte) error {
	l[strings.Join([]string{itoa(attempt), stream}, ".")] = string(data)
	return nil
}

func itoa(i int) string { b, _ := json.Marshal(i); return string(b) }

func exited(code int, stdout, stderr string) runner.ProcResult {
	return runner.ProcResult{Stdout: []byte(stdout), Stderr: []byte(stderr), ExitCode: &code}
}

func request(parseJSON string, logs engine.Logs) engine.Request {
	return engine.Request{StageID: "s", Run: "echo hi", Cwd: "/work", Env: []string{"A=1"},
		Timeout: time.Minute, ParseJSON: parseJSON, Logs: logs}
}

func runWith(t *testing.T, p *fakeProcess, parseJSON string) (engine.StageResult, memLogs) {
	t.Helper()
	logs := memLogs{}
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
	if strings.Join(c.cmd, "|") != "sh|-c|echo hi" || c.cwd != "/work" ||
		strings.Join(c.env, " ") != "A=1" || len(c.stdin) != 0 {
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
	logs := memLogs{}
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
