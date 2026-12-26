package recheck_test

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Shemistan/taskcheck/internal/discovery"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/evidence"
	"github.com/Shemistan/taskcheck/internal/recheck"
	"github.com/Shemistan/taskcheck/internal/recheck/review"
	"github.com/Shemistan/taskcheck/internal/snapshot"
	"github.com/Shemistan/taskcheck/internal/source"
	"github.com/Shemistan/taskcheck/internal/verdict"
)

type artifacts map[string][]byte

func (m artifacts) Put(_ context.Context, name string, b []byte) error { m[name] = b; return nil }
func (m artifacts) Get(_ context.Context, name string) ([]byte, error) { return m[name], nil }
func clock() time.Time                                                 { return time.Unix(100, 0).UTC() }

func fixture(t *testing.T) (domain.Report, domain.Plan, snapshot.Snapshot, map[string]recheck.Dependencies, artifacts) {
	t.Helper()
	p := domain.Plan{Snapshot: "old", ReviewType: "acceptance", Sources: []source.Document{{ID: "ticket", Purpose: "target", Authority: "approved_revision", Digest: "original"}}, Discovery: discovery.Result{Snapshot: "old"}}
	snap := snapshot.Snapshot{ID: "old", Files: []snapshot.File{{Path: "auth.go", OID: "auth"}, {Path: "public.go", OID: "public"}}}
	deps := map[string]recheck.Dependencies{}
	files := artifacts{}
	r := domain.Report{Run: domain.Run{RunID: "parent", State: "finished"}}
	for _, id := range []string{"a", "b", "c"} {
		path := "auth.go"
		if id == "c" {
			path = "public.go"
		}
		deps[id] = recheck.Dependencies{Files: []string{path}, Obligations: []string{id}, Roles: []string{"qa"}, Build: "v1", Runner: "runner", Comparator: "eq", Principal: "reader", Flags: "off"}
		p.Criteria = append(p.Criteria, domain.Criterion{ID: id, Mandatory: true})
		p.Scenarios = append(p.Scenarios, domain.Scenario{ID: id, Criteria: []string{id}})
		p.Obligations = append(p.Obligations, domain.Obligation{ID: id, Criterion: id, Subject: "main", Required: true, Evidence: []string{"behavior"}, Assertions: []string{id}})
		record := evidence.Record{Scope: evidence.Scope{Binding: evidence.Binding{RunID: "parent", SnapshotID: "old", Subject: "main", Service: "app", Sample: "candidate", Revision: "v1", Revisions: map[string]string{"main": "v1"}, Units: map[string]evidence.Unit{"unit": {Revision: "v1", Digest: "sha256:" + strings.Repeat("a", 64)}}}, Scenario: id, Obligation: id, Assertion: id, Attempt: "1", PlanDigest: "eq", Check: "check"}, Kind: "behavior", ObservedAt: clock(), Confirmed: true, Result: "satisfied", Comparator: "eq", Version: 1, RecipeVersion: 1}
		record.Environment.Isolation = "oci"
		record.Environment.Execution = "real"
		record.Environment.ImageDigest = "sha256:" + strings.Repeat("b", 64)
		record.Environment.BuildLocation = "oci"
		record.Environment.Toolchain = "go"
		e, err := evidence.Save(t.Context(), files, record, nil)
		if err != nil {
			t.Fatal(err)
		}
		v := evidence.Observation{Record: record, Verified: true, Evidence: []string{e.ID}}
		r.Observations = append(r.Observations, v.Domain())
		r.Evidence = append(r.Evidence, e.ID)
	}
	r.Plan = p
	return r, p, snap, deps, files
}

