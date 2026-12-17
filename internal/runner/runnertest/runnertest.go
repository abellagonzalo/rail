// Package runnertest holds fakes for the stage runners' tests: a scripted
// runner.Process and an in-memory engine.StageFiles.
package runnertest

import (
	"context"
	"fmt"
	"time"

	"github.com/abellagonzalo/rail/internal/runner"
)

// Scripted is what one Process.Spawn call does.
type Scripted struct {
	// Result and Err are what Spawn returns. Err set means the process
	// could not be started.
	Result runner.ProcResult
	Err    error
	// Hang blocks Spawn until ctx ends, as a process stopped with the stop
	// sequence would, then returns Result.Stdout as the partial stdout with
	// one SIGTERM stop whose cause comes from ctx.Err(): timeout when the
	// deadline passed, interrupt otherwise.
	Hang bool
	// During, when set, runs inside Spawn before it returns or hangs.
	During func()
}

// Exited scripts a process that exited with code.
func Exited(code int, stdout, stderr string) Scripted {
	return Scripted{Result: runner.ProcResult{Stdout: []byte(stdout), Stderr: []byte(stderr), ExitCode: &code}}
}

// Hung scripts a process that runs until ctx ends, having written
// partial to stdout.
func Hung(partial string) Scripted {
	return Scripted{Result: runner.ProcResult{Stdout: []byte(partial)}, Hang: true}
}

// Spawned is one Spawn call the fake received.
type Spawned struct {
	Cmd      runner.Command
	Deadline time.Time // ctx's deadline; zero when it had none
}

// Process is a runner.Process that plays Script in order, one per Spawn
// call, and records every call in Spawns. A call with nothing left in Script fails
// with a start error.
type Process struct {
	Script []Scripted
	Spawns []Spawned
}

// Spawn implements runner.Process.
func (p *Process) Spawn(ctx context.Context, cmd runner.Command) (runner.ProcResult, error) {
	dl, _ := ctx.Deadline()
	p.Spawns = append(p.Spawns, Spawned{Cmd: cmd, Deadline: dl})
	if len(p.Script) == 0 {
		return runner.ProcResult{}, fmt.Errorf("runnertest.Process: nothing scripted for call %d", len(p.Spawns))
	}
	s := p.Script[0]
	p.Script = p.Script[1:]
	if s.During != nil {
		s.During()
	}
	if !s.Hang {
		return s.Result, s.Err
	}
	<-ctx.Done()
	cause := runner.CauseInterrupt
	if ctx.Err() == context.DeadlineExceeded {
		cause = runner.CauseTimeout
	}
	return runner.ProcResult{Stdout: s.Result.Stdout,
		Stops: []runner.Stop{{Step: runner.StepSIGTERM, Cause: cause}}}, nil
}

// SchemaPath is the path Files.WriteSchema returns.
const SchemaPath = "/run/schemas/implement.json"

// Files is an in-memory engine.StageFiles.
type Files struct {
	Logs   map[string]string // "<attempt>.<stream>" → data
	Schema string            // the last schema written
}

// NewFiles returns an empty Files.
func NewFiles() *Files { return &Files{Logs: map[string]string{}} }

// WriteLog implements engine.StageFiles.
func (f *Files) WriteLog(attempt int, stream string, data []byte) error {
	f.Logs[fmt.Sprintf("%d.%s", attempt, stream)] = string(data)
	return nil
}

// WriteSchema implements engine.StageFiles; it returns SchemaPath.
func (f *Files) WriteSchema(data []byte) (string, error) {
	f.Schema = string(data)
	return SchemaPath, nil
}
