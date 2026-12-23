package app

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Shemistan/taskcheck/internal/checks/m4"
	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/evidence"
	"github.com/Shemistan/taskcheck/internal/planner"
	"github.com/Shemistan/taskcheck/internal/registry"
	"github.com/Shemistan/taskcheck/internal/sandbox"
	"github.com/Shemistan/taskcheck/internal/snapshot"
	"github.com/Shemistan/taskcheck/internal/store"
)

type protocolEngine struct {
	sandbox.Engine
	runs int
}

func (*protocolEngine) ImagePresent(context.Context, string) (bool, error) { return true, nil }
func (*protocolEngine) Reap(context.Context, sandbox.Labels) error         { return nil }

type protocolOutput []byte

func (protocolOutput) Wait(context.Context) (int, error)              { return 0, nil }
func (protocolOutput) Stop(context.Context) error                     { return nil }
func (s protocolOutput) Logs(context.Context) ([]byte, []byte, error) { return s, nil, nil }
func (e *protocolEngine) Run(_ context.Context, s sandbox.ContainerSpec) (sandbox.Container, error) {
	e.runs++
	var msg map[string]any
	if err := json.Unmarshal([]byte(s.Args[0]), &msg); err != nil {
		return nil, err
	}
	if msg["message"] == "describe" {
		msg["message"], msg["contract"], msg["operation"], msg["input"] = "description", "check-runner-v1", "write", "fixture_id"
		msg["environment"], msg["identity"], msg["kind"] = "oci", "sha256", "behavior"
		msg["outputs"] = []string{"stdout", "stderr", "exit", "effects"}
	} else {
		msg["message"], msg["skip_reason"], msg["artifacts"] = "observed", "", []string{}
		msg["observations"] = m4.CLIValues{Stdout: "written", Effects: 1}
	}
	raw, err := json.Marshal(msg)
	return protocolOutput(raw), err
}

func TestT87_RegistryOperation(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	db, err := store.Open(t.TempDir()+"/private", time.Now)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	digest := "sha256:" + strings.Repeat("1", 64)
	raw, err := json.Marshal(m4.CLI{RunnerID: "runner", Operation: "write", MaxBytes: 4096, Expected: m4.CLIValues{Stdout: "written", Effects: 1}})
	if err != nil {
		t.Fatal(err)
	}
	op := registry.Operation{ID: "effect", Effect: "write", Surface: "cli", Roles: []string{"actor"}, Inputs: map[string]registry.Input{}, Outputs: map[string]string{"effects": "integer"}, Next: []string{}, Preconditions: []string{}, Comparators: []string{"equal_v1"}}
	ext := &registry.Extension{Obligation: "O1", Unit: "tool", Fixture: "sample", Revision: "head", BuildDigest: digest, Parameters: raw}
	ck := registry.Check{ID: "test-cli", Image: "tool@" + digest, Executor: m4.Protocol, Extension: ext, Limits: registry.Limits{Steps: 1, Rows: 1, Seconds: 30}, Operations: []registry.Operation{op}, First: []string{op.ID}, Env: []string{}}
	svc := registry.Service{Version: 1, Revision: 1, ID: "svc", Subject: "main", Processes: []registry.Process{{Unit: "tool", Build: []string{}, Start: []string{"embedded"}, Ready: "/ready", Depends: []string{}}}, Stop: []string{"tool"}, Roles: map[string]string{"actor": "actor"}, Fixtures: []string{"sample"}, Cleanup: "dispose", Checks: []registry.Check{ck}, Transport: &registry.Transport{Roles: map[string]registry.Identity{"actor": {Anonymous: true}}, Writes: true}}
	if err := svc.Validate(); err != nil {
		t.Fatal(err)
	}
	catalogs := planner.Catalogs{svc.ID: {Service: svc, Digest: svc.Digest()}}
	cfg := config.Defaults()
	cfg.Checks.Mode, cfg.Checks.Allowed = "sandbox", []string{ck.ID}
	item := domain.Scenario{ID: "case", Subject: "main", Check: ck.ID, Criteria: []string{"AC-01"}}
	p := domain.Plan{Simulation: true, Digest: "plan", Snapshot: "head", Registries: catalogs.Digests(), Scenarios: []domain.Scenario{item}, Criteria: []domain.Criterion{{ID: "AC-01"}}, Obligations: []domain.Obligation{{ID: "O1", Criterion: "AC-01", Subject: "main", Surface: "cli", Principal: "actor"}}}
	catalogs.Bind(&p, nil, cfg.Checks.Allowed)
	if len(p.Gaps) != 0 || len(p.Obligations[0].Assertions) != 1 {
		t.Fatal(p.Gaps)
	}
	engine := &protocolEngine{}
	e := Engine{Run: "run", Config: cfg, Catalogs: catalogs, Ledger: db, Checks: &Execution{Store: evidence.Files{Root: root}, OpenM4: func(context.Context, string, string, string) (m4.Runner, error) {
		return m4.Runner{Engine: engine}, nil
	}}}
	for i := range 2 {
		m, err := e.measureOnce(t.Context(), Saved{}, &p, snapshot.Snapshot{ID: "head"})
		if err != nil || m.ran != 1 || len(m.observations) != 1 || !m.observations[0].Verified || m.observations[0].Result != "satisfied" || engine.runs != 2 {
			t.Fatalf("pass %d: %v, %+v %+v", i, err, p.Gaps, m.observations)
		}
		e.PreviousJobs = map[string]domain.Job{}
	}
	item.Subject = "foreign"
	if _, err := catalogs.Compile(p, item, nil, cfg.Checks.Allowed); err == nil {
		t.Fatal("foreign subject accepted")
	}
}
