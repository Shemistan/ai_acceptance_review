// Package roles holds built-in questions for Auto v1.
package roles

import (
	_ "embed"
	"encoding/json"
)

//go:embed catalog.json
var data []byte
var Catalog = func() map[string]string {
	var roles map[string]string
	if err := json.Unmarshal(data, &roles); err != nil {
		panic(err)
	}
	return roles
}()
