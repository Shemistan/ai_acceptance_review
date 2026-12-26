// Package m4 runs owner-approved checks. The kernel supplies the frozen scope
// and recipes independently of the code, test output and reviewer claims.
package m4

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Shemistan/taskcheck/internal/checks"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/evidence"
	"github.com/Shemistan/taskcheck/internal/gobuild"
	"github.com/Shemistan/taskcheck/internal/policy"
	"github.com/Shemistan/taskcheck/internal/sandbox"
	"github.com/Shemistan/taskcheck/internal/sandbox/dockerapi"
)

type Runner struct {
	Engine  sandbox.Engine
	Store   evidence.Store
	Now     func() time.Time
	Builder checks.Builder
}

type Target struct {
	evidence.Scope
	Unit, Criterion, Fixture string
	Timeout                  time.Duration
}

type Result struct {
	Observation evidence.Observation
	Evidence    evidence.Evidence
	// Status preserves the distinction between a missing measurement and
	// measurements without an agreed threshold.
	Status string
}

var identifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

func (t Target) valid() bool {
	return t.Binding.Valid() && t.Units[t.Unit].Revision == t.Revision &&
		t.Scenario != "" && t.Check != "" && t.Assertion != "" && t.Obligation != "" &&
		t.PlanDigest != "" && t.Criterion != "" && identifier.MatchString(t.Fixture) &&
		t.Timeout > 0 && t.Timeout <= 10*time.Minute
}

func digest(data []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(data)) }

type job struct {
	Runner
	Target
	labels  sandbox.Labels
	record  evidence.Record
	details any
}

func (r Runner) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r Runner) environment() (e evidence.Environment) {
	e.Isolation, e.Execution = "none", "none"
	switch c := r.Engine.(type) {
	case nil:
	case *dockerapi.Client:
		if c != nil {
			e.Isolation, e.Execution = "oci", "real"
		}
	case *localEngine:
		if c != nil && c.Client != nil {
			e.Isolation, e.Execution = "oci", "real"
		}
	default:
		if testing.Testing() {
			e.Isolation, e.Execution = "double", "replay"
		}
	}
	return e
}

func (j *job) fail(result, code string) {
	j.record.Result, j.record.ReasonCode, j.record.Reason = result, code, strings.ReplaceAll(code, "_", " ")
	j.record.Confirmed = false
}

func (j *job) compare(ok bool) {
	j.record.Confirmed = true
	j.record.Result = "satisfied"
	if !ok {
		j.record.Result, j.record.ReasonCode, j.record.Reason = "violated", "product_mismatch", "product mismatch"
	}
}

func (r Runner) run(ctx context.Context, t Target, source, expected string, execute func(context.Context, *job)) Result {
	t.Binding = t.Binding.Clone()
	j := &job{Runner: r, Target: t, labels: sandbox.Labels{RunID: t.RunID, JobID: t.Attempt, Created: r.now()},
		record: evidence.Record{Scope: t.Scope, Criterion: t.Criterion, Source: source, Surface: source, Operation: t.Check,
			Step: t.Assertion, Fixture: t.Fixture, Principal: t.Actor, Kind: "behavior", RecipeVersion: 1, Version: 1,
			Comparator: source + "_v1", Expected: expected, Environment: r.environment(), Preconditions: []string{"build_bound", "fixture_confirmed"}}}
	switch {
	case !t.valid() || j.labels.Validate() != nil:
		j.fail("invalid", "binding_mismatch")
	case j.record.Environment.Isolation == "none":
		j.fail("not_observed", "isolation_unavailable")
	default:
		life, cancel := context.WithTimeout(ctx, t.Timeout)
		defer cancel()
		if life.Err() == nil {
			execute(life, j)
		}
		if life.Err() != nil || j.record.Result == "" {
			j.fail("not_observed", "environment_error")
		}
	}
	j.record.ObservedAt = r.now().UTC()
	if j.details != nil {
		// Keep structured, sanitized measurements outside the common Facts
		// allowlist. The evidence record commits to the content-addressed file.
		data, err := json.Marshal(struct {
			Scope   evidence.Scope `json:"scope"`
			Details any            `json:"details"`
		}{t.Scope, j.details})
		hash := digest(data)
		if err != nil || len(data) > 1<<20 || policy.SensitiveJSON(data) || r.Store == nil || r.Store.Put(ctx, hash[7:]+".json", data) != nil {
			j.fail("not_observed", "artifact_unavailable")
		} else {
			j.record.Actual.Reference = hash
		}
	}
	var ev evidence.Evidence
	if t.valid() && j.labels.Validate() == nil && r.Store != nil {
		var err error
		ev, err = evidence.Save(ctx, r.Store, j.record, nil)
		if err != nil && j.record.Confirmed {
			j.fail("not_observed", "artifact_unavailable")
		}
	} else if j.record.Confirmed {
		j.fail("not_observed", "artifact_unavailable")
	}
	o := evidence.Observation{Record: j.record}
	if ev.ID != "" {
		o.Evidence = []string{ev.ID}
		o = Verify(ctx, r.Store, t.Scope, o, ev)
	}
	status := o.Result
	if status == "not_observed" {
		status = "not_verified"
	}
	return Result{o, ev, status}
}

