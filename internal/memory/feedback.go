package memory

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/feedback"
	"github.com/Shemistan/taskcheck/internal/report"
	"github.com/Shemistan/taskcheck/internal/scenario"
)

type Annotation struct {
	feedback.Record
	Criterion string `json:"criterion_id,omitempty"`
	Step      string `json:"step_id,omitempty"`
	Proposal  bool   `json:"proposed_edit,omitempty"`
}

// Annotate can append a proposal but has no access to the plan editor.
func Annotate(ctx context.Context, w feedback.Writer, r domain.Report, in feedback.Input, criterion, author string, now func() time.Time, id func() string) error {
	if r.State != "finished" || r.RunID == "" || r.ID == "" || !clean(author) {
		return feedback.ErrTarget
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if !clean(in.Reason) {
		return feedback.ErrReason
	}
	in.Reason = report.RedactPersonal(in.Reason)
	note := Annotation{Record: feedback.Record{Input: in, Run: r.RunID, Plan: r.ID, Revision: r.Revision, Version: 1, Author: author}, Criterion: criterion}
	switch {
	case in.Assertion != "" && in.Finding == "" && criterion == "":
		if !clean(in.Assertion) {
			return feedback.ErrTarget
		}
		if !slices.Contains([]string{"wrong-scenario", "wrong-expectation", "missing-case"}, in.Decision) {
			return feedback.ErrDecision
		}
		note.Proposal = true
		matches := 0
		for _, o := range r.Obligations {
			for _, aid := range o.Assertions {
				if aid == in.Assertion {
					matches++
					note.Obligation = o.ID
					note.Criterion = o.Criterion
				}
			}
		}
		if matches != 1 {
			return feedback.ErrTarget
		}
		for _, s := range r.Scenarios {
			var script scenario.Scenario
			if json.Unmarshal(s.Script, &script) != nil {
				continue
			}
			for _, a := range script.Assertions {
				if a.ID != in.Assertion || a.Obligation != note.Obligation {
					continue
				}
				step, _, ok := strings.Cut(a.Actual.Ref, ".")
				if ok && clean(step) && slices.ContainsFunc(script.Actions, func(action scenario.Action) bool { return action.ID == step }) {
					if note.Step != "" {
						return feedback.ErrTarget
					}
					note.Step = step
				}
			}
		}
	case criterion != "" && in.Assertion == "" && in.Finding == "":
		if !clean(criterion) || !slices.ContainsFunc(r.Criteria, func(c domain.Criterion) bool { return c.ID == criterion }) {
			return feedback.ErrTarget
		}
		if in.Decision != "missing-case" && in.Decision != "missed" {
			return feedback.ErrDecision
		}
		note.Proposal = in.Decision == "missing-case"
	case in.Decision == "missed" && in.Finding == "" && in.Assertion == "":
	case in.Decision == "accepted-risk" && in.Finding != "" && in.Assertion == "":
		if !clean(in.Finding) || !slices.ContainsFunc(r.Findings, func(f domain.Finding) bool { return f.ID == in.Finding }) {
			return feedback.ErrTarget
		}
	default:
		return feedback.Save(ctx, w, r, in, author, now, id)
	}
	note.ID, note.At = "feedback:"+id(), now().UTC()
	return w.Stage(ctx, r.RunID, note.ID, note)
}
