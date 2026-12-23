package app

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/findings"
	"github.com/Shemistan/taskcheck/internal/runner"
	"github.com/Shemistan/taskcheck/internal/snapshot"
	"github.com/Shemistan/taskcheck/internal/verdict"
	"github.com/Shemistan/taskcheck/prompts"
	"github.com/Shemistan/taskcheck/roles"
)

type ReviewPacket struct {
	Snapshot  string             `json:"snapshot_id"`
	Questions []domain.Question  `json:"questions"`
	Criteria  []domain.Criterion `json:"criteria"`
	Changes   []snapshot.Change  `json:"changes"`
	Files     map[string]string  `json:"files"`
}
type ReviewResult struct {
	Version     int                `json:"schema_version"`
	Candidates  []domain.Candidate `json:"candidates"`
	Limitations []string           `json:"limitations"`
}

func (r ReviewResult) Check(packet ReviewPacket) error {
	for _, c := range r.Candidates {
		for _, id := range c.Criteria {
			if !slices.ContainsFunc(packet.Criteria, func(v domain.Criterion) bool { return v.ID == id }) {
				return errors.New("unissued criterion")
			}
		}
		loc := c.Location
		body, ok := packet.Files[loc.Path]
		if !ok || loc.Subject != "main" || loc.Side != "head" || loc.Line < 1 || loc.Line > 1+strings.Count(strings.TrimSuffix(body, "\n"), "\n") || len(c.Evidence) > 0 {
			return errors.New("unissued evidence or location")
		}
	}
	return nil
}

func reviewPacket(p domain.Plan, a domain.Assignment, s snapshot.Snapshot) (ReviewPacket, []string) {
	packet := ReviewPacket{Snapshot: s.ID, Changes: s.Changes, Files: map[string]string{}}
	for _, q := range p.Review {
		if q.ID == a.Question {
			packet.Questions = append(packet.Questions, q)
		}
	}
	for _, c := range p.Criteria {
		if slices.Contains(a.Criteria, c.ID) {
			packet.Criteria = append(packet.Criteria, c)
		}
	}
	var gaps []string
	// Rank relevant unchanged files alongside changed files, before the rest.
	type file struct {
		path, body string
		rank       int
	}
	var files []file
	changed := map[string]bool{}
	for _, c := range s.Changes {
		changed[c.Path] = true
	}
	for _, f := range s.Files {
		if f.Omitted == "policy_denied" {
			gaps = append(gaps, f.Path+": policy_denied")
		}
		if f.Omitted != "" || f.Binary || len(f.Data) == 0 {
			continue
		}
		v := file{path: f.Path, body: string(f.Data)}
		if changed[f.Path] {
			v.rank++
		}
		lower := strings.ToLower(f.Path + " " + v.body)
		for _, c := range packet.Criteria {
			for _, surface := range c.Surfaces {
				if strings.Contains(lower, strings.ToLower(strings.TrimPrefix(surface, "http_"))) {
					v.rank++
				}
			}
		}
		files = append(files, v)
	}
	slices.SortStableFunc(files, func(a, b file) int { return b.rank - a.rank })
	data, _ := json.Marshal(packet)
	left := p.Limits.InputBytes - len(data) - 2048
	for _, v := range files {
		if v.rank == 0 && len(packet.Files) > 0 {
			continue
		}
		data, _ := json.Marshal(v.body)
		size := len(data) + len(v.path) + 5
		if size > left {
			gaps = append(gaps, v.path+": input_limit")
			continue
		}
		packet.Files[v.path] = v.body
		left -= size
	}
	return packet, gaps
}

