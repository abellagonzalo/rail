package cli

import (
	"fmt"
	"io"
	"sync"

	"github.com/abellagonzalo/rail/internal/engine"
	"github.com/abellagonzalo/rail/internal/records"
)

// reporter is an engine.Store that also writes the §2.3 stderr line for
// each event, whether or not the store accepted it, and the first store
// error as "rail: cannot write <file>: <cause>" (§5.8).
type reporter struct {
	engine.Store
	w io.Writer

	mu     sync.Mutex // events and states are written from two goroutines
	failed bool
}

func (r *reporter) SaveState(st records.State) error {
	err := r.Store.SaveState(st)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.storeError("state.json", err)
	return err
}

func (r *reporter) AppendEvent(e records.Entry) error {
	err := r.Store.AppendEvent(e)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.storeError("events.jsonl", err)
	if line, ok := progressLine(e.Event); ok {
		fmt.Fprintln(r.w, line)
	}
	return err
}

// storeError prints the first store error; later ones print nothing.
func (r *reporter) storeError(file string, err error) {
	if err == nil || r.failed {
		return
	}
	r.failed = true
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
