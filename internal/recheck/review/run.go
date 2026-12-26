// Package review applies a recheck selection to the normal review and verdict pipeline.
package review

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/recheck"
	"github.com/Shemistan/taskcheck/internal/verdict"
)

type Review func(context.Context, domain.Plan) (domain.Report, error)

// Execute always runs the new code review. Only scenario execution is filtered.
// The private applicability projection is used solely for the verdict, and is
// never saved as a candidate observation or charged as an execution.
func Execute(ctx context.Context, p domain.Plan, history []domain.Report, old, next recheck.Graph, files recheck.Reader, full bool, block []string, now func() time.Time, review Review) (domain.Report, recheck.Selection, error) {
	if len(history) == 0 || p.Snapshot == "" || p.Snapshot != next.Snapshot || domain.Digest([]any{p.Sources, p.Criteria}) != next.Requirements {
		return domain.Report{}, recheck.Selection{}, errors.New("invalid recheck inputs")
	}
	parent := history[len(history)-1]
	selection := recheck.Select(ctx, parent, old, next, files, full)
	work := p
	work.Scenarios = slices.DeleteFunc(slices.Clone(p.Scenarios), func(s domain.Scenario) bool { return slices.Contains(selection.Reuse, s.ID) })
	r, err := review(ctx, work)
	if err != nil {
		return r, selection, err
	}
	r.Scenarios = p.Scenarios
	if len(selection.Reuse) > 0 || slices.ContainsFunc(r.Gaps, func(g domain.Gap) bool { return g.Code == "not_rechecked" }) {
		observations := slices.Clone(r.Observations)
		ids := slices.Clone(r.Evidence)
		for _, v := range parent.Observations {
			if v.Sample == "candidate" && slices.Contains(selection.Reuse, v.Scenario) {
				v.Snapshot = p.Snapshot
				observations = append(observations, v)
				ids = append(ids, v.Evidence...)
			}
		}
		// Retain any execution errors. Recompute coverage gaps from the combined
		// evidence instead of keeping missing-evidence gaps for skipped checks.
		plan := p
		plan.Gaps = slices.Clone(p.Gaps)
		for _, g := range r.Gaps {
			if g.Code != "missing_evidence" && g.Code != "not_rechecked" {
				plan.Gaps = append(plan.Gaps, g)
			}
		}
		findings := slices.DeleteFunc(slices.Clone(r.Findings), func(f domain.Finding) bool { return slices.Contains(f.Reviewers, "kernel") })
		combined := verdict.Evaluate(verdict.Input{Plan: plan, Jobs: r.Jobs, Observations: observations, Evidence: ids, Findings: findings, BlockSeverities: block, Freshness: r.Freshness, Now: now()})
		combined.Observations, combined.Evidence = r.Observations, r.Evidence
		combined.Assignments = r.Assignments
		combined.Usage, combined.Run, combined.Limitations = r.Usage, r.Run, r.Limitations
		combined.Coverage.Skipped = r.Coverage.Skipped
		for _, id := range selection.Reuse {
			combined.Limitations = append(combined.Limitations, "Перенесено из "+parent.RunID+" · "+id)
		}
		for _, g := range combined.Gaps {
			if g.Required {
				combined.Next = append(combined.Next, g.Remedy)
			}
		}
		r = combined
	}
	recheck.Compare(history, &r)
	recheck.CheckRoutes(parent, &r, next)
	return r, selection, nil
}
