// Package verdict implements §12.3. Only the kernel can supply verified
// observations and confirmed findings. Review responses have neither field.
package verdict

import (
	"slices"
	"time"

	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/findings"
)

type Input struct {
	Parent          *domain.Report
	Plan            domain.Plan
	Jobs            []domain.Job
	Findings        []domain.Finding
	Observations    []domain.Observation
	Evidence        []string
	BlockSeverities []string
	Freshness       string
	Now             time.Time
}

func applicable(c domain.Criterion, now time.Time) bool {
	return c.ExcludedUntil == nil || !now.Before(*c.ExcludedUntil)
}

func Evaluate(in Input) domain.Report {
	r := domain.Report{Plan: in.Plan, Jobs: in.Jobs, Observations: in.Observations, Evidence: in.Evidence, Freshness: in.Freshness, Stale: in.Freshness == "changed", Complete: true, DiscoveryRef: "discovery.json"}
	r.Criteria = slices.Clone(r.Criteria)
	r.Obligations = slices.Clone(r.Obligations)
	r.Gaps = slices.Clone(r.Gaps)
	r.Questions = slices.Clone(r.Questions)
	r.Coverage = domain.Coverage{ByStatus: map[string]int{}, Fragments: len(r.Audit), Skipped: len(r.Scenarios)}
	for _, f := range r.Audit {
		if f.Decision != "mapped" && f.Decision != "duplicate" {
			r.Coverage.Unresolved++
		}
	}
	required := map[string]bool{}
	excluded := map[string]bool{}
	for _, c := range r.Criteria {
		excluded[c.ID] = !applicable(c, in.Now)
		required[c.ID] = c.Mandatory && !excluded[c.ID]
	}
	trusted := true
	untrusted := map[string]bool{}
	for _, d := range r.Sources {
		if d.Purpose == "target" && !slices.Contains([]string{"owner_input", "trusted_tracker", "approved_revision"}, d.Authority) {
			trusted = false
			untrusted[d.ID] = true
		}
	}
	for _, g := range r.Gaps {
		if g.Code == "requirements_untrusted" {
			trusted = false
		}
	}
	trustedCriterion := map[string]bool{}
	for _, c := range r.Criteria {
		ok := trusted || c.Source.ID != "" && !untrusted[c.Source.ID] && len(untrusted) > 0
		for _, q := range c.Preconditions {
			ok = ok && !untrusted[q.ID]
		}
		trustedCriterion[c.ID] = ok
	}
	if !trusted {
		r.Complete = false
	}
	for _, j := range in.Jobs {
		if !j.Required {
			continue
		}
		if j.Purpose == "review" {
			r.Coverage.Total++
			if j.Status == "succeeded" {
				r.Coverage.Completed++
			}
		}
		if j.Status != "succeeded" {
			r.Gaps = append(r.Gaps, domain.Missing("job", j.ID, j.Status, j.Role+" — "+j.Error, "Повторить обязательное задание"))
		}
	}
	type counts struct{ total, passed, failed int }
	stats := map[string]counts{}
	blocker, notes := false, false
	fs := slices.Clone(in.Findings)
	for i := range r.Obligations {
		o := &r.Obligations[i]
		if !o.Required || excluded[o.Criterion] {
			o.Status = "not_applicable"
			continue
		}
		n := stats[o.Criterion]
		n.total++
		o.Status = "not_verified"
		var evidence []string
		kinds := map[string]bool{}
		seen := map[string]bool{}
		var failed domain.Observation
		reason := "missing_evidence"
		for _, v := range in.Observations {
			if v.Obligation != o.ID || v.Snapshot != r.Snapshot || v.Subject != o.Subject || v.Sample != "candidate" || len(o.Assertions) > 0 && !slices.Contains(o.Assertions, v.Assertion) {
				continue
			}
			if v.Reason != "" && v.Result != "violated" {
				reason = v.Reason
			}
			if !v.Verified || len(v.Evidence) == 0 || !slices.Contains(o.Evidence, v.Kind) {
				continue
			}
			if slices.ContainsFunc(v.Evidence, func(id string) bool { return !slices.Contains(in.Evidence, id) }) {
				continue
			}
			if v.Result == "violated" {
				seen[v.Assertion] = true
				failed = v
				o.Status = "failed"
				evidence = append(evidence, v.Evidence...)
			} else if v.Result == "satisfied" {
				seen[v.Assertion] = true
				kinds[v.Kind] = true
				if o.Status != "failed" && len(kinds) == len(o.Evidence) && len(seen) >= len(o.Assertions) {
					o.Status = "passed"
				}
			}
		}
		if len(seen) < len(o.Assertions) && o.Status == "failed" {
			g := domain.Missing("obligation", o.ID, reason, o.Surface+" — проверена только часть утверждений", "Выполнить остальные утверждения")
			r.Gaps = append(r.Gaps, g)
			o.Gaps = append(o.Gaps, g.ID)
		}
		switch o.Status {
		case "failed":
			n.failed++
			if o.Policy != "" || trustedCriterion[o.Criterion] && required[o.Criterion] {
				basis := o.Criterion
				if o.Policy != "" {
					basis = o.Policy
				}
				candidate := domain.Candidate{Title: "Нарушено обязательное условие", Cause: o.ID, Condition: o.Effect, Severity: "high", Criteria: []string{}, Expected: o.Effect, Actual: "violated", Evidence: domain.Sorted(evidence), Reproduce: []string{}, Location: domain.Location{Subject: o.Subject, Side: "evidence", Path: "evidence/" + failed.Evidence[0] + ".json", Line: 1}}
				if failed.Assertion != "" {
					candidate.Reproduce = []string{failed.Scenario, failed.Assertion}
					candidate.Actual = failed.Comparator + " · " + string(failed.Actual)
				}
				if o.Criterion != "" {
					candidate.Criteria = []string{o.Criterion}
				}
				f := findings.New(candidate, "kernel")
				if o.Policy != "" {
					f.Policies = []string{o.Policy}
				}
				f.Status = "confirmed"
				f.Basis = []string{basis}
				fs = append(fs, f)
			}
		case "passed":
			n.passed++
		default:
			r.Complete = false
			if len(o.Gaps) == 0 {
				g := domain.Missing("obligation", o.ID, reason, o.Surface+" — нет пригодного доказательства", "Проверить ожидаемый эффект на выбранной версии")
				o.Gaps = []string{g.ID}
				r.Gaps = append(r.Gaps, g)
			}
		}
		stats[o.Criterion] = n
	}
	for i := range r.Criteria {
		c := &r.Criteria[i]
		n := stats[c.ID]
		switch {
		case excluded[c.ID]:
			c.Status = "not_applicable"
		case n.failed > 0:
			c.Status = "failed"
		case c.Question != "":
			c.Status = "needs_clarification"
		case n.total > 0 && n.passed == n.total:
			c.Status = "passed"
		case n.passed > 0:
			c.Status = "partial"
		default:
			c.Status = "not_verified"
		}
		if c.Mandatory {
			r.Coverage.ByStatus[c.Status]++
		}
		if required[c.ID] {
			r.Coverage.Applicable++
			if c.Status != "passed" && c.Status != "failed" {
				r.Complete = false
			}
		}
	}
	if r.Coverage.Applicable > 0 {
		r.Coverage.PassedRatio = new(float64(r.Coverage.ByStatus["passed"]) / float64(r.Coverage.Applicable))
	} else if r.ReviewType != "code_review" {
		r.Complete = false
	}
	for i := range fs {
		f := &fs[i]
		f.Basis = nil
		if f.Status == "refuted" {
			continue
		}
		notes = true
		unresolved := f.Status == "unresolved" && slices.Contains(in.BlockSeverities, f.Severity)
		if f.Status == "confirmed" {
			f.Basis = slices.Clone(f.Policies)
			for _, id := range f.Criteria {
				if trustedCriterion[id] && required[id] {
					f.Basis = append(f.Basis, id)
				}
			}
			if len(f.Basis) == 0 && slices.Contains(in.BlockSeverities, f.Severity) {
				switch f.Origin {
				case "introduced":
					f.Basis = []string{"introduced_severity"}
				case "pre_existing":
				default:
					unresolved = true
				}
			}
			blocker = blocker || len(f.Basis) > 0
		}
		if unresolved {
			r.Gaps = append(r.Gaps, domain.Missing("finding", f.ID, "unresolved", "Не установлено основание блокировки", "Проверить гипотезу и происхождение на базе и кандидате"))
		}
	}
	r.Findings = findings.Merge(fs)
	if in.Parent != nil {
		compareParent(&r, *in.Parent)
	}
	seenGaps := map[string]bool{}
	r.Gaps = slices.DeleteFunc(r.Gaps, func(g domain.Gap) bool {
		if seenGaps[g.ID] && g.ID != "" {
			return true
		}
		seenGaps[g.ID] = true
		return false
	})
	if len(r.Questions) > 0 || r.Coverage.Unresolved > 0 || slices.ContainsFunc(r.Gaps, func(g domain.Gap) bool { return g.Required }) {
		r.Complete = false
	}
	switch {
	case blocker:
		r.Verdict, r.Exit = "changes_requested", 10
	case !r.Complete || r.Freshness != "current":
		r.Verdict, r.Exit = "inconclusive", 20
	case r.ReviewType == "code_review":
		r.Verdict, r.Exit = "reviewed_only", 21
	case notes:
		r.Verdict = "accepted_with_notes"
	default:
		r.Verdict = "accepted"
	}
	r.Original = r.Exit
	return r
}

