package store_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/abellagonzalo/rail/internal/records"
	"github.com/abellagonzalo/rail/internal/store"
)

func TestReadStateRoundTrip(t *testing.T) {
	stateDir := t.TempDir()
	s, err := store.Create(stateDir, "r1", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	str := func(v string) *string { return &v }
	num := func(v int) *int { return &v }
	ms := int64(12)
	want := records.State{
		SchemaVersion: 1, RunID: "r1", PID: 42,
		Pipeline: records.PipelineRef{Name: "demo", File: "/w/p.yaml"},
		Status:   records.RunCompleted, ExitCode: num(0), StartedAt: "2026-12-12T14:30:05.000Z",
		FinishedAt: str("2026-12-12T14:30:06.000Z"),
		Inputs:     map[string]any{"issue": 7.0, "title": "x"},
		Stages: []records.StageRecord{
			{ID: "setup", StartedAt: "a", FinishedAt: str("b"), DurationMS: &ms, ExitCode: num(0), Attempts: num(1),
				Result: &records.Result{Status: "ok", Message: "", Output: map[string]any{"n": 1.0}}},
			{ID: "work", StartedAt: "c", // loop, still running: null fields
				Result: &records.Result{Status: "ok", Output: map[string]any{"exit": "done"}},
				Iterations: []records.IterationRecord{
					{Iteration: 1, StartedAt: "c", FinishedAt: str("d"), Exit: str("continue"),
						Stages: []records.StageRecord{{ID: "step", StartedAt: "c"}}},
					{Iteration: 2, StartedAt: "d",
						Trigger: &records.Trigger{StageID: "step", Status: "error", Message: "m", Reason: str("why")},
						Stages:  []records.StageRecord{}},
				}},
			{ID: "notify", Hook: str("on_failure"), StartedAt: "e"},
		},
	}
	if err := s.SaveState(want); err != nil {
		t.Fatal(err)
	}
	raw, err := store.ReadState(stateDir, "r1")
	if err != nil {
		t.Fatal(err)
	}
	got, err := records.ParseState(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("round trip:\n got %+v\nwant %+v", got, want)
	}
}

func TestReadStateUnknownRun(t *testing.T) {
	stateDir := t.TempDir()
	s, err := store.Create(stateDir, "nostate", nil) // a run dir without state.json
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	for _, id := range []string{"missing", "nostate", ".", "..", "a/b", "", "../runs/nostate"} {
		if _, err := store.ReadState(stateDir, id); !errors.Is(err, store.ErrUnknownRun) {
			t.Errorf("ReadState(%q) = %v, want ErrUnknownRun", id, err)
		}
	}
}

func TestReadStateErrorCarriesFileAndCause(t *testing.T) {
	stateDir := t.TempDir()
	file := filepath.Join(stateDir, "runs", "r", "state.json")
	if err := os.MkdirAll(file, 0o755); err != nil { // a directory cannot be read as a file
		t.Fatal(err)
	}
	_, err := store.ReadState(stateDir, "r")
	var pe *fs.PathError
	if errors.Is(err, store.ErrUnknownRun) || !errors.As(err, &pe) || pe.Path != file || pe.Err == nil {
		t.Errorf("ReadState = %#v, want a path error for %s", err, file)
	}
}
