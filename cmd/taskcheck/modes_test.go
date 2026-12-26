package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/planner"
	"github.com/Shemistan/taskcheck/internal/providers"
	"github.com/Shemistan/taskcheck/internal/routing"
	"github.com/Shemistan/taskcheck/internal/runner"
	"github.com/Shemistan/taskcheck/internal/store"
)

func saveConfig(t *testing.T, c config.Config) {
	t.Helper()
	write(t, filepath.Join(config.Dir(), "config.yaml"), encodeTest(t, c))
	if _, err := config.Load(t.Context(), "", true); err != nil {
		t.Fatal(err)
	}
}
func encodeTest(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
func testSettings(t *testing.T) config.Config {
	t.Helper()
	c, err := config.Load(t.Context(), "", true)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

type localModel struct {
	mu        sync.Mutex
	calls     []providers.Invocation
	scenarios []domain.Scenario
}

func (*localModel) Probe(context.Context, config.Profile) (providers.Capabilities, error) {
	return providers.Capabilities{Local: true, Text: true, Structured: true}, nil
}
func (m *localModel) Run(_ context.Context, req providers.Invocation) (providers.Completion, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls = append(m.calls, req)
	raw := []byte(`{"schema_version":1,"candidates":[],"limitations":[]}`)
	switch req.Purpose {
	case "plan":
		var packet planner.Packet
		if err := json.Unmarshal(req.Data, &packet); err != nil {
			return providers.Completion{}, err
		}
		resp := routing.Response{Version: 1, Assignments: []routing.Proposal{}, Scenarios: append([]domain.Scenario{}, m.scenarios...)}
		for _, q := range packet.Questions {
			if len(q.Options) == 0 || !q.Required {
				continue
			}
			op := q.Options[0]
			resp.Assignments = append(resp.Assignments, routing.Proposal{Question: q.ID, Role: op.Role, Profile: op.Profiles[0], Risk: q.Risk, Fact: q.Fact, Reason: "Проверить условие по фактам проекта"})
		}
		raw, _ = json.Marshal(resp)
	case "review":
	default:
		return providers.Completion{}, providers.ErrInvalid
	}
	return providers.Completion{Result: raw, Model: "recorded"}, nil
}

func dispatchTest(t *testing.T, f fixture, m *localModel, tr http.RoundTripper, want int, dst any, args ...string) error {
	t.Helper()
	o, err := parse(append(args, "--demo", f.answers, "--format", "json"))
	if err != nil {
		t.Fatal(err)
	}
	o.demoProvider, o.transport = m, tr
	var out bytes.Buffer
	code, err := execute(t.Context(), o, nil, &out, f.proc)
	if code != want {
		t.Fatalf("%v: exit %d want %d, %v %.600s", args, code, want, err, out.Bytes())
	}
	if dst != nil {
		if err := json.Unmarshal(out.Bytes(), dst); err != nil {
			t.Fatalf("%v %.500s", err, out.Bytes())
		}
	}
	return err
}

func TestT06_MatrixIsolation(t *testing.T) {
	f, _, _ := modelFixture(t)
	c := testSettings(t)
	c.PolicyID = ""
	c.Profiles["a"], c.Profiles["b"] = c.Profiles["solo"], c.Profiles["solo"]
	c.Privacy.AllowedProfiles = []string{"a", "b", "solo"}
	saveConfig(t, c)
	args := []string{"review", "--repo", f.repo, "--scope", "worktree", "--diff-only", "--roles", "senior-developer,qa-engineer", "--only-roles", "senior-developer,qa-engineer", "--mode", "matrix", "--reviewers", "a,b"}
	var r domain.Report
	m := &localModel{}
	dispatchTest(t, f, m, nil, 21, &r, args...)
	pairs, ids := map[string]bool{}, map[string]bool{}
	for _, call := range m.calls {
		if call.Purpose != "review" {
			continue
		}
		if call.Profile == "solo" || ids[call.Job] {
			t.Fatal(call.Job, call.Profile)
		}
		pairs[call.Role+"/"+call.Profile], ids[call.Job] = true, true
	}
	if len(pairs) != 4 || len(ids) != 4 || len(r.Assignments) != 4 {
		t.Fatal(pairs, r.Assignments, r.Gaps)
	}
	args[len(args)-1] = "a,a"
	if _, err := parse(args); err == nil {
		t.Fatal("duplicate reviewer accepted")
	}
}
func TestT17_UnknownBeforeProbe(t *testing.T) {
	f, p, args := modelFixture(t)
	c := testSettings(t)
	cap := 1.0
	c.Limits.MaxCost, c.Limits.CostPolicy = &cap, "hard"
	saveConfig(t, c)
	f.call(t, 2, nil, args...)
	if len(p.packets) != 0 {
		t.Fatal("paid call")
	}
}

func TestT18_SharedBudget(t *testing.T) {
	f, p, args := modelFixture(t)
	args[0] = "plan"
	var plan domain.Plan
	f.call(t, 0, &plan, append(args, "--explain")...)
	if plan.Estimate.Calls != 3 || plan.Estimate.Remaining != 21 {
		t.Fatal(plan.Estimate)
	}
	var first, again domain.Report
	f.call(t, 20, &first, "review", "--plan", plan.ID)
	count := len(p.packets)
	f.call(t, 20, &again, "review", "--plan", plan.ID)
	if first.RunID == "" || again.RunID != first.RunID || len(p.packets) != count || again.Usage.Calls != count {
		t.Fatal(first.RunID, again.RunID, again.Usage)
	}
}

type interruptedModel struct {
	*modelProcess
	cancel  context.CancelFunc
	reviews int
}

func (p *interruptedModel) Execute(ctx context.Context, cmd runner.Command) (runner.Output, error) {
	out, err := p.modelProcess.Execute(ctx, cmd)
	var req providers.Invocation
	if json.Unmarshal(cmd.Input, &req) == nil && req.Purpose == "review" {
		p.reviews++
		if p.reviews == 2 {
			p.cancel()
			return runner.Output{}, context.Canceled
		}
	}
	return out, err
}

func TestT18_ResumeUnknown(t *testing.T) {
	f, p, args := modelFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	interrupted := &interruptedModel{modelProcess: p, cancel: cancel}
	if code := run(ctx, append(args, "--max-parallel", "1"), nil, io.Discard, io.Discard, interrupted); code != 130 {
		t.Fatal(code)
	}
	var st store.State
	f.call(t, 0, &st, "status", "--request-id", "original")
	if st.State != "interrupted" || len(p.packets) != 5 {
		t.Fatal(st.State, len(p.packets))
	}
	f.call(t, 2, nil, "resume", st.ID)
	if len(p.packets) != 5 {
		t.Fatal("unknown retried")
	}
	var r domain.Report
	f.call(t, 20, &r, "resume", st.ID, "--retry-unknown")
	if r.RunID != st.ID || len(p.packets) != 8 || r.Usage.Calls != 8 {
		t.Fatal(r.RunID, len(p.packets), r.Usage)
	}
	for _, packet := range p.packets[:4] {
		if slices.ContainsFunc(p.packets[5:], func(raw []byte) bool { return bytes.Equal(raw, packet) }) {
			t.Fatal("confirmed work repeated")
		}
	}
}

func TestT19_RoleCatalog(t *testing.T) {
	f, _, _ := modelFixture(t)
	c := testSettings(t)
	cat, _, err := roleCatalog(t.Context(), f.repo, c)
	if err != nil || len(cat.IDs()) != 16 {
		t.Fatal(err)
	}
	file := filepath.Join(config.Dir(), "roles", "extended.md")
	role := "---\nversion: 1\nid: extended\ntitle: Специалист\nextends: sre\n---\nПроверь доставку."
	write(t, file, []byte(role))
	cat, _, err = roleCatalog(t.Context(), f.repo, c)
	if err != nil || !slices.Contains(cat.IDs(), "extended") {
		t.Fatal(err)
	}
	write(t, file, []byte(strings.Replace(role, "version: 1", "version: 1\ncommand: unsafe", 1)))
	if _, _, err = roleCatalog(t.Context(), f.repo, c); err == nil {
		t.Fatal("command accepted")
	}
}

type externalProc struct {
	*modelProcess
	version string
	calls   []string
}

func (p *externalProc) Execute(_ context.Context, c runner.Command) (runner.Output, error) {
	p.calls = append(p.calls, c.Args[0])
	switch c.Args[0] {
	case "--help":
		return runner.Output{Stdout: []byte("probe run")}, nil
	case "probe":
		return runner.Output{Stdout: []byte(`{"protocol_version":` + p.version + `,"models":["local-model"],"capabilities":["text","structured"]}`)}, nil
	case "run":
		return runner.Output{Stdout: []byte(`{"protocol_version":1,"job_id":"J1","status":"ok","effective_model":"local-model","result":{"schema_version":1,"candidates":[],"limitations":[]},"usage":{"tokens":42,"estimated_cost_usd":0},"error":null}`)}, nil
	}
	return runner.Output{}, errors.New("unexpected method")
}
func TestT20_ExternalProfile(t *testing.T) {
	f, proc, _ := modelFixture(t)
	c := testSettings(t)
	p := c.Profiles["solo"]
	p.Adapter, p.Model, p.Binary = "external-json-v1", "local-model", filepath.Join(os.Getenv("PATH"), "claude")
	c.Profiles["solo"] = p
	c.Privacy.Models, c.Privacy.Network = "local_only", "offline"
	saveConfig(t, c)
	d := &externalProc{modelProcess: proc, version: "1"}
	router := models(testSettings(t), f.repo, d)
	if ids := routing.Pool(t.Context(), c, router); !slices.Equal(ids, []string{"solo"}) {
		t.Fatal(ids, d.calls)
	}
	req := providers.Invocation{Job: "J1", Purpose: "review", Role: "sre", Profile: "solo", Data: json.RawMessage(`{"source":"synthetic"}`)}
	if _, err := router.Run(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	d.calls, d.version = nil, "2"
	if _, err := router.Run(t.Context(), req); err == nil || slices.Contains(d.calls, "run") {
		t.Fatal(err, d.calls)
	}
}

type unavailableEndpoint struct{ calls []string }

func (p *unavailableEndpoint) RoundTrip(r *http.Request) (*http.Response, error) {
	p.calls = append(p.calls, r.URL.String())
	return nil, errors.New("unavailable")
}
func TestT20_NoEndpointFallback(t *testing.T) {
	f, p, _ := modelFixture(t)
	c := testSettings(t)
	v := c.Profiles["solo"]
	v.Adapter, v.Endpoint = "external-json-v1", "http://127.0.0.1:8081"
	c.Profiles["external"] = v
	c.Privacy.AllowedProfiles = append(c.Privacy.AllowedProfiles, "external")
	c.Orchestration.Fallback = []string{"solo"}
	saveConfig(t, c)
	tr := &unavailableEndpoint{}
	m := models(testSettings(t), f.repo, p)
	m.transport = tr
	_, err := m.Run(t.Context(), providers.Invocation{Job: "J1", Purpose: "review", Role: "sre", Profile: "external", Data: json.RawMessage(`{"source":"synthetic"}`)})
	if err == nil || len(p.packets) != 0 || !slices.Equal(tr.calls, []string{"http://127.0.0.1:8081/probe"}) {
		t.Fatal(err, tr.calls)
	}
}

func TestT16_ManualBeforePlanning(t *testing.T) {
	f, p, args := modelFixture(t)
	c := testSettings(t)
	c.Orchestration.Manual = map[string][]string{"qa-engineer": {"missing"}}
	v := c.Profiles["solo"]
	v.Model = "not-approved"
	c.Profiles["missing"] = v
	c.Privacy.AllowedProfiles = append(c.Privacy.AllowedProfiles, "missing")
	c.Orchestration.Reviewers = append(c.Orchestration.Reviewers, "missing")
	saveConfig(t, c)
	f.call(t, 2, nil, append(args, "--mode", "manual", "--roles", "qa-engineer")...)
	if len(p.packets) != 0 {
		t.Fatal("charged before rejecting an unavailable assignment")
	}
}

type stoppedPlanner struct {
	*modelProcess
	cancel context.CancelFunc
}

func (p stoppedPlanner) Execute(ctx context.Context, cmd runner.Command) (runner.Output, error) {
	out, err := p.modelProcess.Execute(ctx, cmd)
	var req providers.Invocation
	if json.Unmarshal(cmd.Input, &req) == nil && req.Purpose == "plan" {
		p.cancel()
		return runner.Output{}, context.Canceled
	}
	return out, err
}
func TestT18_ResumePlanning(t *testing.T) {
	f, p, args := modelFixture(t)
	args[0] = "plan"
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if code := run(ctx, append(args, "--explain"), nil, io.Discard, io.Discard, stoppedPlanner{p, cancel}); code != 130 {
		t.Fatal(code)
	}
	var st store.State
	f.call(t, 0, &st, "status", "--request-id", "original")
	f.call(t, 2, nil, "resume", st.ID)
	if len(p.packets) != 3 {
		t.Fatal(len(p.packets))
	}
	var plan domain.Plan
	f.call(t, 0, &plan, "resume", st.ID, "--retry-unknown")
	if len(p.packets) != 4 || plan.Estimate.Remaining != 20 || plan.ID != st.Plan {
		t.Fatal(len(p.packets), plan.Estimate, plan.ID, st.Plan)
	}
	var r domain.Report
	f.call(t, 20, &r, "review", "--plan", plan.ID)
	if r.Usage.Calls != len(p.packets) || r.Usage.Calls != 8 {
		t.Fatal(r.Usage, len(p.packets))
	}
}
