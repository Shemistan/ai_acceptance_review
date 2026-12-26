package eval

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/Shemistan/taskcheck/internal/app"
	"github.com/Shemistan/taskcheck/internal/checks"
	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/planner"
	"github.com/Shemistan/taskcheck/internal/scenario"
	"github.com/Shemistan/taskcheck/internal/snapshot"
	"github.com/Shemistan/taskcheck/internal/verdict"
)

// The test-only OCI transport cannot run in a shipped CLI. Replay replaces
// Engine.Review at the observation boundary, never the working OCI verifier.
type engine interface {
	Review(context.Context, app.Saved, snapshot.Snapshot) (domain.Report, error)
}

type replayEngine struct {
	catalogs planner.Catalogs
	recipes  recipes
	values   map[string]any
}

// Match operations and actor bindings, not model-supplied labels. Step IDs
// are local names. Keep their positions so two readings cannot be confused.
func actionKey(s scenario.Scenario, a scenario.Assertion) string {
	steps := map[string]int{}
	var operations []any
	for i, step := range s.Actions {
		steps[step.ID] = i + 1
		operations = append(operations, []any{step.Operation, step.Actor, step.Session, step.Args, steps[step.Independent], step.Requires})
	}
	name, field, _ := strings.Cut(a.Actual.Ref, ".")
	return domain.Digest([]any{s.Check, s.Principal, s.Fixture, s.Actors, s.Sessions, operations, steps[name], field})
}

func (r recipes) match(s scenario.Scenario, a scenario.Assertion) (recipe, bool) {
	key := actionKey(s, a)
	for _, d := range r {
		if d.signature == key {
			return d, true
		}
	}
	return recipe{}, false
}

func fixtureValues(s scenario.Scenario) scenario.Results {
	values := scenario.Results{}
	for _, step := range s.Actions {
		if step.Operation == "seed-order" {
			id := map[any]string{"active": "a", "archived": "b"}[step.Args["state"]]
			values[step.ID+".id"] = scenario.Value{Present: id != "", Data: id}
		}
	}
	return values
}
func (r replayEngine) Review(ctx context.Context, saved app.Saved, s snapshot.Snapshot) (domain.Report, error) {
	p := saved.Plan
	if !p.Evaluation || p.Snapshot != s.ID || p.Digest == "" || r.values == nil {
		return domain.Report{}, errors.New("unbound replay")
	}
	var observations []domain.Observation
	var evidence []string
	execution := "none"
	for _, item := range p.Scenarios {
		if err := ctx.Err(); err != nil {
			return domain.Report{}, err
		}
		bound, err := r.catalogs.Compile(p, item, nil, saved.Config.Checks.Allowed)
		if err != nil {
			return domain.Report{}, err
		}
		for _, a := range bound.Plan.Assertions {
			v := domain.Observation{Subject: "main", Snapshot: s.ID, Sample: "candidate", Scenario: item.ID, Assertion: a.ID, Obligation: a.Obligation, Comparator: a.Comparator, Kind: "behavior", Result: "not_observed", Reason: "missing_recording"}
			d, ok := r.recipes.match(bound.Plan.Scenario, a)
			actual, exists := r.values[d.name]
			if ok && exists {
				execution = "replay"
				if d.Visual {
					v.Kind = "visual"
				}
				typ := d.op.Outputs[d.Field]
				// Symbolic fixture IDs are local to this independent recording.
				results := fixtureValues(bound.Plan.Scenario)
				want, err := results.Resolve(a.Expected)
				if err != nil {
					return domain.Report{}, err
				}
				if a.Comparator == "phone_digits_v1" {
					want = bound.Approval.Service.Transport.Operations[d.op.ID].FixtureValue
					if _, array := actual.([]any); array {
						typ = "array<string>"
					}
				}
				cmp, err := scenario.Compare(a.Comparator, typ, scenario.Value{Present: true, Data: actual}, want)
				if err != nil {
					return domain.Report{}, err
				}
				if a.Comparator == "phone_digits_v1" && bound.Context.Requirements[a.Obligation].Effect == "absence" {
					cmp.Match = !cmp.Match
				}
				v.Result = "satisfied"
				if !cmp.Match {
					v.Result = "violated"
				}
				v.Verified, v.Reason = true, ""
				id := "E-" + domain.Digest([]any{p.ID, s.ID, bound.Plan.Digest, a.ID, actual})
				v.Evidence = []string{id}
				evidence = append(evidence, id)
				// Only a safe projection, never raw response data, reaches a reviewer.
				v.Actual, _ = json.Marshal(map[string]bool{"match": cmp.Match})
			}
			observations = append(observations, v)
		}
	}
	result := verdict.Evaluate(verdict.Input{Plan: p, Observations: observations, Evidence: evidence, Freshness: "current"})
	result.Execution = execution
	return result, nil
}