func (e Engine) Review(ctx context.Context, saved Saved, s snapshot.Snapshot) (domain.Report, error) {
	dbctx := context.WithoutCancel(ctx)
	s = modelSnapshot(s, e.Config.Privacy.Exclude)
	p := saved.Plan
	q := runner.Queue{Parallel: p.Limits.Parallel, ProfileLimits: map[string]int{}}
	for id, v := range e.Config.Profiles {
		q.ProfileLimits[id] = v.MaxParallel
	}
	timeout, _ := time.ParseDuration(p.Limits.JobTimeout)
	type work struct {
		call   call
		result ReviewResult
		fatal  error
	}
	worklist := make([]work, len(p.Assignments))
	workPackets := map[string]ReviewPacket{}
	// The immutable plan is a prerequisite of every first-round job.
	planID := "plan-" + p.ID
	tasks := []runner.Task{{ID: planID, Run: func(context.Context) error {
		if p.Snapshot != s.ID || p.Digest == "" {
			return errors.New("source_changed")
		}
		return nil
	}}}
	limitations := append(slices.Clone(p.Discovery.Gaps), "Только статический разбор. Сборка и исполнение проверок недоступны.")
	for i, a := range p.Assignments {
		w := &worklist[i]
		bounded := p
		if size := e.Config.Profiles[a.Profile].ContextBytes; size > 0 {
			bounded.Limits.InputBytes = min(size, p.Limits.InputBytes)
		}
		packet, omitted := reviewPacket(bounded, a, s)
		limitations = append(limitations, omitted...)
		if len(omitted) > 0 {
			p.Gaps = append(p.Gaps, domain.Missing("input", a.Role, "input_limit", "Пропущены фрагменты", "Уточнить область проверки"))
		}
		job := e.newJob("review-"+a.Role, "review", a.Role, a.Profile, []string{planID}, a.Criteria)
		if err := e.Ledger.Job(dbctx, e.Run, e.Budget, job); err != nil {
			return domain.Report{}, err
		}
		workPackets[job.ID] = packet
		w.call = call{job: job, payload: packet, instructions: roles.Catalog[a.Role] + "\n" + prompts.Review, schema: "review_result", dst: &w.result, validate: func() error { return w.result.Check(packet) }}
		tasks = append(tasks, runner.Task{ID: job.ID, DependsOn: job.Depends, Profile: a.Profile, Timeout: timeout, Run: func(child context.Context) error {
			reason, err := e.dispatch(child, &w.call)
			w.fatal = err
			if err != nil {
				return err
			}
			if reason != "" {
				return errors.New(reason)
			}
			return nil
		}})
	}
	results, err := q.Run(ctx, tasks)
	if err != nil {
		return domain.Report{}, err
	}
	jobs := slices.Clone(saved.PlanningJobs)
	var fs []domain.Finding
	for i, result := range results[1:] {
		w := worklist[i]
		if w.fatal != nil {
			return domain.Report{}, w.fatal
		}
		j := w.call.job
		j.Status = result.Status
		if result.Err != nil {
			if j.Usage == 0 && j.Status == "failed" {
				j.Status = "skipped"
			}
			j.Error = result.Err.Error()
		} else {
			limitations = append(limitations, w.result.Limitations...)
			for _, c := range w.result.Candidates {
				fs = append(fs, findings.New(c, j.ID))
			}
		}
		if err = e.Ledger.Job(dbctx, e.Run, e.Budget, j); err != nil {
			return domain.Report{}, err
		}
		jobs = append(jobs, j)
	}
	if err = e.Ledger.SetState(dbctx, e.Run, "verifying", nil); err != nil {
		return domain.Report{}, err
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return domain.Report{}, ctx.Err()
	}
	fs = findings.Merge(fs)
	if err = e.adjudicate(ctx, p, fs, workPackets, &jobs, &limitations); err != nil {
		return domain.Report{}, err
	}
	if ctx.Err() != nil {
		p.Gaps = append(p.Gaps, domain.Missing("run", e.Run, "timeout", "Истёк срок запуска", "Повторить с достаточным лимитом времени"))
	}
	freshness := e.Freshness()
	if errors.Is(ctx.Err(), context.Canceled) {
		return domain.Report{}, ctx.Err()
	}
	r := verdict.Evaluate(verdict.Input{Plan: p, Jobs: jobs, Findings: fs, BlockSeverities: e.Config.Verdict.Block, Freshness: freshness, Now: e.Now()})
	r.Limitations = domain.Sorted(limitations)
	for _, g := range r.Gaps {
		if g.Required {
			r.Next = append(r.Next, g.Remedy)
		}
	}
	if freshness != "current" {
		r.Next = append(r.Next, "Перепланировать по текущей версии входов")
	}
	r.Next = domain.Sorted(r.Next)
	r.Usage, err = e.Ledger.Usage(dbctx, e.Budget)
	return r, err
}
