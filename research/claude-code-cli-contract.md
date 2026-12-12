# Claude Code CLI contract for rail agent profiles

Research for [#2](https://github.com/abellagonzalo/rail/issues/2) (map: #1). The question: what does `claude -p` (headless/print mode) emit and accept, and are the `agents:` profile fields in [spec v1 §3/§6](../docs/spec/v1.md) enough to drive it?

Verified against Claude Code **2.1.346** (`claude --help`, run locally on 2026-12-12) and the official docs at code.claude.com. Sources:

- [H] https://code.claude.com/docs/en/headless
- [C] https://code.claude.com/docs/en/cli-reference
- [S] https://code.claude.com/docs/en/agent-sdk/structured-outputs
- [SE] https://code.claude.com/docs/en/agent-sdk/sessions
- [L] https://code.claude.com/docs/en/agent-sdk/agent-loop
- [E] https://code.claude.com/docs/en/errors. Only part of this page was read verbatim; the strings taken from it are marked *(partial read)*.
- [HELP] `claude --help` output for v2.1.346

Anything not traceable to one of these sources is marked **UNVERIFIED**.

## 1. Output shape: `--output-format json`

- `-p --output-format json` prints a single JSON object to stdout: "structured JSON with result, session ID, and metadata" [H]. The choices are `text` (the default), `json` and `stream-json` [HELP].
- **Final text**: `.result`. The docs example uses `jq -r '.result'` [H]. `result` is only present on the `success` subtype [L].
- **Session id**: `.session_id`. The docs example is `session_id=$(claude -p "Start a review" --output-format json | jq -r '.session_id')` [H]. Every result subtype carries `session_id`, `total_cost_usd`, `usage` and `num_turns` [L].
- **Other metadata**: `subtype`, `is_error`, `stop_reason`, `total_cost_usd`, a per-model cost breakdown and `usage` [H][L][S].
- **Result subtypes**:
  - `success`
  - `error_max_turns`
  - `error_max_budget_usd`
  - `error_during_execution`
  - `error_max_structured_output_retries`

  These subtypes are documented as the SDK `ResultMessage` [L][S]. The docs treat that message as the same one the CLI emits, but **UNVERIFIED**: no full literal CLI JSON object is shown in the docs, and the docs never state `type: "result"` for json mode.
- `stream-json` is NDJSON. The events are `system` (subtype `init` first, plus `api_retry` and hook events), `assistant`, `user`, optional `stream_event` and a final `result` event. "A message such as a task notification can follow a result", so select the result by `type` [H]. All documented examples add `--verbose` to `stream-json`; whether it is mandatory is **UNVERIFIED**. rail does not need `stream-json`. Plain `json` is enough, because rail captures stdout whole.

## 2. Native structured output: `--json-schema`

- `--json-schema <schema>` gives "validated JSON output matching a JSON Schema after the agent completes its workflow (print mode only)" [C][HELP]. The schema is passed inline as a JSON string.
- The validated payload sits in **`.structured_output`** of the json result, next to the session id and usage metadata [H]. The docs example is `| jq '.structured_output'`.
- Claude Code validates the output itself and re-prompts on a mismatch. Each attempt is a `StructuredOutput` tool call [S]. If no valid output remains after the retries, the subtype is `error_max_structured_output_retries` [S]. The retry count is not documented.
- If the run ends without valid output (for example, Claude declines), there is **no `structured_output` field**. If `is_error` is true, any `structured_output` value must not be used [S].
- If the schema itself is invalid, Claude Code prints `Error: --json-schema is not a valid JSON Schema` and exits non-zero before the run starts [S].
- **Consequence for rail**: prompt-injected schemas are unnecessary for Claude. Pass the merged envelope schema as `--json-schema '{{schema}}'` and extract `.structured_output`.

## 3. Resume

- `-r, --resume [value]` resumes by session ID or name [HELP][C]. It works headless: `claude -p --resume "$session_id" "..."` [H]. Claude Code finds a session by its ID in any project on the machine [H], so `cwd` does not need to match.
- **Session id after resume**: it is the **same id**. `--fork-session` is documented as "create a new session ID instead of reusing the original" [HELP][C], which implies that a plain resume reuses the id. The docs never state this directly for `-p`, so read `.session_id` from every call anyway.
- `-c, --continue` resumes the most recent conversation in the cwd, `-p` sessions included [C]. rail should not use it: it is ambiguous when stages share a worktree.
- `--session-id <uuid>` presets the id of a **new** session [HELP]. rail could generate the UUID itself and skip `session_id_path` entirely.
- On a resumed run, `total_cost_usd` reports the whole conversation's total, including spend from earlier runs [H]. Cost accounting must not sum it across a stage and its repair retries.
- `--no-session-persistence` makes a session non-resumable [HELP]. Never put it in a profile that has a `resume_cmd`.

## 4. Prompt via stdin

- "Non-interactive mode reads stdin" [H]. Example: `cat build-error.txt | claude -p 'explain…'`. The errors page lists `Input must be provided either through stdin or as a prompt argument when using --print` [E] *(partial read)*, which confirms that `claude -p` with **no prompt argument** takes the whole prompt from stdin.
- Piped stdin is capped at **10 MB**. Above that, Claude Code exits non-zero with an error [H].
- The CLI documents no limit on argument length. The OS limit applies: on Linux, one argv string is capped at `MAX_ARG_STRLEN` = 128 KiB, and `ARG_MAX` is 2 MiB on this host (`getconf ARG_MAX`). This is kernel behaviour, not something the Claude docs state. Rendered prompts with embedded context can hit 128 KiB, so **`prompt_via: stdin` is the safe default for Claude**. The `--json-schema` argument stays in argv, but schemas are small.

## 5. Exit codes and failure text (candidate `fatal_patterns`)

- Exit codes: 0 on success and non-zero on failure. Invalid flags are reported on **stderr** before the run starts. Failures during the run, such as missing authentication, are "**printed as the result on stdout**" [H]. Specific non-zero values beyond 143 (SIGTERM) are not documented.
- Error strings, all *(partial read)* of [E]:
  - Usage and rate limits: `You've hit your session limit`, `You've hit your weekly limit`, `Server is temporarily limiting requests`, `Request rejected (429)`, `Credit balance is too low`.
  - Auth: `Not logged in · Please run /login`, `Invalid API key`, `API Error: 401`, `Login expired · Please run /login`, `Your Claude session has expired`.
  - A 529 (overloaded) is not a usage limit. Claude Code retries it internally (`Retrying in Ns · attempt x/y`).
- In `stream-json`, the `system/api_retry` events carry an `error` category: `authentication_failed`, `billing_error`, `rate_limit` or `overloaded` [H].
- Whether these messages arrive as an `is_error: true` result on stdout or as plain stderr text is **UNVERIFIED** for each case. Match both streams, as spec v1 already does.
- **Caveat**: stdout also carries the model's own text. A broad pattern such as `rate limit` can match a legitimate answer that talks about rate limiting. Anchor the patterns on the exact CLI phrases.

## 6. Timeout and SIGTERM

- SIGTERM makes `claude -p` exit with **code 143**. It "terminates the process tree of any Bash command that is still running", runs `SessionEnd` hooks, and starts no new tool call or model request. The in-progress turn is left unfinished, and **no result is recorded** for it, so stdout has no result JSON [H].
- SIGINT, sent before stopping the process, ends the turn instead of abandoning it [H]. `CLAUDE_CODE_RESUME_INTERRUPTED_TURN=1` lets a later `--resume` continue an interrupted turn [H].
- After the turn ends, `-p` can **wait up to 10 minutes for background work** (background tasks and subagents) before it exits. `CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS` changes that cap [H]. This wait counts against a stage `timeout`.
- Bash tool commands are bounded separately by `BASH_DEFAULT_TIMEOUT_MS` [H].
- Children outside the Bash tool's process tree (for example, MCP servers or anything a hook spawned) are not covered by the docs, so whether they survive is **UNVERIFIED**. rail should start the agent in its own process group, then send SIGTERM to the group, wait a grace period, and send SIGKILL.

## 7. Other headless-relevant flags

- `--max-turns`: on hit, the subtype is `error_max_turns` and there is no `result` [C][L].
- `--max-budget-usd`: on hit, the subtype is `error_max_budget_usd` [HELP][C].
- `--permission-mode <mode>` takes `acceptEdits`, `auto`, `bypassPermissions`, `manual`, `dontAsk` or `plan`.
- `--permission-prompts none` auto-denies anything that would prompt [HELP]. An unattended stage needs a non-interactive permission setup.
- `--bare` skips hooks, CLAUDE.md discovery and plugins, and its auth is **only** `ANTHROPIC_API_KEY` or `apiKeyHelper` [HELP]. Don't use it if the user's workflow relies on CLAUDE.md or skills such as `/implement`.
- The workspace trust dialog is skipped in `-p` mode [HELP].

## Example `agents.claude` profile

```yaml
agents:
  claude:
    cmd:
      - claude
      - -p
      - --output-format=json
      - --json-schema={{schema}}
      - --permission-mode=bypassPermissions   # or acceptEdits + --allowedTools; must not block on prompts
      - --max-turns=200
    resume_cmd:
      - claude
      - -p
      - --output-format=json
      - --json-schema={{schema}}
      - --permission-mode=bypassPermissions
      - --max-turns=200
      - --resume={{session_id}}
    prompt_via: stdin                 # avoids the 128 KiB per-argv-string Linux limit
    inject_schema_in_prompt: false    # native --json-schema validates and retries itself
    extract_path: .structured_output  # absent on refusal or error results
    session_id_path: .session_id      # same id comes back on resume
    fatal_patterns:
      - "You've hit your (session|weekly) limit"
      - "Credit balance is too low"
      - "Not logged in"
      - "Invalid API key"
      - "Login expired"
      - "Your Claude session has expired"
      - "API Error: 401"
    max_repair_retries: 1
```

`{{schema}}` must be substituted as compact JSON inside a single argv element. No shell is involved, so no quoting is needed.

## Field verdicts

| Field | Verdict |
|---|---|
| `cmd` | Sufficient. |
| `resume_cmd` | Sufficient. It is `cmd` plus `--resume {{session_id}}`. It could be derived as `cmd + resume_args`, but that is cosmetic. |
| `prompt_via` | Needed. Use `stdin` for Claude. |
| `inject_schema_in_prompt` | Unnecessary for Claude, which has native `--json-schema`. Keep it for agents without native schema support. |
| `extract_path` | Sufficient: `.structured_output`. |
| `session_id_path` | Sufficient: `.session_id`. Alternative: rail mints a UUID and passes `--session-id`, which makes this field optional. |
| `fatal_patterns` | Sufficient, but too blunt over stdout, because it can match model prose. Consider scoping the patterns to stderr plus the extracted error text. |
| `max_repair_retries` | Still useful when `structured_output` is missing. It is partly redundant with Claude's internal schema retries. |

### Missing (proposed)

1. **Error detection from the wrapper JSON** (`error_path` or similar, for example `.is_error`, or `.subtype != "success"`). Today a refusal, `error_max_turns` or an auth failure shows up only as "`extract_path` missing", and that triggers a pointless repair retry. A structured error check is more precise than regexes over stdout.
2. **Non-zero exit with valid JSON on stdout.** AgentRunner must parse stdout even when the exit code is non-zero, because in-run failures are printed as the result on stdout. This is a protocol rule, not a profile field, but spec §6 does not state it.
3. **Termination policy.** Use a process group, SIGTERM (optionally SIGINT first, for a clean turn end), a grace period, then SIGKILL. Expect exit 143 with no result JSON. A per-profile `stop_signal` / `stop_grace` setting is optional; a protocol default is probably enough.
4. **Per-profile `env`** (optional). It would carry `CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS` and `ANTHROPIC_API_KEY` without repeating them on every stage. Stage `env` already exists, so this is a convenience.

No field is outright unnecessary. `inject_schema_in_prompt` is unnecessary only for Claude.
