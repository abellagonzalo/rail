// Package runner holds what the stage runners share: the port they use to
// start subprocesses, running one attempt, the envelope schema and its checks,
// and the helpers that turn a process result into a stage result.
package runner

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/abellagonzalo/rail/internal/engine"
)

// Process starts one subprocess and waits for it (spec §7). The real
// implementation is internal/proc.
type Process interface {
	// Spawn runs the command and waits for it. When ctx ends the process
	// group is stopped with the stop sequence (§7.2): the cause is timeout
	// when ctx's deadline passed, interrupt otherwise. When the command's
	// Force channel closes, the group is SIGKILLed at once. The error is set
	// only when the process could not be started.
	Spawn(ctx context.Context, cmd Command) (ProcResult, error)
}

// Command is one subprocess to run.
type Command struct {
	Args  []string
	Cwd   string
	Env   []string
	Stdin []byte
	// Force, when closed, SIGKILLs the process group at once (a second
	// interrupt, §5.7). May be nil.
	Force <-chan struct{}
}

// ProcResult is what a finished subprocess left behind.
type ProcResult struct {
	Stdout   []byte
	Stderr   []byte
	ExitCode *int   // nil when the process was killed by a signal
	Stops    []Stop // the signals rail sent the group, in order
}

// Stop is one step of the stop sequence: a `stage_stop` event (§8.4). It is
// the engine's type, so a step reaches the stage result unconverted; Step is
// StepSIGTERM or StepSIGKILL, Cause is CauseTimeout or CauseInterrupt.
type Stop = engine.Stop

// Stop steps and causes.
const (
	StepSIGTERM    = "sigterm"
	StepSIGKILL    = "sigkill"
	CauseTimeout   = "timeout"
	CauseInterrupt = "interrupt"
)

// FormatDuration renders a duration the way pipelines write it: "45m",
// "1h30m", "30s", "20ms".
func FormatDuration(d time.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

// FirstLine returns the first line of b without its line ending.
func FirstLine(b []byte) string {
	line, _, _ := strings.Cut(string(b), "\n")
	return strings.TrimSuffix(line, "\r")
}

// ExitMessage words a non-zero exit (§6.5): "exit code 2: <first stderr
// line, else first stdout line>".
func ExitMessage(res ProcResult) string {
	line := FirstLine(res.Stderr)
	if line == "" {
		line = FirstLine(res.Stdout)
	}
	if res.ExitCode == nil {
		return "killed by a signal: " + line
	}
	return fmt.Sprintf("exit code %d: %s", *res.ExitCode, line)
}
