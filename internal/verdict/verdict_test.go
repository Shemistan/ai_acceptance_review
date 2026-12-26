package verdict

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/obligations"
	"github.com/Shemistan/taskcheck/internal/policy"
	"github.com/Shemistan/taskcheck/internal/report"
	"github.com/Shemistan/taskcheck/internal/source"
)

func observed(id, result string) domain.Observation {
	return domain.Observation{Obligation: id, Subject: "main", Snapshot: "snapshot", Sample: "candidate", Result: result, Kind: "behavior", Verified: true, Evidence: []string{"E1"}}
}
func complete() Input {
	c := domain.Criterion{ID: "AC-02", Mandatory: true, Surfaces: []string{"http_csv"}, Evidence: []string{"behavior"}}
	p := domain.Plan{Snapshot: "snapshot", ReviewType: "acceptance", Criteria: []domain.Criterion{c}, Sources: []source.Document{{Purpose: "target", Authority: "approved_revision"}}}
	p.Obligations = obligations.Build(p.Criteria, "service", nil)
	return Input{Plan: p, Freshness: "current", Now: time.Unix(1000, 0), BlockSeverities: []string{"critical", "high"}, Observations: []domain.Observation{observed(p.Obligations[0].ID, "satisfied")}, Evidence: []string{"E1"}}
}
func TestContractDecisionTable(t *testing.T) {
	for _, tt := range []struct {
		name     string
		modify   func(*Input)
		code     int
		verdict  string
		complete bool
	}{
		{"pass", func(i *Input) {}, 0, "accepted", true},
		{"notes", func(i *Input) { i.Findings = []domain.Finding{{Status: "advisory"}} }, 0, "accepted_with_notes", true},
		{"failed", func(i *Input) { i.Observations[0].Result = "violated" }, 10, "changes_requested", true},
		{"gap", func(i *Input) { i.Observations = nil }, 20, "inconclusive", false},
		{"dispute", func(i *Input) {
			i.Findings = []domain.Finding{{Status: "unresolved", Candidate: domain.Candidate{Severity: "high"}}}
		}, 20, "inconclusive", false},
		{"unknown origin", func(i *Input) {
			i.Findings = []domain.Finding{{Status: "confirmed", Origin: "unknown", Candidate: domain.Candidate{Severity: "high"}}}
		}, 20, "inconclusive", false},
		{"introduced", func(i *Input) {
			i.Findings = []domain.Finding{{Status: "confirmed", Origin: "introduced", Candidate: domain.Candidate{Severity: "high"}}}
		}, 10, "changes_requested", true},
		{"untrusted violation", func(i *Input) {
			i.Plan.Sources[0].Authority = "candidate_unapproved"
			i.Observations[0].Result = "violated"
		}, 20, "inconclusive", false},
		{"changed", func(i *Input) { i.Freshness = "changed" }, 20, "inconclusive", true},
		{"unknown", func(i *Input) { i.Freshness = "unknown" }, 20, "inconclusive", true},
		{"changed blocker", func(i *Input) { i.Freshness = "changed"; i.Observations[0].Result = "violated" }, 10, "changes_requested", true},
		{"diff-only", func(i *Input) { i.Plan = domain.Plan{ReviewType: "code_review"} }, 21, "reviewed_only", true},
		{"diff-only timeout", func(i *Input) {
			i.Plan = domain.Plan{ReviewType: "code_review"}
			i.Jobs = []domain.Job{{Required: true, Status: "timed_out"}}
		}, 20, "inconclusive", false},
		{"empty", func(i *Input) { i.Plan = domain.Plan{ReviewType: "acceptance"} }, 20, "inconclusive", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			i := complete()
			tt.modify(&i)
			r := Evaluate(i)
			if r.Exit != tt.code || r.Complete != tt.complete || r.Verdict != tt.verdict || r.Stale != (i.Freshness == "changed") || r.Coverage.Applicable == 0 && r.Coverage.PassedRatio != nil {
				t.Fatal(r)
			}
		})
	}
}
func TestT10_PartialBlocker(t *testing.T) {
	i := complete()
	for _, s := range []string{"succeeded", "timed_out", "succeeded", "succeeded"} {
		i.Jobs = append(i.Jobs, domain.Job{Purpose: "review", Status: s, Required: true})
	}
	for _, code := range []int{20, 10} {
		if code == 10 {
			i.Observations[0].Result = "violated"
		}
		r := Evaluate(i)
		if r.Complete || r.Exit != code || r.Coverage.Total != 4 || r.Coverage.Completed != 3 {
			t.Fatal(r)
		}
	}
}
func TestT35_WeakEvidence(t *testing.T) {
	for _, kind := range []string{"csv_header", "maskPhone()", "code", "control", "wrong snapshot", "missing evidence", "unverified"} {
		i := complete()
		v := &i.Observations[0]
		switch kind {
		case "control":
			v.Sample = "control"
		case "wrong snapshot":
			v.Snapshot = "other"
		case "missing evidence":
			i.Evidence = nil
		case "unverified":
			v.Verified = false
		default:
			v.Kind = kind
		}
		r := Evaluate(i)
		if r.Exit != 20 || r.Criteria[0].Status != "not_verified" || len(r.Gaps) == 0 {
			t.Fatal(kind, r)
		}
	}
}
func TestT39_ExistingDefect(t *testing.T) {
	i := complete()
	i.Findings = []domain.Finding{{Status: "confirmed", Origin: "pre_existing", Candidate: domain.Candidate{Severity: "high"}}}
	r := Evaluate(i)
	if r.Exit != 0 || r.Verdict != "accepted_with_notes" || len(r.Findings[0].Basis) != 0 || r.Findings[0].Severity != "high" {
		t.Fatal(r)
	}
	i.Findings[0].Criteria = []string{"AC-02"}
	r = Evaluate(i)
	if r.Exit != 10 || !slices.Contains(r.Findings[0].Basis, "AC-02") {
		t.Fatal(r)
	}
}
func TestT68_PolicyObligations(t *testing.T) {
	i := complete()
	rule := policy.Rule{ID: "export", Surfaces: []string{"csv", "json"}, Reason: "Оба экспорта доступны"}
	i.Plan.Obligations = obligations.Build(i.Plan.Criteria, "service", []policy.Rule{rule})
	if len(i.Plan.Obligations) != 3 {
		t.Fatal(i.Plan.Obligations)
	}
	i.Plan.Scenarios = []domain.Scenario{{ID: "only-csv"}}
	i.Observations = append(i.Observations, observed(i.Plan.Obligations[1].ID, "satisfied"))
	r := Evaluate(i)
	if r.Exit != 20 || len(r.Gaps) != 1 || r.Obligations[2].Surface != "json" || r.Obligations[2].Status != "not_verified" || r.Criteria[0].Status != "passed" {
		t.Fatal(r)
	}
	i.Observations = append(i.Observations, observed(i.Plan.Obligations[2].ID, "violated"))
	i.Plan.Sources[0].Authority = "unknown"
	if r = Evaluate(i); r.Exit != 10 || !slices.Contains(r.Findings[0].Basis, "export") {
		t.Fatal(r)
	}
}
func TestContractStatusesAndLabels(t *testing.T) {
	for _, state := range []string{"partial", "not_verified", "not_applicable", "needs_clarification"} {
		i := complete()
		switch state {
		case "partial":
			o := i.Plan.Obligations[0]
			o.ID = "extra"
			i.Plan.Obligations = append(i.Plan.Obligations, o)
		case "not_verified":
			i.Observations = nil
		case "not_applicable":
			i.Plan.Criteria[0].ExcludedUntil = new(i.Now.Add(time.Hour))
		case "needs_clarification":
			i.Plan.Criteria[0].Question = "Уточните эффект"
		}
		i.Plan.Evaluation, i.Plan.Simulation = true, true
		r := Evaluate(i)
		raw, err := report.JSON(r)
		var back domain.Report
		if err != nil || json.Unmarshal(raw, &back) != nil || !back.Evaluation || !back.Simulation || back.Criteria[0].Status != state || r.Exit != 20 {
			t.Fatal(state, r)
		}
		md := report.Markdown(r)
		first, _, _ := strings.Cut(md, "\n")
		if !strings.Contains(first, "evaluation=true") || !strings.Contains(first, "simulation=true") || !strings.Contains(md, state) {
			t.Fatal(md)
		}
	}
}
func TestContractCI(t *testing.T) {
	r := Evaluate(complete())
	r.State = "finished"
	r.Execution = "real"
	if !AcceptCI(r, r.Snapshot) || AcceptCI(r, "another") {
		t.Fatal("snapshot")
	}
	r.Freshness = ""
	if AcceptCI(r, r.Snapshot) {
		t.Fatal("no freshness")
	}
	r.Freshness = "current"
	r.Simulation = true
	if AcceptCI(r, r.Snapshot) {
		t.Fatal("simulation")
	}
}

