// Package scenario compiles declarative plans against a frozen service catalog.
package scenario

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/registry"
	"github.com/Shemistan/taskcheck/schemas/v1"
)

type Actor struct {
	ID      string `json:"actor_id"`
	Role    string `json:"role"`
	Subject string `json:"fixture_subject"`
}
type Session struct {
	ID     string `json:"session_id"`
	Actor  string `json:"actor_ref"`
	Method string `json:"method"`
}
type Action struct {
	Requires    []string       `json:"requires,omitempty"`
	Independent string         `json:"independent_of,omitempty"`
	ID          string         `json:"step_id"`
	Operation   string         `json:"operation_id"`
	Actor       string         `json:"actor_ref,omitempty"`
	Session     string         `json:"session_ref,omitempty"`
	Args        map[string]any `json:"args"`
	short       bool
}

func (a *Action) UnmarshalJSON(data []byte) error {
	if len(data) > 0 && data[0] == '"' {
		var id string
		if err := json.Unmarshal(data, &id); err != nil {
			return err
		}
		*a = Action{ID: id, Operation: id, Args: map[string]any{}, short: true}
		return nil
	}
	type plain Action
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	dec.UseNumber()
	return dec.Decode((*plain)(a))
}

type Ref struct {
	Ref string `json:"ref"`
}
type Assertion struct {
	ID            string   `json:"assertion_id"`
	Obligation    string   `json:"obligation_id"`
	Criterion     string   `json:"criterion_id,omitempty"`
	Policy        string   `json:"policy_id,omitempty"`
	Actor         string   `json:"actor_ref"`
	Session       string   `json:"session_ref"`
	Surface       string   `json:"surface"`
	Preconditions []string `json:"preconditions"`
	Actual        Ref      `json:"actual"`
	Expected      any      `json:"expected"`
	Comparator    string   `json:"comparator"`
	Version       int      `json:"comparator_version"`
	Sources       []string `json:"source_refs"`
}
type Scenario struct {
	ID         string      `json:"scenario_id"`
	Subject    string      `json:"subject_id"`
	Service    string      `json:"service_id"`
	Units      []string    `json:"unit_ids"`
	Check      string      `json:"check_id"`
	Principal  string      `json:"principal"`
	Actors     []Actor     `json:"actors"`
	Sessions   []Session   `json:"sessions"`
	Fixture    string      `json:"fixture"`
	Actions    []Action    `json:"actions"`
	Assertions []Assertion `json:"assertions"`
}
type Compiled struct {
	Scenario
	RegistryDigest string `json:"registry_digest"`
	Digest         string `json:"digest"`
}

// Requirement is supplied by the trusted planner, independently of the model.
type Requirement struct {
	Criterion, Policy, Effect string
	Sources                   []string
	ComparableBaseline        bool
}
type Context struct {
	Allowed      []string
	Requirements map[string]Requirement
}

