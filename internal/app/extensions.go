package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Shemistan/taskcheck/internal/checks/m4"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/evidence"
	"github.com/Shemistan/taskcheck/internal/gobuild"
	"github.com/Shemistan/taskcheck/internal/planner"
	"github.com/Shemistan/taskcheck/internal/snapshot"
	"github.com/Shemistan/taskcheck/schemas/v1"
)

func openM4(ctx context.Context, socket, executor, image string) (m4.Runner, error) {
	var r m4.Runner
	var err error
	switch executor {
	case "postgres":
		r.Engine, err = m4.NewLocalEngine(ctx, socket, image, "")
	case m4.Protocol:
		r.Engine, err = m4.NewLocalEngine(ctx, socket, "", image)
	default:
		base, openErr := OpenOCI(ctx, socket)
		r.Engine, err = base.Engine, openErr
	}
	return r, err
}

func component(p domain.Plan, s snapshot.Snapshot, id string) (snapshot.Snapshot, bool) {
	if s.Scope != "bundle" {
		return s, id == "main"
	}
	for _, sub := range p.Subjects {
		if sub.Subject != id || sub.ID == "" {
			continue
		}
		// The combined snapshot contains the bytes. The plan contains their pinned metadata.
		sub.Files = nil
		for _, f := range s.Files {
			if strings.HasPrefix(f.Path, id+"/") {
				f.Path = strings.TrimPrefix(f.Path, id+"/")
				sub.Files = append(sub.Files, f)
			}
		}
		return sub, true
	}
	return snapshot.Snapshot{}, false
}