// Verify checks both the common evidence record and any referenced M4
// measurements. A missing or swapped detail file cannot support a verdict.
func Verify(ctx context.Context, store evidence.Store, want evidence.Scope, o evidence.Observation, ev evidence.Evidence) evidence.Observation {
	o = evidence.Verify(ctx, store, want, o, ev)
	if o.Result != "satisfied" && o.Result != "violated" {
		return o
	}
	ref := o.Actual.Reference
	if ref == "" && o.Source != "event_delivery" && o.Source != "postgres_migration" && o.Source != "cli_latency" {
		return o
	}
	if sandbox.ValidDigest(ref) {
		data, err := store.Get(ctx, ref[7:]+".json")
		var v struct {
			Scope   evidence.Scope  `json:"scope"`
			Details json.RawMessage `json:"details"`
		}
		if err == nil && len(data) <= 1<<20 && digest(data) == ref && json.Unmarshal(data, &v) == nil && len(v.Details) > 0 && domain.Digest(v.Scope) == domain.Digest(want) {
			return o
		}
	}
	o.Verified, o.Confirmed = false, false
	o.Result, o.ReasonCode, o.Reason = "invalid", "artifact_unavailable", "missing or mismatched measurements"
	return o
}

func (j *job) cleanup() {
	if sandbox.Cleanup(j.Engine, j.labels) != nil {
		j.record.CleanupFailed = true
	}
}

func (j *job) spec(image string, args ...string) sandbox.ContainerSpec {
	s := sandbox.HardenedSpec(image, j.labels)
	s.Timeout, s.Args = j.Timeout, args
	return s
}

func (j *job) invoke(ctx context.Context, s sandbox.ContainerSpec) ([]byte, []byte, int, error) {
	if err := s.Validate(); err != nil {
		return nil, nil, -1, err
	}
	c, err := j.Engine.Run(ctx, s)
	if err != nil {
		return nil, nil, -1, err
	}
	exit, err := c.Wait(ctx)
	if err != nil {
		return nil, nil, -1, err
	}
	out, stderr, err := c.Logs(ctx)
	return out, stderr, exit, err
}

func (j *job) present(ctx context.Context, image string) bool {
	if !sandbox.ValidDigest(image) {
		j.fail("invalid", "binding_mismatch")
		return false
	}
	ok, err := j.Engine.ImagePresent(ctx, image)
	if err != nil {
		j.fail("not_observed", "environment_error")
		return false
	}
	if !ok {
		j.fail("not_observed", "unsupported")
		return false
	}
	return true
}

func validBinary(b gobuild.Binary, u evidence.Unit) bool {
	return len(b.Data) > 0 && b.Toolchain != "" && digest(b.Data) == b.Digest && b.Digest == u.Digest
}

func sameBinding(a, b evidence.Binding) bool {
	return a.Valid() && b.Valid() && a.RunID == b.RunID && a.SnapshotID == b.SnapshotID && a.Subject == b.Subject &&
		a.Revision == b.Revision && a.Service == b.Service && a.Sample == b.Sample && maps.Equal(a.Revisions, b.Revisions) && maps.Equal(a.Units, b.Units)
}
