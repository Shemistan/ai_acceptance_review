package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/findings"
	"github.com/Shemistan/taskcheck/internal/routing"
	"github.com/Shemistan/taskcheck/internal/runner"
	"github.com/Shemistan/taskcheck/internal/snapshot"
	"github.com/Shemistan/taskcheck/internal/verdict"
	"github.com/Shemistan/taskcheck/prompts"
)

type ReviewPacket struct {
	Subjects       []string             `json:"subject_prefixes,omitempty"`
	Specialization string               `json:"role_instructions,omitempty"`
	Observations   []domain.Observation `json:"observations,omitempty"`
	Snapshot       string               `json:"snapshot_id"`
	Questions      []domain.Question    `json:"questions"`
	Criteria       []domain.Criterion   `json:"criteria"`
	Scenarios      []domain.Scenario    `json:"scenarios"`
	Obligations    []domain.Obligation  `json:"obligations"`
	Changes        []snapshot.Change    `json:"changes"`
	Files          map[string]string    `json:"files"`
}
type ReviewResult struct {
	Version     int                `json:"schema_version"`
	Candidates  []domain.Candidate `json:"candidates"`
	Limitations []string           `json:"limitations"`
}

func (p ReviewPacket) file(loc domain.Location) (string, bool) {
	key := loc.Path
	if len(p.Subjects) > 0 {
		if !slices.Contains(p.Subjects, loc.Subject) {
			return "", false
		}
		key = loc.Subject + "/" + loc.Path
	} else if loc.Subject != "main" {
		return "", false
	}
	body, ok := p.Files[key]
	return body, ok
}

func (r ReviewResult) Check(packet ReviewPacket) error {
	for _, c := range r.Candidates {
		for _, id := range c.Criteria {
			if !slices.ContainsFunc(packet.Criteria, func(v domain.Criterion) bool { return v.ID == id }) {
				return errors.New("unissued criterion")
			}
		}
		loc := c.Location
		body, ok := packet.file(loc)
		if !ok || loc.Side != "head" || loc.Line < 1 || loc.Line > 1+strings.Count(strings.TrimSuffix(body, "\n"), "\n") || slices.ContainsFunc(c.Evidence, func(id string) bool {
			return !slices.ContainsFunc(packet.Observations, func(v domain.Observation) bool { return v.Subject == loc.Subject && slices.Contains(v.Evidence, id) })
		}) {
			return errors.New("unissued evidence or location")
		}
	}
	return nil
}

