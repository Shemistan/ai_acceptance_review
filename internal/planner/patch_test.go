package planner

import (
	"slices"
	"testing"
	"time"

	"encoding/json"
	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/discovery"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/policy"
	"github.com/Shemistan/taskcheck/internal/snapshot"
	"github.com/Shemistan/taskcheck/schemas/v1"
)

func TestContractPlanEdits(t *testing.T) {
	parent := domain.Plan{ID: "parent", Version: 1, Revision: 1, ReviewType: "acceptance", Subjects: []snapshot.Snapshot{{}}, Roles: []string{"security-engineer", "senior-developer"}, Estimate: domain.Usage{Remaining: 3}}
	parent.Discovery = discovery.Index(snapshot.Snapshot{ID: domain.Digest("fixture")})
	access := Access{Pool: []string{"one", "two"}, Owner: true, Now: time.Unix(0, 0), Rules: []policy.Rule{{ID: "access", Roles: []string{"security-engineer"}, Surfaces: []string{"http_json"}}}, Checks: config.Checks{Mode: "sandbox", Allowed: []string{"a", "b"}}}
	patch := Patch{Version: 1, Reason: "Уточнить публичную границу", Changes: []Change{
		{Op: "add_criterion", Criterion: "AC-01", Text: "Перечень виден владельцу"},
		{Op: "include_scenario", Scenario: "list", Check: "a", Criteria: []string{"AC-01"}},
		{Op: "assign_profile", Role: "security-engineer", Profile: "two"},
		{Op: "add_role", Role: "qa-engineer"},
	}}
	r, err := Revise(parent, "child", patch, access)
	if err != nil || len(parent.Criteria) > 0 || len(r.Obligations) != 2 || len(r.Assignments) != 3 || !slices.ContainsFunc(r.Assignments, func(v domain.Assignment) bool { return v.Role == "security-engineer" && v.Profile == "two" }) {
		t.Fatal(err, r)
	}
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if err = schemas.Validate("plan", raw); err != nil {
		t.Fatal(err)
	}
	patch.Changes = []Change{{Op: "replace_scenario", Scenario: "list", Check: "b", Criteria: []string{"AC-01"}}, {Op: "bind_subject", Subject: "main", Criterion: "AC-01"}, {Op: "require_check", Check: "a"}}
	next, err := Revise(r, "next", patch, access)
	if err != nil || next.Scenarios[0].Check != "b" || r.Scenarios[0].Check != "a" || !slices.Equal(next.Checks, []string{"a", "b"}) {
		t.Fatal(next, err)
	}
	for _, bad := range []Change{{Op: "exclude_role", Role: "security-engineer"}, {Op: "require_check", Check: "forbidden"}, {Op: "exclude_criterion", Criterion: "AC-01", Scope: "main", Until: "1969-01-01T00:00:00Z"}, {Op: "bind_subject", Criterion: "AC-01", Subject: "another"}, {Op: "assign_profile", Role: "qa-engineer", Profile: "foreign"}} {
		patch.Changes = []Change{bad}
		if _, err := Revise(r, "invalid", patch, access); err == nil {
			t.Fatal(bad)
		}
	}
}
