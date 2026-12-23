package m4

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Shemistan/taskcheck/internal/evidence"
	"github.com/Shemistan/taskcheck/internal/gobuild"
	"github.com/Shemistan/taskcheck/internal/sandbox"
)

type engine struct {
	t                       *testing.T
	missing                 bool
	reaps, networks, images int
	specs                   []sandbox.ContainerSpec
	run                     func(sandbox.ContainerSpec) (string, int, error)
}

func (e *engine) ImagePresent(_ context.Context, image string) (bool, error) {
	if !sandbox.ValidDigest(image) {
		e.t.Fatal("mutable image")
	}
	return !e.missing, nil
}
func (e *engine) CreateNetwork(context.Context, sandbox.Labels) (string, error) {
	e.networks++
	return strings.Repeat("a", 64), nil
}
func (e *engine) Reap(ctx context.Context, l sandbox.Labels) error {
	if ctx.Err() != nil || l.Validate() != nil {
		e.t.Fatal("bad cleanup context")
	}
	e.reaps++
	return nil
}
func (e *engine) BuildImageFromScratch(_ context.Context, b []byte, _ sandbox.Labels) (string, error) {
	e.images++
	return digest(b), nil
}
func (e *engine) Run(_ context.Context, s sandbox.ContainerSpec) (sandbox.Container, error) {
	if err := s.Validate(); err != nil {
		e.t.Fatal(err)
	}
	e.specs = append(e.specs, s)
	out, exit, err := e.run(s)
	return process{out, exit}, err
}

type process struct {
	out  string
	exit int
}

func (p process) Wait(context.Context) (int, error)            { return p.exit, nil }
func (p process) Stop(context.Context) error                   { return nil }
func (p process) Logs(context.Context) ([]byte, []byte, error) { return []byte(p.out), nil, nil }

func testBinary(s string) gobuild.Binary {
	return gobuild.Binary{Data: []byte(s), Digest: digest([]byte(s)), Toolchain: "go1.27.5"}
}

func setup(t *testing.T) (Runner, Target, *engine) {
	t.Helper()
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	e := &engine{t: t}
	r := Runner{Engine: e, Store: evidence.Files{Root: root}, Now: func() time.Time { return time.Unix(100, 0) }}
	b := evidence.Binding{RunID: "run", SnapshotID: "snap", Subject: "example", Service: "service", Sample: "candidate", Revision: "head",
		Revisions: map[string]string{"example": "head"}, Units: map[string]evidence.Unit{"app": {Revision: "head", Digest: testBinary("app").Digest}}}
	scope := evidence.Scope{Binding: b, Scenario: "scenario", Check: "check", Attempt: "attempt", Obligation: "obligation", Assertion: "result", PlanDigest: "frozen"}
	return r, Target{scope, "app", "AC", "sample", time.Minute}, e
}

func check(t *testing.T, result Result, status, reason string) {
	t.Helper()
	o := result.Observation
	if result.Status != status || o.ReasonCode != reason || o.Verified || o.Domain().Verified {
		t.Fatalf("expected %s / %s, got %+v", status, reason, o)
	}
	if status == "satisfied" || status == "violated" {
		if !o.Confirmed || o.Environment.Isolation != "double" || o.Environment.Execution != "replay" || result.Evidence.ID == "" {
			t.Fatal(o)
		}
	}
}

func details[T any](t *testing.T, r Runner, result Result) T {
	t.Helper()
	ref := result.Observation.Actual.Reference
	if !sandbox.ValidDigest(ref) {
		t.Fatal("missing details")
	}
	data, err := r.Store.Get(t.Context(), ref[7:]+".json")
	var v struct {
		Details T `json:"details"`
	}
	if err != nil || digest(data) != ref || json.Unmarshal(data, &v) != nil {
		t.Fatal("invalid details")
	}
	return v.Details
}

func TestT22_Performance(t *testing.T) {
	for _, tc := range []struct{ name, status, reason string }{
		{"within", "satisfied", ""}, {"slow", "violated", "product_mismatch"}, {"no threshold", "not_verified", "threshold_missing"},
		{"unavailable", "not_verified", "environment_error"}, {"foreign baseline", "invalid", "binding_mismatch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, target, e := setup(t)
			b := target.Binding.Clone()
			b.Sample, b.Revision, b.SnapshotID, b.Revisions[b.Subject] = "base", "prev", "old", "prev"
			b.Units["app"] = evidence.Unit{Revision: "prev", Digest: testBinary("old").Digest}
			p := Performance{Baseline: b, Base: testBinary("old"), Candidate: testBinary("app"), Warmup: 1, Repeats: 3, MaxLatency: 5 * time.Millisecond, Args: []string{"load"}}
			if tc.name == "no threshold" {
				p.MaxLatency = 0
			}
			if tc.name == "foreign baseline" {
				p.Base = testBinary("wrong")
			}
			now := r.now()
			r.Now = func() time.Time { return now }
			e.run = func(s sandbox.ContainerSpec) (string, int, error) {
				if tc.name == "unavailable" {
					return "", -1, errors.New("offline")
				}
				if len(s.Args) != 1 || s.Args[0] != "load" || s.NetworkMode != "none" {
					t.Fatal(s)
				}
				elapsed := time.Millisecond
				if len(e.specs) <= 2 {
					elapsed = time.Second
				} else if s.Image == p.Candidate.Digest && len(e.specs) == 3 {
					elapsed = p.MaxLatency
					if tc.name == "slow" {
						elapsed++
					}
					if tc.name == "no threshold" {
						elapsed = time.Millisecond
					}
				}
				now = now.Add(elapsed)
				return "", 0, nil
			}
			result := r.Measure(t.Context(), target, p)
			check(t, result, tc.status, tc.reason)
			if tc.name == "foreign baseline" {
				if e.images != 0 {
					t.Fatal("built foreign sample")
				}
				return
			}
			if e.reaps != 1 {
				t.Fatal("not reaped")
			}
			if tc.name == "unavailable" {
				return
			}
			m := details[Measurements](t, r, result)
			if len(e.specs) != 8 || len(m.Base.Samples) != 3 || m.Base.Max != time.Millisecond || len(m.Candidate.Samples) != 3 ||
				m.Candidate.Spread != m.Candidate.Max-time.Millisecond || m.Threshold != p.MaxLatency {
				t.Fatal(m)
			}
		})
	}
}
