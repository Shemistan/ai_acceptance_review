package planner

import (
	"fmt"
	"slices"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/obligations"
	"github.com/Shemistan/taskcheck/internal/policy"
	"github.com/Shemistan/taskcheck/internal/routing"
)

type Packet struct {
	Catalog        []Catalog           `json:"catalog,omitempty"`
	Work           []string            `json:"work_types"`
	Areas          []string            `json:"areas"`
	Facts          map[string][]string `json:"profile_facts"`
	RequiredChecks []string            `json:"required_checks"`
	Criteria       []domain.Criterion  `json:"criteria"`
	Obligations    []domain.Obligation `json:"obligations"`
	Questions      []domain.Question   `json:"review_questions"`
	Profiles       []string            `json:"profiles"`
	Checks         []string            `json:"allowed_checks"`
	Paths          []string            `json:"changed_paths"`
	Dependencies   []string            `json:"dependencies"`
	Limits         config.Limits       `json:"limits"`
	Error          string              `json:"correction,omitempty"`
}

func Rules(p *domain.Plan, facts policy.Conditions, project policy.Project) []policy.Rule {
	var matched []policy.Rule
	for _, r := range project.Rules {
		if r.When.Matches(facts) {
			matched = append(matched, r)
			continue
		}
		if len(r.When.Operations) > 0 && len(facts.Operations) == 0 || len(r.When.Services) > 0 && len(facts.Services) == 0 {
			p.Gaps = append(p.Gaps, domain.Missing("policy", r.ID, "ambiguous", r.Reason, "Уточнить применимость политики"))
		}
	}
	return matched
}
func Prepare(p *domain.Plan, roles []string, rules []policy.Rule, opts config.Checks) {
	service := ""
	if len(p.Registries) == 1 {
		for id := range p.Registries {
			service = id
		}
	} else if len(p.Discovery.Apps) == 1 && len(p.Registries) == 0 {
		service = p.Discovery.Apps[0]
	}
	criteria := p.Criteria
	if p.ReviewType == "code_review" {
		criteria = nil
	}
	p.Obligations = obligations.Build(criteria, service, rules)
	p.Gaps = slices.DeleteFunc(p.Gaps, func(g domain.Gap) bool { return g.Scope == "obligation" || g.Scope == "role" })
	p.Checks = nil
	for _, r := range rules {
		p.Checks = append(p.Checks, r.Checks...)
	}
	for _, s := range p.Scenarios {
		p.Checks = append(p.Checks, s.Check)
	}
	p.Checks = domain.Sorted(p.Checks)
	for i := range p.Obligations {
		o := &p.Obligations[i]
		if slices.ContainsFunc(p.Criteria, func(c domain.Criterion) bool { return c.ID == o.Criterion && c.ExcludedUntil != nil }) {
			continue
		}
		code := "executor_unavailable"
		if opts.Mode == "off" {
			code = "checks_off"
		} else if len(p.Registries) > 0 {
			code = "missing_operation"
		}
		if o.Entry != "" && (opts.Mode == "off" || !slices.Contains(opts.Allowed, o.Entry)) {
			code = "policy_denied"
		}
		reason := fmt.Sprintf("%s %s — %s", o.Surface, o.Entry, o.Effect)
		g := domain.Missing("obligation", o.ID, code, reason, "Нужен разрешённый исполнитель для проверки эффекта")
		o.Gaps = append(o.Gaps, g.ID)
		p.Gaps = append(p.Gaps, g)
	}
	routing.Questions(p, roles, rules...)
}
