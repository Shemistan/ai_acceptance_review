// Package evidence records execution facts after comparison, inside the trust
// boundary. Raw responses, credentials and compiler output are never artifacts.
package evidence

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/Shemistan/taskcheck/internal/browser"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/policy"
	"github.com/Shemistan/taskcheck/internal/sandbox"
)

type Unit struct {
	Revision string `json:"revision"`
	Digest   string `json:"build_digest"`
}

type Binding struct {
	RunID      string            `json:"run_id"`
	SnapshotID string            `json:"snapshot_id"`
	Subject    string            `json:"subject_id"`
	Service    string            `json:"service_id"`
	Sample     string            `json:"sample"`
	Revision   string            `json:"tested_revision"`
	Revisions  map[string]string `json:"tested_revisions"`
	Units      map[string]Unit   `json:"unit_revisions"`
}

func (b Binding) Clone() Binding {
	b.Revisions = maps.Clone(b.Revisions)
	b.Units = maps.Clone(b.Units)
	return b
}

func (b Binding) Valid() bool {
	if b.RunID == "" || b.SnapshotID == "" || b.Subject == "" || b.Service == "" || b.Revision == "" || b.Revisions[b.Subject] != b.Revision || len(b.Units) == 0 || !slices.Contains([]string{"candidate", "base", "control"}, b.Sample) {
		return false
	}
	for id, rev := range b.Revisions {
		if id == "" || rev == "" {
			return false
		}
	}
	for id, u := range b.Units {
		if id == "" || u.Revision == "" || !sandbox.ValidDigest(u.Digest) {
			return false
		}
	}
	return true
}

// Scope is the expected identity supplied independently by the caller.
type Scope struct {
	Binding
	Scenario   string `json:"scenario_id"`
	Check      string `json:"check_id"`
	Assertion  string `json:"assertion_id"`
	Obligation string `json:"obligation_id"`
	Attempt    string `json:"attempt_id"`
	Actor      string `json:"actor_ref"`
	Session    string `json:"session_ref"`
	PlanDigest string `json:"scenario_digest"`
}

type Environment = domain.Environment

type Test struct {
	Name   string `json:"name"`
	Status string `json:"status"`
}

// Facts is an allowlist. String identifiers below are from the trusted plan.
// In particular set differences contain fixture aliases, never response text.
type Facts struct {
	TestDigest  string          `json:"test_digest,omitempty"`
	Status      int             `json:"status,omitempty"`
	MediaType   string          `json:"media_type,omitempty"`
	Flags       map[string]bool `json:"flags,omitempty"`
	Parameters  map[string]bool `json:"boolean_parameters,omitempty"`
	Present     bool            `json:"present"`
	Null        bool            `json:"null"`
	Boolean     *bool           `json:"boolean,omitempty"`
	Count       int             `json:"count"`
	Missing     []string        `json:"missing,omitempty"`
	Extra       []string        `json:"extra,omitempty"`
	PhoneFound  *bool           `json:"phone_found,omitempty"`
	TargetFound *bool           `json:"target_found,omitempty"`
	Bounds      *browser.Rect   `json:"bounds,omitempty"`
	Clipped     bool            `json:"clipped,omitempty"`
	TextClipped bool            `json:"text_clipped,omitempty"`
	Reference   string          `json:"reference_digest,omitempty"`
	DiffPixels  *int            `json:"diff_pixels,omitempty"`
	DiffRatio   float64         `json:"diff_ratio,omitempty"`
	Package     string          `json:"package,omitempty"`
	Exit        *int            `json:"exit,omitempty"`
	Tests       []Test          `json:"tests,omitempty"`
	Cached      bool            `json:"cached,omitempty"`
}

type Record struct {
	Step          string `json:"step_id"`
	CleanupFailed bool   `json:"cleanup_failed,omitempty"`
	Scope
	Criterion     string      `json:"criterion_id,omitempty"`
	Policy        string      `json:"policy_id,omitempty"`
	Kind          string      `json:"kind"`
	Source        string      `json:"source"`
	Operation     string      `json:"operation_id"`
	Surface       string      `json:"surface"`
	Principal     string      `json:"principal"`
	Fixture       string      `json:"fixture"`
	RecipeVersion int         `json:"recipe_version"`
	Comparator    string      `json:"comparator"`
	Version       int         `json:"comparator_version"`
	Preconditions []string    `json:"preconditions"`
	Confirmed     bool        `json:"preconditions_confirmed"`
	Expected      string      `json:"expected"`
	Actual        Facts       `json:"actual"`
	Environment   Environment `json:"environment"`
	Result        string      `json:"result"`
	ReasonCode    string      `json:"reason_code,omitempty"`
	Reason        string      `json:"reason,omitempty"`
	ObservedAt    time.Time   `json:"observed_at"`
}

