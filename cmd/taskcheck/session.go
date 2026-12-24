package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Shemistan/taskcheck/internal/app"
	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/imgcmp"
	"github.com/Shemistan/taskcheck/internal/planner"
	"github.com/Shemistan/taskcheck/internal/policy"
	"github.com/Shemistan/taskcheck/internal/providers"
	"github.com/Shemistan/taskcheck/internal/report"
	"github.com/Shemistan/taskcheck/internal/routing"
	"github.com/Shemistan/taskcheck/internal/runner"
	"github.com/Shemistan/taskcheck/internal/snapshot"
	"github.com/Shemistan/taskcheck/internal/source"
	"github.com/Shemistan/taskcheck/internal/store"
	"github.com/Shemistan/taskcheck/schemas/v1"
)

type session struct {
	options
	db   *store.DB
	proc runner.Process
	in   io.Reader
	out  io.Writer
	now  func() time.Time
	id   func() string
}

func openSession(o options, in io.Reader, out io.Writer, proc runner.Process) (*session, error) {
	root, err := store.Dir()
	if err != nil {
		return nil, err
	}
	now, newID := o.now, o.newID
	if now == nil {
		now = time.Now
	}
	if newID == nil {
		newID = rand.Text
	}
	db, err := store.Open(root, now)
	if err != nil {
		return nil, err
	}
	return &session{o, db, proc, in, out, now, newID}, nil
}
func (s *session) terminal() bool {
	f, ok := s.in.(*os.File)
	if !ok || f != os.Stdin || s.has("non-interactive") || os.Getenv("CI") != "" || s.get("format") == "host-summary" {
		return false
	}
	info, err := f.Stat()
	if err != nil || info.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	null, err := os.Stat(os.DevNull)
	return err == nil && !os.SameFile(info, null)
}
func failure(err error) (int, error) {
	if errors.Is(err, store.ErrUnknown) || errors.Is(err, routing.ErrMode) || errors.Is(err, store.ErrConflict) || errors.Is(err, store.ErrMissing) {
		return 2, err
	}
	if errors.Is(err, context.Canceled) {
		return 130, err
	}
	return 4, err
}
func canonical(repo string) (string, error) {
	dir, err := filepath.Abs(repo)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(dir)
}
func (s *session) write(repo, schema string, v any, markdown string, summary report.Summary, code int) (int, error) {
	if s.get("format") == "host-summary" {
		v, schema = summary, "host_summary"
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return 4, err
	}
	if schema != "" {
		if err = schemas.Validate(schema, raw); err != nil {
			return 4, err
		}
	}
	if s.get("format") == "" || s.get("format") == "md" {
		raw = []byte(strings.TrimSuffix(markdown, "\n"))
	}
	raw = append(raw, '\n')
	if s.has("out") {
		f, err := openExport(repo, s.get("out"), true)
		if err != nil {
			return 4, err
		}
		_, err = f.Write(raw)
		if err = errors.Join(err, f.Close()); err != nil {
			return 4, err
		}
		raw = []byte("{\"schema_version\":1,\"exported\":true}\n")
	}
	if _, err = s.out.Write(raw); err != nil {
		return 4, err
	}
	return code, nil
}
func (s *session) action(command, project, plan, checksum, budget string, limit int, inputs any) store.Action {
	key := s.get("request-id")
	if key == "" {
		key = s.id()
	}
	args := map[string][]string{}
	for k, v := range s.flags {
		switch k {
		case "request-id", "format", "out", "non-interactive":
		default:
			args[k] = v
		}
	}
	if s.parent != "" {
		command = "recheck"
		args["parent_run_id"] = []string{s.parent}
	}
	return store.Action{ID: "R-" + s.id(), Request: key, Project: project, Command: command, Plan: plan, Checksum: checksum, Budget: budget, Limit: limit, Digest: domain.Digest([]any{args, inputs})}
}

