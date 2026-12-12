# One pipeline-wide stage namespace with strict access

Stage ids are unique across the whole pipeline (top level, loop body and every hook), and the context holds a single `stages` map instead of lexical scopes. Top-level stage results live for the whole run; loop-body and hook stage results are removed at the start of each iteration and when the loop exits, leaving only the loop's own stage result. Access is strict: a key absent from the context is an error, a present `null` is a value, member access on `null` is an error, and `?.`/`??` opt out. We chose this so every `stages.<id>` reference has exactly one meaning that `rail validate` can resolve without scope rules, and so data never leaks silently across iterations; the cost is that ids cannot be reused between the loop and the top level, and that stages which may not have run (other hooks, skipped stages) must be read with `?.`/`??`.

## Considered Options

- **Lexical scopes (ids unique per stage list, inner shadows outer)**: rejected; shadowing makes references ambiguous to readers and to the validator, and with a single non-nested loop the extra freedom buys little.
- **Separate namespaces (`pipeline.stages`, `hooks.<id>`)**: rejected; more context keys for the same concept, with no gain once ids are globally unique.
- **Lenient access (missing or null renders as empty / false)**: rejected; it contradicts the "no silent coercion" principle and hides pipeline bugs, such as reading a previous iteration's stage, as wrong-but-running behaviour.
