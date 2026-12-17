// Command claude is a test mock of `claude -p --output-format json`
// (spec §11.3). Each call pops the first line of the file $MOCK_PLAN, a
// behaviour and, for `completed`, the output keys to fill, and
// appends {"behaviour","resume","cwd","prompt"} as one JSON
// line to $MOCK_CALLS. The prompt is read from stdin. A --json-schema
// that is not valid JSON or whose root is not `"type": "object"` fails
// the call (exit 1) before the plan is read, as real claude rejects it;
// such a call pops no plan line and is not recorded.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

func main() { os.Exit(run()) }

type call struct {
	Behaviour string  `json:"behaviour"`
	Resume    *string `json:"resume"`
	Cwd       string  `json:"cwd"`
	Prompt    string  `json:"prompt"`
}

func run() int {
	resume, schema := parseArgs(os.Args[1:])
	if schema != nil {
		if err := checkSchema(*schema); err != nil {
			fmt.Fprintf(os.Stderr, "mock claude: --json-schema: %v\n", err)
			return 1
		}
	}
	prompt, _ := io.ReadAll(os.Stdin)
	cwd, _ := os.Getwd()

	line, err := pop(os.Getenv("MOCK_PLAN"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "mock claude: %v\n", err)
		return 99
	}
	words := strings.Fields(line)
	behaviour, keys := "", words
	if len(words) > 0 {
		behaviour, keys = words[0], words[1:]
	}
	n, err := record(os.Getenv("MOCK_CALLS"), call{Behaviour: behaviour, Resume: resume, Cwd: cwd, Prompt: string(prompt)})
	if err != nil {
		fmt.Fprintf(os.Stderr, "mock claude: %v\n", err)
		return 99
	}
	session := fmt.Sprintf("mock-session-%d", n)
	if resume != nil {
		session = *resume
	}

	result := func(structured any) {
		emit(map[string]any{"type": "result", "subtype": "success", "is_error": false,
			"session_id": session, "result": "", "structured_output": structured})
	}
	switch behaviour {
	case "completed":
		result(envelope("completed", "mock completed", mockOutput(keys)))
	case "needs-human":
		result(envelope("needs-human", "Which retry policy should be used?", map[string]any{}))
	case "error":
		result(envelope("error", "tests fail on main, cannot proceed", map[string]any{}))
	case "invalid-json":
		emit(map[string]any{"type": "result", "subtype": "success", "is_error": false,
			"session_id": session, "result": "Sure! Here is what I did...", "structured_output": nil})
	case "schema-mismatch":
		result(envelope("completed", "mock completed", map[string]any{}))
	case "fatal":
		fmt.Fprintln(os.Stderr, "Claude AI usage limit reached|1765555200")
		return 1
	case "cli-error":
		emit(map[string]any{"type": "result", "subtype": "error_max_turns", "is_error": true,
			"session_id": session, "result": "Reached max turns"})
		return 1
	case "usage-limit":
		emit(map[string]any{"type": "result", "subtype": "success", "is_error": true,
			"session_id": session, "result": "You've hit your 5-hour limit · resets 7:30pm (UTC)"})
		return 1
	case "hang":
		for {
			time.Sleep(time.Hour)
		}
	default:
		fmt.Fprintf(os.Stderr, "mock claude: unknown behaviour %q\n", behaviour)
		return 99
	}
	return 0
}

// parseArgs reads --resume and --json-schema, each given as
// `--flag value` or `--flag=value`. A missing flag is nil.
func parseArgs(args []string) (resume, schema *string) {
	for i := 0; i < len(args); i++ {
		name, value, hasValue := strings.Cut(args[i], "=")
		if name != "--json-schema" && name != "--resume" {
			continue
		}
		if !hasValue && i+1 < len(args) {
			i++
			value = args[i]
		}
		v := value
		switch name {
		case "--resume":
			resume = &v
		case "--json-schema":
			schema = &v
		}
	}
	return resume, schema
}

// checkSchema accepts a JSON object whose "type" is "object", the only
// root real claude accepts for --json-schema. It does not otherwise check
// the schema: rail sends the base envelope schema (§6.2), which names no
// output keys.
func checkSchema(s string) error {
	var root any
	if err := json.Unmarshal([]byte(s), &root); err != nil {
		return fmt.Errorf("not valid JSON: %v", err)
	}
	obj, ok := root.(map[string]any)
	if !ok || obj["type"] != "object" {
		return fmt.Errorf(`the root must have "type": "object"`)
	}
	return nil
}

// pop removes and returns the first line of the plan file.
func pop(path string) (string, error) {
	if path == "" {
		return "", fmt.Errorf("MOCK_PLAN is not set")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	first, rest, _ := strings.Cut(string(b), "\n")
	if strings.TrimSpace(first) == "" && rest == "" {
		return "", fmt.Errorf("the plan is empty")
	}
	return strings.TrimSpace(first), os.WriteFile(path, []byte(rest), 0o644)
}

// record appends c to the calls file and returns this call's 1-based number.
func record(path string, c call) (int, error) {
	if path == "" {
		return 0, fmt.Errorf("MOCK_CALLS is not set")
	}
	n := 1
	if f, err := os.Open(path); err == nil {
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 1<<26)
		for sc.Scan() {
			n++
		}
		f.Close()
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	_, err = f.Write(marshal(c))
	return n, err
}

func envelope(status, message string, output map[string]any) map[string]any {
	return map[string]any{"status": status, "message": message, "output": output}
}

// mockOutput maps each key to the string "mock <key>".
func mockOutput(keys []string) map[string]any {
	out := map[string]any{}
	for _, k := range keys {
		out[k] = "mock " + k
	}
	return out
}

func emit(v any) { os.Stdout.Write(marshal(v)) }

func marshal(v any) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return buf.Bytes()
}
