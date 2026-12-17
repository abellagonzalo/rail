package pipeline_test

import (
	"testing"

	"github.com/abellagonzalo/rail/internal/pipeline"
)

func errAt(line int, code, path string) pipeline.Error {
	return pipeline.Error{Pos: pipeline.Pos{Line: line, Column: 1}, Code: code, Path: path, Message: code}
}

func field(line int, path string) pipeline.Field {
	return pipeline.Field{Pos: pipeline.Pos{Line: line, Column: 1}, Path: path}
}

func codes(errs pipeline.Errors) []string {
	var out []string
	for _, e := range errs {
		out = append(out, e.Code)
	}
	return out
}

func TestErrorSetKeepsOneErrorPerField(t *testing.T) {
	var s pipeline.ErrorSet
	f := field(3, "stages[0].timeout")
	s.Add(f, errAt(3, "wrong-type", f.Path))
	s.Add(f, errAt(3, "invalid-duration", f.Path))
	if got := codes(s.Errors()); len(got) != 1 || got[0] != "wrong-type" {
		t.Errorf("errors = %v, want [wrong-type]", got)
	}
	if !s.InError(f) {
		t.Error("the field is not in error")
	}
	if s.InError(field(4, f.Path)) || s.InError(field(3, "stages[0].run")) {
		t.Error("another field is in error")
	}
}

func TestErrorSetTemplateNotAllowedReplacesAnEarlierError(t *testing.T) {
	var s pipeline.ErrorSet
	f := field(3, "stages[0].timeout")
	s.Add(f, errAt(3, "invalid-duration", f.Path))
	s.Add(f, errAt(3, "template-not-allowed", f.Path))
	if got := codes(s.Errors()); len(got) != 1 || got[0] != "template-not-allowed" {
		t.Errorf("errors = %v, want [template-not-allowed]", got)
	}
}

func TestErrorSetTemplateNotAllowedBlocksALaterError(t *testing.T) {
	var s pipeline.ErrorSet
	f := field(3, "agents.c.extract_path")
	s.Add(f, errAt(3, "template-not-allowed", f.Path))
	s.Add(f, errAt(3, "selector-syntax", f.Path))
	if got := codes(s.Errors()); len(got) != 1 || got[0] != "template-not-allowed" {
		t.Errorf("errors = %v, want [template-not-allowed]", got)
	}
}

func TestErrorSetNeverDropsUnkeyedErrors(t *testing.T) {
	var s pipeline.ErrorSet
	f := field(3, "stages[0]")
	s.Add(f, errAt(3, "template-not-allowed", f.Path))
	s.AddUnkeyed(errAt(3, "loop-placement", f.Path))
	s.AddUnkeyed(errAt(3, "loop-placement", f.Path))
	if got := codes(s.Errors()); len(got) != 3 {
		t.Errorf("errors = %v, want 3", got)
	}
}

func TestErrorSetInErrorWithin(t *testing.T) {
	var s pipeline.ErrorSet
	s.Add(field(5, "stages[0].output_schema.type"), errAt(5, "template-not-allowed", "stages[0].output_schema.type"))
	s.Add(field(6, "stages[0].output_schema_x"), errAt(6, "wrong-type", "stages[0].output_schema_x"))
	if !s.InErrorWithin(field(4, "stages[0].output_schema")) {
		t.Error("a field inside output_schema is in error, but InErrorWithin says no")
	}
	if s.InErrorWithin(field(4, "stages[0].output")) || s.InErrorWithin(field(4, "stages[1]")) {
		t.Error("InErrorWithin matched a field outside")
	}
}

func TestErrorSetSortsAndIsNilWhenEmpty(t *testing.T) {
	var s pipeline.ErrorSet
	if s.Errors() != nil {
		t.Error("an empty set has errors")
	}
	s.AddUnkeyed(errAt(9, "b", "x"))
	s.Add(field(2, "y"), errAt(2, "a", "y"))
	if got := s.Errors(); got[0].Line != 2 || got[1].Line != 9 {
		t.Errorf("errors not sorted: %v", got)
	}
}
