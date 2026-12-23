package eval

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Shemistan/taskcheck/internal/app"
	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/criteria"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/findings"
	"github.com/Shemistan/taskcheck/internal/obligations"
	"github.com/Shemistan/taskcheck/internal/planner"
	"github.com/Shemistan/taskcheck/internal/policy"
	"github.com/Shemistan/taskcheck/internal/providers"
	"github.com/Shemistan/taskcheck/internal/routing"
	"github.com/Shemistan/taskcheck/internal/snapshot"
	"github.com/Shemistan/taskcheck/internal/source"
	"github.com/Shemistan/taskcheck/internal/verdict"
	"github.com/Shemistan/taskcheck/prompts"
	"github.com/Shemistan/taskcheck/schemas/v1"
)

type strategy struct {
	id                      string
	blind, audit, challenge bool
	reviewers               int
}

var strategies = []strategy{
	{id: "0"},
	{id: "A", reviewers: 1},
	{id: "B", blind: true, reviewers: 1},
	{id: "C", blind: true, reviewers: 2},
	{id: "D", blind: true, audit: true, challenge: true, reviewers: 2},
}
var reviewerRoles = []string{"senior-developer", "qa-engineer"}

type assessment struct {
	strategy
	sandbox   bool
	sample    sample
	snap      snapshot.Snapshot
	plan      domain.Plan
	catalogs  planner.Catalogs
	cfg       config.Config
	profile   string
	model     providers.Provider
	recipes   recipes
	jobs      []domain.Job
	calls     int
	keys      map[[2]string]string
	planned   []string
	extracted []string
	chosen    [2][]domain.Scenario
	rejected  []string
	events    []Event
}

func (a *assessment) call(ctx context.Context, purpose, role, instructions, schema string, input, dst any, validate func() error) bool {
	j := domain.Job{ID: fmt.Sprintf("%s-%d", purpose, len(a.jobs)+1), Role: role, Purpose: purpose, Required: true, Status: "skipped"}
	defer func() { a.jobs = append(a.jobs, j) }()
	raw, err := json.Marshal(input)
	if err != nil || !a.plan.Evaluation || a.reviewers == 0 || a.model == nil {
		j.Error = "unsupported"
		return false
	}
	inv := providers.Invocation{Job: j.ID, Role: role, Profile: a.profile, Purpose: purpose, Instructions: instructions, Data: raw}
	packet, err := json.Marshal(inv)
	if err != nil || len(packet) > a.cfg.Limits.InputBytes || schemas.Validate("invocation", packet) != nil || policy.SensitiveJSON(packet) || bytes.Contains(packet, []byte("TASKCHECK-SEALED-ANSWER")) || bytes.Contains(packet, []byte("topic-")) {
		j.Error = "policy_denied"
		return false
	}
	if a.calls >= a.cfg.Limits.MaxCalls {
		j.Error = "budget"
		return false
	}
	if ctx.Err() != nil {
		j.Error = "timeout"
		return false
	}
	timeout, _ := time.ParseDuration(a.cfg.Limits.JobTimeout)
	child, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	j.Status, j.Usage = "failed", 1
	a.calls++
	reply, err := a.model.Run(child, inv)
	if !policy.Sensitive(reply.Model) {
		j.Model = reply.Model
	}
	j.EstimatedCost, j.Tokens = reply.EstimatedCost, reply.Tokens
	if err != nil || child.Err() != nil {
		j.Error = "unavailable"
		return false
	}
	if len(reply.Result) > a.cfg.Limits.OutputBytes || schemas.Decode(reply.Result, dst) != nil || schemas.Validate(schema, reply.Result) != nil || policy.SensitiveJSON(reply.Result) || validate != nil && validate() != nil {
		j.Error = "invalid_output"
		return false
	}
	j.Status = "succeeded"
	return true
}
func (a *assessment) packet() app.ReviewPacket {
	p := app.ReviewPacket{Snapshot: a.snap.ID, Files: map[string]string{}, Criteria: a.plan.Criteria, Obligations: a.plan.Obligations}
	for _, change := range a.snap.Changes {
		if !policy.Excluded(change.Path, a.cfg.Privacy.Exclude) {
			p.Changes = append(p.Changes, change)
		}
	}
	for _, f := range a.snap.Files {
		if policy.Excluded(f.Path, a.cfg.Privacy.Exclude) {
			continue
		}
		p.Files[f.Path] = string(f.Data)
	}
	return p
}
func (a *assessment) extract(ctx context.Context) {
	packet := criteria.Blind(a.plan.Sources)
	for round := 0; round < 2; round++ {
		var input any = packet
		role := "requirements-extractor"
		if !a.blind {
			role = reviewerRoles[0]
			input = struct {
				criteria.Packet
				Code app.ReviewPacket `json:"code"`
			}{packet, a.packet()}
		}
		var draft criteria.Extraction
		if !a.call(ctx, "extract", role, prompts.Service["requirements-extractor"], "criteria", input, &draft, func() error { return packet.CheckDraft(draft.Criteria) }) {
			return
		}
		a.plan.Criteria = draft.Criteria
		if !a.audit {
			return
		}
		auditPacket := criteria.Blind(a.plan.Sources)
		auditPacket.Draft = draft.Criteria
		var audit criteria.Audit
		var missing []string
		if !a.call(ctx, "audit", "requirements-auditor", prompts.Service["requirements-auditor"], "requirements_audit", auditPacket, &audit, func() error {
			var err error
			missing, err = auditPacket.CheckAudit(audit)
			return err
		}) {
			return
		}
		a.plan.Audit = audit.Fragments
		if len(missing) == 0 {
			a.events = append(a.events, Event{Stage: "audit", Decision: "mapped"})
			return
		}
		a.events = append(a.events, Event{Stage: "audit", Decision: "incomplete"})
		packet.Correction = audit.Fragments
	}
	a.plan.Gaps = append(a.plan.Gaps, domain.Missing("requirements", "audit", "incomplete_audit", "Сверка требований не завершена", "Уточнить условия"))
}