func TestT26_ReuseIntegrity(t *testing.T) {
	r, p, snap, deps, files := fixture(t)
	build := func() recheck.Graph { return recheck.Build(p, snap, "settings", "linux", deps) }
	old := build()
	p.Snapshot, snap.ID, p.Discovery.Snapshot = "new", "new", "new"
	snap.Files[0].OID = "fixed"
	next := build()
	selectChecks := func(g recheck.Graph) recheck.Selection { return recheck.Select(t.Context(), r, old, g, files, false) }
	sel := selectChecks(next)
	if sel.Full || !slices.Equal(sel.Run, []string{"a", "b"}) || !slices.Equal(sel.Reuse, []string{"c"}) || len(sel.Links) != 1 {
		t.Fatal(sel)
	}
	if !recheck.VerifySelection(t.Context(), sel, r, old, next, files) {
		t.Fatal("valid selection rejected")
	}
	original := sel.Links[0]
	valid := func(a recheck.Applicability) bool {
		return a.Valid(t.Context(), r, old, next, r.Observations[2], files)
	}
	if !valid(original) {
		t.Fatal("original unavailable")
	}
	for _, mutate := range []func(*recheck.Applicability){
		func(a *recheck.Applicability) { a.Original.Run = "other" },
		func(a *recheck.Applicability) { a.Original.Snapshot = "other" },
		func(a *recheck.Applicability) { a.Original.Artifact = r.Evidence[0] },
		func(a *recheck.Applicability) { a.Original.Hash = strings.Repeat("0", 64) },
		func(a *recheck.Applicability) { a.Dependencies = "forged" },
	} {
		a := original
		mutate(&a)
		forged := sel
		forged.Links = []recheck.Applicability{a}
		if valid(a) || recheck.VerifySelection(t.Context(), forged, r, old, next, files) {
			t.Fatal(a)
		}
	}
	path := original.Original.Hash + ".json"
	clean := files[path]
	files[path] = append(slices.Clone(clean), ' ')
	if valid(original) || len(selectChecks(next).Reuse) != 0 {
		t.Fatal("mutated artifact")
	}
	delete(files, path)
	if valid(original) {
		t.Fatal("lost artifact")
	}
	files[path] = clean
	for _, key := range []string{"build", "flags", "regression", "unknown", "ticket", "unmapped"} {
		saved := maps.Clone(deps)
		d := deps["c"]
		switch key {
		case "build":
			d.Build = "v2"
		case "flags":
			d.Flags = "on"
		case "regression":
			d.Regression = true
		case "unknown":
			d.Runner = ""
		case "ticket":
			p.Sources = []source.Document{{Digest: "other"}}
		case "unmapped":
			snap.Files = append(snap.Files, snapshot.File{Path: "unknown", OID: "xyz"})
		}
		deps["c"] = d
		s := selectChecks(build())
		if len(s.Reuse) > 0 || (key == "unknown" || key == "ticket" || key == "unmapped") && !s.Full {
			t.Fatal(key, s)
		}
		deps = saved
		p.Sources = r.Sources
	}
}

func TestT26_SelectiveMatchesFull(t *testing.T) {
	r, p, snap, deps, files := fixture(t)
	old := recheck.Build(p, snap, "settings", "linux", deps)
	p.Snapshot, snap.ID, p.Discovery.Snapshot = "new", "new", "new"
	snap.Files[0].OID = "fixed"
	next := recheck.Build(p, snap, "settings", "linux", deps)
	for _, full := range []bool{true, false} {
		runReview := func(_ context.Context, work domain.Plan) (domain.Report, error) {
			var obs []domain.Observation
			var ids []string
			for _, s := range work.Scenarios {
				ids = append(ids, "new-"+s.ID)
				obs = append(obs, domain.Observation{Scenario: s.ID, Obligation: s.ID, Assertion: s.ID, Subject: "main", Sample: "candidate", Snapshot: "new", Verified: true, Result: "satisfied", Kind: "behavior", Evidence: []string{"new-" + s.ID}})
			}
			got := verdict.Evaluate(verdict.Input{Plan: work, Observations: obs, Evidence: ids, Freshness: "current"})
			got.Usage.Checks = len(obs)
			return got, nil
		}
		got, sel, err := review.Execute(t.Context(), p, []domain.Report{r}, old, next, files, full, nil, clock, runReview)
		if err != nil || got.Exit != 0 || got.Coverage.ByStatus["passed"] != 3 || got.Usage.Checks != len(sel.Run) || len(got.Observations) != len(sel.Run) || full != (len(sel.Run) == 3) || r.Observations[2].Snapshot != "old" {
			t.Fatal(err, sel, got.Exit, got.Gaps)
		}
	}
}

func TestT27_FindingLifecycle(t *testing.T) {
	old := domain.Report{Plan: domain.Plan{Snapshot: "old"}, Findings: []domain.Finding{{ID: "f", Candidate: domain.Candidate{Cause: "o"}, Status: "confirmed", Basis: []string{"c"}}}, Evidence: []string{"prior"}}
	v := domain.Observation{Scenario: "s", Obligation: "o", Assertion: "a", Sample: "candidate", Snapshot: "old", Result: "violated", Verified: true, Evidence: []string{"prior"}}
	old.Observations = []domain.Observation{v}
	absent := domain.Report{Plan: domain.Plan{Snapshot: "new"}}
	recheck.Compare([]domain.Report{old}, &absent)
	if absent.Exit != 20 || absent.Recheck["f"] != "not_rechecked" {
		t.Fatal(absent)
	}
	v.Sample, v.Evidence = "control", []string{"control"}
	fixed := domain.Report{Plan: domain.Plan{Snapshot: "new"}, Evidence: []string{"control", "fresh"}, Observations: []domain.Observation{v}}
	v.Sample, v.Snapshot, v.Result, v.Evidence = "candidate", "new", "satisfied", []string{"fresh"}
	fixed.Observations = append(fixed.Observations, v)
	recheck.Compare([]domain.Report{old, absent}, &fixed)
	if fixed.Recheck["f"] != "fixed" || fixed.Exit != 0 {
		t.Fatal(fixed)
	}
	again := old
	recheck.Compare([]domain.Report{old, fixed}, &again)
	if again.Recheck["f"] != "regressed" {
		t.Fatal(again)
	}
	recheck.Compare([]domain.Report{old}, &again)
	if again.Recheck["f"] != "still_open" {
		t.Fatal(again)
	}
	fixed.Observations[0].Assertion = "other"
	recheck.Compare([]domain.Report{old}, &fixed)
	if fixed.Exit != 20 {
		t.Fatal("unrelated control")
	}
}

