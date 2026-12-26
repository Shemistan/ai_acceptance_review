package planner

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/policy"
	"github.com/Shemistan/taskcheck/internal/registry"
	"github.com/Shemistan/taskcheck/internal/scenario"
)

// Catalog excludes credentials, command lines and private transport bindings.
type Catalog struct {
	Service    string               `json:"service_id"`
	Units      []string             `json:"unit_ids"`
	Roles      map[string]string    `json:"roles"`
	Fixtures   []string             `json:"fixtures"`
	Check      string               `json:"check_id"`
	Executor   string               `json:"executor"`
	First      []string             `json:"first"`
	Operations []registry.Operation `json:"operations"`
	Limits     registry.Limits      `json:"limits"`
}

type Catalogs map[string]registry.Approval

func (c Catalogs) Digests() map[string]string {
	if len(c) == 0 {
		return nil
	}
	m := map[string]string{}
	for id, a := range c {
		m[id] = a.Digest
	}
	return m
}

func (c Catalogs) Offer(allowed []string) []Catalog {
	var result []Catalog
	for _, id := range slices.Sorted(maps.Keys(c)) {
		s := c[id].Service
		for _, check := range s.Checks {
			if !slices.Contains(allowed, check.ID) {
				continue
			}
			entry := Catalog{s.ID, s.UnitIDs(), s.Roles, s.Fixtures, check.ID, check.Executor, check.First, nil, check.Limits}
			for _, op := range check.Operations {
				if op.Excluded || op.Effect != "read" && (s.Transport == nil || !s.Transport.Writes) {
					continue
				}
				op.Path, op.Source, op.Extract = "", "", nil
				entry.Operations = append(entry.Operations, op)
			}
			result = append(result, entry)
		}
	}
	return result
}

type Compiled struct {
	Plan     scenario.Compiled
	Context  scenario.Context
	Approval registry.Approval
	Check    registry.Check
}

func (c Catalogs) Compile(p domain.Plan, item domain.Scenario, rules []policy.Rule, allowed []string) (Compiled, error) {
	var out Compiled
	denied := errors.New("unapproved check or registry")
	if !slices.Contains(allowed, item.Check) {
		return out, denied
	}
	var script scenario.Scenario
	if len(item.Script) > 0 {
		var err error
		script, err = scenario.Decode(item.Script)
		if err != nil || script.ID != item.ID || script.Subject != item.Subject || script.Check != item.Check {
			return out, errors.New("scenario binding mismatch")
		}
	}
	for id, a := range c {
		if script.Service != "" && id != script.Service || p.Registries[id] != a.Digest {
			continue
		}
		for _, ck := range a.Service.Checks {
			if ck.ID == item.Check {
				if out.Check.ID != "" {
					return out, denied
				}
				out.Approval, out.Check = a, ck
			}
		}
	}
	svc := out.Approval.Service
	if out.Check.ID == "" || svc.Subject != item.Subject || svc.Transport == nil {
		return out, denied
	}
	if x := out.Check.Extension; x != nil {
		if len(item.Script) != 0 || len(item.Criteria) != 1 || len(out.Check.Operations) != 1 || svc.Validate() != nil {
			return out, denied
		}
		op := out.Check.Operations[0]
		if op.Effect != "read" && !svc.Transport.Writes || (out.Check.Executor == "events" || out.Check.Executor == "postgres" || out.Check.Executor == "mutation" || out.Check.Executor == "external-runner-v1") && !svc.Transport.Writes {
			return out, denied
		}
		for _, o := range p.Obligations {
			if o.ID != x.Obligation || o.Criterion != item.Criteria[0] || o.Subject != item.Subject || o.Service != "" && o.Service != svc.ID || o.Entry != "" && o.Entry != item.Check || o.Surface != "check" && o.Surface != op.Surface {
				continue
			}
			if _, named := svc.Roles[o.Principal]; named && o.Principal != op.Roles[0] {
				return out, denied
			}
			for _, ac := range p.Criteria {
				if ac.ID == o.Criterion && ac.ExcludedUntil == nil && ac.Question == "" && (len(ac.Subjects) <= 1 || out.Check.Executor == "events") {
					return out, nil
				}
			}
		}
		return out, denied
	}
	if out.Check.Executor == "go" {
		if len(item.Script) != 0 || len(item.Criteria) != 1 || out.Check.TestName == "" {
			return out, denied
		}
		return out, nil
	}
	ctx := scenario.Context{Allowed: allowed, Requirements: map[string]scenario.Requirement{}}
	steps := map[string]int{}
	for i, step := range script.Actions {
		steps[step.ID] = i
		for _, op := range out.Check.Operations {
			if op.ID == step.Operation && op.Effect != "read" && !svc.Transport.Writes {
				return out, denied
			}
		}
	}
	byID := map[string]domain.Obligation{}
	for _, o := range p.Obligations {
		byID[o.ID] = o
	}
	origins := map[string]int{}
	var criteria []string
	for _, v := range script.Assertions {
		o, ok := byID[v.Obligation]
		if !ok || o.Service != "" && o.Service != svc.ID || o.Subject != script.Subject || o.Entry != "" && o.Entry != item.Check || o.Surface != v.Surface && o.Surface != "check" {
			return out, fmt.Errorf("unissued surface or obligation: %s", v.ID)
		}
		role := script.Principal
		for _, actor := range script.Actors {
			if actor.ID == v.Actor {
				role = actor.Role
			}
		}
		if _, named := svc.Roles[o.Principal]; named && o.Principal != role {
			return out, errors.New("principal binding mismatch")
		}
		req := scenario.Requirement{Criterion: o.Criterion, Policy: o.Policy}
		if o.Criterion != "" {
			criteria = append(criteria, o.Criterion)
			for _, ac := range p.Criteria {
				if ac.ID != o.Criterion || ac.ExcludedUntil != nil || ac.Question != "" {
					continue
				}
				req.Effect = ac.EffectType
				req.Sources = []string{ac.Source.ID}
			}
		} else {
			for _, rule := range rules {
				if rule.ID == o.Policy {
					req.Effect = rule.EffectType
					req.Sources = []string{rule.ID}
				}
			}
		}
		step, _, _ := strings.Cut(v.Actual.Ref, ".")
		index, ok := steps[step]
		if !ok || req.Effect == "" || req.Effect == "state_change" && script.Actions[index].Independent == "" {
			return out, fmt.Errorf("unresolved effect: %s", v.ID)
		}
		if v.Comparator == "phone_digits_v1" && (v.Expected != "$fixture" || req.Effect != "absence" && req.Effect != "membership") {
			return out, denied
		}
		origins[v.ID] = index
		ctx.Requirements[o.ID] = req
	}
	if !slices.Equal(domain.Sorted(criteria), domain.Sorted(item.Criteria)) {
		return out, errors.New("criterion binding mismatch")
	}
	for i, step := range script.Actions {
		for _, id := range step.Requires {
			if j, ok := origins[id]; !ok || j >= i {
				return out, errors.New("invalid assertion dependency")
			}
		}
		if step.Independent != "" {
			if j, ok := steps[step.Independent]; !ok || j >= i {
				return out, errors.New("invalid independent read")
			}
		}
	}
	out.Context = ctx
	var err error
	out.Plan, err = scenario.Compile(out.Approval, script, ctx)
	return out, err
}