type Observation struct {
	Unstable bool `json:"unstable,omitempty"`
	Record
	Evidence []string `json:"evidence_ids"`
	Verified bool     `json:"verified"`
}

func (o Observation) Domain() domain.Observation {
	actual, _ := json.Marshal(o.Actual)
	return domain.Observation{Scenario: o.Scenario, Assertion: o.Assertion, Attempt: o.Attempt, Actor: o.Actor, Session: o.Session, Comparator: o.Comparator, Expected: o.Expected, Actual: actual, Environment: &o.Environment, Reason: o.ReasonCode, Unstable: o.Unstable, Obligation: o.Obligation, Snapshot: o.SnapshotID, Subject: o.Subject, Sample: o.Sample, Result: o.Result, Evidence: slices.Clone(o.Evidence), Kind: o.Kind, Verified: o.Verified && o.Environment.Isolation == "oci" && o.Sample == "candidate"}
}

type Evidence struct {
	Record
	ID          string `json:"evidence_id"`
	ArtifactRef string `json:"artifact_ref"`
	Digest      string `json:"digest"`
}

// Store is private per run. Implementations must not replace existing content.
type Store interface {
	Put(context.Context, string, []byte) error
	Get(context.Context, string) ([]byte, error)
}

func digest(data []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(data)) }

// Only synthetic images explicitly released by the owner can be attached.
// Otherwise retain numerical confirmation only.
type Images struct {
	Frame []byte `json:"frame_png,omitempty"`
	Diff  []byte `json:"diff_png,omitempty"`
}

type artifact struct {
	Record Record  `json:"record"`
	Images *Images `json:"images,omitempty"`
}

func Save(ctx context.Context, store Store, record Record, images *Images) (Evidence, error) {
	if store == nil || !record.Binding.Valid() || record.ObservedAt.IsZero() {
		return Evidence{}, errors.New("missing evidence context")
	}
	raw, err := json.Marshal(record)
	if err != nil || policy.Sensitive(string(raw)) {
		return Evidence{}, errors.New("unsafe evidence metadata")
	}
	data, err := json.Marshal(artifact{record, images})
	if err != nil {
		return Evidence{}, err
	}
	hash := digest(data)
	ref := hash[7:] + ".json"
	if err := store.Put(ctx, ref, data); err != nil {
		return Evidence{}, err
	}
	return Evidence{Record: record, ID: "E-" + hash[7:], ArtifactRef: ref, Digest: hash}, nil
}

// Verify also detects mutation after collection and swapping two observations
// from different attempts within the same run. Replays can never close M1.
func Verify(ctx context.Context, store Store, want Scope, o Observation, e Evidence) Observation {
	o.Verified = false
	invalid := func() Observation {
		o.Result = "invalid"
		o.ReasonCode = "binding_mismatch"
		o.Reason = "evidence does not match execution"
		return o
	}
	if !want.Binding.Valid() || want.Attempt == "" || want.Assertion == "" || want.Obligation == "" || want.PlanDigest == "" || want.Check == "" || want.Scenario == "" ||
		domain.Digest(want) != domain.Digest(o.Scope) || domain.Digest(o.Record) != domain.Digest(e.Record) ||
		!slices.Equal(o.Evidence, []string{e.ID}) || store == nil || !sandbox.ValidDigest(e.Digest) || e.ID != "E-"+e.Digest[7:] || e.ArtifactRef != e.Digest[7:]+".json" {
		return invalid()
	}
	data, err := store.Get(ctx, e.ArtifactRef)
	var a artifact
	if err != nil || digest(data) != e.Digest || json.Unmarshal(data, &a) != nil || domain.Digest(a.Record) != domain.Digest(o.Record) {
		return invalid()
	}
	switch o.Result {
	case "not_observed", "invalid":
		if o.ReasonCode == "" {
			return invalid()
		}
	case "satisfied", "violated":
		env := o.Environment
		if !o.Confirmed || o.Comparator == "" || o.Version != 1 || o.RecipeVersion <= 0 || o.ObservedAt.IsZero() || !sandbox.ValidDigest(env.ImageDigest) || env.Toolchain == "" || env.BuildLocation == "" {
			return invalid()
		}
		switch env.Isolation {
		case "oci":
			if env.IsolationDegraded || env.Execution != "real" {
				return invalid()
			}
			o.Verified = o.Sample == "candidate" && o.Source != "go-test"
		case "double":
			if env.Execution != "replay" {
				return invalid()
			}
		case "host_browser":
			if !env.IsolationDegraded || env.Browser.Version == "" {
				return invalid()
			}
		default:
			return invalid()
		}
	default:
		return invalid()
	}
	return o
}
