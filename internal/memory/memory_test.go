package memory

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/feedback"
	"github.com/Shemistan/taskcheck/internal/stats"
	"github.com/Shemistan/taskcheck/internal/store"
)

func frozen() time.Time { return time.Date(2026, 12, 23, 1, 0, 0, 0, time.UTC) }
func openTest(t *testing.T) *DB {
	t.Helper()
	db, err := Open(t.Context(), filepath.Join(t.TempDir(), "state"), frozen)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}
func TestT29_ProjectMemory(t *testing.T) {
	ctx := t.Context()
	db := openTest(t)
	a, b := domain.Digest("/a/repo"), domain.Digest("/b/repo")
	e := Entry{ID: "F", Kind: "false-positive", Text: "Уже проверено", Source: "R", Review: frozen().Add(time.Hour), Scope: "v1", Evidence: "digest-1"}
	if err := db.Propose(ctx, a, e); err != nil {
		t.Fatal(err)
	}
	plan := func(project, scope, evidence string, blind bool, want int) {
		t.Helper()
		entries, err := db.ForPlan(ctx, project, scope, evidence, blind)
		if err != nil || len(entries) != want {
			t.Fatal(entries, err)
		}
	}
	plan(a, "v1", "digest-1", false, 0)
	if err := db.Approve(ctx, a, e.ID, "owner"); err != nil {
		t.Fatal(err)
	}
	plan(b, "v1", "digest-1", false, 0)
	plan(a, "v1", "digest-1", false, 1)
	plan(a, "v1", "digest-1", true, 0)
	plan(a, "v1", "digest-2", false, 0)
	plan(a, "v2", "digest-1", false, 0)
	if err := db.Forget(ctx, a, e.ID); err != nil {
		t.Fatal(err)
	}
	plan(a, "v1", "digest-1", false, 0)
	e.Kind = "recurring"
	for range 2 {
		if err := db.Propose(ctx, a, e); err != nil {
			t.Fatal(err)
		}
	}
	if rows, err := db.List(ctx, a); err != nil || len(rows) > 0 {
		t.Fatal(rows, err)
	}
	e.Source = "R2"
	if err := db.Propose(ctx, a, e); err != nil {
		t.Fatal(err)
	}
	if rows, err := db.List(ctx, a); err != nil || len(rows) != 1 || rows[0].Approved {
		t.Fatal(rows, err)
	}
	e.ID, e.Kind = "domain", "domain"
	if err := db.Propose(ctx, a, e); err != nil {
		t.Fatal(err)
	}
	if err := db.Approve(ctx, a, e.ID, "owner"); err != nil {
		t.Fatal(err)
	}
	plan(a, "v1", "", true, 1)
	e.ID, e.Text = "secret", "token=abcdefgh"
	if err := db.Propose(ctx, a, e); err == nil {
		t.Fatal("stored secret")
	}
	db.now = func() time.Time { return frozen().Add(time.Hour) }
	plan(a, "v1", "", true, 0)
}

