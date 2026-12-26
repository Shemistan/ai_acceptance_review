// Package registry defines owner-approved operations. A draft is never a grant.
package registry

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"path"
	"slices"
	"strings"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/discovery"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/policy"
	"github.com/Shemistan/taskcheck/schemas/v1"
)

type Input struct {
	Type     string   `json:"type"`
	Required bool     `json:"required"`
	Enum     []string `json:"enum,omitempty"`
	Source   string   `json:"source,omitempty"`
	Rows     bool     `json:"rows,omitempty"`
}
type Operation struct {
	ID            string            `json:"operation_id"`
	Effect        string            `json:"effect"`
	Surface       string            `json:"surface"`
	Method        string            `json:"method,omitempty"`
	Path          string            `json:"path,omitempty"`
	Roles         []string          `json:"roles"`
	Inputs        map[string]Input  `json:"inputs"`
	Outputs       map[string]string `json:"outputs"`
	Extract       map[string]string `json:"extract,omitempty"`
	Comparators   []string          `json:"comparators"`
	Preconditions []string          `json:"preconditions"`
	Next          []string          `json:"next"`
	Probe         bool              `json:"probe"`
	Excluded      bool              `json:"excluded,omitempty"`
	Source        string            `json:"source,omitempty"`
}
type Limits struct {
	Steps   int `json:"max_steps"`
	Rows    int `json:"max_rows"`
	Seconds int `json:"timeout_seconds"`
}
type Process struct {
	Unit    string   `json:"unit_id"`
	Build   []string `json:"build"`
	Start   []string `json:"start"`
	Ready   string   `json:"readiness"`
	Depends []string `json:"depends_on"`
}

// Extension is a single owner-supplied operation. Its parameters never enter
// the planner catalog or the scenario emitted by a model.
type Extension struct {
	Obligation  string          `json:"obligation_id"`
	Unit        string          `json:"unit_id"`
	Fixture     string          `json:"fixture"`
	Revision    string          `json:"revision,omitempty"`
	BuildDigest string          `json:"build_digest,omitempty"`
	Parameters  json.RawMessage `json:"parameters"`
}

type Check struct {
	Extension  *Extension  `json:"extension,omitempty"`
	TestName   string      `json:"test_name,omitempty"`
	ID         string      `json:"check_id"`
	Executor   string      `json:"executor"`
	Image      string      `json:"image"`
	Env        []string    `json:"env"`
	Limits     Limits      `json:"limits"`
	First      []string    `json:"first"`
	Operations []Operation `json:"operations"`
}
type Service struct {
	Transport   *Transport            `json:"transport,omitempty"`
	Version     int                   `json:"schema_version"`
	Revision    int                   `json:"version"`
	Subject     string                `json:"subject_id"`
	ID          string                `json:"service_id"`
	Processes   []Process             `json:"processes"`
	Stop        []string              `json:"stop_order"`
	Roles       map[string]string     `json:"roles"`
	Fixtures    []string              `json:"fixtures"`
	Cleanup     string                `json:"cleanup"`
	ProbeWrites bool                  `json:"probe_writes"`
	Checks      []Check               `json:"checks"`
	Unresolved  []string              `json:"unresolved,omitempty"`
	Suggestions []discovery.Signal    `json:"suggestions,omitempty"`
	Interfaces  []discovery.Interface `json:"interfaces,omitempty"`
}

func (s Service) Digest() string { return domain.Digest(s) }
func (s Service) UnitIDs() []string {
	var ids []string
	for _, p := range s.Processes {
		ids = append(ids, p.Unit)
	}
	return ids
}

func Decode(data []byte) (Service, error) {
	var s Service
	if err := config.Decode(data, "service_registry", &s); err != nil {
		return s, err
	}
	return s, s.Validate()
}

