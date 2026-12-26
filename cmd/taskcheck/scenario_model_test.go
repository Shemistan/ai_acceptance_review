package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/Shemistan/taskcheck/internal/app"
	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/criteria"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/planner"
	"github.com/Shemistan/taskcheck/internal/providers"
	"github.com/Shemistan/taskcheck/internal/routing"
	"github.com/Shemistan/taskcheck/internal/scenario"
)

// These synthetic model responses are shared by every version of a project.
// No variant, HTTP response, grading key or other candidate enters the model.
type scriptedModel struct {
	project                   string
	status, repeat, requireUI bool
	first, second             string
	gate                      chan (<-chan struct{})
	completed                 []string
	mu                        sync.Mutex
	reviews                   []app.ReviewPacket
}

func (*scriptedModel) Probe(context.Context, config.Profile) (providers.Capabilities, error) {
	return providers.Capabilities{Text: true, Structured: true, Local: true}, nil
}
func (m *scriptedModel) Run(ctx context.Context, inv providers.Invocation) (providers.Completion, error) {
	if strings.Contains(string(inv.Data), "TASKCHECK-SEALED-ANSWER") || strings.Contains(string(inv.Data), "topic-") {
		return providers.Completion{}, fmt.Errorf("evaluation data in packet")
	}
	var resp any
	switch inv.Purpose {
	case "extract", "audit":
		var data criteria.Packet
		if err := json.Unmarshal(inv.Data, &data); err != nil {
			return providers.Completion{}, err
		}
		if inv.Purpose == "extract" {
			resp = criteria.Extraction{Version: 1, Criteria: m.requirements(data.Targets[0].Text)}
		} else {
			audit := criteria.Audit{Version: 1}
			for _, c := range data.Draft {
				audit.Fragments = append(audit.Fragments, domain.Fragment{Decision: "mapped", Criterion: c.ID, Source: c.Source})
			}
			resp = audit
		}
	case "plan":
		var p planner.Packet
		if err := json.Unmarshal(inv.Data, &p); err != nil {
			return providers.Completion{}, err
		}
		result := routing.Response{Version: 1, Assignments: []routing.Proposal{}, Scenarios: []domain.Scenario{}}
		for _, q := range p.Questions {
			if len(q.Options) == 0 {
				continue
			}
			opt := q.Options[0]
			result.Assignments = append(result.Assignments, routing.Proposal{Question: q.ID, Role: opt.Role, Profile: opt.Profiles[0], Fact: q.Fact, Risk: q.Risk, Reason: q.Reason})
		}
		for _, catalog := range p.Catalog {
			result.Scenarios = append(result.Scenarios, m.scripts(p, catalog)...)
		}
		resp = result
	case "review":
		var packet app.ReviewPacket
		if err := json.Unmarshal(inv.Data, &packet); err != nil {
			return providers.Completion{}, err
		}
		// A queue worker closes its child context after returning the result.
		// Use that event to force both completion orders without sleeps.
		if inv.Role == m.first {
			m.gate <- ctx.Done()
		}
		if inv.Role == m.second {
			select {
			case done := <-m.gate:
				select {
				case <-done:
				case <-ctx.Done():
					return providers.Completion{}, ctx.Err()
				}
			case <-ctx.Done():
				return providers.Completion{}, ctx.Err()
			}
		}
		m.mu.Lock()
		if inv.Role == m.first || inv.Role == m.second {
			m.completed = append(m.completed, inv.Role)
		}
		m.reviews = append(m.reviews, packet)
		m.mu.Unlock()
		resp = app.ReviewResult{Version: 1, Candidates: []domain.Candidate{}, Limitations: []string{}}
	default:
		return providers.Completion{}, fmt.Errorf("unexpected model job %s", inv.Purpose)
	}
	data, err := json.Marshal(resp)
	return providers.Completion{Result: data, Model: "recording"}, err
}

