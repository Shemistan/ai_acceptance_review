package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Shemistan/taskcheck/internal/app"
	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/discovery"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/policy"
	"github.com/Shemistan/taskcheck/internal/providers"
	"github.com/Shemistan/taskcheck/internal/report"
	"github.com/Shemistan/taskcheck/internal/runner"
	"github.com/Shemistan/taskcheck/internal/snapshot"
	"github.com/Shemistan/taskcheck/internal/source"
	"github.com/Shemistan/taskcheck/schemas/v1"
)

var version = "dev"

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println("taskcheck", version)
		return
	}
	if path := os.Getenv("TASKCHECK_DETACH"); path != "" {
		os.Exit(detach(os.Args[1:], path, os.Stdin, os.Stdout))
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	var code int
	if path := os.Getenv("TASKCHECK_RESULT"); path != "" {
		// A detached run: the host reads the summary with status.
		var out bytes.Buffer
		code = run(ctx, os.Args[1:], os.Stdin, &out, io.Discard, runner.Local{})
		if err := saveResult(path, code, out.Bytes()); err != nil && code == 0 {
			code = 4
		}
	} else {
		code = run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr, runner.Local{})
	}
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, in io.Reader, out, diag io.Writer, proc runner.Process) int {
	o, err := parse(args)
	o.diag = diag
	// Parsing may fail before the format flag, or on duplicate flags.
	for i, arg := range args {
		if arg == "--format=host-summary" || arg == "--format" && i+1 < len(args) && args[i+1] == "host-summary" {
			o.flags["format"] = []string{"host-summary"}
		}
	}
	code := 2
	if err == nil {
		code, err = execute(ctx, o, in, out, proc)
	}
	if err != nil && ctx.Err() != nil {
		code, err = 130, errors.New("отменено пользователем")
	}
	if err != nil {
		if o.get("format") == "host-summary" {
			fmt.Fprintln(out, hostError(err, code))
			err = errors.New("TaskCheck: ошибка операции")
		}
		if policy.Sensitive(err.Error()) {
			err = errors.New("policy_denied")
		}
		fmt.Fprintln(diag, err)
		if o.get("format") == "json" {
			fmt.Fprintf(out, "{\"schema_version\":1,\"exit_code\":%d}\n", code)
		}
	}
	return code
}

