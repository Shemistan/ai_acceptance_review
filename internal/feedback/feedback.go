// Package feedback records local annotations independently of the verdict.
package feedback

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/policy"
	"github.com/Shemistan/taskcheck/internal/report"
)

// Writer deliberately has no method for updating a report or a plan.
type Writer interface {
	Stage(context.Context, string, string, any) error
}

type Input struct {
	Finding   string `json:"finding_id,omitempty"`
	Assertion string `json:"assertion_id,omitempty"`
	Decision  string `json:"decision"`
	Reason    string `json:"reason"`
}

type Record struct {
	Input
	Version    int       `json:"schema_version"`
	ID         string    `json:"feedback_id"`
	Run        string    `json:"run_id"`
	Plan       string    `json:"plan_id"`
	Revision   int       `json:"revision"`
	Obligation string    `json:"obligation_id,omitempty"`
	Author     string    `json:"author"`
	At         time.Time `json:"created_at"`
}

var (
	ErrTarget   = errors.New("нужен один существующий finding_id или assertion_id")
	ErrReason   = errors.New("укажите непустое безопасное обоснование")
	ErrDecision = errors.New("unsupported: feedback decision")
)

// Save appends a new record even if a previous decision exists for this target.
// A false-positive annotation is never a transition out of confirmed.
func Save(ctx context.Context, db Writer, r domain.Report, in Input, author string, now func() time.Time, id func() string) error {
	switch in.Decision {
	case "false-positive", "confirmed", "wrong-scenario", "wrong-severity", "other":
	default:
		return ErrDecision
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if in.Reason == "" || !utf8.ValidString(in.Reason) || policy.Sensitive(in.Reason) ||
		strings.ContainsFunc(in.Reason, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) {
		return ErrReason
	}
	in.Reason = report.RedactPersonal(in.Reason)
	if (in.Finding == "") == (in.Assertion == "") || r.State != "finished" || r.RunID == "" || r.ID == "" ||
		policy.Sensitive(in.Finding) || policy.Sensitive(in.Assertion) {
		return ErrTarget
	}
	rec := Record{Input: in, Version: 1, Run: r.RunID, Plan: r.ID, Revision: r.Revision, Author: author}
	matches := 0
	if in.Finding != "" {
		for _, f := range r.Findings {
			if f.ID == in.Finding {
				matches++
			}
		}
	} else {
		for _, o := range r.Obligations {
			for _, aid := range o.Assertions {
				if aid == in.Assertion {
					rec.Obligation = o.ID
					matches++
				}
			}
		}
	}
	if matches != 1 {
		return ErrTarget
	}
	rec.At, rec.ID = now().UTC(), "feedback:"+id()
	return db.Stage(ctx, rec.Run, rec.ID, rec)
}
