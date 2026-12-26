package routing

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/roles"
)

// Only the kernel can supply verified measurements. The planner response
// has no field that can claim a question is already covered.
type Resources struct {
	Revision     bool
	Profiles     map[string]config.Profile
	Observations []domain.Observation
}

func (r Resources) measured(p *domain.Plan, q domain.Question) bool {
	if q.RequiredRole != "" || q.Independent || q.Implementation || len(q.Risks) > 0 || len(q.Obligations) == 0 {
		return false
	}
	for _, id := range q.Obligations {
		i := slices.IndexFunc(p.Obligations, func(o domain.Obligation) bool { return o.ID == id && o.Subject == q.Subject })
		if i < 0 || len(p.Obligations[i].Evidence) == 0 {
			return false
		}
		if q.Competency == "visual" && !slices.ContainsFunc(p.Obligations[i].Evidence, func(kind string) bool { return surfaceArea(kind) == "design" }) {
			return false
		}
		for _, kind := range p.Obligations[i].Evidence {
			if !slices.ContainsFunc(r.Observations, func(v domain.Observation) bool {
				return v.Verified && v.Sample == "candidate" && v.Snapshot == p.Snapshot && v.Subject == q.Subject && v.Obligation == id && v.Kind == kind && len(v.Evidence) > 0 && (v.Result == "satisfied" || v.Result == "violated")
			}) {
				return false
			}
		}
	}
	return true
}

func priority(risk string) int {
	return slices.Index([]string{"low", "medium", "high", "critical"}, risk)
}
func highest(a, b string) string {
	if priority(b) > priority(a) {
		return b
	}
	return a
}

type selection struct {
	Resources
	p          *domain.Plan
	pool, only []string
	questions  map[string]domain.Question
	open       map[string]bool
	profiles   map[string]string
}

func Auto(p *domain.Plan, resp Response, pool, only []string) {
	Resources{}.Auto(p, resp, pool, only)
}

func (r Resources) Auto(p *domain.Plan, resp Response, pool, only []string) {
	p.Assignments, p.Roles, p.Decisions = nil, nil, nil
	p.Gaps = slices.DeleteFunc(slices.Clone(p.Gaps), func(g domain.Gap) bool { return g.Scope == "role" })
	s := selection{Resources: r, p: p, pool: pool, only: only, questions: map[string]domain.Question{}, open: map[string]bool{}, profiles: map[string]string{}}
	questions := slices.Clone(p.Review)
	slices.SortFunc(questions, func(a, b domain.Question) int {
		return cmp.Or(priority(b.Risk)-priority(a.Risk), cmp.Compare(a.ID, b.ID))
	})
	for _, q := range questions {
		s.questions[q.ID] = q
		if r.measured(p, q) {
			a := assignment(p, q)
			a.Origin, a.Decision, a.Reason, a.Limitations = "check", "covered_by_check", "Доверенная проверка дала все требуемые наблюдения", nil
			p.Decisions = append(p.Decisions, a)
			continue
		}
		s.open[q.ID] = true
	}
	// Collapse redelivery before recording any rejection. Distinct competing
	// proposals are ordered by owner preference, then stable content.
	proposals := slices.Clone(resp.Assignments)
	slices.SortFunc(proposals, func(a, b Proposal) int {
		return cmp.Or(
			cmp.Compare(a.Question, b.Question),
			cmp.Compare(slices.Index(pool, a.Profile), slices.Index(pool, b.Profile)),
			cmp.Compare(a.Role, b.Role), priority(b.Risk)-priority(a.Risk),
			cmp.Compare(a.Reason, b.Reason), cmp.Compare(a.Fact, b.Fact),
			cmp.Compare(a.Profile, b.Profile), cmp.Compare(a.Risk, b.Risk),
		)
	})
	valid := map[string][]Proposal{}
	for _, a := range slices.Compact(proposals) {
		q := s.questions[a.Question]
		if code := reject(p, q, a, pool, only); code != "" {
			s.rejected(q, a, code)
			continue
		}
		valid[q.ID] = append(valid[q.ID], a)
	}
	origin := "model"
	if r.Revision {
		origin = "revision"
	}
	apply := func(q domain.Question) {
		for _, a := range valid[q.ID] {
			if !s.open[q.ID] {
				s.rejected(q, a, "duplicate")
				continue
			}
			if code := s.assign(q, a, origin); code != "" {
				s.rejected(q, a, code)
			}
		}
	}
	// Mandatory IDs have first claim on calls. A missing or incompatible
	// suggestion never waives the assignment.
	for _, q := range questions {
		if q.RequiredRole != "" {
			apply(q)
			s.complete([]domain.Question{q})
		}
	}
	for _, q := range questions {
		if q.RequiredRole == "" && q.Required {
			apply(q)
		}
	}
	s.complete(questions)
	for _, q := range questions {
		if !q.Required {
			apply(q)
		}
	}
	p.Roles = domain.Sorted(p.Roles)
	p.Estimate.Planned = len(p.Assignments)
}