func execute(ctx context.Context, o options, in io.Reader, out io.Writer, proc runner.Process) (int, error) {
	get, has := o.get, o.has
	if ctx.Err() != nil {
		return 130, ctx.Err()
	}
	if (os.Getenv("TASKCHECK_CHILD") != "" || os.Getenv("TASKCHECK_INSIDE_RUN") != "") && (o.command == "configure" || o.command == "resume" || o.command == "review" || o.command == "plan" || o.command == "requirements approve" || o.command == "recheck" || o.has("live")) {
		return 2, errors.New("policy_denied: nested command")
	}
	host := get("format") == "host-summary"
	if o.command == "configure" {
		return configure(ctx, o, in, out)
	}
	if host && (has("config out") || !slices.Contains([]string{"review", "status", "report", "cancel", "plan", "recheck"}, o.command)) {
		return 2, errors.New("policy_denied")
	}
	if policy.Sensitive(get("request-id")) {
		return 2, errors.New("policy_denied")
	}
	if host && (o.command == "review" || o.command == "plan") && config.Dir() != "" {
		if _, err := os.Lstat(filepath.Join(config.Dir(), "config.yaml")); errors.Is(err, os.ErrNotExist) {
			return setupRequired(out, cmp.Or(get("repo"), "."))
		}
	}
	if o.command == "eval" {
		return evalCommand(ctx, o, out, proc)
	}
	if strings.HasPrefix(o.command, "memory ") || o.command == "purge" || o.command == "stats" || o.command == "recheck" ||
		o.command == "report" && get("format") == "html" || o.command == "feedback" && has("assertion criterion") {
		return m5Command(ctx, o, in, out, proc)
	}
	if o.command == "feedback" || o.command == "report" && get("format") == "fix-prompt" {
		return fixCommand(ctx, o, out)
	}
	if o.command == "report" && get("format") == "html" {
		return 2, errors.New("unsupported: report format")
	}
	if o.command == "resume" || o.command == "recheck" || o.command == "status" || o.command == "report" || o.command == "cancel" || o.command == "requirements approve" || has("plan revise") {
		return stored(ctx, o, in, out, proc)
	}
	if strings.HasPrefix(o.command, "service ") || o.command == "discover" || o.command == "init" && has("service") {
		return serviceCommand(ctx, o, in, out, proc)
	}
	working := o.command == "review" || has("explain")
	switch o.command {
	case "plan", "review":
	case "doctor":
		if has("live") && os.Getenv("TASKCHECK_LIVE") != "1" {
			return 2, errors.New("unsupported: live skipped, set TASKCHECK_LIVE=1")
		}
	case "config validate", "discover":
	default:
		return 2, fmt.Errorf("unsupported: %s", o.command)
	}
	c, err := config.Load(ctx, get("config"), o.command == "config validate")
	if err != nil {
		return 2, err
	}
	repo := get("repo")
	if has("bundle") {
		repo = filepath.Dir(get("bundle"))
	}
	if repo == "" {
		repo = "."
	}
	{
		c, err = policy.Effective(ctx, repo, c)
		if err != nil {
			return 2, err
		}
	}
	if host && c.Privacy.HostOutput == "deny" {
		return 2, errors.New("policy_denied")
	}
	if working && len(c.Profiles) == 0 {
		return 2, errors.New("unsupported: configure a profile")
	}
	if working && (!has("demo") || has("pr jira bundle criteria ci")) || has("live") {
		path := get("config")
		if path == "" {
			path = filepath.Join(config.Dir(), "config.yaml")
		}
		path, err = filepath.Abs(path)
		if err != nil || !runner.Outside(repo, path) {
			return 2, errors.New("policy_denied: untrusted config")
		}
	}
	for _, pattern := range c.Privacy.Exclude {
		if !policy.ValidGlob(pattern) {
			return 2, errors.New("privacy.exclude: invalid glob")
		}
	}
	pol, err := policy.Load(ctx, c.PolicyID)
	if err != nil {
		return 2, err
	}
	settingsHash := domain.Digest([]any{c, pol})
	emit := func(schema string, v any, md string) (int, error) {
		raw, err := json.Marshal(v)
		if err != nil {
			return 4, err
		}
		if schema != "" {
			if err = schemas.Validate(schema, raw); err != nil {
				return 4, err
			}
		}
		if get("format") != "json" {
			raw = []byte(strings.TrimSuffix(md, "\n"))
		}
		if err := ctx.Err(); err != nil {
			return 130, err
		}
		if has("out") {
			file, err := openExport(repo, get("out"), o.command == "plan" || o.command == "discover")
			if err != nil {
				return 4, err
			}
			_, err = file.Write(append(raw, '\n'))
			if err = errors.Join(err, file.Close()); err != nil {
				return 4, err
			}
			if get("format") == "json" {
				if _, err = fmt.Fprintln(out, `{"schema_version":1,"exported":true}`); err != nil {
					return 4, err
				}
			}
		} else if _, err := out.Write(append(raw, '\n')); err != nil {
			return 4, err
		}
		return 0, nil
	}
	switch o.command {
	case "config validate":
		if has("show-effective") {
			raw, err := json.MarshalIndent(c, "", "  ")
			if err != nil {
				return 4, err
			}
			return emit("config", c, string(raw))
		}
		return emit("", map[string]any{"schema_version": 1, "valid": true}, "Конфигурация корректна.")
	case "doctor":
		if has("live") {
			return o.live(ctx, c, repo, get("live"), proc, emit)
		}
		d, err := app.Doctor(ctx, proc, repo, len(c.Profiles))
		if err != nil {
			return 4, err
		}
		d.Logins = logins(ctx, c, repo, proc)
		return emit("", d, d.Markdown())
	}
	opt := snapshot.Options{Repo: repo, Scope: get("scope"), Base: get("base"), Head: get("head"), IncludeUntracked: has("include-untracked"), Exclude: c.Privacy.Exclude}
	if o.command == "discover" {
		opt.Scope = "worktree"
		s, err := snapshot.Capture(ctx, proc, opt)
		if err != nil {
			return 3, err
		}
		d := discovery.Index(s)
		var b strings.Builder
		fmt.Fprintf(&b, "# Карта проекта\n\nСнимок %s\n", s.ID)
		for _, u := range d.Units {
			fmt.Fprintf(&b, "- %s — %s в %q\n", u.Service, u.Stack, u.Root)
		}
		for _, gap := range d.Gaps {
			fmt.Fprintf(&b, "- %q\n", gap)
		}
		return emit("discovery", d, b.String())
	}
	if err := c.CheckProfiles(get("orchestrator"), get("reviewers")); err != nil {
		return 2, err
	}
	if has("orchestrator") {
		c.Orchestration.Orchestrator = get("orchestrator")
	}
	if has("reviewers") {
		c.Orchestration.Reviewers = strings.Split(get("reviewers"), ",")
	}
	if has("mode") {
		c.Orchestration.Mode = get("mode")
	}
	if has("max-calls") {
		n, _ := strconv.Atoi(get("max-calls"))
		c.Limits.MaxCalls = min(n, c.Limits.MaxCalls)
	}
	if has("max-parallel") {
		n, _ := strconv.Atoi(get("max-parallel"))
		c.Limits.Parallel = min(n, c.Limits.Parallel)
	}
	if has("timeout") {
		d, _ := time.ParseDuration(get("timeout"))
		limit, _ := time.ParseDuration(c.Limits.RunTimeout)
		if d < limit {
			c.Limits.RunTimeout = d.String()
		}
	}
	if get("checks") == "off" {
		c.Checks.Mode = "off"
	}
	if opt.Scope == "" && !has("pr bundle") {
		if opt.Base == "" {
			opt.Base = c.Git.Base
		}
		if host && opt.Base == "" {
			opt.Base = snapshot.DefaultBase(ctx, proc, repo)
		}
		if opt.Base == "" {
			return 2, snapshot.ErrBase
		}
	}
	req := app.Request{Config: c, Policy: pol, Sources: []source.Document{}, DiffOnly: has("diff-only"), Jira: has("jira")}
	if working && c.Checks.Mode == "auto" {
		o.autoChecks = true
		resolveChecks(ctx, &req, o.execution)
		c = req.Config
	}
	if has("roles") {
		req.Roles = strings.Split(get("roles"), ",")
	}
	if has("only-roles") {
		req.Only = strings.Split(get("only-roles"), ",")
	}
	req.Catalog, req.RoleDigest, err = roleCatalog(ctx, repo, c)
	if err != nil {
		return 2, err
	}
	for _, role := range slices.Concat(req.Roles, req.Only) {
		if _, ok := req.Catalog.Lookup(role); !ok {
			return 2, fmt.Errorf("unsupported: role %s", role)
		}
	}
	var refs []string
	reader := source.Reader{Stdin: in, Exclude: c.Privacy.Exclude}
	for _, kind := range []string{"task", "spec", "design", "contract", "context"} {
		purpose := "target"
		if kind == "context" {
			purpose = "context"
		}
		for _, ref := range o.flags[kind] {
			doc, err := reader.Load(ctx, fmt.Sprintf("T%d", len(req.Sources)+1), ref, purpose)
			if working && errors.Is(err, os.ErrNotExist) {
				// An approved copy can outlive removal of the candidate file.
				doc = source.Document{ID: fmt.Sprintf("T%d", len(req.Sources)+1), Purpose: purpose}
				err = nil
			}
			if errors.Is(err, source.ErrInvalid) {
				return 2, err
			}
			if err != nil {
				return 3, err
			}
			if kind == "task" && get("task-authority") == "host" && c.Requirements.SourcePolicy == "owner_input" && doc.Digest != "" {
				doc.Authority, doc.Channel = "owner_input", "host_command"
			}
			if kind == "design" || kind == "contract" {
				doc.Kind, doc.Version, doc.Origin = kind, doc.Digest, "file:"+filepath.Base(ref)
			}
			refs = append(refs, ref)
			req.Sources = append(req.Sources, doc)
		}
	}
	if working {
		return startReview(ctx, o, in, out, proc, req, opt, settingsHash, refs)
	}
	if has("bundle") {
		reader, _ := o.readers(proc, c)
		reader.Privacy.Network = "offline"
		b, err := reader.Capture(ctx, get("bundle"))
		if err != nil {
			return 2, err
		}
		req.Bundle = &b
		snap := b.Combined()
		req.Snapshot = &snap
		for _, sub := range b.Subjects {
			if sub.Reason != "" {
				req.Gaps = append(req.Gaps, domain.Missing("subject", sub.ID, "unavailable", sub.ID+" · "+sub.Reason, ""))
			}
		}
	} else if !has("pr") {
		s, err := snapshot.Capture(ctx, proc, opt)
		if errors.Is(err, snapshot.ErrBase) {
			return 2, err
		}
		if err != nil {
			return 3, err
		}
		req.Snapshot = &s
	}
	if has("criteria") && !has("jira") {
		if err := o.approved(ctx, &req); err != nil {
			return 2, err
		}
	}
	if err := localTargets(&req); err != nil {
		return 2, err
	}
	if err := loadDesign(ctx, &req, &app.Binding{Refs: refs}); err != nil {
		return 2, err
	}
	preview := app.Plan(req)
	if host {
		v := report.Host(domain.Report{
			Plan:      domain.Plan{ReviewType: preview.ReviewType, Sources: preview.Sources},
			Run:       domain.Run{Request: "dry-run", State: "finished", Execution: "none"},
			Freshness: "current",
		})
		v.Gaps = len(preview.Gaps)
		return 0, json.NewEncoder(out).Encode(v)
	}
	return emit("plan_dry_run", preview, preview.Markdown())
}

