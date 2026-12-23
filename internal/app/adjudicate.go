package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/routing"
	"github.com/Shemistan/taskcheck/prompts"
)

// Only issued lines on the candidate side can support a counterclaim.
// Neither the reviewer identities nor the preliminary decision are sent.
type dispute struct {
	ID        string               `json:"finding_id"`
	Claim     domain.Candidate     `json:"claim"`
	Snapshot  string               `json:"snapshot_id"`
	Criteria  []domain.Criterion   `json:"criteria"`
	Lines     map[string]string    `json:"evidence"`
	Objection *domain.Adjudication `json:"objection,omitempty"`
}

func (d dispute) check(a domain.Adjudication, job string) error {
	if a.Job != job || a.Finding != d.ID || strings.TrimSpace(a.Reason) == "" ||
		a.Decision == "refuted" && (len(a.Counter) == 0 || a.Question != "") {
		return errors.New("unsubstantiated decision")
	}
	for _, id := range slices.Concat(a.Support, a.Counter) {
		if strings.TrimSpace(d.Lines[id]) == "" || slices.Contains(a.Support, id) && slices.Contains(a.Counter, id) {
			return errors.New("invalid evidence")
		}
	}
	return nil
}

func (e Engine) adjudicate(ctx context.Context, p domain.Plan, fs []domain.Finding, packets map[string]ReviewPacket, jobs *[]domain.Job, limitations *[]string) error {
	profiles := map[string]string{}
	for _, j := range *jobs {
		profiles[j.ID] = j.Profile
	}
	for i := range fs {
		f := &fs[i]
		if f.Status != "unresolved" || ctx.Err() != nil {
			continue
		}
		// The first original and its job are linked before deduplication.
		var origin string
		var packet ReviewPacket
		for _, job := range f.Reviewers {
			if body, ok := packets[job].file(f.Location); ok && body != "" {
				origin, packet = job, packets[job]
				break
			}
		}
		if origin == "" {
			continue
		}
		d := dispute{ID: f.ID, Claim: f.Candidate, Snapshot: p.Snapshot, Lines: map[string]string{}}
		for _, criterion := range p.Criteria {
			if slices.Contains(f.Criteria, criterion.ID) {
				d.Criteria = append(d.Criteria, criterion)
			}
		}
		body, _ := packet.file(f.Location)
		lines := strings.Split(body, "\n")
		for n := max(1, f.Location.Line-12); n <= min(len(lines), f.Location.Line+12); n++ {
			if strings.TrimSpace(lines[n-1]) != "" {
				d.Lines[fmt.Sprintf("L%d", n)] = lines[n-1]
			}
		}
		previous := profiles[origin]
		deps := f.Reviewers
		for _, role := range []string{"skeptic", "arbiter"} {
			pool := routing.Pool(ctx, e.Config, e.Provider)
			chosen := routing.Independent(e.Config, pool, previous)
			if chosen == previous {
				*limitations = append(*limitations, "Один профиль, независимость ограничена новой сессией.")
			}
			job := e.newJob(role+"-"+f.ID, role, role, chosen, deps, f.Criteria)
			var a domain.Adjudication
			c := call{job: job, payload: d, instructions: prompts.Service[role], schema: "adjudication", dst: &a, validate: func() error { return d.check(a, job.ID) }}
			reason, err := e.service(ctx, &c)
			if err != nil {
				return err
			}
			*jobs = append(*jobs, c.job)
			if reason != "" {
				break
			}
			f.Adjudications = append(f.Adjudications, a)
			if a.Decision == "refuted" {
				f.Status = "refuted"
				break
			}
			d.Objection = &a
			deps = []string{job.ID}
			previous = chosen
		}
	}
	return nil
}
