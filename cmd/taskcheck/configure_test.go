package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Shemistan/taskcheck/internal/app"
	"github.com/Shemistan/taskcheck/internal/checks"
	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/report"
	"github.com/Shemistan/taskcheck/internal/source"
	"github.com/Shemistan/taskcheck/schemas/v1"
)

func TestT15_HostPresets(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("CI", "")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	f := fixture{proc: &spy{}}
	for _, want := range [][]string{{}, {"claude"}, {"claude", "codex", "pair", "delegate"}, {"codex"}} {
		for _, name := range []string{"claude", "codex"} {
			path := filepath.Join(dir, name)
			if slices.Contains(want, name) {
				if err := os.WriteFile(path, []byte("fake"), 0700); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
		}
		for _, action := range []string{"plan", "review"} {
			var v struct {
				State   string
				Presets []string
			}
			raw := f.call(t, 2, &v, action, "--task", "missing", "--format", "host-summary")
			if err := schemas.Validate("host_summary", raw); err != nil {
				t.Fatal(err)
			}
			if v.State != "setup_required" || v.Presets == nil || !slices.Equal(v.Presets, want) {
				t.Fatal(v, want)
			}
		}
		if len(want) < 2 {
			f.call(t, 2, nil, "configure", "--preset", "pair", "--non-interactive")
			continue
		}
		for _, name := range want {
			t.Run(name, func(t *testing.T) {
				t.Setenv("XDG_CONFIG_HOME", t.TempDir())
				args := []string{"configure", "--preset", name, "--non-interactive", "--format", "host-summary"}
				for range 2 {
					if got := string(f.call(t, 0, nil, args...)); got != "{\"state\":\"configured\",\"exit_code\":0}\n" {
						t.Fatal(got)
					}
				}
				path := filepath.Join(config.Dir(), "config.yaml")
				fi, err := os.Stat(path)
				if err != nil || fi.Mode().Perm() != 0600 {
					t.Fatal(fi, err)
				}
				c, err := config.Load(t.Context(), "", true)
				if err != nil {
					t.Fatal(err)
				}
				o := c.Orchestration
				if c.Checks.Mode != "auto" || c.Privacy.HostOutput != "summary" || c.Limits.CostPolicy != "observe" || o.Orchestrator != o.Extractor {
					t.Fatal(c)
				}
				for _, p := range c.Profiles {
					if p.Auth != "cli" || p.Model != "default" {
						t.Fatal(p)
					}
				}
				switch name {
				case "claude", "codex":
					if len(c.Profiles) != 1 || !strings.HasPrefix(c.Profiles["solo"].Adapter, name) || o.Orchestrator != "solo" || !slices.Equal(o.Reviewers, []string{"solo"}) {
						t.Fatal(o)
					}
				case "pair":
					if o.Orchestrator != "claude" || o.Auditor != "codex" || o.Mode != "matrix" || c.Limits.Parallel != 2 || !slices.Equal(o.Reviewers, []string{"claude", "codex"}) {
						t.Fatal(o)
					}
				case "delegate":
					if o.Orchestrator != "claude" || !slices.Equal(o.Reviewers, []string{"codex"}) {
						t.Fatal(o)
					}
				}
				write(t, path, []byte("owner config"))
				f.call(t, 2, nil, args...)
				if string(read(t, path)) != "owner config" {
					t.Fatal("replaced unreadable owner config")
				}
			})
		}
	}
}

// setup PRESET on an existing configuration switches the way of checking
// and leaves every other setting of the owner as it was.
func TestSetupSwitchesPreset(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("CI", "")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, name := range []string{"claude", "codex"} {
		write(t, filepath.Join(dir, name), []byte("fake"))
		if err := os.Chmod(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	f := fixture{proc: &spy{}}
	setup := func(name string, extra ...string) config.Config {
		t.Helper()
		args := append([]string{"configure", "--preset", name, "--non-interactive", "--format", "host-summary"}, extra...)
		if got := string(f.call(t, 0, nil, args...)); got != "{\"state\":\"configured\",\"exit_code\":0}\n" {
			t.Fatal(got)
		}
		c, err := config.Load(t.Context(), "", true)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	setup("pair")
	path := filepath.Join(config.Dir(), "config.yaml")
	// The owner's own edits: a comment, a longer timeout, a narrower check list.
	data := strings.Replace(string(read(t, path)), "run_timeout: 20m", "run_timeout: 45m # owner", 1)
	data = strings.Replace(data, "        - csv-authorized\n", "", 1)
	if !strings.Contains(data, "45m # owner") {
		t.Fatal("fixture: run_timeout not found")
	}
	write(t, path, []byte(data))
	keep := func(c config.Config) {
		t.Helper()
		if c.Limits.RunTimeout != "45m" || slices.Contains(c.Checks.Allowed, "csv-authorized") || !strings.Contains(string(read(t, path)), "# owner") {
			t.Fatal("owner settings lost", c.Limits, c.Checks.Allowed)
		}
		if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0600 {
			t.Fatal(fi, err)
		}
	}
	c := setup("claude")
	keep(c)
	if len(c.Profiles) != 1 || c.Profiles["solo"].Adapter != "claude-code" || !slices.Equal(c.Privacy.AllowedProfiles, []string{"solo"}) ||
		c.Orchestration.Orchestrator != "solo" || !slices.Equal(c.Orchestration.Reviewers, []string{"solo"}) || c.Orchestration.Mode == "matrix" {
		t.Fatal(c.Profiles, c.Orchestration)
	}
	// The dedicated profile is chosen explicitly and survives a later switch.
	c = setup("pair", "--login", "clean")
	keep(c)
	if !slices.Equal(c.Orchestration.Reviewers, []string{"claude", "codex"}) || c.Orchestration.Mode != "matrix" || c.Limits.Parallel != 2 || c.Limits.MaxCalls < 24 ||
		c.Profiles["claude"].Login != "clean" || c.Profiles["codex"].Login != "clean" {
		t.Fatal(c.Profiles, c.Orchestration, c.Limits)
	}
	c = setup("delegate")
	if c.Profiles["codex"].Login != "clean" || !slices.Equal(c.Orchestration.Reviewers, []string{"codex"}) {
		t.Fatal(c.Profiles, c.Orchestration)
	}
	c = setup("pair", "--login", "owner")
	keep(c)
	if c.Profiles["claude"].Login != "" || c.Profiles["codex"].Login != "" {
		t.Fatal("owner sign-in is the default and needs no field", c.Profiles)
	}
	before := string(read(t, path))
	setup("pair")
	if string(read(t, path)) != before {
		t.Fatal("repeated setup changed the file")
	}
	f.call(t, 2, nil, "configure", "--preset", "pair", "--login", "other", "--non-interactive", "--format", "host-summary")
}

func TestT24_AutoChecks(t *testing.T) {
	for _, available := range []bool{true, false} {
		req := app.Request{Config: config.Defaults()}
		req.Config.Checks.Mode = "auto"
		req.Config.Checks.Engine.Socket = "/example.sock"
		resolveChecks(t.Context(), &req, app.Execution{Open: func(_ context.Context, socket string) (checks.Runner, error) {
			if socket != "/example.sock" {
				t.Fatal(socket)
			}
			if available {
				return checks.Runner{Engine: &replayEngine{}}, nil
			}
			return checks.Runner{}, errors.New("offline")
		}})
		if available && (req.Config.Checks.Mode != "sandbox" || len(req.Gaps) != 0) || !available && (req.Config.Checks.Mode != "off" || len(req.Gaps) != 1 || req.Gaps[0].Code != "isolation_unavailable") {
			t.Fatal(req.Config.Checks, req.Gaps)
		}
	}
}

func TestT58_HostCommand(t *testing.T) {
	for _, stdin := range []bool{false, true} {
		f, p, args := modelFixture(t)
		t.Setenv("HOME", t.TempDir())
		t.Setenv("CODEX_HOME", t.TempDir())
		t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
		t.Setenv("CI", "")
		p.ownerOnly = true
		text := string(read(t, f.task)) + "\n"
		write(t, f.task, []byte(text))
		if stdin {
			args[slices.Index(args, f.task)] = "-"
		}
		args = append(args, "--format", "host-summary", "--task-authority", "host")
		var out bytes.Buffer
		code := run(t.Context(), args, strings.NewReader(text), &out, io.Discard, p)
		var v report.Summary
		if code != 20 || json.Unmarshal(out.Bytes(), &v) != nil || v.Authority != "owner_input" || v.Channel != "host_command" || v.TaskSHA256 != source.Hash(text) || v.ModelIsolation != "owner_profile" || v.Freshness != "current" {
			t.Fatalf("code=%d %s", code, out.String())
		}
		var r domain.Report
		f.call(t, 0, &r, "report", v.Run)
		if len(r.Jobs) == 0 || r.Jobs[0].ModelIsolation != "owner_profile" || !strings.Contains(report.Markdown(r), "model_isolation=owner_profile") {
			t.Fatal(r.Jobs)
		}
		var next report.Summary
		f.call(t, 20, &next, "recheck", v.Run, "--format", "host-summary")
		if next.TaskSHA256 != v.TaskSHA256 || next.Authority != v.Authority {
			t.Fatal(next)
		}
		if !stdin {
			write(t, f.task, []byte("changed"))
			f.call(t, 2, nil, "recheck", v.Run, "--format", "host-summary")
			t.Setenv("CI", "1")
			args[slices.Index(args, "original")] = "ci-run"
			f.call(t, 20, &next, args...)
			f.call(t, 0, &r, "report", next.Run)
			if r.Sources[0].Authority != "approved_revision" {
				t.Fatal(r.Sources)
			}
		}
	}
}
