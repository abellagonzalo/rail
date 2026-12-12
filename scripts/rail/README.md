# rail on rail: the issue-worker

`pipelines/issue-worker.yaml` is the reference pipeline of spec Appendix A, with
the Claude Code profile of Appendix B and real helpers from this directory in
place of the test fakes of spec §11.3 (same arguments and output contracts).

## What a run does

1. `setup` writes every open issue labelled `ready-for-agent` (oldest first) to
   `.rail/queue.json`.
2. For each issue, up to 10 per run: a git worktree at `.rail-worktrees/issue-<n>`
   on a fresh branch `rail/issue-<n>` from `origin/main`; an `implement` agent
   session that commits there; an `open_pr` session, resumed from it, that pushes
   and opens a PR (`Closes #<n>`); then a comment linking the PR and removal of
   the `ready-for-agent` label. The worktree is always removed; the branch stays.
3. needs-human: the agent's question is posted on the issue, which is relabelled
   `needs-info`; the next issue is picked up.
4. error: the failure is posted on the issue, which is relabelled `needs-triage`;
   a fatal pattern, a CLI error or a failing `pick_issue`/`create_worktree`
   aborts the run.
5. The outcome is appended to `.rail/notifications.log`.

## Running it

From the repo root, with `rail`, `claude`, `gh` (authenticated, with push
access), `git` and `jq` on `PATH`:

```sh
go install ./cmd/rail                      # or any build of this repo
rail validate pipelines/issue-worker.yaml
rail run pipelines/issue-worker.yaml       # inputs: repo, label, queue_file, worktree_root
rail status <run_id>
```

`--input label=<other>` works a different label. With a label no issue carries,
the run is a harmless smoke test (empty queue, exit 0).

The agents run with `--permission-mode=bypassPermissions`, so run this only
where unattended edits, pushes and GitHub writes are acceptable. Claude Code
refuses that mode as root outside a sandbox.

Exit codes: 0 queue drained, 1 aborted or failed, 3 needs-human, 130 interrupted.
