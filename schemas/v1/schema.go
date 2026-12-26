// Package schemas provides the offline v1 contracts.
package schemas

import (
	"embed"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

//go:embed *.schema.json
var files embed.FS

var compile = sync.OnceValues(func() (map[string]*jsonschema.Schema, error) {
	result := make(map[string]*jsonschema.Schema)
	compiler := jsonschema.NewCompiler()
	entries, err := files.ReadDir(".")
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		name := strings.TrimSuffix(entry.Name(), ".schema.json")
		data, err := files.ReadFile(name + ".schema.json")
		if err != nil {
			return nil, err
		}
		var doc any
		if err = json.Unmarshal(data, &doc); err != nil {
			return nil, err
		}
		id := "urn:taskcheck:v1:" + name
		if err = compiler.AddResource(id, doc); err != nil {
			return nil, err
		}
	}
	for _, entry := range entries {
		name := strings.TrimSuffix(entry.Name(), ".schema.json")
		result[name], err = compiler.Compile("urn:taskcheck:v1:" + name)
		if err != nil {
			return nil, err
		}
	}
	return result, nil
})

func Check() error { _, err := compile(); return err }

func Validate(name string, data []byte) error {
	all, err := compile()
	if err != nil {
		return err
	}
	schema, ok := all[name]
	if !ok {
		return fmt.Errorf("unknown schema %q", name)
	}
	var value any
	if err = json.Unmarshal(data, &value); err != nil {
		return err
	}
	return schema.Validate(value)
}

// ModelResponse embeds all references locally. Neither CLI needs access to
// TaskCheck's files or a schema resolver. Local validation remains authoritative.
func ModelResponse(name, job string) ([]byte, error) {
	var expand func(any) (any, error)
	expand = func(v any) (any, error) {
		switch obj := v.(type) {
		case map[string]any:
			if ref, ok := obj["$ref"].(string); ok {
				id, ok := strings.CutPrefix(ref, "urn:taskcheck:v1:")
				if !ok || strings.ContainsAny(id, "/\\") {
					return nil, fmt.Errorf("invalid schema reference")
				}
				raw, err := files.ReadFile(id + ".schema.json")
				if err != nil {
					return nil, err
				}
				var child any
				if err = json.Unmarshal(raw, &child); err != nil {
					return nil, err
				}
				return expand(child)
			}
			for k, x := range obj {
				switch k {
				case "$id", "$schema", "maxLength", "maxItems", "uniqueItems", "minItems", "minLength", "pattern", "minimum":
					delete(obj, k)
				default:
					child, err := expand(x)
					if err != nil {
						return nil, err
					}
					obj[k] = child
				}
			}
			// Strict structured output requires every property to be required.
			if properties, ok := obj["properties"].(map[string]any); ok {
				required, _ := obj["required"].([]any)
				for field := range properties {
					if field == "specializations" || field == "subject_ids" && name == "criteria" {
						obj["required"] = append(required, field)
					} else if !slices.Contains(required, any(field)) {
						delete(properties, field)
					}
				}
			}
		case []any:
			for i, x := range obj {
				child, err := expand(x)
				if err != nil {
					return nil, err
				}
				obj[i] = child
			}
		}
		return v, nil
	}
	result, err := expand(map[string]any{"$ref": "urn:taskcheck:v1:" + name})
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"type": "object", "additionalProperties": false, "required": []string{"job_id", "result"}, "properties": map[string]any{"job_id": map[string]any{"type": "string", "enum": []string{job}}, "result": result}})
}
