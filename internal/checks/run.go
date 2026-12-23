// Package checks executes frozen plans. Credentials, recipe bindings, controls
// and the artifact store are supplied by the kernel, never by a model.
package checks

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Shemistan/taskcheck/internal/evidence"
	"github.com/Shemistan/taskcheck/internal/gobuild"
	"github.com/Shemistan/taskcheck/internal/registry"
	"github.com/Shemistan/taskcheck/internal/sandbox"
	"github.com/Shemistan/taskcheck/internal/sandbox/dockerapi"
	"github.com/Shemistan/taskcheck/internal/scenario"
)

type CompiledScenario = scenario.Compiled
type Observation = evidence.Observation
type Evidence = evidence.Evidence

type Env struct {
	evidence.Binding
	SnapshotDir string
	Attempts    int
	// Controls run first. Only explicitly listed assertions are calibrated.
	Controls []Control
}

type Control struct {
	Env      Env
	Expected map[string]string // assertion ID -> satisfied or violated
}

type Runner struct {
	Engine   sandbox.Engine
	Arch     string
	Builder  Builder
	Probe    *Probe
	Store    evidence.Store
	Now      func() time.Time
	NewID    func() string
	Approval registry.Approval
	Context  scenario.Context
	Recipe   Recipe
	Test     *GoTest
	compare  compareFunc
	openPage pageFactory
}

type outcome struct {
	result, code         string
	facts                evidence.Facts
	expected, comparator string
	images               *evidence.Images
}

func gap(code string) outcome     { return outcome{result: "not_observed", code: code} }
func invalid(code string) outcome { return outcome{result: "invalid", code: code} }

type attempt struct {
	Runner
	plan          CompiledScenario
	env           Env
	id, source    string
	check         registry.Check
	ops           map[string]registry.Operation
	environment   evidence.Environment
	results       map[string]outcome
	cleanupFailed bool
}

// Run returns controls and then candidate/base attempts in assertion order.
// Only Observation.Domain().Verified may enter the working verdict. Failures
// to execute or retain evidence are represented on the affected assertions.
func (r Runner) Run(ctx context.Context, p CompiledScenario, env Env) ([]Observation, []Evidence) {
	if r.Now == nil {
		r.Now = time.Now
	}
	if r.NewID == nil {
		r.NewID = rand.Text
	}
	if r.Builder == nil {
		r.Builder = gobuild.Builder{}
	}
	if r.compare == nil {
		r.compare = scenario.Compare
	}
	var observations []Observation
	var records []Evidence
	calibration := map[string]outcome{}
	var brokenTest string
	run := func(e Env, control bool) []Observation {
		start := len(observations)
		for i := 0; i < max(1, min(e.Attempts, 32)); i++ {
			a := &attempt{Runner: r, plan: p, env: e, id: r.NewID(), results: map[string]outcome{}, ops: map[string]registry.Operation{}}
			a.env.Binding = e.Binding.Clone()
			a.environment.Isolation = "none"
			a.environment.Execution = "none"
			problem := a.execute(ctx)
			for _, assertion := range p.Assertions {
				out, ok := a.results[assertion.ID]
				if !ok {
					out = gap("missing_operation")
				}
				if problem.code != "" {
					out = problem
				}
				if !control {
					if bad, ok := calibration[assertion.ID]; ok && (bad.result == "invalid" || out.result == "satisfied" || r.Test != nil) {
						out.result, out.code = bad.result, bad.code
					}
					if r.Test != nil && out.result == "satisfied" && (brokenTest == "" || brokenTest != out.facts.TestDigest) {
						out.result, out.code = "not_observed", "sensitivity_unverified"
					}
				}
				o, ev := a.record(ctx, assertion, out)
				observations = append(observations, o)
				if ev.ID != "" {
					records = append(records, ev)
				}
			}
			if ctx.Err() != nil || problem.code != "" {
				break
			}
		}
		return observations[start:]
	}
	for _, c := range env.Controls {
		if c.Env.Sample != "control" || env.Sample != "candidate" || c.Env.RunID != env.RunID || c.Env.SnapshotID == env.SnapshotID || c.Env.Subject != env.Subject || c.Env.Service != env.Service {
			for _, s := range p.Assertions {
				calibration[s.ID] = invalid("binding_mismatch")
			}
			continue
		}
		for _, o := range run(c.Env, true) {
			want, ok := c.Expected[o.Assertion]
			if !ok {
				continue
			}
			if r.Test != nil && want == "violated" && o.Result == "violated" {
				if brokenTest != "" && brokenTest != o.Actual.TestDigest {
					calibration[o.Assertion] = invalid("test_bug")
				}
				brokenTest = o.Actual.TestDigest
			}
			if want != "violated" && want != "satisfied" || o.Result == "invalid" || want == "satisfied" && o.Result == "violated" {
				calibration[o.Assertion] = invalid("test_bug")
			} else if o.Result != want && calibration[o.Assertion].result != "invalid" {
				calibration[o.Assertion] = gap("sensitivity_unverified")
			}
		}
	}
	candidate := run(env, false)
	// Keep contradictory measurements in place. A later pass cannot erase
	// an independently confirmed violation, nor does an outage imply drift.
	outcomes := map[string]int{}
	for _, o := range candidate {
		switch o.Result {
		case "satisfied":
			outcomes[o.Assertion] |= 1
		case "violated":
			outcomes[o.Assertion] |= 2
		}
	}
	for i := range candidate {
		candidate[i].Unstable = outcomes[candidate[i].Assertion] == 3
	}
	return observations, records
}

