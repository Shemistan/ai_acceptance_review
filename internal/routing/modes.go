package routing

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/domain"
)

var ErrMode = errors.New("orchestration")

func manual(o config.Orchestration, role string) []string {
	if ids := o.Manual[role]; len(ids) > 0 {
		return ids
	}
	return o.ManualDefault
}

// CheckManual is also called before extraction for known owner assignments.
func CheckManual(o config.Orchestration, required, pool []string) error {
	if o.Mode != "manual" {
		return nil
	}
	var missing []string
	for _, role := range required {
		ids := manual(o, role)
		if len(ids) == 0 {
			missing = append(missing, role)
		}
		for _, id := range ids {
			if !slices.Contains(pool, id) {
				missing = append(missing, role+"/"+id)
			}
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("%w: manual: missing %s", ErrMode, strings.Join(domain.Sorted(missing), ", "))
	}
	return nil
}

func compatiblePair(p *domain.Plan, a domain.Assignment, id string, profiles map[string]config.Profile, pool []string) bool {
	if !slices.Contains(pool, id) || !fits(p, profiles[id], a.Role, InputSize(*p, a)) {
		return false
	}
	for _, q := range p.Review {
		if (a.Question == q.ID || slices.Contains(a.Questions, q.ID)) && !available(q, a.Role, id) {
			return false
		}
	}
	return true
}

func (r Resources) Route(p *domain.Plan, resp Response, pool, only []string, o config.Orchestration) error {
	if o.Mode == "matrix" && len(o.Reviewers) == 0 {
		return fmt.Errorf("%w: matrix: no reviewers", ErrMode)
	}
	if len(domain.Sorted(o.Reviewers)) != len(o.Reviewers) {
		return fmt.Errorf("%w: duplicate reviewer", ErrMode)
	}
	p.Mode = cmp.Or(o.Mode, "auto")
	if p.Mode == "auto" {
		r.Auto(p, resp, pool, only)
		return nil
	}
	// Identify the work before spending any of the remaining calls. Never
	// shrink a matrix because a reviewer failed its probe or a cap was reached.
	left := p.Estimate.Remaining
	p.Estimate.Remaining = math.MaxInt
	if p.Mode == "budget" {
		pool = slices.Clone(pool)
		slices.SortStableFunc(pool, func(x, y string) int { return cmp.Compare(price(r.Profiles[x]), price(r.Profiles[y])) })
	}
	r.Auto(p, resp, pool, only)
	p.Estimate.Remaining = left
	base := p.Assignments
	if p.Mode == "manual" {
		if err := CheckManual(o, p.Roles, pool); err != nil {
			return err
		}
	}
	if p.Mode == "budget" {
		slices.SortStableFunc(base, func(a, b domain.Assignment) int {
			if a.Required != b.Required {
				if a.Required {
					return -1
				}
				return 1
			}
			return cmp.Or(priority(b.Risk)-priority(a.Risk), len(b.Obligations)-len(a.Obligations), cmp.Compare(price(r.Profiles[a.Profile]), price(r.Profiles[b.Profile])), cmp.Compare(a.Role, b.Role))
		})
	}
	p.Assignments = nil
	p.Decisions = slices.DeleteFunc(p.Decisions, func(d domain.Assignment) bool {
		if d.Decision == "missing" && d.Role != "" && (p.Mode == "matrix" || p.Mode == "manual") && d.Code != "forbidden" {
			base = append(base, d)
			return true
		}
		return d.Decision == "selected" || d.Decision == "merged"
	})
	if p.Mode == "matrix" || p.Mode == "manual" {
		p.Gaps = slices.DeleteFunc(p.Gaps, func(g domain.Gap) bool {
			return g.Scope == "role" && slices.ContainsFunc(base, func(a domain.Assignment) bool { return g.ID == a.Gap })
		})
	}
	if p.Mode == "matrix" || p.Mode == "manual" {
		// Profile choice belongs to the owner. Collapse the selected questions to
		// one brief per role before expanding it into the requested sessions.
		var briefs []domain.Assignment
		for _, a := range base {
			idx := slices.IndexFunc(briefs, func(v domain.Assignment) bool { return v.Role == a.Role })
			if idx < 0 {
				briefs = append(briefs, a)
				continue
			}
			merged := combined(briefs[idx], a)
			merged.Questions = domain.Sorted(slices.Concat(merged.Questions, a.Questions))
			briefs[idx] = merged
		}
		base = briefs
	}
	missing := func(a domain.Assignment, code, reason string) {
		a.Code, a.Reason, a.Decision = code, reason, "missing"
		g := domain.Missing("role", "pair-"+domain.Digest([]string{a.Question, a.Profile})[:16], code, reason, "Проверить пул и ограничения запуска")
		g.Required = a.Required
		a.Gap = g.ID
		p.Gaps = append(p.Gaps, g)
		p.Decisions = append(p.Decisions, a)
	}
	for _, a := range base {
		ids := []string{a.Profile}
		switch p.Mode {
		case "matrix":
			ids = o.Reviewers
			a.Required = true
		case "manual":
			ids = manual(o, a.Role)
			a.Required = true
		case "hybrid":
			if priority(a.Risk) >= priority(cmp.Or(o.Hybrid.DuplicateFrom, "high")) {
				a.Required = true
				for len(ids) < max(2, o.Hybrid.DistinctProfiles) {
					next := second(o, r.Profiles, ids, pool, func(id string) bool { return compatiblePair(p, a, id, r.Profiles, pool) })
					if next == "" {
						gap := a
						gap.Profile = ""
						missing(gap, "unavailable", "hybrid: недостаточно независимых профилей или семейств для "+a.Role)
						break
					}
					ids = append(ids, next)
				}
			}
		case "budget":
			// Keep two calls available for the skeptic and arbiter before
			// admitting optional work. Mandatory work always has priority.
			if len(p.Assignments) >= left || !a.Required && len(p.Assignments)+2 >= left {
				missing(a, "budget", "Отложено по бюджету: "+a.Role)
				continue
			}
		default:
			return fmt.Errorf("%w: unsupported: %s", ErrMode, p.Mode)
		}
		for i, id := range ids {
			pair := a
			pair.Profile = id
			if p.Mode == "matrix" || p.Mode == "manual" || i > 0 {
				pair.Origin = "local"
				pair.Reason = p.Mode + " · " + a.Reason
			}
			if !compatiblePair(p, pair, id, r.Profiles, pool) {
				if p.Mode == "manual" {
					return fmt.Errorf("%w: manual: unavailable %s/%s", ErrMode, a.Role, id)
				}
				missing(pair, "unavailable", p.Mode+" · "+a.Role+" / "+id+" unavailable")
				if p.Mode != "matrix" {
					continue
				}
				pair.Decision, pair.Code = "missing", "unavailable"
				pair.Gap = p.Decisions[len(p.Decisions)-1].Gap
			} else {
				if slices.ContainsFunc(ids[:i], func(prev string) bool { return alias(r.Profiles[prev], r.Profiles[id]) }) {
					pair.Limitations = append(slices.Clone(pair.Limitations), "duplicate_model")
				}
				p.Decisions = append(p.Decisions, pair)
			}
			p.Assignments = append(p.Assignments, pair)
		}
	}
	p.Estimate.Planned = len(p.Assignments)
	if len(p.Assignments) > left {
		reason := fmt.Sprintf("%s: требуется %d + %d вызовов, осталось %d, дефицит %d", p.Mode, p.Estimate.Calls, len(p.Assignments), left, len(p.Assignments)-left)
		p.Gaps = append(p.Gaps, domain.Missing("budget", p.ID, "budget", reason, "Пересмотреть лимит или состав"))
	}
	return nil
}
func price(p config.Profile) float64 {
	if p.CostBound == nil {
		return math.Inf(1)
	}
	return *p.CostBound
}
func alias(a, b config.Profile) bool {
	return a.Model != "" && a.Model != "default" && a.Model == b.Model
}
func second(o config.Orchestration, profiles map[string]config.Profile, chosen, pool []string, allowed func(string) bool) string {
	best, rank := "", -1
	for _, id := range pool {
		if slices.Contains(chosen, id) || !allowed(id) {
			continue
		}
		v := profiles[id]
		score := 2
		for _, old := range chosen {
			prev := profiles[old]
			if alias(v, prev) {
				score = 0
			}
			if v.Family == "" || prev.Family == "" || v.Family == prev.Family {
				score = min(score, 1)
			}
		}
		if score > rank && (!o.Hybrid.DistinctFamilies || score == 2) {
			best, rank = id, score
		}
	}
	return best
}