func TestT29_Purge(t *testing.T) {
	ctx := t.Context()
	db := openTest(t)
	base, err := store.Open(db.root, frozen)
	if err != nil {
		t.Fatal(err)
	}
	defer base.Close()
	p := domain.Digest("/a/repo")
	for _, id := range []string{"active", "old", "new", "expired"} {
		_, _, err = base.Reserve(ctx, store.Action{ID: id, Request: "key-" + id, Plan: "plan-" + id, Budget: "budget-" + id, Meta: store.Metadata{Project: "/a/repo"}})
		if err != nil {
			t.Fatal(err)
		}
		if id == "active" {
			continue
		}
		end := frozen()
		if id == "expired" {
			end = end.AddDate(0, 0, -14)
		}
		data, _ := json.Marshal(domain.Run{RunID: id, State: "finished", Finished: end})
		if err = base.SetState(ctx, id, "finished", data); err != nil {
			t.Fatal(err)
		}
		if err = base.Artifacts(id, map[string][]byte{"report.json": data}); err != nil {
			t.Fatal(err)
		}
	}
	if err = db.Record(ctx, p, "old", []stats.Sample{{Project: p, Job: "job"}}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Preview(ctx, "active"); !errors.Is(err, store.ErrConflict) {
		t.Fatal(err)
	}
	if _, err = db.Preview(ctx, ".."); !errors.Is(err, store.ErrMissing) {
		t.Fatal(err)
	}
	first, err := db.Preview(ctx, "old")
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Record(ctx, p, "new", nil, []string{"old"}); err != nil {
		t.Fatal(err)
	}
	if err = db.Purge(ctx, first); !errors.Is(err, store.ErrConflict) {
		t.Fatal("stale preview", err)
	}
	view, err := db.Preview(ctx, "old")
	if err != nil || !slices.Equal(view.Dependents, []string{"new"}) {
		t.Fatal(view, err)
	}
	if err = db.Purge(ctx, view); err != nil {
		t.Fatal(err)
	}
	if _, err = base.Load(ctx, "", "key-old"); !errors.Is(err, store.ErrMissing) {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(db.root, "runs", "old")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if lost, err := db.Lost(ctx, "new"); err != nil || !lost {
		t.Fatal(lost, err)
	}
	if err = db.Record(ctx, p, "new", nil, []string{"old"}); !errors.Is(err, store.ErrConflict) {
		t.Fatal(err)
	}
	if err = db.Expire(ctx, p, 0); err != nil {
		t.Fatal(err)
	}
	if _, err = base.Load(ctx, "expired", ""); !errors.Is(err, store.ErrMissing) {
		t.Fatal(err)
	}
	if _, err = base.Load(ctx, "active", ""); err != nil {
		t.Fatal(err)
	}
	if rows, err := db.Samples(ctx, p); err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	view, err = db.Preview(ctx, "new")
	if err != nil {
		t.Fatal(err)
	}
	view.Stats = true
	if err = db.Purge(ctx, view); err != nil {
		t.Fatal(err)
	}
	if rows, err := db.Samples(ctx, p); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
}

func TestT28_FeedbackScope(t *testing.T) {
	db := openTest(t)
	ctx := t.Context()
	base, err := store.Open(db.root, frozen)
	if err != nil {
		t.Fatal(err)
	}
	defer base.Close()
	r := domain.Report{Plan: domain.Plan{ID: "p", Revision: 2, Criteria: []domain.Criterion{{ID: "c"}}}, Run: domain.Run{RunID: "r", State: "finished"},
		Jobs:     []domain.Job{{ID: "one", Profile: "a", Role: "qa", Status: "succeeded", Purpose: "review", Criteria: []string{"c"}}, {ID: "two", Profile: "b", Role: "api", Status: "succeeded", Purpose: "review", Criteria: []string{"other"}}},
		Findings: []domain.Finding{{ID: "f", Fingerprint: "stable", Status: "confirmed", Reviewers: []string{"one"}}}}
	if _, _, err = base.Reserve(ctx, store.Action{ID: "r", Plan: "p", Budget: "b", Request: "req"}); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(r)
	if err = base.SetState(ctx, "r", "finished", raw); err != nil {
		t.Fatal(err)
	}
	if err = db.Record(ctx, "project", "r", stats.Samples("project", "template", r), nil); err != nil {
		t.Fatal(err)
	}
	if err = Annotate(ctx, base, r, feedback.Input{Finding: "f", Decision: "false-positive", Reason: "Предусловие исключено"}, "", "owner", frozen, func() string { return "first" }); err != nil {
		t.Fatal(err)
	}
	if err = Annotate(ctx, base, r, feedback.Input{Decision: "missed", Reason: "Пропущен случай пустой записи"}, "c", "owner", frozen, func() string { return "second" }); err != nil {
		t.Fatal(err)
	}
	samples, err := db.Samples(ctx, "project")
	if err != nil || len(samples) != 2 || len(samples[0].Missed) != 1 || len(samples[1].Missed) != 0 || samples[0].Decisions["stable"] != "false-positive" {
		t.Fatal(err, samples)
	}
	saved, err := base.Load(ctx, "r", "")
	if err != nil || !slices.Equal(raw, []byte(saved.Result)) {
		t.Fatal("original changed", err)
	}
}
