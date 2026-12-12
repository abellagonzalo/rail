# rail

rail is a local-first control plane that runs a YAML-defined sequence of shell and CLI-agent work, routing deterministically on each piece's structured result.

## Pipeline structure

**Pipeline**:
A YAML file declaring the inputs, agent profiles and the ordered stages rail executes.
_Avoid_: Workflow, job

**Stage**:
One unit of work in a pipeline, of type `deterministic`, `agent`, `control` or `loop`, identified by an `id` unique across the whole pipeline.
_Avoid_: Step, task, node

**Loop**:
The single top-level stage that repeats its loop body, with hooks, up to a fixed iteration cap.

**Loop body**:
The ordered stages a loop runs on each iteration.
_Avoid_: Steps, loop steps

**Agent profile**:
A named entry under `agents` describing how to invoke one CLI agent: its commands, how the prompt is delivered, and how its reply is unwrapped and checked.
_Avoid_: Agent config, provider

**Hook**:
One of the three stage lists (`on_needs_human`, `on_error`, `finally`) that a loop or the pipeline itself runs when an iteration, or the run, ends in the corresponding way.
_Avoid_: Handler, callback

## Execution

**Run**:
One execution of a pipeline, identified by a run id, with its own state directory.
_Avoid_: Execution, job

**Iteration**:
One pass of a loop through its loop body and the hooks that follow it.

**Stage result**:
The record a stage leaves behind: status, message, output, session id and reason.
_Avoid_: Envelope (that is the agent's raw JSON reply), outcome

**Envelope**:
The JSON object an agent (or a deterministic stage that opts in) must reply with: status, message and output, checked against the base schema and the stage's output schema.
_Avoid_: Response, result

**Attempt**:
One invocation of an agent's CLI within a single agent stage: the first run, or one of its repair retries.
_Avoid_: Try, call

**Repair retry**:
An extra attempt made when an agent's reply is not a valid envelope, telling the agent what was wrong and asking it to reply again.
_Avoid_: Retry (rail never retries a stage that failed for any other reason)

**CLI error**:
A failure the agent's CLI reports in its own structured output (a refusal, a turn limit, an auth failure), as opposed to an error the agent reports in its envelope.

**Trigger**:
The stage result that caused a hook to run: a needs-human or error result from the loop body or, for pipeline hooks, from a top-level stage (the loop included).

**Reason**:
Why a stage result is an error: whether the runner decided it (exit code, timeout, fatal pattern, CLI error, render, predicate, invalid output), the work itself reported it, a hook failed, or an abort was fired. Empty on every result that is not an error.

**Abort**:
A deliberate stop fired by a control stage: it skips every `on_error` hook, runs the `finally` hooks, and ends the run as failed.
_Avoid_: Error (an abort is not one, even though the run exits as failed)

**Loop exit**:
How a loop ended: by a break, by reaching its iteration cap, or by aborting.

**Context**:
The data that predicates and templates evaluate against: inputs, environment, loop state, stage results and trigger.
_Avoid_: Scope, state (state is what is persisted to disk)
