package pipeline

import "strings"

// codeTemplateNotAllowed is the error a ${{ outside a templated field gives.
const codeTemplateNotAllowed = "template-not-allowed"

// ErrorSet collects the errors of one file, through decoding and then
// validation, and decides which are reported so that one mistake gives one
// error (spec §9.5).
//
// An error about a field is keyed by that field, its position and path: a
// field holds at most one error. template-not-allowed replaces any other
// error on its field, whichever came first, since the other one only saw
// the raw ${{; otherwise a second error on a field already in error is
// dropped. Errors that are not about one field are added unkeyed and are
// never dropped. A check whose input is a field asks InError before
// checking it.
//
// The zero ErrorSet is empty and ready to use.
type ErrorSet struct {
	errs    Errors
	byField map[fieldKey]int // a field in error → its error's index in errs
}

type fieldKey struct {
	Pos
	Path string
}

func keyOf(f Field) fieldKey { return fieldKey{f.Pos, f.Path} }

// Add adds e, an error about the field f.
func (s *ErrorSet) Add(f Field, e Error) {
	k := keyOf(f)
	if i, ok := s.byField[k]; ok {
		if e.Code == codeTemplateNotAllowed && s.errs[i].Code != codeTemplateNotAllowed {
			s.errs[i] = e
		}
		return
	}
	if s.byField == nil {
		s.byField = map[fieldKey]int{}
	}
	s.byField[k] = len(s.errs)
	s.errs = append(s.errs, e)
}

// AddUnkeyed adds e, an error that is not about one field.
func (s *ErrorSet) AddUnkeyed(e Error) {
	s.errs = append(s.errs, e)
}

// InError reports whether the field f is in error.
func (s *ErrorSet) InError(f Field) bool {
	_, ok := s.byField[keyOf(f)]
	return ok
}

// InErrorWithin reports whether f or a field inside it (by path, as
// f.Path.key or f.Path[i]) is in error, for checks of a whole mapping or
// list.
func (s *ErrorSet) InErrorWithin(f Field) bool {
	if s.InError(f) {
		return true
	}
	for k := range s.byField {
		if rest, ok := strings.CutPrefix(k.Path, f.Path); ok && (strings.HasPrefix(rest, ".") || strings.HasPrefix(rest, "[")) {
			return true
		}
	}
	return false
}

// Errors is every error kept, sorted by position then code; nil when there
// are none.
func (s *ErrorSet) Errors() Errors {
	if len(s.errs) == 0 {
		return nil
	}
	out := append(Errors(nil), s.errs...)
	out.Sort()
	return out
}
