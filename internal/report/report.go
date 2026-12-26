// Package report renders only saved facts. It never contacts a provider.
package report

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/findings"
)

type Summary struct {
	Simulation     bool   `json:"simulation"`
	Evaluation     bool   `json:"evaluation"`
	ModelIsolation string `json:"model_isolation,omitempty"`
	Authority      string `json:"authority,omitempty"`
	Channel        string `json:"channel,omitempty"`
	TaskSHA256     string `json:"task_sha256,omitempty"`
	Request        string `json:"request_id"`
	Run            string `json:"run_id,omitempty"`
	Plan           string `json:"plan_id,omitempty"`
	State          string `json:"state"`
	Type           string `json:"review_type"`
	Execution      string `json:"execution"`
	Verdict        string `json:"verdict"`
	Complete       bool   `json:"complete"`
	Stale          bool   `json:"stale"`
	Freshness      string `json:"freshness"`
	Findings       int    `json:"finding_count"`
	Gaps           int    `json:"gap_count"`
	Exit           int    `json:"exit_code"`
	Open           string `json:"open,omitempty"`
	// ProfilesUsed lists the profiles with at least one succeeded model job,
	// so the owner sees which clients actually worked.
	ProfilesUsed string `json:"profiles_used,omitempty"`
}

// Put the affirmative test marker before any other field, including a
// negative simulation marker on live evaluations.
func (v Summary) MarshalJSON() ([]byte, error) {
	type fields Summary
	if v.Evaluation && !v.Simulation {
		return json.Marshal(struct {
			Evaluation bool `json:"evaluation"`
			fields
		}{true, fields(v)})
	}
	return json.Marshal(fields(v))
}

func Host(r domain.Report) Summary {
	v := Summary{Request: r.Request, Run: r.RunID, Plan: r.ID, State: r.State, Type: r.ReviewType, Simulation: r.Simulation, Evaluation: r.Evaluation, Execution: r.Execution, Verdict: r.Verdict, Complete: r.Complete, Stale: r.Stale, Freshness: r.Freshness, Findings: len(r.Findings), Gaps: len(r.Gaps), Exit: r.Exit}
	v.ModelIsolation = cmp.Or(r.ModelIsolation, domain.ModelIsolation(r.Jobs))
	for _, d := range r.Sources {
		if d.Channel == "host_command" && d.Authority == "owner_input" {
			v.Authority, v.Channel, v.TaskSHA256 = d.Authority, d.Channel, d.Digest
			break
		}
	}
	if r.RunID != "" && r.State == "finished" && r.Verdict != "" {
		v.Open = "taskcheck report " + r.RunID
	}
	used := []string{}
	for _, j := range r.Jobs {
		if j.Status == "succeeded" && j.Profile != "" && !slices.Contains(used, j.Profile) {
			used = append(used, j.Profile)
		}
	}
	slices.Sort(used)
	v.ProfilesUsed = strings.Join(used, "+") // No comma: hosts split the flat summary on it.
	return v
}
func Normalize(r domain.Report) domain.Report {
	r.Jobs = slices.Clone(r.Jobs)
	slices.SortFunc(r.Jobs, func(a, b domain.Job) int { return cmp.Or(cmp.Compare(a.ID, b.ID), cmp.Compare(a.Attempts, b.Attempts)) })
	r.Findings = slices.Clone(r.Findings)
	slices.SortFunc(r.Findings, findings.Compare)
	r.Gaps = slices.Clone(r.Gaps)
	slices.SortFunc(r.Gaps, func(a, b domain.Gap) int { return cmp.Compare(a.ID, b.ID) })
	r.Limitations = domain.Sorted(r.Limitations)
	r.Next = domain.Sorted(r.Next)
	return r
}
func JSON(r domain.Report) ([]byte, error) { return json.Marshal(Normalize(r)) }

