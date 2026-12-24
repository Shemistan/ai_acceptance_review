package main

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/Shemistan/taskcheck/internal/store"
)

// Rebuild a local review from the parent's declared sources. Never use its
// answers or observations as evidence for the new snapshot.
func (s *session) recheck(ctx context.Context) (int, error) {
	parent, err := s.db.Load(ctx, s.args[0], "")
	if err != nil {
		return failure(err)
	}
	var run struct {
		ID string `json:"run_id"`
	}
	if parent.State != "finished" || json.Unmarshal(parent.Result, &run) != nil || run.ID != parent.ID {
		return 2, store.ErrConflict
	}
	saved, _, err := s.loadPlan(ctx, parent.Plan)
	if err != nil {
		return failure(err)
	}
	b := saved.Binding
	if s.get("format") == "host-summary" && (!hostAllowed(ctx, saved) || b.ConfigPath != "") {
		return 2, errors.New("policy_denied")
	}
	if b.BundleFile != "" || b.PR != 0 || b.JiraKey != "" || b.CriteriaFile != "" || len(b.CI) > 0 || s.has("config repo bundle pr") ||
		!s.only("request-id full format out non-interactive head base scope include-untracked checks") {
		return 2, errors.New("unsupported: recheck requires a local plan and file inputs")
	}
	o := s.options
	o.command = "review"
	o.parent = parent.ID
	hostTask := len(b.Refs) == 1 && len(saved.Plan.Sources) == 1 && saved.Plan.Sources[0].Channel == "host_command" && s.get("format") == "host-summary"
	if hostTask {
		o.hostDigest = saved.Plan.Sources[0].Digest
		o.flags["task-authority"] = []string{"host"}
	}
	if slices.Contains(b.Refs, "-") {
		if !hostTask || b.HostInputRun == "" {
			return 2, errors.New("unsupported: missing confirmed host input")
		}
		raw, err := s.db.Checkpoint(ctx, b.HostInputRun, "inputs")
		var v pending
		if err != nil || json.Unmarshal(raw, &v) != nil || len(v.Text) != 1 {
			return 2, store.ErrConflict
		}
		s.in = strings.NewReader(v.Text[0])
	}
	delete(o.flags, "full")
	set := func(k, v string) {
		if v != "" {
			o.flags[k] = []string{v}
		}
	}
	set("repo", b.Git.Repo)
	set("config", b.ConfigPath)
	set("demo", b.DemoPath)
	if !o.has("scope head base") {
		set("scope", b.Git.Scope)
		set("head", b.Git.Head)
		if b.Git.IncludeUntracked {
			set("include-untracked", "true")
		}
	}
	if !o.has("scope base") {
		set("base", b.Git.Base)
	}
	if o.has("include-untracked") && o.get("scope") != "worktree" {
		return 2, store.ErrConflict
	}
	if saved.Plan.ReviewType == "code_review" {
		set("diff-only", "true")
	}
	for i, path := range b.Refs {
		key := "task"
		if kind := saved.Plan.Sources[i].Kind; kind != "" {
			key = kind
		}
		if saved.Plan.Sources[i].Purpose == "context" {
			key = "context"
		}
		o.flags[key] = append(o.flags[key], path)
	}
	set("roles", strings.Join(b.Required, ","))
	set("only-roles", strings.Join(b.Only, ","))
	set("orchestrator", saved.Config.Orchestration.Orchestrator)
	set("reviewers", strings.Join(saved.Config.Orchestration.Reviewers, ","))
	set("mode", saved.Config.Orchestration.Mode)
	if !o.has("checks") && !b.AutoChecks {
		set("checks", saved.Config.Checks.Mode)
	}
	set("timeout", saved.Config.Limits.RunTimeout)
	set("max-calls", strconv.Itoa(saved.Config.Limits.MaxCalls))
	set("max-parallel", strconv.Itoa(saved.Config.Limits.Parallel))
	return execute(ctx, o, s.in, s.out, s.proc)
}
