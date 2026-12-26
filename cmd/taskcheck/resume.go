package main

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/Shemistan/taskcheck/internal/app"
	"github.com/Shemistan/taskcheck/internal/runner"
	"github.com/Shemistan/taskcheck/internal/snapshot"
	"github.com/Shemistan/taskcheck/internal/source"
	"github.com/Shemistan/taskcheck/internal/store"
)

// Before a plan exists keep the frozen requirements in private state.
// The snapshot is reconstructed from its inputs, never from saved code.
type pending struct {
	Saved           app.Saved
	Request         app.Request
	Text            []string
	Command, Parent string
}

func (s *session) checkpoint(ctx context.Context, a store.Action, saved app.Saved, req app.Request) error {
	saved.Plan.Snapshot = req.Snapshot.ID
	saved.Plan.ID, saved.Plan.Budget = a.Plan, a.Budget
	saved.Plan.Simulation = a.Meta.Simulation
	saved.Plan.ReviewType = a.Meta.ReviewType
	saved.Plan.Sources = req.Sources
	if req.Bundle != nil {
		for _, sub := range req.Bundle.Subjects {
			meta := snapshot.Snapshot{Subject: sub.ID, SubjectDigest: sub.Digest, Required: sub.Required}
			if sub.Snapshot != nil {
				meta.ID = sub.Snapshot.ID
			}
			saved.Plan.Subjects = append(saved.Plan.Subjects, meta)
		}
	}
	saved.Plan.Registries = catalogs(ctx, saved.Binding, saved.Config).Digests()
	req.Snapshot, req.Catalog = nil, nil
	v := pending{Saved: saved, Request: req, Command: a.Command, Parent: s.parent}
	for _, d := range req.Sources {
		v.Text = append(v.Text, d.Text)
	}
	return s.db.SaveCheckpoint(ctx, a.ID, "inputs", v)
}
func (s *session) resume(ctx context.Context) (int, error) {
	if s.has("config") {
		return 2, store.ErrConflict
	}
	st, err := s.db.Load(ctx, s.args[0], "")
	if err != nil {
		return failure(err)
	}
	if st.State == "finished" {
		return s.show(ctx, st.ID, "", true)
	}
	if st.State != "interrupted" {
		return 2, errors.New("resume: expected interrupted run")
	}
	saved, checksum, err := s.loadPlan(ctx, st.Plan)
	cmd, cmdErr := s.db.Command(ctx, st.ID)
	if cmdErr != nil {
		return failure(cmdErr)
	}
	var req app.Request
	if errors.Is(err, store.ErrMissing) {
		data, err := s.db.Checkpoint(ctx, st.ID, "inputs")
		if err != nil {
			return failure(err)
		}
		var v pending
		if json.Unmarshal(data, &v) != nil || len(v.Text) != len(v.Request.Sources) {
			return 4, store.ErrConflict
		}
		if cmd != v.Command {
			return 4, store.ErrConflict
		}
		saved, req, s.parent = v.Saved, v.Request, v.Parent
		for i, text := range v.Text {
			d := &req.Sources[i]
			if d.Digest != "" && source.Hash(text) != d.Digest {
				return 4, store.ErrConflict
			}
			d.Text = text
		}
		req.Catalog, _, err = roleCatalog(ctx, saved.Binding.Git.Repo, saved.Config)
		if err != nil {
			return 2, err
		}
	} else if err != nil {
		return failure(err)
	} else if cmd == "recheck" {
		data, err := s.db.Checkpoint(ctx, st.ID, "inputs")
		var v pending
		if err != nil || json.Unmarshal(data, &v) != nil || v.Parent == "" {
			return 4, store.ErrConflict
		}
		s.parent = v.Parent
	}
	snap, fresh := s.fresh(ctx, saved)
	if fresh != "current" {
		return 2, store.ErrConflict
	}
	if !saved.Plan.Simulation && saved.Binding.ConfigPath != "" && !runner.Outside(saved.Binding.Git.Repo, saved.Binding.ConfigPath) {
		return 2, store.ErrConflict
	}
	if cmd == "plan" && checksum != "" {
		if _, err = s.db.Resume(ctx, st.ID, s.has("retry-unknown")); err != nil {
			return failure(err)
		}
		raw, err := json.Marshal(saved.Plan)
		if err != nil {
			return 4, err
		}
		if err = s.db.SetState(ctx, st.ID, "finished", raw); err != nil {
			return failure(err)
		}
		return s.printPlan(saved, st.Request)
	}
	provider, err := s.provider(ctx, saved)
	if err != nil {
		return failure(err)
	}
	req.Snapshot = &snap
	req.DiffOnly = saved.Plan.ReviewType == "code_review"
	a := store.Action{ID: st.ID, Request: st.Request, Plan: st.Plan, Command: cmd, Project: st.Meta.Project, Checksum: checksum, Budget: saved.Plan.Budget}
	return s.perform(ctx, a, saved, req, provider, nil)
}
