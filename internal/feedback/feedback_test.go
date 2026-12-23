package feedback_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/feedback"
	"github.com/Shemistan/taskcheck/internal/report"
	"github.com/Shemistan/taskcheck/internal/store"
)

func now() time.Time { return time.Date(2026, 12, 23, 10, 0, 0, 0, time.FixedZone("local", 7*3600)) }

func TestT88_Feedback(t *testing.T) {
	for _, target := range []string{"finding", "assertion"} {
		t.Run(target, func(t *testing.T) {
			ctx := t.Context()
			root := filepath.Join(t.TempDir(), "state")
			db, err := store.Open(root, now)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			r := domain.Report{
				Plan: domain.Plan{Version: 1, ID: "P-5", Revision: 5, Obligations: []domain.Obligation{{ID: "O-1", Assertions: []string{"a"}, Status: "passed"}}},
				Run:  domain.Run{RunID: "R-1", State: "finished"}, Verdict: "accepted", Complete: true,
			}
			in := feedback.Input{Assertion: "a", Decision: "wrong-scenario", Reason: "Проверить поле примечания"}
			if target == "finding" {
				r.Findings = []domain.Finding{{ID: "F-003", Basis: []string{"AC-1"}, Status: "confirmed"}}
				r.Verdict, r.Exit = "changes_requested", 10
				in = feedback.Input{Finding: "F-003", Decision: "false-positive", Reason: "Ограничение схемы"}
			}
			_, _, err = db.Reserve(ctx, store.Action{ID: r.RunID, Plan: r.ID, Request: "q", Budget: "b"})
			if err != nil {
				t.Fatal(err)
			}
			raw, err := report.JSON(r)
			if err != nil {
				t.Fatal(err)
			}
			if err = db.Artifacts(r.RunID, map[string][]byte{"report.json": raw}); err != nil {
				t.Fatal(err)
			}
			if err = db.SetState(ctx, r.RunID, r.State, raw); err != nil {
				t.Fatal(err)
			}
			saved, _, err := report.SavedReview(ctx, root, r.RunID)
			if err != nil {
				t.Fatal(err)
			}
			second := in
			second.Decision = "confirmed"
			for i, item := range []feedback.Input{in, second} {
				if err = feedback.Save(ctx, db, saved, item, "uid:1", now, func() string { return fmt.Sprint(i) }); err != nil {
					t.Fatal(err)
				}
			}
			check, err := sql.Open("sqlite", filepath.Join(root, "state.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer check.Close()
			for i, want := range []feedback.Input{in, second} {
				var data []byte
				key := fmt.Sprintf("feedback:%d", i)
				if err = check.QueryRowContext(ctx, "SELECT result FROM stages WHERE run=? AND job=?", r.RunID, key).Scan(&data); err != nil {
					t.Fatal(err)
				}
				var rec feedback.Record
				if err = json.Unmarshal(data, &rec); err != nil || rec.Input != want || rec.ID != key || rec.Version != 1 ||
					rec.Run != r.RunID || rec.Plan != r.ID || rec.Revision != 5 || rec.Author != "uid:1" || rec.At != now().UTC() ||
					target == "assertion" && rec.Obligation != "O-1" {
					t.Fatal("invalid feedback", err, rec)
				}
			}
			st, err := db.Load(ctx, r.RunID, "")
			if err != nil || !bytes.Equal(raw, st.Result) {
				t.Fatal("report or verdict changed", err)
			}
			data, err := os.ReadFile(filepath.Join(root, "runs", r.RunID, "report.json"))
			if err != nil || !bytes.Equal(raw, data) {
				t.Fatal("report artifact changed", err)
			}
		})
	}
}

type recorder struct{ records []feedback.Record }

func (w *recorder) Stage(_ context.Context, _, _ string, value any) error {
	w.records = append(w.records, value.(feedback.Record))
	return nil
}

func TestT88_FeedbackValidation(t *testing.T) {
	r := domain.Report{
		Plan:     domain.Plan{ID: "P", Obligations: []domain.Obligation{{Assertions: []string{"x", "x"}}}},
		Run:      domain.Run{RunID: "R", State: "finished"},
		Findings: []domain.Finding{{ID: "f"}, {ID: "dup"}, {ID: "dup"}},
	}
	w := &recorder{}
	save := func(in feedback.Input) error {
		return feedback.Save(t.Context(), w, r, in, "uid:1", now, func() string { return "id" })
	}
	for _, tc := range []struct {
		in   feedback.Input
		want error
	}{
		{feedback.Input{Decision: "other", Reason: "x"}, feedback.ErrTarget},
		{feedback.Input{Finding: "f", Assertion: "a", Decision: "other", Reason: "x"}, feedback.ErrTarget},
		{feedback.Input{Finding: "missing", Decision: "other", Reason: "x"}, feedback.ErrTarget},
		{feedback.Input{Finding: "dup", Decision: "other", Reason: "x"}, feedback.ErrTarget},
		{feedback.Input{Assertion: "x", Decision: "other", Reason: "x"}, feedback.ErrTarget},
		{feedback.Input{Assertion: "missing", Decision: "other", Reason: "x"}, feedback.ErrTarget},
		{feedback.Input{Finding: "f", Decision: "missed", Reason: "x"}, feedback.ErrDecision},
		{feedback.Input{Finding: "f", Decision: "other", Reason: "   "}, feedback.ErrReason},
		{feedback.Input{Finding: "f", Decision: "other", Reason: "token=SecretValue"}, feedback.ErrReason},
	} {
		if err := save(tc.in); !errors.Is(err, tc.want) {
			t.Errorf("expected %v, got %v", tc.want, err)
		}
	}
	if len(w.records) != 0 {
		t.Fatal("invalid feedback written")
	}
	for _, decision := range []string{"false-positive", "confirmed", "wrong-scenario", "wrong-severity", "other"} {
		if err := save(feedback.Input{Finding: "f", Decision: decision, Reason: "номер +12025550199"}); err != nil {
			t.Fatal(err)
		}
		if w.records[len(w.records)-1].Reason != "номер [скрыто]" {
			t.Fatal("personal data in feedback")
		}
	}
}
