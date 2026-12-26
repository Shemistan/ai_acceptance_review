package app

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/criteria"
	"github.com/Shemistan/taskcheck/internal/discovery"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/imgcmp"
	"github.com/Shemistan/taskcheck/internal/planner"
	"github.com/Shemistan/taskcheck/internal/policy"
	"github.com/Shemistan/taskcheck/internal/providers"
	"github.com/Shemistan/taskcheck/internal/routing"
	"github.com/Shemistan/taskcheck/internal/snapshot"
	"github.com/Shemistan/taskcheck/internal/source"
	"github.com/Shemistan/taskcheck/internal/store"
	"github.com/Shemistan/taskcheck/prompts"
	"github.com/Shemistan/taskcheck/roles"
	"github.com/Shemistan/taskcheck/schemas/v1"
)

type Ledger interface {
	Job(context.Context, string, string, domain.Job) error
	SaveCheckpoint(context.Context, string, string, any) error
	Checkpoint(context.Context, string, string) ([]byte, error)
	Jobs(context.Context, string) ([]domain.Job, error)
	Usage(context.Context, string) (domain.Usage, error)
	SetState(context.Context, string, string, []byte) error
}

type Engine struct {
	PreviousJobs map[string]domain.Job
	Catalogs     planner.Catalogs
	Checks       *Execution
	Previous     *Saved

	Ledger              Ledger
	Provider            providers.Provider
	Now                 func() time.Time
	Run, PlanID, Budget string
	Config              config.Config
	Freshness           func() string
}
type Binding struct {
	AutoChecks                                    bool   `json:",omitempty"`
	HostInputRun                                  string `json:",omitempty"`
	DesignRoot                                    string
	References                                    map[string]imgcmp.Reference
	JiraKey, JiraDigest, BundleFile, CriteriaFile string
	PR                                            int
	RemoteDigest                                  string
	Extra                                         map[string]string
	CI                                            []string
	RoleDigest                                    string
	Git                                           snapshot.Options
	ConfigPath, SettingsHash, DemoPath, DemoHash  string
	Refs                                          []string
	SourceHashes                                  []string
	Approvals                                     []string
	Required, Only                                []string
}
type Saved struct {
	Edits        []planner.Patch `json:",omitempty"`
	Plan         domain.Plan
	Binding      Binding
	Config       config.Config
	Rules        []policy.Rule
	PlanningJobs []domain.Job
}
type call struct {
	job                  domain.Job
	payload              any
	instructions, schema string
	dst                  any
	validate             func() error
}

func (e Engine) newJob(id, purpose, role, profile string, deps, criteria []string) domain.Job {
	return domain.Job{ID: id, Purpose: purpose, Role: role, Requested: profile, Profile: profile, Model: e.Config.Profiles[profile].Model, Criteria: criteria, Subjects: []string{"main"}, Depends: deps, Required: true, Status: "queued", Attempts: 1}
}

