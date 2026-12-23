package report

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html/template"
	"maps"
	"slices"
	"strings"

	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/policy"
	"github.com/Shemistan/taskcheck/internal/scenario"
)

// Assessment projects a local feedback record, without its free-form reason.
type Assessment struct {
	Run       string `json:"run_id"`
	Assertion string `json:"assertion_id"`
	Criterion string `json:"criterion_id"`
	Decision  string `json:"decision"`
	Revision  int    `json:"revision"`
	Step      string `json:"step_id"`
}
type condition struct {
	visual
	ID, Criterion, Requirement, Expected, Status string
	Steps, Results, Artifacts, History           []string
}
type difference struct {
	ID, Change    string
	Before, After *condition
}

func htmlID(s string) string {
	if !validID(s) {
		return "[скрыто]"
	}
	return s
}

// Only the executor's scalar facts may enter the document. In particular,
// unknown JSON keys, DOM, arbitrary responses and test output are not copied.
func actual(raw json.RawMessage) string {
	if len(raw) == 0 || policy.SensitiveJSON(raw) {
		return ""
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return ""
	}
	var result []string
	for _, k := range []string{"present", "null", "boolean", "count", "status", "phone_found", "target_found", "clipped", "text_clipped", "diff_pixels", "diff_ratio", "exit"} {
		var v any
		if json.Unmarshal(fields[k], &v) != nil {
			continue
		}
		switch v.(type) {
		case bool, float64:
			result = append(result, fmt.Sprint(k, "=", v))
		}
	}
	var digest string
	if json.Unmarshal(fields["reference_digest"], &digest) == nil && snapshotID.MatchString(strings.TrimPrefix(digest, "sha256:")) {
		result = append(result, "Эталон "+digest)
	}
	return strings.Join(result, ", ")
}

func conditions(r domain.Report, notes []Assessment) map[string]*condition {
	out := map[string]*condition{}
	requirements := map[string]string{}
	for _, c := range r.Criteria {
		requirements[c.ID] = fact(c.Then)
	}
	steps := map[string][]string{}
	for _, s := range r.Scenarios {
		var script scenario.Scenario
		if json.Unmarshal(s.Script, &script) != nil {
			continue
		}
		for _, a := range script.Actions {
			steps[s.ID] = append(steps[s.ID], htmlID(a.ID)+" · "+htmlID(a.Operation))
		}
	}
	for _, o := range r.Obligations {
		for _, id := range o.Assertions {
			c := &condition{ID: htmlID(id), Criterion: htmlID(o.Criterion), Requirement: requirements[o.Criterion], Expected: fact(o.Effect), Status: htmlID(o.Status)}
			if o.Policy != "" {
				c.Criterion = htmlID(o.Policy)
				c.Requirement = fact(o.Effect)
			}
			for _, v := range r.Observations {
				if v.Assertion != id || v.Obligation != o.ID || v.Sample != "candidate" || v.Snapshot != r.Snapshot {
					continue
				}
				if len(c.Steps) == 0 {
					c.Steps = steps[v.Scenario]
				}
				if v.Expected != "" {
					c.Expected = fact(v.Expected)
				}
				status := htmlID(v.Result)
				if !v.Verified || v.Unstable {
					status += " (не подтверждено)"
				}
				c.Results = append(c.Results, strings.TrimSpace(status+" "+actual(v.Actual)))
				for _, eid := range v.Evidence {
					if slices.Contains(r.Evidence, eid) && validID(eid) {
						c.Artifacts = append(c.Artifacts, eid)
					}
				}
			}
			if len(c.Steps) == 0 {
				for _, s := range []string{o.Preconditions, o.Action} {
					if s != "" {
						c.Steps = append(c.Steps, fact(s))
					}
				}
			}
			for _, n := range notes {
				if n.Run == r.RunID && (n.Assertion == id || n.Assertion == "" && n.Criterion != "" && n.Criterion == o.Criterion) {
					line := fmt.Sprintf("Редакция %d · %s", n.Revision, htmlID(n.Decision))
					if n.Step != "" {
						line += " · " + htmlID(n.Step)
					}
					c.History = append(c.History, line)
				}
			}
			out[id] = c
		}
	}
	return out
}