func reviewPacket(p domain.Plan, a domain.Assignment, s snapshot.Snapshot, observations ...domain.Observation) (ReviewPacket, []string) {
	b := routing.Project(p, a)
	packet := ReviewPacket{Observations: observations, Snapshot: s.ID, Questions: b.Questions, Criteria: b.Criteria, Scenarios: b.Scenarios, Obligations: b.Obligations, Files: map[string]string{}}
	for _, sub := range p.Subjects {
		if sub.Subject != "" && sub.ID != "" {
			packet.Subjects = append(packet.Subjects, sub.Subject)
		}
	}
	role, _ := routing.Role(&p, a.Role)
	if _, ok := p.Templates[a.Role]; ok {
		packet.Specialization = role.Instructions
	}
	relevant := func(name string) bool {
		ext := path.Ext(name)
		switch a.Role {
		case "business-analyst":
			return false
		case "frontend-developer", "ux-designer":
			return slices.Contains([]string{".js", ".mjs", ".ts", ".tsx", ".jsx", ".css", ".html", ".vue", ".svelte", ".scss"}, ext)
		case "backend-developer":
			return !slices.Contains([]string{".css", ".scss", ".tsx", ".jsx", ".vue", ".svelte"}, ext)
		}
		return true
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
		if relevant(c.Path) || c.OldPath != "" && relevant(c.OldPath) {
			packet.Changes = append(packet.Changes, c)
			changed[c.Path] = true
		}
	}
	for _, f := range s.Files {
		if !relevant(f.Path) {
			continue
		}
		if f.Omitted == "policy_denied" {
			gaps = append(gaps, f.Path+": policy_denied")
		}
		if f.Omitted != "" || f.Binary || len(f.Data) == 0 {
			continue
		}
		v := file{path: f.Path, body: string(f.Data)}
		if a.Role == "frontend-developer" || a.Role == "ux-designer" {
			v.rank++
		}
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
	left := min(role.ContextBytes, p.Limits.InputBytes) - len(data) - routing.Overhead(a.Role)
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
	modelInput := modelSnapshot(s, e.Config.Privacy.Exclude)
	p := saved.Plan
	p.Assignments = slices.Clone(p.Assignments)
	p.Gaps = slices.Clone(p.Gaps)
	p.Obligations = slices.Clone(p.Obligations)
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
	measurements, err := e.measureOnce(ctx, saved, &p, s)
	if err != nil {
		return domain.Report{}, err
	}
	limitations := append(slices.Clone(p.Discovery.Gaps), measurements.limitations...)
	seenRoles := map[string]int{}
	for i, a := range p.Assignments {
		w := &worklist[i]
		bounded := p
		if size := e.Config.Profiles[a.Profile].ContextBytes; size > 0 {
			bounded.Limits.InputBytes = min(size, p.Limits.InputBytes)
		}
		var observations []domain.Observation
		classes := e.Config.Profiles[a.Profile].DataClasses
		if classes == nil || slices.Contains(classes, "artifacts") {
			for _, v := range measurements.observations {
				if v.Sample == "candidate" && slices.Contains(a.Obligations, v.Obligation) {
					if v.Environment != nil {
						env := *v.Environment
						env.Browser.Binary = ""
						v.Environment = &env
					}
					observations = append(observations, v)
				}
			}
		}
		if len(observations) > 0 {
			p.Assignments[i].Limitations = slices.DeleteFunc(slices.Clone(a.Limitations), func(reason string) bool { return reason == "static_only" })
		}
		packet, omitted := reviewPacket(bounded, a, modelInput, observations...)
		limitations = append(limitations, omitted...)
		if len(omitted) > 0 {
			p.Gaps = append(p.Gaps, domain.Missing("input", a.Role, "input_limit", "Пропущены фрагменты", "Уточнить область проверки"))
		}
		id := "review-" + a.Role
		seenRoles[a.Role]++
		if seenRoles[a.Role] > 1 {
			id += fmt.Sprintf("-%d", seenRoles[a.Role])
		}
		if _, used := workPackets[id]; used || len(id) > 128 {
			id = "review-" + domain.Digest([]any{a.Role, a.Profile, i})
		}
		job := e.newJob(id, "review", a.Role, a.Profile, []string{planID}, a.Criteria)
		if len(packet.Subjects) > 0 {
			job.Subjects = slices.Clone(packet.Subjects)
		}
		job.Required = a.Required
		if err := e.queue(dbctx, &job); err != nil {
			return domain.Report{}, err
		}
		workPackets[job.ID] = packet
		instructions := prompts.Review[a.Role]
		if packet.Specialization != "" {
			instructions = prompts.CommonReview
		}
		w.call = call{job: job, payload: packet, instructions: instructions, schema: "review_result", dst: &w.result, validate: func() error { return w.result.Check(packet) }}
		tasks = append(tasks, runner.Task{ID: job.ID, DependsOn: job.Depends, Profile: a.Profile, Timeout: timeout, Run: func(child context.Context) error {
			if a.Decision == "missing" {
				return errors.New("unavailable")
			}
			if len(p.Assignments) > p.Estimate.Remaining && p.Mode != "auto" {
				return errors.New("budget")
			}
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
	var parent *domain.Report
	if e.Checks != nil {
		parent = e.Checks.Parent
	}
	r := verdict.Evaluate(verdict.Input{Parent: parent, Plan: p, Observations: measurements.observations, Evidence: measurements.evidence, Jobs: jobs, Findings: fs, BlockSeverities: e.Config.Verdict.Block, Freshness: freshness, Now: e.Now()})
	r.ModelIsolation = domain.ModelIsolation(jobs)
	scopeStatuses(&r)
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
	r.Execution = measurements.execution
	r.Usage.Checks = measurements.ran
	r.Coverage.Skipped = len(p.Scenarios) - measurements.ran
	return r, err
}
