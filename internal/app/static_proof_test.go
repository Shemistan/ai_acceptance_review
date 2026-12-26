package app

import (
	"encoding/json"
	gobuild "go/build"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/findings"
	"github.com/Shemistan/taskcheck/internal/providers"
	"github.com/Shemistan/taskcheck/internal/store"
	"github.com/Shemistan/taskcheck/internal/verdict"
)

func TestT61_StaticProof(t *testing.T) {
	claim := domain.Candidate{Severity: "high", Condition: "viewer CSV", Cause: "unmasked phone",
		Expected: "masked", Actual: "csv.Write(dto.Phone)", Location: domain.Location{Subject: "main", Side: "head", Path: "csv.go", Line: 2}}
	f := findings.New(claim, "review")
	in := verdict.Input{Plan: domain.Plan{ReviewType: "code_review", Snapshot: "S"}, Freshness: "current",
		BlockSeverities: []string{"high"}, Findings: []domain.Finding{f}}
	if got := verdict.Evaluate(in); got.Exit != 20 || got.Findings[0].Status != "unresolved" {
		t.Fatal(got)
	}
	c, err := config.Parse(fixture(t, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(map[string][]domain.Adjudication{"skeptic": {{
		Job: "skeptic-" + f.ID, Finding: f.ID, Decision: "refuted", Support: []string{}, Counter: []string{"L1"},
		Reason: "The DTO contains only the mask.",
	}}})
	if err != nil {
		t.Fatal(err)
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
	if _, _, err := db.Reserve(t.Context(), store.Action{ID: "R", Request: "K", Budget: "B", Limit: 2}); err != nil {
		t.Fatal(err)
	}
	engine := Engine{Config: c, Ledger: db, Run: "R", Budget: "B", Provider: fake}
	jobs := []domain.Job{{ID: "review", Profile: "solo"}}
	packets := map[string]ReviewPacket{"review": {Files: map[string]string{"csv.go": "dto := DTO{Phone: \"***\"}\n" + claim.Actual}}}
	var limits []string
	if err := engine.adjudicate(t.Context(), in.Plan, in.Findings, packets, &jobs, &limits); err != nil {
		t.Fatal(err)
	}
	if got := verdict.Evaluate(in); got.Exit != 21 || got.Findings[0].Status != "refuted" {
		t.Fatal(got)
	}
}

// Test the verdict boundary with an independently checked static observation.
// Only the test supplies this rule and the fixed build context.
func TestT61_ActiveImport(t *testing.T) {
	dir := t.TempDir()
	const file = "export_linux.go"
	src := []byte("package export\nimport _ \"example.invalid/banned\"\n")
	if err := os.WriteFile(filepath.Join(dir, file), src, 0600); err != nil {
		t.Fatal(err)
	}
	tree, err := parser.ParseFile(token.NewFileSet(), file, src, parser.ImportsOnly)
	if err != nil || len(tree.Imports) != 1 || tree.Imports[0].Path.Value != `"example.invalid/banned"` {
		t.Fatal(tree, err)
	}
	for _, platform := range []string{"darwin", "linux"} {
		target := gobuild.Context{GOOS: platform, GOARCH: "arm64"}
		active, err := target.MatchFile(dir, file)
		if err != nil {
			t.Fatal(err)
		}
		o := domain.Obligation{ID: "O", Policy: "no-direct-import-v1", Subject: "main", Required: true, Evidence: []string{"static"}}
		in := verdict.Input{Plan: domain.Plan{Snapshot: "S", ReviewType: "acceptance", Obligations: []domain.Obligation{o}},
			Freshness: "current", Evidence: []string{"E1"}, Observations: []domain.Observation{{
				Obligation: o.ID, Subject: o.Subject, Snapshot: "S", Sample: "candidate", Kind: "static",
				Evidence: []string{"E1"}, Result: "violated", Verified: active,
			}}}
		got := verdict.Evaluate(in)
		if platform == "darwin" && got.Exit != 20 || platform == "linux" && (got.Exit != 10 || len(got.Findings) != 1 || !slices.Contains(got.Findings[0].Basis, o.Policy)) {
			t.Fatal(platform, got)
		}
	}
}
