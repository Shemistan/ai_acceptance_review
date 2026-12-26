package providers_test

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Shemistan/taskcheck/internal/providers"
	"github.com/Shemistan/taskcheck/internal/runner"
)

func TestT43_CodexContext(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "codex")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", bin, "../../testdata/providers/context.go")
	build.Env = append(os.Environ(), "GOPROXY=off", "GOTOOLCHAIN=local", "GOFLAGS=-mod=readonly")
	if data, err := build.CombinedOutput(); err != nil {
		t.Fatal(err, string(data))
	}
	stdin, global := rand.Text(), rand.Text()
	original := t.TempDir()
	t.Setenv("CODEX_HOME", original)
	for _, file := range []string{"AGENTS.md", "AGENTS.override.md", "sessions/neighbor", "other.png", "connector"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(original, file)), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(original, file), []byte(global), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, test := range []string{"positive", "clean", "tools", "image", "connector"} {
		t.Run(test, func(t *testing.T) {
			c, r := client(t, "codex-cli", nil)
			// The strict mode is the dedicated profile, chosen explicitly.
			p := c.Config.Profiles["solo"]
			p.Login = providers.LoginClean
			c.Config.Profiles["solo"] = p
			transport := &contextProbe{recording: r, bin: bin, original: original, test: test, stdin: stdin, global: global}
			c.Executor = transport
			caps, err := c.Probe(t.Context(), c.Config.Profiles["solo"])
			if err != nil || caps.ModelIsolation != "clean_profile" {
				t.Fatal(caps, err)
			}
			inv := request
			inv.Purpose, inv.Role = "extract", "requirements-extractor"
			inv.Data, _ = json.Marshal(map[string]string{"synthetic": stdin})
			if _, err := c.Run(t.Context(), inv); err == nil {
				t.Fatal("a context inspection is not a successful response")
			}
			observation := transport.observed
			if !observation.Stdin {
				t.Fatal("stdin marker missing")
			}
			if test == "positive" && len(observation.External) != 5 || test == "clean" && (len(observation.External) != 0 || len(observation.Tools) != 0) || test == "tools" && !slices.Contains(observation.Tools, "view_image") || (test == "image" || test == "connector") && len(observation.External) != 1 {
				t.Fatal(observation)
			}
		})
	}
}

// Replace only the executable at the process boundary. Exercise the actual
// adapter's environment, argv, isolation, schema generation and payload.
type contextProbe struct {
	*recording
	bin, original, test, stdin, global string
	observed                           providers.Proof
}

func (p *contextProbe) Execute(ctx context.Context, cmd runner.Command) (runner.Output, error) {
	if len(cmd.Input) == 0 {
		return p.recording.Execute(ctx, cmd)
	}
	cmd.Path = p.bin
	var home string
	for i, v := range cmd.Env {
		if strings.HasPrefix(v, "CODEX_HOME=") {
			home = strings.TrimPrefix(v, "CODEX_HOME=")
			if p.test == "positive" {
				cmd.Env[i] = "CODEX_HOME=" + p.original
			}
		}
	}
	if home == "" || home == p.original || !filepath.IsAbs(home) {
		return runner.Output{}, errors.New("missing isolation")
	}
	switch p.test {
	case "tools":
		i := slices.Index(cmd.Args, "features.view_image=false")
		if i > 0 {
			cmd.Args = slices.Delete(cmd.Args, i-1, i+1)
		}
	case "image", "connector":
		name := "other.png"
		if p.test == "connector" {
			name = p.test
		}
		if err := os.WriteFile(filepath.Join(home, name), []byte(p.global), 0600); err != nil {
			return runner.Output{}, err
		}
	}
	cmd.Env = append(cmd.Env, "STDIN_MARK="+p.stdin, "CONTEXT_MARK="+p.global)
	out, err := (runner.Local{}).Execute(ctx, cmd)
	if err != nil {
		return out, err
	}
	return out, json.Unmarshal(out.Stdout, &p.observed)
}

