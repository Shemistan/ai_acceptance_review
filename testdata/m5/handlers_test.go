package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Shemistan/taskcheck/internal/app"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/evidence"
	"github.com/Shemistan/taskcheck/internal/memory"
	"github.com/Shemistan/taskcheck/internal/recheck"
	"github.com/Shemistan/taskcheck/internal/report"
	"github.com/Shemistan/taskcheck/internal/snapshot"
	"github.com/Shemistan/taskcheck/internal/stats"
	"github.com/Shemistan/taskcheck/internal/store"
)

func TestT88_M5Handlers(t *testing.T) {
	ctx := t.Context()
	temp := t.TempDir()
	repo := filepath.Join(temp, "repo")
	if err := os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(repo)
	t.Setenv("XDG_STATE_HOME", temp)
	root, err := store.Dir()
	if err != nil {
		t.Fatal(err)
	}
	now := func() time.Time { return time.Unix(1000, 0).UTC() }
	db, err := store.Open(root, now)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	r := domain.Report{Plan: domain.Plan{Version: 1, ID: "P", Obligations: []domain.Obligation{{ID: "o", Assertions: []string{"a"}, Status: "passed"}}}, Run: domain.Run{RunID: "R", State: "finished"}, Verdict: "accepted"}
	if _, _, err = db.Reserve(ctx, store.Action{ID: "R", Plan: "P", Budget: "B", Request: "key", Meta: store.Metadata{Project: repo}}); err != nil {
		t.Fatal(err)
	}
	raw, err := report.JSON(r)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.SetState(ctx, "R", "finished", raw); err != nil {
		t.Fatal(err)
	}
	current, err := canonical(".")
	if err != nil {
		t.Fatal(err)
	}
	project := domain.Digest(current)
	m, err := memory.Open(ctx, root, now)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err = m.Propose(ctx, project, memory.Entry{ID: "entry", Kind: "decision", Scope: "v1", Source: "R", Text: "Review CSV", Review: now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err = m.Record(ctx, project, "R", []stats.Sample{{Project: project, Run: "R", Role: "qa", Job: "j"}}, nil); err != nil {
		t.Fatal(err)
	}
	proc := new(spy)
	call := func(want int, args ...string) string {
		t.Helper()
		o, e := parse(args)
		if e != nil {
			t.Fatal(e)
		}
		o.now, o.newID = now, func() string { return "id" }
		var out bytes.Buffer
		code, err := m5Command(ctx, o, strings.NewReader(""), &out, proc)
		if code != want || code == 0 && err != nil {
			t.Fatal(args, code, err)
		}
		if o.get("format") == "json" && !json.Valid(out.Bytes()) {
			t.Fatal(out.String())
		}
		return out.String()
	}
	call(0, "memory", "approve", "entry")
	if !strings.Contains(call(0, "memory", "list", "--format", "json"), `"approved":true`) {
		t.Fatal("approval")
	}
	call(0, "memory", "forget", "entry")
	if !strings.Contains(call(0, "stats", "--by", "role,profile", "--format", "json"), `"cost_usd":null`) {
		t.Fatal("cost")
	}
	call(0, "feedback", "R", "--assertion", "a", "--decision", "wrong-expectation", "--reason", "Check headers")
	path := filepath.Join(temp, "report.html")
	call(0, "report", "R", "--format", "html", "--out", path)
	call(4, "report", "R", "--format", "html", "--out", path)
	if body, err := os.ReadFile(path); err != nil || !bytes.Contains(body, []byte("wrong-expectation")) {
		t.Fatal(err)
	}
	if !strings.Contains(call(0, "purge", "--run", "R", "--non-interactive", "--format", "json"), `"removed":false`) {
		t.Fatal("preview")
	}
	if st, err := db.Load(ctx, "R", ""); err != nil || !bytes.Equal(raw, st.Result) {
		t.Fatal("report changed", err)
	}
	if *proc != (spy{}) {
		t.Fatal(proc)
	}
}

// Exercise the integration hook with the existing replay engine, saved v1
// plan and content-addressed artifacts, without patching the dispatcher.
func TestT26_M5Review(t *testing.T) {
	d := setupReview(t, "contacts", "", false)
	parent := d.review(t, "b", 0)
	ctx := context.WithValue(t.Context(), selectiveKey{}, true)
	s, err := openSession(options{now: demoTime, parent: parent.RunID, execution: d.exec}, nil, nil, d.proc)
	if err != nil {
		t.Fatal(err)
	}
	defer s.db.Close()
	saved, _, err := s.loadPlan(ctx, parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := snapshot.Capture(ctx, d.proc, saved.Binding.Git)
	if err != nil {
		t.Fatal(err)
	}
	const run = "R-next"
	engine := app.Engine{Run: run, Ledger: s.db, Provider: d.model, Config: saved.Config, PlanID: "P-next", Budget: "B-next", Now: demoTime, Checks: &s.execution, Catalogs: catalogs(ctx, saved.Binding, saved.Config), Freshness: func() string { return "current" }}
	graph := m5Graph(engine, saved, snap)
	if err = s.db.Stage(ctx, parent.RunID, "m5:graph", graph); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.db.Reserve(ctx, store.Action{ID: run, Request: "Q-next", Budget: engine.Budget, Plan: engine.PlanID, Limit: 12, Meta: store.Metadata{Project: saved.Binding.Git.Repo}}); err != nil {
		t.Fatal(err)
	}
	dir, err := s.db.EvidenceDir(run)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	engine.Checks.Store = evidence.Files{Root: dir, Prefix: "E-"}
	engine.Checks.Parent = &parent
	saved.Plan.ID, saved.Plan.Budget = engine.PlanID, engine.Budget
	result, err := s.m5Review(ctx, engine, saved, snap)
	if err != nil {
		t.Fatal(err)
	}
	root, _ := store.Dir()
	m, err := memory.Open(ctx, root, demoTime)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	var selection recheck.Selection
	if err = m.Stage(ctx, run, "m5:selection", &selection); err != nil {
		t.Fatal(err)
	}
	if result.Exit != 0 || len(selection.Reuse) == 0 || result.Usage.Checks >= parent.Usage.Checks {
		t.Fatal(selection, result.Exit, result.Gaps, graph.Unknown, saved.Plan.Discovery.Gaps)
	}
	result.ParentRun = &parent.RunID
	if err = report.CheckReuse(ctx, root, &result); err != nil || result.Exit != 0 {
		t.Fatal(err, result.Gaps)
	}
	p, err := m.Preview(ctx, parent.RunID)
	if err != nil || len(p.Dependents) != 1 {
		t.Fatal(err, p)
	}
	if err = m.Purge(ctx, p); err != nil {
		t.Fatal(err)
	}
	if err = report.CheckReuse(ctx, root, &result); err != nil || result.Exit != 20 || result.Original != 0 {
		t.Fatal(err, result.Exit)
	}
}
