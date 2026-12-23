package app

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/discovery"
	"github.com/Shemistan/taskcheck/internal/policy"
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
	p := Preview{Version: 1, DryRun: true, Mode: "auto", ReviewType: "acceptance", Sources: req.Sources, Roles: []string{}, Gaps: []string{}}
	if req.DiffOnly {
		p.ReviewType = "code_review"
	}
	limits := req.Config.Limits
	p.Limits.Calls = limits.MaxCalls
	p.Limits.Parallel = limits.Parallel
	p.Limits.Timeout = limits.RunTimeout
	if req.Jira {
		p.Gaps = append(p.Gaps, "jira: удалённая задача не загружена")
	}
	var facts policy.Conditions
	var text strings.Builder
	for _, doc := range req.Sources {
		if doc.Purpose == "target" {
			text.WriteString(strings.ToLower(doc.Text))
			text.WriteByte('\n')
		}
	}
	task := text.String()
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(task, w) {
				return true
			}
		}
		return false
	}
	client := has("frontend", "интерфейс", "кнопк", "форму", "браузер", "верстк", "вёрстк", "экран", "button", "layout")
	server := has("api", "json", "csv", "backend", "сервер", "экспорт", "сохран", "database", "http")
	if s := req.Snapshot; s != nil {
		p.SnapshotID = &s.ID
		p.Git = &GitSummary{s.Scope, s.BaseSHA, s.MergeBaseSHA, s.HeadSHA, s.Changes, s.Outside}

		facts.Services = index.Apps
		p.Gaps = append(p.Gaps, index.Gaps...)
		for _, file := range s.Files {
			if file.Path == ".taskcheck/config.yaml" {
				p.Gaps = append(p.Gaps, ".taskcheck/config.yaml: настройки из снимка не применялись")
			}
		}
		for _, change := range s.Changes {
			facts.Paths = append(facts.Paths, change.Path)
			if change.OldPath != "" {
				facts.Paths = append(facts.Paths, change.OldPath)
			}
			switch path.Ext(change.Path) {
			case ".tsx", ".jsx", ".vue", ".css", ".html", ".svelte":
				client = true
			case ".sql":
				server = true
				facts.Areas = append(facts.Areas, "storage")
			}
		}
	} else {
		p.Gaps = append(p.Gaps, "pr: удалённые ревизии не загружены")
	}
	for _, label := range []struct {
		id    string
		words []string
	}{
		{"feature", []string{"добав", "реализ", "возможност", "add "}},
		{"bugfix", []string{"исправ", "ошиб", "fix "}},
		{"refactor", []string{"рефактор", "refactor"}},
		{"migration", []string{"миграц", "migration"}},
		{"performance", []string{"производительн", "задержк", "latency"}},
		{"configuration", []string{"конфигурац", "настройк", "configuration"}},
		{"documentation", []string{"документац", "readme"}},
	} {
		if has(label.words...) {
			facts.WorkTypes = append(facts.WorkTypes, label.id)
		}
	}
	if has("базу данных", "хранилищ", "database", "сохран") {
		facts.Areas = append(facts.Areas, "storage")
	}
	if has("событи", "очеред", "event") {
		facts.Areas = append(facts.Areas, "events")
	}
	if has("инфраструктур", "деплой", "deploy") {
		facts.Areas = append(facts.Areas, "infra")
	}
	if client {
		p.Roles = append(p.Roles, "frontend-developer")
		facts.Areas = append(facts.Areas, "ui")
	}
	if server {
		p.Roles = append(p.Roles, "backend-developer")
		facts.Areas = append(facts.Areas, "api")
	}
	if has("макет", "визуал", "размер", "эталон", "layout", "viewport", "обрез") {
		p.Roles = append(p.Roles, "ux-designer")
		facts.WorkTypes = append(facts.WorkTypes, "design")
	}
	if has("права", "право", "доступ", "парол", "авторизац", "security", "permission", "auth", "access") {
		p.Roles = append(p.Roles, "security-engineer")
		facts.Areas = append(facts.Areas, "authz")
	}
	if !client && !server {
		p.Roles = append(p.Roles, "senior-developer")
	}
	if has("если ", "кроме ", "только ", "без ", "except ", "only ") {
		p.Roles = append(p.Roles, "business-analyst")
	}
	if has("ошиб", "провер", "после ", "тест", "test", "при ", "долж", "should") {
		p.Roles = append(p.Roles, "qa-engineer")
	}
	p.Roles = append(p.Roles, req.Roles...)
	for _, rule := range req.Policy.Rules {
		if rule.When.Matches(facts) {
			p.Roles = append(p.Roles, rule.Roles...)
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
	p.Roles = unique(p.Roles)
	planned := 0
	for _, role := range p.Roles {
		if len(req.Only) > 0 && !slices.Contains(req.Only, role) {
			p.Gaps = append(p.Gaps, "роль исключена: "+role)
		} else {
			planned++
		}
	}
	minimum := 3 + planned
	if req.DiffOnly {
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
