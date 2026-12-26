// Package discovery indexes data in a captured snapshot. No filesystem,
// package loaders, build tools or project configuration code are involved.
package discovery

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/Shemistan/taskcheck/internal/openapi"
	"github.com/Shemistan/taskcheck/internal/policy"
	"github.com/Shemistan/taskcheck/internal/snapshot"
)

type Unit struct {
	ID       string `json:"unit_id"`
	Service  string `json:"service_id"`
	Root     string `json:"root"`
	Stack    string `json:"stack"`
	Manifest string `json:"manifest"`
	Kind     string `json:"kind"`
	Name     string `json:"name,omitempty"`
}

// A signal is an observation, never an executable instruction or a grant.
type Signal struct {
	Unit       string `json:"unit_id"`
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	Source     string `json:"source"`
	Line       int    `json:"line"`
	Confidence string `json:"confidence"`
	Target     string `json:"target_unit,omitempty"`
}
type Interface struct {
	Service    string `json:"service_id"`
	Unit       string `json:"unit_id"`
	Source     string `json:"source"`
	Line       int    `json:"line,omitempty"`
	Confidence string `json:"confidence"`
	Handler    string `json:"handler,omitempty"`
	openapi.Operation
}
type Result struct {
	Version      int         `json:"schema_version"`
	Snapshot     string      `json:"snapshot_id"`
	Subject      string      `json:"subject_id"`
	Apps         []string    `json:"applications"`
	Units        []Unit      `json:"units"`
	Dependencies []string    `json:"dependencies"`
	Capabilities []string    `json:"capabilities"`
	Approved     []string    `json:"approved"`
	Executed     []string    `json:"executed"`
	Gaps         []string    `json:"gaps"`
	Signals      []Signal    `json:"signals"`
	Interfaces   []Interface `json:"interfaces"`
}
type index struct {
	Result
	roots map[string]map[string]int
	files map[string][]byte
}

func (x *index) add(root, stack, manifest, kind, name string) int {
	if x.roots[root] == nil {
		x.roots[root] = map[string]int{}
	}
	if i, ok := x.roots[root][stack]; ok {
		return i
	}
	service := fmt.Sprintf("app-%x", sha256.Sum256([]byte(root)))[:20]
	i := len(x.Units)
	x.roots[root][stack] = i
	x.Units = append(x.Units, Unit{service + "-" + stack, service, root, stack, manifest, kind, name})
	return i
}
func (x *index) owner(file, stack string) int {
	for dir := path.Dir(file); ; dir = path.Dir(dir) {
		units := x.roots[dir]
		if i, ok := units[stack]; ok {
			return i
		}
		if len(units) > 0 {
			return units[slices.Min(slices.Collect(maps.Keys(units)))]
		}
		if dir == "." {
			return -1
		}
	}
}
func (x *index) signal(i int, kind, name, file string, line int, confidence string) {
	if name == "" || len(name) > 512 || strings.ContainsAny(name, "\r\n\x00") {
		return
	}
	if len(x.Signals) >= 50000 {
		x.gap(file + ": signal_limit")
		return
	}
	unit := ""
	if i >= 0 {
		unit = x.Units[i].ID
	}
	x.Signals = append(x.Signals, Signal{unit, kind, name, file, line, confidence, ""})
}
func (x *index) gap(reason string) {
	if len(x.Gaps) < 50000 && len(reason) <= 8192 {
		x.Gaps = append(x.Gaps, reason)
	}
}
func sorted(values []string) []string { slices.Sort(values); return slices.Compact(values) }

var module = regexp.MustCompile(`(?m)^\s*module\s+([^\s]+)`)
var workspace = regexp.MustCompile(`(?m)^\s*(?:use\s+)?(\./[^\s)]+)`)
var apiMarker = regexp.MustCompile(`(?m)(?:^|[,{])\s*["']?openapi["']?\s*:`)

