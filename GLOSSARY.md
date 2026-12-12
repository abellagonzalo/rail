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

**Hook**:
One of a loop's three stage lists (`on_needs_human`, `on_error`, `finally`) that runs when an iteration ends in the corresponding way.
_Avoid_: Handler, callback

## Execution

**Run**:
One execution of a pipeline, identified by a run id, with its own state directory.
_Avoid_: Execution, job

**Iteration**:
One pass of a loop through its loop body and the hooks that follow it.

**Stage result**:
The record a stage leaves behind: status, message, output and session id.
_Avoid_: Envelope (that is the agent's raw JSON reply), outcome

**Trigger**:
The stage result that caused a hook to run: a needs-human or error result from the loop body.

**Context**:
The data that predicates and templates evaluate against: inputs, environment, loop state, stage results and trigger.
_Avoid_: Scope, state (state is what is persisted to disk)