func (a *attempt) prepare() outcome {
	p, e := a.plan, a.env
	if e.Subject != p.Subject || e.Service != p.Service || e.SnapshotDir == "" || len(e.Units) != len(p.Units) || len(p.Units) == 0 || e.Attempts < 0 || e.Attempts > 32 {
		return invalid("binding_mismatch")
	}
	for _, id := range p.Units {
		if e.Units[id].Revision == "" || e.Units[id].Revision != e.Revision {
			return invalid("binding_mismatch")
		}
	}
	if len(e.Revisions) != 1 {
		return gap("unsupported")
	}
	if e.Revisions[e.Subject] != e.Revision || !slices.Contains([]string{"candidate", "base", "control"}, e.Sample) || e.RunID == "" || e.SnapshotID == "" {
		return invalid("binding_mismatch")
	}
	if a.Test != nil {
		a.source = "go-test"
		if !a.Test.valid(p) {
			return invalid("contract_drift")
		}
		a.check.Limits.Seconds = a.Test.Seconds
	} else {
		compiled, err := scenario.Compile(a.Approval, p.Scenario, a.Context)
		if err != nil || compiled.Digest != p.Digest || compiled.RegistryDigest != p.RegistryDigest {
			return invalid("contract_drift")
		}
		a.plan = compiled
		if !slices.Equal(p.Units[1:], a.Recipe.EmbeddedUnits) {
			return gap("unsupported")
		}
		for _, c := range a.Approval.Service.Checks {
			if c.ID == p.Check {
				a.check = c
			}
		}
		for _, op := range a.check.Operations {
			if !op.Excluded {
				a.ops[op.ID] = op
			}
		}
		switch a.check.Executor {
		case "http":
			a.source = "go-service"
		case "browser":
			a.source = "browser"
			if a.openPage == nil && (!a.Recipe.Web.HostForTest || os.Getenv("TASKCHECK_ALLOW_HOST_BROWSER") != "1" || !hostEnabled) {
				return gap("isolation_unavailable")
			}
		default:
			return gap("unsupported")
		}
	}
	if a.Engine == nil {
		return gap("isolation_unavailable")
	}
	if client, ok := a.Engine.(*dockerapi.Client); !ok {
		if !testing.Testing() {
			return gap("isolation_unavailable")
		}
		a.environment.Isolation, a.environment.Execution = "double", "replay"
	} else {
		if client == nil || a.Arch != "" && a.Arch != client.Arch {
			return invalid("binding_mismatch")
		}
		a.Arch = client.Arch
		a.environment.Isolation = "oci"
	}
	return outcome{}
}

