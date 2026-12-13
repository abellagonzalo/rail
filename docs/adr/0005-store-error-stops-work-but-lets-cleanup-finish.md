# A store error stops the work but lets cleanup finish

When a write of the run state or the event log fails during a run (disk full, permissions changed, the state directory removed), rail treats it like an interrupt (ADR 0003): the current step finishes, no further non-`finally` stage or iteration starts, every `on_error` and `on_needs_human` hook at both levels is skipped, and the `finally` hooks (loop, then pipeline) run to completion, unaffected by further store errors. The run ends `failed`, exit 1 (130 still wins after an interrupt). rail keeps attempting every later write; because each state write holds the whole run state, the next one that succeeds repairs `state.json`, so a transient error leaves a final record of `failed` rather than a stale `running`. A loop a store error ended gets `status: error`, `reason: store_error`, `exit: abort`, `message: "store error: <cause>"`. We chose this so that the one guarantee an author relies on, that cleanup runs, also holds when rail itself cannot record what is happening.

## Considered Options

- **A store error fires `on_error`**: rejected; there is no stage result to be the trigger, and the failure is rail's, not the pipeline's: an `on_error` that comments "the implementation failed" on an issue would be wrong.
- **Ignore the error and carry on**: rejected; a pipeline can run for hours, and all of that work would go unrecorded, with `rail status` reporting a run that never progresses.
- **Return at once (the old behaviour)**: rejected; it skipped every `finally` hook and left `state.json` saying `running`.
- **Buffer lost events and replay them later**: rejected for v1; a lost event leaves a `seq` gap instead, which a reader can see.

## Consequences

- A lost event still uses up its `seq`, so `events.jsonl` may have gaps.
- A non-`finally` stage whose pre-start state write fails does not run and leaves no record; a `finally` stage runs regardless.
- `rail run` prints every progress line whether or not its event was stored, plus one `rail: cannot write <file>: <cause>` line for the first store error.
- `finally` can branch on `run.message` (`store error: <cause>`) in the pipeline's `finally` to tell a store error from a stage failure.
