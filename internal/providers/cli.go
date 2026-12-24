package providers

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/policy"
	"github.com/Shemistan/taskcheck/internal/runner"
	"github.com/Shemistan/taskcheck/schemas/v1"
)

// Driver implements the installed client's wire format. Admission, data
// limits, the fresh session and the job binding are common to both clients.
type Driver interface {
	Spec() Specification
	LoggedIn(runner.Output) bool
	Args(config.Profile, string, []byte) ([]string, error)
	Parse([]byte, string, int) (Completion, error)
}
type Specification struct {
	Binary, Key        string
	Help, Login, Flags []string
}

type CLI struct {
	Config   config.Config
	Project  string
	Executor runner.Executor
	Drivers  map[string]Driver
	mu       sync.Mutex
	checked  map[string]admission
}

type admission struct {
	path, digest, version, isolation string
	settingSources                   bool
	err                              error
}

// Proof is a versioned observation by the owner of the actual client
// transport, not a claim made by the model or settings in the candidate.
type Proof struct {
	Adapter  string   `json:"adapter"`
	Version  string   `json:"version"`
	Binary   string   `json:"binary_sha256"`
	Model    string   `json:"model"`
	Auth     string   `json:"auth"`
	Class    string   `json:"class"`
	Positive bool     `json:"positive_control"`
	Stdin    bool     `json:"stdin"`
	Tools    []string `json:"tools"`
	External []string `json:"external_sources"`
}

func (p Proof) Compatible(profile config.Profile, version, digest string) bool {
	return p.Adapter == profile.Adapter && p.Auth == profile.Auth && p.Model == profile.Model &&
		p.Version == version && p.Binary == digest && p.Class == "isolated-text-v1" &&
		p.Positive && p.Stdin && p.Tools != nil && len(p.Tools) == 0 && p.External != nil && len(p.External) == 0
}

func binaryHash(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

// Every probe and model call starts outside the project with an allowlisted
// environment. Only the owner fallback needs the real HOME.
func (c *CLI) command(path string, p config.Profile, isolation string) (runner.Command, func(), error) {
	var zero runner.Command
	dir, err := os.MkdirTemp("", "taskcheck-model-*")
	if err != nil {
		return zero, nil, err
	}
	cleanup := func() { os.RemoveAll(dir) }
	if !runner.Outside(c.Project, dir) {
		cleanup()
		return zero, nil, ErrIncompatible
	}
	home := filepath.Join(dir, "home")
	if err = os.Mkdir(home, 0700); err != nil {
		cleanup()
		return zero, nil, err
	}
	env := []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "TASKCHECK_CHILD=1", "TMPDIR=" + dir,
		"DISABLE_TELEMETRY=1", "DISABLE_AUTOUPDATER=1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1"}
	if isolation == "owner_profile" {
		home, err = os.UserHomeDir()
		if err != nil || !runner.Outside(c.Project, home) {
			cleanup()
			return zero, nil, ErrAuth
		}
		env = append(env, "HOME="+home)
		for _, key := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME"} {
			if dir, ok := os.LookupEnv(key); ok {
				if dir != "" && !runner.Outside(c.Project, dir) {
					cleanup()
					return zero, nil, ErrAuth
				}
				env = append(env, key+"="+dir)
			}
		}
	} else {
		profile := home
		if isolation == "clean_profile" {
			if profile, err = CLIHome(p.Adapter); err != nil || !runner.Outside(c.Project, profile) {
				cleanup()
				return zero, nil, errors.Join(ErrAuth, err)
			}
		}
		env = append(env, "HOME="+home, "CODEX_HOME="+profile, "CLAUDE_CONFIG_DIR="+profile)
	}
	if os.Getenv("CLAUDECODE") != "" {
		env = append(env, "CLAUDECODE=1")
	}
	return runner.Command{Path: path, Dir: dir, Env: env, Limit: c.Config.Limits.OutputBytes}, cleanup, nil
}

var versionPattern = regexp.MustCompile(`\b[0-9]+\.[0-9]+\.[0-9]+(?:-[A-Za-z0-9.-]+)?\b`)

