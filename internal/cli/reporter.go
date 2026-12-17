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

func (r *reporter) AppendEvent(e records.Event) error {
	err := r.Store.AppendEvent(e)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.storeError("events.jsonl", err)
	if line, ok := eventLine(e); ok {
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

// eventLine renders an event as its §2.3 stderr line, if it has one.
func eventLine(e records.Event) (string, bool) {
	get := func(k string) any { v, _ := e.Get(k); return v }
	switch e.Type {
	case records.EventRunStarted:
		return fmt.Sprintf("run %v started", get("run_id")), true
	case records.EventStageStarted:
		return stageName(e) + " started", true
	case records.EventStageFinished:
		line := fmt.Sprintf("%s %v", stageName(e), get("status"))
		if r, ok := get("reason").(*string); ok && r != nil {
			line += fmt.Sprintf(" (%s)", *r)
		}
		return line + fmt.Sprintf(" in %vms", get("duration_ms")), true
	case records.EventInterruptReceived:
		return fmt.Sprintf("interrupt received: %v", get("signal")), true
	case records.EventRunFinished:
		return fmt.Sprintf("run finished: %v (exit %v) in %vms", get("status"), get("exit_code"), get("duration_ms")), true
	}
	return "", false
}

// stageName is "[<iteration>] stage <id>[ [<hook>]]".
func stageName(e records.Event) string {
	var prefix, suffix string
	if it, _ := e.Get("iteration"); it != nil {
		prefix = fmt.Sprintf("[%v] ", it)
	}
	if h, _ := e.Get("hook"); h != nil {
		suffix = fmt.Sprintf(" [%v]", h)
	}
	id, _ := e.Get("stage_id")
	return fmt.Sprintf("%sstage %v%s", prefix, id, suffix)
}