// A checks-only app.Engine never schedules model jobs. Keep every artifact
// private to this evaluation and out of the user's work ledger.
type artifacts map[string][]byte

func (a artifacts) Put(ctx context.Context, key string, data []byte) error {
	if _, ok := a[key]; ok {
		return errors.New("duplicate artifact")
	}
	a[key] = slices.Clone(data)
	return ctx.Err()
}
func (a artifacts) Get(ctx context.Context, key string) ([]byte, error) {
	return slices.Clone(a[key]), ctx.Err()
}

type checksLedger struct{}

func (checksLedger) Job(context.Context, string, string, domain.Job) error {
	return errors.New("unexpected model job")
}
func (checksLedger) Checkpoint(context.Context, string, string) ([]byte, error) { return nil, nil }

func (checksLedger) SaveCheckpoint(context.Context, string, string, any) error { return nil }

func (checksLedger) Stage(context.Context, string, string, any) error {
	return errors.New("unexpected model stage")
}
func (checksLedger) Jobs(context.Context, string) ([]domain.Job, error)     { return nil, nil }
func (checksLedger) SetState(context.Context, string, string, []byte) error { return nil }
func (checksLedger) Usage(context.Context, string) (domain.Usage, error)    { return domain.Usage{}, nil }

func sandboxEngine(c planner.Catalogs, cfg config.Config, r checks.Runner, now func() time.Time) engine {
	return app.Engine{Catalogs: c, Config: cfg, Run: "eval-" + rand.Text(), Ledger: checksLedger{}, Now: now,
		Freshness: func() string { return "current" },
		Checks:    &app.Execution{Store: artifacts{}, Open: func(context.Context, string) (checks.Runner, error) { return r, nil }},
	}
}

func unavailable(condition string, d recipe) bool {
	if len(d.Actions) == 0 {
		return true
	}
	switch condition {
	case "mask-off", "stub-only", "other-build":
		return true
	case "no-export", "no-roster":
		return d.op.Surface == "http_csv"
	case "no-reference", "other-renderer":
		return d.Visual && d.Fixture == "narrow"
	}
	return false
}

func (a *assessment) measure(ctx context.Context, e engine, repo string) (domain.Report, error) {
	p := a.plan
	p.Scenarios = nil
	for _, item := range a.plan.Scenarios {
		bound, err := a.catalogs.Compile(p, item, nil, a.cfg.Checks.Allowed)
		if err != nil {
			continue
		}
		blocked := false
		var matched []string
		for _, assertion := range bound.Plan.Assertions {
			d, ok := a.recipes.match(bound.Plan.Scenario, assertion)
			if ok {

				if unavailable(a.sample.condition, d) {
					blocked = true
				}
				expected, err := fixtureValues(bound.Plan.Scenario).Resolve(assertion.Expected)
				reference, _ := fixtureValues(d.scenario(domain.Obligation{})).Resolve(d.Expected)
				if !blocked && err == nil && d.Comparator == assertion.Comparator && domain.Digest(reference) == domain.Digest(expected) && bound.Context.Requirements[assertion.Obligation].Effect == d.Effect {
					matched = append(matched, d.name)
					a.keys[[2]string{item.ID, assertion.ID}] = d.name
				}
			} else if a.sample.condition != "" {
				blocked = true
			}
		}
		if blocked {
			p.Gaps = append(p.Gaps, domain.Missing("scenario", item.ID, strings.ReplaceAll(a.sample.condition, "-", "_"), "Нет данных для проверки", "Восстановить предусловия"))
			continue
		}
		if !a.sandbox || bound.Check.Executor != "browser" {
			a.planned = append(a.planned, matched...)
		}
		p.Scenarios = append(p.Scenarios, item)
	}
	p.Digest = domain.Digest([]any{p.Snapshot, p.Registries, p.Criteria, p.Scenarios})
	saved := app.Saved{Plan: p, Config: a.cfg}
	saved.Binding.Git.Repo = repo
	return e.Review(ctx, saved, a.snap)
}