func (a *assessment) prepare(ctx context.Context, control []string) error {
	if !a.plan.Evaluation {
		return errors.New("experimental stages require evaluation=true")
	}
	if a.reviewers == 0 {
		d, err := a.recipes.draft(a.sample.Task, control)
		if err != nil {
			return err
		}
		a.plan.Criteria = d.Criteria
	} else {
		a.extract(ctx)
	}
	p := &a.plan
	p.Obligations = obligations.Build(p.Criteria, a.sample.Project, nil)
	for _, o := range p.Obligations {
		if d, ok := a.recipes[o.Action]; ok && o.Effect == d.Then {
			a.extracted = append(a.extracted, d.name)
		}
	}
	if a.reviewers == 0 {
		p.Scenarios = a.recipes.scripts(p.Obligations, nil)
	}
	for i, role := range reviewerRoles[:a.reviewers] {
		packet := struct {
			app.ReviewPacket
			Catalog []planner.Catalog `json:"catalog"`
			Task    string            `json:"task"`
		}{a.packet(), a.catalogs.Offer(a.cfg.Checks.Allowed), a.sample.Task}
		var resp routing.Response
		if !a.call(ctx, "plan", role, prompts.Service["planner"]+" Составь только сценарии с полным script, assignments оставь пустым.", "planner_response", packet, &resp, func() error {
			if len(resp.Assignments) != 0 {
				return providers.ErrInvalid
			}
			seen := map[string]bool{}
			for _, s := range resp.Scenarios {
				if seen[s.ID] {
					return providers.ErrInvalid
				}
				seen[s.ID] = true
				for _, old := range p.Scenarios {
					if s.ID == old.ID && domain.Digest(s) != domain.Digest(old) {
						return providers.ErrInvalid
					}
				}
				if _, err := a.catalogs.Compile(*p, s, nil, a.cfg.Checks.Allowed); err != nil {
					return err
				}
			}
			return nil
		}) {
			continue
		}
		a.chosen[i] = resp.Scenarios
		for _, s := range resp.Scenarios {
			// Independent reviewers may request the same measurement. Execute it once.
			if !slices.ContainsFunc(p.Scenarios, func(old domain.Scenario) bool { return domain.Digest(old) == domain.Digest(s) }) {
				p.Scenarios = append(p.Scenarios, s)
			}
		}
	}
	a.catalogs.Bind(p, nil, a.cfg.Checks.Allowed)
	return nil
}

type dispute struct {
	ID        string               `json:"finding_id"`
	Claim     domain.Candidate     `json:"claim"`
	Lines     map[string]string    `json:"evidence"`
	Objection *domain.Adjudication `json:"objection,omitempty"`
}

