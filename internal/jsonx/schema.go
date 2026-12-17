package jsonx

import (
	"bytes"
	"encoding/json"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// CompileSchema compiles schema, a JSON value, as JSON Schema Draft
// 2020-12, which also checks it against the metaschema. name is the
// resource name errors use.
func CompileSchema(name string, schema map[string]any) (*jsonschema.Schema, error) {
	// Round-trip the schema through JSON so its values have the types the
	// compiler expects.
	raw, err := json.Marshal(schema)
	if err != nil {
		return nil, err
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	if err := c.AddResource(name, doc); err != nil {
		return nil, err
	}
	return c.Compile(name)
}
