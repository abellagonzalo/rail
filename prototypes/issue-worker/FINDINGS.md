# PROTOTYPE: issue-worker acceptance fixture

Throwaway prototype for the wayfinder ticket **Issue-worker acceptance fixture prototype** (#9).
rail does not exist yet, so nothing here runs end to end. The aim is to check, on paper, whether
the design decided so far can express the §9 issue-worker flow cleanly.

- `pipeline.yaml`: the issue-worker written against the decided design. `FRICTION:` comments mark the awkward spots.
- `bin/mock-claude`: a mock of `claude -p --output-format json`. Each call pops one behaviour from `$MOCK_PLAN`
  (`completed`, `needs-human`, `error`, `invalid-json`, `schema-mismatch`, `fatal`, `cli-error`, `hang`)
  and appends `{behaviour, resume, cwd, prompt}` to `$MOCK_CALLS`.
- `bin/pick-next-issue`, `create-worktree`, `remove-worktree`, `comment-issue`, `notify`: fakes that append
  to `$FAKE_SIDE_EFFECTS`. Switches: `FAKE_FAIL_COMMENT=1` (comment exits 1), `FAKE_HANG_REMOVE=1` (remove hangs).

Harness: `PATH=bin:$PATH`, scratch `--state-dir`, `--input repo=org/app --input queue_file=<tmp>/queue.json`.

## Acceptance matrix (draft)

Each row is one scenario: the starting queue, the mock plan, any switches, and the expected results.
`it` lists each iteration's `exit`. "Side effects" is the golden `$FAKE_SIDE_EFFECTS`, abbreviated.

| # | Scenario | Queue / plan / switch | Exit | Loop `exit`, `it` | Side effects / key assertions |
|---|---|---|---|---|---|
| A | Empty queue | `[]` / — | 0 | break; `[break]` | `remove_worktree` skipped; summary notify only |
| B | Happy path, two issues | `[11,12]` / completed×4 | 0 | break; `[end,end,break]` | 2× remove; `open_pr` calls resume `implement`'s session; `completed_count` 2 |
| C | Needs-human, then continue | `[11,12]` / needs-human, completed×2 | 0 | break; `[next_iteration,end,break]` | comment on #11 naming `implement`; remove runs in both iterations |
| D | Needs-human on the follow-up | `[11]` / completed, needs-human | 0 | break; `[next_iteration,break]` | `open_pr` resumed; `trigger.stage_id == open_pr`; `session_id` recorded on the needs-human result |
| E | Agent reports error | `[11,12]` / error, completed×2 | 0 | break; `[next_iteration,end,break]` | comment `(reported)`; `stop_on_quota` skipped |
| F | Fatal pattern (quota) | `[11,12]` / fatal | 1 | abort; `[abort]` | comment `(fatal_pattern)`; remove runs; **pipeline `on_error` NOT run**; `cap_reached` has no record; #12 left in the queue |
| G | CLI error | `[11]` / cli-error | 1 | abort; `[abort]` | as F with `cli_error`; message from `.result` ("Reached max turns") |
| H | Repair succeeds | `[11]` / invalid-json, completed×2 | 0 | break | call 2 is a **resume** repair of `mock-session-1` whose prompt is the repair block (golden); `implement.attempts` 2; 2 `stage_attempt` events |
| I | Repair exhausted | `[11,12]` / invalid-json, schema-mismatch, completed×2 | 0 | break; `[next_iteration,end,break]` | reason `invalid_output`; `output: null` |
| J | Hook failure | `[11]` / error + `FAKE_FAIL_COMMENT` | 1 | — (loop `reason: hook_failed`) | `then` not applied; loop `finally` still removes; **pipeline `on_error` notify runs** with `trigger.reason == hook_failed` |
| K | Timeout | `[11,12]` / hang, completed×2; short timeout | 0 | break | reason `timeout`; `stage_stop` `sigterm` (`cause: timeout`); `session_id: null` |
| L | First interrupt | `[11,12]` / hang; SIGINT once `implement` starts | 130 | interrupted | `on_error` skipped (no comment); remove + summary run; summary says `run=interrupted`; `interrupt_received` count 1; `state.signal` SIGINT |
| M | Second interrupt in `finally` | as L + `FAKE_HANG_REMOVE`; SIGINT again during remove | 130 | interrupted | remove SIGKILLed (`reason: interrupted`); summary has no record; `interrupt_received` count 2 |
| N | Iteration cap | 11 issues / completed×22 | 1 | max_iterations | `cap_reached` abort fires; pipeline `on_error` NOT run; summary runs |
| O | Deterministic stage keeps failing | queue file missing | 1 | max_iterations | `pick_issue` `exit_code` ×10, `comment_error` skipped ×10, then `cap_reached` abort (see finding 4) |
| P | Input error | no `--input repo` | 2 | — | no state dir; stderr lists every problem |

Every row also asserts the golden `events.jsonl` type sequence and the `state.json` shape, which the clock/random seam makes stable.

## Findings: points to react to

1. **Reading a stage that may not have run.** `finally` has to ask "did `create_worktree` run?". Under the strict-access patch that reads
   `stages?.create_worktree?.status == "completed"`. Here `?.` means "the key may be missing", which is not what `?.` means in JS or in expr-lang
   (there it means "the receiver may be nil"). Should rail settle on this spelling, or add a membership form such as `"create_worktree" in stages`
   or `has(stages.create_worktree)`? This affects `rail validate` too.
2. **The trigger's shape is not pinned.** The hooks need to know *which* stage triggered (`trigger.stage_id`). The decisions say `trigger` is
   "the stage result" (five keys); the baseline spec adds `stage_id`. Proposal: trigger = the stage result + `stage_id` (+ `iteration`?).
3. **An abort is silent at the pipeline level.** A quota failure aborts through `stop_on_quota`. Per ADR 0002 the pipeline's `on_error` does not run,
   and `trigger` is `null` in `finally`. The only trace of *why* is `stages.process_queue.message`. That is consistent with the ADR, but the pipeline
   has to report failures from `finally` instead of `on_error`. Accept this, or is the clean answer to put notification in `finally` (as this draft does)?
4. **`then: next_iteration` plus a persistent deterministic failure burns the whole cap** (row O). This is correct by the rules, but costly with agent stages.
   Leave it to the author (a `control` abort when `trigger.stage_id == "pick_issue"`), or does v1 need something like `max_consecutive_errors`?
5. **Timeouts can't be shortened for tests.** `timeout` is not templatable, so row K needs a fixture copy of the pipeline with `timeout: 2s`.
   Options: (a) the fixture keeps its own pipeline variants, (b) allow `${{ inputs.x }}` in `timeout`, (c) a test-only time-scale seam.
6. **The mock must be on `PATH`.** Profile `cmd` takes no `${{ }}`, so the profile can't point at a fixture path. Prepending `bin/` to `PATH` works
   (rail passes its environment through), and the same pipeline then runs for real with a `mock-claude → claude` swap. Acceptable?
7. **Black-box or in-process?** The rows want stable `events.jsonl` and run ids, but the clock/random seam is *internal* (ticket #8). Either the
   acceptance tests run the engine in-process with real runners and a fake clock, or the binary exposes a hidden test hook (env var). Which one?
8. **§9 wording versus this design.** §9 says "error / fatal pattern triggers `on_error` + `finally` + abort". With per-issue errors continuing
   (`next_iteration`) and only quota/CLI errors aborting through a control override, rows E and F split that line in two. Is that the intended reading?
9. **Smaller:** the pipeline's `finally` can only tell `running` from `interrupted` through `run.status`. It cannot tell success from an abort without
   reading the loop result. A `create_worktree` that errors after a partial `mkdir` is skipped by the `remove_worktree` guard, so the directory leaks
   (an authoring issue, not a rail one).

What reads well: the loop body is linear and short. `resume_session` is a single line. A control stage replacing `then` gives the
"continue on ordinary errors, stop on quota" policy without new syntax. The profile mirrors the researched `claude -p` contract one to one.
