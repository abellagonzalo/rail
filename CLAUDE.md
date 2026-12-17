# rail

## Working an issue

- If your change makes a spec section, a `GLOSSARY.md` entry, an ADR's consequences or a doc comment wrong, fix it in the same PR. Don't leave it for a follow-up issue.
- Fix code-review findings on lines your PR adds or changes in the same PR. Only findings on code you didn't touch may be left out.

## Agent skills

### Issue tracker

Issues live in GitHub Issues on `abellagonzalo/rail`, driven via `gh api` (REST). See `docs/agents/issue-tracker.md`.

### Triage labels

Default five-role vocabulary (`needs-triage`, `needs-info`, `ready-for-agent`, `ready-for-human`, `wontfix`). See `docs/agents/triage-labels.md`.

### Domain docs

Single-context: `GLOSSARY.md` and `docs/adr/` at the repo root. See `docs/agents/domain.md`.
