package checks

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Shemistan/taskcheck/internal/checks/probe"
	"github.com/Shemistan/taskcheck/internal/evidence"
	"github.com/Shemistan/taskcheck/internal/gobuild"
	"github.com/Shemistan/taskcheck/internal/registry"
	"github.com/Shemistan/taskcheck/internal/sandbox"
	"github.com/Shemistan/taskcheck/internal/scenario"
)

type container struct {
	stdout []byte
	exit   int
	err    error
}

func (c container) Wait(context.Context) (int, error)            { return c.exit, c.err }
func (c container) Logs(context.Context) ([]byte, []byte, error) { return c.stdout, nil, nil }
func (c container) Stop(context.Context) error                   { return nil }

type engine struct {
	t       *testing.T
	p       *Probe
	handler http.Handler
	jobs    []sandbox.Labels
	tests   []container
	builds  []gobuild.Request
}

func hash(data []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(data)) }
func (e *engine) Build(_ context.Context, q gobuild.Request) (gobuild.Binary, error) {
	e.builds = append(e.builds, q)
	data := []byte(q.Snapshot)
	return gobuild.Binary{Data: data, Digest: hash(data), Toolchain: "go1.27.5"}, nil
}
func (e *engine) ImagePresent(context.Context, string) (bool, error) { return true, nil }
func (e *engine) BuildImageFromScratch(_ context.Context, b []byte, l sandbox.Labels) (string, error) {
	return hash(b), l.Validate()
}
func (e *engine) CreateNetwork(context.Context, sandbox.Labels) (string, error) {
	return strings.Repeat("1", 64), nil
}
func (e *engine) Reap(_ context.Context, l sandbox.Labels) error {
	e.jobs = append(e.jobs, l)
	return nil
}
func (e *engine) Run(ctx context.Context, s sandbox.ContainerSpec) (sandbox.Container, error) {
	if err := s.Validate(); err != nil {
		e.t.Fatal(err)
	}
	if s.NetworkMode == "none" {
		if !slices.Equal(s.Args, []string{"-test.count=1", "-test.v=test2json", "-test.run=^TestSample$"}) {
			e.t.Fatal(s.Args)
		}
		c := e.tests[0]
		e.tests = e.tests[1:]
		return c, nil
	}
	if s.NetworkAlias == "service" {
		if s.Image == hash(e.p.binary) || !slices.Equal(s.Args, []string{"-addr", ":8080"}) {
			e.t.Fatal(s)
		}
		return container{}, nil
	}
	if s.Image != hash(e.p.binary) || len(s.Args) != 1 {
		e.t.Fatal(s)
	}
	data, err := probe.Open(e.p.channel, s.Args[0], nil)
	var q probe.Request
	if err != nil || json.Unmarshal(data, &q) != nil {
		e.t.Fatal("probe wire format", err)
	}
	req := httptest.NewRequestWithContext(ctx, q.Method, q.Path, bytes.NewReader(q.Body))
	req.Header = q.Header
	w := httptest.NewRecorder()
	if q.Path == "/ready" || q.Path == "/" {
		w.WriteHeader(200)
	} else {
		e.handler.ServeHTTP(w, req)
	}
	res := w.Result()
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, probe.MaxBody+1))
	reply, _ := json.Marshal(probe.Response{Status: res.StatusCode, Header: res.Header, Body: body[:min(probe.MaxBody, len(body))], Incomplete: len(body) > probe.MaxBody})
	return container{stdout: []byte(probe.Seal(e.p.channel, reply, []byte(s.Args[0])))}, nil
}

func fileStore(t *testing.T) evidence.Files {
	t.Helper()
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return evidence.Files{Root: root}
}

