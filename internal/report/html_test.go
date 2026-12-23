package report_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/evidence"
	"github.com/Shemistan/taskcheck/internal/feedback"
	"github.com/Shemistan/taskcheck/internal/memory"
	"github.com/Shemistan/taskcheck/internal/report"
	"github.com/Shemistan/taskcheck/internal/store"
)

func TestT88_HTMLFeedback(t *testing.T) {
	now := func() time.Time { return time.Unix(42, 0).UTC() }
	ctx := t.Context()
	root := filepath.Join(t.TempDir(), "state")
	db, err := store.Open(root, now)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const script = `{"actions":[{"step_id":"read","operation_id":"export","args":{"data":"PRIVATE-ARG"}}],"assertions":[{"assertion_id":"masked","obligation_id":"o","actual":{"ref":"read.rows"}}]}`
	const attack = `<img src="https://invalid.test/" onerror="javascript:alert(1)">`
	save := func(id, status string, parent *string) domain.Report {
		t.Helper()
		r := domain.Report{
			Plan: domain.Plan{Version: 1, ID: "plan-" + id, Revision: 2, Snapshot: "snapshot-" + id,
				Criteria:    []domain.Criterion{{ID: "c", Then: "Скрыть телефон", Source: domain.Quote{Text: "PRIVATE-TICKET"}}},
				Scenarios:   []domain.Scenario{{ID: "s", Script: json.RawMessage(script)}},
				Obligations: []domain.Obligation{{ID: "o", Criterion: "c", Assertions: []string{"masked"}, Status: status, Effect: attack}}},
			Run: domain.Run{RunID: id, State: "finished", ParentRun: parent}, Verdict: "accepted", Complete: true,
			Evidence: []string{"E-1"}, Limitations: []string{"PRIVATE-LOG"},
			Observations: []domain.Observation{{Scenario: "s", Snapshot: "snapshot-" + id, Sample: "candidate", Assertion: "masked", Obligation: "o", Verified: true, Result: "satisfied", Expected: "token=PRIVATE-SECRET", Actual: json.RawMessage(`{"unknown":"PRIVATE-CONTROL","phone_found":false,"diff_pixels":7}`), Evidence: []string{"E-1", attack}}},
		}
		_, _, err := db.Reserve(ctx, store.Action{ID: id, Plan: r.ID, Request: id, Budget: id, Meta: store.Metadata{Project: "/test"}})
		if err != nil {
			t.Fatal(err)
		}
		raw, err := report.JSON(r)
		if err != nil {
			t.Fatal(err)
		}
		if err = db.Artifacts(id, map[string][]byte{"report.json": raw}); err != nil {
			t.Fatal(err)
		}
		if err = db.SetState(ctx, id, "finished", raw); err != nil {
			t.Fatal(err)
		}
		return r
	}
	old := save("old", "failed", nil)
	r := save("new", "passed", &old.RunID)
	before, err := db.Load(ctx, old.RunID, "")
	if err != nil {
		t.Fatal(err)
	}
	in := feedback.Input{Assertion: "masked", Decision: "wrong-scenario", Reason: "Проверить поле примечаний"}
	if err = memory.Annotate(ctx, db, r, in, "", "uid:1", now, func() string { return "1" }); err != nil {
		t.Fatal(err)
	}
	m, err := memory.Open(ctx, root, now)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	var note memory.Annotation
	if err = m.Stage(ctx, r.RunID, "feedback:1", &note); err != nil || note.Assertion != "masked" || note.Step != "read" || note.Finding != "" || note.Plan != r.ID || !note.Proposal || note.Author != "uid:1" {
		t.Fatal(note, err)
	}
	html, _, err := report.SavedHTML(ctx, root, r.RunID)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"snapshot-old", "snapshot-new", "изменено", "Скрыть телефон", "failed", "passed", "read · export", "wrong-scenario", "assertion_id=masked", "phone_found=false", "diff_pixels=7", "E-1", "default-src 'none'", "connect-src 'none'", "script-src 'none'", "form-action 'none'"} {
		if !strings.Contains(string(html), want) {
			t.Errorf("missing %q", want)
		}
	}
	for _, bad := range []string{"PRIVATE", "token=", "http://", "https://", "javascript:", "<img", "<script", "onerror", "<form", "href=", "src=", "Проверить поле"} {
		if strings.Contains(string(html), bad) {
			t.Errorf("unsafe %q", bad)
		}
	}
	again, _, err := report.SavedHTML(ctx, root, r.RunID)
	if err != nil || !bytes.Equal(html, again) {
		t.Fatal("non-reproducible HTML", err)
	}
	after, err := db.Load(ctx, old.RunID, "")
	if err != nil || !bytes.Equal(before.Result, after.Result) {
		t.Fatal("changed old report", err)
	}
	file, err := os.ReadFile(filepath.Join(root, "runs", old.RunID, "report.json"))
	if err != nil || !bytes.Equal(file, before.Result) {
		t.Fatal("changed original artifact", err)
	}
}

