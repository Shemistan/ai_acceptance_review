// Package schemas provides the offline v1 contracts.
package schemas

import (
	"embed"
	"encoding/json"
	"fmt"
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
