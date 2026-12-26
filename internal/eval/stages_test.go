package eval

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Shemistan/taskcheck/internal/app"
	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/providers"
	"github.com/Shemistan/taskcheck/internal/snapshot"
	"github.com/Shemistan/taskcheck/internal/source"
	"github.com/Shemistan/taskcheck/internal/store"
	"github.com/Shemistan/taskcheck/internal/verdict"
)

func TestT62_MandatoryStages(t *testing.T) {
	in := fixture(t)
	// Both plans contain every operation for this two-surface task.
	in.suite.Pairs = in.suite.Pairs[1:2]
	in.suite.Gaps = nil
	audits := 0
	r, err := in.run(t.Context(), Options{Now: fixed, wrap: func(p providers.Provider) providers.Provider {
		return spy{p, func(inv providers.Invocation) error {
			if inv.Purpose == "audit" {
				audits++
				return errors.New("audit unavailable")
			}
			return nil
		}}
	}})
	if err != nil {
		t.Fatal(err)
	}
	if audits != 2 {
		t.Fatal("unexpected auditor calls", audits)
	}
	for _, v := range r.Results {
		if v.Class != "fixed" {
			continue
		}
		if len(v.Observed) != 2 {
			t.Fatal("incomplete test setup", v)
		}
		switch v.Strategy {
		case "D":
			if v.Exit != 20 || v.Complete || !slices.Contains(v.Gaps, "audit.unavailable") {
				t.Fatal("missing audit silently ignored", v)
			}
		default:
			if v.Exit != 0 || !v.Complete || len(v.Gaps) > 0 || v.Stages["audit"] != nil {
				t.Fatal("unexpected audit gap", v)
			}
		}
	}
	a := assessment{strategy: strategies[1], plan: domain.Plan{Evaluation: false}}
	if a.prepare(t.Context(), nil) == nil {
		t.Fatal("mask enabled outside eval")
	}
}

func TestT62_WorkingAudit(t *testing.T) {
	// Exercise the actual free-text path without mounting an experimental
	// strategy. Keep all other inputs and observations successful.
	raw, err := os.ReadFile("../../testdata/acceptance/contacts/answers.json")
	if err != nil {
		t.Fatal(err)
	}
	var seq map[string][]json.RawMessage
	if err = json.Unmarshal(raw, &seq); err != nil {
		t.Fatal(err)
	}
	delete(seq, "requirements-auditor")
	delete(seq, "audit")
	raw, err = json.Marshal(seq)
	if err != nil {
		t.Fatal(err)
	}
	fake, err := providers.NewFake(raw)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(t.Context(), "../../testdata/acceptance/contacts/config.yaml", true)
	if err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile("../../testdata/acceptance/contacts/task.md")
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(t.TempDir()+"/ledger", fixed)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	_, _, err = db.Reserve(ctx, store.Action{ID: "R", Request: "K", Plan: "P", Budget: "B", Limit: 24})
	if err != nil {
		t.Fatal(err)
	}
	e := app.Engine{Config: cfg, Provider: fake, Ledger: db, Run: "R", PlanID: "P", Budget: "B", Now: fixed}
	req := app.Request{Config: cfg, Snapshot: &snapshot.Snapshot{ID: "head"}, Sources: []source.Document{{ID: "T1", Purpose: "target", Authority: "owner_input", Text: string(text), Digest: source.Hash(string(text))}}}
	saved, err := e.Build(ctx, req, app.Binding{})
	if err != nil {
		t.Fatal(err)
	}
	p := saved.Plan
	if p.Evaluation || len(p.Obligations) == 0 || !slices.ContainsFunc(p.Gaps, func(g domain.Gap) bool { return g.Code == "incomplete_audit" && g.Required }) {
		t.Fatal("missing working audit failure", p.Gaps)
	}
	input := verdict.Input{Plan: p, Freshness: "current", Evidence: []string{"E"}}
	// Isolate the failed job from other planning gaps to verify its effect.
	input.Plan.Gaps = nil
	input.Plan.Questions = nil
	for _, o := range p.Obligations {
		input.Observations = append(input.Observations, domain.Observation{Snapshot: p.Snapshot, Subject: o.Subject, Sample: "candidate", Obligation: o.ID, Result: "satisfied", Evidence: input.Evidence, Kind: o.Evidence[0], Verified: true})
	}
	if got := verdict.Evaluate(input); got.Exit != 0 {
		t.Fatal("bad control", got.Gaps)
	}
	for _, j := range saved.PlanningJobs {
		if j.Purpose == "audit" {
			input.Jobs = append(input.Jobs, j)
		}
	}
	if len(input.Jobs) != 1 || verdict.Evaluate(input).Exit != 20 {
		t.Fatal("working acceptance allowed without auditor", input.Jobs)
	}
}

func TestT62_ReviewRejectsMask(t *testing.T) {
	raw, err := os.ReadFile("../../testdata/config/solo.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = config.Parse(append(raw, []byte("\nevaluation: true\nstrategy: A\n")...)); err == nil {
		t.Fatal("mask allowed in configuration")
	}
	// The parser belongs to package main. Check the public CLI, stopping at
	// argument validation before it can open a repository or a model.
	bin := filepath.Join(t.TempDir(), "taskcheck")
	build := exec.CommandContext(t.Context(), filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-o", bin, "../../cmd/taskcheck")
	build.Env = append(os.Environ(), "GOTOOLCHAIN=local", "GOFLAGS=-mod=readonly", "GOPROXY=off")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	for _, flag := range []string{"--strategy=A", "--evaluation", "--stage-mask=A", "--suite=eval.yaml"} {
		cmd := exec.CommandContext(t.Context(), bin, "review", "--task", "-", flag)
		cmd.Dir = t.TempDir()
		cmd.Env = []string{"HOME=" + cmd.Dir, "TASKCHECK_CHILD=1"}
		out, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 2 || !bytes.Contains(out, []byte("неизвестный флаг")) {
			t.Fatal(flag, err, string(out))
		}
	}
}

func TestT53_ChallengeAndArbitration(t *testing.T) {
	in := fixture(t)
	in.suite.Pairs = in.suite.Pairs[1:2]
	in.suite.Gaps = nil
	for _, reject := range []string{"skeptic", "arbiter"} {
		r, err := in.run(t.Context(), Options{Now: fixed, wrap: func(p providers.Provider) providers.Provider { return refute{p, reject} }})
		if err != nil {
			t.Fatal(err)
		}
		d := r.Strategies["D"]
		ratio(t, d.Lost, 1, 1)
		ratio(t, d.FalseAcceptance, 0, 1)
		if (d.Stages["arbiter"] != nil) != (reject == "arbiter") {
			t.Fatal("unexpected dispute stages", d.Stages)
		}
	}
}

type refute struct {
	providers.Provider
	stage string
}

func (p refute) Run(ctx context.Context, inv providers.Invocation) (providers.Completion, error) {
	if inv.Purpose != p.stage {
		return p.Provider.Run(ctx, inv)
	}
	var d dispute
	if err := json.Unmarshal(inv.Data, &d); err != nil {
		return providers.Completion{}, err
	}
	if inv.Purpose == "arbiter" && d.Objection == nil {
		return providers.Completion{}, errors.New("missing prior objection")
	}
	if strings.Contains(string(inv.Data), "reviewer_job_ids") {
		return providers.Completion{}, errors.New("leaked identities")
	}
	raw, err := json.Marshal(domain.Adjudication{Job: inv.Job, Finding: d.ID, Reason: "Контрпример", Decision: "refuted", Counter: []string{"L1"}, Support: []string{}})
	return providers.Completion{Result: raw}, err
}
