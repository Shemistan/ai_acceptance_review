package app

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/policy"
	"github.com/Shemistan/taskcheck/internal/snapshot"
	"github.com/Shemistan/taskcheck/internal/source"
	"github.com/Shemistan/taskcheck/internal/source/ci"
	"github.com/Shemistan/taskcheck/schemas/v1"
)

// CI attestations are owner inputs outside the candidate, never sidecars
// selected by a model. A test is scoped to one precomputed obligation.
type Attestation struct {
	ci.Build
	Revisions map[string]string `json:"tested_revisions,omitempty"`
}
type Attestations []Attestation

func (a Attestations) Lookup(_ context.Context, sourceID, buildID string) (ci.Build, error) {
	var found []ci.Build
	for _, record := range a {
		if record.SourceID == sourceID && record.BuildID == buildID {
			found = append(found, record.Build)
		}
	}
	if len(found) != 1 {
		return ci.Build{}, errors.New("ci: missing or ambiguous attestation")
	}
	return found[0], nil
}

func clearGap(p *domain.Plan, id string) {
	for i, o := range p.Obligations {
		if o.ID == id {
			p.Obligations[i].Gaps = []string{}
		}
	}
	p.Gaps = slices.DeleteFunc(p.Gaps, func(g domain.Gap) bool { return g.Scope == "obligation" && slices.Contains(g.Related, id) })
}

func (e Engine) importCI(ctx context.Context, b Binding, p *domain.Plan, m *measurements) {
	if len(b.CI) == 0 {
		return
	}
	fail := func(code string) {
		p.Gaps = append(p.Gaps, domain.Missing("ci", "artifact", code, "CI · "+code, "Сверить аттестацию, привязку теста и сборку"))
	}
	load := func(path string) ([]byte, bool) {
		data, err := config.ReadFile(ctx, path)
		return data, err == nil && source.Hash(string(data)) == b.Extra[path]
	}
	raw, ok := load(e.Config.Sources.CIRegistry)
	var records Attestations
	if !ok || policy.SensitiveJSON(raw) || schemas.Decode(raw, &records) != nil {
		fail("policy_denied")
		return
	}
	subjects := map[string]snapshot.Snapshot{}
	bundle := snapshot.Bundle{ID: p.Snapshot}
	for _, s := range p.Subjects {
		id := s.Subject
		if id == "" {
			id = "main"
		}
		subjects[id] = s
		sub := snapshot.Subject{ID: id}
		if s.ID != "" {
			sub.Snapshot = &s
		}
		bundle.Subjects = append(bundle.Subjects, sub)
	}
	for _, path := range b.CI {
		data, ok := load(path)
		if !ok {
			fail("source_changed")
			continue
		}
		matches := 0
		for _, record := range records {
			if record.Digest != b.Extra[path] {
				continue
			}
			matches++
			s, exists := subjects[record.SubjectID]
			if !exists || s.Scope != "branch" || len(record.Tests) == 0 {
				fail("binding_mismatch")
				continue
			}
			want := ci.Binding{SourceID: record.SourceID, BuildID: record.BuildID, SubjectID: record.SubjectID, SnapshotID: p.Snapshot, HeadSHA: s.HeadSHA, BaseSHA: s.BaseSHA, TestedRevision: s.HeadSHA, SettingsDigest: b.SettingsHash}
			for _, test := range record.Tests {
				r, err := ci.Import(ctx, records, want, test, ci.Artifact{SourceID: record.SourceID, BuildID: record.BuildID, Data: data})
				index := slices.IndexFunc(p.Obligations, func(o domain.Obligation) bool { return o.ID == test.AssertionID && o.Subject == record.SubjectID })
				if index < 0 {
					fail("unbound_test")
					continue
				}
				o := p.Obligations[index]
				participants := []string{o.Subject}
				for _, c := range p.Criteria {
					if c.ID == o.Criterion && len(c.Subjects) > 1 {
						participants = c.Subjects
					}
				}
				tested := record.Revisions
				if tested == nil {
					tested = map[string]string{o.Subject: r.Actual.TestedRevision}
				}
				if err == nil && bundle.CheckObservation(p.Snapshot, participants, tested, r.Result) == "invalid" {
					r.Result, r.Reason = "invalid", "binding_mismatch"
				}
				if r.Reason == "" && err != nil {
					r.Reason = "binding_mismatch"
				}
				body, _ := json.Marshal(struct {
					ci.Report
					Revisions map[string]string `json:"tested_revisions"`
				}{r, tested})
				v := domain.Observation{Snapshot: p.Snapshot, Subject: o.Subject, Obligation: o.ID, Kind: "behavior", Sample: "candidate", Result: r.Result, Reason: r.Reason, Actual: body, Comparator: "ci", Assertion: test.AssertionID, Scenario: "ci-" + o.ID, Revisions: tested}
				if err == nil && (r.Result == "satisfied" || r.Result == "violated") && slices.Contains(o.Evidence, v.Kind) && len(o.Assertions) == 0 {
					sum := source.Hash(string(body))
					if e.Checks != nil && e.Checks.Store != nil && e.Checks.Store.Put(ctx, sum+".json", body) == nil {
						v.Evidence = []string{"E-" + sum}
						v.Verified = true
						m.evidence = append(m.evidence, v.Evidence...)
						if p.Simulation && m.execution != "real" {
							m.execution = "replay"
						} else {
							m.execution = "real"
						}
						clearGap(p, o.ID)
					} else {
						v.Result, v.Reason = "not_observed", "artifact_unavailable"
					}
				}
				if !v.Verified {
					fail("ci_" + v.Result)
				}
				m.observations = append(m.observations, v)
			}
		}
		if matches == 0 {
			fail("untrusted_artifact")
		}
	}
}
