package app

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/criteria"
	"github.com/Shemistan/taskcheck/internal/discovery"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/obligations"
	"github.com/Shemistan/taskcheck/internal/policy"
	"github.com/Shemistan/taskcheck/internal/roles"
	"github.com/Shemistan/taskcheck/internal/routing"
	"github.com/Shemistan/taskcheck/internal/snapshot"
	"github.com/Shemistan/taskcheck/internal/source"
)

type GitSummary struct {
	Scope     string            `json:"scope"`
	Base      string            `json:"base_sha"`
	MergeBase string            `json:"merge_base_sha"`
	Head      string            `json:"head_sha"`
	Changes   []snapshot.Change `json:"changes"`
	Outside   []string          `json:"outside"`
}
type Usage struct {
	Min     int      `json:"min_calls"`
	Max     int      `json:"max_calls"`
	Deficit int      `json:"deficit"`
	USD     *float64 `json:"cost_usd"`
}
type Preview struct {
	Facts      policy.Conditions `json:"-"`
	Version    int               `json:"schema_version"`
	DryRun     bool              `json:"dry_run"`
	Mode       string            `json:"mode"`
	ReviewType string            `json:"review_type"`
	SnapshotID *string           `json:"snapshot_id"`
	Git        *GitSummary       `json:"git"`
	Sources    []source.Document `json:"sources"`
	Roles      []string          `json:"roles"`
	Gaps       []string          `json:"gaps"`
	Limits     struct {
		Calls    int    `json:"max_calls"`
		Parallel int    `json:"parallel"`
		Timeout  string `json:"run_timeout"`
	} `json:"limits"`
	Usage       Usage `json:"estimated_usage"`
	ActualCalls int   `json:"actual_calls"`
}

type Request struct {
	Bundle         *snapshot.Bundle
	Approved       *criteria.Approved
	Gaps           []domain.Gap
	Catalog        *roles.Catalog
	RoleDigest     string
	Snapshot       *snapshot.Snapshot
	Config         config.Config
	Policy         policy.Project
	Sources        []source.Document
	Roles, Only    []string
	DiffOnly, Jira bool
}

func unique(v []string) []string { slices.Sort(v); return slices.Compact(v) }

func Plan(req Request) Preview {
	var index discovery.Result
	if req.Snapshot != nil {
		index = discovery.Index(*req.Snapshot)
	}
	return preview(req, index)
}