func startReview(ctx context.Context, o options, in io.Reader, out io.Writer, proc runner.Process, req app.Request, opt snapshot.Options, settings string, refs []string) (int, error) {
	c := req.Config
	if err := checkPrices(c); err != nil {
		return 2, err
	}
	if o.get("format") == "host-summary" && c.Privacy.HostOutput == "deny" {
		return 2, errors.New("policy_denied")
	}
	var err error
	if opt.Repo, err = canonical(opt.Repo); err != nil {
		return 3, err
	}
	b := app.Binding{AutoChecks: o.autoChecks, RoleDigest: req.RoleDigest, Git: opt, SettingsHash: settings, Required: req.Roles, Only: req.Only}
	if o.has("config") {
		b.ConfigPath, err = filepath.Abs(o.get("config"))
		if err != nil {
			return 2, err
		}
	}
	var provider providers.Provider
	if o.has("demo") {
		b.DemoPath, err = filepath.Abs(o.get("demo"))
		if err != nil || policy.Excluded(b.DemoPath, c.Privacy.Exclude) {
			return 2, errors.New("invalid demo path")
		}
		raw, err := config.ReadFile(ctx, b.DemoPath)
		if err != nil {
			return 3, err
		}
		if policy.SensitiveJSON(raw) {
			return 2, errors.New("policy_denied: sensitive demo")
		}
		b.DemoHash = domain.Digest(raw)
		provider, err = providers.NewFake(raw)
		if o.demoProvider != nil {
			provider = o.demoProvider
		}
		if err != nil {
			return 2, err
		}
	} else {
		if (c.Privacy.Network == "offline" || c.Privacy.Models == "local_only") && c.Profiles[c.Orchestration.Orchestrator].Adapter != "external-json-v1" {
			return 2, providers.ErrIncompatible
		}
		client := models(c, opt.Repo, proc)
		client.transport = o.transport
		provider = client
	}
	s, err := openSession(o, in, out, proc)
	if err != nil {
		return 4, err
	}
	defer s.db.Close()
	for i, ref := range refs {
		d := &req.Sources[i]
		if ref != "-" {
			ref, err = filepath.Abs(ref)
			if err != nil {
				return 2, err
			}
		}
		b.Refs = append(b.Refs, ref)
		b.SourceHashes = append(b.SourceHashes, d.Digest)
		approval := ""
		if d.Purpose == "target" {
			if o.hostDigest != "" && d.Digest != o.hostDigest {
				return 2, store.ErrConflict
			}
			d.Authority = "candidate_unapproved"
			if c.Requirements.SourcePolicy == "owner_input" && (d.Channel == "host_command" || s.terminal()) && d.Digest != "" {
				d.Authority = "owner_input"
			} else if ref != "-" {
				body, digest, err := s.db.Approved(ctx, opt.Repo, ref)
				if err != nil {
					return 4, err
				}
				if digest != "" {
					if source.Hash(body) != digest {
						return 4, errors.New("approval digest mismatch")
					}
					d.Text, d.Digest, d.Authority = body, digest, "approved_revision"
					approval = digest
				}
			}
		}
		if d.Purpose == "target" && d.Digest == "" {
			return 3, errors.New("unavailable source without approved revision")
		}
		if policy.Sensitive(d.Text) || policy.Sensitive(ref) {
			return 2, errors.New("policy_denied: sensitive target")
		}
		b.Approvals = append(b.Approvals, approval)
	}
	if err := o.bindFiles(ctx, &b, c); err != nil {
		return 2, err
	}
	if err := localTargets(&req); err != nil {
		return 2, err
	}
	plan := "P-" + s.id()
	a := s.action(o.command, opt.Repo, plan, "", "B-"+s.id(), c.Limits.MaxCalls, []any{b.SourceHashes, b.DemoHash, b.Extra})
	if id, err := s.db.Lookup(ctx, a); err != nil {
		return failure(err)
	} else if id != "" {
		return s.show(ctx, id, "", true)
	}
	if len(refs) == 1 && refs[0] == "-" && req.Sources[0].Channel == "host_command" {
		b.HostInputRun = a.ID
	}
	snap, err := s.capture(ctx, &b, &req)
	if errors.Is(err, snapshot.ErrBase) {
		return 2, err
	}
	if err != nil {
		return 3, err
	}
	if o.has("criteria") {
		if err := o.approved(ctx, &req); err != nil {
			return 2, err
		}
	}
	if err := loadDesign(ctx, &req, &b); err != nil {
		return 2, err
	}
	req.Snapshot = &snap
	saved := app.Saved{Config: c, Binding: b}
	return s.perform(ctx, a, saved, req, provider, nil)
}

func (s *session) loadPlan(ctx context.Context, id string) (app.Saved, string, error) {
	var saved app.Saved
	data, hash, err := s.db.Plan(ctx, id)
	if err == nil {
		err = json.Unmarshal(data, &saved)
	}
	if err == nil && (saved.Plan.ID != id || saved.Plan.Simulation != (saved.Binding.DemoPath != "")) {
		err = store.ErrConflict
	}
	return saved, hash, err
}
func (s *session) fresh(ctx context.Context, saved app.Saved) (snapshot.Snapshot, string) {
	return s.verifyInputs(ctx, saved, true)
}

