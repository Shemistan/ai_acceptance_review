package eval

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"time"

	"github.com/Shemistan/taskcheck/internal/app"
	"github.com/Shemistan/taskcheck/internal/checks"
	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/planner"
	"github.com/Shemistan/taskcheck/internal/policy"
	"github.com/Shemistan/taskcheck/internal/providers"
	"github.com/Shemistan/taskcheck/internal/snapshot"
	"github.com/Shemistan/taskcheck/schemas/v1"
)

type Options struct {
	Suite      string
	Sandbox    bool
	Live       bool
	Permission *Permission
	Now        func() time.Time
	// Private test seam. External callers cannot supply an offline provider.
	wrap func(providers.Provider) providers.Provider
}

type Permission struct {
	Config   config.Config
	Profile  string
	Provider providers.Provider
	MaxCalls int
	Preview  io.Writer
}

var ErrUnavailable = errors.New("evaluation dependency unavailable")

func (p *Permission) admit(ctx context.Context, n int) error {
	if n < 1 || p == nil || p.Preview == nil || p.Provider == nil || p.Profile == "" || p.MaxCalls < 1 {
		return errors.New("policy_denied: live requires an explicit profile, categories and series budget")
	}
	c := p.Config
	v, ok := c.Profiles[p.Profile]
	if !ok || !slices.Contains(c.Privacy.AllowedProfiles, p.Profile) || c.Privacy.Network != "allowlist" || c.Privacy.Models != "allowed_profiles" || v.Model == "default" || v.Model == "" || c.Limits.CostPolicy != "observe" || c.Limits.MaxCost != nil {
		return errors.New("policy_denied: explicit permitted model and enforceable limits required")
	}
	for _, class := range []string{"task", "metadata", "source", "artifacts"} {
		if !slices.Contains(v.DataClasses, class) {
			return fmt.Errorf("policy_denied: missing %s grant", class)
		}
	}
	for _, pattern := range c.Privacy.Exclude {
		if !policy.ValidGlob(pattern) {
			return errors.New("invalid exclusion pattern")
		}
	}
	if c.Limits.MaxCalls < 1 || c.Limits.MaxCalls > p.MaxCalls/n/4 {
		return errors.New("policy_denied: series budget cannot cover identical per-assessment limits")
	}
	if _, err := fmt.Fprintf(p.Preview, "Оценок %d, из них с моделями %d. Профиль %s, модель %s. До %d вызовов на оценку и %d на серию. Цена в USD неизвестна.\n", n*5, n*4, p.Profile, v.Model, c.Limits.MaxCalls, n*4*c.Limits.MaxCalls); err != nil {
		return err
	}
	caps, err := p.Provider.Probe(ctx, v)
	if err != nil || !caps.Structured || !caps.Text {
		return fmt.Errorf("%w: live profile", ErrUnavailable)
	}
	return nil
}

// Run never writes project state. Completion of the experiment is independent
// of the candidate exit codes in Results.
func Run(ctx context.Context, o Options) (Report, error) {
	in, close, err := load(ctx, o.Suite)
	if err != nil {
		return Report{}, err
	}
	defer close()
	return in.run(ctx, o)
}

