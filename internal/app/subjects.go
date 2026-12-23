package app

import (
	"fmt"
	"slices"

	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/routing"
	"github.com/Shemistan/taskcheck/internal/snapshot"
)

func bindSubjects(p *domain.Plan, b *snapshot.Bundle) error {
	var required []string
	if b != nil {
		for _, sub := range b.Subjects {
			if sub.Required {
				required = append(required, sub.ID)
			}
		}
	}
	for i, c := range p.Criteria {
		for _, id := range c.Subjects {
			if b == nil && id == "main" {
				continue
			}
			if b == nil || !slices.ContainsFunc(b.Subjects, func(s snapshot.Subject) bool { return s.ID == id }) {
				return fmt.Errorf("%w: unknown subject %s", routing.ErrMode, id)
			}
		}
		if b == nil {
			continue
		}
		if len(c.Subjects) == 0 {
			p.Criteria[i].Subjects = required
			if len(required) != 1 {
				p.Gaps = append(p.Gaps, domain.Missing("criterion", c.ID, "ambiguous", "Нет однозначной привязки к компонентам", "Указать subject_ids в утверждённых критериях"))
			}
		}
	}
	return nil
}

func scopeStatuses(r *domain.Report) {
	r.Subjects = slices.Clone(r.Subjects)
	for i, s := range r.Subjects {
		if s.Subject == "" {
			continue
		}
		sub := snapshot.Subject{ID: s.Subject, Required: s.Required}
		if s.ID != "" {
			sub.Snapshot = &s
		}
		var statuses []string
		for _, o := range r.Obligations {
			if o.Required && o.Subject == s.Subject {
				statuses = append(statuses, o.Status)
			}
		}
		r.Subjects[i].Status = sub.ScopeStatus(statuses)
	}
}
