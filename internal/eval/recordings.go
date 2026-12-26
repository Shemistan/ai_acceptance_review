package eval

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/Shemistan/taskcheck/internal/app"
	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/criteria"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/planner"
	"github.com/Shemistan/taskcheck/internal/providers"
	"github.com/Shemistan/taskcheck/internal/registry"
	"github.com/Shemistan/taskcheck/internal/routing"
	"github.com/Shemistan/taskcheck/internal/scenario"
)

// A recording selects actions, never outcomes. It is shared by both versions
// of the ticket. Neither the manual selection nor the answer key is in it.
type recording struct {
	Reviewer, Blind, Correction, Omit []string
}
type condition struct {
	Then, Effect, Field, Comparator, Fixture, Surface string
	Visual                                            bool
	Expected                                          any
	Actions                                           []scenario.Action
}
type recipe struct {
	condition
	name, signature string
	catalog         planner.Catalog
	op              registry.Operation
}
type recipes map[string]recipe

func bind(defs map[string]condition, catalog []planner.Catalog) recipes {
	out := recipes{}
	for id, d := range defs {
		if len(d.Actions) == 0 {
			out[id] = recipe{condition: d, name: id}
			continue
		}
		last := d.Actions[len(d.Actions)-1]
		for _, c := range catalog {
			for _, op := range c.Operations {
				if op.ID == last.Operation && (d.Fixture == "" || slices.Contains(c.Fixtures, d.Fixture)) {
					v := recipe{condition: d, name: id, catalog: c, op: op}
					s := v.scenario(domain.Obligation{})
					v.signature = actionKey(s, s.Assertions[0])
					out[id] = v
				}
			}
		}
	}
	return out
}
func (r recipes) draft(text string, keys []string) (criteria.Extraction, error) {
	v := criteria.Extraction{Version: 1}
	for i, k := range keys {
		d, ok := r[k]
		if !ok {
			return v, fmt.Errorf("unavailable recorded operation %q", k)
		}
		surface, role, kind := d.Surface, "", "behavior"
		if len(d.Actions) > 0 {
			surface, role = d.op.Surface, d.op.Roles[0]
		}
		if d.Visual {
			kind = "visual"
		}
		v.Criteria = append(v.Criteria, domain.Criterion{ID: fmt.Sprintf("AC-%02d", i+1), Source: domain.Quote{ID: "T1", Text: text, End: len(text), StartLine: 1, EndLine: 1}, Preconditions: []domain.Quote{}, Given: role, When: k, Then: d.Then, EffectType: d.Effect, Surfaces: []string{surface}, Evidence: []string{kind}, Mandatory: true})
	}
	return v, nil
}

func (d recipe) scenario(o domain.Obligation) scenario.Scenario {
	c := d.catalog
	s := scenario.Scenario{ID: d.name, Subject: "main", Check: c.Check, Service: c.Service, Units: c.Units, Fixture: c.Fixtures[0], Principal: d.op.Roles[0], Actors: []scenario.Actor{}, Sessions: []scenario.Session{}, Actions: d.Actions}
	if d.Fixture != "" {
		s.Fixture = d.Fixture
	}
	last := s.Actions[len(s.Actions)-1]
	if last.Actor != "" {
		s.Principal = ""
		s.Actors = []scenario.Actor{{ID: "one", Role: "student", Subject: "s1"}, {ID: "two", Role: "student", Subject: "s2"}}
		s.Sessions = []scenario.Session{{ID: "first", Actor: "one", Method: "session"}, {ID: "second", Actor: "two", Method: "session"}, {ID: "fresh", Actor: "one", Method: "session"}}
	}
	s.Assertions = []scenario.Assertion{{ID: d.name, Obligation: o.ID, Criterion: o.Criterion, Surface: d.op.Surface, Actor: last.Actor, Session: last.Session, Preconditions: d.op.Preconditions, Actual: scenario.Ref{Ref: last.ID + "." + d.Field}, Comparator: d.Comparator, Version: 1, Expected: d.Expected, Sources: []string{"T1"}}}
	return s
}
func (d recipe) script(o domain.Obligation) domain.Scenario {
	s := d.scenario(o)
	raw, _ := json.Marshal(s)
	return domain.Scenario{ID: s.ID, Subject: s.Subject, Check: s.Check, Criteria: []string{o.Criterion}, Script: raw}
}
func (r recipes) scripts(obs []domain.Obligation, omit []string) []domain.Scenario {
	out := []domain.Scenario{}
	for _, o := range obs {
		d := r[o.Action]
		if len(d.Actions) > 0 && !slices.Contains(omit, o.Action) {
			out = append(out, d.script(o))
		}
	}
	return out
}