func (s *selection) rejected(q domain.Question, a Proposal, code string) {
	d := assignment(s.p, q)
	d.Question, d.Role, d.Profile, d.Fact = a.Question, a.Role, a.Profile, a.Fact
	d.Origin, d.Decision, d.Code = "model", "rejected", code
	if s.Revision {
		d.Origin = "revision"
	}
	d.Reason = fmt.Sprintf("%s · %s · %s", code, a.Question, cmp.Or(q.Reason, "Вопрос не выдан планировщику"))
	if _, ok := Role(s.p, a.Role); !ok && roles.Catalog[a.Role] == "unsupported" {
		d.Reason += " · unsupported"
	}
	s.p.Decisions = append(s.p.Decisions, d)
}

func combined(a, b domain.Assignment) domain.Assignment {
	a.Questions = append(slices.Clone(a.Questions), b.Question)
	union := func(x, y []string) []string { return domain.Sorted(slices.Concat(x, y)) }
	a.Obligations = union(a.Obligations, b.Obligations)
	a.Risks = union(a.Risks, b.Risks)
	a.Criteria = union(a.Criteria, b.Criteria)
	a.Scenarios = union(a.Scenarios, b.Scenarios)
	a.Evidence = union(a.Evidence, b.Evidence)
	a.Risk = highest(a.Risk, b.Risk)
	a.Required = a.Required || b.Required
	return a
}

// Session separation wins over merging, even for the same model. Never
// combine packets that exceed the role, profile or global context limit.
func (s *selection) mergeIndex(p *domain.Plan, q domain.Question, a domain.Assignment) int {
	if q.Independent {
		return -1
	}
	for i, other := range p.Assignments {
		prev := s.questions[other.Question]
		if other.Role != a.Role || other.Profile != a.Profile || prev.Subject != q.Subject || !slices.Equal(prev.Services, q.Services) || prev.Independent {
			continue
		}
		if fits(p, s.Profiles[a.Profile], a.Role, InputSize(*p, combined(other, a))) {
			return i
		}
	}
	return -1
}

func (s *selection) assign(q domain.Question, prop Proposal, origin string) string {
	if id := s.profiles[prop.Role]; id != "" && id != prop.Profile {
		return "duplicate"
	}
	a := assignment(s.p, q)
	a.Origin, a.Role, a.Profile, a.Decision = origin, prop.Role, prop.Profile, "selected"
	a.Questions = []string{q.ID}
	a.Risk = highest(a.Risk, prop.Risk)
	if origin != "local" {
		a.Reason = prop.Reason + " · " + q.Reason
	} else {
		a.Reason = q.Reason + " · дополнено ядром, совместимый профиль из разрешённого пула"
	}
	if index := s.mergeIndex(s.p, q, a); index >= 0 {
		s.p.Assignments[index] = combined(s.p.Assignments[index], a)
		a.Decision = "merged"
		a.Questions = []string{s.p.Assignments[index].Question, q.ID}
	} else {
		if len(s.p.Assignments) >= s.p.Estimate.Remaining {
			return "budget"
		}
		s.p.Assignments = append(s.p.Assignments, a)
	}
	s.open[q.ID] = false
	s.profiles[a.Role] = a.Profile
	s.p.Roles = append(s.p.Roles, a.Role)
	s.p.Decisions = append(s.p.Decisions, a)
	return ""
}

