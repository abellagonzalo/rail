# Typed access to a stage result's output inside rail

rail's own Go code reads keys out of a stage result's `output` by name, as an untyped map. For example, `rail status` takes a loop's exit from `output["exit"]`. We do not add constants for these keys, typed accessors, or other compile-time links between the code that writes `output` and the code that reads it.

## Why this is out of scope

The keys are not internal details. The spec says what each result's `output` holds. A loop's `output` is always `{iterations, completed_count, exit}`, with `exit` one of `break | max_iterations | abort | interrupted`. Pipeline authors read the same keys in expressions, such as `stages.<loop>.output.exit`. The `loop_finished` event repeats them. Renaming or retyping one of them is a breaking spec change, and the review for that change has to find every reader anyway. A Go constant would not make the key any more stable than the spec already does.

The data is untyped where it is read. `rail status` reads the stored run state, so `output` comes back as decoded JSON (`map[string]any`, numbers as `float64`), whatever Go type the engine wrote. An accessor such as `engine.LoopExit(output any) (string, bool)` would do the same map lookup, just in a different package.

Drift is already caught. Black-box goldens pin the observable behaviour. For the status line, `status-completed` and `status-failed-loop-triggers` under `testdata/run` both show ` exit=<exit>` for a finished loop.

## Prior requests

- #99: "rail status reads a loop's exit from untyped output by key name"
