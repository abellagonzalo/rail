# rail on rail: the issue-worker

`pipelines/issue-worker.yaml` is the reference pipeline of spec Appendix A, with
the Claude Code profile of Appendix B and real helpers from this directory in
place of the test fakes of spec §11.3 (same arguments and output contracts).

## What a run does

1. `setup` writes every open issue labelled `ready-for-agent` (oldest first) to
   `.rail/queue.json`.
2. For each issue, up to 10 per run: first `check-limits` reads the Claude
   subscription usage, and once either usage limit is nearly used up the loop
   stops there (see [Usage limits](#usage-limits)); then a git worktree at
   `.rail-worktrees/issue-<n>` on a fresh branch `rail/issue-<n>` from
   `origin/main`; a read-only `check_issue` agent session that reads the issue,
   its comments and the docs and replies needs-human (step 3) if the issue is
   not ready: open questions only the maintainer can answer, stale against main,
   already done, superseded or duplicate, blocked by an open issue, or already
   in flight (an open PR or remote branch); an `implement` session, resumed from
   it, that commits there; an `open_pr` session, resumed from it, that pushes
   and opens a PR (`Closes #<n>`) whose body lists the session's
   `Decisions to check` and what it `Noticed, not fixed`; then a comment linking the PR, removal of the
   `ready-for-agent` label, and GitHub auto-merge (squash) on the PR. The
   worktree is always removed; the branch stays until the PR merges.
   Then `find_followups`, resumed from the same session, picks at most one
   item from `Noticed, not fixed` to file, and usually none: only a defect
   outside the PR's diff (wrong behaviour, or docs contradicting the code)
   that no open issue tracks yet; related defects may share the one issue.
   `file-followups` files it as a new issue labelled `needs-triage`, with a
   footer linking the source issue and the PR, and adds a line naming the new
   issue to the PR body. If either
   stage fails or the agent asks for a human, the failure is posted on the
   source issue as `rail couldn't file follow-ups: <message>`, with no relabel;
   the PR is untouched.
3. needs-human: the agent's question is posted on the issue, which is relabelled
   `needs-info`; the next issue is picked up.
4. error: the failure is posted on the issue, which is relabelled `needs-triage`;
   a fatal pattern, a CLI error or a failing `pick_issue`/`create_worktree`
   aborts the run. Running out of usage or credit mid-stage (an exhausted
   pattern, `usage_exhausted`) is the run's fault, not the issue's: the issue
   keeps `ready-for-agent` and gets no comment, its issue result is
   `#<n> deferred (usage limit)`, and the loop stops there with a break, so the
   run still completes and the next run starts the issue afresh.
5. At the end of every run, `prune-merged-branches` deletes the local
   `rail/issue-<n>` branches whose PR has merged: those whose remote branch is
   gone, and those whose tip is the head of a merged PR, which catches the PRs
   merged earlier in the same run.
6. Then `summary` appends one line to `.rail/notifications.log`:
   `issue-worker <status>: <parts>`, the parts joined with `; `. They are the
   run's message, if any (a failed or aborted run, or the reason a usage limit
   stopped it), then one issue result per issue handled, in order:
   `#<n> → <pr_url>` once its PR is open, `#<n> needs-info` (step 3),
   `#<n> error (<stage>: <reason>)` or `#<n> deferred (usage limit)` (step 4);
   an issue whose PR opened before a later stage failed has both. Follow-up
   filing failures add no line. A completed run that handled no issue says
   `issue-worker completed: no ready-for-agent issues`. Each iteration appends
   its issue result with `record-result` to `.rail/results.log`, which `setup`
   empties first, so an earlier run's results never show up; a line that
   cannot be written is dropped with a warning and never fails the iteration.
   `summarize-results` builds the line from that file; if it cannot, the line
   says `issue-worker <status>: cannot build the summary; see rail status for
   this run` and the stage fails, rather than notifying an empty line. This is
   the only notification, failed runs included: the failing stage's id and reason are
   in the run's `events.jsonl` and `state.json` (`rail status <run_id>`).
7. Last, `update-main` fast-forwards the local `main` branch of the checkout
   the run was started from to `origin/main`, so the next run's pipeline and
   helpers, and the human, see what this run merged. With `main` checked out
   it runs `git merge --ff-only`, only on a clean tree; with another branch
   checked out it moves the `main` ref alone, leaving the working tree as is.
   Uncommitted changes, a diverged `main` or a failed fetch leave `main` as is
   with a warning; the run never fails on it. PRs whose auto-merge is still
   waiting on checks are not waited for. The `rail` binary is not rebuilt:
   `go install ./cmd/rail` again to pick up changes to rail itself. It runs
   last because it can change the helpers the stages before it call: a PR
   merged during the run may rename or edit them.

## Merging

`auto-merge` runs `gh pr merge --auto --squash`: the PR merges once the checks
required on `main` pass. With no branch protection on `main`, nothing is
required and the PR merges straight away, unreviewed. Require a CI check on
`main` (#22) before relying on this.

It needs two repository settings: "Allow auto-merge" and "Automatically delete
head branches" (`allow_auto_merge` and `delete_branch_on_merge`). The second
removes the remote branch on merge, a moment after the merge itself. A
branch whose remote is gone is pruned without asking GitHub; for the others,
`prune-merged-branches` asks GitHub whether a merged PR has the branch's tip as
its head, so the same run can prune what it merged.

## Usage limits

`check-limits <session_pct> <weekly_pct>` calls Claude's OAuth usage endpoint
(`GET https://api.anthropic.com/api/oauth/usage`, header
`anthropic-beta: oauth-2025-04-20`) with the access token from
`$CLAUDE_CONFIG_DIR/.credentials.json` (default `~/.claude/.credentials.json`;
no macOS keychain). It compares `five_hour.utilization` and
`seven_day.utilization` with the two thresholds, and also stops on a window
whose `locked_reason` is set. A window about to reset still stops the run.

The stop happens before the issue's worktree is created, once the 5-hour
session window is at or above `session_limit_pct` (default 90) or the weekly
window at or above `weekly_limit_pct` (default 95). The run still completes
(exit 0) and runs steps 5–7; the issue keeps its label for the next run, and
the notification line starts with the reason, e.g.
`issue-worker completed: session limit 92% ≥ 90%; #12 → <pr_url>`.

The endpoint is **undocumented** and may change or disappear without notice.
So `check-limits` fails open: with no credentials file, an expired token (it
never refreshes it, to leave the `claude` CLI's login alone), a network or
HTTP error, an unexpected reply or thresholds that are not numbers, it warns
on stderr and lets the issue go ahead. The `exhausted_patterns` on the claude
profile remain the backstop: a limit hit mid-stage stops the run and defers
the issue (step 4 above).

## Running it

From the repo root, with `rail`, `claude`, `gh` (authenticated, with push
access), `git`, `jq` and `curl` on `PATH`:

```sh
go install ./cmd/rail                      # or any build of this repo
rail validate pipelines/issue-worker.yaml
rail run pipelines/issue-worker.yaml       # inputs: repo, label, queue_file, worktree_root, results_file,
                                           #         session_limit_pct, weekly_limit_pct
rail status <run_id>
```

`--input label=<other>` works a different label. With a label no issue carries,
the run is a harmless smoke test (empty queue, exit 0).

The agents run with `--permission-mode=bypassPermissions`, so run this only
where unattended edits, pushes and GitHub writes are acceptable. Claude Code
refuses that mode as root; in a container that is a disposable sandbox, run
`IS_SANDBOX=1 rail run …`.

Exit codes: 0 queue drained, 1 aborted or failed, 3 needs-human, 130 interrupted.
