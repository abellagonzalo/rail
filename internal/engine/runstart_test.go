package engine_test

import (
	"errors"
	"testing"
	"time"

	"github.com/abellagonzalo/rail/internal/engine"
	"github.com/abellagonzalo/rail/internal/records"
)

// Starting a run (§5.7): the run directory is created, and removed again
// if an interrupt arrived before run_started.

// startRun runs a pipeline whose stage a and finally stage summary would
// both run, with dirs as the run directories and sigs as the interrupts.
// It checks that the run never started: nothing written, nothing run.
func startRun(t *testing.T, dirs *fakeRunDirs, sigs chan string) engine.Outcome {
	t.Helper()
	p := demo(shellStage("a", "true"))
	p.Finally = hook("", shellStage("summary", "true"))
	r := &sigRunner{}
	clock := &fakeClock{next: start, step: 100 * time.Millisecond}
	cfg := engine.Config{
		Pipeline: p.build(t, nil), PipelineFile: "/work/pipeline.yaml", RunID: "20261212T143005Z-a1b2c3",
		PID: 4242, StartedAt: clock.Now(), WorkDir: "/work",
	}
	out := engine.Run(t.Context(), cfg, engine.Ports{Runner: r, RunDirs: dirs, Clock: clock, Interrupts: sigs})
	store := dirs.store.(*fakeStore)
	if len(store.states) != 0 || len(store.events) != 0 {
		t.Errorf("wrote %d states and %d events, want none", len(store.states), len(store.events))
	}
	if len(r.requests) != 0 {
		t.Errorf("ran %d stages, want none", len(r.requests))
	}
	return out
}

// pending returns an interrupt channel already holding a SIGINT.
func pending() chan string {
	sigs := make(chan string, 1)
	sigs <- "SIGINT"
	return sigs
}

func TestInterruptBeforeCreateCreatesNothing(t *testing.T) {
	dirs := dirsOf(&fakeStore{})
	out := startRun(t, dirs, pending())
	expectOutcome(t, out, records.RunInterrupted, 130)
	if len(dirs.created) != 0 {
		t.Errorf("Create called for %v, want never", dirs.created)
	}
}

func TestCreateFailureExits1(t *testing.T) {
	dirs := dirsOf(&fakeStore{})
	dirs.createErr = errors.New("permission denied")
	out := startRun(t, dirs, make(chan string, 1))
	expectOutcome(t, out, records.RunFailed, 1)
	if len(dirs.created) != 1 || dirs.created[0] != "20261212T143005Z-a1b2c3" {
		t.Errorf("Create called for %v, want the run id once", dirs.created)
	}
}

func TestInterruptDuringFailedCreateExits130(t *testing.T) {
	sigs := make(chan string, 1)
	dirs := dirsOf(&fakeStore{})
	dirs.createErr = errors.New("permission denied")
	dirs.onCreate = func() { sigs <- "SIGTERM" }
	out := startRun(t, dirs, sigs)
	expectOutcome(t, out, records.RunInterrupted, 130)
}

func TestInterruptDuringCreateRemovesTheRunDirectory(t *testing.T) {
	sigs := make(chan string, 1)
	dirs := dirsOf(&fakeStore{})
	dirs.onCreate = func() { sigs <- "SIGINT" }
	out := startRun(t, dirs, sigs)
	expectOutcome(t, out, records.RunInterrupted, 130)
	if dirs.removed != 1 || dirs.closed != 1 {
		t.Errorf("removed %d and closed %d times, want 1 and 1", dirs.removed, dirs.closed)
	}
}

func TestFailedRemovalStillExits130(t *testing.T) {
	sigs := make(chan string, 1)
	dirs := dirsOf(&fakeStore{})
	dirs.onCreate = func() { sigs <- "SIGINT" }
	dirs.removeErr = errors.New("device busy")
	out := startRun(t, dirs, sigs)
	expectOutcome(t, out, records.RunInterrupted, 130)
	if dirs.removed != 1 || dirs.closed != 1 {
		t.Errorf("removed %d and closed %d times, want 1 and 1", dirs.removed, dirs.closed)
	}
}

func TestRunThatStartsIsClosedNotRemoved(t *testing.T) {
	r := &sigRunner{behaviour: map[string]string{"a": hang}, signals: map[string][]string{"a": {"SIGINT"}}}
	r.sigs = make(chan string, 8)
	store := &fakeStore{}
	dirs := dirsOf(store)
	clock := &fakeClock{next: start, step: 100 * time.Millisecond}
	cfg := engine.Config{
		Pipeline: demo(shellStage("a", "sleep")).build(t, nil), PipelineFile: "/work/pipeline.yaml",
		RunID: "20261212T143005Z-a1b2c3", PID: 4242, StartedAt: clock.Now(), WorkDir: "/work",
	}
	out := engine.Run(t.Context(), cfg, engine.Ports{Runner: r, RunDirs: dirs, Clock: clock, Interrupts: r.sigs})
	expectOutcome(t, out, records.RunInterrupted, 130)
	if dirs.removed != 0 || dirs.closed != 1 {
		t.Errorf("removed %d and closed %d times, want 0 and 1", dirs.removed, dirs.closed)
	}
	if len(store.events) == 0 || store.events[0].Event.Type() != records.EventRunStarted {
		t.Errorf("first event = %v, want run_started", store.events)
	}
}

// A panic in the run still closes the run directory.
func TestRunDirectoryIsClosedOnPanic(t *testing.T) {
	dirs := dirsOf(&fakeStore{})
	clock := &fakeClock{next: start, step: 100 * time.Millisecond}
	cfg := engine.Config{
		Pipeline: demo(shellStage("a", "true")).build(t, nil), PipelineFile: "/work/pipeline.yaml",
		RunID: "20261212T143005Z-a1b2c3", PID: 4242, StartedAt: clock.Now(), WorkDir: "/work",
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Error("Run did not panic")
			}
		}()
		// fakeRunner panics on a stage it has no result for.
		engine.Run(t.Context(), cfg, engine.Ports{Runner: &fakeRunner{}, RunDirs: dirs, Clock: clock})
	}()
	if dirs.closed != 1 {
		t.Errorf("closed %d times, want 1", dirs.closed)
	}
}
