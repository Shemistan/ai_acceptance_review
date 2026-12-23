// Package routing limits Auto to the intersection of user choices,
// profile capabilities and project rights.
package routing

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/providers"
	"github.com/Shemistan/taskcheck/roles"
)

type Proposal struct {
	Question string `json:"question_id"`
	Role     string `json:"role_id"`
	Profile  string `json:"profile_id"`
	Risk     string `json:"risk"`
	Fact     string `json:"fact"`
	Reason   string `json:"reason"`
}
type Response struct {
	Version     int               `json:"schema_version"`
	Assignments []Proposal        `json:"assignments"`
	Scenarios   []domain.Scenario `json:"scenarios"`
}

func Compatible(ctx context.Context, c config.Config, p providers.Provider, id string) bool {
	profile, ok := c.Profiles[id]
	if !ok || !slices.Contains(c.Privacy.AllowedProfiles, id) {
		return false
	}
	caps, err := p.Probe(ctx, profile)
	return err == nil && caps.Text && caps.Structured && (caps.Local || c.Privacy.Models != "local_only" && c.Privacy.Network != "offline")
}
func Pool(ctx context.Context, c config.Config, p providers.Provider) []string {
	var ids []string
	for _, id := range c.Orchestration.Reviewers {
		if c.Profiles[id].Allows("review", 0) && Compatible(ctx, c, p, id) {
			ids = append(ids, id)
		}
	}
	return ids
}

func Questions(p *domain.Plan, rolesWanted []string) {
	p.Review = nil
	for _, role := range domain.Sorted(rolesWanted) {
		question, ok := roles.Catalog[role]
		if !ok {
			question = "Проверить обязательную область роли " + role
		}
		q := domain.Question{ID: "Q-" + role, Competency: role, Subject: "main", Required: true, Question: question, Expected: "Ссылки на код и проверяемый сценарий", Reason: "Оценка реализации и обязательных условий"}
		for _, o := range p.Obligations {
			q.Obligations = append(q.Obligations, o.ID)
		}
		if len(q.Obligations) == 0 {
			q.Risks = []string{"implementation"}
			p.Risks = []string{"implementation"}
			q.Fact = fmt.Sprintf("Изменённых путей: %d", len(p.Subjects[0].Changes))
		} else {
			var facts []string
			for _, o := range p.Obligations {
				facts = append(facts, o.Criterion+o.Policy+"@"+o.Surface)
			}
			q.Fact = strings.Join(domain.Sorted(facts), ", ")
		}
		p.Review = append(p.Review, q)
	}
}
func Validate(p domain.Plan, resp Response, pool []string, allowed []string) error {
	qs := map[string]domain.Question{}
	for _, q := range p.Review {
		qs[q.ID] = q
	}
	for _, a := range resp.Assignments {
		q, ok := qs[a.Question]
		if !ok || q.Competency != a.Role || roles.Catalog[a.Role] == "" || !slices.Contains(pool, a.Profile) || strings.TrimSpace(a.Reason) == "" || a.Fact != q.Fact {
			return fmt.Errorf("invalid assignment for %s: check fact, role and allowed profile", a.Question)
		}
		delete(qs, a.Question)
	}
	if len(qs) > 0 {
		return fmt.Errorf("missing assignments: %d", len(qs))
	}
	seen := map[string]bool{}
	for _, s := range resp.Scenarios {
		if seen[s.ID] || s.Subject != "main" || !slices.Contains(allowed, s.Check) || len(s.Criteria) == 0 {
			return fmt.Errorf("invalid scenario %s", s.ID)
		}
		seen[s.ID] = true
		for _, id := range s.Criteria {
			if !slices.ContainsFunc(p.Criteria, func(c domain.Criterion) bool { return c.ID == id }) {
				return fmt.Errorf("unknown criterion %s", id)
			}
		}
	}
	return nil
}

func Auto(p *domain.Plan, resp Response, pool, only []string) {
	p.Assignments = nil
	p.Roles = nil
	p.Decisions = nil
	left := p.Estimate.Remaining
	for _, q := range p.Review {
		a := domain.Assignment{Question: q.ID, Competency: q.Competency, Role: q.Competency, Required: true, Decision: "selected", Obligations: q.Obligations, Risks: q.Risks, Risk: "medium", Evidence: []string{"code"}, Limitations: []string{"static_only"}}
		for _, c := range p.Criteria {
			a.Criteria = append(a.Criteria, c.ID)
		}
		for _, s := range p.Scenarios {
			a.Scenarios = append(a.Scenarios, s.ID)
		}
		if len(pool) > 0 {
			a.Profile = pool[0]
		}
		a.Reason = q.Reason + " · " + q.Fact + " · первый совместимый профиль из разрешённого пула"
		for _, proposal := range resp.Assignments {
			if proposal.Question == q.ID && slices.Contains(pool, proposal.Profile) && (proposal.Role == "" || proposal.Role == q.Competency) && strings.TrimSpace(proposal.Reason) != "" {
				a.Profile, a.Risk, a.Reason = proposal.Profile, proposal.Risk, proposal.Reason
			}
		}
		cause := ""
		switch {
		case len(only) > 0 && !slices.Contains(only, a.Role):
			cause = "forbidden"
		case roles.Catalog[a.Role] == "":
			cause = "no_capability"
		case len(pool) == 0:
			cause = "unavailable"
		case left <= 0:
			cause = "budget"
		}
		if cause != "" {
			a.Decision = "missing"
			a.Reason = cause + " · " + q.Fact
			a.Profile = ""
			p.Gaps = append(p.Gaps, domain.Missing("role", q.ID, cause, q.Question, "Обеспечить назначение "+q.Competency))
		} else {
			left--
			p.Assignments = append(p.Assignments, a)
		}
		p.Roles = append(p.Roles, a.Role)
		p.Decisions = append(p.Decisions, a)
	}
	p.Estimate.Planned = len(p.Assignments)
}

// Independent preserves owner preference within each class. Unknown model
// families never satisfy an explicit distinct-family requirement.
func Independent(c config.Config, pool []string, previous string) string {
	prev := c.Profiles[previous]
	best, rank := "", -1
	for _, id := range pool {
		p := c.Profiles[id]
		score := 0
		switch {
		case p.Family != "" && prev.Family != "" && p.Family != prev.Family:
			score = 3
		case c.Orchestration.Hybrid.DistinctFamilies:
			continue
		case p.Model != prev.Model || p.Adapter != prev.Adapter:
			score = 2
		case id != previous:
			score = 1
		}
		if score > rank {
			best, rank = id, score
		}
	}
	return best
}