func (s *session) verifyInputs(ctx context.Context, saved app.Saved, remote bool) (snapshot.Snapshot, string) {
	b := saved.Binding
	state := "current"
	if b.RoleDigest != "" {
		_, hash, err := roleCatalog(ctx, b.Git.Repo, saved.Config)
		if err != nil || hash != b.RoleDigest {
			state = "changed"
		}
	}
	if !maps.Equal(saved.Plan.Registries, catalogs(ctx, b, saved.Config).Digests()) {
		state = "changed"
	}
	unknown := func(err error) {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, snapshot.ErrChanged) {
			state = "changed"
		} else if state == "current" {
			state = "unknown"
		}
	}
	var snap snapshot.Snapshot
	for _, ref := range b.References {
		if err := imgcmp.ValidateReference(ctx, b.DesignRoot, ref); err != nil {
			unknown(err)
		}
	}
	for file, sum := range b.Extra {
		data, err := config.ReadFile(ctx, file)
		if err != nil {
			unknown(err)
		} else if source.Hash(string(data)) != sum {
			state = "changed"
		}
	}
	if state == "current" {
		if !remote {
			// Reading status or replaying a request cannot authorize a network call.
			saved.Config.Privacy.Network = "offline"
		}
		snap, state = s.recapture(ctx, saved)
	}
	for i, ref := range b.Refs {
		if ref == "-" {
			continue
		}
		raw, err := config.ReadFile(ctx, ref)
		if err != nil && errors.Is(err, os.ErrNotExist) && b.SourceHashes[i] == "" {
			err = nil
			raw = nil
		}
		if err != nil {
			unknown(err)
		} else if raw != nil && source.Hash(string(raw)) != b.SourceHashes[i] {
			state = "changed"
		}
		if saved.Plan.Sources[i].Purpose == "target" && saved.Plan.Sources[i].Authority != "owner_input" {
			_, hash, err := s.db.Approved(ctx, b.Git.Repo, ref)
			if err != nil {
				unknown(err)
			} else if hash != b.Approvals[i] {
				state = "changed"
			}
		}
	}
	// Settings and policy are read last: a revocation during the snapshot
	// re-capture above must still mark the result as changed (T31).
	c, err := config.Load(ctx, b.ConfigPath, false)
	if err == nil {
		c, err = policy.Effective(ctx, b.Git.Repo, c)
	}
	if err != nil {
		unknown(err)
	} else {
		pol, err := policy.Load(ctx, c.PolicyID)
		if err != nil {
			unknown(err)
		} else if domain.Digest([]any{c, pol}) != b.SettingsHash {
			state = "changed"
		}
	}
	if b.DemoPath != "" {
		raw, err := config.ReadFile(ctx, b.DemoPath)
		if err != nil {
			unknown(err)
		} else if domain.Digest(raw) != b.DemoHash {
			state = "changed"
		}
	}
	for _, c := range saved.Plan.Criteria {
		if c.ExcludedUntil != nil && !c.ExcludedUntil.After(s.now()) {
			state = "changed"
		}
	}
	return snap, state
}
func stored(ctx context.Context, o options, in io.Reader, out io.Writer, proc runner.Process) (int, error) {
	if o.command == "requirements approve" {
		refs := slices.Concat(o.flags["task"], o.flags["design"], o.flags["contract"])
		if len(refs) != 1 || refs[0] == "-" {
			return 2, errors.New("approve one local source")
		}
		o.flags["task"] = refs
	}
	s, err := openSession(o, in, out, proc)
	if err != nil {
		return 4, err
	}
	defer s.db.Close()
	if o.command == "resume" {
		return s.resume(ctx)
	}
	if o.command == "recheck" {
		return s.recheck(ctx)
	}
	if o.command == "requirements approve" {
		return s.approve(ctx)
	}
	if !o.has("plan revise") {
		id := ""
		if len(o.args) > 0 {
			id = o.args[0]
		}
		if o.command == "cancel" {
			if o.get("format") == "host-summary" {
				state, err := s.db.Load(ctx, id, "")
				if err != nil {
					return failure(err)
				}
				var access app.Saved
				access.Binding.Git.Repo = state.Meta.Project
				access.Binding.ConfigPath = state.Meta.ConfigPath
				if !state.Meta.HostSummary || !hostAllowed(ctx, access) {
					return 2, errors.New("policy_denied")
				}
			}
			if err = s.db.Cancel(ctx, id); err != nil {
				return failure(err)
			}
		}
		return s.show(ctx, id, o.get("request-id"), false)
	}
	id := o.get("plan")
	if o.has("revise") {
		id = o.get("revise")
	}
	saved, checksum, err := s.loadPlan(ctx, id)
	if err != nil {
		return failure(err)
	}
	b := saved.Binding
	if o.get("format") == "host-summary" && !hostAllowed(ctx, saved) {
		return 2, errors.New("policy_denied")
	}
	var patch *planner.Patch
	var patchDigest string
	cmd := "review"
	if o.has("revise") {
		cmd = "revise"
		if policy.Excluded(o.get("patch"), saved.Config.Privacy.Exclude) {
			return 2, errors.New("policy_denied: patch")
		}
		raw, err := config.ReadFile(ctx, o.get("patch"))
		if err != nil {
			return 3, err
		}
		if policy.Sensitive(string(raw)) {
			return 2, errors.New("policy_denied: patch")
		}
		patchDigest = domain.Digest(raw)
		patch = new(planner.Patch)
		if err = config.Decode(raw, "plan_patch", patch); err != nil {
			return 2, err
		}
		if o.has("config") {
			path, _ := filepath.Abs(o.get("config"))
			if path != b.ConfigPath {
				return 2, store.ErrConflict
			}
		}
	}
	a := s.action(cmd, b.Git.Repo, id, checksum, saved.Plan.Budget, saved.Config.Limits.MaxCalls, patchDigest)
	if existing, err := s.db.Lookup(ctx, a); err != nil {
		return failure(err)
	} else if existing != "" {
		return s.show(ctx, existing, "", true)
	}
	snap, freshness := s.fresh(ctx, saved)
	if freshness != "current" {
		// A previously started review can still be read for its original version.
		if cmd == "review" {
			existing, err := s.db.Started(ctx, id)
			if err != nil {
				return failure(err)
			}
			if existing != "" {
				run, _, err := s.db.Reserve(ctx, a)
				if err != nil {
					return failure(err)
				}
				return s.show(ctx, run, "", true)
			}
		}
		return 2, store.ErrConflict
	}
	provider, err := s.provider(ctx, saved)
	if err != nil {
		return failure(err)
	}
	return s.perform(ctx, a, saved, app.Request{Snapshot: &snap, DiffOnly: saved.Plan.ReviewType == "code_review"}, provider, patch)
}

