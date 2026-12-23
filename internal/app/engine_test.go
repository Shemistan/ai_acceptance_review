package app

import (
	"bytes"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/criteria"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/policy"
	"github.com/Shemistan/taskcheck/internal/providers"
	"github.com/Shemistan/taskcheck/internal/snapshot"
	"github.com/Shemistan/taskcheck/internal/source"
	"github.com/Shemistan/taskcheck/internal/store"
	"github.com/Shemistan/taskcheck/internal/verdict"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("../../testdata/acceptance/contacts/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
func build(t *testing.T, text string, raw []byte, maxCalls int) (Saved, []providers.Invocation) {
	t.Helper()
	c, err := config.Parse(fixture(t, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	c.Limits.MaxCalls = maxCalls
	c.Profiles["denied"] = c.Profiles["solo"]
	c.Profiles["plain"] = config.Profile{Capabilities: []string{"text"}}
	c.Orchestration.Reviewers = []string{"denied", "plain", "solo"}
	c.Privacy.AllowedProfiles = append(c.Privacy.AllowedProfiles, "plain")
	req := Request{Config: c, Policy: policy.Project{Rules: []policy.Rule{{ID: "preserve-access", Checks: []string{"csv-authorized"}}}},
		Snapshot: &snapshot.Snapshot{ID: "GIT_MARKER", Files: []snapshot.File{{Path: "go.mod"}, {Path: "internal/csv.go", Data: []byte("DIFF_MARKER")}}, Changes: []snapshot.Change{{Path: "DIFF_MARKER"}}},
		Sources:  []source.Document{{ID: "T1", Text: text, Digest: source.Hash(text), Purpose: "target", Authority: "owner_input"}, {ID: "T2", Text: "AUTHOR_MARKER MEMORY_MARKER NEIGHBOR_MARKER", Digest: "context", Purpose: "context"}}}
	fake, err := providers.NewFake(raw)
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(t.TempDir()+"/state", time.Now)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, _, err = db.Reserve(t.Context(), store.Action{ID: "R", Plan: "P", Budget: "B", Request: "K", Limit: maxCalls})
	if err != nil {
		t.Fatal(err)
	}
	engine := Engine{Provider: fake, Ledger: db, Config: c, Run: "R", Budget: "B", PlanID: "P", Now: time.Now}
	saved, err := engine.Build(t.Context(), req, Binding{SourceHashes: []string{source.Hash(text)}})
	if err != nil {
		t.Fatal(err)
	}
	return saved, fake.Invocations()
}
func TestT04_BlindPacket(t *testing.T) {
	_, calls := build(t, string(fixture(t, "task.md")), fixture(t, "answers.json"), 24)
	if len(calls) != 3 || calls[0].Role != "requirements-extractor" || calls[1].Role != "requirements-auditor" || calls[0].Job == calls[1].Job {
		t.Fatal(calls)
	}
	for i, call := range calls[:2] {
		data, _ := json.Marshal(call)
		if bytes.Contains(data, []byte("_MARKER")) || !bytes.Contains(data, []byte("CSV-выгрузке")) {
			t.Fatal(string(data))
		}
		var packet criteria.Packet
		if json.Unmarshal(call.Data, &packet) != nil || len(packet.Targets) != 1 || len(packet.Draft) != i*2 {
			t.Fatal(packet)
		}
	}
}
func TestT48_TargetContext(t *testing.T) {
	saved, _ := build(t, string(fixture(t, "task.md")), fixture(t, "answers.json"), 24)
	p := saved.Plan
	if len(p.Criteria) != 2 || len(p.Sources) != 2 || p.Sources[1].Purpose != "context" {
		t.Fatal(p.Sources)
	}
	for _, c := range p.Criteria {
		if c.Source.ID != "T1" {
			t.Fatal(c)
		}
	}
	for _, g := range p.Gaps {
		if slices.Contains(g.Related, "T2") {
			t.Fatal(g)
		}
	}
}
func TestT07_AutoProfile(t *testing.T) {
	for _, bad := range []bool{false, true} {
		data := fixture(t, "answers.json")
		if bad {
			data = bytes.ReplaceAll(data, []byte(`"profile_id": "solo"`), []byte(`"profile_id": "rogue"`))
		}
		saved, calls := build(t, string(fixture(t, "task.md")), data, 24)
		p := saved.Plan
		if len(p.Assignments) != 2 || p.Assignments[0].Role == p.Assignments[1].Role {
			t.Fatal(p.Assignments)
		}
		for _, a := range p.Assignments {
			if a.Profile != "solo" || a.Reason == "" || a.Decision != "selected" {
				t.Fatal(a)
			}
		}
		if bad != (len(calls) == 4) || bad != slices.ContainsFunc(p.Gaps, func(g domain.Gap) bool { return g.Code == "local_fallback" }) {
			t.Fatal(p.Gaps)
		}
		if bytes.Contains(calls[2].Data, []byte("denied")) || bytes.Contains(calls[2].Data, []byte("plain")) {
			t.Fatal(string(calls[2].Data))
		}
	}
}
func TestT33_CompoundAudit(t *testing.T) {
	text := "Скрыть телефон в карточке и CSV"
	quote := func(v string) domain.Quote {
		n := strings.Index(text, v)
		return domain.Quote{ID: "T1", Start: n, End: n + len(v), StartLine: 1, EndLine: 1, Text: v}
	}
	c := domain.Criterion{ID: "AC-01", Source: quote(text), Preconditions: []domain.Quote{}, Then: "Скрыть телефон в карточке", Mandatory: true, Surfaces: []string{"html"}, Evidence: []string{"behavior"}}
	first := criteria.Extraction{Version: 1, Criteria: []domain.Criterion{c}}
	c.Source = quote("Скрыть телефон в карточке и")
	csv := c
	csv.ID = "AC-02"
	csv.Source = quote("CSV")
	csv.Then = "Скрыть телефон в CSV"
	csv.Surfaces = []string{"csv"}
	corrected := criteria.Extraction{Version: 1, Criteria: []domain.Criterion{c, csv}}
	mapped := domain.Fragment{Source: c.Source, Criterion: c.ID, Decision: "mapped"}
	missing := domain.Fragment{Source: csv.Source, Decision: "missing", Reason: "Пропущена вторая операция"}
	a := criteria.Audit{Version: 1, Fragments: []domain.Fragment{mapped, missing}}
	both := criteria.Audit{Version: 1, Fragments: []domain.Fragment{mapped, {Source: csv.Source, Criterion: csv.ID, Decision: "mapped"}}}
	raw, _ := json.Marshal(map[string]any{"extract": []criteria.Extraction{first, corrected}, "audit": []criteria.Audit{a, both}})
	for _, limit := range []int{2, 4} {
		saved, calls := build(t, text, raw, limit)
		p := saved.Plan
		if len(calls) != limit || p.Estimate.Remaining != 0 {
			t.Fatal(len(calls), p.Estimate)
		}
		if limit == 2 && len(p.Questions) == 0 || limit == 4 && (len(p.Criteria) != 2 || len(p.Questions) != 0 || !bytes.Contains(calls[2].Data, []byte("missing"))) {
			t.Fatal(p.Questions, p.Criteria)
		}
		r := verdict.Evaluate(verdict.Input{Plan: p, Freshness: "current"})
		if r.Exit != 20 {
			t.Fatal(r.Exit)
		}
	}
	packet := criteria.Packet{Targets: []criteria.Target{{ID: "T1", Text: text}}}
	for _, bad := range []domain.Quote{{ID: "T1", Text: "CSV", Start: 0, End: 3, StartLine: 1, EndLine: 1}, {ID: "T1", Text: text, End: len(text), StartLine: 1, EndLine: 2}, {ID: "T2", Text: text, End: len(text), StartLine: 1, EndLine: 1}} {
		if packet.Valid(bad) {
			t.Fatal(bad)
		}
	}
}
func TestT08_AmbiguousRequirement(t *testing.T) {
	raw := bytes.ReplaceAll(fixture(t, "answers.json"), []byte(`"question": ""`), []byte(`"question": "Скрыть только на экране?"`))
	saved, _ := build(t, string(fixture(t, "task.md")), raw, 24)
	r := verdict.Evaluate(verdict.Input{Plan: saved.Plan, Freshness: "current"})
	if len(r.Questions) == 0 || r.Exit != 20 || r.Criteria[0].Status != "needs_clarification" {
		t.Fatal(r)
	}
}

func TestContractReviewReferences(t *testing.T) {
	packet := ReviewPacket{Criteria: []domain.Criterion{{ID: "AC-01"}}, Files: map[string]string{"file": "one\ntwo\n"}}
	good := domain.Candidate{Criteria: []string{"AC-01"}, Location: domain.Location{Subject: "main", Path: "file", Side: "head", Line: 2}}
	for _, alter := range []func(*domain.Candidate){
		func(c *domain.Candidate) { c.Location.Line = 3 },
		func(c *domain.Candidate) { c.Location.Side = "base" },
		func(c *domain.Candidate) { c.Criteria = []string{"foreign"} },
		func(c *domain.Candidate) { c.Evidence = []string{"invented"} },
	} {
		c := good
		alter(&c)
		r := ReviewResult{Candidates: []domain.Candidate{c}}
		if r.Check(packet) == nil {
			t.Fatal(c)
		}
	}
}