func safePath(p string) bool {
	u, err := url.Parse(p)
	return err == nil && strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "//") && u.Path == p && (p == "/" || path.Clean(p) == strings.TrimSuffix(p, "/")) && !strings.ContainsAny(p, "\\?#\r\n")
}
func (s Service) Validate() error {
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if err = schemas.Validate("service_registry", raw); err != nil {
		return err
	}
	if policy.Sensitive(string(raw)) {
		return errors.New("service_registry: sensitive data")
	}
	var errs []error
	if s.Transport != nil {
		errs = append(errs, s.Transport.validate(s))
	}
	problem := func(field, msg string) { errs = append(errs, fmt.Errorf("%s: %s", field, msg)) }
	if len(s.Unresolved) > 0 {
		problem("unresolved", strings.Join(s.Unresolved, ", "))
	}
	units := map[string]bool{}
	for i, p := range s.Processes {
		field := fmt.Sprintf("processes[%d]", i)
		if units[p.Unit] {
			problem(field+".unit_id", "duplicate")
		}
		for _, id := range p.Depends {
			if !units[id] {
				problem(field+".depends_on", "missing or later unit "+id)
			}
		}
		if !safePath(p.Ready) {
			problem(field+".readiness", "expected stand-relative path")
		}
		units[p.Unit] = true
	}
	stop := s.UnitIDs()
	slices.Reverse(stop)
	if !slices.Equal(stop, s.Stop) {
		problem("stop_order", "must reverse start order")
	}
	checks := map[string]bool{}
	for i, c := range s.Checks {
		prefix := fmt.Sprintf("checks[%d]", i)
		if checks[c.ID] {
			problem(prefix+".check_id", "duplicate")
		}
		checks[c.ID] = true
		surface := map[string]string{"postgres": "postgres", "events": "events", "performance": "performance", "mutation": "mutation", "external-runner-v1": "cli"}[c.Executor]
		if x := c.Extension; x != nil {
			if surface == "" || !units[x.Unit] || !slices.Contains(s.Fixtures, x.Fixture) || c.Limits.Seconds > 600 || len(c.Env) > 0 || len(c.First) != 1 || len(c.Operations) != 1 || c.First[0] != c.Operations[0].ID || c.Operations[0].Surface != surface || c.Operations[0].Excluded || c.Operations[0].Probe || len(c.Operations[0].Roles) != 1 || len(c.Operations[0].Next) > 0 || len(c.Operations[0].Inputs) > 0 {
				problem(prefix, "invalid extension binding")
			}
			if c.Executor != "performance" && (x.Revision == "" || x.BuildDigest == "") {
				problem(prefix, "missing candidate build binding")
			}
		} else if surface != "" {
			problem(prefix, "missing extension")
		}
		if c.Executor == "go" && c.TestName == "" || c.Executor != "go" && (c.TestName != "" || len(c.First) == 0 || len(c.Operations) == 0) {
			problem(prefix, "missing test name or operations")
		}
		ops := map[string]bool{}
		for j, o := range c.Operations {
			field := fmt.Sprintf("%s.operations[%d]", prefix, j)
			if _, ok := ops[o.ID]; ok {
				problem(field+".operation_id", "duplicate")
			}
			ops[o.ID] = !o.Excluded
			if o.Excluded {
				continue
			}
			if o.Path != "" && !safePath(o.Path) || strings.HasPrefix(o.Surface, "http_") && (o.Path == "" || o.Method == "") {
				problem(field+".path", "method and stand-relative path required")
			}
			if (o.Effect == "fixture_write") != (o.Surface == "fixture") {
				problem(field+".effect", "fixture writes require a separate fixture operation")
			}
			if c.Extension == nil && slices.Contains([]string{"cli", "events", "mutation", "performance", "postgres"}, o.Surface) {
				problem(field+".surface", "matching extension required")
			}
			if o.Surface == "browser" && c.Executor != "browser" {
				problem(field+".surface", "browser executor required")
			}
			if o.Effect == "read" && o.Method != "" && !slices.Contains([]string{"GET", "HEAD", "OPTIONS"}, o.Method) {
				problem(field+".method", "unsafe read")
			}
			if len(o.Roles) == 0 {
				problem(field+".roles", "missing roles")
			}
			for _, role := range o.Roles {
				if s.Roles[role] == "" {
					problem(field+".roles", "unknown role "+role)
				}
			}
			for _, name := range slices.Sorted(maps.Keys(o.Inputs)) {
				v := o.Inputs[name]
				if len(v.Enum) > 0 && v.Type != "string" || v.Rows && v.Type != "integer" {
					problem(field+".inputs."+name, "incompatible constraint")
				}
			}
			for _, name := range slices.Sorted(maps.Keys(o.Extract)) {
				if o.Outputs[name] == "" {
					problem(field+".extract."+name, "unknown output")
				}
				binding := o.Extract[name]
				if strings.HasPrefix(binding, "header:") {
					header := strings.ToLower(strings.TrimPrefix(binding, "header:"))
					if !validID.MatchString(header) || slices.Contains([]string{"cookie", "set-cookie", "authorization", "proxy-authorization"}, header) {
						problem(field+".extract."+name, "invalid or private header")
					}
				} else if o.Surface == "http_json" && binding != "$status" && !strings.HasPrefix(binding, "/") {
					problem(field+".extract."+name, "expected JSON Pointer")
				}
			}
			if len(o.Outputs) == 0 {
				problem(field+".outputs", "missing typed outputs")
			}
		}
		for _, id := range c.First {
			if !ops[id] {
				problem(prefix+".first", "unknown or excluded operation "+id)
			}
		}
		for j, o := range c.Operations {
			if !o.Excluded {
				for _, id := range o.Next {
					if !ops[id] {
						problem(fmt.Sprintf("%s.operations[%d].next", prefix, j), "unknown or excluded operation "+id)
					}
				}
			}
		}
	}
	return errors.Join(errs...)
}