func (s *session) provider(ctx context.Context, saved app.Saved) (providers.Provider, error) {
	b := saved.Binding
	client := models(saved.Config, b.Git.Repo, s.proc)
	client.transport = s.transport
	var provider providers.Provider = client
	if saved.Plan.Simulation {
		raw, err := config.ReadFile(ctx, b.DemoPath)
		if err != nil || domain.Digest(raw) != b.DemoHash {
			return nil, store.ErrConflict
		}
		provider, err = providers.NewFake(raw)
		if s.demoProvider != nil {
			provider = s.demoProvider
		}
		if err != nil {
			return nil, err
		}
	}
	return provider, nil
}

func (s *session) approve(ctx context.Context) (int, error) {
	if !s.terminal() {
		return 2, errors.New("policy_denied: нужен доверенный терминал")
	}
	repo, err := canonical(s.get("repo"))
	if err != nil {
		return 2, err
	}
	path, err := filepath.Abs(s.get("task"))
	if err != nil {
		return 2, err
	}
	settings, err := config.Load(ctx, s.get("config"), false)
	if err != nil {
		return 2, err
	}
	settings, err = policy.Effective(ctx, repo, settings)
	if err != nil {
		return 2, err
	}
	reader := source.Reader{Exclude: settings.Privacy.Exclude}
	d, err := reader.Load(ctx, "T1", path, "target")
	if err != nil {
		return 3, err
	}
	if policy.Sensitive(d.Text) {
		return 2, errors.New("policy_denied: sensitive source")
	}
	if !s.confirm(d.Text) {
		return 2, errors.New("approval denied")
	}
	if err = s.db.Approve(ctx, repo, path, d.Digest, d.Text, strconv.Itoa(os.Getuid())); err != nil {
		return 4, err
	}
	return s.write(repo, "", map[string]string{"approved_revision": d.Digest}, "Утверждена версия "+d.Digest, report.Summary{}, 0)
}

func (s *session) confirm(text string) bool {
	digest := source.Hash(text)
	fmt.Fprintf(os.Stderr, "%q\nSHA-256 %s\nДля утверждения повторите хеш: ", text, digest)
	answer, err := bufio.NewReader(s.in).ReadString('\n')
	return err == nil && strings.TrimSpace(answer) == digest
}

// Output rights can change after a run has finished. A missing current
// configuration must never widen the recorded grant.
func hostAllowed(ctx context.Context, saved app.Saved) bool {
	if saved.Config.Privacy.HostOutput == "deny" || saved.Binding.Git.Repo == "" {
		return false
	}
	c, err := config.Load(ctx, saved.Binding.ConfigPath, false)
	if err != nil {
		return false
	}
	c, err = policy.Effective(ctx, saved.Binding.Git.Repo, c)
	return err == nil && c.Privacy.HostOutput != "deny"
}
