package app

import (
	"errors"
	"fmt"
	"slices"

	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/roles"
	"github.com/Shemistan/taskcheck/internal/routing"
)

func templates(c *roles.Catalog) map[string]roles.Role {
	if c == nil {
		return nil
	}
	out := map[string]roles.Role{}
	for _, id := range c.IDs() {
		r, _ := c.Lookup(id)
		if r.Stage != "M2" {
			out[id] = r
		}
	}
	return out
}

// Specializations refine an issued question. The original competency,
// mandatory role, owner restriction and profile checks still apply.
func specialize(p *domain.Plan, c *roles.Catalog, resp *routing.Response) error {
	if len(resp.Specializations) == 0 {
		return nil
	}
	if c == nil {
		return errors.New("unsupported: temporary role")
	}
	c = c.Clone()
	for _, item := range resp.Specializations {
		i := slices.IndexFunc(p.Review, func(q domain.Question) bool { return q.ID == item.Question })
		if i < 0 {
			return errors.New("unknown specialization question")
		}
		q := &p.Review[i]
		r, err := c.Specialize([]byte(item.Markdown), item.Reason)
		if errors.Is(err, roles.ErrLimit) {
			p.Gaps = append(p.Gaps, domain.Missing("specialization", q.ID, "budget", "Лимит временных ролей", "Передать вопрос родителю"))
			continue
		}
		if err != nil {
			return err
		}
		if q.RequiredRole != "" || !slices.Contains(r.Competencies, q.Competency) || !slices.Contains(r.Capabilities, "text") {
			return fmt.Errorf("incompatible specialization for %s", q.ID)
		}
		q.RequiredRole = r.ID
		for j, a := range resp.Assignments {
			if a.Question == q.ID {
				resp.Assignments[j].Role = r.ID
			}
		}
	}
	p.Templates = templates(c)
	return nil
}
