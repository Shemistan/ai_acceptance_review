// Package stats aggregates local review metadata. It never stores prompts,
// source text, raw observations or images.
package stats

import (
	"cmp"
	"errors"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/Shemistan/taskcheck/internal/domain"
)

type Sample struct {
	Project, Run, Role, Profile, Model, Template, Task, Job, Round, Scope string
	Attempt                                                               int
	Completed, Independent, Shadow                                        bool
	Seconds, Cost                                                         *float64
	Estimated                                                             bool
	Tokens                                                                *int
	// Keys are stable defect fingerprints, never titles.
	Decisions map[string]string
	Missed    []string
}

type Rating struct {
	By         map[string]string `json:"by"`
	Jobs       int               `json:"jobs"`
	Completed  int               `json:"completed"`
	Rounds     int               `json:"independent_rounds"`
	Comparable int               `json:"comparable"`
	Confidence string            `json:"confidence"`
	Confirmed  int               `json:"confirmed"`
	Refuted    int               `json:"refuted"`
	Disputed   int               `json:"disputed"`
	Unique     int               `json:"unique"`
	Missed     int               `json:"missed"`
	Usefulness *float64          `json:"usefulness"`
	P50        *float64          `json:"p50_seconds"`
	P95        *float64          `json:"p95_seconds"`
	Tokens     *int              `json:"tokens"`
	Cost       *float64          `json:"cost_usd"`
	Estimated  int               `json:"estimated_costs"`
	Known      float64           `json:"known_cost_fraction"`
}

func dimensions(s Sample) map[string]string {
	return map[string]string{"project": s.Project, "role": s.Role, "profile": s.Profile, "model": s.Model, "template": s.Template, "task": s.Task}
}

