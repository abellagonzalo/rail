# Issue tracker: GitHub

Issues and specs for this repo live as GitHub issues on `abellagonzalo/rail`.

Use `gh api` (REST) for every operation. Some environments this repo is worked from (Claude Code on the web) refuse GraphQL-backed porcelain such as `gh issue …` and `gh pr …`, and the installed `gh` may be older than the `--parent` / `--add-sub-issue` flags. The REST forms below work everywhere.

`R=repos/abellagonzalo/rail` in the snippets below.

## Conventions

- **Create an issue**: `gh api $R/issues -f title="..." -f body="$(cat body.md)" -f 'labels[]=...'`. Write multi-line bodies to a file first. The response's `.number` is the issue number, and `.id` is the **database id** used by sub-issues and dependencies.
- **Read an issue**: `gh api $R/issues/<n> --jq '{number,title,body,state,labels:[.labels[].name],assignees:[.assignees[].login]}'`, plus comments: `gh api $R/issues/<n>/comments --jq '.[].body'`.
- **List issues**: `gh api "$R/issues?state=open&labels=<label>&per_page=100&page=1"`. Page with `page=N`; don't rely on `--paginate`. Filter out PRs with `select(.pull_request|not)`.
- **Database id of an issue**: `gh api $R/issues/<n> --jq .id`
- **Make an issue a sub-issue of a parent**: `gh api --method POST $R/issues/<parent>/sub_issues -F sub_issue_id=<child-db-id>`. List them with `gh api $R/issues/<parent>/sub_issues`.
- **Comment on an issue**: `gh api $R/issues/<n>/comments -f body="..."`
- **Apply / remove labels**: `gh api $R/issues/<n>/labels -f 'labels[]=...'` / `gh api --method DELETE $R/issues/<n>/labels/<label>`
- **Assign**: `gh api $R/issues/<n>/assignees -f 'assignees[]=<login>'`
- **Close**: comment first, then `gh api --method PATCH $R/issues/<n> -f state=closed`
- **Edit body**: `gh api --method PATCH $R/issues/<n> -f body="$(cat body.md)"`

## Pull requests as a triage surface

**PRs as a request surface: no.** _(Set to `yes` if this repo treats external PRs as feature requests; `/triage` reads this flag.)_

GitHub shares one number space across issues and PRs, so a bare `#42` may be either. An issue's REST payload carries a `pull_request` key when it is actually a PR.

## When a skill says "publish to the issue tracker"

Create a GitHub issue.

## When a skill says "fetch the relevant ticket"

Read it as in **Read an issue** above.

## Wayfinding operations

Used by `/wayfinder`. The **map** is a single issue with **child** issues (sub-issues) as tickets.

- **Map**: a single issue labelled `wayfinder:map`, holding the Destination / Notes / Decisions-so-far / Not-yet-specified / Out-of-scope body.
- **Child ticket**: an issue linked to the map as a GitHub sub-issue (see above), labelled `wayfinder:<type>` (`research`/`prototype`/`grilling`/`task`). Once claimed, it is assigned to the driving dev.
- **Blocking**: GitHub's **native issue dependencies**. Add an edge with `gh api --method POST $R/issues/<child>/dependencies/blocked_by -F issue_id=<blocker-db-id>`. GitHub reports `issue_dependencies_summary.blocked_by` (open blockers only, the live gate) on the issue payload. If dependencies are unavailable, fall back to a `Blocked by: #<n>, #<n>` line at the top of the child body. A ticket is unblocked when every blocker is closed.
- **Frontier query**: list the map's sub-issues (`gh api $R/issues/<map>/sub_issues`), keep the open ones with no assignee and `issue_dependencies_summary.blocked_by == 0`. The first in sub-issue order wins.
- **Claim**: assign the ticket to the driving dev (`abellagonzalo`). This is the session's first write.
- **Resolve**: post the answer as a comment, close the issue, then append a context pointer (gist + link) to the map's Decisions-so-far.
