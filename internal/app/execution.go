package app

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/Shemistan/taskcheck/internal/browser"
	"github.com/Shemistan/taskcheck/internal/checks"
	"github.com/Shemistan/taskcheck/internal/checks/m4"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/evidence"
	"github.com/Shemistan/taskcheck/internal/planner"
	"github.com/Shemistan/taskcheck/internal/sandbox/dockerapi"
	"github.com/Shemistan/taskcheck/internal/snapshot"
)

type Execution struct {
	OpenM4  func(context.Context, string, string, string) (m4.Runner, error)
	Events  func(m4.Target) m4.EventStand
	Base    func(context.Context, snapshot.Options) (snapshot.Snapshot, error)
	Open    func(context.Context, string) (checks.Runner, error)
	Store   evidence.Store
	Control *snapshot.Snapshot
	Parent  *domain.Report
	Web     func(*checks.Web, domain.Scenario)
}

type measurements struct {
	observations []domain.Observation
	evidence     []string
	execution    string
	ran          int
	limitations  []string
}

func OpenOCI(ctx context.Context, socket string) (checks.Runner, error) {
	client, err := dockerapi.New(ctx, socket)
	if err != nil {
		return checks.Runner{}, err
	}
	return checks.Runner{Engine: client, Arch: client.Arch}, nil
}

func environment(run string, s snapshot.Snapshot, dir, sample string, plan checks.CompiledScenario) checks.Env {
	revision := s.ID
	if s.Scope == "branch" {
		revision = s.HeadSHA
	}
	b := evidence.Binding{RunID: run, SnapshotID: s.ID, Subject: plan.Subject, Service: plan.Service, Sample: sample, Revision: revision, Revisions: map[string]string{plan.Subject: revision}, Units: map[string]evidence.Unit{}}
	for _, id := range plan.Units {
		b.Units[id] = evidence.Unit{Revision: revision}
	}
	return checks.Env{Binding: b, SnapshotDir: dir}
}

func configure(r *checks.Runner, c planner.Compiled, s domain.Scenario, p domain.Plan) (checks.CompiledScenario, error) {
	svc := c.Approval.Service
	t := svc.Transport
	proc := svc.Processes[0]
	if c.Check.Image != dockerapi.ScratchTemplate() || len(proc.Start) == 0 || !slices.Equal(proc.Build, []string{"go", "build", "."}) || proc.Start[0] != "./server" || len(c.Check.Env) > 0 || svc.Cleanup != "dispose" {
		return c.Plan, errors.New("unsupported process")
	}
	for _, child := range svc.Processes[1:] {
		if len(child.Build) > 0 || !slices.Equal(child.Start, []string{"embedded"}) {
			return c.Plan, errors.New("unsupported process")
		}
	}
	r.Approval, r.Context = c.Approval, c.Context
	r.Recipe = checks.Recipe{EmbeddedUnits: svc.UnitIDs()[1:], Roles: t.Roles, Fixtures: t.Fixtures, Operations: t.Operations, Requires: map[string][]string{}, Independent: map[string]string{}}
	if c.Check.Executor == "go" {
		for _, o := range p.Obligations {
			if o.Subject == s.Subject && o.Criterion == s.Criteria[0] {
				r.Test = &checks.GoTest{Subject: s.Subject, Service: svc.ID, Unit: proc.Unit, Check: s.Check, Obligation: o.ID, Criterion: o.Criterion, Name: c.Check.TestName, Package: ".", Seconds: c.Check.Limits.Seconds}
				return r.Test.Plan(), nil
			}
		}
		return c.Plan, errors.New("unknown Go test scope")
	}
	for _, step := range c.Plan.Actions {
		r.Recipe.Requires[step.ID] = step.Requires
		r.Recipe.Independent[step.ID] = step.Independent
	}
	if c.Check.Executor == "browser" {
		if t.Web == nil || t.Web.Viewports[c.Plan.Fixture].Width == 0 {
			return c.Plan, errors.New("unsupported viewport")
		}
		w := t.Web
		r.Recipe.Web = checks.Web{Ready: w.Ready, Assets: w.Assets, Operations: w.Operations, Config: browser.Config{Viewport: w.Viewports[c.Plan.Fixture], DPR: 1, Locale: "ru-RU", Timezone: "UTC", Theme: "light"}}
	}
	return c.Plan, nil
}

func (x *Execution) expected(p domain.Plan, s domain.Scenario) map[string]string {
	if x.Parent == nil {
		return nil
	}
	for _, old := range x.Parent.Scenarios {
		if old.ID == s.ID && domain.Digest(old) == domain.Digest(s) && domain.Digest(x.Parent.Registries) == domain.Digest(p.Registries) {
			expected := map[string]string{}
			for _, obs := range x.Parent.Observations {
				if obs.Scenario == s.ID && obs.Sample == "candidate" && obs.Verified && obs.Result == "violated" {
					expected[obs.Assertion] = "violated"
				}
			}
			return expected
		}
	}
	return nil
}

