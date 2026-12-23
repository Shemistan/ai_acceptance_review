package memory

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/stats"
)

// Only attribute a missed case when the owner named a criterion inside the
// job's scope. A general missed report is retained but has no automatic debit.
func applyNote(samples []stats.Sample, r domain.Report, a Annotation) {
	if a.Run != r.RunID || a.Plan != r.ID || a.Revision != r.Revision {
		return
	}
	for i := range samples {
		s := &samples[i]
		switch a.Decision {
		case "confirmed", "false-positive", "accepted-risk":
			for _, f := range r.Findings {
				if a.Finding == f.ID && slices.Contains(f.Reviewers, s.Job) && f.Fingerprint != "" {
					if s.Decisions == nil {
						s.Decisions = map[string]string{}
					}
					s.Decisions[f.Fingerprint] = a.Decision
				}
			}
		case "missed":
			for _, job := range r.Jobs {
				if job.ID == s.Job && a.Criterion != "" && slices.Contains(job.Criteria, a.Criterion) {
					s.Missed = append(s.Missed, domain.Digest([]string{a.Criterion, a.Reason}))
				}
			}
		}
	}
}

// Project feedback at read time. The stored original decision stays intact.
func (d *DB) Samples(ctx context.Context, project string) ([]stats.Sample, error) {
	rows, err := d.db.QueryContext(ctx, `SELECT s.data,r.result FROM review_stats s LEFT JOIN runs r ON r.id=s.run
 WHERE s.project=? AND (r.state='finished' OR r.id IS NULL) ORDER BY s.run`, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var order []string
	reports := map[string]domain.Report{}
	jobs := map[string][]stats.Sample{}
	for rows.Next() {
		var raw, data []byte
		var samples []stats.Sample
		if err = rows.Scan(&raw, &data); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(raw, &samples); err != nil {
			return nil, err
		}
		if len(samples) == 0 {
			continue
		}
		if len(data) > 0 {
			var r domain.Report
			if err = json.Unmarshal(data, &r); err != nil {
				return nil, err
			}
			reports[r.RunID] = r
		}
		jobs[samples[0].Run] = samples
		order = append(order, samples[0].Run)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	notes, err := d.db.QueryContext(ctx, `SELECT t.run,t.result FROM stages t JOIN review_stats s ON s.run=t.run WHERE s.project=? AND t.job LIKE 'feedback:%' ORDER BY t.rowid`, project)
	if err != nil {
		return nil, err
	}
	defer notes.Close()
	for notes.Next() {
		var run string
		var raw []byte
		var a Annotation
		if err = notes.Scan(&run, &raw); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(raw, &a); err != nil {
			return nil, err
		}
		applyNote(jobs[run], reports[run], a)
	}
	if err = notes.Err(); err != nil {
		return nil, err
	}
	var out []stats.Sample
	for _, key := range order {
		out = append(out, jobs[key]...)
	}
	return out, nil
}

// Durations are per logical job. Do not substitute the wall time of the run
// when execution timestamps were not recorded.
func (d *DB) Durations(ctx context.Context, run string, samples []stats.Sample) error {
	rows, err := d.db.QueryContext(ctx, "SELECT job,kind,at FROM events WHERE run=? AND job<>'' ORDER BY seq", run)
	if err != nil {
		return err
	}
	defer rows.Close()
	starts := map[string]time.Time{}
	seconds := map[string]float64{}
	for rows.Next() {
		var job, kind string
		var at time.Time
		if err = rows.Scan(&job, &kind, &at); err != nil {
			return err
		}
		switch kind {
		case "running":
			starts[job] = at
		case "succeeded", "failed", "cancelled", "timeout":
			if start, ok := starts[job]; ok && !at.Before(start) {
				seconds[job] += at.Sub(start).Seconds()
				delete(starts, job)
			}
		}
	}
	for i := range samples {
		if total, ok := seconds[samples[i].Job]; ok {
			samples[i].Seconds = &total
		}
	}
	return rows.Err()
}