var htmlPage = template.Must(template.New("report").Parse(`<!doctype html><html lang="ru"><head><meta charset="utf-8">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; base-uri 'none'; form-action 'none'; script-src 'none'; connect-src 'none'; img-src data:; style-src 'unsafe-inline'">
<meta name="referrer" content="no-referrer"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>TaskCheck · {{.Run}}</title>
<style>body{font:16px/1.5 system-ui,sans-serif;color:#16324b;margin:auto;padding:2rem;max-width:74rem;overflow-wrap:anywhere}section{border-top:2px solid #41607b;padding-bottom:2rem}.versions{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,23rem),1fr));gap:1rem}article{background:#f0f5fa;padding:1rem}summary{cursor:pointer}img{max-width:100%}textarea{width:95%;font:inherit}dt{font-weight:600}dd{margin:0 0 1rem}</style></head>
<body><header>TaskCheck · {{.Flags}}</header><h1>{{.Verdict}} · {{.Run}}</h1>
<p>{{.Old}} → {{.New}}</p><p>{{.Notice}}</p>
{{range .Changes}}<section><h2>{{.ID}} · {{.Change}}</h2><div class="versions">
<article><h3>Прежняя версия</h3>{{template "facts" .Before}}</article>
<article><h3>Новая версия</h3>{{template "facts" .After}}</article></div>
{{if .After}}<details><summary>Подготовить отзыв об условии {{.ID}}</summary>
<p>Черновик остаётся на этой странице. Скопируйте его для ручного согласования.</p>
<label>Решение <select><option>wrong-scenario</option><option>wrong-expectation</option><option>missing-case</option></select></label>
<p><label>Обоснование<br><textarea rows="4" autocomplete="off" spellcheck="false">run_id={{$.Run}} assertion_id={{.ID}} revision={{$.Revision}}
</textarea></label></p></details>{{end}}</section>{{else}}<p>Нет сохранённых условий.</p>{{end}}
{{range .Findings}}<p>{{.}}</p>{{end}}</body></html>
{{define "facts"}}{{if .}}<dl><dt>Требование {{.Criterion}}</dt><dd>{{.Requirement}}</dd>
<dt>Шаги</dt><dd><ol>{{range .Steps}}<li>{{.}}</li>{{end}}</ol></dd>
<dt>Ожидание</dt><dd>{{.Expected}}</dd><dt>Наблюдение · {{.Status}}</dt><dd>{{range .Results}}<p>{{.}}</p>{{else}}Нет наблюдения{{end}}</dd>
{{if .Frame}}<dt>Результат</dt><dd><img alt="Проверенный кадр" src="{{.Frame}}"></dd>{{end}}
{{if .Diff}}<dt>Различия с эталоном</dt><dd><img alt="Пиксельные различия" src="{{.Diff}}"></dd>{{end}}
<dt>Артефакты</dt><dd>{{range .Artifacts}}<p>{{.}}</p>{{else}}Нет доступных ссылок{{end}}</dd>
<dt>История переоценок</dt><dd>{{range .History}}<p>{{.}}</p>{{else}}Нет отзывов{{end}}</dd></dl>{{else}}Условие отсутствует{{end}}{{end}}`))

// HTML renders only saved facts. There are no forms, external resources,
// script handlers, shell snippets or trusted HTML fragments in the input.
func HTML(r domain.Report, previous *domain.Report, notes []Assessment) ([]byte, error) {
	return renderHTML(r, previous, notes, nil, nil)
}
func renderHTML(r domain.Report, previous *domain.Report, notes []Assessment, oldVisuals, newVisuals map[string]visual) ([]byte, error) {
	data := struct {
		Run, Flags, Verdict, Old, New, Notice string
		Revision                              int
		Changes                               []difference
		Findings                              []string
	}{Run: htmlID(r.RunID), Flags: header(r.Plan), Verdict: htmlID(r.Verdict), Revision: r.Revision, New: htmlID(r.Snapshot), Old: "Нет прежнего снимка"}
	before := map[string]*condition{}
	if previous != nil {
		before = conditions(*previous, notes)
		data.Old = htmlID(previous.Snapshot)
	}
	if r.ParentRun != nil && previous == nil {
		data.Notice = "Прежний отчёт недоступен. Проверяемость утрачена."
	}
	if slices.ContainsFunc(r.Gaps, func(g domain.Gap) bool { return g.Code == "artifact_lost" }) {
		data.Notice = "Перенесённое доказательство недоступно. Требуется полный повтор."
	}
	after := conditions(r, notes)
	for id, c := range before {
		c.visual = oldVisuals[id]
	}
	for id, c := range after {
		c.visual = newVisuals[id]
	}
	all := maps.Clone(before)
	maps.Copy(all, after)
	for _, id := range slices.Sorted(maps.Keys(all)) {
		a, b := before[id], after[id]
		change := "изменено"
		switch {
		case a == nil:
			change = "добавлено"
		case b == nil:
			change = "удалено"
		case domain.Digest(a) == domain.Digest(b):
			change = "без изменений"
		}
		data.Changes = append(data.Changes, difference{htmlID(id), change, a, b})
	}
	for _, id := range slices.Sorted(maps.Keys(r.Recheck)) {
		data.Findings = append(data.Findings, htmlID(id)+" · "+htmlID(r.Recheck[id]))
	}
	var buf bytes.Buffer
	err := htmlPage.Execute(&buf, data)
	return buf.Bytes(), err
}