// Each assessment gets a new isolated adapter. It has no filesystem handle,
// version selector, previous reports, grades or transport credentials.
type replayModel struct {
	recording
	recipes recipes
}

func (*replayModel) Probe(context.Context, config.Profile) (providers.Capabilities, error) {
	return providers.Capabilities{Text: true, Structured: true, Local: true}, nil
}
func (m *replayModel) Run(ctx context.Context, inv providers.Invocation) (providers.Completion, error) {
	if err := ctx.Err(); err != nil {
		return providers.Completion{}, err
	}
	var reply any
	switch inv.Purpose {
	case "extract", "audit":
		var input struct {
			Targets    []criteria.Target
			Draft      []domain.Criterion `json:"criteria"`
			Correction []domain.Fragment
		}
		if json.Unmarshal(inv.Data, &input) != nil || len(input.Targets) != 1 {
			return providers.Completion{}, providers.ErrInvalid
		}
		if inv.Purpose == "extract" {
			keys := m.Blind
			if inv.Role != "requirements-extractor" {
				keys = m.Reviewer
			}
			if len(input.Correction) > 0 {
				keys = m.Correction
			}
			d, err := m.recipes.draft(input.Targets[0].Text, keys)
			if err != nil {
				return providers.Completion{}, err
			}
			reply = d
		} else {
			a := criteria.Audit{Version: 1}
			for _, c := range input.Draft {
				a.Fragments = append(a.Fragments, domain.Fragment{Source: c.Source, Decision: "mapped", Criterion: c.ID})
			}
			if len(m.Correction) > len(input.Draft) && len(input.Draft) > 0 {
				a.Fragments = append(a.Fragments, domain.Fragment{Source: input.Draft[0].Source, Decision: "missing", Reason: "Не разобрано составное условие"})
			}
			reply = a
		}
	case "plan":
		var input struct{ Obligations []domain.Obligation }
		if json.Unmarshal(inv.Data, &input) != nil {
			return providers.Completion{}, providers.ErrInvalid
		}
		var omit []string
		if inv.Role == "senior-developer" {
			omit = m.Omit
		}
		reply = routing.Response{Version: 1, Assignments: []routing.Proposal{}, Scenarios: m.recipes.scripts(input.Obligations, omit)}
	case "review":
		var packet app.ReviewPacket
		if err := json.Unmarshal(inv.Data, &packet); err != nil {
			return providers.Completion{}, err
		}
		result := app.ReviewResult{Version: 1, Candidates: []domain.Candidate{}, Limitations: []string{}}
		// The recording raises hypotheses about the cause. It cannot confirm
		// or remove a counterexample established by the executor.
		for _, v := range packet.Observations {
			if !v.Verified || v.Result != "violated" || len(packet.Changes) == 0 {
				continue
			}
			for _, o := range packet.Obligations {
				if v.Obligation != o.ID {
					continue
				}
				result.Candidates = append(result.Candidates, domain.Candidate{
					Title: "Проверить причину нарушения", Cause: o.ID, Condition: o.Effect, Severity: "high", Criteria: []string{o.Criterion},
					Expected: o.Effect, Actual: v.Result, Reproduce: []string{v.Scenario, v.Assertion}, Evidence: v.Evidence,
					Location: domain.Location{Subject: "main", Side: "head", Path: packet.Changes[0].Path, Line: 1},
				})
			}
		}
		reply = result
	case "skeptic", "arbiter":
		var input dispute
		if err := json.Unmarshal(inv.Data, &input); err != nil {
			return providers.Completion{}, err
		}
		reply = domain.Adjudication{Job: inv.Job, Finding: input.ID, Decision: "unresolved", Reason: "Причина не установлена по фрагменту кода", Support: []string{}, Counter: []string{}}
	default:
		return providers.Completion{}, errors.New("unsupported model job")
	}
	raw, err := json.Marshal(reply)
	return providers.Completion{Result: raw, Model: "recording"}, err
}
