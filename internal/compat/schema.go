// Package compat keeps the JSON that runners, agent hosts, the CLI and the MCP
// server exchange with the server, one snapshot per runner protocol, and finds
// the changes that a program of the current or the previous protocol would not
// survive. CONTRIBUTING.md says when to raise the protocol and how to remove a
// field in two steps.
package compat

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

const refPrefix = "#/components/schemas/"

// Schema is the part of a JSON schema that decides what can be read.
// Descriptions, examples and defaults are left out.
type Schema struct {
	// Ref names an entry of Snapshot.Schemas.
	Ref string `json:"ref,omitempty"`
	// Types is empty for any JSON.
	Types      []string           `json:"types,omitempty"`
	Nullable   bool               `json:"nullable,omitempty"`
	Properties map[string]*Schema `json:"properties,omitempty"`
	Required   []string           `json:"required,omitempty"`
	// Values is the schema of the properties that Properties does not name.
	// Without it an object has no others.
	Values   *Schema `json:"values,omitempty"`
	Items    *Schema `json:"items,omitempty"`
	Enum     []any   `json:"enum,omitempty"`
	Format   string  `json:"format,omitempty"`
	Encoding string  `json:"encoding,omitempty"`
	Pattern  string  `json:"pattern,omitempty"`

	Minimum   *float64 `json:"minimum,omitempty"`
	Maximum   *float64 `json:"maximum,omitempty"`
	MinLength *float64 `json:"min_length,omitempty"`
	MaxLength *float64 `json:"max_length,omitempty"`
	MinItems  *float64 `json:"min_items,omitempty"`
	MaxItems  *float64 `json:"max_items,omitempty"`

	// Deprecated forms are never in a stored snapshot.
	Deprecated bool `json:"deprecated,omitempty"`
}

// readSchema converts a schema of an OpenAPI document. An unknown keyword is
// an error, because ignoring it could hide a break.
func readSchema(v any) (*Schema, error) {
	s := &Schema{}
	if open, ok := v.(bool); ok && open {
		return s, nil
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("unsupported schema %v", v)
	}
	for key, v := range m {
		if err := s.read(key, v); err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
	}
	if _, ok := m["additionalProperties"]; !ok && slices.Contains(s.Types, "object") {
		s.Values = &Schema{}
	}
	return s, nil
}

func (s *Schema) read(key string, v any) (err error) {
	switch key {
	case "description", "title", "examples", "default", "readOnly", "contentMediaType":
	case "$ref":
		s.Ref = strings.TrimPrefix(v.(string), refPrefix)
	case "type":
		types, ok := v.([]any)
		if !ok {
			types = []any{v}
		}
		for _, t := range types {
			if t == "null" {
				s.Nullable = true
			} else {
				s.Types = append(s.Types, t.(string))
			}
		}
		slices.Sort(s.Types)
	case "oneOf":
		// Huma writes an optional struct as one of a reference and null.
		of := v.([]any)
		if len(of) != 2 {
			return fmt.Errorf("unsupported form %v", v)
		}
		a, err := readSchema(of[0])
		if err != nil {
			return err
		}
		b, err := readSchema(of[1])
		if err != nil {
			return err
		}
		if a.Ref == "" || !b.Nullable || len(b.Types) != 0 {
			return fmt.Errorf("unsupported form %v", v)
		}
		s.Ref, s.Nullable = a.Ref, true
	case "properties":
		s.Properties = map[string]*Schema{}
		for name, p := range v.(map[string]any) {
			if name == "$schema" { // Huma's link to the schema, which nobody reads
				continue
			}
			if s.Properties[name], err = readSchema(p); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
		}
	case "required":
		for _, r := range v.([]any) {
			s.Required = append(s.Required, r.(string))
		}
		slices.Sort(s.Required)
	case "additionalProperties":
		if v != false {
			s.Values, err = readSchema(v)
		}
	case "items":
		s.Items, err = readSchema(v)
	case "enum":
		s.Enum = v.([]any)
		slices.SortFunc(s.Enum, func(a, b any) int { return cmp.Compare(fmt.Sprint(a), fmt.Sprint(b)) })
	case "format":
		s.Format = v.(string)
	case "contentEncoding":
		s.Encoding = v.(string)
	case "pattern":
		s.Pattern = v.(string)
	case "minimum":
		s.Minimum = number(v)
	case "maximum":
		s.Maximum = number(v)
	case "minLength":
		s.MinLength = number(v)
	case "maxLength":
		s.MaxLength = number(v)
	case "minItems":
		s.MinItems = number(v)
	case "maxItems":
		s.MaxItems = number(v)
	case "deprecated":
		s.Deprecated = v.(bool)
	default:
		return fmt.Errorf("unsupported keyword in a schema")
	}
	return err
}

func number(v any) *float64 {
	f := v.(float64)
	return &f
}

func readSchemas(v any, into map[string]*Schema) error {
	m, _ := v.(map[string]any)
	for name, v := range m {
		s, err := readSchema(v)
		if err != nil {
			return fmt.Errorf("schema %s: %w", name, err)
		}
		into[name] = s
	}
	return nil
}

// toJSON turns a value into what encoding/json reads back.
func toJSON(v any) (any, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var out any
	err = json.Unmarshal(b, &out)
	return out, err
}
