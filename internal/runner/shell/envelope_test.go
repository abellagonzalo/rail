package shell_test

import (
	"context"
	"strings"
	"testing"

	"github.com/abellagonzalo/rail/internal/engine"
	"github.com/abellagonzalo/rail/internal/runner/runnertest"
	"github.com/abellagonzalo/rail/internal/runner/shell"
)

func runEnvelope(t *testing.T, p *runnertest.Process, schema map[string]any) engine.StageResult {
	t.Helper()
	req := request("", runnertest.NewFiles())
	req.Envelope = true
	req.OutputSchema = schema
	return shell.New(p).Run(context.Background(), req)
}

func TestEnvelopeBecomesTheResult(t *testing.T) {
	cases := []struct {
		stdout, status, reason string
	}{
		{`{"status":"completed","message":"ok","output":{"n":1}}`, "completed", "<nil>"},
		{`{"status":"needs-human","message":"which?","output":{"n":1}}`, "needs-human", "<nil>"},
		{`{"status":"error","message":"broke","output":{"n":1}}`, "error", "reported"},
	}
	for _, c := range cases {
		res := runEnvelope(t, steps(exited(0, c.stdout+"\n", "")), nil)
		if res.Status != c.status || reason(res) != c.reason || outputJSON(t, res.Output) != `{"n":1}` ||
			res.Message == "" || res.SessionID != nil || *res.ExitCode != 0 {
			t.Errorf("%s: result = %+v reason=%s", c.stdout, res, reason(res))
		}
	}
}

func TestInvalidEnvelopeIsInvalidOutput(t *testing.T) {
	schema := map[string]any{"type": "object", "required": []any{"n"}}
	for stdout, wantMsg := range map[string]string{
		`not json`: "invalid envelope: ",
		`{"status":"completed","message":"","output":{}}`: "/output: ",
		`{"status":"done","message":"","output":{"n":1}}`: "/status: ",
	} {
		res := runEnvelope(t, steps(exited(0, stdout, "")), schema)
		if res.Status != "error" || reason(res) != "invalid_output" || res.Output != nil ||
			!strings.Contains(res.Message, wantMsg) {
			t.Errorf("%s: result = %+v reason=%s", stdout, res, reason(res))
		}
	}
}

func TestEnvelopeNonZeroExitIgnoresStdout(t *testing.T) {
	res := runEnvelope(t, steps(exited(2, `{"status":"completed","message":"","output":{}}`, "bad\n")), nil)
	if res.Status != "error" || reason(res) != "exit_code" || res.Output != nil || res.Message != "exit code 2: bad" {
		t.Errorf("result = %+v reason=%s", res, reason(res))
	}
}
