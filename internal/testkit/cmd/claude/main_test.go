package main

import "testing"

func TestCheckSchemaAcceptsAnObjectRoot(t *testing.T) {
	s := `{"type":"object","required":["status"],"properties":{"status":{"enum":["completed"]}}}`
	if err := checkSchema(s); err != nil {
		t.Fatalf("checkSchema(%s) = %v, want nil", s, err)
	}
}

func TestCheckSchemaRejectsANonObjectRoot(t *testing.T) {
	for _, s := range []string{
		`{"anyOf":[{"type":"object"},{"type":"object"}]}`,
		`{"type":"array"}`,
		`[]`,
		`"object"`,
	} {
		if err := checkSchema(s); err == nil {
			t.Errorf("checkSchema(%s) = nil, want an error", s)
		}
	}
}

func TestCheckSchemaRejectsInvalidJSON(t *testing.T) {
	for _, s := range []string{``, `{`, `{"type":"object"} trailing`} {
		if err := checkSchema(s); err == nil {
			t.Errorf("checkSchema(%q) = nil, want an error", s)
		}
	}
}

func TestParseArgsReadsResumeAndSchemaInBothForms(t *testing.T) {
	for _, args := range [][]string{
		{"-p", "--json-schema", "S", "--resume", "R"},
		{"-p", "--json-schema=S", "--resume=R"},
	} {
		resume, schema := parseArgs(args)
		if resume == nil || *resume != "R" || schema == nil || *schema != "S" {
			t.Errorf("parseArgs(%q) = %v, %v; want R, S", args, resume, schema)
		}
	}
	if resume, schema := parseArgs([]string{"-p"}); resume != nil || schema != nil {
		t.Errorf("parseArgs([-p]) = %v, %v; want nil, nil", resume, schema)
	}
}