func safe(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "[", "&#91;", "]", "&#93;", "`", "&#96;", "\n", " ", "\r", " ", "\x1b", "").Replace(s)
}
func header(p domain.Plan) string {
	return fmt.Sprintf("simulation=%t · evaluation=%t", p.Simulation, p.Evaluation)
}
func Plan(p domain.Plan) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# План %s · %s\n\n", p.ID, header(p))
	fmt.Fprintf(&b, "Редакция %d. Потрачено %d из %d вызовов, осталось %d. На ревью запланировано %d.\n", p.Revision, p.Estimate.Calls, p.Estimate.Max, p.Estimate.Remaining, p.Estimate.Planned)
	if p.Edit != nil {
		fmt.Fprintf(&b, "Изменения от %s · %s · %s\n", safe(p.Edit.Author), p.Edit.Time.UTC(), safe(p.Edit.Reason))
		for _, change := range p.Edit.Changes {
			fmt.Fprintf(&b, "- %s\n", safe(change))
		}
	}
	details(&b, p)
	return b.String()
}
func details(b *strings.Builder, p domain.Plan) {
	if p.ReviewType == "code_review" {
		fmt.Fprintln(b, "Соответствие задаче не оценивалось.")
	}
	fmt.Fprintf(b, "\n## Снимок %s\n", p.Snapshot)
	for _, s := range p.Subjects {
		fmt.Fprintf(b, "%s · %s · база %s · общая база %s · head %s %s %s\n", cmp.Or(s.Subject, "main"), s.Scope, s.BaseSHA, s.MergeBaseSHA, s.HeadSHA, s.Status, safe(s.Reason))
		for _, name := range s.Outside {
			fmt.Fprintf(b, "- Вне области %s\n", safe(name))
		}
	}
	for _, unit := range p.Discovery.Units {
		fmt.Fprintf(b, "- %s · %s · %s\n", unit.Service, unit.Stack, safe(unit.Root))
	}
	fmt.Fprintln(b, "\n## Требования и обязательства")
	for _, s := range p.Sources {
		fmt.Fprintf(b, "- %s · %s · %s · %s\n", s.ID, s.Purpose, s.Authority, s.Digest)
	}
	for _, c := range p.Criteria {
		fmt.Fprintf(b, "- **%s** %s · %s, строки %d–%d · «%s» → %s\n", c.ID, c.Status, c.Source.ID, c.Source.StartLine, c.Source.EndLine, safe(c.Source.Text), safe(c.Then))
		if c.Question != "" {
			fmt.Fprintf(b, "  - %s\n", safe(c.Question))
		}
	}
	for _, o := range p.Obligations {
		fmt.Fprintf(b, "- %s · %s%s · %s · %s · %s\n", o.ID, o.Criterion, o.Policy, safe(o.Surface), safe(o.Effect), o.Status)
	}
	for _, s := range p.Scenarios {
		fmt.Fprintf(b, "- %s\n", strings.Join(append([]string{s.ID, s.Check}, s.Criteria...), " · "))
	}
	fmt.Fprintf(b, "\n## Назначения %s\n", safe(p.Mode))
	for _, a := range p.Decisions {
		fmt.Fprintf(b, "- %s · %s · %s · %s\n", a.Role, a.Profile, a.Decision, safe(a.Reason))
	}
	for _, q := range p.Review {
		fmt.Fprintf(b, "- %s · %s\n", q.ID, safe(q.Question))
	}
	if len(p.Gaps) > 0 {
		fmt.Fprintln(b, "\n## Пробелы")
	}
	for _, g := range p.Gaps {
		fmt.Fprintf(b, "- %s · %s · %s · %s\n", g.Code, safe(strings.Join(g.Related, ", ")), safe(g.Reason), safe(g.Remedy))
	}
	if len(p.Questions) > 0 {
		fmt.Fprintln(b, "\n## Вопросы владельцу")
	}
	for _, v := range p.Questions {
		fmt.Fprintf(b, "- %s\n", safe(v))
	}
}
func Markdown(raw domain.Report) string {
	r := Normalize(raw)
	var b strings.Builder
	fmt.Fprintf(&b, "# %s · %s · %s\n\n", r.Verdict, header(r.Plan), r.Execution)
	fmt.Fprintf(&b, "Код %d · original_exit=%d · complete=%t · freshness=%s · stale=%t · запуск %s\n\n", r.Exit, r.Original, r.Complete, r.Freshness, r.Stale, r.RunID)
	if r.Simulation || r.Evaluation {
		fmt.Fprintln(&b, "Использовать для слияния нельзя.")
	}
	if r.ModelIsolation != "" {
		fmt.Fprintf(&b, "model_isolation=%s\n", safe(r.ModelIsolation))
		if r.ModelIsolation == "owner_profile" {
			fmt.Fprintln(&b, "Пониженная изоляция модели. Глобальные инструкции владельца, которые флаги клиента не отключают (например AGENTS.md в CODEX_HOME), могли попасть к модели.")
		}
		if r.ModelIsolation == "client_flags" {
			fmt.Fprintln(&b, "Вход владельца, его настройки, инструкции, память и инструменты отключены флагами клиента.")
		}
	}
	c := r.Coverage
	ratio := "нет данных"
	if c.PassedRatio != nil {
		ratio = fmt.Sprintf("%d/%d", c.ByStatus["passed"], c.Applicable)
	}
	fmt.Fprintf(&b, "Пройдено требований — %s. Нарушено — %d. Ревью завершили %d/%d. Пробелов — %d.\n", ratio, c.ByStatus["failed"], c.Completed, c.Total, len(r.Gaps))
	for _, v := range r.Criteria {
		if v.Status != "passed" && v.Status != "not_applicable" {
			fmt.Fprintf(&b, "- %s · %s · %s\n", v.ID, v.Status, safe(v.Then))
		}
	}
	if len(r.Next) > 0 {
		fmt.Fprintf(&b, "\nСледующий шаг — %s.\n", safe(r.Next[0]))
	}
	details(&b, r.Plan)
	if len(r.Observations) > 0 {
		fmt.Fprintln(&b, "\n## Наблюдения")
		for _, v := range r.Observations {
			isolation := "none"
			if v.Environment != nil {
				isolation = v.Environment.Isolation
			}
			fields := []string{safe(v.Scenario), safe(v.Assertion), v.Sample, isolation, v.Result}
			if v.Actor != "" {
				fields = append(fields, safe(v.Actor), safe(v.Session))
			}
			if v.Reason != "" {
				fields = append(fields, safe(v.Reason))
			}
			fields = append(fields, v.Evidence...)
			fmt.Fprintf(&b, "- %s\n", strings.Join(fields, " · "))
			fmt.Fprintf(&b, "  - %s · %s → %s\n", safe(v.Comparator), safe(v.Expected), safe(string(v.Actual)))
		}
	}
	if len(r.Recheck) > 0 {
		fmt.Fprintln(&b, "\n## Повторная проверка")
		for _, id := range slices.Sorted(maps.Keys(r.Recheck)) {
			fmt.Fprintf(&b, "- %s · %s\n", id, r.Recheck[id])
		}
	}
	if len(r.Findings) > 0 {
		fmt.Fprintln(&b, "\n## Замечания и спорные выводы")
	}
	for _, f := range r.Findings {
		if f.Status == "refuted" {
			continue
		}
		fmt.Fprintf(&b, "- %s · %s · %s · %s · %s · %s:%d · %s\n", f.ID, f.Status, f.Severity, f.Origin, safe(f.Title), safe(f.Location.Path), f.Location.Line, strings.Join(f.Basis, ", "))
		fmt.Fprintf(&b, "  - Ожидалось %s. Наблюдение %s. Шаги — %s. %s\n", safe(f.Expected), safe(f.Actual), safe(strings.Join(f.Reproduce, " → ")), safe(f.Suggestion))
		for _, a := range f.Adjudications {
			fmt.Fprintf(&b, "  - %s · %s · %s %s\n", safe(a.Job), a.Decision, safe(a.Reason), safe(a.Question))
		}
	}
	fmt.Fprintf(&b, "\n## Задания и расходы\n\n%s — %s. Вызовов %d/%d, проверок исполнено %d. Цена неизвестна.\n", r.Started.UTC(), r.Finished.UTC(), r.Usage.Calls, r.Usage.Max, r.Usage.Checks)
	for _, j := range r.Jobs {
		model := safe(j.Model)
		if j.ModelIsolation != "" {
			model += " · " + safe(j.ModelIsolation)
		}
		fmt.Fprintf(&b, "- %s · %s · %s → %s · %s · %s · %d выз. %s\n", j.ID, j.Role, j.Requested, j.Profile, model, j.Status, j.Usage, safe(j.Error))
	}
	for _, v := range r.Limitations {
		fmt.Fprintf(&b, "- %s\n", safe(v))
	}
	return b.String()
}
func Artifacts(r domain.Report, original domain.Plan) (map[string][]byte, error) {
	data := map[string]any{"manifest.json": r.Run, "discovery.json": r.Discovery, "obligations.json": r.Obligations, "routing.json": r.Decisions, "plan.json": original, "criteria.json": r.Criteria, "scenarios.json": r.Scenarios, "observations.json": r.Observations, "report.json": Normalize(r)}
	for _, j := range r.Jobs {
		data["jobs/"+j.ID+".json"] = j
	}
	files := map[string][]byte{"report.md": []byte(Markdown(r))}
	for name, v := range data {
		raw, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		files[name] = append(raw, '\n')
	}
	return files, nil
}
