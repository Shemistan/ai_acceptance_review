package planner

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/policy"
	"github.com/Shemistan/taskcheck/internal/routing"
	"github.com/Shemistan/taskcheck/internal/source"
)

type Patch struct {
	Version  int      `json:"version"`
	Reason   string   `json:"reason"`
	Revision int      `json:"revision,omitempty"`
	Changes  []Change `json:"changes"`
}
type Change struct {
	Script    json.RawMessage `json:"script,omitempty"`
	Op        string          `json:"op"`
	Criterion string          `json:"criterion_id,omitempty"`
	Text      string          `json:"text,omitempty"`
	Scenario  string          `json:"scenario_id,omitempty"`
	Check     string          `json:"check_id,omitempty"`
	Criteria  []string        `json:"criterion_ids,omitempty"`
	Subject   string          `json:"subject_id,omitempty"`
	Role      string          `json:"role_id,omitempty"`
	Profile   string          `json:"profile_id,omitempty"`
	Until     string          `json:"until,omitempty"`
	Scope     string          `json:"scope,omitempty"`
}

type Access struct {
	Orchestration        config.Orchestration
	Profiles             map[string]config.Profile
	Checks               config.Checks
	Rules                []policy.Rule
	Pool, Only, Required []string
	Owner                bool
	Author               string
	Now                  time.Time
}