func (in *inputs) run(ctx context.Context, o Options) (Report, error) {
	if o.Now == nil {
		o.Now = time.Now
	}
	order, err := in.suite.order()
	if err != nil {
		return Report{}, err
	}
	report := Report{Version: 1, SuiteVersion: in.suite.Version, Seed: in.suite.Seed, Repeats: in.suite.Repeats, Tasks: len(in.suite.Pairs), Simulation: !o.Live, Evaluation: true, Execution: "none", Registries: in.frozen.hashes, Inputs: maps.Clone(in.hashes), Projects: map[string]*Project{}}
	cfg := config.Defaults()
	snapshots := map[[2]string]snapshot.Snapshot{}
	for _, s := range order {
		if err = ctx.Err(); err != nil {
			return Report{}, err
		}
		key := [2]string{s.Project, s.variant}
		if _, ok := snapshots[key]; ok {
			continue
		}
		if _, ok := in.catalogs[s.Project]; !ok {
			return Report{}, errors.New("unknown frozen registry")
		}
		snap, err := capture(in.root, s.Project, s.variant)
		if err != nil {
			return Report{}, fmt.Errorf("snapshot %s: %w", s.ID, err)
		}
		if in.observations[snap.ID] == nil {
			return Report{}, fmt.Errorf("unsupported: unrecorded snapshot %s", snap.ID)
		}
		snapshots[key] = snap
		report.Projects[s.Project] = &Project{}
	}
	for _, p := range in.suite.Pairs {
		if len(in.controls[p.Task]) == 0 || len(in.recordings[p.Task].Blind) == 0 || len(in.recordings[p.Task].Reviewer) == 0 {
			return Report{}, fmt.Errorf("missing recordings: %s", p.ID)
		}
		a, b := snapshots[[2]string{p.Project, p.Variants[0]}], snapshots[[2]string{p.Project, p.Variants[1]}]
		if a.BaseSHA != b.BaseSHA || a.ID == b.ID {
			return Report{}, errors.New("invalid paired inputs")
		}
	}
	if o.Live {
		// A suite path is not permission to send arbitrary replacement source
		// trees or tickets. These manifests bind every allowed input by digest.
		if in.hashes["observations"] != "2e75673ff8ae2695226eef84df016b13da67259dde6038b5b5fb5d41dd789c52" || in.hashes["controls"] != "155f2897f61c37cad8f4e89a26a2437539bc6eb6472924d18f115bb5efc94e42" {
			return Report{}, errors.New("policy_denied: untrusted live corpus")
		}
		if err = o.Permission.admit(ctx, len(order)); err != nil {
			return Report{}, err
		}
		cfg = o.Permission.Config
		report.Profile = o.Permission.Profile
		report.RequestedModel = cfg.Profiles[report.Profile].Model
	} else {
		report.LiveSkipped = "--live not requested"
	}
	var runner checks.Runner
	if o.Sandbox {
		runner, err = app.OpenOCI(ctx, cfg.Checks.Engine.Socket)
		if err != nil {
			return Report{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
		}
		runner.Probe, err = checks.BuildProbe(ctx, runner.Arch)
		if err != nil {
			return Report{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
		}
	}
	started := map[string]time.Time{}
	for _, s := range order {
		snap := snapshots[[2]string{s.Project, s.variant}]
		c := planner.Catalogs{s.Project: in.catalogs[s.Project]}
		cfg.Checks.Mode = "sandbox"
		cfg.Checks.Allowed = nil
		for _, ck := range c[s.Project].Service.Checks {
			if ck.Executor != "go" {
				cfg.Checks.Allowed = append(cfg.Checks.Allowed, ck.ID)
			}
		}
		recipes := bind(in.conditions, c.Offer(cfg.Checks.Allowed))
		for _, strategy := range strategies {
			if err = ctx.Err(); err != nil {
				return Report{}, err
			}
			start := o.Now()
			if _, ok := started[s.Project]; !ok {
				started[s.Project] = start
			}
			a := newAssessment(s, snap, strategy, c, cfg, recipes, fmt.Sprintf("eval-%06d", len(report.Results)+1))
			a.plan.Simulation = !o.Live
			a.sandbox = o.Sandbox
			for _, f := range snap.Files {
				if policy.Excluded(f.Path, cfg.Privacy.Exclude) {
					a.plan.Gaps = append(a.plan.Gaps, domain.Missing("input", f.Path, "policy_denied", "Файл скрыт", "Сверить разрешения"))
				}
			}
			var control []string
			switch {
			case strategy.reviewers == 0:
				control = in.controls[s.Task]
			case o.Live:
				a.model, a.profile = o.Permission.Provider, o.Permission.Profile
			default:
				a.model = &replayModel{in.recordings[s.Task], recipes}
				if o.wrap != nil {
					a.model = o.wrap(a.model)
				}
			}
			var e engine = replayEngine{c, recipes, in.observations[snap.ID]}
			if o.Sandbox {
				e = sandboxEngine(c, cfg, runner, o.Now)
			}
			result, err := a.run(ctx, e, in.dir, control, start, o.Now, in.frozen.hashes[s.Project])
			if err != nil {
				return Report{}, fmt.Errorf("evaluation %s/%s: %w", s.ID, strategy.id, err)
			}
			if result.Execution != "none" {
				report.Execution = result.Execution
			}
			project := report.Projects[s.Project]
			if project.First == nil && len(result.Observed) > 0 {
				project.First = new(start.Sub(started[s.Project]).Milliseconds() + result.measured)
			}
			if !in.current(in.root, s.Project) {
				project.After = 1
			}
			report.Results = append(report.Results, result)
		}
	}
	if err = ctx.Err(); err != nil {
		return Report{}, err
	}
	if err = in.grade(&report); err != nil {
		return Report{}, err
	}
	report.summarize()
	return report, nil
}

func (a *assessment) run(ctx context.Context, e engine, dir string, control []string, start time.Time, now func() time.Time, registry string) (Result, error) {
	timeout, _ := time.ParseDuration(a.cfg.Limits.RunTimeout)
	child, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := a.prepare(child, control); err != nil {
		return Result{}, err
	}
	r, err := a.measure(child, e, dir)
	if err != nil {
		if ctx.Err() != nil {
			return Result{}, ctx.Err()
		}
		failed := domain.Report{Plan: a.plan, Jobs: a.jobs, Exit: 4}
		failed.Execution = "none"
		v := a.result(failed, now().Sub(start).Milliseconds(), registry)
		v.Failure = "execution_error"
		if child.Err() != nil {
			v.Failure = "timeout"
		}
		return v, nil
	}
	measured := now().Sub(start).Milliseconds()
	result := a.result(a.review(child, r), now().Sub(start).Milliseconds(), registry)
	result.measured = measured
	return result, ctx.Err()
}

func (r Report) JSON() ([]byte, error) {
	raw, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	if err = schemas.Validate("eval_report", raw); err != nil {
		return nil, err
	}
	return raw, nil
}
