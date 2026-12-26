package main

import (
	"context"
	"encoding/json"
	"maps"

	"github.com/Shemistan/taskcheck/internal/app"
	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/planner"
	"github.com/Shemistan/taskcheck/internal/registry"
	"github.com/Shemistan/taskcheck/internal/snapshot"
	"github.com/Shemistan/taskcheck/internal/store"
)

func resolveChecks(ctx context.Context, req *app.Request, execution app.Execution) {
	open := execution.Open
	if open == nil {
		open = app.OpenOCI
	}
	c := &req.Config.Checks
	box, err := open(ctx, c.Engine.Socket)
	if err != nil || box.Engine == nil {
		c.Mode = "off"
		req.Gaps = append(req.Gaps, domain.Missing("checks", "auto", "isolation_unavailable", "Docker Engine недоступен. Выполнен только статический разбор.", "Проверить доступность Docker Engine"))
		return
	}
	c.Mode = "sandbox"
}

func catalogs(ctx context.Context, b app.Binding, c config.Config) planner.Catalogs {
	if c.Checks.Mode != "sandbox" {
		return nil
	}
	files, err := registry.Open(b.Git.Repo)
	if err != nil {
		return nil
	}
	result := planner.Catalogs{}
	for _, a := range files.Approved(ctx, registry.Settings(c)) {
		result[a.Service.ID] = a
	}
	return result
}

func (s *session) prior(ctx context.Context, engine *app.Engine, settingsHash string) error {
	parent, err := s.db.Load(ctx, s.parent, "")
	if err != nil {
		return err
	}
	saved, _, err := s.loadPlan(ctx, parent.Plan)
	if err != nil {
		return err
	}
	var report domain.Report
	if json.Unmarshal(parent.Result, &report) != nil || report.RunID != s.parent {
		return store.ErrConflict
	}
	engine.Previous = &saved
	engine.Checks.Parent = &report
	opt := saved.Binding.Git
	if len(report.Subjects) == 1 && report.Subjects[0].Scope == "branch" && len(report.Evidence) > 0 && maps.Equal(report.Registries, engine.Catalogs.Digests()) && saved.Binding.SettingsHash == settingsHash {
		opt.Head, opt.Base = report.Subjects[0].HeadSHA, report.Subjects[0].BaseSHA
		old, err := snapshot.Capture(ctx, s.proc, opt)
		if err == nil && old.ID == report.Snapshot {
			engine.Checks.Control = &old
		}
	}
	return nil
}