func Revise(parent domain.Plan, id string, patch Patch, a Access) (domain.Plan, error) {
	p := parent
	p.ID, p.Parent, p.Revision = id, &parent.ID, parent.Revision+1
	p.Edit = &domain.Revision{Author: a.Author, Time: a.Now.UTC(), Reason: patch.Reason}
	p.Criteria = slices.Clone(parent.Criteria)
	p.Roles = slices.Clone(parent.Roles)
	p.Gaps = slices.Clone(parent.Gaps)
	p.Scenarios = slices.Clone(parent.Scenarios)
	p.Sources = slices.Clone(parent.Sources)
	p.Audit = slices.Clone(parent.Audit)
	p.Questions = slices.Clone(parent.Questions)
	invalid := errors.New("invalid patch: ID, scope, access or budget")
	if patch.Version != 1 || len(patch.Changes) == 0 || patch.Revision != 0 && patch.Revision != parent.Revision || strings.TrimSpace(patch.Reason) == "" {
		return parent, invalid
	}
	find := func(id string) int {
		return slices.IndexFunc(p.Criteria, func(c domain.Criterion) bool { return c.ID == id })
	}
	assigned := map[string]string{}
	for _, v := range parent.Assignments {
		assigned[v.Role] = v.Profile
	}
	seen := map[string]bool{}
	for n, x := range patch.Changes {
		key := strings.Join([]string{x.Op, x.Criterion, x.Scenario, x.Role}, "/")
		if x.Scenario != "" {
			key = "scenario/" + x.Scenario
		}
		if x.Op == "require_check" {
			key += "/" + x.Check
		}
		if seen[key] {
			return parent, invalid
		}
		seen[key] = true
		i := find(x.Criterion)
		diff := x.Op + " " + strings.Join([]string{x.Criterion, x.Scenario, x.Role, x.Profile, x.Check}, " ")
		switch x.Op {
		case "clarify_criterion", "add_criterion":
			if strings.TrimSpace(x.Text) == "" || p.ReviewType == "code_review" {
				return parent, invalid
			}
			if x.Op == "add_criterion" {
				if i >= 0 || x.Criterion == "" {
					return parent, invalid
				}
				i = len(p.Criteria)
				p.Criteria = append(p.Criteria, domain.Criterion{ID: x.Criterion, Preconditions: []domain.Quote{}, Mandatory: true, Evidence: []string{"behavior"}, Surfaces: []string{"unspecified"}})
			} else if i < 0 {
				return parent, invalid
			}
			c := &p.Criteria[i]
			diff += fmt.Sprintf(" %q → %q", c.Then, x.Text)
			if c.Source.ID != "" {
				c.Preconditions = append(slices.Clone(c.Preconditions), c.Source)
			}
			ref := fmt.Sprintf("P%d-%d", p.Revision, n+1)
			c.Source = domain.Quote{ID: ref, End: len(x.Text), StartLine: 1, EndLine: 1 + strings.Count(strings.TrimSuffix(x.Text, "\n"), "\n"), Text: x.Text}
			c.Then = x.Text
			p.Questions = slices.DeleteFunc(p.Questions, func(q string) bool { return strings.HasPrefix(q, c.ID+" — ") })
			authority := "owner_input"
			c.Question = ""
			if !a.Owner {
				authority = "candidate_unapproved"
				c.Question = "Подтвердите уточнение владельцем: " + x.Text
				p.Questions = append(p.Questions, c.ID+" — "+c.Question)
			}
			p.Sources = append(p.Sources, source.Document{ID: ref, Digest: source.Hash(x.Text), Purpose: "target", Authority: authority})
			p.Audit = append(p.Audit, domain.Fragment{Source: c.Source, Criterion: c.ID, Decision: "mapped", Reason: patch.Reason})
		case "include_scenario", "replace_scenario":
			if x.Scenario == "" || len(x.Criteria) == 0 || !slices.Contains(a.Checks.Allowed, x.Check) || a.Checks.Mode == "off" {
				return parent, invalid
			}
			for _, cid := range x.Criteria {
				if find(cid) < 0 {
					return parent, invalid
				}
			}
			j := slices.IndexFunc(p.Scenarios, func(s domain.Scenario) bool { return s.ID == x.Scenario })
			s := domain.Scenario{Script: x.Script, ID: x.Scenario, Check: x.Check, Criteria: x.Criteria, Subject: "main"}
			if j < 0 {
				if x.Op == "replace_scenario" {
					return parent, invalid
				}
				p.Scenarios = append(p.Scenarios, s)
			} else {
				if len(s.Script) == 0 && s.Check == p.Scenarios[j].Check && slices.Equal(s.Criteria, p.Scenarios[j].Criteria) {
					s.Script = p.Scenarios[j].Script
				}
				diff += " вместо " + p.Scenarios[j].Check
				p.Scenarios[j] = s
			}
		case "bind_subject":
			if x.Subject != "main" || i < 0 {
				return parent, invalid
			}
			diff += " main"
		case "add_role":
			if _, ok := routing.Role(&p, x.Role); !ok {
				return parent, fmt.Errorf("unsupported: %s", x.Role)
			}
			if slices.Contains(p.Roles, x.Role) || len(a.Only) > 0 && !slices.Contains(a.Only, x.Role) {
				return parent, invalid
			}
			p.Roles = append(p.Roles, x.Role)
		case "exclude_role":
			if !a.Owner || !slices.Contains(p.Roles, x.Role) || slices.Contains(a.Required, x.Role) || len(p.Roles) == 1 {
				return parent, invalid
			}
			for _, rule := range a.Rules {
				if slices.Contains(rule.Roles, x.Role) {
					return parent, invalid
				}
			}
			p.Roles = slices.DeleteFunc(p.Roles, func(r string) bool { return r == x.Role })
			p.Gaps = append(p.Gaps, domain.Missing("scope", x.Role, "excluded_role", "Исключена роль "+x.Role, "Восстановить полную проверку"))
		case "assign_profile":
			if !slices.Contains(p.Roles, x.Role) || !slices.Contains(a.Pool, x.Profile) {
				return parent, invalid
			}
			assigned[x.Role] = x.Profile
		case "require_check":
			if !slices.Contains(a.Checks.Allowed, x.Check) || a.Checks.Mode == "off" {
				return parent, invalid
			}
			p.Gaps = append(p.Gaps, domain.Missing("check", x.Check, "executor_unavailable", x.Check, "Подключить исполнитель"))
		case "exclude_criterion":
			until, err := time.Parse(time.RFC3339, x.Until)
			if err != nil || !until.After(a.Now) || x.Scope != "main" || !a.Owner || i < 0 {
				return parent, invalid
			}
			p.Criteria[i].ExcludedUntil = &until
			diff += " до " + x.Until
		default:
			return parent, invalid
		}
		p.Edit.Changes = append(p.Edit.Changes, strings.TrimSpace(diff))
	}
	routing.Profile(&p)
	Prepare(&p, p.Roles, a.Rules, a.Checks)
	for _, g := range p.Gaps {
		if g.Scope == "check" {
			p.Checks = append(p.Checks, g.Related...)
		}
	}
	p.Checks = domain.Sorted(p.Checks)
	// A newly derived question must not silently restore an excluded role.
	only := slices.Clone(a.Only)
	for _, g := range p.Gaps {
		if g.Code != "excluded_role" {
			continue
		}
		if len(only) == 0 {
			for _, id := range routing.RoleIDs(&p) {
				only = append(only, id)
			}
		}
		only = slices.DeleteFunc(only, func(id string) bool { return slices.Contains(g.Related, id) })
		if len(only) == 0 {
			return parent, invalid
		}
	}
	routing.Offer(&p, a.Pool, only, a.Profiles)
	var resp routing.Response
	for _, q := range p.Review {
		if profile := assigned[q.RequiredRole]; profile != "" {
			resp.Assignments = append(resp.Assignments, routing.Proposal{Question: q.ID, Role: q.RequiredRole, Fact: q.Fact, Profile: profile, Risk: "medium", Reason: "Назначение редакции · " + patch.Reason})
		}
	}
	if err := (routing.Resources{Profiles: a.Profiles, Revision: true}).Route(&p, resp, a.Pool, only, a.Orchestration); err != nil {
		return parent, err
	}
	if len(p.Roles) > p.Estimate.Remaining && len(p.Roles) > len(parent.Roles) {
		return parent, invalid
	}
	p.Digest = domain.Digest([]any{parent.Digest, patch, p.Edit})
	return p, nil
}
