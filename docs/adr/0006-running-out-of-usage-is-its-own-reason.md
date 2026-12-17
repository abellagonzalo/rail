# Running out of usage is its own reason, not a fatal pattern

An agent's CLI can fail because the account has run out of usage or credit (Claude Code's `You've hit your 5-hour limit · resets 7:30pm (UTC)`). Before, a pipeline caught this with `fatal_patterns`, or, once the wording changed, as a plain `cli_error`. Both reasons also cover failures that need a person: a lost login, a bad API key, an agent stuck on the work. A pipeline could not tell them apart. So the issue-worker blamed the issue: it posted the error on the issue and swapped `ready-for-agent` for `needs-triage`, and a person had to relabel an issue that had nothing wrong with it (#197, issue #232).

We added a second pattern list, `exhausted_patterns`. A profile's exhausted patterns are checked before its fatal patterns, by the same rule (stderr always; stdout only when the run failed). A match ends the stage with `reason: usage_exhausted` and no repair retry. The message is the agent's own words, which usually say when usage resets. A pipeline can then branch on the reason: the issue-worker leaves the issue `ready-for-agent`, posts no comment, records it as `deferred (usage limit)` and stops the loop with a `break`, the same way it stops before an issue when `check_limits` sees usage nearly gone. The run completes, so `issue-worker failed` means a real failure.

## Considered Options

- **Branch on `trigger.message` in the pipeline**, matching the usage regexes again in an `if:`: rejected; each regex would live in two places, and the engine would still report the failure as `fatal_pattern` or `cli_error`.
- **Treat every `fatal_pattern` as not the work's fault**: rejected; a lost login or a bad key needs a person, and should stop the run as a failure.
- **Treat every failure that stops the run as not the work's fault**, `cli_error` included: rejected; a CLI error can come from the work, such as an agent that hits its turn limit on one issue.
- **Resume the interrupted session next run**: rejected for now; it would need the session id kept across runs. The next run starts the issue afresh from `origin/main`.

## Consequences

- Profiles should move their usage and credit patterns from `fatal_patterns` to `exhausted_patterns`; nothing moves them automatically.
- A pattern in both lists is reported as `usage_exhausted`.
- The half-finished work of an interrupted stage is discarded.