func Draft(d discovery.Result, id string) (Service, error) {
	if len(d.Apps) == 0 {
		return Service{}, errors.New("нет приложений в снимке")
	}
	if id == "" && len(d.Apps) == 1 {
		id = d.Apps[0]
	}
	if !slices.Contains(d.Apps, id) {
		var choices []string
		for _, unit := range d.Units {
			if slices.Contains(d.Apps, unit.Service) {
				choices = append(choices, fmt.Sprintf("%s (%s, %q)", unit.Service, unit.Stack, unit.Root))
			}
		}
		return Service{}, fmt.Errorf("выберите приложение %s, например taskcheck init --service --id %s", strings.Join(choices, ", "), d.Apps[0])
	}
	s := Service{Version: 1, Revision: 1, Subject: d.Subject, ID: id, Roles: map[string]string{}, Fixtures: []string{}, Unresolved: []string{"processes.build/start/readiness", "roles and identity", "fixtures", "cleanup", "checks.image/limits/first", "operation permissions and output mappings"}}
	for _, u := range d.Units {
		if u.Service != id {
			continue
		}
		s.Processes = append(s.Processes, Process{Unit: u.ID, Build: []string{}, Start: []string{}, Depends: []string{}})
	}
	s.Stop = s.UnitIDs()
	slices.Reverse(s.Stop)
	for _, v := range d.Signals {
		if slices.Contains(s.Stop, v.Unit) && (v.Target != "" || slices.Contains([]string{"entry", "infrastructure", "script", "storage", "test_tool", "workspace", "readiness_candidate", "port"}, v.Kind)) {
			s.Suggestions = append(s.Suggestions, v)
		}
	}
	c := Check{ID: id + "-http", Executor: "http", Env: []string{}, First: []string{}, Operations: []Operation{}}
	seen := map[string]bool{}
	for _, v := range d.Interfaces {
		if v.Service != id {
			continue
		}
		s.Interfaces = append(s.Interfaces, v)
		if seen[v.ID] {
			s.Unresolved = append(s.Unresolved, "ambiguous operation "+v.ID)
			continue
		}
		seen[v.ID] = true
		op := Operation{ID: v.ID, Path: v.Path, Method: v.Method, Source: v.Source + v.Pointer, Inputs: map[string]Input{}, Outputs: map[string]string{}, Roles: []string{}, Comparators: []string{}, Preconditions: []string{}, Next: []string{}}
		if v.Line > 0 {
			op.Source = fmt.Sprintf("%s:%d", v.Source, v.Line)
		}
		if v.Method == "GET" || v.Method == "HEAD" {
			op.Effect = "read"
		}
		for _, p := range v.Parameters {
			op.Inputs[p.Name] = Input{Type: p.Type, Required: p.Required}
		}
		for _, resp := range v.Responses {
			switch resp.Media {
			case "application/json":
				op.Surface = "http_json"
			case "text/csv":
				op.Surface = "http_csv"
			case "text/html":
				op.Surface = "http_html"
			}
		}
		c.Operations = append(c.Operations, op)
	}
	s.Checks = []Check{c}
	return s, nil
}