func (c *CLI) inspect(ctx context.Context, p config.Profile) (a admission) {
	a.err = ErrIncompatible
	d := c.Drivers[p.Adapter]
	if d == nil {
		a.err = ErrUnsupported
		return
	}
	if c.Executor == nil || c.Config.Privacy.Models == "local_only" || c.Config.Privacy.Network == "offline" ||
		!slices.Contains(p.Capabilities, "text") || !slices.Contains(p.Capabilities, "structured") ||
		(p.Auth != "cli" && p.Auth != "api") || strings.HasPrefix(p.Model, "-") || strings.ContainsAny(p.Model, "\x00\r\n") {
		return
	}
	spec := d.Spec()
	path, err := runner.TrustedBinary(c.Project, spec.Binary)
	if err != nil {
		a.err = err
		return
	}
	a.path = path
	if a.digest, err = binaryHash(path); err != nil {
		return
	}
	a.isolation = "api"
	if p.Auth == "cli" {
		a.isolation = "clean_profile"
	}
	cmd, cleanup, err := c.command(path, p, a.isolation)
	if err != nil {
		a.err = err
		return
	}
	defer cleanup()
	cmd.Limit = 256 << 10
	child, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	probe := func(args ...string) (runner.Output, error) {
		cmd.Args = args
		return c.Executor.Execute(child, cmd)
	}
	out, err := probe("--version")
	if err != nil {
		return
	}
	a.version = versionPattern.FindString(string(out.Stdout))
	if a.version == "" {
		return
	}
	out, err = probe(spec.Help...)
	if err != nil {
		return
	}
	flags := slices.Clone(spec.Flags)
	if p.Model != "default" {
		flags = append(flags, "--model")
	}
	if p.Auth == "api" && p.Adapter == "claude-code" {
		flags = append(flags, "--bare")
	}
	supported := func(flag string) bool {
		return regexp.MustCompile("(^|[^a-zA-Z0-9-])" + regexp.QuoteMeta(flag) + "([^a-zA-Z0-9-]|$)").Match(out.Stdout)
	}
	a.settingSources = p.Adapter == "claude-code" && supported("--setting-sources")
	for _, flag := range flags {
		if !supported(flag) {
			return
		}
	}
	if p.Auth == "api" && os.Getenv(p.APIKeyEnv) == "" {
		a.err = ErrAuth
		return
	}
	if p.Auth == "cli" {
		out, err = probe(spec.Login...)
		if err != nil || !d.LoggedIn(out) {
			a.isolation = "owner_profile"
			cmd, cleanup, err = c.command(path, p, a.isolation)
			if err != nil {
				a.err = err
				return
			}
			defer cleanup()
			cmd.Limit = 256 << 10
			out, err = probe(spec.Login...)
			if err != nil || !d.LoggedIn(out) {
				a.err = ErrAuth
				return
			}
		}
	}
	file := filepath.Join(config.Dir(), "compatibility", a.digest+".json")
	// Ordinary CLI sign-in does not attest the outgoing transport. Never
	// ignore a failed or mismatched observation, or relax API admission.
	if _, err := os.Lstat(filepath.Dir(file)); p.Auth == "cli" && errors.Is(err, os.ErrNotExist) {
		a.err = nil
		return
	}
	if !runner.Outside(c.Project, file) {
		return
	}
	data, err := config.ReadFile(ctx, file)
	var proofs []Proof
	if err != nil || len(data) > config.MaxBytes || schemas.Decode(data, &proofs) != nil {
		return
	}
	for _, proof := range proofs {
		if proof.Compatible(p, a.version, a.digest) {
			a.err = nil
			return
		}
	}
	return
}

func (c *CLI) check(ctx context.Context, p config.Profile) admission {
	c.mu.Lock()
	defer c.mu.Unlock()
	raw, _ := json.Marshal(p)
	if c.checked == nil {
		c.checked = make(map[string]admission)
	}
	key := string(raw)
	if a, ok := c.checked[key]; ok {
		return a
	}
	a := c.inspect(ctx, p)
	c.checked[key] = a
	return a
}

