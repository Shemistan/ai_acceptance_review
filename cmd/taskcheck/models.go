package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Shemistan/taskcheck/internal/app"
	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/providers"
	"github.com/Shemistan/taskcheck/internal/providers/claudecode"
	"github.com/Shemistan/taskcheck/internal/providers/codex"
	"github.com/Shemistan/taskcheck/internal/providers/external"
	"github.com/Shemistan/taskcheck/internal/runner"
)

type modelRouter struct {
	*providers.CLI
	transport http.RoundTripper
}

func (m modelRouter) adapter(p config.Profile) providers.Provider {
	if p.Adapter == "external-json-v1" {
		return &external.Adapter{Config: m.Config, Project: m.Project, Binary: p.Binary, Endpoint: p.Endpoint, Executor: m.Executor, Transport: m.transport}
	}
	return m.CLI
}
func (m modelRouter) Probe(ctx context.Context, p config.Profile) (providers.Capabilities, error) {
	return m.adapter(p).Probe(ctx, p)
}
func (m modelRouter) Run(ctx context.Context, req providers.Invocation) (providers.Completion, error) {
	return m.adapter(m.Config.Profiles[req.Profile]).Run(ctx, req)
}
func (m modelRouter) Version(ctx context.Context, p config.Profile) string {
	if p.Adapter == "external-json-v1" {
		return "external-json-v1"
	}
	return m.CLI.Version(ctx, p)
}
func models(c config.Config, repo string, proc runner.Process) modelRouter {
	executor, _ := proc.(runner.Executor)
	return modelRouter{CLI: &providers.CLI{Config: c, Project: repo, Executor: executor, Drivers: map[string]providers.Driver{
		"claude-code": claudecode.Adapter{}, "codex-cli": codex.Adapter{},
	}}}
}

func preflight(ctx context.Context, c config.Config, p providers.Provider, diffOnly bool) (int, error) {
	o := c.Orchestration
	service := []struct{ purpose, id string }{{"plan", o.Orchestrator}, {"extract", o.Extractor}, {"audit", o.Auditor}}
	for _, job := range service {
		if diffOnly && job.purpose != "plan" {
			continue
		}
		id := cmp.Or(job.id, o.Orchestrator)
		if !c.Profiles[id].Allows(job.purpose, 0) {
			return 2, providers.ErrIncompatible
		}
		if !slices.Contains(c.Privacy.AllowedProfiles, id) {
			return 2, errors.New("policy_denied: profile")
		}
	}
	// Check the sign-in of every selected client once, before any billable
	// call. All missing sign-ins are reported together, so a single error
	// tells the owner each command to run.
	if err := signIn(ctx, c, p, diffOnly); err != nil {
		return 3, err
	}
	for _, job := range service {
		if diffOnly && job.purpose != "plan" {
			continue
		}
		caps, err := p.Probe(ctx, c.Profiles[cmp.Or(job.id, o.Orchestrator)])
		if err != nil {
			if errors.Is(err, providers.ErrUnsupported) || errors.Is(err, providers.ErrIncompatible) {
				return 2, err
			}
			return 3, fmt.Errorf("unavailable: CLI or login: %w", err)
		}
		if !caps.Text || !caps.Structured || !caps.Local && (c.Privacy.Models == "local_only" || c.Privacy.Network == "offline") {
			return 2, providers.ErrIncompatible
		}
	}
	// Missing reviewers are recorded per question by Auto. Planning still
	// requires a compatible, explicitly permitted service profile.
	return 0, nil
}

// signIn probes each selected CLI profile and joins the missing sign-ins into
// one LoginError. Other probe failures are left to their usual handling.
func signIn(ctx context.Context, c config.Config, p providers.Provider, diffOnly bool) error {
	o := c.Orchestration
	ids := []string{o.Orchestrator}
	if !diffOnly {
		ids = append(ids, o.Extractor, o.Auditor)
	}
	ids = append(ids, o.Reviewers...)
	var clients, commands []string
	for _, id := range ids {
		profile, ok := c.Profiles[id]
		if id == "" || !ok || profile.Auth != "cli" || !slices.Contains(c.Privacy.AllowedProfiles, id) {
			continue
		}
		var login *providers.LoginError
		if _, err := p.Probe(ctx, profile); errors.As(err, &login) && !slices.Contains(clients, login.Client) {
			clients, commands = append(clients, login.Client), append(commands, login.Command)
		}
	}
	if len(clients) == 0 {
		return nil
	}
	return &providers.LoginError{Client: strings.Join(clients, ","), Command: strings.Join(commands, "; ")}
}

func (o options) live(ctx context.Context, c config.Config, repo, id string, proc runner.Process, emit func(string, any, string) (int, error)) (int, error) {
	if os.Getenv("TASKCHECK_LIVE") != "1" {
		return 2, errors.New("unsupported: live skipped, set TASKCHECK_LIVE=1")
	}
	if !slices.Contains(c.Privacy.AllowedProfiles, id) || c.Limits.CostPolicy != "observe" {
		return 2, errors.New("policy_denied: live profile")
	}
	timeout, _ := time.ParseDuration(c.Limits.JobTimeout)
	runTimeout, _ := time.ParseDuration(c.Limits.RunTimeout)
	work, cancel := context.WithTimeout(ctx, min(timeout, runTimeout))
	defer cancel()
	client := models(c, repo, proc)
	client.transport = o.transport
	p := c.Profiles[id]
	caps, err := client.Probe(work, p)
	if err != nil {
		return 3, fmt.Errorf("live: %w", err)
	}
	req := providers.Invocation{Job: "doctor", Profile: id, Purpose: "review", Role: "senior-developer", Instructions: "Synthetic compatibility check. Return schema_version 1, empty candidates and limitations.", Data: json.RawMessage(`{"files":{}}`)}
	if _, err := client.Run(work, req); err != nil {
		return 3, err
	}
	version := client.Version(work, p)
	isolation := cmp.Or(caps.ModelIsolation, "external")
	return emit("", map[string]any{"profile_id": id, "version": version, "auth": p.Auth, "model_isolation": isolation, "evaluation": true, "simulation": false, "execution": "none"}, fmt.Sprintf("evaluation=true · %s · %s · %s · model_isolation=%s", id, version, p.Auth, isolation))
}

// logins checks the sign-in of every CLI profile the way a run does, without
// a model call, for doctor.
func logins(ctx context.Context, c config.Config, repo string, proc runner.Process) []app.Login {
	out := []app.Login{}
	client := models(c, repo, proc)
	for _, id := range slices.Sorted(maps.Keys(c.Profiles)) {
		p := c.Profiles[id]
		if p.Auth != "cli" || providers.Client(p.Adapter) == "" {
			continue
		}
		l := app.Login{Profile: id, Client: providers.Client(p.Adapter), Mode: providers.Mode(p)}
		caps, err := client.Probe(ctx, p)
		var login *providers.LoginError
		switch {
		case err == nil:
			l.SignedIn, l.Isolation = true, caps.ModelIsolation
		case errors.As(err, &login):
			l.Command = login.Command
		default:
			l.Error = "клиент не найден или несовместим"
		}
		out = append(out, l)
	}
	return out
}

func checkPrices(c config.Config) error {
	if c.Limits.CostPolicy != "hard" {
		return nil
	}
	o := c.Orchestration
	for _, id := range append(slices.Clone(o.Reviewers), o.Orchestrator, o.Extractor, o.Auditor) {
		if id != "" && c.Profiles[id].CostBound == nil {
			return fmt.Errorf("unsupported: hard cost limit, unknown price for %s", id)
		}
	}
	return nil
}
