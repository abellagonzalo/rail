// Command claude is a test mock of `claude -p --output-format json`
// (spec §11.3). Each call pops the first line of the file $MOCK_PLAN, the
// behaviour, and appends {"behaviour","resume","cwd","prompt"} as one JSON
// line to $MOCK_CALLS. The prompt is read from stdin.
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
	schema, resume := parseArgs(os.Args[1:])
	prompt, _ := io.ReadAll(os.Stdin)
	cwd, _ := os.Getwd()

	behaviour, err := pop(os.Getenv("MOCK_PLAN"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "mock claude: %v\n", err)
		return 99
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
		result(envelope("completed", "mock completed", requiredOutput(schema)))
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

// parseArgs reads --json-schema and --resume, each as `--flag value` or
// `--flag=value`.
func parseArgs(args []string) (schema map[string]any, resume *string) {
	for i := 0; i < len(args); i++ {
		name, value, hasValue := strings.Cut(args[i], "=")
		if name != "--json-schema" && name != "--resume" {
			continue
		}
		if !hasValue && i+1 < len(args) {
			i++
			value = args[i]
		}
		switch name {
		case "--json-schema":
			_ = json.Unmarshal([]byte(value), &schema)
		case "--resume":
			v := value
			resume = &v
		}
	}
	return schema, resume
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

// requiredOutput fills every required property of the schema's output
// with "mock <key>". The output is that of the completed branch when the
// schema is an anyOf (§6.2), else the schema's own.
func requiredOutput(schema map[string]any) map[string]any {
	out := map[string]any{}
	output := outputOf(schema)
	if branches, ok := schema["anyOf"].([]any); ok {
		for _, b := range branches {
			branch, _ := b.(map[string]any)
			props, _ := branch["properties"].(map[string]any)
			status, _ := props["status"].(map[string]any)
			if status["const"] == "completed" {
				output = outputOf(branch)
			}
		}
	}
	required, _ := output["required"].([]any)
	for _, k := range required {
		if key, ok := k.(string); ok {
			out[key] = "mock " + key
		}
	}
	return out
}

func outputOf(schema map[string]any) map[string]any {
	props, _ := schema["properties"].(map[string]any)
	output, _ := props["output"].(map[string]any)
	return output
}

func emit(v any) { os.Stdout.Write(marshal(v)) }

func marshal(v any) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return buf.Bytes()
}