func TestT65_ContextProbe(t *testing.T) {
	for _, change := range []func(*providers.Proof){
		func(p *providers.Proof) { p.Positive = false },
		func(p *providers.Proof) { p.Stdin = false },
		func(p *providers.Proof) { p.Tools = nil },
		func(p *providers.Proof) { p.Tools = []string{"request_user_input"} },
		func(p *providers.Proof) { p.External = []string{"AGENTS.override.md"} },
		func(p *providers.Proof) { p.Version = "1.2.4" },
		func(p *providers.Proof) { p.Class = "unknown" },
		func(p *providers.Proof) { p.Binary = "unknown" },
	} {
		c, r := client(t, "codex-cli", change)
		if _, err := c.Run(t.Context(), request); !errors.Is(err, providers.ErrIncompatible) {
			t.Fatal(err)
		}
		for _, cmd := range r.commands {
			if len(cmd.Input) > 0 {
				t.Fatal("sent data before admission")
			}
		}
	}
}

// The owner's sign-in is the default. Owner context is switched off by
// client flags; whatever they cannot switch off is reported, not hidden.
func TestT43_OwnerProfile(t *testing.T) {
	for _, name := range []string{"codex-cli", "claude-code"} {
		for _, flag := range []bool{true, false} {
			c, r := client(t, name, nil)
			t.Setenv("XDG_CONFIG_HOME", t.TempDir()) // Fresh installation, no proof.
			t.Setenv("HOME", t.TempDir())
			t.Setenv("USER", "owner")
			t.Setenv("CODEX_HOME", t.TempDir())
			t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
			t.Setenv("ANTHROPIC_API_KEY", "owner-secret")
			t.Setenv("HTTPS_PROXY", "http://127.0.0.1:9")
			r.settingSources = flag
			want := "client_flags"
			if name == "claude-code" && !flag {
				want = "owner_profile" // Help lacks the flags that keep owner settings out.
			}
			if name == "codex-cli" && !flag {
				// Global instructions in CODEX_HOME reach the model whatever the flags.
				if err := os.WriteFile(filepath.Join(os.Getenv("CODEX_HOME"), "AGENTS.md"), []byte("owner"), 0600); err != nil {
					t.Fatal(err)
				}
				want = "owner_profile"
			}
			caps, err := c.Probe(t.Context(), c.Config.Profiles["solo"])
			if err != nil || caps.ModelIsolation != want {
				t.Fatal(name, flag, caps, err)
			}
			if _, err := c.Run(t.Context(), request); err != nil {
				t.Fatal(err)
			}
			if len(r.commands) != 4 {
				t.Fatal("one login probe in the owner's profile, then the call", len(r.commands))
			}
			for _, cmd := range r.commands {
				for _, key := range []string{"HOME", "USER", "LOGNAME", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "HTTPS_PROXY"} {
					value := os.Getenv(key)
					if key == "LOGNAME" {
						value = "owner"
					}
					if !slices.Contains(cmd.Env, key+"="+value) {
						t.Fatal("lost owner setting", key)
					}
				}
				if strings.Contains(strings.Join(cmd.Env, " "), "owner-secret") {
					t.Fatal("inherited API key")
				}
				if strings.HasPrefix(cmd.Dir, os.Getenv("HOME")) || !strings.HasPrefix(cmd.Dir, os.TempDir()) {
					t.Fatal("work directory must be a fresh temporary one", cmd.Dir)
				}
			}
			args := r.commands[3].Args
			idx := slices.Index(args, "--setting-sources")
			if (idx >= 0) != (name == "claude-code" && flag) || idx >= 0 && (idx+1 >= len(args) || args[idx+1] != "") ||
				slices.Contains(args, "--safe-mode") != (name == "claude-code" && flag) {
				t.Fatal("isolation flags detection", args)
			}
			if name == "claude-code" && (!slices.Contains(args, "--restricted") || !slices.Contains(args, "--strict-mcp-config") || !slices.Contains(args, "--no-session-persistence")) {
				t.Fatal("lost Claude isolation")
			}
			if name == "codex-cli" {
				for _, arg := range []string{"--ignore-user-config", "--ephemeral", "read-only", "project_doc_max_bytes=0", "features.memories=false", "skills.include_instructions=false"} {
					if !slices.Contains(args, arg) {
						t.Fatal("lost Codex isolation", arg)
					}
				}
			}
		}
	}
}
