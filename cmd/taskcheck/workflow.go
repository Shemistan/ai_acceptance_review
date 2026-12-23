package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Shemistan/taskcheck/internal/app"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/planner"
	"github.com/Shemistan/taskcheck/internal/providers"
	"github.com/Shemistan/taskcheck/internal/report"
	"github.com/Shemistan/taskcheck/internal/routing"
	"github.com/Shemistan/taskcheck/internal/store"
	"github.com/Shemistan/taskcheck/schemas/v1"
)

func (s *session) perform(ctx context.Context, a store.Action, saved app.Saved, req app.Request, provider providers.Provider, patch *planner.Patch) (code int, err error) {
	id, replay, err := s.db.Reserve(ctx, a)
	if err != nil {
		return failure(err)
	}
	if replay {
		return s.show(ctx, id, "", true)
	}
	dbctx := context.WithoutCancel(ctx)
	state, err := s.db.Load(ctx, id, "")
	if err != nil {
		return failure(err)
	}
	timeout, _ := time.ParseDuration(saved.Config.Limits.RunTimeout)
	work, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	finished := false
	defer func() {
		if !finished {
			stage := "failed"
			if errors.Is(err, context.Canceled) || ctx.Err() != nil {
				stage = "interrupted"
			}
			if e := s.db.SetState(dbctx, id, stage, nil); e != nil {
				code, err = 4, e
			}
		}
	}()
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(50 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-work.Done():
				return
			case <-ticker.C:
				status, err := s.db.Load(work, id, "")
				if err == nil && status.Cancelled {
					cancel()
					return
				}
			}
		}
	}()
	defer func() { cancel(); <-done }()
	engine := app.Engine{Ledger: s.db, Provider: provider, Config: saved.Config, Run: id, PlanID: a.Plan, Budget: a.Budget, Now: s.now, Freshness: func() string { _, fresh := s.fresh(dbctx, saved); return fresh }}
	if a.Checksum == "" || patch != nil {
		if err = s.db.SetState(dbctx, id, "planning", nil); err != nil {
			return 4, err
		}
		if patch == nil {
			saved, err = engine.Build(work, req, saved.Binding)
			if err != nil {
				return failure(err)
			}
		} else {
			confirmed := false
			if s.terminal() {
				body, err := json.Marshal(patch)
				if err != nil {
					return 4, err
				}
				confirmed = s.confirm(string(body))
				if !confirmed {
					return 2, errors.New("approval denied")
				}
			}
			access := planner.Access{Checks: saved.Config.Checks, Rules: saved.Rules, Pool: routing.Pool(work, saved.Config, provider), Only: saved.Binding.Only, Required: saved.Binding.Required, Author: "uid:" + strconv.Itoa(os.Getuid()), Now: s.now(), Owner: confirmed}
			saved.Plan, err = planner.Revise(saved.Plan, "P-"+s.id(), *patch, access)
			if err != nil {
				return 2, err
			}
		}
		if errors.Is(work.Err(), context.Canceled) {
			return 130, work.Err()
		}
		planJSON, err := json.Marshal(saved.Plan)
		if err != nil {
			return 4, err
		}
		if err = schemas.Validate("plan", planJSON); err != nil {
			return 4, err
		}
		raw, err := json.Marshal(saved)
		if err != nil {
			return 4, err
		}
		if err = s.db.SavePlan(dbctx, id, saved.Plan, raw, a.Command == "review"); err != nil {
			return failure(err)
		}
		if a.Command != "review" {
			if err = s.db.SetState(dbctx, id, "finished", planJSON); err != nil {
				return 4, err
			}
			finished = true
			return s.printPlan(saved, a.Request)
		}
	}
	if err = s.db.SetState(dbctx, id, "reviewing", nil); err != nil {
		return 4, err
	}
	result, err := engine.Review(work, saved, *req.Snapshot)
	if err != nil {
		return failure(err)
	}
	if err = s.db.SetState(dbctx, id, "reporting", nil); err != nil {
		return 4, err
	}
	result.Run = domain.Run{RunID: id, Request: a.Request, Started: state.Started, Finished: s.now().UTC(), Execution: "replay", State: "finished"}
	result = report.Normalize(result)
	raw, err := report.JSON(result)
	if err != nil {
		return 4, err
	}
	if err = schemas.Validate("report", raw); err != nil {
		return 4, err
	}
	files, err := report.Artifacts(result, saved.Plan)
	if err != nil {
		return 4, err
	}
	if err = s.db.Artifacts(id, files); err != nil {
		return 4, err
	}
	if err = s.db.SetState(dbctx, id, "finished", raw); err != nil {
		return 4, err
	}
	finished = true
	if s.get("format") == "host-summary" && !hostAllowed(ctx, saved) {
		return 2, errors.New("policy_denied")
	}
	return s.write(a.Project, "report", result, report.Markdown(result), report.Host(result), result.Exit)
}
func (s *session) printPlan(saved app.Saved, key string) (int, error) {
	p := saved.Plan
	summary := report.Summary{Request: key, State: "finished", Plan: p.ID, Type: p.ReviewType, Simulation: true, Execution: "none", Gaps: len(p.Gaps)}
	return s.write(saved.Binding.Git.Repo, "plan", p, report.Plan(p), summary, 0)
}
func (s *session) show(ctx context.Context, id, key string, replay bool) (int, error) {
	st, err := s.db.Load(ctx, id, key)
	if err != nil {
		return failure(err)
	}
	var r domain.Report
	if len(st.Result) > 0 {
		if err = json.Unmarshal(st.Result, &r); err != nil {
			return 4, err
		}
	}
	saved, _, err := s.loadPlan(ctx, st.Plan)
	if err != nil && !errors.Is(err, store.ErrMissing) {
		return failure(err)
	}
	if s.get("format") == "host-summary" && !hostAllowed(ctx, saved) {
		return 2, errors.New("policy_denied")
	}
	repo := saved.Binding.Git.Repo
	if st.State == "finished" && r.RunID != "" && (s.command == "report" || replay) {
		code := 0
		if replay {
			_, fresh := s.fresh(ctx, saved)
			if fresh != "current" && !r.Stale {
				r.Freshness, r.Stale = fresh, fresh == "changed"
				if r.Exit == 0 || r.Exit == 21 {
					r.Exit, r.Verdict = 20, "inconclusive"
				}
			}
			code = r.Exit
		}
		return s.write(repo, "report", report.Normalize(r), report.Markdown(r), report.Host(r), code)
	}
	if s.command == "report" {
		return 2, errors.New("no completed review")
	}
	if replay && st.State == "finished" {
		return s.printPlan(saved, st.Request)
	}
	jobs, err := s.db.Jobs(ctx, st.ID)
	if err != nil {
		return 4, err
	}
	st.Result = nil
	code := 0
	if replay {
		switch st.State {
		case "failed":
			return 4, errors.New("previous operation failed")
		case "interrupted":
			return 130, errors.New("previous operation cancelled")
		default:
			code = 22
			st.State = "in_progress"
		}
	}
	var md strings.Builder
	fmt.Fprintf(&md, "# %s · %s · simulation=true · evaluation=false\n", st.ID, st.State)
	for _, j := range jobs {
		fmt.Fprintf(&md, "- %s · %s · %s\n", j.ID, j.Role, j.Status)
	}
	for _, g := range r.Gaps {
		fmt.Fprintf(&md, "- %s · %s\n", g.ID, g.Code)
	}
	v := struct {
		store.State
		Jobs       []domain.Job `json:"jobs"`
		Gaps       []domain.Gap `json:"gaps"`
		Verdict    string       `json:"verdict"`
		Simulation bool         `json:"simulation"`
		Evaluation bool         `json:"evaluation"`
		Exit       int          `json:"exit_code"`
	}{st, jobs, r.Gaps, r.Verdict, true, false, code}
	summary := report.Host(r)
	summary.Run, summary.Request, summary.Plan, summary.State, summary.Simulation, summary.Exit = st.ID, st.Request, st.Plan, st.State, true, code
	return s.write(repo, "", v, md.String(), summary, code)
}
