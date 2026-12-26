package app

import (
	"bytes"
	"os"
	"testing"
	"time"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/findings"
	"github.com/Shemistan/taskcheck/internal/providers"
	"github.com/Shemistan/taskcheck/internal/store"
)

func TestT14_Adjudication(t *testing.T) {
	for _, test := range []string{"refuted", "unresolved", "foreign evidence"} {
		t.Run(test, func(t *testing.T) {
			c, err := config.Parse(fixture(t, "config.yaml"))
			if err != nil {
				t.Fatal(err)
			}
			p := c.Profiles["solo"]
			p.Family = "first"
			c.Profiles["solo"] = p
			p.Family = "second"
			c.Profiles["alternative"] = p
			c.Privacy.AllowedProfiles = append(c.Privacy.AllowedProfiles, "alternative")
			c.Orchestration.Reviewers = c.Privacy.AllowedProfiles
			raw, err := os.ReadFile("../../testdata/providers/refuted.json")
			if err != nil {
				t.Fatal(err)
			}
			body := "package main\n\n\n\nfunc export() string { return \"\" }\n"
			if test == "unresolved" {
				raw = fixture(t, "answers.json")
				body = string(fixture(t, "base/csv.go"))
			}
			if test == "foreign evidence" {
				raw = bytes.ReplaceAll(raw, []byte("L5"), []byte("L500"))
			}
			fake, err := providers.NewFake(raw)
			if err != nil {
				t.Fatal(err)
			}
			db, err := store.Open(t.TempDir()+"/db", time.Now)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, _, err = db.Reserve(t.Context(), store.Action{ID: "R", Request: "K", Budget: "B", Limit: 10}); err != nil {
				t.Fatal(err)
			}
			e := Engine{Config: c, Ledger: db, Run: "R", Budget: "B", Provider: fake}
			claim := domain.Candidate{Cause: "export returns phone", Condition: "viewer CSV", Severity: "high", Expected: "hidden", Actual: "phone", Location: domain.Location{Subject: "main", Side: "head", Path: "csv.go", Line: 5, Symbol: "export"}}
			fs := findings.Merge([]domain.Finding{findings.New(claim, "review-a"), findings.New(claim, "review-b")})
			jobs := []domain.Job{{ID: "review-a", Profile: "solo"}, {ID: "review-b", Profile: "solo"}}
			packets := map[string]ReviewPacket{"review-a": {Files: map[string]string{"csv.go": body}}}
			var limits []string
			if err = e.adjudicate(t.Context(), domain.Plan{Snapshot: "S"}, fs, packets, &jobs, &limits); err != nil {
				t.Fatal(err)
			}
			calls := fake.Invocations()
			if len(fs) != 1 || len(calls) == 0 || calls[0].Role != "skeptic" || calls[0].Profile != "alternative" || bytes.Contains(calls[0].Data, []byte("review-a")) || bytes.Contains(calls[0].Data, []byte("solo")) {
				t.Fatal(fs, calls)
			}
			switch test {
			case "refuted":
				if fs[0].Status != "refuted" || len(calls) != 1 || len(fs[0].Adjudications) != 1 {
					t.Fatal(fs)
				}
			case "unresolved":
				if fs[0].Status != "unresolved" || len(calls) != 2 || calls[1].Role != "arbiter" || calls[1].Profile != "solo" || !bytes.Contains(calls[1].Data, []byte("objection")) || len(fs[0].Adjudications) != 2 {
					t.Fatal(fs, calls)
				}
			default:
				if fs[0].Status != "unresolved" || jobs[2].Status != "failed" {
					t.Fatal(fs, jobs)
				}
			}
		})
	}
}
