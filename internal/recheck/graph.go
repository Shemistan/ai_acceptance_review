// Package recheck selects scenarios after discovery and planning on the new snapshot.
package recheck

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/evidence"
	"github.com/Shemistan/taskcheck/internal/snapshot"
)

// Dependencies are supplied by the trusted compiler, never by a reviewer.
// Files must include transitive inputs (including consumers' contracts).
type Dependencies struct {
	Files, Obligations, Roles                   []string
	Build, Flags, Comparator, Principal, Runner string
	Regression                                  bool
	// Routes maps a discovered operation ID to the assertions exercising it.
	Routes map[string][]string
}
type Node struct {
	Dependencies
	Criteria []string
	Digest   string
}
type Graph struct {
	Snapshot, Requirements, Settings, Platform string
	Files                                      map[string]string
	Consumers                                  map[string][]string
	Scenarios                                  map[string]Node
	Unknown                                    bool
}

// Build uses the complete file manifest, not the diff against the Git base.
// Settings fingerprints policies, prompts, models and approved registries.
func Build(p domain.Plan, snap snapshot.Snapshot, settings, platform string, deps map[string]Dependencies) Graph {
	g := Graph{Snapshot: p.Snapshot, Requirements: domain.Digest([]any{p.Sources, p.Criteria}), Settings: settings, Platform: platform,
		Files: map[string]string{}, Consumers: map[string][]string{}, Scenarios: map[string]Node{}}
	g.Unknown = len(snap.Files) == 0 || snap.ID == "" || snap.ID != p.Snapshot || settings == "" || platform == "" || len(p.Discovery.Gaps) > 0 || p.Discovery.Snapshot != snap.ID
	for _, src := range p.Sources {
		if src.Digest == "" {
			g.Unknown = true
		}
	}
	for _, f := range snap.Files {
		if f.Path == "" || f.OID == "" || f.Omitted != "" || g.Files[f.Path] != "" {
			g.Unknown = true
		}
		g.Files[f.Path] = domain.Digest([]string{f.Mode, f.OID})
	}
	obs := map[string]domain.Obligation{}
	for _, o := range p.Obligations {
		obs[o.ID] = o
	}
	for _, s := range p.Scenarios {
		d := deps[s.ID]
		if s.ID == "" || g.Scenarios[s.ID].Digest != "" || len(d.Files) == 0 || len(d.Obligations) == 0 || len(d.Roles) == 0 ||
			slices.Contains([]string{d.Build, d.Flags, d.Comparator, d.Principal, d.Runner}, "") {
			g.Unknown = true
		}
		d.Files, d.Obligations, d.Roles = domain.Sorted(d.Files), domain.Sorted(d.Obligations), domain.Sorted(d.Roles)
		inputs := map[string]string{}
		for _, file := range d.Files {
			if g.Files[file] == "" {
				g.Unknown = true
			}
			inputs[file] = g.Files[file]
			g.Consumers[file] = append(g.Consumers[file], s.ID)
		}
		var obligations []domain.Obligation
		for _, id := range d.Obligations {
			if id == "" || obs[id].ID == "" {
				g.Unknown = true
			}
			obligations = append(obligations, obs[id])
		}
		g.Scenarios[s.ID] = Node{d, s.Criteria, domain.Digest([]any{s, d, inputs, obligations, p.Registries})}
	}
	return g
}

type Link struct {
	Run      string `json:"run_id"`
	Snapshot string `json:"snapshot_id"`
	Artifact string `json:"evidence_id"`
	Hash     string `json:"sha256"`
}
type Applicability struct {
	Snapshot     string `json:"snapshot_id"`
	Dependencies string `json:"dependencies_digest"`
	Original     Link   `json:"reused_from"`
}
type Selection struct {
	Full                bool
	Reason              string
	Changed, Run, Reuse []string
	Links               []Applicability
}

type Reader interface {
	Get(context.Context, string) ([]byte, error)
}

