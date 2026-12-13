# The output schema binds completed replies only

An agent stage's `output_schema` describes what a finished task reports (a branch, a PR URL). rail checks it only when the envelope's `status` is `completed`; a `needs-human` or `error` reply is checked against the base envelope schema, with `output` any object. The merged schema rail checks replies against, and shows the agent in the injected block, says the same thing as an `anyOf` of a `completed` branch and a `needs-human`/`error` branch. We chose this because an agent that cannot finish has nothing true to put in `required` properties: forcing it to invent them turns every honest "I need a human" into an `invalid_output` repair, or into made-up values.

## Considered Options

- **One schema with `output_schema` in place of `output` for every status** (the earlier §6.2): rejected; a `needs-human` or `error` reply with `output: {}` fails it, so the stage repairs instead of reporting (issue #31).
- **`if`/`then` on `status`**: rejected; Claude structured outputs support `anyOf`, `const` and `enum` but not `if`/`then`, and the CLI constrains replies to the schema it is given.
- **Keep the schema and have authors drop `required`**: rejected; it weakens the check exactly where it matters, on `completed` replies.

## Consequences

- Repair error texts name the properties at fault (`/output: missing property 'branch'`) rather than the `anyOf`: rail reports the base envelope's problems plus, unless `status` is `needs-human` or `error`, the `output`'s problems against `output_schema`.
- Without an `output_schema` the merged schema is the base envelope schema, unchanged.
- A hook that reads `trigger.output` after a `needs-human` or `error` stage cannot assume the `output_schema`'s properties exist.
- The CLI-facing schema (`{{schema}}`, `{{schema_file}}`) is the base envelope schema, not the merged schema: Claude Code rejects a root `anyOf`, bare or wrapped in `type: object` (issue #43). The CLI therefore constrains only the envelope's shape, and rail alone enforces `output_schema`, repairing a `completed` reply that misses its properties.