// dispatch distinguishes an unusable completion (a product gap) from a
// persistence failure (the coordinator cannot safely continue).
func (e Engine) dispatch(ctx context.Context, c *call) (string, error) {
	j := &c.job
	raw, err := json.Marshal(c.payload)
	if err != nil {
		return "", err
	}
	req := providers.Invocation{Job: j.ID, Purpose: j.Purpose, Role: j.Role, Profile: j.Profile, Instructions: c.instructions, Data: raw}
	packet, err := json.Marshal(req)
	if err != nil {
		return "", err
	}
	if err = schemas.Validate("invocation", packet); err != nil {
		return "", err
	}
	if policy.SensitiveJSON(packet) {
		return "policy_denied", nil
	}
	if len(packet) > e.Config.Limits.InputBytes {
		return "input_limit", nil
	}
	if j.Status == "succeeded" {
		data, err := e.Ledger.Checkpoint(ctx, e.Run, j.ID)
		if err != nil {
			return "", err
		}
		if schemas.Validate(c.schema, data) != nil || schemas.Decode(data, c.dst) != nil || c.validate != nil && c.validate() != nil {
			return "", store.ErrConflict
		}
		return "", nil
	}
	if j.Status != "queued" {
		return j.Error, nil
	}
	if !e.Config.Profiles[j.Profile].Allows(j.Purpose, len(packet)) {
		return "incompatible", nil
	}
	caps, ok := routing.Probe(ctx, e.Config, e.Provider, j.Profile)
	if !ok {
		return "incompatible", nil
	}
	if ctx.Err() != nil {
		return "cancelled", nil
	}
	j.ModelIsolation = caps.ModelIsolation
	j.Status = "running"
	j.Usage = 1
	if err = e.Ledger.Job(context.WithoutCancel(ctx), e.Run, e.Budget, *j); err != nil {
		j.Usage = 0
		if errors.Is(err, store.ErrBudget) {
			return "budget", nil
		}
		return "", err
	}
	completion, err := e.Provider.Run(ctx, req)
	if errors.Is(ctx.Err(), context.Canceled) {
		return "cancelled", nil
	}
	if ctx.Err() != nil {
		return "timeout", nil
	}
	if errors.Is(err, providers.ErrInvalid) || errors.Is(err, providers.ErrIncompatible) || errors.Is(err, providers.ErrAuth) {
		return err.Error(), nil
	}
	if err != nil {
		return "unavailable", nil
	}
	j.Tokens, j.EstimatedCost = completion.Tokens, completion.EstimatedCost
	if completion.Model != "" && !policy.Sensitive(completion.Model) {
		j.Model = completion.Model
	}
	if len(completion.Result) > e.Config.Limits.OutputBytes || policy.SensitiveJSON(completion.Result) || schemas.Decode(completion.Result, c.dst) != nil || schemas.Validate(c.schema, completion.Result) != nil {
		return "invalid_output: " + c.schema, nil
	}
	if c.validate != nil {
		if err = c.validate(); err != nil {
			return "invalid_output: " + err.Error(), nil
		}
	}
	return "", e.Ledger.SaveCheckpoint(context.WithoutCancel(ctx), e.Run, j.ID, c.dst)
}
func (e Engine) queue(ctx context.Context, j *domain.Job) error {
	if old, ok := e.PreviousJobs[j.ID]; ok {
		if j.Profile != old.Profile || j.Role != old.Role || j.Purpose != old.Purpose {
			return store.ErrConflict
		}
		switch old.Status {
		case "succeeded", "failed", "timed_out", "skipped", "queued":
			*j = old
			return nil
		default:
			j.Attempts = old.Attempts + 1
		}
	}
	return e.Ledger.Job(ctx, e.Run, e.Budget, *j)
}
func (e Engine) service(ctx context.Context, c *call) (string, error) {
	dbctx := context.WithoutCancel(ctx)
	if err := e.queue(dbctx, &c.job); err != nil {
		return "", err
	}
	timeout, _ := time.ParseDuration(e.Config.Limits.JobTimeout)
	child, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	reason, err := e.dispatch(child, c)
	if err != nil {
		return "", err
	}
	c.job.Status = "succeeded"
	if reason != "" {
		c.job.Status = "failed"
		if c.job.Usage == 0 {
			c.job.Status = "skipped"
		}
		if errors.Is(child.Err(), context.Canceled) {
			c.job.Status = "cancelled"
		}
		if errors.Is(child.Err(), context.DeadlineExceeded) {
			c.job.Status = "timed_out"
		}
		c.job.Error = reason
	}
	if err = e.Ledger.Job(dbctx, e.Run, e.Budget, c.job); err != nil {
		return "", err
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return "", ctx.Err()
	}
	return reason, nil
}

