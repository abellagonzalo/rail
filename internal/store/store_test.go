package store_test

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/abellagonzalo/rail/internal/records"
	"github.com/abellagonzalo/rail/internal/store"
)

func TestRunIDFormat(t *testing.T) {
	// A non-UTC start is rendered in UTC (§8.1).
	start := time.Date(2026, 12, 12, 15, 30, 5, 999_000_000, time.FixedZone("CET", 3600))
	if got := store.RunID(start, "a1b2c3"); got != "20261212T143005Z-a1b2c3" {
		t.Errorf("RunID = %q", got)
	}
}

func TestRandomSuffixIsSixLowercaseHex(t *testing.T) {
	re := regexp.MustCompile(`^[0-9a-f]{6}$`)
	for range 20 {
		s, err := store.RandomSuffix()
		if err != nil {
			t.Fatal(err)
		}
		if !re.MatchString(s) {
			t.Fatalf("suffix %q", s)
		}
	}
}

func listTree(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		if d.IsDir() {
			rel += "/"
		}
		out = append(out, rel)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestRunDirectoryLifecycle(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "nested", ".rail") // created if missing
	s, err := store.Create(stateDir, "20261212T143005Z-a1b2c3", []byte("version: 1\n"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	runDir := filepath.Join(stateDir, "runs", "20261212T143005Z-a1b2c3")
	if s.Dir() != runDir {
		t.Errorf("Dir = %q, want %q", s.Dir(), runDir)
	}

	st := records.State{SchemaVersion: 1, RunID: "r", Status: "running", Inputs: map[string]any{}}
	if err := s.SaveState(st); err != nil {
		t.Fatal(err)
	}
	st.Status = "completed"
	if err := s.SaveState(st); err != nil {
		t.Fatal(err)
	}
	for i, ev := range []records.Event{records.InterruptReceived{Signal: "SIGINT", Count: 1}, records.RunFinished{Status: "interrupted", ExitCode: 130, DurationMS: 5}} {
		e := records.Entry{Seq: i + 1, TS: time.Date(2026, 12, 12, 14, 30, 5, 0, time.UTC), Event: ev}
		if err := s.AppendEvent(e); err != nil {
			t.Fatal(err)
		}
	}
	logs := s.StageFiles(0, "setup")
	if err := logs.WriteLog(0, "stdout", []byte("hi\n")); err != nil {
		t.Fatal(err)
	}
	if err := s.StageFiles(3, "pick").WriteLog(0, "stderr", nil); err != nil {
		t.Fatal(err)
	}

	got := strings.Join(listTree(t, runDir), "\n")
	want := strings.Join([]string{"./", "events.jsonl", "logs/", "logs/0_setup.0.stdout", "logs/3_pick.0.stderr",
		"pipeline.yaml", "state.json"}, "\n")
	if got != want {
		t.Errorf("run dir:\n%s\nwant:\n%s", got, want)
	}

	if got := read(t, filepath.Join(runDir, "pipeline.yaml")); got != "version: 1\n" {
		t.Errorf("pipeline copy = %q", got)
	}
	if got := read(t, filepath.Join(runDir, "logs", "0_setup.0.stdout")); got != "hi\n" {
		t.Errorf("log = %q", got)
	}
	state := read(t, filepath.Join(runDir, "state.json"))
	if !strings.HasPrefix(state, "{\n  \"schema_version\": 1,") || !strings.Contains(state, `"status": "completed"`) ||
		!strings.HasSuffix(state, "}\n") {
		t.Errorf("state.json = %s", state)
	}
	events := read(t, filepath.Join(runDir, "events.jsonl"))
	wantEvents := `{"seq":1,"ts":"2026-12-12T14:30:05.000Z","type":"interrupt_received","signal":"SIGINT","count":1}
{"seq":2,"ts":"2026-12-12T14:30:05.000Z","type":"run_finished","status":"interrupted","exit_code":130,"duration_ms":5}
`
	if events != wantEvents {
		t.Errorf("events.jsonl = %s", events)
	}
}

func TestCreateRefusesAnExistingRunDir(t *testing.T) {
	stateDir := t.TempDir()
	s, err := store.Create(stateDir, "id", nil)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	if _, err := store.Create(stateDir, "id", nil); err == nil {
		t.Error("second Create with the same run id succeeded")
	}
}

func TestWriteErrorsAreTheBareCause(t *testing.T) {
	stateDir := t.TempDir()
	s, err := store.Create(stateDir, "r", []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := os.RemoveAll(stateDir); err != nil {
		t.Fatal(err)
	}
	err = s.SaveState(records.State{})
	if err == nil || err.Error() != "no such file or directory" {
		t.Errorf("SaveState = %v, want the cause without a path", err)
	}
	s.Close()
	err = s.AppendEvent(records.Entry{Event: records.RunStarted{}})
	if err == nil || strings.Contains(err.Error(), stateDir) {
		t.Errorf("AppendEvent = %v, want the cause without a path", err)
	}
}

func TestRemoveDeletesOnlyTheRunDir(t *testing.T) {
	stateDir := t.TempDir()
	other, err := store.Create(stateDir, "other", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	s, err := store.Create(stateDir, "id", []byte("version: 1\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Remove(); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(listTree(t, stateDir), "\n")
	want := strings.Join([]string{"./", "runs/", "runs/other/", "runs/other/events.jsonl", "runs/other/logs/",
		"runs/other/pipeline.yaml"}, "\n")
	if got != want {
		t.Errorf("state dir:\n%s\nwant:\n%s", got, want)
	}
}

// Close may be called again, also after Remove, so that the CLI can defer
// it on every path out of a run: only the first call closes the event log.
func TestCloseIsIdempotent(t *testing.T) {
	stateDir := t.TempDir()
	s, err := store.Create(stateDir, "id", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Errorf("second Close: %v, want nil", err)
	}
	r, err := store.Create(stateDir, "removed", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Remove(); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Errorf("Close after Remove: %v, want nil", err)
	}
}
