package routing_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Shemistan/taskcheck/internal/app"
	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/criteria"
	"github.com/Shemistan/taskcheck/internal/discovery"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/planner"
	"github.com/Shemistan/taskcheck/internal/policy"
	"github.com/Shemistan/taskcheck/internal/providers"
	"github.com/Shemistan/taskcheck/internal/routing"
	"github.com/Shemistan/taskcheck/internal/snapshot"
	"github.com/Shemistan/taskcheck/internal/source"
	"github.com/Shemistan/taskcheck/internal/store"
	"github.com/Shemistan/taskcheck/internal/verdict"
	"github.com/Shemistan/taskcheck/prompts"
	"github.com/Shemistan/taskcheck/roles"
	"github.com/Shemistan/taskcheck/schemas/v1"
	"gopkg.in/yaml.v3"
)

var solo = []string{"solo"}

// Only the first public ticket and the base tree cross the test boundary.
// No project name, family, branch, pair ID or expected outcome is passed in.
func project(t *testing.T, name string) domain.Plan {
	t.Helper()
	root := os.DirFS("../../testdata/projects")
	data, err := fs.ReadFile(root, "suite.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var suite struct {
		Pairs []struct{ Project, Task string }
	}
	if err = yaml.Unmarshal(data, &suite); err != nil {
		t.Fatal(err)
	}
	var text string
	for _, pair := range suite.Pairs {
		if pair.Project == name {
			text = pair.Task
			break
		}
	}
	if text == "" {
		t.Fatal(name)
	}
	tree, err := fs.Sub(root, name+"/base")
	if err != nil {
		t.Fatal(err)
	}
	s := snapshot.Snapshot{ID: domain.Digest("snapshot")}
	err = fs.WalkDir(tree, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := fs.ReadFile(tree, path)
		s.Files = append(s.Files, snapshot.File{Path: path, Data: data})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	quote := domain.Quote{ID: "T1", Text: text, End: len(text), StartLine: 1, EndLine: 1}
	p := domain.Plan{Version: 1, ID: "P", Revision: 1, ReviewType: "acceptance", Mode: "auto", Snapshot: s.ID, Subjects: []snapshot.Snapshot{s}, Discovery: discovery.Index(s), Sources: []source.Document{{ID: "T1", Purpose: "target", Text: text, Digest: source.Hash(text), Authority: "owner_input"}}, Criteria: []domain.Criterion{{ID: "AC-01", Source: quote, Preconditions: []domain.Quote{}, Then: text, Mandatory: true, Surfaces: []string{"unspecified"}, Evidence: []string{"behavior"}}}, Estimate: domain.Usage{Remaining: 8}}
	if len(p.Discovery.Interfaces) == 0 {
		t.Fatal("empty discovery")
	}
	return p
}

func prepare(p *domain.Plan, rules ...policy.Rule) {
	facts := routing.Profile(p)
	matched := planner.Rules(p, facts, policy.Project{Rules: rules})
	planner.Prepare(p, nil, matched, config.Checks{})
	routing.Offer(p, solo, nil, nil)
}

func decision(t *testing.T, p domain.Plan, skill, kind string) domain.Assignment {
	t.Helper()
	for _, d := range p.Decisions {
		if d.Competency == skill && d.Decision == kind {
			if d.Fact == "" && kind != "rejected" || d.Reason == "" || d.Text == "" || len(d.Obligations)+len(d.Risks) == 0 || len(d.Evidence) == 0 {
				t.Fatal("incomplete decision", d)
			}
			return d
		}
	}
	t.Fatalf("missing %s %s: %+v", skill, kind, p.Decisions)
	return domain.Assignment{}
}

func TestT76_AutoSpecialists(t *testing.T) {
	for _, tc := range []struct {
		name        string
		want, avoid []string
	}{
		{"orders", []string{"backend-developer"}, []string{"frontend-developer", "ux-designer"}},
		{"web", []string{"frontend-developer", "ux-designer"}, []string{"backend-developer", "security-engineer"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := project(t, tc.name)
			prepare(&p)
			routing.Auto(&p, routing.Response{}, solo, nil)
			for _, id := range tc.want {
				if !slices.Contains(p.Roles, id) {
					t.Fatal(p.Roles, p.ProfileFacts)
				}
			}
			for _, id := range tc.avoid {
				if slices.Contains(p.Roles, id) {
					t.Fatal(p.Roles, p.ProfileFacts)
				}
			}
			for _, label := range slices.Concat(p.Work, p.Areas) {
				if len(p.ProfileFacts[label]) == 0 {
					t.Fatal(label)
				}
			}
			if tc.name == "web" {
				decision(t, p, "client_logic", "selected")
				decision(t, p, "visual", "selected")
			} else {
				decision(t, p, "api", "selected")
				if !strings.Contains(strings.Join(p.ProfileFacts["api"], " "), "text/csv") {
					t.Fatal(p.ProfileFacts)
				}
			}
		})
	}
	// Change the task only. The Go server and JS manifests stay unchanged.
	p := project(t, "web")
	p.Sources[0].Text = "Исправить JSON API и добавить CSV"
	p.Criteria[0].Then = p.Sources[0].Text
	p.Criteria[0].Source.Text = p.Sources[0].Text
	prepare(&p)
	routing.Auto(&p, routing.Response{}, solo, nil)
	if !slices.Equal(p.Roles, []string{"backend-developer"}) || len(p.Work) < 2 {
		t.Fatal(p.Roles, p.Work)
	}
}

func accessRule() policy.Rule {
	return policy.Rule{ID: "ownership", When: policy.Conditions{Areas: []string{"authz"}}, Roles: []string{"security-engineer"}, Surfaces: []string{"browser", "http_json"}, Evidence: []string{"behavior"}, Reason: "Проверить владельца через обе границы"}
}

func TestT77_MandatorySecurity(t *testing.T) {
	p := project(t, "learning")
	prepare(&p, accessRule())
	if !strings.Contains(strings.Join(p.ProfileFacts["api"], " "), "→") {
		t.Fatal("missing discovered consumer", p.ProfileFacts)
	}
	resp := routing.Response{Version: 1}
	for _, q := range p.Review {
		if q.Required && q.RequiredRole == "" {
			resp.Assignments = append(resp.Assignments, routing.Proposal{Question: q.ID, Role: q.Options[0].Role, Profile: "solo", Risk: "low", Fact: q.Fact, Reason: "Сверить переход"})
		}
	}
	routing.Auto(&p, resp, solo, nil)
	for _, skill := range []string{"client_logic", "api", "storage", "authz"} {
		if !slices.ContainsFunc(p.Decisions, func(a domain.Assignment) bool {
			return a.Competency == skill && (a.Decision == "selected" || a.Decision == "merged") && len(a.Obligations) > 0
		}) {
			t.Fatal(skill, p.Decisions)
		}
	}
	d := decision(t, p, "authz", "selected")
	if d.Role != "security-engineer" || !d.Required || d.Origin != "local" || !strings.Contains(d.Reason, "ownership") {
		t.Fatal(d)
	}
	// Isolate the effect of the missing expert. Every other observation is
	// supplied as verified input at the verdict boundary, including policy.
	p.Gaps = nil
	in := verdict.Input{Freshness: "current", Evidence: []string{"E"}}
	for _, o := range p.Obligations {
		in.Observations = append(in.Observations, domain.Observation{Obligation: o.ID, Snapshot: p.Snapshot, Subject: o.Subject, Sample: "candidate", Kind: "behavior", Verified: true, Result: "satisfied", Evidence: in.Evidence})
	}
	in.Plan = p
	if r := verdict.Evaluate(in); r.Exit != 0 {
		t.Fatal(r.Exit, r.Gaps)
	}
	routing.Auto(&p, resp, solo, []string{"frontend-developer", "backend-developer"})
	d = decision(t, p, "authz", "missing")
	in.Plan = p
	if r := verdict.Evaluate(in); r.Exit != 20 || len(r.Gaps) != 1 || r.Gaps[0].ID != d.Gap || d.Code != "forbidden" {
		t.Fatal(r.Exit, r.Gaps, d)
	}
	routing.Auto(&p, resp, nil, nil)
	if d = decision(t, p, "authz", "missing"); d.Code != "unavailable" || d.Gap == "" {
		t.Fatal(d)
	}
}

func TestT84_StableRouting(t *testing.T) {
	p := project(t, "learning")
	prepare(&p, accessRule())
	var proposals []routing.Proposal
	for _, q := range p.Review {
		if !q.Required {
			continue
		}
		prop := routing.Proposal{Question: q.ID, Role: q.Options[0].Role, Profile: "solo", Fact: q.Fact, Reason: "Связать запрос и ответ", Risk: "low"}
		proposals = append(proposals, prop)
		if q.Competency == "storage" {
			second := q
			second.ID, second.Independent = "Q-independent", true
			p.Review = append(p.Review, second)
			prop.Role = "senior-developer"
			proposals = append(proposals, prop)
			prop.Fact = "произвольный путь"
			proposals = append(proposals, prop)
		}
	}
	before := domain.Digest(p.Obligations)
	routing.Auto(&p, routing.Response{Assignments: proposals}, solo, nil)
	want, _ := json.Marshal(p)
	if err := schemas.Validate("plan", want); err != nil {
		t.Fatal(err)
	}
	for i := range proposals {
		rotated := slices.Concat(proposals[i:], proposals[:i], proposals)
		slices.Reverse(rotated)
		routing.Auto(&p, routing.Response{Assignments: rotated}, solo, nil)
		if got, _ := json.Marshal(p); !bytes.Equal(got, want) {
			t.Fatal("redelivery changed plan", i)
		}
	}
	if len(p.Assignments) != 4 || !slices.ContainsFunc(p.Assignments, func(a domain.Assignment) bool { return a.Question == "Q-independent" && len(a.Questions) == 1 }) {
		t.Fatal(p.Assignments)
	}
	for _, code := range []string{"irrelevant", "duplicate"} {
		if !slices.ContainsFunc(p.Decisions, func(a domain.Assignment) bool { return a.Decision == "rejected" && a.Code == code }) {
			t.Fatal(code, p.Decisions)
		}
	}
	if d := decision(t, p, "storage", "selected"); d.Risk != "high" {
		t.Fatal(d)
	}
	p.Estimate.Remaining = 1
	routing.Auto(&p, routing.Response{Assignments: proposals}, solo, nil)
	if len(p.Assignments) != 1 || p.Assignments[0].Role != "security-engineer" || domain.Digest(p.Obligations) != before {
		t.Fatal(p.Assignments)
	}
	for _, q := range p.Review {
		if q.Required && q.RequiredRole == "" && !slices.ContainsFunc(p.Decisions, func(a domain.Assignment) bool {
			return a.Question == q.ID && a.Decision == "missing" && a.Code == "budget" && a.Gap != ""
		}) {
			t.Fatal(q, p.Decisions)
		}
	}
}

func TestT84_CoverageAndLimits(t *testing.T) {
	p := project(t, "web")
	p.Criteria[0].Evidence = []string{"visual"}
	prepare(&p)
	o := p.Obligations[0]
	verified := domain.Observation{Subject: o.Subject, Snapshot: p.Snapshot, Obligation: o.ID, Kind: "visual", Sample: "candidate", Result: "satisfied", Evidence: []string{"E"}, Verified: true}
	r := routing.Resources{Observations: []domain.Observation{verified}}
	r.Auto(&p, routing.Response{}, solo, nil)
	a := decision(t, p, "visual", "covered_by_check")
	raw, _ := json.Marshal(a)
	if !bytes.Contains(raw, []byte(`"role_id":null`)) || schemas.Validate("routing_decision", raw) != nil {
		t.Fatal(string(raw))
	}
	decision(t, p, "client_logic", "selected")
	r.Observations[0].Snapshot = "old"
	r.Auto(&p, routing.Response{}, solo, nil)
	decision(t, p, "visual", "selected")
	profiles := map[string]config.Profile{"short": {ContextBytes: 16}, "private": {DataClasses: []string{"task"}}, "solo": {}}
	routing.Offer(&p, []string{"short", "private", "solo"}, nil, profiles)
	for _, q := range p.Review {
		for _, opt := range q.Options {
			if !slices.Equal(opt.Profiles, solo) {
				t.Fatal(q)
			}
		}
	}
}

func TestT76_BuiltinRoles(t *testing.T) {
	if len(roles.Catalog) != 16 || len(roles.Builtin) != 7 || len(prompts.Review) != 7 {
		t.Fatal(roles.Catalog)
	}
	for id, name := range roles.Catalog {
		r, ok := roles.Builtin[id]
		if name == "unsupported" {
			if ok || prompts.Review[id] != "" {
				t.Fatal(id)
			}
		} else if !ok || !strings.Contains(prompts.Review[id], r.Instructions) || !strings.Contains(prompts.Review[id], r.Evidence) {
			t.Fatal(id)
		}
	}
}

// Exercise the planner boundary as well as the local algorithm. An incomplete
// but schema-valid answer must not erase the usable part of the plan.
func TestT77_PlannerOmission(t *testing.T) {
	p := project(t, "learning")
	rule := accessRule()
	prepare(&p, rule)
	var draft routing.Response
	draft.Version = 1
	draft.Scenarios = []domain.Scenario{{ID: "flow", Subject: "main", Criteria: []string{"AC-01"}, Check: "observe"}}
	for _, q := range p.Review {
		if q.Required && q.RequiredRole == "" {
			draft.Assignments = append(draft.Assignments, routing.Proposal{Question: q.ID, Fact: q.Fact, Role: q.Options[0].Role, Profile: "solo", Reason: "Сопоставить действия с результатом", Risk: "medium"})
		}
	}
	recording, err := json.Marshal(map[string]any{
		"extract": []criteria.Extraction{{Version: 1, Criteria: p.Criteria}},
		"audit":   []criteria.Audit{{Version: 1, Fragments: []domain.Fragment{{Source: p.Criteria[0].Source, Criterion: "AC-01", Decision: "mapped"}}}},
		"plan":    []routing.Response{draft, draft},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, budget := range []int{4, 12} {
		fake, err := providers.NewFake(recording)
		if err != nil {
			t.Fatal(err)
		}
		c := config.Defaults()
		c.Profiles = map[string]config.Profile{"solo": {Capabilities: []string{"text", "structured"}}}
		c.Orchestration.Orchestrator = "solo"
		c.Orchestration.Reviewers, c.Privacy.AllowedProfiles = solo, solo
		c.Checks = config.Checks{Mode: "sandbox", Allowed: []string{"observe"}}
		c.Limits.MaxCalls = budget
		now := func() time.Time { return time.Unix(110, 0) }
		db, err := store.Open(t.TempDir()+"/state", now)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		if _, _, err = db.Reserve(t.Context(), store.Action{ID: "R", Plan: "P", Budget: "B", Request: "key", Limit: budget}); err != nil {
			t.Fatal(err)
		}
		engine := app.Engine{Config: c, Provider: fake, Ledger: db, Run: "R", PlanID: "P", Budget: "B", Now: now}
		req := app.Request{Sources: p.Sources, Snapshot: &p.Subjects[0], Config: c, Policy: policy.Project{Rules: []policy.Rule{rule}}}
		saved, err := engine.Build(t.Context(), req, app.Binding{})
		if err != nil {
			t.Fatal(err)
		}
		plan := saved.Plan
		if d := decision(t, plan, "authz", "selected"); d.Role != "security-engineer" || d.Origin != "local" {
			t.Fatal(d)
		}
		if len(plan.Scenarios) != 1 || len(plan.Obligations) != 3 || len(plan.Assignments)+plan.Estimate.Calls > budget {
			t.Fatal(plan.Estimate, plan.Scenarios)
		}
		if budget == 4 && (len(fake.Invocations()) != 3 || len(plan.Assignments) != 1) {
			t.Fatal(plan.Estimate)
		}
		if budget == 12 {
			if len(fake.Invocations()) != 4 || len(plan.Assignments) != 3 {
				t.Fatal(plan.Estimate)
			}
			if d := decision(t, plan, "client_logic", "selected"); d.Origin != "model" || !slices.Equal(d.Scenarios, []string{"flow"}) {
				t.Fatal(d)
			}
			var packet planner.Packet
			if json.Unmarshal(fake.Invocations()[3].Data, &packet) != nil || !strings.Contains(packet.Error, "Q-security-engineer") {
				t.Fatal(packet.Error)
			}
		}
	}
}

func TestT84_LocalPriority(t *testing.T) {
	makeQuestion := func(id, skill, risk string) domain.Question {
		return domain.Question{ID: id, Competency: skill, Risk: risk, Required: true, Subject: "main", Risks: []string{id}, Fact: id, Reason: "Проверить риск", Question: "Как проявляется риск?"}
	}
	api := makeQuestion("Q1", "api", "medium")
	state := makeQuestion("Q2", "storage", "medium")
	code := makeQuestion("Q3", "implementation", "high")
	for _, tc := range []struct {
		qs    []domain.Question
		role  string
		count int
	}{
		{[]domain.Question{api, state}, "backend-developer", 2},
		{[]domain.Question{api, state, code}, "senior-developer", 2},
		{[]domain.Question{state}, "backend-developer", 1},
	} {
		p := domain.Plan{Review: tc.qs, Estimate: domain.Usage{Remaining: 1}}
		routing.Auto(&p, routing.Response{}, solo, nil)
		if len(p.Assignments) != 1 || p.Assignments[0].Role != tc.role || len(p.Assignments[0].Questions) != tc.count {
			t.Fatal(p.Assignments)
		}
	}
	// When coverage and risk tie, reuse a compatible session before choosing by ID.
	code.RequiredRole = "senior-developer"
	p := domain.Plan{Review: []domain.Question{code, state}, Estimate: domain.Usage{Remaining: 3}}
	routing.Auto(&p, routing.Response{}, solo, nil)
	if len(p.Assignments) != 1 || decision(t, p, "storage", "merged").Role != "senior-developer" {
		t.Fatal(p.Assignments)
	}
}

func TestT84_Rejections(t *testing.T) {
	p := project(t, "orders")
	prepare(&p)
	q := p.Review[slices.IndexFunc(p.Review, func(q domain.Question) bool { return q.Competency == "api" })]
	good := routing.Proposal{Question: q.ID, Role: "backend-developer", Profile: "solo", Risk: "medium", Fact: q.Fact, Reason: "Проследить контракт"}
	for _, code := range []string{"irrelevant", "duplicate", "forbidden", "no_capability", "budget", "unavailable"} {
		bad := good
		var only []string
		p.Estimate.Remaining = 4
		var resp routing.Response
		switch code {
		case "irrelevant":
			bad.Fact = ""
		case "duplicate":
			bad.Reason = "Другой ответ"
			resp.Assignments = []routing.Proposal{good}
		case "forbidden":
			only = []string{"qa-engineer"}
		case "no_capability":
			bad.Role = "ux-designer"
		case "budget":
			p.Estimate.Remaining = 0
		case "unavailable":
			bad.Profile = "foreign"
		}
		resp.Assignments = append(resp.Assignments, bad)
		routing.Auto(&p, resp, solo, only)
		d := decision(t, p, "api", "rejected")
		if d.Code != code {
			t.Fatal(code, d)
		}
		if code == "irrelevant" || code == "no_capability" || code == "unavailable" {
			if repaired := decision(t, p, "api", "selected"); repaired.Origin != "local" || repaired.Profile != "solo" {
				t.Fatal(repaired)
			}
		}
	}
}

func TestT76_ScopedQuestions(t *testing.T) {
	p := project(t, "web")
	p.Criteria = nil
	for i, tc := range []struct{ effect, surface, kind string }{
		{"Панель соответствует эталону", "browser", "visual"},
		{"После нажатия обновляется список", "browser", "behavior"},
		{"API возвращает JSON", "http_json", "behavior"},
	} {
		id := fmt.Sprintf("AC-%02d", i+1)
		p.Criteria = append(p.Criteria, domain.Criterion{ID: id, Then: tc.effect, Surfaces: []string{tc.surface}, Evidence: []string{tc.kind}, Mandatory: true})
		p.Scenarios = append(p.Scenarios, domain.Scenario{ID: "S-" + id, Subject: "main", Criteria: []string{id}})
	}
	prepare(&p)
	routing.Auto(&p, routing.Response{}, solo, nil)
	for _, tc := range []struct{ skill, id string }{{"visual", "AC-01"}, {"api", "AC-03"}} {
		d := decision(t, p, tc.skill, "selected")
		b := routing.Project(p, d)
		if len(b.Criteria) != 1 || b.Criteria[0].ID != tc.id || len(b.Scenarios) != 1 || b.Scenarios[0].ID != "S-"+tc.id || len(b.Questions) != 1 || len(b.Questions[0].Options) > 0 {
			t.Fatal(tc, b)
		}
	}
	p.ReviewType = "code_review"
	p.Subjects[0].Changes = []snapshot.Change{{Path: "frontend/security.go", OldPath: "src/tool.go"}}
	p.Risks = []string{"regression"}
	prepare(&p)
	routing.Auto(&p, routing.Response{}, solo, nil)
	d := decision(t, p, "implementation", "selected")
	if len(p.Obligations) > 0 || !slices.Equal(p.Roles, []string{"senior-developer"}) || !slices.Contains(d.Risks, "regression") || !strings.Contains(d.Reason, "frontend/security.go") {
		t.Fatal(d, p.Roles, p.Obligations)
	}
}
