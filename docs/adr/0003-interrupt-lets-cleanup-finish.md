# An interrupt stops the work but lets cleanup finish

On the first SIGINT, SIGTERM or SIGHUP, rail stops the running stage (SIGTERM to its process group, 10s grace, SIGKILL), records it as an error with `reason: interrupted`, skips every `on_error` and `on_needs_human` hook at both levels, and runs the `finally` hooks (loop, then pipeline) to completion: a `finally` stage already running when the signal arrives is not cut short. Only a second interrupt force-quits (immediate SIGKILL, remaining `finally` skipped). Once an interrupt is received the run exits 130, whatever else happens, including a failing `finally`. We chose this so that the one guarantee an author relies on, that cleanup runs, holds even when a person hits Ctrl-C, while still leaving a person a way out of cleanup that hangs.

## Considered Options

- **Interrupt fires `on_error`**: rejected, for the same reason abort doesn't (ADR 0002): an interrupt is a person's deliberate decision, not a failure to react to.
- **The first interrupt also stops a running `finally` stage**: rejected; it would make cleanup best-effort exactly when it matters most.
- **A per-stage or per-profile grace period or stop signal** (e.g. SIGINT first for Claude Code, which ends its turn cleanly): rejected for v1; rail never parses the output of a stopped subprocess, so a clean turn end gains nothing, and fixed values mean fewer things to test.
- **Exit 143 for SIGTERM, or letting a later hook failure (1) win**: rejected; one code (130) means "a person stopped this run", whatever signal was used and whatever cleanup did.

## Consequences

- Every subprocess runs in its own process group, so a terminal Ctrl-C reaches only rail, which decides what each child receives. A child that escapes with `setsid` is not tracked.
- Exit-code precedence is 130 > 1 > 3 > 0. Amended later: 130 also beats 2, so a failure before the run starts (a usage, validation or input error) with an interrupt received exits 130, since a person stopped rail whatever else went wrong.
- `trigger` is never available in `finally` (only in `on_error` / `on_needs_human`), so `finally` branches on `run.status == "interrupted"` (and, in the pipeline's `finally`, on `run.status` / `run.message` for the outcome).
