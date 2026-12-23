package main

import (
	"cmp"
	"fmt"
	"html"
	"slices"
	"strings"

	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/report"
)

// Keep the saved IDs visible in both directions. Never imply that an
// unbound scenario ran or supplied evidence.
func explain(p domain.Plan) string {
	var b strings.Builder
	b.WriteString(report.Plan(p))
	fmt.Fprintln(&b, "\n## Условия и назначения")
	fmt.Fprintln(&b, "Ревью получает отобранные данные снимка. Прямой доступ к оболочке, БД и браузеру закрыт.")
	fmt.Fprintf(&b, "Типы работы — %s. Области — %s.\n", strings.Join(p.Work, ", "), strings.Join(p.Areas, ", "))
	var interfaces []string
	for _, e := range p.Discovery.Interfaces {
		interfaces = append(interfaces, e.Service+" · "+e.Method+" "+e.Path)
	}
	for _, ref := range domain.Sorted(interfaces) {
		fmt.Fprintf(&b, "- Интерфейс %s\n", html.EscapeString(ref))
	}
	line := func(condition string, a domain.Assignment, scenarios, evidence []string) {
		who := a.Role
		if a.Profile != "" {
			who += " / " + a.Profile
		}
		if a.Decision == "covered_by_check" {
			who = "доверенная проверка"
		}
		if who == "" {
			who = "нет исполнителя"
		}
		fmt.Fprintf(&b, "- %s → %s %s → %s (%s) → %s → %s", condition, a.Question, html.EscapeString(a.Text), who, a.Decision, cmp.Or(strings.Join(scenarios, ", "), "сценарий не назначен"), strings.Join(evidence, ", "))
		if a.Gap != "" {
			fmt.Fprintf(&b, " · пробел %s (%s)", a.Gap, a.Code)
		}
		fmt.Fprintln(&b)
	}
	for _, o := range p.Obligations {
		condition := cmp.Or(o.Criterion, o.Policy) + " · " + o.ID + " · " + o.Surface
		linked := false
		for _, a := range p.Decisions {
			if a.Decision == "rejected" || !slices.Contains(a.Obligations, o.ID) {
				continue
			}
			var scenarios []string
			for _, s := range p.Scenarios {
				if slices.Contains(a.Scenarios, s.ID) && (slices.Contains(s.Criteria, o.Criterion) || s.Check == o.Entry) {
					scenarios = append(scenarios, s.ID)
				}
			}
			line(condition, a, scenarios, a.Evidence)
			linked = true
		}
		if !linked {
			fmt.Fprintf(&b, "- %s → без назначения · %s · %s\n", condition, strings.Join(o.Gaps, ", "), strings.Join(o.Evidence, ", "))
		}
	}
	for _, a := range p.Decisions {
		if a.Decision != "rejected" && len(a.Obligations) == 0 {
			line(strings.Join(a.Risks, ", "), a, a.Scenarios, a.Evidence)
		}
	}
	return b.String()
}