// Bind maintains the original denominator. Only a compiled assertion replaces
// a provisional gap. Execution failures are recorded separately by the runner.
func (c Catalogs) Bind(p *domain.Plan, rules []policy.Rule, allowed []string) {
	if len(p.Registries) == 0 {
		return
	}
	linked := map[string][]string{}
	used := map[string]bool{}
	for _, s := range p.Scenarios {
		result, err := c.Compile(*p, s, rules, allowed)
		if err != nil {
			p.Gaps = append(p.Gaps, domain.Missing("scenario", s.ID, "unsupported", s.Check+" · "+err.Error(), "Сверить сценарий с утверждёнными операциями"))
			continue
		}
		if ext := result.Check.Extension; ext != nil && result.Check.Executor != "mutation" {
			id := result.Check.Operations[0].ID
			if used[id] {
				p.Gaps = append(p.Gaps, domain.Missing("scenario", s.ID, "duplicate_assertion", id, "Указать уникальные ID утверждений"))
				continue
			}
			used[id] = true
			linked[ext.Obligation] = append(linked[ext.Obligation], id)
		}
		for _, v := range result.Plan.Assertions {
			if used[v.ID] {
				p.Gaps = append(p.Gaps, domain.Missing("scenario", s.ID, "duplicate_assertion", v.ID, "Указать уникальные ID утверждений"))
			}
			used[v.ID] = true
			linked[v.Obligation] = append(linked[v.Obligation], v.ID)
		}
	}
	for i := range p.Obligations {
		o := &p.Obligations[i]
		if ids := linked[o.ID]; len(ids) > 0 {
			o.Assertions = domain.Sorted(ids)
			o.Gaps = []string{}
		}
	}
	p.Gaps = slices.DeleteFunc(p.Gaps, func(g domain.Gap) bool {
		return g.Scope == "obligation" && len(g.Related) == 1 && len(linked[g.Related[0]]) > 0
	})
}
