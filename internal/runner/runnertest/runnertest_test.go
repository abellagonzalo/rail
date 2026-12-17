package runnertest_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/abellagonzalo/rail/internal/engine"
	"github.com/abellagonzalo/rail/internal/runner"
	"github.com/abellagonzalo/rail/internal/runner/runnertest"
)

var (
	_ runner.Process    = (*runnertest.Process)(nil)
	_ engine.StageFiles = (*runnertest.Files)(nil)
)

func TestScriptPlaysInOrderAndSpawnsAreRecorded(t *testing.T) {
	boom := errors.New("boom")
	during := 0
	p := &runnertest.Process{Script: []runnertest.Scripted{
		runnertest.Exited(3, "out", "err"),
		{Err: boom, During: func() { during++ }},
	}}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	res, err := p.Spawn(ctx, runner.Command{Args: []string{"a"}})
	if err != nil || string(res.Stdout) != "out" || string(res.Stderr) != "err" || *res.ExitCode != 3 {
		t.Fatalf("first = %+v, %v", res, err)
	}
	if _, err := p.Spawn(context.Background(), runner.Command{Args: []string{"b"}}); err != boom || during != 1 {
		t.Fatalf("second err = %v, during = %d", err, during)
	}
	if _, err := p.Spawn(context.Background(), runner.Command{}); err == nil {
		t.Fatal("no step left: want an error")
	}
	if len(p.Spawns) != 3 || p.Spawns[0].Cmd.Args[0] != "a" || p.Spawns[1].Cmd.Args[0] != "b" {
		t.Fatalf("calls = %+v", p.Spawns)
	}
	if dl, _ := ctx.Deadline(); !p.Spawns[0].Deadline.Equal(dl) || !p.Spawns[1].Deadline.IsZero() {
		t.Errorf("deadlines = %v, %v", p.Spawns[0].Deadline, p.Spawns[1].Deadline)
	}
}

func TestHangStopsWithTheCauseOfCtx(t *testing.T) {
	timedOut, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	interrupted, interrupt := context.WithCancel(context.Background())
	interrupt()
	for _, c := range []struct {
		ctx   context.Context
		cause string
	}{{timedOut, runner.CauseTimeout}, {interrupted, runner.CauseInterrupt}} {
		p := &runnertest.Process{Script: []runnertest.Scripted{runnertest.Hung("partial")}}
		res, err := p.Spawn(c.ctx, runner.Command{})
		if err != nil || string(res.Stdout) != "partial" || res.ExitCode != nil {
			t.Fatalf("got %+v, %v", res, err)
		}
		if len(res.Stops) != 1 || res.Stops[0] != (runner.Stop{Step: runner.StepSIGTERM, Cause: c.cause}) {
			t.Errorf("stops = %+v, want one sigterm/%s", res.Stops, c.cause)
		}
	}
}
