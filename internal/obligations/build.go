// Package obligations computes the denominator before model planning.
package obligations

import (
	"slices"

	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/policy"
)

func Build(cs []domain.Criterion, service string, rules []policy.Rule) []domain.Obligation {
	var out []domain.Obligation
	add := func(o domain.Obligation) {
		if o.Subject == "" {
			o.Subject = "main"
		}
		o.Service, o.Required = service, true
		o.Assertions, o.Gaps = []string{}, []string{}
		o.ID = "O-" + domain.Digest(o)[:16]
		out = append(out, o)
	}
	for _, c := range cs {
		subjects := c.Subjects
		if len(subjects) == 0 {
			subjects = []string{"main"}
		}
		for _, subject := range domain.Sorted(subjects) {
			for _, surface := range domain.Sorted(c.Surfaces) {
				add(domain.Obligation{Subject: subject, Criterion: c.ID, Surface: surface, Principal: c.Given, Preconditions: c.Given, Action: c.When, Effect: c.Then, Evidence: domain.Sorted(c.Evidence)})
			}
		}
	}
	for _, r := range rules {
		evidence := domain.Sorted(r.Evidence)
		if len(evidence) == 0 {
			evidence = []string{"behavior"}
		}
		surfaces := slices.Clone(r.Surfaces)
		if len(surfaces) == 0 && len(r.Checks) == 0 && len(r.Evidence) > 0 {
			surfaces = []string{"unspecified"}
		}
		for _, s := range domain.Sorted(surfaces) {
			add(domain.Obligation{Policy: r.ID, Surface: s, Effect: r.Reason, Evidence: evidence})
		}
		for _, check := range domain.Sorted(r.Checks) {
			add(domain.Obligation{Policy: r.ID, Entry: check, Surface: "check", Effect: r.Reason, Evidence: evidence})
		}
	}
	return out
}
