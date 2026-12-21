package testkit_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/abellagonzalo/rail/internal/testkit"
)

// validate runs `rail validate --json pipeline.yaml` in dir and returns its
// stdout, stderr and exit code.
func validate(t *testing.T, dir, file string) (stdout, stderr string, code int) {
	t.Helper()
	cmd := exec.Command(testkit.Rail(t), "validate", "--json", file)
	cmd.Dir = dir
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		t.Fatalf("running rail: %v", err)
	}
	return out.String(), errOut.String(), cmd.ProcessState.ExitCode()
}

// TestValidateCorpus runs every case of testdata/validate (spec §11.4):
// expected.json is the exact `rail validate --json` output, and the exit
// code is 0 when it says valid, 2 otherwise.
func TestValidateCorpus(t *testing.T) {
	root := filepath.Join(testkit.ModuleRoot(t), "testdata", "validate")
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		t.Run(e.Name(), func(t *testing.T) {
			t.Parallel()
			dir := filepath.Join(root, e.Name())
			stdout, stderr, code := validate(t, dir, "pipeline.yaml")
			if stderr != "" {
				t.Errorf("stderr: %s", stderr)
			}
			var res struct {
				Valid bool `json:"valid"`
			}
			if err := json.Unmarshal([]byte(stdout), &res); err != nil {
				t.Fatalf("stdout is not JSON: %v\n%s", err, stdout)
			}
			if want := map[bool]int{true: 0, false: 2}[res.Valid]; code != want {
				t.Errorf("exit code %d, want %d", code, want)
			}
			golden := filepath.Join(dir, "expected.json")
			// CheckTracked makes one git call per case, covering every file
			// in it: pipeline.yaml and expected.json.
			if *testkit.Update {
				if err := os.WriteFile(golden, []byte(stdout), 0o644); err != nil {
					t.Fatal(err)
				}
				testkit.CheckTracked(t, dir, "case file ")
				return
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatalf("no golden (run with -update to create it): %v", err)
			}
			testkit.CheckTracked(t, dir, "case file ")
			if stdout != string(want) {
				t.Errorf("--- got ---\n%s\n--- want ---\n%s", stdout, want)
			}
		})
	}
}

// TestValidateCorpusCoversEveryCode: the corpus has at least one case per
// error code of spec §9.5.
func TestValidateCorpusCoversEveryCode(t *testing.T) {
	codes := []string{"yaml-syntax", "unknown-field", "missing-field", "wrong-type", "unsupported-version",
		"duplicate-stage-id", "loop-placement", "invalid-max-iterations", "invalid-duration", "unknown-agent",
		"missing-resume-cmd", "template-not-allowed", "expr-syntax", "selector-syntax", "regex-syntax",
		"unknown-placeholder", "prompt-placeholder", "invalid-output-schema", "envelope-parse-json",
		"control-placement", "unknown-root", "unknown-key", "undeclared-input", "unknown-stage",
		"stage-never-present", "unguarded-maybe-present", "dynamic-stage-index", "invalid-guard"}
	goldens, err := filepath.Glob(filepath.Join(testkit.ModuleRoot(t), "testdata", "validate", "*", "expected.json"))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, g := range goldens {
		raw, err := os.ReadFile(g)
		if err != nil {
			t.Fatal(err)
		}
		var res struct {
			Errors []struct {
				Code string `json:"code"`
			} `json:"errors"`
		}
		if err := json.Unmarshal(raw, &res); err != nil {
			t.Fatalf("%s: %v", g, err)
		}
		for _, e := range res.Errors {
			seen[e.Code] = true
		}
	}
	for _, c := range codes {
		if !seen[c] {
			t.Errorf("no corpus case reports %s", c)
		}
	}
}

// TestValidateShippedPipelines: spec Appendix A validates clean, and so
// does pipelines/issue-worker.yaml, the issue-worker this repo runs on
// itself, which no black-box case runs.
func TestValidateShippedPipelines(t *testing.T) {
	root := testkit.ModuleRoot(t)
	for _, file := range []string{
		filepath.Join("testdata", "issue-worker", "pipeline.yaml"),
		filepath.Join("pipelines", "issue-worker.yaml"),
	} {
		t.Run(file, func(t *testing.T) {
			t.Parallel()
			stdout, stderr, code := validate(t, root, file)
			if code != 0 || stdout != "{\n  \"valid\": true,\n  \"errors\": []\n}\n" || stderr != "" {
				t.Errorf("exit %d\nstdout: %s\nstderr: %s", code, stdout, stderr)
			}
		})
	}
}
