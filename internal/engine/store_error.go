package engine

import (
	"time"

	"github.com/abellagonzalo/rail/internal/records"
)

// Store errors (§5.8). Every write is attempted; the first error is kept,
// and each later write that succeeds repairs what was lost before it.

// save writes the whole run state and reports whether the store accepted it.
func (r *run) save() bool {
	err := r.store.SaveState(r.state)
	if err != nil {
		r.mu.Lock()
		r.noteStoreErrorLocked(err)
		r.mu.Unlock()
	}
	return err == nil
}

func (r *run) emit(ts time.Time, typ string, fields ...records.Field) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.emitLocked(ts, typ, fields...)
}

// emitLocked appends an event. A lost event still uses up its seq.
func (r *run) emitLocked(ts time.Time, typ string, fields ...records.Field) {
	r.seq++
	if err := r.store.AppendEvent(records.Event{Seq: r.seq, TS: ts, Type: typ, Fields: fields}); err != nil {
		r.noteStoreErrorLocked(err)
	}
}

func (r *run) noteStoreErrorLocked(err error) {
	if r.storeErr == nil {
		r.storeErr = err
	}
}

// storeError is the first store error, or nil.
func (r *run) storeError() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.storeErr
}

// workStopped reports whether the work must stop: an interrupt or a store
// error was received (§5.7, §5.8).
func (r *run) workStopped() bool { return r.isInterrupted() || r.storeError() != nil }

func storeErrorMessage(err error) string { return "store error: " + err.Error() }

// storeErrorResult is the result of a loop a store error ended.
func storeErrorResult(err error) records.Result {
	reason := ReasonStoreError
	return records.Result{Status: StatusError, Message: storeErrorMessage(err), Reason: &reason}
}
