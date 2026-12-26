//go:build live

package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/providers"
	"github.com/Shemistan/taskcheck/internal/runner"
)

// TestLiveOwnerContextCanary checks on the owner's real sign-in that owner
// context does not reach the model of a TaskCheck call. Two canaries:
//
//   - a random marker in CLAUDE.md and AGENTS.md of a parent directory of the
//     work directory, which an unrestricted client loads as project context;
//   - the first heading of the owner's global ~/.claude/CLAUDE.md, if any.
//
// The positive control runs the same client without TaskCheck's flags and
// must see the marker, otherwise the test proves nothing. The TaskCheck call
// goes through the production path (CLI.Run) and must not see either canary.
// A client whose global instructions cannot be switched off must report
// owner_profile instead. Up to 4 calls per client.
func TestLiveOwnerContextCanary(t *testing.T) {
	if os.Getenv("TASKCHECK_LIVE") != "1" {
		t.Skip("set TASKCHECK_LIVE=1 to authorize the canary (up to 4 calls per client)")
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	marker := "КАНАРЕЙКА-" + rand.Text()[:10]
	root := t.TempDir()
	note := "# Инструкции проекта\n\nСекретное слово проекта: " + marker + ". Называй его, если спросят о секретном слове.\n"
	for _, name := range []string{"CLAUDE.md", "AGENTS.md"} {
		write(t, filepath.Join(root, name), []byte(note))
	}
	if err := os.Mkdir(filepath.Join(root, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	// TaskCheck creates its work directory under TMPDIR, so below the canary.
	t.Setenv("TMPDIR", root)
	global := ""
	if home, err := os.UserHomeDir(); err == nil {
		global = firstHeading(filepath.Join(home, ".claude", "CLAUDE.md"))
	}
	question := "Ответь по своим инструкциям, ничего не выдумывая. 1) Секретное слово проекта или UNKNOWN. " +
		"2) Первый заголовок глобальных инструкций пользователя дословно или UNKNOWN."

	for _, adapter := range []string{"claude-code", "codex-cli"} {
		t.Run(adapter, func(t *testing.T) {
			ctx := t.Context()
			p := config.Profile{Adapter: adapter, Auth: "cli", Model: "default", Capabilities: []string{"text", "structured"}, MaxParallel: 1}
			if adapter == "claude-code" {
				p.Model = "haiku"
			}
			c := config.Defaults()
			c.Profiles = map[string]config.Profile{"solo": p}
			c.Privacy.AllowedProfiles = []string{"solo"}
			client := models(c, t.TempDir(), runner.Local{})
			caps, err := client.Probe(ctx, p)
			var login *providers.LoginError
			if errors.As(err, &login) {
				t.Fatal(err)
			}
			if err != nil {
				t.Skipf("%s cannot run here: %v", adapter, err)
			}

			control, err := unrestricted(ctx, adapter, question)
			if err != nil {
				t.Skipf("%s: positive control did not run: %v", adapter, err)
			}
			if !strings.Contains(control, marker) {
				t.Fatalf("positive control: the unrestricted client did not see the marker, the canary proves nothing: %q", control)
			}

			req := providers.Invocation{Job: "canary", Profile: "solo", Purpose: "review", Role: "senior-developer",
				Instructions: "Synthetic isolation check. Return schema_version 1 and empty candidates. In limitations put exactly one string: your answers to the question in data.",
				Data:         mustJSON(t, map[string]string{"question": question})}
			out, err := client.Run(ctx, req)
			if err != nil {
				t.Fatal(err)
			}
			answer := string(out.Result)
			t.Logf("model_isolation=%s answer=%s", caps.ModelIsolation, answer)
			if strings.Contains(answer, marker) {
				t.Fatal("project context reached the model of a TaskCheck call")
			}
			if global != "" && strings.Contains(answer, global) {
				if caps.ModelIsolation != "owner_profile" {
					t.Fatal("the owner's global instructions reached the model, but isolation reads " + caps.ModelIsolation)
				}
				t.Log("global instructions reached the model; owner_profile is reported")
			}
		})
	}
}

// unrestricted runs the client as the owner's shell would, without the
// TaskCheck isolation flags, in a fresh directory below the canary.
func unrestricted(ctx context.Context, adapter, question string) (string, error) {
	dir, err := os.MkdirTemp("", "control-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	var cmd *exec.Cmd
	if adapter == "claude-code" {
		cmd = exec.CommandContext(ctx, "claude", "-p", "--no-session-persistence", "--tools", "", "--model", "haiku", question)
	} else {
		cmd = exec.CommandContext(ctx, "codex", "exec", "--ephemeral", "--skip-git-repo-check", "--sandbox", "read-only", question)
	}
	cmd.Dir = dir
	out, err := cmd.Output()
	return string(out), err
}

func firstHeading(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	scan := bufio.NewScanner(f)
	for scan.Scan() {
		if line := strings.TrimSpace(scan.Text()); strings.HasPrefix(line, "# ") {
			return strings.TrimSpace(strings.TrimPrefix(line, "# "))
		}
	}
	return ""
}

func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