type choice struct {
	role, profile     string
	count, high, cost int
}

func (a choice) better(b choice) bool {
	return cmp.Or(a.count-b.count, a.high-b.high, b.cost-a.cost, cmp.Compare(b.role, a.role)) > 0
}

func (s *selection) complete(questions []domain.Question) {
	for {
		var best choice
		for _, role := range candidatesFor(s.p, questions, s.open, s.only) {
			for _, profile := range s.pool {
				if id := s.profiles[role]; id != "" && profile != id {
					continue
				}
				c := choice{role: role, profile: profile}
				// Price the actual grouping, including independent sessions and
				// context splits. A call that will not fit cannot increase coverage.
				trial := *s.p
				trial.Assignments = slices.Clone(s.p.Assignments)
				for _, q := range questions {
					if !s.open[q.ID] || !q.Required || !capable(s.p, q, role) || !available(q, role, profile) {
						continue
					}
					a := assignment(s.p, q)
					a.Role, a.Profile, a.Questions = role, profile, []string{q.ID}
					if i := s.mergeIndex(&trial, q, a); i >= 0 {
						trial.Assignments[i] = combined(trial.Assignments[i], a)
					} else {
						if len(trial.Assignments) >= trial.Estimate.Remaining {
							continue
						}
						trial.Assignments = append(trial.Assignments, a)
						c.cost++
					}
					c.count++
					if priority(q.Risk) >= priority("high") {
						c.high++
					}
				}
				if c.count > 0 && c.better(best) {
					best = c
				}
			}
		}
		if best.count == 0 {
			break
		}
		for _, q := range questions {
			if s.open[q.ID] && q.Required && capable(s.p, q, best.role) && available(q, best.role, best.profile) {
				s.assign(q, Proposal{Role: best.role, Profile: best.profile}, "local")
			}
		}
	}
	for _, q := range questions {
		if !s.open[q.ID] || !q.Required {
			continue
		}
		a := assignment(s.p, q)
		a.Decision, a.Origin, a.Role = "missing", "local", q.RequiredRole
		ids := candidates(s.p, q, s.only)
		if a.Role == "" {
			if len(ids) > 0 {
				a.Role = ids[0]
			} else if all := candidates(s.p, q, nil); len(all) > 0 {
				a.Role = all[0]
			}
		}
		switch {
		case len(candidates(s.p, q, nil)) == 0:
			a.Code = "no_capability"
		case len(ids) == 0:
			a.Code = "forbidden"
		case len(s.pool) == 0:
			a.Code = "unavailable"
		case q.Options != nil && len(q.Options) == 0:
			a.Code = "no_capability"
		case len(s.p.Assignments) >= s.p.Estimate.Remaining:
			a.Code = "budget"
		default:
			a.Code = "unavailable"
		}
		a.Reason = a.Code + " · " + q.Reason
		if _, ok := Role(s.p, q.RequiredRole); !ok && roles.Catalog[q.RequiredRole] == "unsupported" {
			a.Reason += " · unsupported"
		}
		g := domain.Missing("role", q.ID, a.Code, a.Reason, "Обеспечить назначение "+cmp.Or(q.RequiredRole, q.Competency))
		a.Gap = g.ID
		s.p.Gaps = append(s.p.Gaps, g)
		s.p.Decisions = append(s.p.Decisions, a)
		if a.Role != "" {
			s.p.Roles = append(s.p.Roles, a.Role)
		}
		s.open[q.ID] = false
	}
}

func candidatesFor(p *domain.Plan, qs []domain.Question, open map[string]bool, only []string) []string {
	var ids []string
	for _, q := range qs {
		if q.Required && open[q.ID] {
			ids = append(ids, candidates(p, q, only)...)
		}
	}
	return domain.Sorted(ids)
}