// Valid checks both ends against independently loaded records. An applicable
// observation keeps its original snapshot and does not become a test attempt.
func (a Applicability) Valid(ctx context.Context, parent domain.Report, old, next Graph, v domain.Observation, files Reader) bool {
	l := a.Original
	if files == nil || old.Unknown || next.Unknown || old.Settings != next.Settings || old.Platform != next.Platform ||
		old.Requirements != next.Requirements || parent.RunID == "" || l.Run != parent.RunID || l.Snapshot != parent.Snapshot || old.Snapshot != l.Snapshot ||
		a.Snapshot != next.Snapshot || a.Dependencies == "" || a.Dependencies != next.Scenarios[v.Scenario].Digest || a.Dependencies != old.Scenarios[v.Scenario].Digest ||
		!v.Verified || v.Sample != "candidate" || v.Snapshot != l.Snapshot || v.Result != "satisfied" || v.Unstable ||
		!slices.Contains(parent.Evidence, l.Artifact) || !slices.Contains(v.Evidence, l.Artifact) || l.Artifact != "E-"+l.Hash || len(l.Hash) != 64 ||
		!slices.ContainsFunc(parent.Observations, func(o domain.Observation) bool { return domain.Digest(o) == domain.Digest(v) }) {
		return false
	}
	for _, c := range l.Hash {
		if !strings.ContainsRune("0123456789abcdef", c) {
			return false
		}
	}
	raw, err := files.Get(ctx, l.Hash+".json")
	var artifact struct {
		Record evidence.Record `json:"record"`
	}
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(raw)) != l.Hash || json.Unmarshal(raw, &artifact) != nil {
		return false
	}
	r := artifact.Record
	if !r.Binding.Valid() || r.PlanDigest != old.Scenarios[v.Scenario].Comparator || r.Version != 1 || r.RecipeVersion <= 0 || r.ObservedAt.IsZero() || r.Source == "go-test" || r.Attempt == "" || r.Check == "" || r.Environment.IsolationDegraded || r.Environment.ImageDigest == "" || r.Environment.Toolchain == "" || r.Environment.BuildLocation == "" {
		return false
	}
	if r.Environment.Isolation != "oci" || r.Environment.Execution != "real" {
		if !parent.Simulation || r.Environment.Isolation != "double" || r.Environment.Execution != "replay" {
			return false
		}
	}
	return r.RunID == l.Run && r.SnapshotID == l.Snapshot && r.Sample == v.Sample && r.Subject == v.Subject && r.Scenario == v.Scenario &&
		r.Obligation == v.Obligation && r.Assertion == v.Assertion && r.Result == v.Result && r.Kind == v.Kind && r.Comparator == v.Comparator &&
		r.Expected == v.Expected && r.Confirmed && !r.CleanupFailed && r.Actor == v.Actor && r.Session == v.Session && r.Attempt == v.Attempt &&
		domain.Digest(r.Actual) == domain.Digest(v.Actual) && domain.Digest(r.Environment) == domain.Digest(v.Environment)
}

func Select(ctx context.Context, parent domain.Report, old, next Graph, files Reader, full bool) Selection {
	var sel Selection
	all := maps.Clone(old.Files)
	if all == nil {
		all = map[string]string{}
	}
	maps.Copy(all, next.Files)
	for _, file := range slices.Sorted(maps.Keys(all)) {
		if old.Files[file] != next.Files[file] {
			sel.Changed = append(sel.Changed, file)
			if len(old.Consumers[file])+len(next.Consumers[file]) == 0 {
				sel.Reason = "unknown_dependency"
			}
		}
	}
	switch {
	case full:
		sel.Reason = "full"
	case old.Unknown || next.Unknown || old.Requirements == "" || old.Snapshot != parent.Snapshot || parent.State != "finished" || old.Platform != next.Platform || old.Platform == "" || old.Settings == "" || next.Snapshot == "":
		sel.Reason = "unknown_dependency"
	case old.Requirements != next.Requirements:
		sel.Reason = "requirements_changed"
	case old.Settings != next.Settings:
		sel.Reason = "settings_changed"
	}
	sel.Full = sel.Reason != ""
	for _, id := range slices.Sorted(maps.Keys(next.Scenarios)) {
		n := next.Scenarios[id]
		repeat := sel.Full || n.Regression || old.Scenarios[id].Digest != n.Digest
		for _, f := range parent.Findings {
			if f.Status == "confirmed" && (slices.Contains(n.Obligations, f.Cause) || slices.ContainsFunc(f.Criteria, func(c string) bool { return slices.Contains(n.Criteria, c) })) {
				repeat = true
			}
		}
		var links []Applicability
		covered := map[string]bool{}
		if !repeat {
			for _, v := range parent.Observations {
				if v.Scenario != id || v.Sample != "candidate" {
					continue
				}
				if len(v.Evidence) == 0 {
					repeat = true
					break
				}
				for _, eid := range v.Evidence {
					a := Applicability{next.Snapshot, n.Digest, Link{parent.RunID, parent.Snapshot, eid, strings.TrimPrefix(eid, "E-")}}
					if !a.Valid(ctx, parent, old, next, v, files) {
						repeat = true
						break
					}
					links = append(links, a)
					covered[v.Obligation] = true
				}
			}
		}
		if repeat || len(links) == 0 || slices.ContainsFunc(n.Obligations, func(o string) bool { return !covered[o] }) {
			sel.Run = append(sel.Run, id)
		} else {
			sel.Reuse = append(sel.Reuse, id)
			sel.Links = append(sel.Links, links...)
		}
	}
	return sel
}

// VerifySelection rebuilds all links from the source report, independently
// of the stored reused_from fields. No new verdict is inferred from a summary.
func VerifySelection(ctx context.Context, saved Selection, parent domain.Report, old, next Graph, files Reader) bool {
	if len(saved.Reuse) == 0 {
		return len(saved.Links) == 0
	}
	want := Select(ctx, parent, old, next, files, false)
	return !saved.Full && !want.Full && slices.Equal(want.Reuse, saved.Reuse) && slices.Equal(want.Links, saved.Links)
}
