package routing

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/policy"
	"github.com/Shemistan/taskcheck/roles"
)

// Questions groups the same concern across equivalent surfaces. The first
// competency in a built-in role is its primary one, not an exclusive binding.
func Questions(p *domain.Plan, required []string, rules ...policy.Rule) {
	// Regenerate derived risks on revisions. Preserve independently supplied
	// risks without feeding previous routing decisions back as new evidence.
	derived := map[string]bool{}
	for _, q := range p.Review {
		if q.Competency == "implementation" {
			derived["implementation"] = true
		}
		derived["R-"+domain.Digest(q.ID)[:16]] = true
	}
	p.Risks = slices.DeleteFunc(slices.Clone(p.Risks), func(id string) bool { return derived[id] })
	p.Review = nil
	if p.ProfileFacts == nil {
		Profile(p)
	}
	primary := map[string]string{}
	for _, id := range RoleIDs(p) {
		if roles.Catalog[id] == "" {
			continue
		}
		r, _ := Role(p, id)
		primary[r.Competencies[0]] = id
	}
	pins := map[string][]string{}
	for _, id := range required {
		pins[id] = []string{"--roles " + id}
	}
	for _, rule := range rules {
		for _, id := range rule.Roles {
			pins[id] = append(pins[id], "политика "+rule.ID+" · "+rule.Reason)
		}
	}
	byID := map[string]domain.Criterion{}
	for _, c := range p.Criteria {
		byID[c.ID] = c
	}
	var active []domain.Obligation
	for _, o := range p.Obligations {
		if o.Criterion != "" && (p.ReviewType == "code_review" || byID[o.Criterion].ExcludedUntil != nil) {
			continue
		}
		active = append(active, o)
	}
	var changes []string
	for _, s := range p.Subjects {
		for _, ch := range s.Changes {
			changes = append(changes, ch.Path)
		}
	}
	changes = domain.Sorted(changes)
	visualCriteria := false
	for _, o := range active {
		if criterionFact(p.ProfileFacts["design"], o.Criterion) {
			visualCriteria = true
			break
		}
	}
	issued := map[string]bool{}
	risks := slices.Clone(p.Risks)
	add := func(skill, role, label string, mandatory bool) {
		r, ok := Role(p, role)
		q := domain.Question{ID: "Q-" + role, Competency: skill, Subject: "main", Required: mandatory, Risk: "medium", Question: r.Question, Expected: r.Evidence}
		if ok && skill != r.Competencies[0] {
			q.ID = "Q-" + skill
		}
		if !ok {
			q.ID = "Q-" + domain.Digest(role)[:16]
			q.Question, q.Expected = "Обязательная роль "+role, "unsupported · роль недоступна"
		}
		if skill == "authz" || skill == "storage" {
			q.Risk = "high"
		}
		switch skill {
		case "storage":
			q.Question = "Как подтвердить сохранение состояния независимым чтением после перезагрузки или в новой сессии?"
		case "events":
			q.Question = "Что произойдёт при потере или повторной доставке события?"
		case "infra":
			q.Question = "Какие изменения конфигурации влияют на запуск и восстановление?"
		}
		q.Implementation = slices.Contains([]string{"mobile", "migration", "ci", "implementation", "api", "storage", "events", "client_logic", "infra"}, skill)
		var reasons []string
		if refs := p.ProfileFacts[label]; len(refs) > 0 {
			reasons = append(reasons, label+" · "+strings.Join(refs[:min(3, len(refs))], ", "))
		}
		if pin := pins[role]; pin != nil && (!ok || skill == r.Competencies[0]) {
			q.RequiredRole, q.Required = role, true
			reasons = append(reasons, pin...)
			issued[role] = true
		}
		switch skill {
		case "requirements":
			reasons = append(reasons, fmt.Sprintf("Критериев %d, вопросов владельцу %d", len(byID), len(p.Questions)))
		case "behavior":
			reasons = append(reasons, "Проверка граничных условий поведения")
		case "implementation":
			reasons = append(reasons, "Оценка реализации и риска регрессии")
			if len(p.Risks) > 0 {
				reasons = append(reasons, "Риски · "+strings.Join(domain.Sorted(p.Risks), ", "))
			}
			if len(changes) > 0 {
				reasons = append(reasons, strings.Join(changes[:min(3, len(changes))], ", "))
			}
		}
		var facts, subjects []string
		for _, o := range active {
			if !related(q, o, label, p.ProfileFacts, visualCriteria) {
				continue
			}
			if o.Service != "" {
				q.Services = append(q.Services, o.Service)
			}
			q.Obligations = append(q.Obligations, o.ID)
			subjects = append(subjects, o.Subject)
			facts = append(facts, cmp.Or(o.Criterion, o.Policy)+"@"+o.Surface)
		}
		if ids := domain.Sorted(subjects); len(ids) == 1 && ids[0] != "" {
			q.Subject = ids[0]
		}
		q.Services = domain.Sorted(q.Services)
		q.Obligations = domain.Sorted(q.Obligations)
		if len(q.Obligations) == 0 || skill == "implementation" {
			riskID := "implementation"
			if skill != "implementation" {
				riskID = "R-" + domain.Digest(q.ID)[:16]
			}
			q.Risks = []string{riskID}
			risks = append(risks, riskID)
			if skill == "implementation" {
				q.Risks = domain.Sorted(append(q.Risks, p.Risks...))
				if len(facts) == 0 {
					facts = append(facts, fmt.Sprintf("Изменённых путей: %d", len(changes)))
				}
			}
		}
		if len(reasons) == 0 {
			reasons = append(reasons, q.Question)
		}
		q.Reason = strings.Join(domain.Sorted(reasons), " · ")
		q.Fact = cmp.Or(strings.Join(domain.Sorted(facts), ", "), q.Reason)
		if len(facts) > 0 && (q.RequiredRole != "" || strings.Contains(q.Fact, "@unspecified")) {
			q.Fact += " · " + q.Reason
		}
		p.Review = append(p.Review, q)
	}
	for _, label := range slices.Concat(p.Areas, p.Work) {
		skill := label
		if label == "design" {
			skill = "visual"
		}
		role := primary[skill]
		if skill == "storage" || skill == "events" {
			role = "backend-developer"
		}
		if skill == "infra" {
			role = "senior-developer"
		}
		if role != "" {
			if skill == "mobile" {
				p.Gaps = append(p.Gaps, domain.Missing("executor", "native", "unsupported", "Нет исполнителя нативного сценария", "Подключить нативный стенд"))
			}
			add(skill, role, label, true)
		}
	}
	if !slices.ContainsFunc(p.Review, func(q domain.Question) bool { return q.Implementation }) || slices.Contains(p.Work, "refactor") || len(p.Risks) > 0 {
		add("implementation", primary["implementation"], "refactor", true)
	}
	if p.ReviewType != "code_review" {
		if len(byID) > 1 || len(p.Questions) > 0 {
			add("requirements", primary["requirements"], "requirements", false)
		}
		if slices.Contains(p.Work, "bugfix") || slices.ContainsFunc(active, func(o domain.Obligation) bool { return slices.Contains(o.Evidence, "behavior") }) {
			add("behavior", primary["behavior"], "behavior", false)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(pins)) {
		if issued[id] {
			continue
		}
		skill := id
		if r, ok := Role(p, id); ok {
			skill = r.Competencies[0]
		}
		add(skill, id, skill, true)
	}
	p.Risks = domain.Sorted(risks)
	slices.SortFunc(p.Review, func(a, b domain.Question) int { return cmp.Compare(a.ID, b.ID) })
}

// Two criteria may share a browser or HTTP surface without asking the same
// question. Prefer explicit criterion-level facts over task-wide hints.
func related(q domain.Question, o domain.Obligation, label string, facts map[string][]string, visualCriteria bool) bool {
	area := surfaceArea(o.Surface)
	if o.Policy != "" {
		return o.Entry != "" || q.RequiredRole != "" || area == "" || area == label
	}
	has := func(label string) bool { return criterionFact(facts[label], o.Criterion) }
	switch q.Competency {
	case "api":
		return area == "api" || area == "" && (!has("client_logic") || has("api") || has("storage") || has("authz"))
	case "client_logic":
		return area == "client_logic" || area == "" && (!has("api") || has("client_logic"))
	case "visual":
		if area == "design" || has("design") {
			return area == "" || area == "client_logic" || area == "design"
		}
		return (area == "" || area == "client_logic") && !visualCriteria
	case "storage":
		return area == "storage" || area == "api" || area == "" || has("storage")
	case "behavior":
		return slices.Contains(o.Evidence, "behavior")
	}
	return true
}

func criterionFact(refs []string, id string) bool {
	return id != "" && slices.ContainsFunc(refs, func(ref string) bool {
		return strings.HasPrefix(ref, id+" · ") || strings.HasPrefix(ref, id+"@")
	})
}
