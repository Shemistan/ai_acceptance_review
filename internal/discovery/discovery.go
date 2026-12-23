// Package discovery indexes manifests as data in an already captured snapshot.
package discovery

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/Shemistan/taskcheck/internal/snapshot"
)

type Unit struct {
	ID       string `json:"unit_id"`
	Service  string `json:"service_id"`
	Root     string `json:"root"`
	Stack    string `json:"stack"`
	Manifest string `json:"manifest"`
}
type Result struct {
	Version      int      `json:"schema_version"`
	Snapshot     string   `json:"snapshot_id"`
	Apps         []string `json:"applications"`
	Units        []Unit   `json:"units"`
	Dependencies []string `json:"dependencies"`
	Capabilities []string `json:"capabilities"`
	Approved     []string `json:"approved"`
	Executed     []string `json:"executed"`
	Gaps         []string `json:"gaps"`
}

func Index(s snapshot.Snapshot) Result {
	r := Result{Version: 1, Snapshot: s.ID, Dependencies: []string{}, Capabilities: []string{}, Approved: []string{}, Executed: []string{}, Gaps: []string{}}
	add := func(root, stack, manifest string) {
		service := fmt.Sprintf("app-%x", sha256.Sum256([]byte(root)))[:20]
		if !slices.Contains(r.Apps, service) {
			r.Apps = append(r.Apps, service)
		}
		r.Units = append(r.Units, Unit{service + "-" + stack, service, root, stack, manifest})
	}
	for _, f := range s.Files {
		if f.Omitted != "" {
			r.Gaps = append(r.Gaps, f.Path+": "+f.Omitted)
			continue
		}
		var stack string
		switch path.Base(f.Path) {
		case "go.mod":
			stack = "go"
		case "go.work":
			stack = "go-workspace"
		case "package.json":
			stack = "js"
			var pkg struct{ Dependencies, DevDependencies map[string]json.RawMessage }
			if json.Unmarshal(f.Data, &pkg) != nil {
				r.Gaps = append(r.Gaps, f.Path+": invalid_manifest")
				continue
			}
			for _, deps := range []map[string]json.RawMessage{pkg.Dependencies, pkg.DevDependencies} {
				for name := range deps {
					if len(name) <= 128 && !strings.ContainsAny(name, "\r\n\t") {
						r.Dependencies = append(r.Dependencies, f.Path+"#"+name)
					}
				}
			}
		case "Cargo.toml":
			stack = "rust"
		case "pyproject.toml":
			stack = "python"
		case "pom.xml":
			stack = "java"
		case "Dockerfile":
			r.Capabilities = append(r.Capabilities, f.Path)
			continue
		default:
			continue
		}
		add(path.Dir(f.Path), stack, f.Path)
		r.Capabilities = append(r.Capabilities, f.Path)
	}
	if len(r.Units) == 0 {
		add(".", "unknown", "")
		r.Gaps = append(r.Gaps, "unknown_stack")
	}
	slices.Sort(r.Dependencies)
	r.Dependencies = slices.Compact(r.Dependencies)
	return r
}
