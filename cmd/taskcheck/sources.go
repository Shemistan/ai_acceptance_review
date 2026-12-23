package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/Shemistan/taskcheck/internal/imgcmp"
	"time"

	"github.com/Shemistan/taskcheck/internal/app"
	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/criteria"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/openapi"
	"github.com/Shemistan/taskcheck/internal/policy"
	"github.com/Shemistan/taskcheck/internal/runner"
	"github.com/Shemistan/taskcheck/internal/snapshot"
	"github.com/Shemistan/taskcheck/internal/source"
	"github.com/Shemistan/taskcheck/internal/source/jira"
	"github.com/Shemistan/taskcheck/internal/source/pr"
)

func (o options) readers(proc runner.Process, c config.Config) (snapshot.BundleReader, jira.Reader) {
	tr := o.transport
	if tr == nil {
		tr = &http.Transport{DisableKeepAlives: true, MaxResponseHeaderBytes: 64 << 10}
	}
	src := c.Sources
	github := pr.GitHub{Remotes: src.Remotes, Transport: tr}
	return snapshot.BundleReader{Roots: src.Roots, Process: proc, Privacy: c.Privacy, PR: pr.Reader{Remotes: src.Remotes, Client: github}},
		jira.Reader{ID: src.Jira.ID, Origin: src.Jira.Origin, Fields: src.Jira.Fields, Comments: src.Jira.Comments, Transport: tr}
}

func (o options) bindFiles(ctx context.Context, b *app.Binding, c config.Config) error {
	b.JiraKey = o.get("jira")
	b.PR, _ = strconv.Atoi(o.get("pr"))
	bind := func(name string) (string, error) {
		if name == "" {
			return "", nil
		}
		path, err := filepath.Abs(name)
		if err != nil || policy.Excluded(path, c.Privacy.Exclude) {
			return "", errors.New("policy_denied: source")
		}
		data, err := config.ReadFile(ctx, path)
		if err != nil {
			return "", err
		}
		if len(data) > config.MaxBytes {
			return "", errors.New("source: limit exceeded")
		}
		if b.Extra == nil {
			b.Extra = map[string]string{}
		}
		b.Extra[path] = source.Hash(string(data))
		return path, nil
	}
	var err error
	if b.BundleFile, err = bind(o.get("bundle")); err != nil {
		return err
	}
	if b.CriteriaFile, err = bind(o.get("criteria")); err != nil {
		return err
	}
	if o.has("ci") {
		if c.Sources.CIRegistry == "" || !runner.Outside(b.Git.Repo, c.Sources.CIRegistry) {
			return errors.New("ci: trusted registry required")
		}
		if _, err = bind(c.Sources.CIRegistry); err != nil {
			return err
		}
		for _, ref := range o.flags["ci"] {
			path, err := bind(ref)
			if err != nil {
				return err
			}
			if slices.Contains(b.CI, path) {
				return errors.New("ci: duplicate input")
			}
			b.CI = append(b.CI, path)
		}
	}
	return nil
}

func (o options) approved(ctx context.Context, req *app.Request) error {
	data, err := config.ReadFile(ctx, o.get("criteria"))
	if err != nil {
		return err
	}
	req.Approved, err = criteria.LoadApproved(data, req.Config.Sources.CriteriaDigest, req.Sources)
	if err != nil {
		return err
	}
	for i, d := range req.Sources {
		if d.Purpose == "target" {
			req.Sources[i].Authority = "approved_revision"
		}
	}
	return nil
}

type designManifest struct {
	Version    int `json:"version"`
	References []struct {
		Assertion string `json:"assertion_id"`
		imgcmp.Reference
	} `json:"references"`
}

func loadDesign(ctx context.Context, req *app.Request, b *app.Binding) error {
	for i, d := range req.Sources {
		if d.Kind != "design" {
			continue
		}
		var m designManifest
		if err := config.Decode([]byte(d.Text), "design_manifest", &m); err != nil {
			return fmt.Errorf("design: %w", err)
		}
		root := filepath.Dir(b.Refs[i])
		b.DesignRoot = root
		b.References = map[string]imgcmp.Reference{}
		ids := map[string]bool{}
		for _, entry := range m.References {
			ref := entry.Reference
			if ids[ref.ReferenceID] || b.References[entry.Assertion].ReferenceID != "" || !filepath.IsLocal(ref.Path) || policy.Excluded(filepath.Join(root, ref.Path), req.Config.Privacy.Exclude) || ref.ApprovedAt.IsZero() {
				return errors.New("design: invalid reference")
			}
			ids[ref.ReferenceID] = true
			if d.Authority != "approved_revision" && d.Authority != "owner_input" {
				req.Gaps = append(req.Gaps, domain.Missing("design", ref.ReferenceID, "policy_denied", "Нет утверждённого манифеста", "Утвердить макет"))
				continue
			}
			b.References[entry.Assertion] = ref
			if err := imgcmp.ValidateReference(ctx, root, ref); err != nil {
				req.Gaps = append(req.Gaps, domain.Missing("design", ref.ReferenceID, "missing_reference", "Эталон недоступен или отличается от утверждённой версии", "Проверить PNG и версию манифеста"))
			}
		}
	}
	return nil
}