func (e Engine) extension(ctx context.Context, saved Saved, p domain.Plan, s snapshot.Snapshot, item domain.Scenario, c planner.Compiled, m *measurements) error {
	bad := errors.New("unsupported: invalid operation or component binding")
	sub, ok := component(p, s, item.Subject)
	if !ok {
		return bad
	}
	rev := sub.ID
	if sub.Scope == "branch" {
		rev = sub.HeadSHA
	}
	ext, op := c.Check.Extension, c.Check.Operations[0]
	if ext.Revision != "" && ext.Revision != rev {
		return bad
	}
	b := evidence.Binding{RunID: e.Run, SnapshotID: p.Snapshot, Subject: item.Subject, Service: c.Approval.Service.ID, Sample: "candidate", Revision: rev, Revisions: map[string]string{item.Subject: rev}, Units: map[string]evidence.Unit{ext.Unit: {Revision: rev, Digest: ext.BuildDigest}}}
	scope := evidence.Scope{Binding: b, Scenario: item.ID, Check: item.Check, Assertion: op.ID, Obligation: ext.Obligation, Attempt: "A-" + domain.Digest([]string{e.Run, p.Digest, item.ID})[:24], Actor: op.Roles[0], PlanDigest: domain.Digest([]any{item, c.Approval.Digest})}
	target := m4.Target{Scope: scope, Unit: ext.Unit, Fixture: ext.Fixture, Criterion: item.Criteria[0], Timeout: time.Duration(c.Check.Limits.Seconds) * time.Second}
	_, image, _ := strings.Cut(c.Check.Image, "@")
	open := e.Checks.OpenM4
	if open == nil {
		open = openM4
	}
	if c.Check.Executor == "mutation" && !e.Config.Checks.Mutations {
		return errors.New("unsupported: mutations disabled")
	}
	r, err := open(ctx, e.Config.Checks.Engine.Socket, c.Check.Executor, image)
	if err != nil || r.Engine == nil {
		return errors.New("isolation_unavailable")
	}
	r.Store, r.Now = e.Checks.Store, e.Now
	files := map[string][]byte{}
	for _, f := range sub.Files {
		if f.Omitted == "" && !f.Binary {
			files[f.Path] = f.Data
		}
	}
	var result m4.Result
	switch c.Check.Executor {
	case m4.Protocol:
		var recipe m4.CLI
		if schemas.Decode(ext.Parameters, &recipe) != nil || recipe.Image != "" {
			return bad
		}
		recipe.Image = image
		result = r.External(ctx, target, recipe)
	case "postgres":
		var recipe m4.Migration
		if schemas.Decode(ext.Parameters, &recipe) != nil || recipe.Image != "" || len(files[recipe.Up]) == 0 || recipe.Down != "" && len(files[recipe.Down]) == 0 {
			return bad
		}
		recipe.Image, recipe.Up, recipe.Down = image, string(files[recipe.Up]), string(files[recipe.Down])
		if recipe.Digest() != ext.BuildDigest {
			return bad
		}
		result = r.PostgreSQL(ctx, target, recipe)
	case "events":
		var data struct {
			Recipe                                            m4.EventRecipe
			ProducerDigest, ProducerSubject, ProducerRevision string
		}
		if schemas.Decode(ext.Parameters, &data) != nil || !slices.Contains(c.Approval.Service.UnitIDs(), data.Recipe.Producer) {
			return bad
		}
		producerRev := rev
		if data.ProducerSubject != "" && data.ProducerSubject != item.Subject {
			producer, ok := component(p, s, data.ProducerSubject)
			if !ok || producer.HeadSHA == "" || producer.HeadSHA != data.ProducerRevision {
				return bad
			}
			producerRev = producer.HeadSHA
			target.Revisions[data.ProducerSubject] = producerRev
		}
		for _, ac := range p.Criteria {
			if ac.ID != target.Criterion {
				continue
			}
			if len(target.Revisions) != max(1, len(ac.Subjects)) {
				return bad
			}
			for _, id := range ac.Subjects {
				if target.Revisions[id] == "" {
					return bad
				}
			}
		}
		target.Units[data.Recipe.Producer] = evidence.Unit{Revision: producerRev, Digest: data.ProducerDigest}
		if e.Checks.Events == nil {
			return errors.New("unsupported: event stand unavailable")
		}
		result = r.Events(ctx, target, data.Recipe, e.Checks.Events(target))
	case "mutation":
		var recipe m4.Mutation
		if schemas.Decode(ext.Parameters, &recipe) != nil {
			return bad
		}
		recipe.Enabled = true
		mutation := r.Mutate(ctx, target, recipe, files)
		m.limitations = append(m.limitations, fmt.Sprintf("mutation %s · %s · %s", item.ID, mutation.Outcome, mutation.ReasonCode))
		if mutation.Outcome == "invalid" || mutation.Outcome == "not_observed" || mutation.CleanupFailed {
			return bad
		}
		m.ran++
		return nil
	case "performance":
		var cfg struct {
			Package, Arch                 string
			Args                          []string
			Warmup, Repeats, MaxLatencyMS int
		}
		if schemas.Decode(ext.Parameters, &cfg) != nil || cfg.MaxLatencyMS < 0 || cfg.MaxLatencyMS > 600000 || sub.BaseSHA == "" || s.Scope == "bundle" || e.Checks.Base == nil {
			return bad
		}
		git := saved.Binding.Git
		git.Scope, git.Head, git.Base = "branch", sub.BaseSHA, sub.BaseSHA
		base, err := e.Checks.Base(ctx, git)
		if err != nil || base.HeadSHA != sub.BaseSHA {
			return bad
		}
		build := func(s snapshot.Snapshot) (gobuild.Binary, error) {
			dir, err := snapshot.Export(ctx, s, git.Repo)
			if err != nil {
				return gobuild.Binary{}, err
			}
			defer os.RemoveAll(dir)
			if r.Builder == nil {
				r.Builder = gobuild.Builder{}
			}
			return r.Builder.Build(ctx, gobuild.Request{Snapshot: dir, Package: cfg.Package, Arch: cfg.Arch})
		}
		prev, err := build(base)
		if err != nil {
			return bad
		}
		candidate, err := build(sub)
		if err != nil || ext.BuildDigest != "" && ext.BuildDigest != candidate.Digest {
			return bad
		}
		target.Units[ext.Unit] = evidence.Unit{Revision: rev, Digest: candidate.Digest}
		baseline := b.Clone()
		baseline.Sample, baseline.Revision, baseline.SnapshotID = "base", base.HeadSHA, base.ID
		baseline.Revisions[item.Subject] = base.HeadSHA
		baseline.Units[ext.Unit] = evidence.Unit{Revision: base.HeadSHA, Digest: prev.Digest}
		result = r.Measure(ctx, target, m4.Performance{Base: prev, Candidate: candidate, Baseline: baseline, Args: cfg.Args, Warmup: cfg.Warmup, Repeats: cfg.Repeats, MaxLatency: time.Duration(cfg.MaxLatencyMS) * time.Millisecond})
	default:
		return bad
	}
	o := result.Observation
	v := o.Domain()
	v.Revisions = o.Revisions
	if o.Environment.Isolation == "double" && p.Simulation && testing.Testing() {
		v.Verified = o.Confirmed && len(o.Evidence) > 0 && (o.Result == "satisfied" || o.Result == "violated")
		m.execution = "replay"
	} else if o.Environment.Isolation == "oci" && o.Environment.Execution == "real" {
		m.execution = "real"
	}
	m.observations = append(m.observations, v)
	m.evidence = append(m.evidence, o.Evidence...)
	if o.CleanupFailed || !v.Verified {
		return fmt.Errorf("M4 · %s · %s", result.Status, o.ReasonCode)
	}
	m.ran++
	return nil
}
