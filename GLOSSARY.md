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

**Input**:
A named value the pipeline declares and the person starting a run supplies, from the command line, an input file or the declared default; fixed for the whole run.
_Avoid_: Variable, var, parameter

**Run**:
One execution of a pipeline, identified by a run id, with its own run directory under the state directory.
_Avoid_: Execution, job

**Iteration**:
One pass of a loop through its loop body and the hooks that follow it.

**Stage result**:
The record a stage leaves behind: status, message, output, session id and reason.
_Avoid_: Envelope (that is the agent's raw JSON reply), outcome

**Envelope**:
The JSON object an agent (or a deterministic stage that opts in) must reply with: status, message and output, checked against the stage's merged schema.
_Avoid_: Response, result

**Base envelope schema**:
The JSON Schema every envelope must fit (a `status` of `completed`, `needs-human` or `error`, a string `message` and an object `output`, nothing else), and the schema rail passes to the agent CLI through `{{schema}}` and `{{schema_file}}`, whether or not the stage has an `output_schema`.
_Avoid_: Base schema, CLI schema

**Merged schema**:
The schema rail checks a reply against and shows the agent in the injected block and the repair block's schema lines: the base envelope schema when the stage has no `output_schema`, otherwise one whose `output` must match the `output_schema` only when `status` is `completed`.

**Attempt**:
One run of a stage's subprocess. A shell stage makes exactly one; an agent stage makes a first run of its agent's CLI plus one per repair retry.
_Avoid_: Try, call

**Repair retry**:
An extra attempt made when an agent's reply is not a valid envelope, telling the agent what was wrong and asking it to reply again.
_Avoid_: Retry (rail never retries a stage that failed for any other reason)

**CLI error**:
A failure the agent's CLI reports in its own structured output (a refusal, a turn limit, an auth failure), as opposed to an error the agent reports in its envelope.

**Usage exhausted**:
The reason an agent stage fails when the agent's output matches one of its profile's exhausted patterns: the agent ran out of usage or credit. The failure is the run's, not the work's, so a pipeline can stop without blaming what it was working on. Checked before fatal patterns.
_Avoid_: Rate limit, quota error

**Trigger**:
The stage result that caused a hook to run, together with the id of the stage that produced it: a needs-human or error result from the loop body or, for pipeline hooks, from a top-level stage (the loop included). Only `on_error` and `on_needs_human` hooks see it; a `finally` hook never does.

**Reason**:
Why a stage result is an error: whether the runner decided it (exit code, timeout, usage exhausted, fatal pattern, CLI error, render, predicate, invalid output), the work itself reported it, a hook failed, an abort was fired, the run was interrupted, or a store error ended the loop. Empty on every result that is not an error.

**Abort**:
A deliberate stop fired by a control stage: it skips every `on_error` hook, runs the `finally` hooks, and ends the run as failed.
_Avoid_: Error (an abort is not one, even though the run exits as failed)

**Interrupt**:
A signal (SIGINT, SIGTERM or SIGHUP) asking rail to stop a run: it stops the running stage, skips every `on_error` and `on_needs_human` hook, lets the `finally` hooks run to completion, and ends the run as interrupted. A second interrupt forces an immediate quit.
_Avoid_: Cancel, kill (killing is what rail does to a subprocess)

**Stop sequence**:
How rail ends a subprocess it no longer wants to run, after a timeout or an interrupt: a polite signal to the subprocess's whole process group, a grace period, then a forced kill.
_Avoid_: Kill, terminate

**Loop exit**:
How a loop ended: by a break, by reaching its iteration cap, by aborting, or by being interrupted.

**Context**:
The data that predicates and templates evaluate against: inputs, environment, the run's status (and, once the pipeline's final cleanup starts, its outcome), loop state, stage results and trigger.
_Avoid_: Scope, state (state is what is persisted to disk)

**Guard**:
A check of the form `"<id>" in stages` that asks whether a stage has run, making it legal to read a stage that may not have run (a loop-body stage from a hook, a top-level stage from a pipeline hook).
_Avoid_: Null check (`?.` and `??` guard only against null, not against a stage that never ran)

## Records

**State directory**:
The directory (`--state-dir`, `.rail` by default) that holds every run's records under `runs/`. Shared by all runs; rail creates it when missing and never removes it.
_Avoid_: Run directory (that is one run's own directory inside it)

**Run directory**:
One run's own directory, `<state-dir>/runs/<run_id>/`, holding its run state, event log, pipeline copy, schemas and logs.
_Avoid_: State directory (that is the parent shared by all runs)

**Run state**:
The persisted record of one run: its inputs, status and every stage result in the order they happened, including each iteration's results, trigger and exit. Never holds the environment.
_Avoid_: Context (that is what expressions see while the run is live)

**Event log**:
The append-only, ordered record of what happened during a run, one event per line, from run start to run finish.
_Avoid_: Log (logs are a stage's raw prompt and output streams)

**Progress line**:
The line `rail run` prints on stderr for an event that has one (run start and finish, stage start and finish, interrupt), whether or not the event log accepted that event.
_Avoid_: Log line, event line (the event itself is what the event log holds)

**Store error**:
A failure to write the run state or the event log during a run. Like an interrupt, it stops the work and skips every `on_error` and `on_needs_human` hook, but the `finally` hooks still run, and the run ends as failed. rail keeps trying to write the records, so they can recover once the cause goes away.
_Avoid_: Stage error (a store error is rail's own failure, not the pipeline's)
