package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Shemistan/taskcheck/internal/app"
)

func TestT32_CleanInstall(t *testing.T) {
	base := filepath.Join(t.TempDir(), "clean installation")
	src, prefix, home := base+"/source tree", base+"/local tools", base+"/user home"
	for _, dir := range []string{"cmd", "internal", "roles", "prompts", "schemas", "scripts", "plugins"} {
		if err := os.CopyFS(src+"/"+dir, os.DirFS("../../"+dir)); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []string{"Makefile", "go.mod", "go.sum"} {
		write(t, src+"/"+file, read(t, "../../"+file))
	}
	run := func(t *testing.T, bin string, args ...string) []byte {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), bin, args...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", bin, args, err, out)
		}
		return out
	}
	// Preserve the prepared Go cache while isolating all user profiles.
	for _, key := range []string{"GOMODCACHE", "GOCACHE"} {
		t.Setenv(key, strings.TrimSpace(string(run(t, "go", "env", key))))
	}
	t.Setenv("GOPROXY", "off")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home+"/config")
	t.Setenv("XDG_STATE_HOME", home+"/state")
	t.Setenv("TASKCHECK_LIVE", "")
	t.Setenv("CLAUDE_CONFIG_DIR", home+"/.claude")
	t.Setenv("CODEX_HOME", home+"/.codex")
	absent := func(path string) {
		t.Helper()
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("unexpected path %s: %v", path, err)
		}
	}
	install, uninstall := src+"/scripts/install.sh", src+"/scripts/uninstall.sh"
	cli := prefix + "/bin/taskcheck"
	run(t, install, "--prefix", prefix)
	absent(home + "/.claude")
	absent(home + "/.codex")
	if !strings.HasPrefix(string(run(t, cli, "--version")), "taskcheck 0.") {
		t.Fatal("missing release version")
	}
	state := home + "/state/taskcheck/runs/keep"
	write(t, state, []byte("keep"))
	args := []string{"--prefix", prefix, "--claude-profile", base + "/claude profile", "--codex-profile", base + "/codex profile"}
	claude, codex := args[3]+"/plugins/taskcheck", args[5]+"/plugins/taskcheck"
	update := append(args, "--binary", src+"/tmp/taskcheck")
	run(t, install, update...)
	write(t, cli, []byte("old"))
	run(t, install, update...)
	for _, path := range []string{claude + "/.claude-plugin/plugin.json", codex + "/.agents/plugins/marketplace.json", state} {
		if len(read(t, path)) == 0 {
			t.Fatal(path)
		}
	}

	// Only the read-only Git protocol and one local external adapter are available.
	repo := base + "/new project"
	write(t, repo+"/main.go", []byte("package main\nfunc main() {}\n"))
	write(t, repo+"/task.md", []byte("Check startup."))
	executable := func(path, body string) {
		write(t, path, []byte("#!/bin/sh\n"+body))
		if err := os.Chmod(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	executable(prefix+"/bin/git", `case "$*" in
  --version) echo 'git version 2.54.0' ;;
  *--verify*) echo 1111111111111111111111111111111111111111 ;;
  *--others*) printf 'main.go\000' ;;
  *--show-prefix*|*ls-files*|*ls-tree*) ;;
  *) exit 1 ;;
esac`)
	adapter := base + "/local double"
	executable(adapter, `case "$1" in
  --help) echo 'probe run' ;;
  probe) echo '{"protocol_version":1,"models":["local-model"],"capabilities":["text","structured"]}' ;;
  run) echo '{"protocol_version":1,"job_id":"doctor","status":"ok","effective_model":"local-model","result":{"schema_version":1,"candidates":[],"limitations":[]},"usage":null,"error":null}' ;;
  *) exit 1 ;;
esac`)
	write(t, home+"/config/taskcheck/config.yaml", fmt.Appendf(nil, `version: 1
profiles:
  solo: {adapter: external-json-v1, binary: %q, model: local-model, auth: cli, capabilities: [text, structured], max_parallel: 1}
orchestration: {mode: auto, orchestrator: solo, reviewers: [solo]}
privacy: {allowed_profiles: [solo], models: local_only, network: offline}
`, adapter))
	t.Run("without-hosts", func(t *testing.T) {
		t.Setenv("PATH", prefix+"/bin")
		t.Chdir(repo)
		var d app.Diagnosis
		raw := run(t, cli, "doctor", "--format", "json")
		if json.Unmarshal(raw, &d) != nil || len(d.Tools) != 4 || d.Tools[2].Version != "unavailable" || d.Tools[3].Version != "unavailable" || !strings.HasSuffix(d.Settings, " 1") {
			t.Fatal(string(raw))
		}
		var plan app.Preview
		raw = run(t, cli, "plan", "--task", "task.md", "--scope", "worktree", "--include-untracked", "--dry-run", "--format", "json")
		if json.Unmarshal(raw, &plan) != nil || !plan.DryRun || plan.ActualCalls != 0 || plan.SnapshotID == nil || plan.Git == nil || len(plan.Git.Changes) != 1 || len(plan.Sources) != 1 {
			t.Fatal(string(raw))
		}
		t.Logf("dry_run=%t mode=%s changes=%d actual_calls=%d", plan.DryRun, plan.Mode, len(plan.Git.Changes), plan.ActualCalls)
		// Exercise the actual external protocol with the synthetic executable above.
		t.Setenv("TASKCHECK_LIVE", "1")
		run(t, cli, "doctor", "--live", "solo")
	})
	run(t, uninstall, args...)
	for _, path := range []string{cli, claude, codex} {
		absent(path)
	}
	if string(read(t, state)) != "keep" {
		t.Fatal("state lost on uninstall")
	}
	run(t, install, "--binary", src+"/tmp/taskcheck")
	run(t, home+"/.local/bin/taskcheck", "--version")
	run(t, uninstall, "--purge-data")
	absent(home + "/.local/bin/taskcheck")
	absent(state)
	read(t, home+"/config/taskcheck/config.yaml")
}
