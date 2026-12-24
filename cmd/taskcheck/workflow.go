package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Shemistan/taskcheck/internal/app"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/evidence"
	"github.com/Shemistan/taskcheck/internal/planner"
	"github.com/Shemistan/taskcheck/internal/policy"
	"github.com/Shemistan/taskcheck/internal/providers"
	"github.com/Shemistan/taskcheck/internal/report"
	"github.com/Shemistan/taskcheck/internal/routing"
	"github.com/Shemistan/taskcheck/internal/snapshot"
	"github.com/Shemistan/taskcheck/internal/store"
	"github.com/Shemistan/taskcheck/schemas/v1"
)

func (s *session) perform(ctx context.Context, a store.Action, saved app.Saved, req app.Request, provider providers.Provider, patch *planner.Patch) (code int, err error) {
	a.Timeout, _ = time.ParseDuration(saved.Config.Limits.RunTimeout)
	a.Meta = store.Metadata{Project: a.Project, ConfigPath: saved.Binding.ConfigPath, ReviewType: "acceptance", Simulation: saved.Binding.DemoPath != "", HostSummary: saved.Config.Privacy.HostOutput != "deny"}
	if len(req.Sources) == 1 && req.Sources[0].Channel == "host_command" && req.Sources[0].Authority == "owner_input" {
		a.Meta.HostTaskSHA256 = req.Sources[0].Digest
	}
	if req.DiffOnly {
		a.Meta.ReviewType = "code_review"
	}
	a.Config = saved.Config
	id := a.ID
	var previous map[string]domain.Job
	replay := false
	if s.command == "resume" {
		previous, err = s.db.Resume(ctx, a.ID, s.has("retry-unknown"))
	} else {
		id, replay, err = s.db.Reserve(ctx, a)
	}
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
	remaining, err := s.db.RemainingTime(ctx, a.Budget, a.Timeout)
	if err != nil {
		return failure(err)
	}
	work, cancel := context.WithTimeout(ctx, remaining)
	defer cancel()
	finished := false
	defer func() {
		if !finished {
			stage := "failed"
			if errors.Is(err, context.Canceled) || ctx.Err() != nil {
				stage = "interrupted"
				code = 130
			}
			if e := s.db.Fail(dbctx, id, stage, code); e != nil {
				code, err = 4, e
			}
		}
	}()
	done := make(chan struct{})
	go func() {
		defer close(done)
		last := s.now()
		ticker := time.NewTicker(50 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-work.Done():
				return
			case <-ticker.C:
				if s.now().Sub(last) >= 20*time.Second {
					if err := s.db.Renew(work, id); err != nil {
						cancel()
						return
					}
					last = s.now()
				}
				status, err := s.db.Load(work, id, "")
				if err == nil && status.Cancelled {
					cancel()
					return
				}
			}
		}
	}()
	defer func() { cancel(); <-done }()
	if remaining <= 0 {
		return 2, errors.New("budget: run deadline expired")
	}
	if s.command != "resume" && patch == nil && a.Checksum == "" {
		if err := s.checkpoint(dbctx, a, saved, req); err != nil {
			return failure(err)
		}
	}
	if !a.Meta.Simulation && patch == nil && s.command != "resume" {
		minimum, limit := len(saved.Plan.Assignments), saved.Config.Limits.MaxCalls
		if a.Checksum == "" {
			minimum = 3
			if req.DiffOnly || req.Approved != nil {
				minimum = 1
			}
			if a.Command != "plan" && saved.Config.Orchestration.Mode != "budget" {
				minimum = app.Plan(req).Usage.Min
			}
		} else {
			limit = saved.Plan.Estimate.Remaining
		}
		if limit < minimum {
			return 2, fmt.Errorf("budget: нужны минимум %d выз., доступно %d", minimum, limit)
		}
		if s.diag != nil && s.get("format") != "host-summary" {
			o := saved.Config.Orchestration
			fmt.Fprintf(s.diag, "Вызовов от %d до %d с учётом повторов и споров. Цена неизвестна.\n", minimum, limit)
			if a.Checksum == "" {
				if !req.DiffOnly {
					fmt.Fprintf(s.diag, "Требования — %s.\n", strings.Join(domain.Sorted([]string{cmp.Or(o.Extractor, o.Orchestrator), cmp.Or(o.Auditor, o.Orchestrator)}), ", "))
				}
				fmt.Fprintf(s.diag, "План и метаданные — %s.\n", o.Orchestrator)
			}
			if a.Command != "plan" {
				fmt.Fprintf(s.diag, "Требования, метаданные и исходники — разрешённые профили из пула %s.\n", strings.Join(routing.Pool(work, saved.Config, provider), ", "))
			}
		}
	}
	if saved.Config.Orchestration.Mode == "manual" {
		if err := routing.CheckManual(saved.Config.Orchestration, append(slices.Clone(saved.Binding.Required), saved.Plan.Roles...), routing.Pool(work, saved.Config, provider)); err != nil {
			return 2, err
		}
	}
	if a.Checksum == "" || patch != nil {
		if code, err = preflight(work, saved.Config, provider, req.DiffOnly || req.Approved != nil); err != nil {
			return code, err
		}
	}
	s.execution.Base = func(ctx context.Context, git snapshot.Options) (snapshot.Snapshot, error) {
		return snapshot.Capture(ctx, s.proc, git)
	}
	engine := app.Engine{PreviousJobs: previous, Catalogs: catalogs(work, saved.Binding, saved.Config), Checks: &s.execution, Ledger: s.db, Provider: provider, Config: saved.Config, Run: id, PlanID: a.Plan, Budget: a.Budget, Now: s.now, Freshness: func() string { _, fresh := s.fresh(dbctx, saved); return fresh }}
	if a.Checksum == "" || patch != nil {
		if s.parent != "" {
			if err = s.prior(work, &engine, saved.Binding.SettingsHash); err != nil {
				return failure(err)
			}
		}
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
			access := planner.Access{Orchestration: saved.Config.Orchestration, Profiles: saved.Config.Profiles, Checks: saved.Config.Checks, Rules: saved.Rules, Pool: routing.Pool(work, saved.Config, provider), Only: saved.Binding.Only, Required: saved.Binding.Required, Author: "uid:" + strconv.Itoa(os.Getuid()), Now: s.now(), Owner: confirmed}
			saved.Plan, err = planner.Revise(saved.Plan, "P-"+s.id(), *patch, access)
			if err != nil {
				return 2, err
			}
			for _, edit := range patch.Changes {
				if len(edit.Script) == 0 {
					continue
				}
				for _, item := range saved.Plan.Scenarios {
					if item.ID == edit.Scenario {
						if _, err = engine.Catalogs.Compile(saved.Plan, item, saved.Rules, saved.Config.Checks.Allowed); err != nil {
							return 2, err
						}
					}
				}
			}
			saved.Edits = append(saved.Edits, *patch)
			engine.Catalogs.Bind(&saved.Plan, saved.Rules, saved.Config.Checks.Allowed)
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
		if policy.SensitiveJSON(raw) {
			return 2, errors.New("policy_denied: sensitive plan")
		}
		if err = s.db.SavePlan(dbctx, id, saved.Plan, raw, a.Command == "review" || a.Command == "recheck"); err != nil {
			return failure(err)
		}
		if a.Command != "review" && a.Command != "recheck" {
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
	if len(saved.Plan.Registries) > 0 || len(saved.Binding.CI) > 0 {
		root, err := s.db.EvidenceDir(id)
		if err != nil {
			return 4, err
		}
		defer root.Close()
		engine.Checks.Store = evidence.Files{Root: root, Prefix: "E-"}
		engine.Catalogs = catalogs(work, saved.Binding, saved.Config)
	}
	result, err := engine.Review(work, saved, *req.Snapshot)
	if err != nil {
		return failure(err)
	}
	if err = s.db.SetState(dbctx, id, "reporting", nil); err != nil {
		return 4, err
	}
	result.Run = domain.Run{RunID: id, Request: a.Request, Started: state.Started, Finished: s.now().UTC(), Execution: result.Execution, State: "finished"}
	if s.parent != "" {
		result.ParentRun = &s.parent
		result.Limitations = append(result.Limitations, "Полный повтор без переноса доказательств.")
	}

	result = report.Normalize(result)
	raw, err := report.JSON(result)
	if err != nil {
		return 4, err
	}
	if err = schemas.Validate("report", raw); err != nil {
		return 4, err
	}
	if policy.SensitiveJSON(raw) {
		return 2, errors.New("policy_denied: sensitive report")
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
	summary := report.Host(domain.Report{Plan: p, Jobs: saved.PlanningJobs, Run: domain.Run{Request: key, State: "finished", Execution: "none"}, Freshness: "current"})
	return s.write(saved.Binding.Git.Repo, "plan", p, explain(p), summary, 0)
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
	if errors.Is(err, store.ErrMissing) {
		if st.State == "finished" {
			return 4, errors.New("artifact_lost: plan")
		}
		saved.Binding.Git.Repo = st.Meta.Project
		saved.Binding.ConfigPath = st.Meta.ConfigPath
		saved.Config.Privacy.HostOutput = "deny"
		if st.Meta.HostSummary {
			saved.Config.Privacy.HostOutput = "summary"
		}
	}
	if s.get("format") == "host-summary" && !hostAllowed(ctx, saved) {
		return 2, errors.New("policy_denied")
	}
	repo := saved.Binding.Git.Repo
	if st.State == "finished" && r.RunID != "" {
		_, fresh := s.verifyInputs(ctx, saved, false)
		if fresh != "current" && !r.Stale {
			r.Freshness, r.Stale = fresh, fresh == "changed"
			if r.Exit == 0 || r.Exit == 21 {
				r.Exit, r.Verdict = 20, "inconclusive"
			}
		}
		if s.command == "report" || replay {
			code := 0
			if replay {
				code = r.Exit
			}
			return s.write(repo, "report", report.Normalize(r), report.Markdown(r), report.Host(r), code)
		}
	} else {
		r.Simulation, r.ReviewType = st.Meta.Simulation, st.Meta.ReviewType
		if saved.Plan.ID != "" {
			r.Simulation, r.Evaluation, r.ReviewType = saved.Plan.Simulation, saved.Plan.Evaluation, saved.Plan.ReviewType
		}
		r.Execution, r.Freshness = "none", "unknown"
		if r.Simulation && (st.State == "reviewing" || st.State == "verifying" || st.State == "reporting") {
			r.Execution = "replay"
		}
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
			code = st.Failure
			if code == 0 {
				code = 4
			}
		case "interrupted":
			code = 130
		default:
			code = 22
			st.State = "in_progress"
		}
	}
	var md strings.Builder
	fmt.Fprintf(&md, "# simulation=%t · evaluation=%t · %s · %s · freshness=%s\n", r.Simulation, r.Evaluation, st.ID, st.State, r.Freshness)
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
		Execution  string       `json:"execution"`
		ReviewType string       `json:"review_type"`
		Freshness  string       `json:"freshness"`
		Stale      bool         `json:"stale"`
		Original   *int         `json:"original_exit,omitempty"`
		Exit       int          `json:"exit_code"`
	}{st, jobs, r.Gaps, r.Verdict, r.Simulation, r.Evaluation, r.Execution, r.ReviewType, r.Freshness, r.Stale, nil, code}
	if st.Failure != 0 {
		v.Original = &st.Failure
	}
	if r.RunID != "" {
		v.Original = &r.Original
		v.Exit = r.Exit
	}
	if r.RunID == "" {
		r.Jobs = jobs
		r.Sources = saved.Plan.Sources
	}
	summary := report.Host(r)
	if summary.TaskSHA256 == "" && st.Meta.HostTaskSHA256 != "" {
		summary.Authority, summary.Channel, summary.TaskSHA256 = "owner_input", "host_command", st.Meta.HostTaskSHA256
	}
	summary.Run, summary.Request, summary.Plan, summary.State, summary.Simulation, summary.Exit = st.ID, st.Request, st.Plan, st.State, r.Simulation, v.Exit
	return s.write(repo, "", v, md.String(), summary, code)
}