func preview(req Request, index discovery.Result) Preview {
	p := Preview{Version: 1, DryRun: true, Mode: cmp.Or(req.Config.Orchestration.Mode, "auto"), ReviewType: "acceptance", Sources: req.Sources, Roles: []string{}, Gaps: []string{}}
	if req.DiffOnly {
		p.ReviewType = "code_review"
	}
	limits := req.Config.Limits
	p.Limits.Calls = limits.MaxCalls
	p.Limits.Parallel = limits.Parallel
	p.Limits.Timeout = limits.RunTimeout
	for _, gap := range req.Gaps {
		p.Gaps = append(p.Gaps, gap.Reason)
	}
	if req.Jira {
		p.Gaps = append(p.Gaps, "jira: удалённая задача не загружена")
	}
	local := domain.Plan{Templates: templates(req.Catalog), ReviewType: p.ReviewType, Sources: req.Sources, Discovery: index}
	if req.Approved != nil {
		local.Criteria = req.Approved.Criteria
		local.Obligations = obligations.Build(local.Criteria, "", nil)
	}
	if s := req.Snapshot; s != nil {
		local.Snapshot, local.Subjects = s.ID, []snapshot.Snapshot{*s}
		p.SnapshotID = &s.ID
		if s.Scope != "bundle" {
			p.Git = &GitSummary{s.Scope, s.BaseSHA, s.MergeBaseSHA, s.HeadSHA, s.Changes, s.Outside}
		}
		p.Gaps = append(p.Gaps, index.Gaps...)
		for _, file := range s.Files {
			if file.Path == ".taskcheck/config.yaml" {
				p.Gaps = append(p.Gaps, ".taskcheck/config.yaml: настройки из снимка не применялись")
			}
		}
	} else {
		p.Gaps = append(p.Gaps, "pr: удалённые ревизии не загружены")
	}
	facts := routing.Profile(&local)
	var matched []policy.Rule
	for _, rule := range req.Policy.Rules {
		if rule.When.Matches(facts) {
			matched = append(matched, rule)
			for _, check := range rule.Checks {
				if req.Config.Checks.Mode == "off" || !slices.Contains(req.Config.Checks.Allowed, check) {
					p.Gaps = append(p.Gaps, "policy_denied: "+check)
				}
			}
		} else if len(rule.When.Operations) > 0 || len(rule.When.Services) > 0 {
			p.Gaps = append(p.Gaps, "применимость политики не подтверждена: "+rule.ID)
		}
	}
	p.Facts = facts
	routing.Questions(&local, req.Roles, matched...)
	local.Estimate.Remaining = len(local.Review)
	routing.Auto(&local, routing.Response{}, []string{"preview"}, req.Only)
	p.Roles = local.Roles
	planned := 0
	for _, role := range p.Roles {
		if len(req.Only) > 0 && !slices.Contains(req.Only, role) {
			p.Gaps = append(p.Gaps, "роль исключена: "+role)
		} else {
			planned++
		}
	}
	switch p.Mode {
	case "matrix":
		planned *= len(req.Config.Orchestration.Reviewers)
	case "manual":
		planned = 0
		for _, role := range p.Roles {
			ids := req.Config.Orchestration.Manual[role]
			if len(ids) == 0 {
				ids = req.Config.Orchestration.ManualDefault
			}
			if len(ids) == 0 {
				p.Gaps = append(p.Gaps, "manual: "+role)
			}
			planned += len(ids)
		}
	case "hybrid":
		for _, a := range local.Assignments {
			if a.Risk == "high" || a.Risk == "critical" {
				planned += max(2, req.Config.Orchestration.Hybrid.DistinctProfiles) - 1
			}
		}
	}
	minimum := 3 + planned
	if req.DiffOnly || req.Approved != nil {
		minimum = 1 + planned
	}
	p.Usage = Usage{Min: minimum, Max: max(minimum, limits.MaxCalls), Deficit: max(0, minimum-limits.MaxCalls)}
	if p.Usage.Deficit > 0 {
		p.Gaps = append(p.Gaps, "лимит вызовов ниже предварительного минимума")
	}
	if len(req.Config.Privacy.AllowedProfiles) == 0 {
		p.Gaps = append(p.Gaps, "нет разрешённых профилей")
	}
	p.Gaps = unique(p.Gaps)
	return p
}

func (p Preview) Markdown() string {
	var b strings.Builder
	fmt.Fprintln(&b, "# Предварительный план · dry-run")
	if p.ReviewType == "code_review" {
		fmt.Fprintln(&b, "Соответствие задаче не оценивалось.")
	}
	if p.Git != nil {
		fmt.Fprintf(&b, "\nОбласть %s, снимок %s. Изменений %d.\n", p.Git.Scope, *p.SnapshotID, len(p.Git.Changes))
		for _, name := range p.Git.Outside {
			fmt.Fprintf(&b, "- Вне области %q\n", name)
		}
	}
	fmt.Fprintf(&b, "\nПредварительные роли — %s.\n\nОценка на запуск — %d–%d вызовов, лимит %d. Цена неизвестна. Выполнено 0 вызовов.\n", strings.Join(p.Roles, ", "), p.Usage.Min, p.Usage.Max, p.Limits.Calls)
	for _, gap := range p.Gaps {
		fmt.Fprintf(&b, "- %q\n", gap)
	}
	return b.String()
}
