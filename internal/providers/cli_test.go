package providers_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/providers"
	"github.com/Shemistan/taskcheck/internal/providers/claudecode"
	"github.com/Shemistan/taskcheck/internal/providers/codex"
	"github.com/Shemistan/taskcheck/internal/runner"
)

type recording struct {
	driver                           providers.Driver
	raw, final                       []byte
	exit                             error
	commands                         []runner.Command
	authFail, broken, settingSources bool
}

func (r *recording) Execute(_ context.Context, cmd runner.Command) (runner.Output, error) {
	r.commands = append(r.commands, cmd)
	spec := r.driver.Spec()
	var text string
	switch {
	case slices.Equal(cmd.Args, []string{"--version"}):
		text = spec.Binary + " 1.2.3"
	case slices.Equal(cmd.Args, spec.Help):
		text = strings.Join(spec.Flags, " ") + " --model --bare"
		if r.settingSources {
			text += " " + strings.Join(spec.Optional, " ")
		}
	case slices.Equal(cmd.Args, spec.Login):
		if r.broken {
			return runner.Output{Stderr: []byte("Error: Operation not permitted")}, errors.New("exit 1")
		} else if r.authFail && spec.Binary == "claude" {
			return runner.Output{Stdout: []byte(`{"loggedIn":false,"authMethod":"none"}`)}, errors.New("exit 1")
		} else if r.authFail {
			return runner.Output{Stderr: []byte("Not logged in\n")}, errors.New("exit 1")
		} else if spec.Binary == "claude" {
			text = `{"loggedIn":true,"authMethod":"claude.ai"}`
		} else {
			text = "Logged in using ChatGPT"
		}
	default:
		if spec.Binary == "codex" {
			if err := os.WriteFile(filepath.Join(cmd.Dir, "final.json"), r.final, 0600); err != nil {
				return runner.Output{}, err
			}
		}
		return runner.Output{Stdout: r.raw}, r.exit
	}
	return runner.Output{Stdout: []byte(text)}, nil
}

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile("../../testdata/providers/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func client(t *testing.T, adapter string, proof func(*providers.Proof)) (*providers.CLI, *recording) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("PATH", dir)
	var d providers.Driver = claudecode.Adapter{}
	r := &recording{raw: fixture(t, "claude.json")}
	if adapter == "codex-cli" {
		d = codex.Adapter{}
		r.raw = fixture(t, "codex.jsonl")
		r.final = fixture(t, "final.json")
	}
	r.driver = d
	bin := []byte("synthetic binary")
	if err := os.WriteFile(filepath.Join(dir, d.Spec().Binary), bin, 0700); err != nil {
		t.Fatal(err)
	}
	c := config.Defaults()
	p := config.Profile{Adapter: adapter, Auth: "cli", Model: "default", Capabilities: []string{"text", "structured"}}
	record := providers.Proof{Adapter: adapter, Auth: p.Auth, Model: p.Model, Version: "1.2.3", Class: "isolated-text-v1", Binary: fmt.Sprintf("%x", sha256.Sum256(bin)), Positive: true, Stdin: true, Tools: []string{}, External: []string{}}
	if proof != nil {
		proof(&record)
	}
	p.Model, p.Auth = record.Model, record.Auth
	if p.Auth == "api" {
		p.APIKeyEnv = "EXPLICIT_KEY"
	}
	c.Profiles = map[string]config.Profile{"solo": p}
	c.Privacy.AllowedProfiles = []string{"solo"}
	data, _ := json.Marshal([]providers.Proof{record})
	base := filepath.Join(config.Dir(), "compatibility")
	if err := os.MkdirAll(base, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, record.Binary+".json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	return &providers.CLI{Config: c, Executor: r, Project: t.TempDir(), Drivers: map[string]providers.Driver{adapter: d}}, r
}

var request = providers.Invocation{Job: "J1", Profile: "solo", Purpose: "review", Role: "senior-developer", Data: json.RawMessage(`{"text":"synthetic"}`)}

func TestT12_CLIResults(t *testing.T) {
	for _, name := range []string{"claude-code", "codex-cli"} {
		t.Run(name, func(t *testing.T) {
			c, r := client(t, name, nil)
			out, err := c.Run(t.Context(), request)
			if err != nil || out.Tokens == nil || *out.Tokens != 105 || !json.Valid(out.Result) {
				t.Fatal(err, out)
			}
			good := *r
			if name == "claude-code" {
				// Claude Code 2.1.352 answers the schema through its own
				// structured output tool: the turn ends with tool_use.
				r.raw = bytes.ReplaceAll(r.raw, []byte(`"stop_reason":"end_turn"`), []byte(`"stop_reason":"tool_use","num_turns":2,"permission_denials":[]`))
				r.raw = bytes.Replace(r.raw, []byte(`"num_turns":1,`), nil, 1)
				if _, err := c.Run(t.Context(), request); err != nil {
					t.Fatal("structured output tool", err)
				}
				*r = good
				r.raw = bytes.ReplaceAll(r.raw, []byte(`"stop_reason":"end_turn"`), []byte(`"stop_reason":"tool_use","permission_denials":[{"tool_name":"Bash"}]`))
				if _, err := c.Run(t.Context(), request); err == nil {
					t.Fatal("accepted a denied tool request")
				}
				*r = good
				r.raw = bytes.ReplaceAll(r.raw, []byte("structured_output"), []byte("text"))
				r.raw = bytes.ReplaceAll(r.raw, []byte(`"stop_reason":"end_turn"`), []byte(`"stop_reason":"tool_use"`))
				if _, err := c.Run(t.Context(), request); err == nil {
					t.Fatal("accepted tool_use without a structured answer")
				}
			}
			for _, bad := range []string{"empty", "refusal", "broken", "exit", "job", "extra", "tool", "missing", "duplicate", "schema"} {
				*r = good
				body := &r.raw
				if name == "codex-cli" {
					body = &r.final
				}
				switch bad {
				case "empty":
					*body = nil
				case "refusal":
					if name == "codex-cli" {
						r.raw = bytes.ReplaceAll(r.raw, []byte("turn.completed"), []byte("turn.failed"))
					} else {
						r.raw = bytes.ReplaceAll(r.raw, []byte("end_turn"), []byte("refusal"))
					}
				case "broken":
					r.raw = []byte("{")
				case "exit":
					r.exit = errors.New("exit 1")
				case "job":
					*body = bytes.ReplaceAll(*body, []byte("J1"), []byte("J2"))
				case "extra":
					*body = append(bytes.Clone(*body), '{', '}')
				case "tool":
					if name == "codex-cli" {
						r.raw = bytes.ReplaceAll(r.raw, []byte("agent_message"), []byte("command_execution"))
					} else {
						r.raw = bytes.ReplaceAll(r.raw, []byte(`"num_turns":1`), []byte(`"tool_use":"bash"`))
					}
				case "missing":
					if name == "codex-cli" {
						r.raw = []byte("{\"type\":\"turn.started\"}\n")
					} else {
						r.raw = bytes.ReplaceAll(r.raw, []byte("structured_output"), []byte("text"))
					}
				case "duplicate":
					*body = bytes.ReplaceAll(*body, []byte(`"job_id":`), []byte(`"job_id":"bad","job_id":`))
				case "schema":
					*body = bytes.ReplaceAll(*body, []byte("limitations"), []byte("invented"))
				}
				if _, err := c.Run(t.Context(), request); err == nil {
					t.Errorf("accepted %s", bad)
				}
			}
		})
	}
}

func TestT13_BillingIsolation(t *testing.T) {
	for _, key := range []string{"ANTHROPIC_API_KEY", "OPENAI_API_KEY", "CODEX_API_KEY", "ANTHROPIC_AUTH_TOKEN", "EXPLICIT_KEY"} {
		t.Setenv(key, "canary")
	}
	for _, name := range []string{"claude-code", "codex-cli"} {
		for _, auth := range []string{"cli", "api"} {
			c, r := client(t, name, func(p *providers.Proof) {
				p.Auth = auth
				if auth == "api" {
					p.Model = "example-model"
				}
			})
			for range 2 {
				if _, err := c.Run(t.Context(), request); err != nil {
					t.Fatal(err)
				}
			}
			dirs := map[string]bool{}
			for _, cmd := range r.commands {
				keys := 0
				if len(cmd.Input) > 0 && auth == "api" {
					keys = 1
				}
				if !slices.Contains(cmd.Env, "TASKCHECK_CHILD=1") || strings.Count(strings.Join(cmd.Env, " "), "canary") != keys {
					t.Fatal("unexpected environment")
				}
				if _, err := os.Stat(cmd.Dir); !os.IsNotExist(err) {
					t.Fatal("temporary profile retained")
				}
				if len(cmd.Input) == 0 {
					continue
				}
				if dirs[cmd.Dir] || slices.Contains(cmd.Args, "--model") != (auth == "api") {
					t.Fatal("session/model")
				}
				dirs[cmd.Dir] = true
				if name == "claude-code" {
					i := slices.Index(cmd.Args, "--tools")
					if i < 0 || cmd.Args[i+1] != "" || slices.Contains(cmd.Args, "--bare") != (auth == "api") {
						t.Fatal("claude tools/auth")
					}
				} else if !slices.Contains(cmd.Args, "read-only") || !slices.Contains(cmd.Args, "features.shell_tool=false") || cmd.Args[len(cmd.Args)-1] != "-" {
					t.Fatal("codex restrictions")
				}
			}
			if len(dirs) != 2 {
				t.Fatal(dirs)
			}
		}
		c, r := client(t, name, nil)
		c.Config.Privacy.AllowedProfiles = nil
		if _, err := c.Run(t.Context(), request); err == nil || len(r.commands) > 0 {
			t.Fatal("implicit consent")
		}
		c.Config.Privacy.AllowedProfiles = []string{"solo"}
		r.authFail = true
		_, err := c.Run(t.Context(), request)
		var login *providers.LoginError
		want := map[string]string{"claude-code": "claude auth login", "codex-cli": "codex login"}[name]
		if !errors.Is(err, providers.ErrAuth) || !errors.As(err, &login) || login.Command != want || login.Client != providers.Client(name) ||
			!strings.Contains(err.Error(), login.Client) || !strings.Contains(err.Error(), want) {
			t.Fatal("auth mismatch", err)
		}
		for _, cmd := range r.commands {
			if len(cmd.Input) > 0 {
				t.Fatal("billable call without sign-in")
			}
		}
		// A client that cannot report its state is unavailable: signing in
		// again would not help, so no login command is offered.
		c, r = client(t, name, nil)
		r.broken = true
		if _, err := c.Run(t.Context(), request); errors.Is(err, providers.ErrAuth) || !errors.Is(err, providers.ErrIncompatible) {
			t.Fatal("broken status", err)
		}
	}
}