func TestT58_UntrustedCannotPass(t *testing.T) {
	i := complete()
	i.Plan.Sources[0].Authority = "candidate_unapproved"
	if r := Evaluate(i); r.Exit != 20 || r.Complete {
		t.Fatal(r)
	}
	i.Findings = []domain.Finding{{Status: "confirmed", Origin: "introduced", Candidate: domain.Candidate{Severity: "high"}}}
	if r := Evaluate(i); r.Exit != 10 {
		t.Fatal(r)
	}
}

func TestT64_HostLabels(t *testing.T) {
	for _, evaluation := range []bool{false, true} {
		r := Evaluate(complete())
		r.Simulation, r.Evaluation = !evaluation, evaluation
		r.State, r.Execution = "finished", "real"
		first := `{"simulation":true`
		if evaluation {
			first = `{"evaluation":true`
		}
		raw, err := json.Marshal(report.Host(r))
		if err != nil || !strings.HasPrefix(string(raw), first) || r.Exit != 0 || AcceptCI(r, r.Snapshot) {
			t.Fatal(string(raw), err)
		}
		for _, key := range []string{"simulation", "evaluation", "execution", "review_type", "freshness"} {
			if !strings.Contains(string(raw), `"`+key+`":`) {
				t.Fatal(key)
			}
		}
	}
}
