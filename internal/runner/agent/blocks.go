package agent

import (
	"strings"
	"unicode/utf8"
)

// blockRule is the first line of the injected and repair blocks.
const blockRule = "---\n"

const schemaIntro = "It must validate against this JSON Schema:\n"

// InjectedBlock is the block that follows the prompt when a profile sets
// inject_schema_in_prompt (§6.2). schema is the merged schema,
// pretty-printed with a 2-space indent.
func InjectedBlock(schema string) string {
	return blockRule +
		"Reply with a single JSON object and nothing else: no prose, no Markdown code fences.\n" +
		schemaLinesOf(schema) +
		`Set "status" to "completed" when the task is done, "needs-human" when you cannot continue without a person, or "error" when the task failed. Put a one-line summary in "message".` + "\n"
}

// schemaLinesOf is the injected block's schema lines, which also follow the
// repair block of a resume repair when injection is on (§6.4).
func schemaLinesOf(schema string) string {
	return schemaIntro + schema + "\n"
}

// maxInvalidText is how much of the invalid reply a repair block quotes.
const maxInvalidText = 8 << 10

// RepairBlock tells the agent its previous reply was invalid (§6.4).
// errText is the parse, selector or schema error; invalidText the reply,
// cut to its first 8 KiB.
func RepairBlock(errText, invalidText string) string {
	return blockRule +
		"The previous reply to this task was invalid.\n" +
		"Error:\n" + strings.TrimRight(errText, "\n") + "\n" +
		"Previous reply:\n" + truncate(strings.TrimRight(invalidText, "\n")) + "\n" +
		"Reply again with a single JSON object and nothing else that fixes the error.\n"
}

func truncate(s string) string {
	if len(s) <= maxInvalidText {
		return s
	}
	cut := maxInvalidText
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…[truncated]"
}