func (e Engine) measure(ctx context.Context, saved Saved, p *domain.Plan, s snapshot.Snapshot) measurements {
	m := measurements{execution: "none"}
	// M1 recordings may include legacy scenario names without a registry.
	if p.Simulation && len(p.Registries) == 0 && len(p.Scenarios) > 0 {
		m.execution = "replay"
	}
	x := e.Checks
	if e.Config.Checks.Mode != "sandbox" || len(e.Catalogs) == 0 || len(p.Scenarios) == 0 || x == nil {
		switch {
		case e.Config.Checks.Mode == "off":
			m.limitations = append(m.limitations, "Статический разбор. Выполнение проверок выключено.")
		case len(e.Catalogs) == 0:
			m.limitations = append(m.limitations, "Статический разбор. Нет утверждённого реестра сервиса для текущих настроек.")
		default:
			m.limitations = append(m.limitations, "Статический разбор. Нет разрешённых сценариев для исполнения.")
		}
		return m
	}
	fail := func(code, reason string) measurements {
		p.Gaps = append(p.Gaps, domain.Missing("checks", p.ID, code, reason, "Проверить доступность OCI и утверждённого рецепта"))
		return m
	}
	if p.Snapshot != s.ID || p.Digest == "" {
		return fail("source_changed", "Снимок расходится с планом")
	}
	var regular []domain.Scenario
	for _, item := range p.Scenarios {
		compiled, err := e.Catalogs.Compile(*p, item, saved.Rules, e.Config.Checks.Allowed)
		if err != nil {
			continue
		}
		if compiled.Check.Extension == nil {
			regular = append(regular, item)
			continue
		}
		if err := e.extension(ctx, saved, *p, s, item, compiled, &m); err != nil {
			p.Gaps = append(p.Gaps, domain.Missing("scenario", item.ID, "unsupported", err.Error(), "Проверить рецепт и привязку сборки"))
		}
	}
	if len(regular) == 0 {
		return m
	}
	dirs := map[string]string{}
	var control string
	if x.Control != nil && x.Control.ID != s.ID {
		control, _ = snapshot.Export(ctx, *x.Control, saved.Binding.Git.Repo)
		if control != "" {
			defer os.RemoveAll(control)
		}
	}
	open := x.Open
	if open == nil {
		open = OpenOCI
	}
	base, err := open(ctx, e.Config.Checks.Engine.Socket)
	if err != nil || base.Engine == nil {
		return fail("isolation_unavailable", "Docker Engine недоступен. Обязательные проверки не выполнены.")
	}
	base.Store = x.Store
	if base.Now == nil {
		base.Now = e.Now
	}
	for _, item := range regular {
		c, err := e.Catalogs.Compile(*p, item, saved.Rules, e.Config.Checks.Allowed)
		if err != nil {
			continue
		}
		sub, ok := component(*p, s, item.Subject)
		if !ok {
			continue
		}
		dir := dirs[item.Subject]
		if dir == "" {
			dir, err = snapshot.Export(ctx, sub, saved.Binding.Git.Repo)
			if err != nil {
				p.Gaps = append(p.Gaps, domain.Missing("subject", item.Subject, "unsupported", "Нельзя безопасно подготовить полный снимок", "Проверить состав файлов"))
				continue
			}
			defer os.RemoveAll(dir)
			dirs[item.Subject] = dir
		}
		r := base
		plan, err := configure(&r, c, item, *p)
		if err != nil {
			p.Gaps = append(p.Gaps, domain.Missing("scenario", item.ID, "unsupported", err.Error(), "Сверить рецепт запуска"))
			continue
		}
		if c.Check.Executor == "browser" && x.Web != nil && p.Simulation && testing.Testing() {
			x.Web(&r.Recipe.Web, item)
		}
		if r.Test == nil && base.Probe == nil && c.Check.Executor != "browser" {
			base.Probe, err = checks.BuildProbe(ctx, r.Arch)
			if err != nil {
				return fail("environment_error", "Не удалось собрать доверенный HTTP-клиент")
			}
			r.Probe = base.Probe
		}
		if c.Check.Executor == "browser" && saved.Binding.DesignRoot != "" {
			r.Recipe.Web.References = saved.Binding.References
			r.Recipe.Web.ReferenceRoot = saved.Binding.DesignRoot
		}
		env := environment(e.Run, sub, dir, "candidate", plan)
		env.SnapshotID = p.Snapshot
		if want := x.expected(*p, item); len(want) > 0 && control != "" {
			env.Controls = []checks.Control{{Env: environment(e.Run, *x.Control, control, "control", plan), Expected: want}}
		}
		obs, records := r.Run(ctx, plan, env)
		for _, record := range records {
			m.evidence = append(m.evidence, record.ID)
		}
		ran := false
		for _, o := range obs {
			v := o.Domain()
			if s.Scope == "bundle" {
				v.Revisions = o.Revisions
			}
			if o.Environment.ImageDigest != "" && o.Sample == "candidate" {
				switch o.Environment.Isolation {
				case "oci":
					if o.Environment.Execution == "real" {
						m.execution = "real"
						ran = true
					}
				case "double":
					if p.Simulation && testing.Testing() && o.Environment.Execution == "replay" {
						m.execution = "replay"
						ran = true
						v.Verified = o.Confirmed && o.Source != "go-test" && len(o.Evidence) > 0 && (o.Result == "violated" || o.Result == "satisfied")
					}
				case "host_browser":
					m.limitations = append(m.limitations, "isolation_degraded · браузер хоста не подтверждает рабочую приёмку.")
				}
			}
			if o.CleanupFailed {
				p.Gaps = append(p.Gaps, domain.Missing("scenario", item.ID, "cleanup_failed", "Ошибка очистки стенда", "Проверить ресурсы запуска по меткам"))
			}
			m.observations = append(m.observations, v)
		}
		if ran {
			m.ran++
		}
	}
	return m
}