func (x *index) manifest(file string, data []byte) {
	root := path.Dir(file)
	switch path.Base(file) {
	case "go.work":
		for _, m := range workspace.FindAllSubmatch(data, 1024) {
			x.signal(-1, "workspace", string(m[1]), file, 1, "declared")
		}
	case "go.mod":
		name := ""
		if m := module.FindSubmatch(data); m != nil {
			name = strings.Trim(string(m[1]), `"`)
		} else {
			x.gap(file + ": invalid_manifest")
		}
		x.add(root, "go", file, "library", name)
	case "package.json":
		var p struct {
			Name, Main, Module                     string
			Scripts, Dependencies, DevDependencies map[string]json.RawMessage
			Workspaces                             json.RawMessage
		}
		if json.Unmarshal(data, &p) != nil {
			x.gap(file + ": invalid_manifest")
			return
		}
		kind := "library"
		if len(p.Workspaces) > 0 {
			kind = "workspace"
		}
		i := x.add(root, "js", file, kind, p.Name)
		var dirs []string
		if json.Unmarshal(p.Workspaces, &dirs) != nil {
			var ws struct{ Packages []string }
			if json.Unmarshal(p.Workspaces, &ws) == nil {
				dirs = ws.Packages
			}
		}
		for _, dir := range dirs {
			x.signal(i, "workspace", dir, file, 1, "declared")
		}
		for _, name := range slices.Sorted(maps.Keys(p.Scripts)) {
			switch name {
			case "dev", "start", "serve":
				x.Units[i].Kind = "client"
			case "test", "build":
			default:
				continue
			}
			x.signal(i, "script", name, file, 1, "declared")
		}
		for _, entry := range []string{p.Main, p.Module} {
			x.signal(i, "entry", entry, file, 1, "declared")
		}
		for _, deps := range []map[string]json.RawMessage{p.Dependencies, p.DevDependencies} {
			for _, name := range slices.Sorted(maps.Keys(deps)) {
				if len(name) > 128 || strings.ContainsAny(name, "\r\n\t") {
					continue
				}
				x.Dependencies = append(x.Dependencies, file+"#"+name)
				x.signal(i, "import", name, file, 1, "declared")
				switch name {
				case "vitest", "jest", "playwright", "@playwright/test", "cypress":
					x.signal(i, "test_tool", name, file, 1, "declared")
				case "next", "react-dom", "@angular/core":
					x.Units[i].Kind = "client"
				}
			}
		}
	case "Cargo.toml", "pyproject.toml", "pom.xml", "requirements.txt", "Gemfile", "composer.json":
		stack := map[string]string{"Cargo.toml": "rust", "pyproject.toml": "python", "pom.xml": "java", "requirements.txt": "python", "Gemfile": "ruby", "composer.json": "php"}[path.Base(file)]
		x.add(root, stack, file, "application", "")
	case "Dockerfile", "go.sum", "yarn.lock", "pnpm-lock.yaml", "package-lock.json", "compose.yml", "compose.yaml", "docker-compose.yml", "docker-compose.yaml":
	default:
		return
	}
	x.Capabilities = append(x.Capabilities, file)
}