func Decode(raw []byte) (Scenario, error) {
	var s Scenario
	if len(raw) > 1<<20 {
		return s, errors.New("scenario too large")
	}
	if err := schemas.Decode(raw, new(json.RawMessage)); err != nil {
		return s, err
	}
	if err := schemas.Validate("service_scenario", raw); err != nil {
		return s, err
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	err := d.Decode(&s)
	return s, err
}

type step struct {
	action Action
	op     registry.Operation
	index  int
}
type steps map[string]step

func (seen steps) resolve(ref string) (step, string, error) {
	id, key, ok := strings.Cut(ref, ".")
	source, exists := seen[id]
	if !ok || !exists || source.op.Outputs[key] == "" {
		return step{}, "", fmt.Errorf("unknown or future output %q", ref)
	}
	return source, source.op.Outputs[key], nil
}
func (seen steps) value(v any, t, origin string, maxRows int, before string) error {
	if ref, ok := v.(Ref); ok {
		v = map[string]any{"ref": ref.Ref}
	}
	if m, ok := v.(map[string]any); ok {
		ref, ok := m["ref"].(string)
		if !ok || len(m) != 1 {
			return errors.New("invalid expression")
		}
		s, got, err := seen.resolve(ref)
		if err != nil {
			return err
		}
		if before != "" && s.index >= seen[before].index || origin == "literal" || (origin == "fixture" || before != "") && s.op.Effect != "fixture_write" {
			return errors.New("untrusted or self-referential expectation")
		}
		if got != t {
			return fmt.Errorf("expected %s, got %s", t, got)
		}
		return nil
	}
	if a, ok := array(v); ok {
		item, ok := element(t)
		if !ok || len(a) > maxRows {
			return errors.New("invalid array or max_rows exceeded")
		}
		for _, itemValue := range a {
			if err := seen.value(itemValue, item, origin, maxRows, before); err != nil {
				return err
			}
		}
		return nil
	}
	if origin == "fixture" || origin == "ref" {
		return errors.New("reference required")
	}
	if text, ok := v.(string); ok && before == "" && (strings.ContainsAny(text, "\r\n\x00") || strings.Contains(text, "://") || strings.HasPrefix(text, "//")) {
		return errors.New("invalid argument")
	}
	if !matches(v, t) {
		return fmt.Errorf("expected %s", t)
	}
	return nil
}

func Compile(a registry.Approval, s Scenario, ctx Context) (Compiled, error) {
	svc := a.Service
	if err := svc.Validate(); err != nil {
		return Compiled{}, err
	}
	if a.Digest != svc.Digest() || svc.Subject != s.Subject || svc.ID != s.Service || !slices.Contains(ctx.Allowed, s.Check) || !slices.Equal(s.Units, svc.UnitIDs()) || !slices.Contains(svc.Fixtures, s.Fixture) {
		return Compiled{}, errors.New("scenario: unapproved binding")
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return Compiled{}, err
	}
	// Freeze mutable maps/slices and normalize all JSON numbers without float64.
	normalized, err := Decode(raw)
	if err != nil {
		return Compiled{}, err
	}
	for i, v := range s.Actions {
		normalized.Actions[i].short = v.short
	}
	s = normalized
	var c registry.Check
	for _, check := range svc.Checks {
		if check.ID == s.Check {
			c = check
			break
		}
	}
	if c.ID == "" || len(s.Actions) > c.Limits.Steps {
		return Compiled{}, errors.New("check_id or max_steps invalid")
	}
	roles, sessions := map[string]string{}, map[string]string{}
	for _, v := range s.Actors {
		if roles[v.ID] != "" || svc.Roles[v.Role] == "" {
			return Compiled{}, errors.New("actors: duplicate or unknown role")
		}
		roles[v.ID] = v.Role
	}
	for _, v := range s.Sessions {
		if sessions[v.ID] != "" || roles[v.Actor] == "" || svc.Roles[roles[v.Actor]] != v.Method {
			return Compiled{}, errors.New("sessions: invalid binding")
		}
		sessions[v.ID] = v.Actor
	}
	if len(roles) == 0 && svc.Roles[s.Principal] == "" || len(roles) > 0 && s.Principal != "" {
		return Compiled{}, errors.New("ambiguous principal")
	}
	ops := map[string]registry.Operation{}
	for _, op := range c.Operations {
		if !op.Excluded {
			ops[op.ID] = op
		}
	}
	counts := map[string]int{}
	for _, v := range s.Actions {
		counts[v.Operation]++
	}
	seen := steps{}
	next := c.First
	for i, v := range s.Actions {
		op, ok := ops[v.Operation]
		if !ok {
			return Compiled{}, fmt.Errorf("actions[%d]: unsupported operation %q", i, v.Operation)
		}
		if _, duplicate := seen[v.ID]; duplicate || v.short && counts[v.Operation] != 1 || !slices.Contains(next, v.Operation) {
			return Compiled{}, fmt.Errorf("actions[%d]: duplicate or forbidden transition", i)
		}
		role := s.Principal
		if len(roles) > 0 {
			role = roles[v.Actor]
			if role == "" || sessions[v.Session] != v.Actor {
				return Compiled{}, fmt.Errorf("actions[%d]: missing actor/session", i)
			}
		} else if v.Actor != "" || v.Session != "" {
			return Compiled{}, errors.New("undeclared actor/session")
		}
		if !slices.Contains(op.Roles, role) {
			return Compiled{}, fmt.Errorf("actions[%d]: role denied", i)
		}
		for _, key := range slices.Sorted(maps.Keys(op.Inputs)) {
			if _, ok := v.Args[key]; !ok && op.Inputs[key].Required {
				return Compiled{}, fmt.Errorf("actions[%d].args.%s required", i, key)
			}
		}
		for _, key := range slices.Sorted(maps.Keys(v.Args)) {
			arg := v.Args[key]
			spec, ok := op.Inputs[key]
			field := fmt.Sprintf("actions[%d].args.%s", i, key)
			if !ok {
				return Compiled{}, fmt.Errorf("%s: unknown", field)
			}
			if err := seen.value(arg, spec.Type, spec.Source, c.Limits.Rows, ""); err != nil {
				return Compiled{}, fmt.Errorf("%s: %w", field, err)
			}
			if len(spec.Enum) > 0 {
				val, ok := arg.(string)
				if !ok || !slices.Contains(spec.Enum, val) {
					return Compiled{}, fmt.Errorf("%s: enum", field)
				}
			}
			if spec.Rows || key == "limit" || key == "rows" || key == "page_size" {
				if !withinRows(arg, c.Limits.Rows) {
					return Compiled{}, fmt.Errorf("%s: max_rows", field)
				}
			}
		}
		seen[v.ID] = step{v, op, i}
		next = op.Next
	}
	ids := map[string]bool{}
	for i, v := range s.Assertions {
		req, ok := ctx.Requirements[v.Obligation]
		if !ok || ids[v.ID] || v.Criterion != req.Criterion || v.Policy != req.Policy || !slices.Equal(req.Sources, v.Sources) {
			return Compiled{}, fmt.Errorf("assertions[%d]: unknown, duplicate or ungrounded", i)
		}
		ids[v.ID] = true
		from, t, err := seen.resolve(v.Actual.Ref)
		if err != nil {
			return Compiled{}, err
		}
		if from.action.Actor != v.Actor || from.action.Session != v.Session || from.op.Surface != v.Surface || !slices.Equal(v.Preconditions, from.op.Preconditions) || !slices.Contains(from.op.Comparators, v.Comparator) {
			return Compiled{}, fmt.Errorf("assertions[%d]: denied comparison or observation binding", i)
		}
		expected, err := expectedType(t, v.Comparator, req, from.op.Effect)
		if err != nil {
			return Compiled{}, fmt.Errorf("assertions[%d]: %w", i, err)
		}
		if err = seen.value(v.Expected, expected, "", c.Limits.Rows, from.action.ID); err != nil {
			return Compiled{}, fmt.Errorf("assertions[%d].expected: %w", i, err)
		}
	}
	return Compiled{s, a.Digest, digest(a.Digest, s)}, nil
}

func digest(registryDigest string, s Scenario) string {
	return domain.Digest([]any{"service-scenario-v1", registryDigest, s})
}
