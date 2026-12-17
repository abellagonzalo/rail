package engine

import (
	"sync"

	"github.com/abellagonzalo/rail/internal/pipeline"
	"github.com/abellagonzalo/rail/internal/records"
)

// Interrupts (§5.7, ADR 0003).

// interruptPending reports whether an interrupt was received, consuming
// it. Run polls it while the run starts (§5.7): an interrupt received
// before run_started means no run directory, one after it is handled by
// watchInterrupts.
func interruptPending(interrupts <-chan string) bool {
	select {
	case _, ok := <-interrupts:
		return ok
	default: // also a nil channel
		return false
	}
}

// watchInterrupts receives interrupts until the returned function is
// called (§5.7): each emits interrupt_received; the first cancels
// r.interruptCtx, the second closes r.force.
func (r *run) watchInterrupts() (stop func()) {
	quit, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-quit:
				return
			case sig, ok := <-r.ports.Interrupts:
				if !ok {
					return
				}
				r.mu.Lock()
				r.signals = append(r.signals, sig)
				n := len(r.signals)
				r.emitLocked(r.ports.Clock.Now(), records.EventInterruptReceived,
					records.Field{Key: "signal", Value: sig}, records.Field{Key: "count", Value: n})
				switch n {
				case 1:
					r.cancelInterrupt()
				case 2:
					close(r.force)
				}
				r.mu.Unlock()
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			close(quit)
			<-done
		})
	}
}

func (r *run) isInterrupted() bool { return r.interruptCtx.Err() != nil }

func (r *run) isForced() bool {
	select {
	case <-r.force:
		return true
	default:
		return false
	}
}

// interruptMessage is "interrupted by <SIG>", naming the signal that
// stopped the stage: the second once the run was forced, else the first.
func (r *run) interruptMessage() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch {
	case len(r.signals) == 0:
		return "interrupted"
	case len(r.signals) >= 2 && r.isForced():
		return "interrupted by " + r.signals[1]
	default:
		return "interrupted by " + r.signals[0]
	}
}

// interruptedResult is the result of a loop an interrupt ended.
func (r *run) interruptedResult() records.Result {
	reason := ReasonInterrupted
	return records.Result{Status: StatusError, Message: r.interruptMessage(), Reason: &reason}
}

// syncRun refreshes `run` before an expression is read (§4.2): outside the
// pipeline's finally it is running, or interrupted once an interrupt was
// received.
func (r *run) syncRun() {
	if r.runDecided {
		return
	}
	status := records.RunRunning
	if r.isInterrupted() {
		status = records.RunInterrupted
	}
	r.context[pipeline.RootRun] = runValue(status, "")
}