func (a *assessment) adjudicate(ctx context.Context, f *domain.Finding, files map[string]string) {
	d := dispute{ID: f.ID, Claim: f.Candidate, Lines: map[string]string{}}
	lines := strings.Split(files[f.Location.Path], "\n")
	for n := max(1, f.Location.Line-12); n <= min(len(lines), f.Location.Line+12); n++ {
		if strings.TrimSpace(lines[n-1]) != "" {
			d.Lines[fmt.Sprintf("L%d", n)] = lines[n-1]
		}
	}
	for _, role := range []string{"skeptic", "arbiter"} {
		var v domain.Adjudication
		job := fmt.Sprintf("%s-%d", role, len(a.jobs)+1)
		if !a.call(ctx, role, role, prompts.Service[role], "adjudication", d, &v, func() error {
			if v.Job != job || v.Finding != d.ID || strings.TrimSpace(v.Reason) == "" || v.Decision == "refuted" && (len(v.Counter) == 0 || v.Question != "") {
				return providers.ErrInvalid
			}
			for _, id := range slices.Concat(v.Counter, v.Support) {
				if d.Lines[id] == "" || slices.Contains(v.Support, id) && slices.Contains(v.Counter, id) {
					return providers.ErrInvalid
				}
			}
			return nil
		}) {
			return
		}
		f.Adjudications = append(f.Adjudications, v)
		a.events = append(a.events, Event{Stage: role, Decision: v.Decision, Finding: f.ID})
		if v.Decision == "refuted" {
			f.Status = "refuted"
			if len(f.Reproduce) == 2 {
				if key := a.keys[[2]string{f.Reproduce[0], f.Reproduce[1]}]; key != "" && slices.ContainsFunc(a.plan.Scenarios, func(s domain.Scenario) bool {
					return s.ID == f.Reproduce[0] && slices.ContainsFunc(f.Criteria, func(id string) bool { return slices.Contains(s.Criteria, id) })
				}) {
					a.rejected = append(a.rejected, key)
				}
			}
			return
		}
		d.Objection = &v
	}
}

func (a *assessment) review(ctx context.Context, r domain.Report) domain.Report {
	var claims []domain.Finding
	for i, role := range reviewerRoles[:a.reviewers] {
		packet := a.packet()
		// Binding the union would disclose the other reviewer's requests.
		packet.Obligations = obligations.Build(a.plan.Criteria, a.sample.Project, nil)
		packet.Scenarios = a.chosen[i]
		for _, v := range r.Observations {
			if v.Sample == "candidate" && slices.ContainsFunc(packet.Scenarios, func(s domain.Scenario) bool { return s.ID == v.Scenario }) {
				if v.Environment != nil {
					env := *v.Environment
					env.Browser.Binary = ""
					v.Environment = &env
				}
				packet.Observations = append(packet.Observations, v)
			}
		}
		var result app.ReviewResult
		if a.call(ctx, "review", role, prompts.Review[role], "review_result", packet, &result, func() error { return result.Check(packet) }) {
			for _, c := range result.Candidates {
				claims = append(claims, findings.New(c, role))
			}
		}
	}
	claims = findings.Merge(claims)
	for i := range claims {
		if a.challenge && claims[i].Status == "unresolved" {
			a.adjudicate(ctx, &claims[i], a.packet().Files)
		}
	}
	// Keep all kernel observations even when a hypothesis about the cause
	// is rejected. The mask only determines which required jobs exist.
	p := a.plan
	p.Gaps = r.Gaps
	out := verdict.Evaluate(verdict.Input{Plan: p, Jobs: a.jobs, Observations: r.Observations, Evidence: r.Evidence, Findings: claims, BlockSeverities: a.cfg.Verdict.Block, Freshness: "current"})
	out.Execution = r.Execution
	return out
}

func newAssessment(s sample, snap snapshot.Snapshot, strategy strategy, catalogs planner.Catalogs, cfg config.Config, r recipes, id string) *assessment {
	p := domain.Plan{Version: 1, ID: id, Revision: 1, ReviewType: "acceptance", Evaluation: true, Simulation: true, Registries: catalogs.Digests(), Snapshot: snap.ID, Limits: cfg.Limits,
		Sources: []source.Document{{ID: "T1", Purpose: "target", Authority: "owner_input", Text: s.Task, Digest: source.Hash(s.Task)}}}
	return &assessment{strategy: strategy, sample: s, snap: snap, plan: p, catalogs: catalogs, cfg: cfg, profile: "replay", recipes: r, keys: map[[2]string]string{}}
}
