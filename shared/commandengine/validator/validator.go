// Package validator wraps github.com/santhosh-tekuri/jsonschema/v5 —
// this project's one deliberate exception to its otherwise-consistent
// "no new dependency, use stdlib" pattern (see the plan's own
// justification: real JSON-Schema validation of a hand-authored YAML
// catalog is exactly the kind of genuine need that pattern's own prior
// examples were too trivial to warrant a library for).
//
// A schema is compiled once from an on-disk file (config/schemas/*.json,
// draft 2020-12, detected from each file's own "$schema" field — nothing
// here hardcodes a draft version). Validate then checks an already-
// decoded document (e.g. from gopkg.in/yaml.v3, whose default
// map[string]interface{}/[]interface{} shape jsonschema/v5 accepts
// directly — no JSON round-trip needed).
package validator

import (
	"bytes"
	"fmt"
	"os"

	"github.com/santhosh-tekuri/jsonschema/v5"
)

// Validator holds one compiled schema.
type Validator struct {
	schema *jsonschema.Schema
}

// Compile reads and compiles the JSON Schema document at path. Registering
// the file's own content as an in-memory resource under its own path
// (rather than relying on jsonschema's default scheme-based URL loader,
// which does not understand a bare relative filesystem path) is the
// standard pattern for this library — see its own README.
func Compile(path string) (*Validator, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("commandengine/validator: read %s: %w", path, err)
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource(path, bytes.NewReader(data)); err != nil {
		return nil, fmt.Errorf("commandengine/validator: add resource %s: %w", path, err)
	}
	schema, err := c.Compile(path)
	if err != nil {
		return nil, fmt.Errorf("commandengine/validator: compile %s: %w", path, err)
	}
	return &Validator{schema: schema}, nil
}

// Validate checks doc (typically a YAML file already decoded into
// map[string]interface{} via yaml.v3) against the compiled schema.
func (v *Validator) Validate(doc any) error {
	if v == nil || v.schema == nil {
		return fmt.Errorf("commandengine/validator: no schema compiled")
	}
	return v.schema.Validate(doc)
}
