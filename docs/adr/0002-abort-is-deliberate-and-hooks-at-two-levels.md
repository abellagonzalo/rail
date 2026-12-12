# Abort is a deliberate stop, and hooks exist at two levels

The pipeline itself has `on_error`, `on_needs_human` and `finally` hooks (with no `then`: the run always ends), alongside the loop's, so a resource created before the loop has a cleanup path; a loop that aborts counts as an ordinary top-level stage result and fires the pipeline's hooks. A fired control `abort` is a deliberate stop, not an error: it skips every `on_error`, runs only the `finally` hooks (loop, then pipeline) and exits 1, recorded with `reason: abort`. Reaching `max_iterations` is a clean exit (exit 0, `exit: "max_iterations"`); a pipeline that treats the cap as failure adds a top-level `abort` guarded on the loop's `exit`. We chose this so every outcome an author writes explicitly (`abort`, the cap) does exactly what was written, and so error handling never has to filter out the author's own decisions.

## Considered Options

- **Abort as an error that fires `on_error`**: rejected; every `on_error` would need an `if: trigger.reason != "abort"` guard to avoid reacting to a decision the author already made.
- **`max_iterations` as an error (exit 1)**: rejected; a queue-draining loop that hits its cap has not failed, and failure is one guarded `abort` away, while the reverse would need a new flag.
- **Loop-only hooks**: rejected; an error before or after the loop would have no cleanup path.

## Consequences

- Hook failures (an `error` or `needs-human` stage inside a hook) skip the rest of that hook and its `then`, still run `finally` best-effort, and exit 1, which beats exit 3. A failure in a loop hook makes the loop an error with `reason: hook_failed`, which fires the pipeline's `on_error`; a failure in a pipeline hook fires nothing.
- `rail validate` rejects `break`/`next_iteration` at the top level, any `control` in a loop's `finally`, and any `control` in a pipeline hook.
