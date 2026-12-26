package recheck

import (
	"maps"
	"slices"
	"strings"

	"github.com/Shemistan/taskcheck/internal/domain"
)

// Require a verified observation for the actual new endpoint. A satisfied
// sibling assertion on the same obligation is insufficient.
func CheckRoutes(previous domain.Report, current *domain.Report, graph Graph) {
	known := map[string]bool{}
	for _, op := range previous.Discovery.Interfaces {
		known[op.ID] = true
	}
	for _, gap := range previous.Gaps {
		if gap.Code == "new_route" && len(gap.Related) > 0 {
			delete(known, gap.Related[0])
		}
	}
	for _, op := range current.Discovery.Interfaces {
		if known[op.ID] {
			continue
		}
		known[op.ID] = true
		// Discovery alone cannot infer business applicability. Require explicit
		// coverage for each rule on this surface, or a gap for owner review.
		required := map[string]bool{}
		for _, o := range current.Obligations {
			if !o.Required || o.Status == "not_applicable" {
				continue
			}
			for _, n := range graph.Scenarios {
				if slices.Contains(n.Obligations, o.ID) && len(n.Routes[op.ID]) > 0 {
					required[o.ID] = true
				}
			}
			if o.Entry == op.ID || o.Entry == op.Path || o.Policy != "" && o.Surface != "check" {
				required[o.ID] = true
			}
		}
		covered := false
		for _, v := range current.Observations {
			if v.Verified && !v.Unstable && (v.Result == "satisfied" || v.Result == "violated") && v.Snapshot == current.Snapshot && v.Sample == "candidate" &&
				slices.Contains(graph.Scenarios[v.Scenario].Routes[op.ID], v.Assertion) && required[v.Obligation] && hasEvidence(*current, v) {
				delete(required, v.Obligation)
				covered = true
			}
		}
		if !covered || len(required) > 0 {
			block(current, domain.Missing("operation", op.ID, "new_route", "Новая точка входа "+op.Method+" "+op.Path+" требует сверки с действующими требованиями", "Проверить применимость критериев и выполнить проверку маршрута"))
		}
	}
	for _, reason := range current.Discovery.Gaps {
		if strings.Contains(reason, "route") || strings.Contains(reason, "unresolved request") {
			block(current, domain.Missing("discovery", current.Snapshot, "unknown_route", "Не удалось установить все точки входа", "Уточнить маршруты"))
			break
		}
	}
}

func block(r *domain.Report, g domain.Gap) {
	if !slices.ContainsFunc(r.Gaps, func(old domain.Gap) bool { return g.ID == old.ID }) {
		r.Gaps = append(r.Gaps, g)
	}
	r.Complete = false
	if r.Exit == 0 || r.Exit == 21 {
		r.Exit, r.Original, r.Verdict = 20, 20, "inconclusive"
	}
}

func hasEvidence(r domain.Report, v domain.Observation) bool {
	return len(v.Evidence) > 0 && !slices.ContainsFunc(v.Evidence, func(id string) bool { return id == "" || !slices.Contains(r.Evidence, id) })
}

// Compare consumes the run chain in chronological order, including runs in
// which a reviewer omitted a still applicable blocker.
func Compare(history []domain.Report, current *domain.Report) {
	type defect struct {
		report  domain.Report
		finding domain.Finding
	}
	open := map[string]defect{}
	fixed := map[string]bool{}
	for _, past := range history {
		for id, state := range past.Recheck {
			if state == "fixed" || state == "requirement_removed" {
				delete(open, id)
				fixed[id] = state == "fixed"
			}
		}
		for _, f := range past.Findings {
			if f.Status == "confirmed" {
				open[f.ID] = defect{past, f}
				delete(fixed, f.ID)
			}
		}
	}
	current.Recheck = map[string]string{}
	for _, f := range current.Findings {
		if f.Status != "confirmed" {
			continue
		}
		status := "new"
		if fixed[f.ID] {
			status = "regressed"
		} else if _, ok := open[f.ID]; ok {
			status = "still_open"
		}
		current.Recheck[f.ID] = status
		delete(open, f.ID)
	}
	for _, id := range slices.Sorted(maps.Keys(open)) {
		d := open[id]
		switch {
		case removed(d.report, *current, d.finding):
			current.Recheck[id] = "requirement_removed"
		case reproduced(d.report, *current, d.finding):
			current.Recheck[id] = "fixed"
		default:
			current.Recheck[id] = "not_rechecked"
			if len(d.finding.Basis) > 0 {
				block(current, domain.Missing("finding", id, "not_rechecked", "Прежний блокер не перепроверен", "Повторить исходный сценарий на обеих версиях"))
			}
		}
	}
}

func removed(old, now domain.Report, f domain.Finding) bool {
	if len(f.Criteria) == 0 || len(f.Policies) > 0 || len(now.Sources) == 0 || domain.Digest(old.Sources) == domain.Digest(now.Sources) || len(now.Criteria) == 0 || now.Coverage.Unresolved != 0 {
		return false
	}
	seenTarget := false
	for _, s := range now.Sources {
		if s.Purpose == "target" {
			seenTarget = true
		}
		if s.Purpose == "target" && !slices.Contains([]string{"trusted_tracker", "approved_revision", "owner_input"}, s.Authority) {
			return false
		}
	}
	for _, c := range now.Criteria {
		if slices.Contains(f.Criteria, c.ID) {
			return false
		}
	}
	return seenTarget
}

func reproduced(old, now domain.Report, f domain.Finding) bool {
	found := false
	for _, prior := range old.Observations {
		if prior.Obligation != f.Cause || prior.Sample != "candidate" || prior.Snapshot != old.Snapshot || !prior.Verified || prior.Result != "violated" || !hasEvidence(old, prior) {
			continue
		}
		found = true
		control, fresh := false, false
		for _, v := range now.Observations {
			if v.Scenario != prior.Scenario || v.Assertion != prior.Assertion || v.Subject != prior.Subject || v.Obligation != prior.Obligation || v.Kind != prior.Kind ||
				v.Expected != prior.Expected || v.Comparator != prior.Comparator || v.Actor != prior.Actor || v.Session != prior.Session || v.Unstable || !hasEvidence(now, v) {
				continue
			}
			// The kernel exposes Verified only for candidate samples. The runner
			// checks control sensitivity before confirming a candidate observation.
			if v.Sample == "control" && v.Snapshot == old.Snapshot && v.Result == "violated" {
				control = true
			}
			if v.Sample == "candidate" && v.Snapshot == now.Snapshot && v.Verified {
				if v.Result == "violated" {
					return false
				}
				if v.Result == "satisfied" && !slices.ContainsFunc(v.Evidence, func(id string) bool { return slices.Contains(old.Evidence, id) }) {
					fresh = true
				}
			}
		}
		if !control || !fresh {
			return false
		}
	}
	return found
}
