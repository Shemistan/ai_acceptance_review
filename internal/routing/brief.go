package routing

import (
	"cmp"
	"encoding/json"
	"slices"

	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/prompts"
)

// Brief is the same projection used to check context limits and to dispatch
// work. Neither planner alternatives nor other reviewers' opinions belong here.
type Brief struct {
	Questions   []domain.Question   `json:"questions"`
	Criteria    []domain.Criterion  `json:"criteria"`
	Obligations []domain.Obligation `json:"obligations"`
	Scenarios   []domain.Scenario   `json:"scenarios"`
}

func Project(p domain.Plan, a domain.Assignment) Brief {
	var b Brief
	for _, q := range p.Review {
		if q.ID == a.Question || slices.Contains(a.Questions, q.ID) {
			q.Options = nil
			b.Questions = append(b.Questions, q)
		}
	}
	for _, c := range p.Criteria {
		if slices.Contains(a.Criteria, c.ID) {
			b.Criteria = append(b.Criteria, c)
		}
	}
	for _, o := range p.Obligations {
		if slices.Contains(a.Obligations, o.ID) {
			b.Obligations = append(b.Obligations, o)
		}
	}
	for _, s := range p.Scenarios {
		if slices.Contains(a.Scenarios, s.ID) {
			b.Scenarios = append(b.Scenarios, s)
		}
	}
	return b
}

func InputSize(p domain.Plan, a domain.Assignment) int {
	data, _ := json.Marshal(Project(p, a))
	if r, ok := p.Templates[a.Role]; ok {
		return len(data) + 1024 + len(prompts.CommonReview) + len(r.Instructions)
	}
	return len(data) + Overhead(a.Role)
}

// Allow for invocation IDs, JSON framing and snapshot metadata.
func Overhead(role string) int { return 1024 + len(prompts.Review[role]) }

func assignment(p *domain.Plan, q domain.Question) domain.Assignment {
	a := domain.Assignment{Question: q.ID, Text: q.Question, Fact: q.Fact, Obligations: q.Obligations, Risks: q.Risks, Competency: q.Competency, Required: q.Required, Risk: cmp.Or(q.Risk, "medium"), Reason: q.Reason, Limitations: []string{"static_only"}}
	var checks []string
	for _, o := range p.Obligations {
		if !slices.Contains(q.Obligations, o.ID) {
			continue
		}
		if o.Criterion != "" {
			a.Criteria = append(a.Criteria, o.Criterion)
		}
		if o.Entry != "" {
			checks = append(checks, o.Entry)
		}
		a.Evidence = append(a.Evidence, o.Evidence...)
	}
	if q.Competency == "visual" && !slices.ContainsFunc(a.Evidence, func(kind string) bool { return surfaceArea(kind) == "design" }) {
		a.Evidence = append(a.Evidence, "visual")
	}
	if q.Implementation || len(a.Evidence) == 0 {
		a.Evidence = append(a.Evidence, "code")
	}
	a.Criteria, a.Evidence = domain.Sorted(a.Criteria), domain.Sorted(a.Evidence)
	for _, s := range p.Scenarios {
		if (s.Subject == q.Subject || slices.ContainsFunc(p.Obligations, func(o domain.Obligation) bool { return o.Subject == s.Subject && slices.Contains(a.Obligations, o.ID) })) && (slices.Contains(checks, s.Check) || slices.ContainsFunc(s.Criteria, func(id string) bool { return slices.Contains(a.Criteria, id) })) {
			a.Scenarios = append(a.Scenarios, s.ID)
		}
	}
	a.Scenarios = domain.Sorted(a.Scenarios)
	return a
}