func Index(s snapshot.Snapshot) Result {
	x := index{Result: Result{Version: 1, Snapshot: s.ID, Subject: "main", Dependencies: []string{}, Capabilities: []string{}, Approved: []string{}, Executed: []string{}, Gaps: []string{}, Signals: []Signal{}, Interfaces: []Interface{}}, roots: map[string]map[string]int{}, files: map[string][]byte{}}
	total := 0
	for n, f := range s.Files {
		if n >= 50000 {
			x.gap(f.Path + ": file_limit")
			break
		}
		if f.Omitted != "" {
			x.gap(f.Path + ": " + f.Omitted)
			continue
		}
		if f.Binary || f.Mode == "120000" || !pathIsLocal(f.Path) || policy.Excluded(f.Path, nil) || strings.Count(f.Path, "/") > 64 || len(f.Data) > snapshot.MaxFile || total+len(f.Data) > 128<<20 {
			x.gap(f.Path + ": excluded or limit")
			continue
		}
		total += len(f.Data)
		if policy.Sensitive(string(f.Data)) {
			x.gap(f.Path + ": sensitive")
			continue
		}
		x.files[f.Path] = f.Data
	}
	names := slices.Sorted(maps.Keys(x.files))
	for _, name := range names {
		x.manifest(name, x.files[name])
	}
	if len(x.Units) == 0 {
		x.add(".", "unknown", "", "application", "")
		x.gap("unknown_stack")
	}
	// Separate executables under a shared Go module before assigning routes.
	for _, file := range names {
		if path.Ext(file) == ".go" && !strings.HasSuffix(file, "_test.go") && mainPackage.Match(x.files[file]) {
			i := x.owner(file, "go")
			if i >= 0 && x.Units[i].Stack == "go" {
				u := x.Units[i]
				if dir := path.Dir(file); dir != u.Root {
					i = x.add(dir, "go", u.Manifest, "service", "")
				}
				x.Units[i].Kind = "service"
			}
		}
	}
	for _, file := range names {
		data := x.files[file]
		stack := ""
		switch path.Ext(file) {
		case ".go":
			stack = "go"
		case ".js", ".ts", ".jsx", ".tsx", ".mjs", ".cjs":
			stack = "js"
		}
		i := x.owner(file, stack)
		if i < 0 && len(x.Units) == 1 {
			i = 0
		}
		if i >= 0 {
			switch stack {
			case "go":
				x.goFile(i, file, data)
			case "js":
				x.web(i, file, data)
			}
		}
		x.hints(i, file, data)
		if slices.Contains([]string{".yaml", ".yml", ".json"}, path.Ext(file)) && (apiMarker.Match(data) || bytes.Contains(data, []byte(`"openapi"`))) {
			if i < 0 || x.Units[i].Kind == "workspace" {
				x.gap(file + ": ambiguous service")
				continue
			}
			u := x.Units[i]
			res, err := openapi.Parse(u.Service, file, x.files)
			if err != nil {
				x.gap(file + ": " + err.Error())
				continue
			}
			for _, gap := range res.Gaps {
				x.gap(gap)
			}
			for _, op := range res.Operations {
				x.addInterface(i, Interface{Service: u.Service, Unit: u.ID, Source: file, Confidence: "declared", Operation: op})
			}
		}
	}
	x.connect()
	for _, u := range x.Units {
		if u.Kind != "workspace" && u.Kind != "library" {
			x.Apps = append(x.Apps, u.Service)
		}
	}
	if len(x.Apps) == 0 {
		for _, u := range x.Units {
			x.Apps = append(x.Apps, u.Service)
		}
	}
	x.Apps = sorted(x.Apps)
	x.Dependencies = sorted(x.Dependencies)
	x.Capabilities = sorted(x.Capabilities)
	x.Gaps = sorted(x.Gaps)
	return x.Result
}
func pathIsLocal(p string) bool {
	return p != "" && p != "." && path.Clean(p) == p && p != ".." && !strings.HasPrefix(p, "../") && !path.IsAbs(p)
}
func (x *index) connect() {
	byName := map[string][]string{}
	routes := map[string][]string{}
	for _, endpoint := range x.Interfaces {
		routes[endpoint.Path] = append(routes[endpoint.Path], endpoint.Unit)
	}
	for route, ids := range routes {
		routes[route] = sorted(ids)
	}
	for _, u := range x.Units {
		if u.Name != "" {
			byName[u.Name] = append(byName[u.Name], u.ID)
		}
	}
	for i, s := range x.Signals {
		if s.Kind == "request" {
			route, _, _ := strings.Cut(s.Name, "?")
			switch ids := routes[route]; len(ids) {
			case 0:
				x.gap(fmt.Sprintf("%s:%d: unresolved request %s", s.Source, s.Line, route))
			case 1:
				x.Signals[i].Target = ids[0]
			default:
				x.gap(fmt.Sprintf("%s:%d: ambiguous request %s (%s)", s.Source, s.Line, route, strings.Join(ids[:min(10, len(ids))], ", ")))
			}
			continue
		}
		if s.Kind != "import" {
			continue
		}
		for name := s.Name; name != "." && name != "/" && name != ""; name = path.Dir(name) {
			if ids := byName[name]; len(ids) > 0 {
				if len(ids) > 1 {
					x.gap(s.Source + ": ambiguous dependency " + name)
				} else if ids[0] != s.Unit {
					x.Signals[i].Target = ids[0]
				}
				break
			}
		}
	}
}
