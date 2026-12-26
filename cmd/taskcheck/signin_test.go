package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/providers"
	"github.com/Shemistan/taskcheck/schemas/v1"
)

// signedOut fails the probe of the listed adapters as a missing sign-in and
// counts every call, so a test can prove no model call followed.
type signedOut struct {
	adapters map[string]bool
	probes   []string
	runs     int
}

func (s *signedOut) Probe(_ context.Context, p config.Profile) (providers.Capabilities, error) {
	s.probes = append(s.probes, p.Adapter)
	if s.adapters[p.Adapter] {
		return providers.Capabilities{}, &providers.LoginError{Client: providers.Client(p.Adapter), Command: providers.LoginCommand(p)}
	}
	return providers.Capabilities{Text: true, Structured: true, ModelIsolation: "client_flags"}, nil
}
func (s *signedOut) Run(context.Context, providers.Invocation) (providers.Completion, error) {
	s.runs++
	return providers.Completion{}, errors.New("unexpected billable call")
}

func pairConfig(t *testing.T) config.Config {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	data, err := preset("pair")
	if err != nil {
		t.Fatal(err)
	}
	c, err := config.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestPreflightSignIn(t *testing.T) {
	c := pairConfig(t)
	// A reviewer that is signed out fails the run before any billable call,
	// even though planning itself only needs the orchestrator.
	p := &signedOut{adapters: map[string]bool{"codex-cli": true}}
	code, err := preflight(t.Context(), c, p, false)
	var login *providers.LoginError
	if code != 3 || !errors.As(err, &login) || login.Client != "codex" || login.Command != "codex login" || p.runs != 0 {
		t.Fatal(code, err, p.runs)
	}
	// Both signed out: one error with both commands, each client once.
	p = &signedOut{adapters: map[string]bool{"codex-cli": true, "claude-code": true}}
	_, err = preflight(t.Context(), c, p, false)
	if !errors.As(err, &login) || login.Client != "claude,codex" || login.Command != "claude auth login; codex login" {
		t.Fatal(err)
	}
	// Signed in: the checks pass without a model call.
	p = &signedOut{}
	if code, err := preflight(t.Context(), c, p, false); code != 0 || err != nil || p.runs != 0 {
		t.Fatal(code, err)
	}
}

func TestHostErrorLogin(t *testing.T) {
	login := &providers.LoginError{Client: "codex", Command: "codex login"}
	line := hostError(fmt.Errorf("preflight: %w", login), 3)
	if line != `{"reason":"auth_required","client":"codex","login_command":"codex login","exit_code":3}` {
		t.Fatal(line)
	}
	clean := &providers.LoginError{Client: "claude", Command: `CLAUDE_CONFIG_DIR="/Users/o/.config/taskcheck/cli-home/claude-code" claude auth login`}
	var v map[string]any
	if err := json.Unmarshal([]byte(hostError(clean, 3)), &v); err != nil || v["login_command"] != clean.Command {
		t.Fatal(err, v)
	}
	// Anything that is not a fixed client and command stays a bare reason.
	odd := &providers.LoginError{Client: "codex", Command: "codex login\n$(rm -rf ~)"}
	if line := hostError(odd, 3); line != `{"reason":"auth_required","exit_code":3}` {
		t.Fatal(line)
	}
	if line := hostError(errors.New("/secret/path"), 4); strings.Contains(line, "secret") {
		t.Fatal(line)
	}
	if err := schemas.Validate("host_summary", []byte(hostError(login, 3))); err != nil {
		t.Fatal(err)
	}
}