func localTargets(req *app.Request) error {
	for i, d := range req.Sources {
		if d.Kind == "" {
			continue
		}
		req.Sources[i].Version = d.Digest
		switch d.Kind {
		case "contract":
			parsed, err := openapi.Parse("main", "contract.yaml", map[string][]byte{"contract.yaml": []byte(d.Text)})
			if err != nil {
				return fmt.Errorf("contract: %w", err)
			}
			for _, reason := range parsed.Gaps {
				req.Gaps = append(req.Gaps, domain.Missing("contract", d.ID, "unsupported", reason, "Проверить ссылки контракта"))
			}
		}
	}
	return nil
}

func (s *session) capture(ctx context.Context, b *app.Binding, req *app.Request) (snapshot.Snapshot, error) {
	reader, tracker := s.readers(s.proc, req.Config)
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var snap snapshot.Snapshot
	var err error
	var descriptions []source.Document
	switch {
	case b.BundleFile != "":
		bundle, err := reader.Capture(ctx, b.BundleFile)
		if err != nil {
			return snap, err
		}
		req.Bundle = &bundle
		snap = bundle.Combined()
		for _, sub := range bundle.Subjects {
			if sub.PR != nil {
				descriptions = append(descriptions, sub.PR.Context)
			}
		}
	case b.PR != 0:
		sub, err := reader.PullRequest(ctx, b.Git.Repo, b.PR)
		if err != nil {
			return snap, err
		}
		snap = *sub.Snapshot
		descriptions = append(descriptions, sub.PR.Context)
	default:
		snap, err = snapshot.Capture(ctx, s.proc, b.Git)
		if err != nil {
			return snap, err
		}
	}
	if b.JiraKey != "" {
		issue, err := tracker.Load(ctx, req.Config.Privacy, b.JiraKey, b.JiraDigest)
		if err != nil {
			if !slices.ContainsFunc(req.Sources, func(d source.Document) bool { return d.Purpose == "target" }) || errors.Is(err, jira.ErrChanged) {
				return snap, err
			}
			req.Gaps = append(req.Gaps, domain.Missing("source", "jira", "unavailable", err.Error(), "Проверить доступность выбранных полей"))
		} else {
			b.JiraDigest = issue.Digest
			for _, f := range issue.Fields {
				d := f.Document
				if policy.Sensitive(d.Text) {
					return snap, errors.New("jira: policy_denied")
				}
				d.Origin, d.Kind, d.Version = d.ID, "jira", f.Version
				d.ID = fmt.Sprintf("T%d", len(req.Sources)+1)
				req.Sources = append(req.Sources, d)
			}
		}
	}
	b.RemoteDigest = domain.Digest(descriptions)
	for _, d := range descriptions {
		if policy.Sensitive(d.Text) {
			return snap, errors.New("pr: policy_denied")
		}
		d.Origin, d.Kind, d.Version = d.ID, "pr", d.Digest
		d.ID = fmt.Sprintf("T%d", len(req.Sources)+1)
		req.Sources = append(req.Sources, d)
	}
	return snap, nil
}

// Check the current grants before contacting a remote source. Never fall
// back to the checkout when a PR or an approved Jira field disappeared.
func (s *session) recapture(ctx context.Context, saved app.Saved) (snapshot.Snapshot, string) {
	b := saved.Binding
	req := app.Request{Config: saved.Config}
	snap, err := s.capture(ctx, &b, &req)
	if errors.Is(err, jira.ErrChanged) || errors.Is(err, pr.ErrChanged) || errors.Is(err, snapshot.ErrChanged) {
		return snap, "changed"
	}
	if err != nil {
		return snap, "unknown"
	}
	if req.Bundle != nil {
		before := bundleFrom(saved.Plan)
		if state := before.Freshness(*req.Bundle, nil); state != "current" {
			return snap, state
		}
	}
	if saved.Binding.RemoteDigest != "" && b.RemoteDigest != saved.Binding.RemoteDigest || snap.ID != saved.Plan.Snapshot || b.JiraDigest != saved.Binding.JiraDigest {
		return snap, "changed"
	}
	return snap, "current"
}
func bundleFrom(p domain.Plan) snapshot.Bundle {
	b := snapshot.Bundle{ID: p.Snapshot}
	for _, s := range p.Subjects {
		sub := snapshot.Subject{ID: s.Subject, Digest: s.SubjectDigest, Required: s.Required}
		if s.ID != "" {
			sub.Snapshot = &s
		}
		b.Subjects = append(b.Subjects, sub)
	}
	return b
}