func (c *CLI) Probe(ctx context.Context, p config.Profile) (Capabilities, error) {
	a := c.check(ctx, p)
	if a.err != nil {
		return Capabilities{}, a.err
	}
	return Capabilities{Text: true, Structured: true, ModelIsolation: a.isolation}, nil
}

func (c *CLI) Version(ctx context.Context, p config.Profile) string { return c.check(ctx, p).version }

var responseSchema = map[string]string{"extract": "criteria", "audit": "requirements_audit", "plan": "planner_response", "review": "review_result", "skeptic": "adjudication", "arbiter": "adjudication"}

func (c *CLI) Run(ctx context.Context, req Invocation) (Completion, error) {
	p, ok := c.Config.Profiles[req.Profile]
	if !ok || !slices.Contains(c.Config.Privacy.AllowedProfiles, req.Profile) {
		return Completion{}, ErrIncompatible
	}
	a := c.check(ctx, p)
	if a.err != nil {
		return Completion{}, a.err
	}
	if sum, err := binaryHash(a.path); err != nil || sum != a.digest {
		return Completion{}, ErrIncompatible
	}
	name := responseSchema[req.Purpose]
	raw, err := json.Marshal(req)
	if !p.Allows(req.Purpose, len(raw)) {
		return Completion{}, ErrIncompatible
	}
	if err != nil || name == "" || len(raw) > c.Config.Limits.InputBytes || schemas.Validate("invocation", raw) != nil || policy.SensitiveJSON(raw) {
		return Completion{}, ErrInvalid
	}
	schema, err := schemas.ModelResponse(name, req.Job)
	if err != nil {
		return Completion{}, err
	}
	cmd, cleanup, err := c.command(a.path, p, a.isolation)
	if err != nil {
		return Completion{}, err
	}
	defer cleanup()
	d := c.Drivers[p.Adapter]
	cmd.Args, err = d.Args(p, cmd.Dir, schema)
	if err != nil {
		return Completion{}, err
	}
	if a.settingSources && a.isolation == "owner_profile" {
		cmd.Args = append(cmd.Args, "--setting-sources", "")
	}
	if p.Auth == "api" {
		key := os.Getenv(p.APIKeyEnv)
		if key == "" {
			return Completion{}, ErrAuth
		}
		cmd.Env = append(cmd.Env, d.Spec().Key+"="+key)
	}
	cmd.Input = raw
	out, err := c.Executor.Execute(ctx, cmd)
	if err != nil {
		return Completion{}, errors.New("process_failed")
	}
	if len(out.Stdout) > cmd.Limit || len(out.Stderr) > 64<<10 {
		return Completion{}, ErrInvalid
	}
	reply, err := d.Parse(out.Stdout, cmd.Dir, cmd.Limit)
	if err != nil {
		return Completion{}, err
	}
	var result map[string]json.RawMessage
	if reply.Tokens != nil && *reply.Tokens < 0 || reply.EstimatedCost != nil && *reply.EstimatedCost < 0 {
		return Completion{}, ErrInvalid
	}
	if len(reply.Result) > cmd.Limit || schemas.Decode(reply.Result, &result) != nil || len(result) != 2 || string(result["job_id"]) != strconv.Quote(req.Job) ||
		schemas.Validate(name, result["result"]) != nil || policy.SensitiveJSON(result["result"]) {
		return Completion{}, ErrInvalid
	}
	if reply.Model == "" || policy.Sensitive(reply.Model) {
		reply.Model = "unknown"
	}
	reply.Result = result["result"]
	return reply, nil
}

// CLIHome is the dedicated client profile for auth: cli of one adapter. It is
// created empty with mode 0700; the owner signs in to it once, for example
// CODEX_HOME=DIR codex login or CLAUDE_CONFIG_DIR=DIR claude auth login.
func CLIHome(adapter string) (string, error) {
	dir := filepath.Join(config.Dir(), "cli-home", adapter)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	return dir, os.Chmod(dir, 0700)
}
