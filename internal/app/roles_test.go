package app

import (
	"os"
	"slices"
	"testing"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/roles"
	"github.com/Shemistan/taskcheck/internal/routing"
	"github.com/Shemistan/taskcheck/internal/snapshot"
)

func TestT86_FullCatalog(t *testing.T) {
	c, err := roles.Load(t.Context(), roles.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for path, role := range map[string]string{"App.swift": "mobile-developer", ".github/workflows/test.yml": "devops-engineer", "migrations/002.sql": "dba", "docs/README.md": "technical-writer"} {
		p := domain.Plan{ReviewType: "code_review", Templates: templates(c), Limits: config.Defaults().Limits, Subjects: []snapshot.Snapshot{{Changes: []snapshot.Change{{Path: path}}}}}
		routing.Questions(&p, nil)
		p.Estimate.Remaining = 20
		routing.Auto(&p, routing.Response{}, []string{"solo"}, nil)
		if !slices.Contains(p.Roles, role) {
			t.Error(path, role, p.Roles, p.ProfileFacts)
		}
		if role == "mobile-developer" && !slices.ContainsFunc(p.Gaps, func(g domain.Gap) bool { return g.Code == "unsupported" && slices.Contains(g.Related, "native") }) {
			t.Fatal(p.Gaps)
		}
	}
}
func TestT19_KafkaRouting(t *testing.T) {
	c, err := roles.Load(t.Context(), roles.Options{Checks: map[string][]string{"sre": {"kafka-duplicate", "kafka-restart"}}})
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("../../testdata/roles/kafka-delivery.md")
	if err != nil {
		t.Fatal(err)
	}
	plan := domain.Plan{Templates: templates(c), Review: []domain.Question{{ID: "Q", Competency: "events"}}}
	resp := routing.Response{Specializations: []routing.Specialization{{Question: "Q", Markdown: string(data), Reason: "Kafka retry"}}, Assignments: []routing.Proposal{{Question: "Q", Role: "sre"}}}
	if err = specialize(&plan, c, &resp); err != nil {
		t.Fatal(err)
	}
	child := plan.Templates["kafka-delivery"]
	if child.Parent != "sre" || child.ContextBytes != 64000 || len(child.Checks) != 2 || resp.Assignments[0].Role != child.ID || plan.Review[0].RequiredRole != child.ID {
		t.Fatal(child)
	}
	if _, ok := c.Lookup(child.ID); ok {
		t.Fatal("temporary role persisted")
	}
}