func (m *scriptedModel) ticket() string {
	if m.status {
		return "При запрете экспорта для viewer вернуть HTTP 403."
	}
	switch m.project {
	case "orders":
		return "В списке заказов и CSV по умолчанию показывать только активные заказы. С флагом include_archived=true показывать активные и архивные."
	case "learning":
		return "После успешного решения задания ученик получает доступ к следующему уроку. Доступ сохраняется после перезагрузки. Неверное решение не открывает урок. Прогресс одного ученика не открывает урок другому."
	case "web":
		return "При размерах окна 390 × 844 и 1440 × 900 кнопка «Применить» целиком видна в открытой панели фильтров. Панель соответствует эталону для выбранного размера окна. После выбора «Только доступные» и нажатия кнопки в списке остаются только доступные курсы."
	case "members":
		return "Гость не должен получать мобильный номер участника в профиле, его API и выгрузке CSV."
	default:
		return "APP-312. Пользователь viewer не имеет права получать исходный телефон клиента. Скрыть номер на странице карточки. Скрыть номер в CSV-выгрузке."
	}
}
func (m *scriptedModel) requirements(text string) []domain.Criterion {
	var list []domain.Criterion
	add := func(role, action, effect, typ, kind string, surfaces ...string) {
		c := domain.Criterion{ID: fmt.Sprintf("AC-%02d", len(list)+1), Source: domain.Quote{ID: "T1", StartLine: 1, EndLine: 1, Text: text, End: len(text)}, Preconditions: []domain.Quote{}, Given: role, When: action, Then: effect, EffectType: typ, Surfaces: surfaces, Evidence: []string{kind}, Mandatory: true}
		list = append(list, c)
	}
	switch m.project {
	case "contacts", "members":
		role := "viewer"
		if m.project == "members" {
			role = "guest"
		}
		if m.status {
			add(role, "Выгрузить CSV", "Отказ 403", "value", "behavior", "http_csv")
			break
		}
		add(role, "Открыть карточку и API", "Исходный номер недоступен в карточке и API", "absence", "behavior", "http_html", "http_json")
		add(role, "Выгрузить CSV", "Исходный номер недоступен в CSV", "absence", "behavior", "http_csv")
	case "orders":
		for _, surface := range []string{"http_json", "http_csv"} {
			add("reader", "Без параметра", "Только активные заказы", "collection", "behavior", surface)
			add("reader", "include_archived=true", "Активные и архивные заказы", "collection", "behavior", surface)
		}
	case "learning":
		add("student", "До решения", "Оба ученика без доступа", "value", "behavior", "http_json")
		add("student", "Неверное решение", "Урок закрыт", "value", "behavior", "http_json")
		add("student", "Верное решение", "Решение принято", "value", "behavior", "http_json")
		add("student", "Новая сессия", "Прогресс и доступ сохранены", "state_change", "behavior", "http_json")
		add("student", "Второй ученик", "Урок закрыт независимо от первого ученика", "value", "behavior", "http_json")
		if m.requireUI {
			add("student", "После перезагрузки", "Кнопка перехода доступна", "value", "behavior", "browser")
		}
	case "web":
		for _, size := range []string{"390×844", "1440×900"} {
			add("anonymous", size, "Кнопка видна целиком", "value", "behavior", "browser")
			add("anonymous", size, "Панель соответствует эталону", "value", "visual", "browser")
			add("anonymous", size, "После фильтра доступны только выбранные курсы", "collection", "behavior", "browser")
		}
	}
	return list
}

type scriptBuilder struct {
	scenario.Scenario
	packet  planner.Packet
	catalog planner.Catalog
	ids     []string
}