func (e Engine) extract(ctx context.Context, p *domain.Plan, docs []source.Document) error {
	packet := criteria.Blind(docs)
	o := e.Config.Orchestration
	extractor, auditor := o.Extractor, o.Auditor
	if extractor == "" {
		extractor = o.Orchestrator
	}
	if auditor == "" {
		auditor = o.Orchestrator
	}
	var prev []string
	var issues []string
	for round := 1; round <= 2; round++ {
		var draft criteria.Extraction
		ec := call{job: e.newJob(fmt.Sprintf("extract-%d", round), "extract", "requirements-extractor", extractor, prev, nil), payload: packet, instructions: prompts.Service["requirements-extractor"], schema: "criteria", dst: &draft, validate: func() error { return packet.CheckDraft(draft.Criteria) }}
		reason, err := e.service(ctx, &ec)
		if err != nil {
			return err
		}
		if reason != "" {
			issues = append(issues, reason)
			if !strings.HasPrefix(reason, "invalid_output") {
				break
			}
			prev = []string{ec.job.ID}
			continue
		}
		p.Criteria = draft.Criteria
		p.Audit = nil
		auditPacket := criteria.Blind(docs)
		auditPacket.Draft = draft.Criteria
		var audit criteria.Audit
		var questions []string
		ac := call{job: e.newJob(fmt.Sprintf("audit-%d", round), "audit", "requirements-auditor", auditor, []string{ec.job.ID}, nil), payload: auditPacket, instructions: prompts.Service["requirements-auditor"], schema: "requirements_audit", dst: &audit, validate: func() error {
			var err error
			questions, err = auditPacket.CheckAudit(audit)
			return err
		}}
		reason, err = e.service(ctx, &ac)
		if err != nil {
			return err
		}
		if reason != "" {
			issues = append(issues, reason)
			break
		}
		p.Audit = audit.Fragments
		for _, f := range p.Audit {
			if f.Decision == "ambiguous" {
				for i := range p.Criteria {
					if p.Criteria[i].ID == f.Criterion {
						p.Criteria[i].Question = f.Reason
					}
				}
			}
		}
		issues = questions
		if len(issues) == 0 {
			break
		}
		packet.Correction = audit.Fragments
		prev = []string{ac.job.ID}
	}
	if len(issues) > 0 {
		p.Questions = append(p.Questions, issues...)
		for _, t := range packet.Targets {
			p.Questions = append(p.Questions, t.ID+" — уточните условия: "+t.Text)
		}
		p.Gaps = append(p.Gaps, domain.Missing("requirements", "audit", "incomplete_audit", "Сверка требований не завершена", "Уточнить спорные фрагменты"))
	}
	for _, c := range p.Criteria {
		if c.Question != "" {
			p.Questions = append(p.Questions, c.ID+" — "+c.Question)
		}
	}
	return nil
}
func (e Engine) Build(ctx context.Context, req Request, b Binding) (Saved, error) {
	_, simulation := e.Provider.(*providers.Fake)
	simulation = simulation || b.DemoPath != ""
	clean := modelSnapshot(*req.Snapshot, e.Config.Privacy.Exclude)
	req.Snapshot = &clean
	p := domain.Plan{ID: e.PlanID, Version: 1, Revision: 1, Budget: e.Budget, Mode: req.Config.Orchestration.Mode, Templates: templates(req.Catalog), Simulation: simulation, ReviewType: "acceptance", Snapshot: req.Snapshot.ID, Subjects: []snapshot.Snapshot{*req.Snapshot}, Sources: req.Sources, Limits: req.Config.Limits}
	p.Gaps = append(p.Gaps, req.Gaps...)
	if req.Bundle != nil {
		p.Subjects = nil
		for _, sub := range req.Bundle.Subjects {
			var snap snapshot.Snapshot
			if sub.Snapshot != nil {
				snap = modelSnapshot(*sub.Snapshot, e.Config.Privacy.Exclude)
			} else {
				gap := domain.Missing("subject", sub.ID, "unavailable", sub.Reason, "Проверить доступность компонента")
				gap.Required = sub.Required
				p.Gaps = append(p.Gaps, gap)
			}
			snap.Subject, snap.SubjectDigest, snap.Reason, snap.Required = sub.ID, sub.Digest, sub.Reason, sub.Required
			p.Subjects = append(p.Subjects, snap)
		}
	}
	if req.DiffOnly {
		p.ReviewType = "code_review"
	}
	for i, d := range req.Sources {
		if d.Purpose != "target" {
			if d.Digest == "" {
				g := domain.Missing("source", d.ID, "context_unavailable", "Справочный документ отсутствует", "Уточнить путь, если нужен контекст")
				g.Required = false
				p.Gaps = append(p.Gaps, g)
			}
			continue
		}
		if d.Authority == "candidate_unapproved" || d.Authority == "unknown" {
			p.Gaps = append(p.Gaps, domain.Missing("source", d.ID, "requirements_untrusted", "Нет подтверждённой версии требований", "Утвердить текст и хеш в доверенном терминале"))
		}
		if i < len(b.SourceHashes) && d.Digest != b.SourceHashes[i] {
			g := domain.Missing("source", d.ID, "approved_revision_used", "Версия кандидата "+b.SourceHashes[i]+" отличается от утверждённой "+d.Digest, "Сверить изменения с владельцем")
			g.Required = false
			p.Gaps = append(p.Gaps, g)
		}
	}
	index := make(chan discovery.Result, 1)
	go func() { index <- discovery.Index(*req.Snapshot) }()
	if req.Approved != nil {
		p.Criteria, p.Audit = req.Approved.Criteria, req.Approved.Fragments
	} else if !req.DiffOnly {
		if err := e.extract(ctx, &p, req.Sources); err != nil {
			return Saved{}, err
		}
	}
	if err := bindSubjects(&p, req.Bundle); err != nil {
		return Saved{}, err
	}
	p.Discovery = <-index
	p.Registries = e.Catalogs.Digests()
	facts := routing.Profile(&p)
	for id := range e.Catalogs {
		facts.Services = append(facts.Services, id)
	}
	rules := planner.Rules(&p, facts, req.Policy)
	planner.Prepare(&p, req.Roles, rules, req.Config.Checks)
	pool := routing.Pool(ctx, e.Config, e.Provider)
	routing.Offer(&p, pool, req.Only, e.Config.Profiles)
	packet := planner.Packet{
		Work: p.Work, Areas: p.Areas, Facts: p.ProfileFacts, RequiredChecks: p.Checks,
		Criteria: p.Criteria, Obligations: p.Obligations, Questions: p.Review,
		Paths: facts.Paths, Dependencies: p.Discovery.Dependencies, Limits: p.Limits,
	}
	for _, id := range pool {
		if slices.ContainsFunc(p.Review, func(q domain.Question) bool {
			return slices.ContainsFunc(q.Options, func(o domain.RoleOption) bool { return slices.Contains(o.Profiles, id) })
		}) {
			packet.Profiles = append(packet.Profiles, id)
		}
	}
	if e.Config.Checks.Mode != "off" {
		packet.Checks = e.Config.Checks.Allowed
		packet.Catalog = e.Catalogs.Offer(packet.Checks)
	}
	var resp routing.Response
	var deps []string
	if !req.DiffOnly {
		stages, err := e.Ledger.Jobs(context.WithoutCancel(ctx), e.Run)
		if err != nil {
			return Saved{}, err
		}
		for _, j := range stages {
			if j.Purpose == "audit" {
				deps = []string{j.ID}
			}
		}
	}
	// Preserve room for policy and owner assignments when retrying planning.
	reserved := 0
	for _, q := range p.Review {
		if q.RequiredRole != "" && len(q.Options) > 0 {
			reserved++
		}
	}
	var partial routing.Response
	selected := p
	originalGaps := len(p.Gaps)
	for n := 1; n <= 2; n++ {
		resp = routing.Response{}
		c := call{job: e.newJob(fmt.Sprintf("plan-%d", n), "plan", "planner", req.Config.Orchestration.Orchestrator, deps, nil), payload: packet, instructions: prompts.Service["planner"], schema: "planner_response", dst: &resp, validate: func() error {
			trial := p
			trial.Review = slices.Clone(p.Review)
			trial.Gaps = slices.Clone(p.Gaps)
			if err := specialize(&trial, req.Catalog, &resp); err != nil {
				return err
			}
			routing.Offer(&trial, pool, req.Only, e.Config.Profiles)
			err := routing.Validate(trial, resp, pool, packet.Checks)
			if err == nil || errors.Is(err, routing.ErrIncomplete) {
				partial = resp
				selected = trial
			}
			if err == nil && len(packet.Catalog) > 0 {
				for _, s := range resp.Scenarios {
					if _, problem := e.Catalogs.Compile(p, s, rules, packet.Checks); problem != nil {
						return problem
					}
				}
			}
			return err
		}}
		reason, err := e.service(ctx, &c)
		if err != nil {
			return Saved{}, err
		}
		if reason == "" {
			break
		}
		if n == 1 && strings.HasPrefix(reason, "invalid_output") {
			usage, err := e.Ledger.Usage(context.WithoutCancel(ctx), e.Budget)
			if err != nil {
				return Saved{}, err
			}
			if usage.Remaining > reserved {
				packet.Error = reason
				deps = []string{c.job.ID}
				continue
			}
		}
		resp = partial
		p.Gaps = append(p.Gaps, domain.Missing("plan", "planner", "local_fallback", "Локальный план · "+reason, "Сверить назначения и охват"))
		break
	}
	p.Templates, p.Review = selected.Templates, selected.Review
	if len(resp.Specializations) > 0 {
		p.Gaps = append(p.Gaps, selected.Gaps[originalGaps:]...)
	}
	p.Scenarios = resp.Scenarios
	e.retain(&p, b, rules)
	slices.SortFunc(p.Scenarios, func(a, b domain.Scenario) int { return cmp.Compare(a.ID, b.ID) })
	for _, s := range p.Scenarios {
		p.Checks = append(p.Checks, s.Check)
	}
	p.Checks = domain.Sorted(p.Checks)
	e.Catalogs.Bind(&p, rules, packet.Checks)
	for _, id := range slices.Sorted(maps.Keys(b.References)) {
		if !slices.ContainsFunc(p.Obligations, func(o domain.Obligation) bool { return slices.Contains(o.Assertions, id) }) {
			p.Gaps = append(p.Gaps, domain.Missing("design", id, "missing_operation", "Нет утверждения для эталона "+id, "Связать эталон с визуальной проверкой"))
		}
	}
	var err error
	dbctx := context.WithoutCancel(ctx)
	if p.Estimate, err = e.Ledger.Usage(dbctx, e.Budget); err != nil {
		return Saved{}, err
	}
	routing.Offer(&p, pool, req.Only, e.Config.Profiles)
	if err := (routing.Resources{Profiles: e.Config.Profiles}).Route(&p, resp, pool, req.Only, e.Config.Orchestration); err != nil {
		return Saved{}, err
	}
	p.Digest = domain.Digest([]any{"inputs-v1", b, p.Registries, p.Snapshot, p.Sources, e.Config, req.Policy, p.Criteria, p.Audit, p.Obligations, p.Assignments, p.Scenarios, p.Review, p.ProfileFacts, p.Templates, roles.Builtin, prompts.Service, prompts.Review})
	jobs, err := e.Ledger.Jobs(dbctx, e.Run)
	// An invalid format consumes a call. A validated replacement satisfies
	// the original purpose and leaves the failed attempt in the audit trail.
	for i, j := range jobs {
		if j.Status == "unknown" && slices.ContainsFunc(jobs, func(next domain.Job) bool {
			return next.ID == j.ID && next.Attempts > j.Attempts && next.Status == "succeeded"
		}) {
			jobs[i].Required = false
		}
		if j.Status != "failed" || !strings.HasPrefix(j.Error, "invalid_output") {
			continue
		}
		for _, replacement := range jobs {
			if replacement.Purpose == j.Purpose && replacement.Status == "succeeded" {
				jobs[i].Required = false
			}
		}
	}
	var edits []planner.Patch
	if e.Previous != nil && p.Edit != nil {
		edits = e.Previous.Edits
	}
	return Saved{Edits: edits, Plan: p, Binding: b, Config: e.Config, Rules: rules, PlanningJobs: jobs}, err
}
