package routing

import (
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"unicode"

	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/policy"
)

// Text is a signal, never a grant or proof. Match word stems at the start of
// a token so that e.g. a list of available items is not an access policy.
var workSignals = map[string][]string{
	"feature":       {"добав", "реализ", "возможност", "показыва", "открыть", "получает", "feature", "add"},
	"bugfix":        {"исправ", "дефект", "ошибк", "bugfix", "fix"},
	"refactor":      {"рефактор", "переимен", "refactor", "rename"},
	"design":        {"макет", "визуал", "эталон", "обрез", "вёрстк", "верстк", "layout", "viewport", "design", "screenshot"},
	"migration":     {"миграц", "migration"},
	"performance":   {"производительн", "задержк", "latency", "performance"},
	"configuration": {"конфигурац", "настройк", "configuration"},
	"documentation": {"документац", "readme", "documentation"},
}

var areaSignals = map[string][]string{
	"mobile":         {"android", "=ios", "native", "нативн"},
	"ci":             {"=ci", "pipeline", "gitlab-ci", "пайплайн"},
	"architecture":   {"архитектур", "architecture"},
	"reliability":    {"надежност", "надёжност", "reliability", "kafka"},
	"product":        {"конверс", "conversion"},
	"counterexample": {"контрпример", "counterexample"},
	"client_logic":   {"интерфейс", "кнопк", "панел", "форму", "нажати", "перезагруз", "браузер", "экран", "frontend", "button", "reload", "browser"},
	"api":            {"api", "json", "csv", "backend", "сервер", "экспорт", "выгрузк", "http"},
	"storage":        {"хранилищ", "прогресс", "сохраня", "сохранён", "персист", "database", "storage", "persist"},
	"events":         {"событи", "очеред", "event", "queue"},
	"infra":          {"инфраструктур", "деплой", "deploy", "pipeline"},
	"authz":          {"=права", "=право", "=прав", "=доступ", "=доступе", "=доступа", "разрешени", "парол", "авторизац", "аутентификац", "security", "permission", "auth", "access"},
}

func classify(text, ref string, add func(string, string)) {
	words := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	for _, table := range []map[string][]string{workSignals, areaSignals} {
		for label, stems := range table {
			for _, word := range words {
				if slices.ContainsFunc(stems, func(s string) bool { return strings.HasPrefix(word, s) || "="+word == s }) {
					token := []rune(word)
					add(label, ref+" · "+string(token[:min(48, len(token))]))
					break
				}
			}
		}
	}
	lower := strings.ToLower(text)
	for _, term := range []string{"мобильный клиент", "мобильного клиента", "мобильном клиенте", "мобильное приложение", "мобильного приложения", "мобильном приложении", "mobile client", "mobile app"} {
		if strings.Contains(lower, term) {
			add("mobile", ref+" · "+term)
			break
		}
	}
	for _, term := range []string{"размер окна", "размерах окна", "размер экрана", "целиком вид", "ширин"} {
		if strings.Contains(lower, term) {
			add("design", ref+" · "+term)
		}
	}
	for _, term := range []string{"базу данных", "базе данных", "сохранить данные", "сохранить доступ", "после повторного входа", "войти заново"} {
		if strings.Contains(lower, term) {
			add("storage", ref+" · "+term)
		}
	}
}

func surfaceArea(surface string) string {
	switch surface {
	case "browser", "ui", "client", "dom":
		return "client_logic"
	case "http", "api", "json", "csv", "html":
		return "api"
	case "storage", "database", "state":
		return "storage"
	case "visual", "screenshot", "image", "geometry", "png":
		return "design"
	case "native", "mobile":
		return "mobile"
	case "authz", "events", "infra", "ci", "migration", "documentation":
		return surface
	}
	if strings.HasPrefix(surface, "http_") {
		return "api"
	}
	return ""
}