func double(t *testing.T, h http.Handler) (Runner, *engine) {
	c, err := probe.Channel(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	p := &Probe{"arm64", []byte("trusted"), c}
	e := &engine{t: t, p: p, handler: h}
	id := 0
	return Runner{Engine: e, Builder: e, Arch: "arm64", Probe: p, Store: fileStore(t), Now: func() time.Time { return time.Unix(1234, 0) }, NewID: func() string { id++; return fmt.Sprint("job-", id) }}, e
}

func environment(p CompiledScenario) Env {
	b := evidence.Binding{Subject: p.Subject, Service: p.Service, Sample: "candidate", RunID: "run", SnapshotID: "snap", Revision: "revision", Revisions: map[string]string{p.Subject: "revision"}, Units: map[string]evidence.Unit{}}
	for _, unit := range p.Units {
		b.Units[unit] = evidence.Unit{Revision: "revision"}
	}
	return Env{SnapshotDir: "snapshot", Binding: b}
}

func control(p CompiledScenario, expected map[string]string) Control {
	e := environment(p)
	e.Sample = "control"
	e.SnapshotID, e.SnapshotDir = "broken", "old"
	e.Revision = "old"
	e.Revisions[p.Subject] = "old"
	for k := range e.Units {
		e.Units[k] = evidence.Unit{Revision: "old"}
	}
	return Control{e, expected}
}

type catalog struct {
	service registry.Service
	plan    scenario.Scenario
	context scenario.Context
	recipe  Recipe
}

func newCatalog(service, role string) *catalog {
	check := registry.Check{ID: "run", Executor: "http", Image: "offline@sha256:" + strings.Repeat("a", 64), Env: []string{}, Limits: registry.Limits{Steps: 64, Rows: 100, Seconds: 90}}
	svc := registry.Service{Version: 1, Revision: 1, Subject: "main", ID: service, Processes: []registry.Process{{Unit: "app", Build: []string{"go", "build", "."}, Start: []string{"./server", "-addr", ":8080"}, Ready: "/ready", Depends: []string{}}}, Stop: []string{"app"}, Roles: map[string]string{role: "session"}, Fixtures: []string{"synthetic"}, Cleanup: "dispose", Checks: []registry.Check{check}}
	s := scenario.Scenario{ID: "case", Check: "run", Subject: "main", Service: service, Units: []string{"app"}, Principal: role, Fixture: "synthetic", Actors: []scenario.Actor{}, Sessions: []scenario.Session{}}
	return &catalog{svc, s, scenario.Context{Allowed: []string{"run"}, Requirements: map[string]scenario.Requirement{}}, Recipe{Roles: map[string]Identity{}, Operations: map[string]Binding{}, Independent: map[string]string{}, Requires: map[string][]string{}}}
}
func (c *catalog) op(id, surface, path string, outputs, extract map[string]string, comparators ...string) *registry.Operation {
	ck := &c.service.Checks[0]
	role := c.plan.Principal
	if role == "" {
		role = c.plan.Actors[0].Role
	}
	op := registry.Operation{ID: id, Effect: "read", Surface: surface, Method: "GET", Path: path, Roles: []string{role}, Inputs: map[string]registry.Input{}, Outputs: outputs, Extract: extract, Comparators: append([]string{}, comparators...), Preconditions: []string{}, Next: []string{}}
	ck.Operations = append(ck.Operations, op)
	return &ck.Operations[len(ck.Operations)-1]
}
func (c *catalog) step(id, op string, args map[string]any) *scenario.Action {
	if args == nil {
		args = map[string]any{}
	}
	c.plan.Actions = append(c.plan.Actions, scenario.Action{ID: id, Operation: op, Args: args})
	return &c.plan.Actions[len(c.plan.Actions)-1]
}
func (c *catalog) assert(id, criterion, ref, cmp, effect string, want any) {
	step, _, _ := strings.Cut(ref, ".")
	var action scenario.Action
	for _, v := range c.plan.Actions {
		if v.ID == step {
			action = v
		}
	}
	var op registry.Operation
	for _, v := range c.service.Checks[0].Operations {
		if v.ID == action.Operation {
			op = v
		}
	}
	v := scenario.Assertion{ID: id, Obligation: id, Criterion: criterion, Actor: action.Actor, Session: action.Session, Surface: op.Surface, Preconditions: op.Preconditions, Actual: scenario.Ref{Ref: ref}, Expected: want, Comparator: cmp, Version: 1, Sources: []string{"ticket"}}
	c.plan.Assertions = append(c.plan.Assertions, v)
	c.context.Requirements[id] = scenario.Requirement{Criterion: criterion, Effect: effect, Sources: v.Sources}
}
func (c *catalog) compile(t *testing.T, r *Runner) CompiledScenario {
	t.Helper()
	ck := &c.service.Checks[0]
	var all []string
	for _, op := range ck.Operations {
		all = append(all, op.ID)
	}
	ck.First = all
	for i := range ck.Operations {
		ck.Operations[i].Next = all
	}
	r.Approval = registry.Approval{Service: c.service, Digest: c.service.Digest()}
	r.Context = c.context
	r.Recipe = c.recipe
	p, err := scenario.Compile(r.Approval, c.plan, r.Context)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func run(t *testing.T, r Runner, c *catalog) []Observation {
	t.Helper()
	p := c.compile(t, &r)
	obs, ev := r.Run(t.Context(), p, environment(p))
	if len(obs) != len(p.Assertions) || len(obs) != len(ev) {
		t.Fatalf("missing evidence: %+v", obs)
	}
	for _, o := range obs {
		if o.Environment.Isolation != "double" || o.Environment.Execution != "replay" || o.Domain().Verified {
			t.Fatal(o)
		}
	}
	return obs
}

func results(t *testing.T, obs []Observation, want ...string) {
	t.Helper()
	if len(obs) != len(want) {
		t.Fatalf("got %d, want %d observations", len(obs), len(want))
	}
	for i, o := range obs {
		if o.Result != want[i] {
			t.Fatalf("%s got %s (%s), want %s: %+v", o.Assertion, o.Result, o.ReasonCode, want[i], o)
		}
	}
}

func goPlan(r *Runner) CompiledScenario {
	r.Test = &GoTest{Subject: "main", Service: "lib", Unit: "app", Check: "tests", Obligation: "o", Criterion: "ac", Package: ".", Name: "TestSample", Seconds: 30}
	return r.Test.Plan()
}
func testDir(t *testing.T, body string) string {
	dir := t.TempDir()
	if err := os.WriteFile(dir+"/sample_test.go", []byte("package sample\nfunc TestSample(t *testing.T){"+body+"}"), 0600); err != nil {
		t.Fatal(err)
	}
	return dir
}
func frames(status string) container {
	exit := 0
	if status == "FAIL" {
		exit = 1
	}
	return container{stdout: []byte("\x16=== RUN   TestSample\n\x16--- " + status + ": TestSample (0s)\n"), exit: exit}
}

func TestT21_T51_FreshTestProcess(t *testing.T) {
	cached := frames("PASS")
	cached.stdout = append(cached.stdout, []byte("ok (cached)\n")...)
	for reason, example := range map[string]container{"cached": cached, "skipped": frames("SKIP"), "no_tests": {}, "environment_error": {err: context.DeadlineExceeded}, "sensitivity_unverified": frames("PASS")} {
		t.Run(reason, func(t *testing.T) {
			r, e := double(t, nil)
			e.tests = []container{example}
			p := goPlan(&r)
			env := environment(p)
			env.SnapshotDir = testDir(t, "check(t)")
			obs, _ := r.Run(t.Context(), p, env)
			results(t, obs, "not_observed")
			if obs[0].ReasonCode != reason || len(e.jobs) != 1 || !e.builds[0].Test {
				t.Fatal(obs, e.jobs)
			}
		})
	}
}

func TestT36_T41_KnownDefect(t *testing.T) {
	for _, failing := range []bool{false, true} {
		r, e := double(t, nil)
		p := goPlan(&r)
		env := environment(p)
		env.Controls = []Control{control(p, map[string]string{"executed": "violated"})}
		env.SnapshotDir = testDir(t, "check(t)")
		env.Controls[0].Env.SnapshotDir = testDir(t, "check(t)")
		e.tests = []container{frames("PASS"), frames("PASS")}
		if failing {
			e.tests[0] = frames("FAIL")
		}
		obs, ev := r.Run(t.Context(), p, env)
		if failing {
			results(t, obs, "violated", "satisfied")
		} else {
			results(t, obs, "satisfied", "not_observed")
		}
		if len(ev) != 2 || ev[0].Sample != "control" || obs[1].Verified || e.builds[0].Snapshot != env.Controls[0].Env.SnapshotDir {
			t.Fatal(obs, ev)
		}
	}
}

func TestT41_StubCannotInheritControl(t *testing.T) {
	for _, body := range []string{"", "checkOther(t)"} {
		r, e := double(t, nil)
		p := goPlan(&r)
		env := environment(p)
		env.Controls = []Control{control(p, map[string]string{"executed": "violated"})}
		env.SnapshotDir = testDir(t, body)
		env.Controls[0].Env.SnapshotDir = testDir(t, "check(t)")
		e.tests = []container{frames("FAIL"), frames("PASS")}
		obs, _ := r.Run(t.Context(), p, env)
		results(t, obs, "violated", "not_observed")
	}
}