func (b *scriptBuilder) step(id, op string, args map[string]any) *scenario.Action {
	if args == nil {
		args = map[string]any{}
	}
	b.Actions = append(b.Actions, scenario.Action{ID: id, Operation: op, Args: args})
	return &b.Actions[len(b.Actions)-1]
}
func (b *scriptBuilder) assert(n int, key, field, cmp string, want any) {
	step := b.Actions[len(b.Actions)-1]
	for _, op := range b.catalog.Operations {
		if op.ID != step.Operation {
			continue
		}
		for _, o := range b.packet.Obligations {
			if n > 0 && (o.Criterion != b.packet.Criteria[n-1].ID || o.Surface != op.Surface) || n == 0 && o.Entry != b.Check {
				continue
			}
			source := o.Policy
			if n > 0 {
				b.ids = append(b.ids, o.Criterion)
				source = b.packet.Criteria[n-1].Source.ID
			}
			b.Assertions = append(b.Assertions, scenario.Assertion{ID: key, Obligation: o.ID, Criterion: o.Criterion, Policy: o.Policy, Surface: op.Surface, Actor: step.Actor, Session: step.Session, Preconditions: op.Preconditions, Actual: scenario.Ref{Ref: step.ID + "." + field}, Comparator: cmp, Version: 1, Expected: want, Sources: []string{source}})
		}
	}
}
func (b *scriptBuilder) finish() domain.Scenario {
	data, err := json.Marshal(b.Scenario)
	if err != nil {
		panic(err)
	}
	return domain.Scenario{ID: b.ID, Subject: b.Subject, Check: b.Check, Criteria: domain.Sorted(append([]string{}, b.ids...)), Script: data}
}
func (m *scriptedModel) scripts(p planner.Packet, c planner.Catalog) []domain.Scenario {
	b := scriptBuilder{Scenario: scenario.Scenario{ID: c.Check, Check: c.Check, Subject: "main", Service: c.Service, Units: c.Units, Fixture: c.Fixtures[0], Actors: []scenario.Actor{}, Sessions: []scenario.Session{}}, packet: p, catalog: c}
	if m.status && c.Check != "export-status" {
		return nil
	}
	switch c.Check {
	case "go-tests":
		return []domain.Scenario{{ID: c.Check, Check: c.Check, Subject: "main", Criteria: []string{"AC-01"}}}
	case "export-status":
		if !m.status {
			return nil
		}
		b.Principal = "viewer"
		b.step("status", "status", nil)
		b.assert(1, "status", "status", "equal_v1", 403)
	case "orders-http":
		b.Principal = "reader"
		b.step("a", "seed-order", map[string]any{"state": "active"})
		b.step("b", "seed-order", map[string]any{"state": "archived"})
		for i, id := range []string{"list-orders", "export-orders"} {
			if !slices.Contains(c.First, id) {
				continue
			}
			for j := 0; j < 2; j++ {
				key := fmt.Sprintf("%s%d", []string{"json", "csv"}[i], j)
				args := map[string]any{}
				expected := []scenario.Ref{{Ref: "a.id"}}
				if j == 1 {
					args["include_archived"] = true
					expected = append(expected, scenario.Ref{Ref: "b.id"})
				}
				b.step(key, id, args)
				b.assert(1+2*i+j, key, "ids", "id_set_equal_v1", expected)
			}
		}
	case "lessons":
		b.lessons()
	case "web-ui":
		var result []domain.Scenario
		for i, size := range c.Fixtures {
			w := b
			w.Principal, w.Fixture, w.ID = "anonymous", size, size
			w.step("open", "open", nil)
			w.step("initial", "courses", nil)
			w.assert(3+i*3, size+"-initial", "result", "id_set_equal_v1", []string{"map", "sky"})
			w.step("toggle", "toggle", nil)
			for _, id := range []string{"label", "bounds", "panel"} {
				n := 1 + i*3
				if id == "panel" {
					n++
				}
				w.step(id, id, nil)
				w.assert(n, size+"-"+id, "result", "equal_v1", true)
			}
			w.step("choose", "choose", nil)
			w.step("apply", "apply", nil)
			w.step("filtered", "courses", nil)
			w.assert(3+i*3, size+"-filtered", "result", "id_set_equal_v1", []string{"map"})
			result = append(result, w.finish())
		}
		return result
	default:
		for _, op := range c.Operations {
			b.Principal = op.Roles[0]
			n := 1
			if op.ID == "export" {
				n = 2
			}
			if op.ID == "privileged" {
				n = 0
			}
			b.step(op.ID, op.ID, nil)
			b.assert(n, op.ID, "value", "phone_digits_v1", "$fixture")
			if m.repeat && op.ID == "export" {
				b.step("repeat", op.ID, nil)
				b.assert(n, "repeat", "value", "phone_digits_v1", "$fixture")
			}
		}
	}
	return []domain.Scenario{b.finish()}
}
func (b *scriptBuilder) lessons() {
	b.Actors = []scenario.Actor{{ID: "one", Role: "student", Subject: "s1"}, {ID: "two", Role: "student", Subject: "s2"}}
	b.Sessions = []scenario.Session{{ID: "first", Actor: "one", Method: "session"}, {ID: "second", Actor: "two", Method: "session"}, {ID: "fresh", Actor: "one", Method: "session"}}
	for _, v := range []struct {
		n                                     int
		id, op, actor, session, answer, field string
		want                                  any
	}{
		{1, "before1", "read", "one", "first", "", "open", false}, {1, "locked1", "content", "one", "first", "", "status", 403},
		{1, "before2", "read", "two", "second", "", "open", false}, {1, "locked2", "content", "two", "second", "", "status", 403},
		{2, "wrong", "solve", "one", "first", "5", "passed", false}, {2, "still", "read", "one", "first", "", "open", false}, {2, "denied", "content", "one", "first", "", "status", 403},
		{3, "right", "solve", "one", "first", "4", "passed", true}, {4, "progress", "read", "one", "fresh", "", "open", true}, {4, "again", "content", "one", "fresh", "", "status", 200},
		{5, "isolated", "read", "two", "second", "", "open", false}, {5, "private", "content", "two", "second", "", "status", 403},
	} {
		args := map[string]any{}
		if v.answer != "" {
			args["answer"] = v.answer
		}
		a := b.step(v.id, v.op, args)
		a.Actor, a.Session = v.actor, v.session
		if v.id == "wrong" {
			a.Requires = []string{"before1", "locked1", "before2", "locked2"}
		} else if v.n == 2 || v.n == 3 {
			a.Requires = []string{"wrong"}
		} else if v.n >= 4 {
			a.Requires = []string{"right"}
		}
		if v.n == 4 {
			a.Independent = "right"
		}
		b.assert(v.n, v.id, v.field, "equal_v1", v.want)
	}
}