func Aggregate(samples []Sample, by []string, threshold int) ([]Rating, error) {
	if threshold <= 0 {
		threshold = 20
	}
	if len(by) == 0 {
		by = []string{"role", "profile"}
	}
	for i, k := range by {
		if _, ok := dimensions(Sample{})[k]; !ok || slices.Contains(by[:i], k) {
			return nil, errors.New("unsupported: stats --by")
		}
	}
	type jobKey struct{ project, run, job string }
	latest := map[jobKey]Sample{}
	for _, s := range samples {
		if s.Shadow {
			continue
		}
		k := jobKey{s.Project, s.Run, s.Job}
		prev, ok := latest[k]
		if !ok || s.Attempt > prev.Attempt || s.Attempt == prev.Attempt && s.Completed && !prev.Completed {
			latest[k] = s
		}
	}
	type round struct{ project, run, id, scope, role string }
	type pair struct{ project, profile, defect string }
	type bucket struct {
		Rating
		times          []float64
		known          int
		rounds         map[round]bool
		decisions      map[pair]string
		unique, missed map[pair]bool
		counts         map[[3]string]int
	}
	groups := map[string]*bucket{}
	peers := map[round][]Sample{}
	for _, s := range latest {
		if s.Completed && s.Independent && s.Round != "" && s.Scope != "" && s.Model != "" && s.Profile != "" {
			k := round{s.Project, s.Run, s.Round, s.Scope, s.Role}
			peers[k] = append(peers[k], s)
		}
	}
	// Fix accumulation order for floating-point totals.
	keys := slices.SortedFunc(maps.Keys(latest), func(a, b jobKey) int {
		return cmp.Or(cmp.Compare(a.project, b.project), cmp.Compare(a.run, b.run), cmp.Compare(a.job, b.job))
	})
	for _, key := range keys {
		s := latest[key]
		fields := dimensions(s)
		maps.DeleteFunc(fields, func(k, v string) bool { return !slices.Contains(by, k) })
		key := domain.Digest(fields)
		b := groups[key]
		if b == nil {
			b = &bucket{Rating: Rating{By: fields}, rounds: map[round]bool{}, decisions: map[pair]string{}, unique: map[pair]bool{}, missed: map[pair]bool{}, counts: map[[3]string]int{}}
			groups[key] = b
		}
		b.Jobs++
		if s.Seconds != nil {
			b.times = append(b.times, *s.Seconds)
		}
		if s.Cost != nil {
			if b.Cost == nil {
				b.Cost = new(float64)
			}
			*b.Cost += *s.Cost
			b.known++
			if s.Estimated {
				b.Estimated++
			}
		}
		if s.Tokens != nil {
			if b.Tokens == nil {
				b.Tokens = new(int)
			}
			*b.Tokens += *s.Tokens
		}
		combo := [3]string{s.Project, s.Role, s.Model}
		if _, ok := b.counts[combo]; !ok {
			b.counts[combo] = 0
		}
		if !s.Completed {
			continue
		}
		b.Completed++
		k := round{s.Project, s.Run, s.Round, s.Scope, s.Role}
		comparable := s.Independent && s.Model != "" && s.Profile != "" && slices.ContainsFunc(peers[k], func(p Sample) bool { return p.Model != s.Model && p.Profile != s.Profile })
		if comparable {
			b.Comparable++
			b.rounds[k] = true
			b.counts[combo]++
		}
		for _, id := range s.Missed {
			b.missed[pair{s.Project, s.Profile, id}] = true
		}
		for id, status := range s.Decisions {
			if status == "accepted-risk" {
				continue
			}
			p := pair{s.Project, s.Profile, id}
			if old := b.decisions[p]; old != "" && old != status {
				status = "disputed"
			}
			b.decisions[p] = status
			if comparable && status == "confirmed" && !slices.ContainsFunc(peers[k], func(other Sample) bool { _, found := other.Decisions[id]; return other.Model != s.Model && found }) {
				b.unique[p] = true
			}
		}
	}
	result := []Rating{}
	for _, key := range slices.Sorted(maps.Keys(groups)) {
		b := groups[key]
		for p, status := range b.decisions {
			switch status {
			case "confirmed":
				b.Confirmed++
				if b.unique[p] {
					b.Unique++
				}
			case "refuted", "false-positive":
				b.Refuted++
			default:
				b.Disputed++
			}
		}
		b.Rounds, b.Missed = len(b.rounds), len(b.missed)
		if n := b.Confirmed + b.Refuted; n > 0 {
			b.Usefulness = new(float64(b.Confirmed) / float64(n))
		}
		b.Known = float64(b.known) / float64(b.Jobs)
		if b.known < b.Jobs {
			b.Cost = nil
		}
		if n := len(b.times); n > 0 {
			slices.Sort(b.times)
			b.P50 = &b.times[(n-1)/2]
			b.P95 = &b.times[int(math.Ceil(float64(n)*0.95))-1]
		}
		for _, count := range b.counts {
			if count < threshold {
				b.Confidence = "мало данных"
			}
		}
		result = append(result, b.Rating)
	}
	return result, nil
}

// Samples projects only first-round review jobs. A report does not establish
// independent competition unless scope and model identities are known.
func Samples(project, template string, r domain.Report) []Sample {
	var out []Sample
	for _, j := range r.Jobs {
		if j.Purpose != "review" {
			continue
		}
		s := Sample{Project: project, Run: r.RunID, Role: j.Role, Model: j.Model, Profile: j.Profile, Template: template, Task: strings.Join(domain.Sorted(r.Work), ","), Job: j.ID, Attempt: j.Attempts, Completed: j.Status == "succeeded", Cost: j.EstimatedCost, Estimated: j.EstimatedCost != nil, Tokens: j.Tokens, Decisions: map[string]string{}}
		if len(j.Criteria) > 0 && len(j.Subjects) > 0 && len(j.Depends) == 1 && j.Depends[0] == "plan-"+r.ID {
			s.Round = r.ID
			s.Independent = true
			s.Scope = domain.Digest([]any{r.Snapshot, domain.Sorted(j.Criteria), domain.Sorted(j.Subjects)})
		}
		for _, f := range r.Findings {
			if slices.Contains(f.Reviewers, j.ID) && f.Fingerprint != "" {
				s.Decisions[f.Fingerprint] = f.Status
			}
		}
		out = append(out, s)
	}
	return out
}
