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
			transport := &contextProbe{recording: r, bin: bin, original: original, test: test, stdin: stdin, global: global}
			c.Executor = transport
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
