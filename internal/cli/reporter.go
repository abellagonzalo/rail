package cli

import (
	"fmt"
	"io"

	"github.com/abellagonzalo/rail/internal/engine"
)

// reporter is an engine.Store that also writes the §2.3 stderr line for
// each event it stores.
type reporter struct {
	engine.Store
	w io.Writer
}

func (r reporter) AppendEvent(e engine.Event) error {
	if err := r.Store.AppendEvent(e); err != nil {
		return err
	}
	if line, ok := eventLine(e); ok {
		fmt.Fprintln(r.w, line)
	}
	return nil
}

// eventLine renders an event as its §2.3 stderr line, if it has one.
func eventLine(e engine.Event) (string, bool) {
	get := func(k string) any { v, _ := e.Get(k); return v }
	switch e.Type {
	case engine.EventRunStarted:
		return fmt.Sprintf("run %v started", get("run_id")), true
	case engine.EventStageStarted:
		return stageName(e) + " started", true
	case engine.EventStageFinished:
		line := fmt.Sprintf("%s %v", stageName(e), get("status"))
		if r, ok := get("reason").(*string); ok && r != nil {
			line += fmt.Sprintf(" (%s)", *r)
		}
		return line + fmt.Sprintf(" in %vms", get("duration_ms")), true
	case engine.EventInterruptReceived:
		return fmt.Sprintf("interrupt received: %v", get("signal")), true
	case engine.EventRunFinished:
		return fmt.Sprintf("run finished: %v (exit %v) in %vms", get("status"), get("exit_code"), get("duration_ms")), true
	}
	return "", false
}

// stageName is "[<iteration>] stage <id>[ [<hook>]]".
func stageName(e engine.Event) string {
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