func (a *attempt) execute(ctx context.Context) outcome {
	if f := a.prepare(); f.code != "" {
		return f
	}
	pkg := a.Recipe.Package
	if a.Test != nil {
		pkg = a.Test.Package
	}
	if pkg == "" {
		pkg = "."
	}
	b, err := a.Builder.Build(ctx, gobuild.Request{Snapshot: a.env.SnapshotDir, Package: pkg, Arch: a.Arch, Test: a.Test != nil})
	if err != nil {
		if strings.Contains(err.Error(), "unsupported:") {
			return gap("unsupported")
		}
		return gap("environment_error")
	}
	if fmt.Sprintf("sha256:%x", sha256.Sum256(b.Data)) != b.Digest || len(b.Data) == 0 || b.Toolchain == "" {
		return invalid("binding_mismatch")
	}
	// A static client embedded by go:embed and its server share the same ELF.
	for id, u := range a.env.Units {
		if u.Digest != "" && u.Digest != b.Digest {
			return invalid("binding_mismatch")
		}
		u.Digest = b.Digest
		a.env.Units[id] = u
	}
	if !a.env.Binding.Valid() {
		return invalid("binding_mismatch")
	}
	l := sandbox.Labels{RunID: a.env.RunID, JobID: a.id, Created: a.Now()}
	if l.Validate() != nil {
		return invalid("binding_mismatch")
	}
	if a.Test == nil && a.Probe == nil {
		a.Probe, err = BuildProbe(ctx, a.Arch)
		if err != nil {
			return gap("environment_error")
		}
	}
	s := stand{engine: a.Engine, spec: sandbox.HardenedSpec("", l)}
	s.spec.Timeout = time.Duration(a.check.Limits.Seconds) * time.Second
	life, cancel := context.WithTimeout(ctx, s.spec.Timeout)
	defer cancel()
	// Stop the service before cancelling its supervisor. Reap also runs on a
	// failed image build, network creation or interrupted start.
	defer func() { a.cleanupFailed = s.close() != nil }()
	image, err := a.Engine.BuildImageFromScratch(life, b.Data, l)
	if err != nil || !sandbox.ValidDigest(image) {
		return gap("environment_error")
	}
	a.environment.ImageDigest, a.environment.Toolchain, a.environment.BuildLocation = image, b.Toolchain, "host"
	s.spec.Image = image
	if a.Test != nil {
		return a.tests(life, &s)
	}
	proc := a.Approval.Service.Processes[0]
	if err = s.start(life, a.Runner, proc.Start[1:]); err != nil {
		return gap("environment_error")
	}
	if a.environment.Isolation == "oci" && a.source != "browser" {
		a.environment.Execution = "real"
	}
	if f := a.ready(life, s.request, proc.Ready); f.code != "" {
		return f
	}
	if a.source == "browser" {
		return a.web(life, s.request)
	}
	return a.http(life, s.request)
}

func (a *attempt) record(ctx context.Context, v scenario.Assertion, out outcome) (Observation, Evidence) {
	scope := evidence.Scope{
		Binding: a.env.Binding.Clone(), Scenario: a.plan.ID, Check: a.plan.Check,
		Assertion: v.ID, Obligation: v.Obligation, Actor: v.Actor, Session: v.Session,
		Attempt: a.id, PlanDigest: a.plan.Digest,
	}
	kind := "behavior"
	if out.comparator == "png_pixelmatch_v1" {
		kind = "visual"
	}
	if a.Test != nil {
		kind = "measurement"
	}
	if out.comparator == "" {
		out.comparator = v.Comparator
	}
	step, _, _ := strings.Cut(v.Actual.Ref, ".")
	principal, op := a.plan.Principal, ""
	for _, act := range a.plan.Actions {
		if act.ID == step {
			op = act.Operation
		}
	}
	for _, actor := range a.plan.Actors {
		if actor.ID == v.Actor {
			principal = actor.Role
		}
	}
	record := evidence.Record{
		Scope: scope, Criterion: v.Criterion, Policy: v.Policy, Kind: kind, Source: a.source,
		Operation: op, Step: step, Surface: v.Surface, Principal: principal, Fixture: a.plan.Fixture,
		RecipeVersion: 1, Comparator: out.comparator, Version: v.Version,
		Preconditions: slices.Clone(v.Preconditions), Confirmed: out.result == "satisfied" || out.result == "violated",
		Expected: out.expected, Actual: out.facts, Environment: a.environment, Result: out.result,
		ReasonCode: out.code, Reason: strings.ReplaceAll(out.code, "_", " "),
		ObservedAt: a.Now().UTC(), CleanupFailed: a.cleanupFailed,
	}
	o := Observation{Record: record}
	if !scope.Valid() || scope.PlanDigest == "" || record.Environment.ImageDigest == "" {
		return o, Evidence{}
	}
	e, err := evidence.Save(ctx, a.Store, record, out.images)
	if err != nil {
		if o.Confirmed {
			o.Result, o.ReasonCode, o.Reason = "not_observed", "artifact_unavailable", "cannot retain safe artifact"
		}
		return o, Evidence{}
	}
	o.Evidence = []string{e.ID}
	return evidence.Verify(ctx, a.Store, scope, o, e), e
}
