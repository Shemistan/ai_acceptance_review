//go:build live

package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/demo"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/providers"
	"github.com/Shemistan/taskcheck/internal/runner"
	"github.com/Shemistan/taskcheck/schemas/v1"
)

func TestT15_T43_LiveReview(t *testing.T) {
	if os.Getenv("TASKCHECK_LIVE") != "1" {
		t.Skip("set TASKCHECK_LIVE=1 to authorize a live review (up to 12 calls)")
	}
	adapter := cmp.Or(os.Getenv("TASKCHECK_LIVE_ADAPTER"), "claude-code")
	if adapter != "claude-code" && adapter != "codex-cli" {
		t.Fatal("TASKCHECK_LIVE_ADAPTER must be claude-code or codex-cli")
	}

	// Preserve the owner's default ~/.config before isolating HOME.
	if root := os.Getenv("TASKCHECK_LIVE_CONFIG_HOME"); root != "" {
		if !filepath.IsAbs(root) {
			t.Fatal("TASKCHECK_LIVE_CONFIG_HOME must be absolute")
		}
		t.Setenv("XDG_CONFIG_HOME", root)
	} else if !filepath.IsAbs(os.Getenv("XDG_CONFIG_HOME")) {
		if config.Dir() == "" {
			t.Fatal("cannot locate the owner's CLI profile")
		}
		t.Setenv("XDG_CONFIG_HOME", filepath.Dir(config.Dir()))
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", t.TempDir())

	ctx := t.Context()
	proc := runner.Local{}
	repo, err := demo.Generate(ctx, os.DirFS("../../testdata/projects"), "contacts", "base")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(repo.Path); err != nil {
			t.Error(err)
		}
	})
	git := func(input []byte, args ...string) {
		t.Helper()
		if _, err := proc.Run(ctx, repo.Path, "git", input, args...); err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
	}
	git(nil, "switch", "-qc", "topic-a")
	git(read(t, "../../testdata/projects/contacts/patches/topic-a.patch"), "apply", "--index", "-")
	git(nil, "-c", "user.name=Example", "-c", "user.email=dev@example.invalid", "commit", "-qm", "Update application")

	f := fixture{repo: repo.Path, task: filepath.Join(home, "task.md")}
	write(t, f.task, read(t, contacts+"task.md"))
	f.approve(t)
	cfg := filepath.Join(home, "config.yaml")
	write(t, cfg, fmt.Appendf(nil, `version: 1
profiles:
  solo: {adapter: %s, auth: cli, model: default, capabilities: [text, structured]}
orchestration: {orchestrator: solo, extractor: solo, auditor: solo, reviewers: [solo]}
limits: {cost_policy: observe, max_calls: 12, parallel: 1}
checks: {mode: off}
privacy: {network: allowlist, models: allowed_profiles, allowed_profiles: [solo]}
`, adapter))

	args := []string{"review", "--repo", repo.Path, "--base", "base", "--head", "topic-a",
		"--task", f.task, "--config", cfg, "--format", "json", "--non-interactive"}
	var out bytes.Buffer
	code := run(ctx, args, nil, &out, io.Discard, proc)
	switch code {
	case 0, 10, 20, 21:
	case 3:
		// Preflight hides ErrAuth behind a generic availability error. Probe
		// only on failure, without submitting another model request.
		c, err := config.Load(ctx, cfg, true)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := models(c, repo.Path, proc).Probe(ctx, c.Profiles["solo"]); errors.Is(err, providers.ErrAuth) {
			liveLoginRequired(t, adapter)
		}
		fallthrough
	default:
		t.Fatalf("review: expected a verdict, got exit %d", code)
	}
	if err := schemas.Validate("report", out.Bytes()); err != nil {
		t.Fatal("review: invalid schemas/v1 report")
	}
	var r domain.Report
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	var model string
	for _, job := range r.Jobs {
		if job.Error == providers.ErrAuth.Error() {
			liveLoginRequired(t, adapter)
		}
		if job.Profile == "solo" && job.Usage > 0 && job.Status == "succeeded" {
			model = job.Model
		}
	}
	t.Logf("exit=%d verdict=%s calls=%d model=%q", code, r.Verdict, r.Usage.Calls, model)
	if r.Exit != code || r.Simulation || r.Evaluation {
		t.Fatalf("report: exit=%d simulation=%t evaluation=%t", r.Exit, r.Simulation, r.Evaluation)
	}
	if model == "" || r.Usage.Calls < 1 || r.Usage.Calls > 12 {
		t.Fatal("expected a successful solo job within 12 calls")
	}
}

func liveLoginRequired(t *testing.T, adapter string) {
	t.Helper()
	dir, err := providers.CLIHome(adapter)
	if err != nil {
		t.Fatal(err)
	}
	if adapter == "codex-cli" {
		t.Fatalf("auth: войдите в чистый профиль TaskCheck: CODEX_HOME=%q codex login", dir)
	}
	t.Fatalf("auth: войдите в чистый профиль TaskCheck: CLAUDE_CONFIG_DIR=%q claude auth login", dir)
}
