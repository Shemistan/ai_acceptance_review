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
	// Never discover a host from the developer's PATH during installation.
	tools := t.TempDir()
	for _, tool := range []string{"go", "make", "dirname", "mkdir", "mktemp", "cp", "chmod", "mv", "rmdir", "rm", "cat"} {
		path, err := exec.LookPath(tool)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(path, filepath.Join(tools, tool)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", tools)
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
	plugins := prefix + "/share/taskcheck/plugins"
	for _, host := range []string{"claude", "codex"} {
		path := plugins + "/" + host + "/taskcheck/scripts/cli-path"
		if string(read(t, path)) != cli+"\n" {
			t.Fatal("incorrect CLI path", path)
		}
		absent(plugins + "/" + host + "/.registered")
	}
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
  *refs/remotes/origin/HEAD*|*refs/heads/main*) exit 1 ;;
  *--verify*|*merge-base*) echo 1111111111111111111111111111111111111111 ;;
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
	run(t, uninstall, "--prefix", prefix)
	absent(plugins)
	for _, path := range []string{cli, claude, codex} {
		absent(path)
	}
	if string(read(t, state)) != "keep" {
		t.Fatal("state lost on uninstall")
	}
	hosts := base + "/fake hosts"
	for _, name := range []string{"claude", "codex"} {
		executable(hosts+"/"+name, `printf '%s' "${0##*/}" >> "$HOME/calls"
for arg do printf '|%s' "$arg" >> "$HOME/calls"; done
printf '\n' >> "$HOME/calls"`)
	}
	t.Setenv("PATH", hosts+":"+tools)
	installDefault := []string{"--binary", src + "/tmp/taskcheck"}
	run(t, install, append(installDefault, "--no-claude")...)
	run(t, uninstall, "--no-claude")
	if called(string(read(t, home+"/calls")), "claude") {
		t.Fatal("claude not disabled")
	}
	write(t, home+"/calls", nil)
	run(t, install, append(installDefault, "--no-codex")...)
	run(t, uninstall, "--no-codex")
	if called(string(read(t, home+"/calls")), "codex") {
		t.Fatal("codex not disabled")
	}
	write(t, home+"/calls", nil)
	run(t, "make", "-C", src, "install")
	run(t, install, installDefault...)
	plugins = home + "/.local/share/taskcheck/plugins"
	var market struct {
		Name    string
		Plugins []struct{ Name, Source string }
	}
	if json.Unmarshal(read(t, plugins+"/claude/.claude-plugin/marketplace.json"), &market) != nil ||
		market.Name != "taskcheck-local" || len(market.Plugins) != 1 || market.Plugins[0].Name != "taskcheck" || market.Plugins[0].Source != "./taskcheck" {
		t.Fatal(market)
	}
	// Exercise the installed copy and actual Go CLI with neither taskcheck
	// nor real hosts on PATH. Git only exposes a local master fallback.
	for _, host := range []string{"claude", "codex"} {
		t.Run(host, func(t *testing.T) {
			script := plugins + "/" + host + "/taskcheck/scripts/host.sh"
			call := func(want int, args ...string) string {
				t.Helper()
				cmd := exec.CommandContext(t.Context(), script, args...)
				cmd.Dir = repo
				cmd.Env = []string{"HOME=" + home, "PATH=" + hosts + ":" + prefix + "/bin", "XDG_CONFIG_HOME=" + home + "/first-" + host}
				out, err := cmd.CombinedOutput()
				if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != want || !json.Valid(out) {
					t.Fatalf("%v: %v %s", args, err, out)
				}
				return string(out)
			}
			// The run starts in the background; the installed binary saves the
			// summary, wait returns it.
			if got := call(0, "review", "task.md"); !strings.HasPrefix(got, `{"state":"started","request_id":"`) {
				t.Fatal(got)
			}
			if got := call(2, "wait", "30"); !strings.Contains(got, `"presets":["claude","codex","pair","delegate"]`) {
				t.Fatal(got)
			}
			call(0, "setup", host)
			if got := call(0, "dry-run", "task.md"); !strings.Contains(got, `"execution":"none"`) || !strings.Contains(got, `"channel":"host_command"`) || strings.Contains(got, "Check startup") {
				t.Fatal(got)
			}
		})
	}
	run(t, uninstall)
	run(t, uninstall)
	want := []string{
		"claude|plugin|marketplace|add|" + plugins + "/claude|--scope|user",
		"claude|plugin|install|taskcheck@taskcheck-local|--scope|user",
		"codex|plugin|marketplace|add|" + plugins + "/codex/taskcheck",
		"codex|plugin|add|taskcheck@taskcheck-local",
		"claude|plugin|marketplace|update|taskcheck-local",
		"claude|plugin|update|taskcheck@taskcheck-local|--scope|user",
		"codex|plugin|remove|taskcheck@taskcheck-local",
		"codex|plugin|add|taskcheck@taskcheck-local",
		"claude|plugin|uninstall|taskcheck@taskcheck-local|--scope|user|--keep-data",
		"claude|plugin|marketplace|remove|taskcheck-local|--scope|user",
		"codex|plugin|remove|taskcheck@taskcheck-local",
		"codex|plugin|marketplace|remove|taskcheck-local",
	}
	if got := string(read(t, home+"/calls")); got != strings.Join(want, "\n")+"\n" {
		t.Fatalf("unexpected host commands:\n%s", got)
	}
	absent(plugins)
	read(t, state)
	run(t, install, installDefault...)
	run(t, home+"/.local/bin/taskcheck", "--version")
	run(t, uninstall, "--purge-data")
	absent(home + "/.local/bin/taskcheck")
	absent(state)
	read(t, home+"/config/taskcheck/config.yaml")
}

// called reports whether the fake host log has a call of the named program;
// paths in arguments of other programs do not count.
func called(log, name string) bool {
	for line := range strings.Lines(log) {
		if strings.HasPrefix(line, name+"|") || strings.TrimSpace(line) == name {
			return true
		}
	}
	return false
}
