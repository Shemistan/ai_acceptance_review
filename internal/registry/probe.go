package registry

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Shemistan/taskcheck/internal/config"
)

// ProbeRunner is the isolation boundary. An implementation must provision
// only a disposable sandbox and return a cleanup handle even on partial setup.
type ProbeRunner interface {
	Open(context.Context, string, Check) (Sandbox, error)
}
type Sandbox interface {
	Isolated() bool
	StartAndWait(context.Context, Process) error
	VerifySession(context.Context, string, string) error
	VerifyFixture(context.Context, string, bool) error
	Run(context.Context, Operation) error
	Cleanup(context.Context, []string, string) error
}
type Capability struct {
	ID     string `json:"capability"`
	Status string `json:"status"`
	Reason string `json:"reason"`
	Remedy string `json:"remedy"`
}
type ProbeResult struct {
	Version      int          `json:"schema_version"`
	Service      string       `json:"service_id"`
	Revision     int          `json:"registry_version"`
	Digest       string       `json:"registry_digest"`
	Snapshot     string       `json:"snapshot_id"`
	Environment  string       `json:"environment"`
	Capabilities []Capability `json:"capabilities"`
}

func (r *ProbeResult) record(id, status, reason, remedy string) {
	r.Capabilities = append(r.Capabilities, Capability{id, status, reason, remedy})
}
func Probe(ctx context.Context, store Store, id, snapshot, env, settings string, rights config.Checks, runner ProbeRunner) (ProbeResult, error) {
	a, err := store.Load(ctx, id)
	if err != nil {
		return ProbeResult{}, err
	}
	s := a.Service
	if err = s.Validate(); err != nil {
		return ProbeResult{}, err
	}
	if s.ID != id || s.Digest() != a.Digest || snapshot == "" || env == "" {
		return ProbeResult{}, errors.New("invalid probe binding")
	}
	r := ProbeResult{1, id, s.Revision, a.Digest, snapshot, env, []Capability{}}
	for _, c := range s.Checks {
		allowed := []Operation{}
		for _, op := range c.Operations {
			key := c.ID + "/" + op.ID
			switch {
			case op.Excluded || !op.Probe:
				r.record(key, "not_probed", "not selected", "approve probe operation")
			case a.Settings != settings || rights.Mode != "sandbox" || !slices.Contains(rights.Allowed, c.ID):
				r.record(key, "denied", "settings or check not approved", "review effective settings")
			case op.Effect != "read" && !s.ProbeWrites:
				r.record(key, "denied", "probe writes forbidden", "approve disposable writes")
			case !slices.Contains(c.First, op.ID):
				r.record(key, "denied", "operation cannot start a probe", "approve an independent probe operation")
			case len(allowed) >= c.Limits.Steps:
				r.record(key, "denied", "max_steps exceeded", "reduce probe operations")
			case runner == nil:
				r.record(key, "unsupported", "OCI probe runner unavailable", "install isolated runner")
			default:
				allowed = append(allowed, op)
			}
		}
		if len(allowed) > 0 {
			c.Operations = allowed
			r.run(ctx, s, c, runner)
		}
	}
	ready := false
	for _, v := range r.Capabilities {
		if v.Status == "not_probed" {
			continue
		}
		if v.Status != "ready" {
			return r, fmt.Errorf("%s: %s: %s", v.ID, v.Status, v.Reason)
		}
		ready = true
	}
	if !ready {
		return r, errors.New("not_probed: no approved probe operations")
	}
	if err := ctx.Err(); err != nil {
		return r, err
	}
	return r, nil
}
func (r *ProbeResult) run(parent context.Context, s Service, c Check, runner ProbeRunner) {
	ctx, cancel := context.WithTimeout(parent, time.Duration(c.Limits.Seconds)*time.Second)
	defer cancel()
	box, err := runner.Open(ctx, r.Snapshot, c)
	if box != nil {
		defer func() {
			cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), time.Duration(c.Limits.Seconds)*time.Second)
			defer stop()
			if box.Cleanup(cleanup, s.Stop, s.Cleanup) != nil {
				r.record(c.ID+"/cleanup", "unavailable", "cleanup failed", "inspect disposable resources")
			} else {
				r.record(c.ID+"/cleanup", "ready", "cleanup confirmed", "")
			}
		}()
	}
	if err != nil || box == nil || !box.Isolated() {
		r.record(c.ID, "unavailable", "isolation not confirmed", "check OCI sandbox")
		return
	}
	for _, p := range s.Processes {
		if box.StartAndWait(ctx, p) != nil {
			r.record(c.ID+"/"+p.Unit, "unavailable", "readiness failed", "check start and readiness")
			return
		}
	}
	for _, fixture := range s.Fixtures {
		if box.VerifyFixture(ctx, fixture, s.ProbeWrites) != nil {
			r.record(c.ID+"/fixture", "unavailable", "fixture not verified", "check fixture permissions")
			return
		}
	}
	for _, op := range c.Operations {
		key := c.ID + "/" + op.ID
		for _, role := range op.Roles {
			if box.VerifySession(ctx, role, s.Roles[role]) != nil {
				r.record(key+"/"+role, "unavailable", "identity not verified", "check test role")
				continue
			}
			if ctx.Err() != nil || box.Run(ctx, op) != nil {
				r.record(key+"/"+role, "unavailable", "probe failed", "check operation binding")
				continue
			}
			r.record(key+"/"+role, "ready", "probe succeeded", "")
		}
	}
	if ctx.Err() != nil {
		r.record(c.ID, "unavailable", "probe interrupted", "retry with a fresh sandbox")
	}
}