func TestT88_ReleasedVisual(t *testing.T) {
	ctx := t.Context()
	now := func() time.Time { return time.Unix(42, 0).UTC() }
	root := filepath.Join(t.TempDir(), "state")
	db, err := store.Open(root, now)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	dir, err := db.EvidenceDir("R")
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	var pngData bytes.Buffer
	if err = png.Encode(&pngData, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	hash := "sha256:" + strings.Repeat("a", 64)
	record := evidence.Record{Scope: evidence.Scope{Binding: evidence.Binding{RunID: "R", SnapshotID: "snap", Subject: "main", Service: "web", Sample: "candidate", Revision: "v1", Revisions: map[string]string{"main": "v1"}, Units: map[string]evidence.Unit{"web": {Revision: "v1", Digest: hash}}}, Assertion: "a", Scenario: "s", Obligation: "o"}, Kind: "visual", Actual: evidence.Facts{Reference: hash, DiffPixels: new(4)}, ObservedAt: now()}
	record.Environment.Isolation = "oci"
	rawFrame := append(bytes.Clone(pngData.Bytes()), []byte("PRIVATE-TRAILER")...)
	e, err := evidence.Save(ctx, evidence.Files{Root: dir, Prefix: "E-"}, record, &evidence.Images{Frame: rawFrame, Diff: pngData.Bytes()})
	if err != nil {
		t.Fatal(err)
	}
	v := evidence.Observation{Record: record, Verified: true, Evidence: []string{e.ID}}
	r := domain.Report{Plan: domain.Plan{ID: "p", Snapshot: "snap", Version: 1, Obligations: []domain.Obligation{{ID: "o", Assertions: []string{"a"}}}}, Run: domain.Run{RunID: "R", State: "finished"}, Observations: []domain.Observation{v.Domain()}, Evidence: []string{e.ID}}
	if _, _, err = db.Reserve(ctx, store.Action{ID: "R", Request: "key", Budget: "b", Plan: "p"}); err != nil {
		t.Fatal(err)
	}
	body, err := report.JSON(r)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.SetState(ctx, "R", "finished", body); err != nil {
		t.Fatal(err)
	}
	html, _, err := report.SavedHTML(ctx, root, "R")
	if err != nil || bytes.Count(html, []byte("data:image/png;base64,")) != 2 || !bytes.Contains(html, []byte(hash)) || bytes.Contains(html, []byte(base64.StdEncoding.EncodeToString(rawFrame))) {
		t.Fatal(err, string(html))
	}
	if err = dir.Remove(e.ID + ".json"); err != nil {
		t.Fatal(err)
	}
	html, _, err = report.SavedHTML(ctx, root, "R")
	if err != nil || bytes.Contains(html, []byte("data:image")) {
		t.Fatal("unavailable picture", err)
	}
}
