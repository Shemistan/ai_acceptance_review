// Package deps pins third-party dependencies until real code imports them.
package deps

import (
	_ "github.com/santhosh-tekuri/jsonschema/v6"
	_ "gopkg.in/yaml.v3"
	_ "modernc.org/sqlite"
)
