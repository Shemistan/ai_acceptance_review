// Package roles loads only the built-in, versioned M2 specialists.
package roles

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Shemistan/taskcheck/internal/config"
)

//go:embed catalog.json *.md
var files embed.FS

type Role struct {
	Version      int      `json:"version"`
	ID           string   `json:"id"`
	Title        string   `json:"title"`
	Signals      []string `json:"signals"`
	Competencies []string `json:"competencies"`
	Capabilities []string `json:"capabilities"`
	Checks       []string `json:"check_ids"`
	ContextBytes int      `json:"max_context_bytes"`
	Question     string   `json:"question"`
	Evidence     string   `json:"minimum_evidence"`
	Instructions string   `json:"instructions"`
}

// Catalog includes the unavailable IDs. Only implemented roles enter Builtin.
var Catalog, Builtin = load()

func load() (map[string]string, map[string]Role) {
	data, err := files.ReadFile("catalog.json")
	if err != nil {
		panic(err)
	}
	var catalog map[string]string
	if err = json.Unmarshal(data, &catalog); err != nil {
		panic(err)
	}
	builtin := map[string]Role{}
	for id, name := range catalog {
		if name == "unsupported" {
			continue
		}
		raw, err := files.ReadFile(name)
		if err != nil {
			panic(err)
		}
		raw, ok := bytes.CutPrefix(raw, []byte("---\n"))
		header, body, end := bytes.Cut(raw, []byte("\n---\n"))
		if !ok || !end || name != id+".md" || len(raw) > 64000 || len(bytes.TrimSpace(body)) == 0 {
			panic("invalid built-in role: " + id)
		}
		var r Role
		if err := config.Decode(header, "role_metadata", &r); err != nil {
			panic(fmt.Errorf("%s: %w", id, err))
		}
		if r.ID != id {
			panic("role ID mismatch: " + id)
		}
		r.Instructions = strings.TrimSpace(string(body))
		builtin[id] = r
	}
	return catalog, builtin
}