// Open the resolved parent first. A later symlink swap cannot redirect creation.
func openExport(repo, dest string, readOnly bool) (*os.File, error) {
	parent, err := filepath.Abs(filepath.Dir(dest))
	if err != nil {
		return nil, err
	}
	parent, err = filepath.EvalSymlinks(parent)
	if err != nil {
		return nil, err
	}
	if readOnly {
		root, err := filepath.Abs(repo)
		if err != nil {
			return nil, err
		}
		root, err = filepath.EvalSymlinks(root)
		if err != nil {
			return nil, err
		}
		rel, err := filepath.Rel(root, parent)
		if err != nil || filepath.IsLocal(rel) {
			return nil, errors.New("--out: укажите путь вне рабочей копии")
		}
	}
	for part := range strings.SplitSeq(parent, "/") {
		if strings.EqualFold(part, ".git") {
			return nil, errors.New("--out: служебный каталог Git")
		}
	}
	dir, err := os.OpenRoot(parent)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	return dir.OpenFile(filepath.Base(dest), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
}

// hostLogin is what a client name or sign-in command in a host summary may
// contain: no quotes but the ones around a profile path, no control bytes.
var hostLogin = regexp.MustCompile(`^[A-Za-z0-9_./=,;: "-]{1,512}$`)

// hostError is the one line a host gets for a failed operation. A missing
// sign-in names the client and the exact command; nothing else of the error
// text reaches the host.
func hostError(err error, code int) string {
	var login *providers.LoginError
	if errors.As(err, &login) && hostLogin.MatchString(login.Client) && hostLogin.MatchString(login.Command) {
		raw, _ := json.Marshal(struct {
			Reason  string `json:"reason"`
			Client  string `json:"client"`
			Command string `json:"login_command"`
			Exit    int    `json:"exit_code"`
		}{"auth_required", login.Client, login.Command, code})
		return string(raw)
	}
	return fmt.Sprintf("{\"reason\":%q,\"exit_code\":%d}", hostReason(err), code)
}

// hostReason maps an error to a fixed code that a host may show and act on:
// ask for a base revision, point to the CLI sign-in, and so on. The text of
// the error itself never reaches the host summary.
func hostReason(err error) string {
	switch {
	case errors.Is(err, snapshot.ErrBase):
		return "base_required"
	case errors.Is(err, providers.ErrAuth):
		return "auth_required"
	case errors.Is(err, providers.ErrUnsupported), errors.Is(err, providers.ErrIncompatible):
		return "provider_unavailable"
	case strings.HasPrefix(err.Error(), "policy_denied"):
		return "policy_denied"
	case strings.Contains(err.Error(), "approval"):
		return "approval_required"
	}
	return "error"
}