func AcceptCI(r domain.Report, snapshot string) bool {
	if snapshot == "" || r.Snapshot != snapshot || r.State != "finished" || r.ReviewType != "acceptance" || r.Simulation || r.Evaluation {
		return false
	}
	if !r.Complete || r.Stale || r.Freshness != "current" || r.Exit != 0 || r.Verdict != "accepted" && r.Verdict != "accepted_with_notes" {
		return false
	}
	if r.Coverage.Applicable == 0 || r.Coverage.ByStatus["passed"] != r.Coverage.Applicable {
		return false
	}
	for _, d := range r.Sources {
		if d.Purpose == "target" && d.Authority != "approved_revision" && d.Authority != "trusted_tracker" {
			return false
		}
	}
	for _, o := range r.Obligations {
		if !o.Required || o.Status == "not_applicable" {
			continue
		}
		if o.Status != "passed" || slices.Contains(o.Evidence, "behavior") && r.Execution != "real" {
			return false
		}
	}
	return !slices.ContainsFunc(r.Gaps, func(g domain.Gap) bool { return g.Required })
}

// A previous counterexample must be detected again on the old build before a
// fresh positive result for the same assertion can establish a fix.
func compareParent(r *domain.Report, parent domain.Report) {
	r.Recheck = map[string]string{}
	for _, f := range r.Findings {
		if len(f.Basis) > 0 {
			r.Recheck[f.ID] = "new"
		}
	}
	for _, f := range parent.Findings {
		if len(f.Basis) == 0 {
			continue
		}
		if r.Recheck[f.ID] == "new" {
			r.Recheck[f.ID] = "still_open"
			continue
		}
		covered, missing := false, false
		for _, old := range parent.Observations {
			if !old.Verified || old.Sample != "candidate" || old.Result != "violated" || old.Obligation != f.Cause {
				continue
			}
			control, fresh := false, false
			for _, v := range r.Observations {
				if v.Scenario != old.Scenario || v.Assertion != old.Assertion || v.Obligation != old.Obligation || len(v.Evidence) == 0 {
					continue
				}
				if v.Sample == "control" && v.Snapshot == parent.Snapshot && v.Result == "violated" {
					control = true
				}
				if v.Sample == "candidate" && v.Snapshot == r.Snapshot && v.Verified && v.Result == "satisfied" {
					fresh = true
				}
			}
			covered = true
			missing = missing || !control || !fresh
		}
		if covered && !missing {
			r.Recheck[f.ID] = "fixed"
			continue
		}
		r.Recheck[f.ID] = "not_rechecked"
		r.Gaps = append(r.Gaps, domain.Missing("finding", f.ID, "not_rechecked", "Прежний блокер не перепроверен", "Повторить исходный сценарий на обеих версиях"))
	}
}
