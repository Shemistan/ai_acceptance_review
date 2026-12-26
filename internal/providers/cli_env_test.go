package providers

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Shemistan/taskcheck/internal/config"
)

// The environment of every mode: what reaches the client, and what never does.
func TestCommandEnvironment(t *testing.T) {
	home, codexHome, claudeHome := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USER", "owner")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("CODEX_HOME", codexHome)
	t.Setenv("CLAUDE_CONFIG_DIR", claudeHome)
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:9")
	t.Setenv("ANTHROPIC_API_KEY", "owner-secret")
	t.Setenv("OPENAI_API_KEY", "owner-secret")
	t.Setenv("GH_TOKEN", "owner-secret")
	c := &CLI{Config: config.Defaults(), Project: t.TempDir()}
	clean, err := CLIHome("codex-cli")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		mode    string
		want    []string
		missing []string
	}{
		{LoginOwner, []string{"HOME=" + home, "USER=owner", "LOGNAME=owner", "CODEX_HOME=" + codexHome, "CLAUDE_CONFIG_DIR=" + claudeHome}, nil},
		{LoginClean, []string{"HOME=" + home, "USER=owner", "CODEX_HOME=" + clean, "CLAUDE_CONFIG_DIR=" + clean}, []string{"CODEX_HOME=" + codexHome}},
		{loginAPI, nil, []string{"HOME=" + home, "USER=owner", "CODEX_HOME=" + codexHome}},
	} {
		t.Run(test.mode, func(t *testing.T) {
			cmd, cleanup, err := c.command("/usr/bin/true", config.Profile{Adapter: "codex-cli", Auth: "cli"}, test.mode)
			if err != nil {
				t.Fatal(err)
			}
			defer cleanup()
			env := strings.Join(cmd.Env, "\n")
			for _, kv := range append(test.want, "PATH=/usr/bin:/bin", "TASKCHECK_CHILD=1", "TMPDIR="+cmd.Dir, "HTTPS_PROXY=http://127.0.0.1:9") {
				if !slices.Contains(cmd.Env, kv) {
					t.Fatal("missing", kv, env)
				}
			}
			for _, kv := range test.missing {
				if slices.Contains(cmd.Env, kv) {
					t.Fatal("unexpected", kv)
				}
			}
			if strings.Contains(env, "owner-secret") {
				t.Fatal("secret leaked into the client environment")
			}
			if entries, err := os.ReadDir(cmd.Dir); err != nil || len(entries) > 1 || !filepath.IsAbs(cmd.Dir) || strings.HasPrefix(cmd.Dir, c.Project) {
				t.Fatal("work directory must be empty, temporary and outside the project", cmd.Dir, entries, err)
			}
		})
	}
	if _, _, err := c.command("/usr/bin/true", config.Profile{}, "other"); err == nil {
		t.Fatal("unknown mode accepted")
	}
	// A client profile inside the project is never used.
	t.Setenv("CODEX_HOME", c.Project)
	if _, _, err := c.command("/usr/bin/true", config.Profile{Adapter: "codex-cli", Auth: "cli"}, LoginOwner); err == nil {
		t.Fatal("client profile inside the project")
	}
}

func TestLoginCommand(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, test := range []struct {
		p    config.Profile
		want string
	}{
		{config.Profile{Adapter: "claude-code", Auth: "cli"}, "claude auth login"},
		{config.Profile{Adapter: "codex-cli", Auth: "cli", Login: LoginOwner}, "codex login"},
		{config.Profile{Adapter: "codex-cli", Auth: "cli", Login: LoginClean}, "CODEX_HOME=\"" + filepath.Join(config.Dir(), "cli-home", "codex-cli") + "\" codex login"},
		{config.Profile{Adapter: "claude-code", Auth: "cli", Login: LoginClean}, "CLAUDE_CONFIG_DIR=\"" + filepath.Join(config.Dir(), "cli-home", "claude-code") + "\" claude auth login"},
	} {
		if got := LoginCommand(test.p); got != test.want {
			t.Fatalf("%+v: %q, want %q", test.p, got, test.want)
		}
	}
}
