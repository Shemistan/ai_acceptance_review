package routing

import (
	"errors"
	"slices"
	"testing"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/domain"
)

func TestT16_ProfileModes(t *testing.T) {
	pool := []string{"a", "b"}
	profiles := map[string]config.Profile{"a": {Family: "one", Model: "one"}, "b": {Family: "two", Model: "two"}}
	o := config.Orchestration{Reviewers: pool, Manual: map[string][]string{"senior-developer": {"b"}, "business-analyst": {"a"}, "qa-engineer": pool}}
	o.Hybrid.DistinctFamilies = true
	plan := func(mode string, limit int) (domain.Plan, error) {
		p := domain.Plan{ReviewType: "code_review", Limits: config.Defaults().Limits}
		p.Estimate.Remaining = limit
		Questions(&p, []string{"business-analyst", "senior-developer", "qa-engineer"})
		for i, q := range p.Review {
			p.Review[i].Risk = "medium"
			if q.RequiredRole == "qa-engineer" {
				p.Review[i].Risk = "high"
			}
		}
		Offer(&p, pool, nil, profiles)
		o.Mode = mode
		err := (Resources{Profiles: profiles}).Route(&p, Response{}, pool, nil, o)
		return p, err
	}
	for mode, want := range map[string]int{"auto": 3, "matrix": 6, "manual": 4, "hybrid": 4, "budget": 3} {
		p, err := plan(mode, 21)
		if err != nil || len(p.Assignments) != want {
			t.Errorf("%s got %d: %v %+v", mode, len(p.Assignments), err, p.Decisions)
		}
	}
	p, err := plan("budget", 2)
	if err != nil || len(p.Assignments) != 2 || !slices.ContainsFunc(p.Gaps, func(g domain.Gap) bool { return g.Code == "budget" }) {
		t.Fatal(p.Gaps, err)
	}
	profiles["b"] = profiles["a"]
	p, err = plan("hybrid", 21)
	if err != nil || len(p.Assignments) != 3 || !slices.ContainsFunc(p.Gaps, func(g domain.Gap) bool { return g.Code == "unavailable" }) {
		t.Fatal(p.Gaps, err)
	}
	pool = pool[:1]
	if _, err = plan("manual", 21); !errors.Is(err, ErrMode) {
		t.Fatal(err)
	}
	p, err = plan("matrix", 21)
	if err != nil || len(p.Assignments) != 6 || len(p.Gaps) < 3 {
		t.Fatal(err, p.Gaps)
	}
}
