# Expression evaluator and JSON selector library

Research for [#4](https://github.com/abellagonzalo/rail/issues/4) (map: [#1](https://github.com/abellagonzalo/rail/issues/1)). Spec baseline: `docs/spec/v1.md` §3 (`extract_path`, `session_id_path`), §4 (context, `${{ }}` templating, `if` predicates), §6 (AgentRunner extract and validate).

## TL;DR

- **Evaluator: `github.com/expr-lang/expr`** (v1.18.2, MIT), with a small AST patch that makes map member access strict. It has `?.`, `??` and `in`. Its `&&`/`||` short-circuit left to right. Runtime errors carry a position and a caret. It needs nothing outside the Go standard library. Use the same compiled-expression path for `if` and for each `${{ }}` hole.
- **Selector: `github.com/itchyny/gojq`** (v0.12.20, MIT), behind a wrapper that requires exactly one non-null result. jq is the syntax that agent CLI docs already use. `fromjson` handles JSON embedded in a string. The library is sandboxed by default: `env`/`$ENV` are empty, `input` is disabled and there is no module loader. It adds one small dependency.
- **Main caveat:** neither library gives rail's semantics out of the box. expr returns `nil` for a missing map key, so rail must patch it. gojq returns `null` for a missing key, so rail must wrap it. CEL fails on a missing key by default, but its `&&`/`||` *absorb* errors. Under CEL, a typo like `stages.typo.x || true` evaluates to `true` without complaint. That is a worse fit for the "no silent coercion" rule than patching expr.

Claims marked **[ran]** were checked with throwaway programs (Go 1.26.8, linux/arm64) against expr v1.18.2, cel-go v0.33.4 (`cel.dev/cel-go`) and gojq v0.12.20. Output is reproduced below. Everything else cites the source it comes from.

## What rail needs (from spec v1)

| Need | Source in spec |
|---|---|
| Missing referenced key fails the stage (`status: error`), no empty-string coercion | §4 Templating |
| `&&`, `||`, `!`, comparisons, `in`, "safe null checks" | §4 Predicates |
| Sandboxed, no side effects | §4 Predicates |
| Static checking for `rail validate` | §2 / ticket |
| Select a payload and a session id from raw CLI stdout JSON | §3 agents, §6 step 6 |

## Evaluator comparison

| | expr-lang/expr v1.18.2 | cel-go v0.33.4 |
|---|---|---|
| Licence / deps | MIT; no non-stdlib deps (`go list -deps`) **[ran]** | Apache-2.0; pulls protobuf, genproto, antlr4, x/exp, yaml **[ran]** |
| Module path | `github.com/expr-lang/expr` | **moved**: `cel.dev/cel-go` from v0.32.0; repo now `github.com/cel-expr/cel-go` ([README](https://github.com/cel-expr/cel-go#readme), "Module paths" section). `go get github.com/google/cel-go@latest` fails with a path mismatch **[ran]** |
| Maintenance | release 2026-12-10, ~8.1k stars | release v0.33.4 2026-11-17, ~3.2k stars (Google, CEL spec) |
| Missing map key | `nil`, no error (`object.unknown // nil (no error)`, [docs/environment.md](https://github.com/expr-lang/expr/blob/master/docs/environment.md)); `runtime.Fetch` returns the zero value **[ran]** | error `no such key: nmber` ([langdef `no_such_field`](https://github.com/cel-expr/cel-spec/blob/master/doc/langdef.md)) **[ran]** |
| Unknown top-level variable | compile error `unknown name inputz` **[ran]** | compile error `undeclared reference to 'inputz' (did you mean 'inputs'?)` **[ran]** |
| Null-safe navigation | `a?.b`, `a ?? b` ([language-definition: Optional chaining / Nil coalescing](https://github.com/expr-lang/expr/blob/master/docs/language-definition.md)) | `has(a.b)`; with `cel.OptionalTypes()`: `a.?b.?c.orValue(x)` **[ran]** |
| `in` | lists and map keys **[ran]** | lists and map keys **[ran]** |
| `&&` / `||` on error | left-to-right short-circuit; error propagates **[ran]** | **commutative and error-absorbing**: "if that evaluation produces a runtime error, it will be ignored" ([langdef, Logical Operators](https://github.com/cel-expr/cel-spec/blob/master/doc/langdef.md#logical-operators)). `stages.nope.x || true` → `true`, `stages.nope.x && false` → `false` **[ran]** |
| Runtime error quality | message plus line:col plus caret snippet **[ran]** | bare `no such key: nope`, `no such overload`; no position **[ran]** |
| Compile-time typing | `expr.AsBool()` rejects `1 + 2`; for `map[string]any` values the type is `any`, so it is not checked **[ran]** | full gradual type checker; `env.HOME + 1` is rejected at compile time when `env` is declared `map(string,string)`; `dyn` values are unchecked **[ran]** |
| Sandboxing | "Side effects free", "Memory safe" ([getting-started](https://github.com/expr-lang/expr/blob/master/docs/getting-started.md)); `MaxNodes`, memory budget, `DisableBuiltin` | "non-Turing complete", "thread-safe and side-effect free" ([README](https://github.com/cel-expr/cel-go#readme)); cost estimation and limits |
| JSON helpers | `fromJSON`, `toJSON` built in ([language-definition](https://github.com/expr-lang/expr/blob/master/docs/language-definition.md)) | none in core |

### Why expr over CEL, despite CEL's strict default

1. **Error absorption defeats strictness in predicates.** In rail, predicates are mostly `&&`/`||` chains over `stages.<id>.output.*`. CEL is specified so that a misspelt stage id on one side of `||` can vanish. expr with the patch below always surfaces the error.
2. **`?.` / `??` match the spec wording** ("safe null checks") and GitHub-Actions-style intuition. CEL's `.?x.orValue()` is less familiar.
3. **Errors are actionable**: expr gives `missing key "nmber" (1:20)` with a caret. CEL gives `no such key: nmber` and nothing else.
4. **Footprint**: expr has zero deps. CEL pulls protobuf and genproto into a CLI that does not otherwise need them.
5. **CEL's type checker does not help much here.** `stages.*.output` is arbitrary JSON (`dyn`) in both libraries. The check rail most needs in `rail validate` is "does `stages.<id>` name a stage that runs earlier in scope?" Neither library knows that. rail has to walk the AST itself, and both expose an AST for it (expr `ast.Walk`, CEL `cel.Ast`).

### Strict missing-key behaviour with expr (sketch, **[ran]**)

The patch rewrites every non-optional member access `x.k` / `x[k]` into `strictGet(x, k)`. That call fails on an absent key, an out-of-range index or a null receiver. Optional accesses (`x?.k`) are left alone, so `?.` means "tolerate missing or null here and only here".

```go
type strictMember struct{}

func (strictMember) Visit(node *ast.Node) {
	m, ok := (*node).(*ast.MemberNode)
	if !ok || m.Optional || m.Method {
		return
	}
	ast.Patch(node, &ast.CallNode{
		Callee:    &ast.IdentifierNode{Value: "strictGet"},
		Arguments: []ast.Node{m.Node, m.Property},
	})
}

var strictGet = expr.Function("strictGet", func(p ...any) (any, error) {
	switch o := p[0].(type) {
	case map[string]any:
		k, _ := p[1].(string)
		if v, ok := o[k]; ok {
			return v, nil
		}
		return nil, fmt.Errorf("missing key %q", k)
	case []any:
		if i, ok := p[1].(int); ok && i >= 0 && i < len(o) {
			return o[i], nil
		}
		return nil, fmt.Errorf("index %v out of range", p[1])
	case nil:
		return nil, fmt.Errorf("cannot read %v of null", p[1])
	}
	return nil, fmt.Errorf("cannot index %T with %v", p[0], p[1])
})

prog, err := expr.Compile(src,
	expr.Env(ctx),            // map[string]any{"inputs":..., "env":..., "loop":..., "stages":..., "trigger":...}
	strictGet,
	expr.Patch(strictMember{}),
	expr.Optimize(false),     // see caveat below
	// predicates only: expr.AsBool()
)
```

Observed results (context `stages.pick = {status: completed, output: {found: true, number: 7, labels: ["bug"]}, session_id: null}`):

| Expression | default expr | strict expr | CEL |
|---|---|---|---|
| `stages.pick.output.number` | `7` | `7` | `7` |
| `stages.pick.output.nmber` | `nil` (silent) | `missing key "nmber" (1:20)` | `no such key: nmber` |
| `stages.nope.output.x` | `cannot fetch output from <nil>` | `missing key "nope" (1:8)` | `no such key: nope` |
| `stages?.nope?.output ?? "dflt"` | `"dflt"` | `"dflt"` | n/a (`stages.?nope.?output.orValue("dflt")` → `dflt`) |
| `stages.pick.output?.nmber` | `nil` | `nil` | `stages.pick.?output.?nmber.hasValue()` → `false` |
| `stages.nope?.output` | `nil` | `missing key "nope"` (`?.` guards `.output`, not `.nope`) | – |
| `stages.pick.session_id == nil` | `true` | `true` | `== null` → `true` |
| `"bug" in stages.pick.output.labels` / `"pick" in stages` | `true` | `true` | `true` |
| `stages.nope.x \|\| true` | – | error | **`true`** |
| `stages.nope.x && false` | – | error with `Optimize(false)`; **`false` with the optimizer on** | **`false`** |

Caveats:

- **Optimizer.** expr's default optimizer folds `X && false` to `false` before the patched call runs **[ran]**. Compile with `expr.Optimize(false)`. Predicates are tiny, so the cost is negligible.
- **Pin the patch with a unit test.** It relies on `ast.MemberNode` and `ast.Patch`, which are public API but deeper than everyday use. Pin the expr version and keep a test of the table above.
- **Templates** (`${{ … }}`) compile each hole with the same options and no `AsBool`. Render strings raw and everything else as compact JSON (§4). A `nil` result still needs a defined rendering; see "Implications" below.
- **Delimiters.** The hole scanner must not stop at a `}}` that is inside a string or a map literal (`${{ {a: {b: 1}} }}`). Simplest rule: scan for `}}` outside string literals, and forbid map literals in templates.

## Selector comparison (`extract_path`, `session_id_path`)

Real input shape: Claude Code `-p --output-format json` emits one object. The text answer is in `result` (a string, which may itself be JSON), the id is in `session_id`, and with `--json-schema` the object is in `structured_output`. `structured_output` is absent if the run ends without valid structured output. The docs show `jq -r '.result'`, `jq '.structured_output'` and `jq -r '.session_id'` ([Run Claude Code programmatically](https://code.claude.com/docs/en/headless)). `stream-json` is newline-delimited, and the docs filter it with `jq 'select(.type == …)'`.

| | gojq | JSONPath (RFC 9535: `theory/jsonpath`; `ohler55/ojg/jp`; `PaesslerAG/jsonpath`) | Reuse expr |
|---|---|---|---|
| Familiarity | jq, as used in agent CLI docs | `$.result`; less common in CLI docs | rail-specific |
| JSON-in-a-string | `.result \| fromjson` **[ran]** | not possible (no functions to parse strings) | `fromJSON(result).output` (builtin) |
| Missing key | `null`, no error (jq semantics) **[ran]**, so the wrapper rejects null | empty node list; wrapper needed | strict via the same patch |
| Multiple results | iterator; wrapper rejects more than one **[ran]** | node list | single value |
| Sandbox | env/`$ENV` empty unless `WithEnvironLoader`; `input(s)` disabled unless `WithInputIter`; modules off unless `WithModuleLoader` ([README, "Usage as a library"](https://github.com/itchyny/gojq#usage-as-a-library)) **[ran]** | n/a | as evaluator |
| Non-termination | jq is Turing-complete (`repeat`); `RunWithContext` honours a deadline **[ran]** | terminates | terminates |
| Errors | precise: `fromjson cannot be applied to "abc-123": invalid character 'a'…`, `expected an object but got: string (…)` **[ran]** | varies by library | positioned |
| Footprint | library deps: `itchyny/timefmt-go` only **[ran]**; MIT; release 2026-11-01 | ojg MIT, active; theory/jsonpath MIT, small project; PaesslerAG last release 2019 | none extra |
| JSONL (stream-json) | possible via `WithInputIter` + `inputs` | no | no |

**Recommendation: gojq.** JSONPath cannot express the main real case (a JSON payload inside a string field). Reusing expr would work, but it means inventing a selector dialect where users will copy jq from the CLI's own docs. It also cannot address a top-level array without extra binding. Keep it as the fallback if one-language-only becomes a hard requirement.

### Strict selector wrapper (sketch, **[ran]**)

```go
// Select runs a jq selector and demands exactly one non-null result.
func Select(ctx context.Context, sel string, doc any) (any, error) {
	q, err := gojq.Parse(sel)
	if err != nil {
		return nil, fmt.Errorf("invalid selector %q: %w", sel, err)
	}
	code, err := gojq.Compile(q) // no env, no input(s), no modules
	if err != nil {
		return nil, fmt.Errorf("invalid selector %q: %w", sel, err)
	}
	it := code.RunWithContext(ctx, doc)
	v, ok := it.Next()
	if !ok {
		return nil, fmt.Errorf("selector %q produced no value", sel)
	}
	if err, isErr := v.(error); isErr {
		return nil, fmt.Errorf("selector %q: %w", sel, err)
	}
	if _, more := it.Next(); more {
		return nil, fmt.Errorf("selector %q produced more than one value", sel)
	}
	if v == nil {
		return nil, fmt.Errorf("selector %q selected null (missing key?)", sel)
	}
	return v, nil
}
```

Observed against `{"session_id":"abc-123","result":"{\"status\":\"completed\",…}"}`:

```
.session_id                          => abc-123
.result | fromjson                   => map[message:ok output:map[summary:done] status:completed]
.reslt                               ERR: selector ".reslt" selected null (missing key?)
.reslt | fromjson                    ERR: fromjson cannot be applied to: null
.result.x                            ERR: expected an object but got: string ("{\"status\":\"completed\ ...")
env.HOME / $ENV.HOME                 ERR: selected null   (environment not exposed)
input                                ERR: input(s)/0 is not allowed
.[]                                  ERR: produced more than one value
last(repeat(1))                      ERR: context deadline exceeded (200ms)
.result |                            ERR: invalid selector: unexpected EOF
```

`gojq.Parse` and `Compile` errors can be reported by `rail validate` before anything runs.

## Implications for other tickets

- **Context vocabulary / scoping (#3)**
  - Define *missing* versus *present-but-null*. With the recommended semantics, `stages.x.session_id` (null) is fine, but `stages.x` where `x` never ran is an error unless written `stages?.x`.
  - Decide what a **skipped** stage contributes (`status: skipped`, `output: {}`?). That decides whether `stages.skipped.output.foo` errors.
  - Decide how a **null template value** renders (error? empty string? `null`?).
  - Confirm that the strict rule also applies to **predicates**. §4 states it only for templates.
  - Inside a loop, `stages` resets each iteration, so referring to a previous iteration's stage is a missing-key error.
- **Execution-semantics gaps (#5)**
  - Specify what happens when **`if` evaluation errors** (missing key, type mismatch). Presumably the stage gets `status: error` and on_error routing; §5 only covers true and false.
  - `extract_path` assumes a single JSON document. `stream-json` / JSONL stdout needs either a rule (last line? slurp?) or an explicit "single JSON document only".
  - A `null` / absent `session_id_path` result: error or "no session"? The §4 shape allows `session_id: null`.
  - Claude's `structured_output` is absent on failure, so the wrapper's "selected null" error should flow into the §6 repair-retry path.
- **`rail validate`**: stage-reference checking is a custom AST walk (expr `ast.Walk`), whichever library is chosen. Selectors can be pre-compiled with `gojq.Parse`/`Compile`.

## Sources

- expr: [README](https://github.com/expr-lang/expr), [docs/language-definition.md](https://github.com/expr-lang/expr/blob/master/docs/language-definition.md), [docs/environment.md](https://github.com/expr-lang/expr/blob/master/docs/environment.md), [docs/getting-started.md](https://github.com/expr-lang/expr/blob/master/docs/getting-started.md), `expr.go` (`AllowUndefinedVariables` sets `Strict=false`; `Patch`, `MaxNodes`, `DisableBuiltin`), `vm/runtime/runtime.go` `Fetch` (zero value for absent map key), [pkg.go.dev](https://pkg.go.dev/github.com/expr-lang/expr).
- CEL: [cel-go README](https://github.com/cel-expr/cel-go) (module-path move, safety claims), [cel-spec langdef](https://github.com/cel-expr/cel-spec/blob/master/doc/langdef.md) (logical-operator error absorption, `has()`, `no_such_field`), [pkg.go.dev cel.dev/cel-go](https://pkg.go.dev/cel.dev/cel-go).
- gojq: [README](https://github.com/itchyny/gojq) ("Usage as a library", "Difference to jq"), `option.go` (`WithEnvironLoader`, `WithInputIter`, `WithModuleLoader`), [pkg.go.dev](https://pkg.go.dev/github.com/itchyny/gojq).
- JSONPath: [RFC 9535](https://www.rfc-editor.org/rfc/rfc9535), [theory/jsonpath](https://github.com/theory/jsonpath), [ohler55/ojg](https://github.com/ohler55/ojg), [PaesslerAG/jsonpath](https://github.com/PaesslerAG/jsonpath) (maintenance from GitHub API, 2026-12-12).
- Claude Code headless output: [code.claude.com/docs/en/headless](https://code.claude.com/docs/en/headless).