func TestT40_NewRoute(t *testing.T) {
	index := func(id, extra string) discovery.Result {
		data := []byte("package main\nfunc main(){ http.HandleFunc(\"/export\", handler);" + extra + "}")
		return discovery.Index(snapshot.Snapshot{ID: id, Files: []snapshot.File{{Path: "go.mod", Data: []byte("module app")}, {Path: "main.go", Data: data}}})
	}
	old := domain.Report{Plan: domain.Plan{Discovery: index("v1", "")}}
	next := domain.Report{Plan: domain.Plan{Snapshot: "v2", Discovery: index("v2", `http.HandleFunc("/new.csv", handler)`), Obligations: []domain.Obligation{{ID: "mask", Policy: "privacy", Surface: "csv", Required: true, Status: "passed"}}}, Evidence: []string{"e"}, Observations: []domain.Observation{{Obligation: "mask", Scenario: "s", Assertion: "first", Sample: "candidate", Verified: true, Result: "satisfied", Snapshot: "v2", Evidence: []string{"e"}}}}
	if len(next.Discovery.Interfaces) != 2 {
		t.Fatal(next.Discovery)
	}
	op := next.Discovery.Interfaces[1]
	graph := recheck.Graph{Scenarios: map[string]recheck.Node{"s": {Dependencies: recheck.Dependencies{Obligations: []string{"mask"}, Routes: map[string][]string{op.ID: {"new"}}}}}}
	unchanged, _ := json.Marshal(old)
	missing := next
	recheck.CheckRoutes(old, &missing, graph)
	if missing.Exit != 20 || len(missing.Gaps) != 1 || !strings.Contains(missing.Gaps[0].Reason, "/new.csv") {
		t.Fatal(missing)
	}
	next.Observations[0].Assertion = "new"
	recheck.CheckRoutes(old, &next, graph)
	if next.Exit != 0 {
		t.Fatal(next.Gaps)
	}
	after, _ := json.Marshal(old)
	if !slices.Equal(unchanged, after) {
		t.Fatal("changed parent")
	}
}

func TestT26_TransitiveContract(t *testing.T) {
	index := discovery.Result{
		Units:   []discovery.Unit{{ID: "client", Root: "ui"}, {ID: "api", Root: "server"}, {ID: "auth", Root: "auth"}, {ID: "other", Root: "docs"}},
		Signals: []discovery.Signal{{Unit: "client", Target: "api", Kind: "request"}, {Unit: "api", Target: "auth", Kind: "import"}, {Unit: "auth", Target: "api", Kind: "import"}},
	}
	snap := snapshot.Snapshot{Files: []snapshot.File{{Path: "ui/view"}, {Path: "auth/check"}, {Path: "server/openapi.yaml"}, {Path: "flags"}, {Path: "docs/index"}}}
	if files := recheck.UnitFiles(snap, index, []string{"client"}); !slices.Equal(files, []string{"ui/view", "auth/check", "server/openapi.yaml", "flags"}) {
		t.Fatal(files)
	}
	if len(recheck.UnitFiles(snap, index, []string{"unknown"})) != len(snap.Files) {
		t.Fatal("unknown unit narrowed scope")
	}
}

func TestT26_ReplacedTicket(t *testing.T) {
	old := domain.Report{Plan: domain.Plan{Sources: []source.Document{{Purpose: "target", Digest: "old"}}},
		Findings: []domain.Finding{{ID: "f", Status: "confirmed", Candidate: domain.Candidate{Criteria: []string{"old-rule"}}, Basis: []string{"old-rule"}}}}
	next := domain.Report{Plan: domain.Plan{Sources: []source.Document{{Purpose: "target", Authority: "approved_revision", Digest: "new"}}, Criteria: []domain.Criterion{{ID: "new-rule"}}}}
	recheck.Compare([]domain.Report{old}, &next)
	if next.Recheck["f"] != "requirement_removed" {
		t.Fatal(next.Recheck)
	}
	next.Sources[0].Authority = "candidate_unapproved"
	recheck.Compare([]domain.Report{old}, &next)
	if next.Recheck["f"] != "not_rechecked" || next.Exit != 20 {
		t.Fatal(next.Recheck, next.Exit)
	}
}
