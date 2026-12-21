package cli

import (
	"fmt"
	"io"

	"github.com/abellagonzalo/rail/internal/engine"
	"github.com/abellagonzalo/rail/internal/records"
)

// reporter is the engine's Progress port for `rail run`: it writes the
// §2.3 stderr line of each event, whether or not the store accepted it,
// and the run's first store error as "rail: cannot write <file>: <cause>"
// (§5.8). The engine decides which store error is the first and never
// calls it concurrently.
type reporter struct {
	w io.Writer
}

var _ engine.Progress = reporter{}

func (r reporter) Event(e records.Entry) {
	if line, ok := progressLine(e.Event); ok {
		fmt.Fprintln(r.w, line)
	}
}

func (r reporter) StoreError(file string, err error) {
	fmt.Fprintf(r.w, "rail: cannot write %s: %v\n", file, err)
}

// progressLine renders an event as its §2.3 stderr line, if it has one.
func progressLine(e records.Event) (string, bool) {
	switch e := e.(type) {
	case records.RunStarted:
		return fmt.Sprintf("run %s started", e.RunID), true
	case records.StageStarted:
		return stageName(e.StageID, e.Iteration, e.Hook) + " started", true
	case records.StageFinished:
		line := stageName(e.StageID, e.Iteration, e.Hook) + " " + e.Status
		if e.Reason != nil {
			line += fmt.Sprintf(" (%s)", *e.Reason)
		}
		return line + fmt.Sprintf(" in %dms", e.DurationMS), true
	case records.InterruptReceived:
		return "interrupt received: " + e.Signal, true
	case records.RunFinished:
		return fmt.Sprintf("run finished: %s (exit %d) in %dms", e.Status, e.ExitCode, e.DurationMS), true
	}
	return "", false
}

// stageName is "[<iteration>] stage <id>[ [<hook>]]".
func stageName(id string, iteration *int, hook *string) string {
	var prefix, suffix string
	if iteration != nil {
		prefix = fmt.Sprintf("[%d] ", *iteration)
	}
	if hook != nil {
		suffix = fmt.Sprintf(" [%s]", *hook)
	}
	return prefix + "stage " + id + suffix
}