// Profile is computed independently of the planner response, including on
// dry runs. Only a relevant task, change or consumer activates an interface.
func Profile(p *domain.Plan) policy.Conditions {
	facts := policy.Conditions{Services: p.Discovery.Apps}
	labels := make(map[string][]string)
	add := func(label, ref string) {
		if label != "" && len(labels[label]) < 50000 {
			labels[label] = append(labels[label], ref)
		}
	}
	if p.ReviewType != "code_review" {
		for _, d := range p.Sources {
			if d.Purpose == "target" {
				classify(d.Text, d.ID, add)
			}
		}
		seen := map[string]bool{}
		for _, c := range p.Criteria {
			seen[c.ID] = true
			if c.ExcludedUntil != nil {
				continue
			}
			classify(c.Given+" "+c.When+" "+c.Then, c.ID, add)
			classify(c.Source.Text, c.Source.ID, add)
			for _, pre := range c.Preconditions {
				classify(pre.Text, pre.ID, add)
			}
			for _, s := range c.Surfaces {
				add(surfaceArea(s), c.ID+"@"+s)
			}
			for _, kind := range c.Evidence {
				if surfaceArea(kind) == "design" {
					add("design", c.ID+"@"+kind)
				}
			}
		}
		for _, o := range p.Obligations {
			if o.Policy != "" || seen[o.Criterion] {
				continue
			}
			classify(o.Action+" "+o.Effect, o.ID, add)
			add(surfaceArea(o.Surface), o.ID+"@"+o.Surface)
		}
	}
	changed := map[string]bool{}
	for _, s := range p.Subjects {
		for _, ch := range s.Changes {
			for _, name := range []string{ch.Path, ch.OldPath} {
				if name == "" {
					continue
				}
				changed[name] = true
				if strings.Contains(name, ".github/workflows/") || path.Base(name) == ".gitlab-ci.yml" {
					add("ci", "diff · "+name)
				}
				if strings.Contains(name, "migration") && strings.HasSuffix(name, ".sql") {
					add("migration", "diff · "+name)
				}
				switch path.Ext(name) {
				case ".swift", ".kt":
					add("mobile", "diff · "+name)
				case ".css", ".scss":
					add("design", "diff · "+name)
				case ".tsx", ".jsx", ".vue", ".svelte", ".html":
					add("client_logic", "diff · "+name)
				case ".sql":
					add("storage", "diff · "+name)
				case ".md", ".rst":
					add("documentation", "diff · "+name)
				}
			}
		}
	}
	facts.Paths = slices.Sorted(maps.Keys(changed))
	for _, sig := range p.Discovery.Signals {
		ref := fmt.Sprintf("%s:%d · %s", sig.Source, sig.Line, sig.Name)
		if changed[sig.Source] {
			switch sig.Kind {
			case "infrastructure":
				add("infra", ref)
				add("configuration", ref)
			case "request", "page":
				add("client_logic", ref)
			case "entry":
				if strings.HasSuffix(sig.Unit, "-js") {
					add("client_logic", ref)
				}
			}
		}
		// A linked request, unlike an installed database driver or a client
		// directory, identifies an actual consumer of the same service.
		if sig.Kind == "request" && sig.Target != "" && (changed[sig.Source] || labels["authz"] != nil || labels["storage"] != nil) {
			add("api", ref+" → "+sig.Target)
			add("client_logic", ref+" → "+sig.Target)
		}
	}
	for _, endpoint := range p.Discovery.Interfaces {
		if changed[endpoint.Source] {
			add("api", endpoint.Source+" · "+endpoint.Method+" "+endpoint.Path)
		}
	}
	for _, endpoint := range p.Discovery.Interfaces {
		if labels["api"] == nil {
			continue
		}
		ref := endpoint.Source + " · " + endpoint.Method + " " + endpoint.Path
		for _, response := range endpoint.Responses {
			if strings.Contains(response.Media, "json") || strings.Contains(response.Media, "csv") {
				add("api", ref+" · "+response.Media)
				break
			}
		}
	}
	for _, label := range []string{"design", "client_logic"} {
		for _, f := range labels[label] {
			add("ui", f)
		}
	}
	p.Work, p.Areas = nil, nil
	for label, refs := range labels {
		labels[label] = domain.Sorted(refs)
		if _, ok := workSignals[label]; ok {
			p.Work = append(p.Work, label)
		} else {
			p.Areas = append(p.Areas, label)
		}
	}
	if len(p.Work) == 0 {
		p.Work = []string{"other"}
		add("other", "Снимок "+p.Snapshot+" · нет признаков специального типа работы")
	}
	slices.Sort(p.Work)
	slices.Sort(p.Areas)
	p.ProfileFacts = labels
	facts.WorkTypes, facts.Areas = p.Work, p.Areas
	return facts
}
