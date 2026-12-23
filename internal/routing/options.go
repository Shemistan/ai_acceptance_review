package routing

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/roles"
)

func capable(q domain.Question, id string) bool {
	r, ok := roles.Builtin[id]
	return ok && (q.RequiredRole == "" || q.RequiredRole == id) && slices.Contains(r.Competencies, q.Competency)
}

func candidates(q domain.Question, only []string) []string {
	var ids []string
	for id := range roles.Builtin {
		if capable(q, id) && (len(only) == 0 || slices.Contains(only, id)) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

// Offer is run before the planner and after changes to the plan. A nil
// options slice means the caller has only supplied the prefiltered pool.
func Offer(p *domain.Plan, pool, only []string, profiles map[string]config.Profile) {
	for i, q := range p.Review {
		options := []domain.RoleOption{}
		for _, role := range candidates(q, only) {
			a := assignment(p, q)
			a.Role = role
			size := InputSize(*p, a)
			var ids []string
			for _, id := range pool {
				if fits(p.Limits, profiles[id], role, size) {
					ids = append(ids, id)
				}
			}
			if len(ids) > 0 {
				options = append(options, domain.RoleOption{Role: role, Profiles: ids})
			}
		}
		p.Review[i].Options = options
	}
}

func fits(limits config.Limits, profile config.Profile, role string, size int) bool {
	return size <= roles.Builtin[role].ContextBytes && (limits.InputBytes == 0 || size <= limits.InputBytes) && profile.Allows("review", size)
}

func available(q domain.Question, role, profile string) bool {
	return q.Options == nil || slices.ContainsFunc(q.Options, func(o domain.RoleOption) bool { return o.Role == role && slices.Contains(o.Profiles, profile) })
}

func reject(q domain.Question, a Proposal, pool, only []string) string {
	switch {
	case q.ID == "" || strings.TrimSpace(q.Fact) == "" || a.Fact != q.Fact || strings.TrimSpace(a.Reason) == "" || len(q.Obligations)+len(q.Risks) == 0:
		return "irrelevant"
	case len(only) > 0 && !slices.Contains(only, a.Role) || q.RequiredRole != "" && q.RequiredRole != a.Role:
		return "forbidden"
	case !capable(q, a.Role):
		return "no_capability"
	case !slices.Contains(pool, a.Profile):
		return "unavailable"
	case !available(q, a.Role, a.Profile):
		return "no_capability"
	}
	return ""
}

var ErrIncomplete = errors.New("missing valid assignments")

// Validate rejects unsafe scenarios outright. Unanswered questions get one
// correction opportunity, then Auto can still retain sound individual offers.
func Validate(p domain.Plan, resp Response, pool, allowed []string) error {
	seen := map[string]bool{}
	for _, s := range resp.Scenarios {
		if seen[s.ID] || s.Subject != "main" || !slices.Contains(allowed, s.Check) || len(s.Criteria) == 0 && len(s.Script) == 0 {
			return fmt.Errorf("invalid scenario %s", s.ID)
		}
		seen[s.ID] = true
		for _, id := range s.Criteria {
			if !slices.ContainsFunc(p.Criteria, func(c domain.Criterion) bool { return c.ID == id && c.ExcludedUntil == nil }) {
				return fmt.Errorf("unknown criterion %s", id)
			}
		}
	}
	questions := map[string]domain.Question{}
	pending := map[string]bool{}
	for _, q := range p.Review {
		questions[q.ID] = q
		if q.Required && (q.Options == nil || len(q.Options) > 0) {
			pending[q.ID] = true
		}
	}
	for _, a := range resp.Assignments {
		if reject(questions[a.Question], a, pool, nil) == "" {
			delete(pending, a.Question)
		}
	}
	if len(pending) > 0 {
		return fmt.Errorf("%w (check fact, role and profile): %s", ErrIncomplete, strings.Join(slices.Sorted(maps.Keys(pending)), ", "))
	}
	return nil
}
