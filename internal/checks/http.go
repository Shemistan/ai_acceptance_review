package checks

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"mime"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/Shemistan/taskcheck/internal/checks/probe"
	"github.com/Shemistan/taskcheck/internal/registry"
	"github.com/Shemistan/taskcheck/internal/scenario"
)

// Recipe supplies trusted transport details missing from the v1 catalog.
// Operation and role keys are local to this approved service.
type Recipe struct {
	// Additional units built into the same ELF via go:embed.
	EmbeddedUnits []string
	Package       string
	Roles         map[string]Identity
	Fixtures      *Fixtures
	Operations    map[string]Binding
	// Requires binds a step to earlier assertions, not to their expected values.
	Requires map[string][]string
	// Independent binds a read to a prior write, in a fresh session of the actor.
	Independent map[string]string
	Web         Web
}

type Identity struct {
	Header                            http.Header
	Login, LoginField, Cookie         string
	Path, RolePointer, SubjectPointer string
	Flags                             map[string]bool // identity response JSON pointer -> required value
	Anonymous                         bool
}

type Fixtures struct {
	Header http.Header
	// A POST creates a row. GET on the same registered path lists all rows.
	ID, Owner string
}

type Binding struct {
	Delimiter rune
	RowKey    string
	// An independently authorized read confirms the synthetic identifier/value.
	VerifyRole, VerifyPath, IDPointer, ValuePointer string
	// Correlation applies only to successful payloads, never to a denied status.
	ActorPointer                                string
	Fields                                      map[string]string
	AttemptPointer, AttemptHeader, FinalPointer string
	AttemptState                                string
	// Projection of a field across a complete JSON array of records.
	Column map[string]string
	// Only a complete, unpaged collection may establish set equality.
	Unpaged bool
}

type session struct {
	actor, subject, role string
	headers              http.Header
	flags                map[string]bool
}

type httpRun struct {
	*attempt
	request     exchange
	sessions    map[string]*session
	seenCookies map[string]bool
	attempts    map[string]string
	values      scenario.Results
	fixtures    map[string]map[string]any
}

func media(h http.Header) string {
	if len(h.Values("Content-Type")) != 1 {
		return ""
	}
	m, _, err := mime.ParseMediaType(h.Get("Content-Type"))
	if err != nil {
		return ""
	}
	switch m {
	case "application/json", "text/html", "text/csv":
		return m
	}
	return ""
}

func request(ctx context.Context, send exchange, method, path string, h http.Header, args map[string]any) (probe.Response, outcome) {
	q := probe.Request{Method: method, Path: path, Header: h.Clone()}
	if q.Header == nil {
		q.Header = http.Header{}
	}
	if len(args) > 0 {
		if method == "GET" || method == "HEAD" || method == "OPTIONS" {
			query := url.Values{}
			for k, v := range args {
				switch v.(type) {
				case string, bool, json.Number:
					query.Set(k, fmt.Sprint(v))
				default:
					return probe.Response{}, gap("unsupported")
				}
			}
			q.Path += "?" + query.Encode()
		} else {
			b, err := json.Marshal(args)
			if err != nil {
				return probe.Response{}, invalid("contract_drift")
			}
			q.Body = b
			q.Header.Set("Content-Type", "application/json")
		}
	}
	resp, err := send(ctx, q)
	if err != nil || ctx.Err() != nil {
		return resp, gap("environment_error")
	}
	if resp.Incomplete || resp.Status == 206 || resp.Header.Get("Content-Range") != "" || resp.Header.Get("Link") != "" || resp.Header.Get("X-Next-Page") != "" {
		return resp, gap("limit_reached")
	}
	return resp, outcome{}
}

func (a *attempt) ready(ctx context.Context, send exchange, path string) outcome {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	// Readiness can be protected. A challenge only proves the server is up.
	for {
		res, f := request(ctx, send, "GET", path, nil, nil)
		if f.code == "" && (res.Status >= 200 && res.Status < 300 || res.Status == 401 || res.Status == 403) {
			return outcome{}
		}
		select {
		case <-ctx.Done():
			return gap("environment_error")
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func jsonField(r probe.Response, p string) any {
	v, err := scenario.JSONPointer(r.Body, p)
	if err != nil || !v.Present {
		return nil
	}
	return v.Data
}

func (h *httpRun) login(ctx context.Context, role, actor, subject string) (*session, outcome) {
	cred, ok := h.Recipe.Roles[role]
	if !ok || cred.Anonymous || cred.Path == "" || cred.RolePointer == "" && cred.SubjectPointer == "" {
		return nil, gap("auth_expired")
	}
	s := &session{role: role, actor: actor, headers: cred.Header.Clone(), flags: map[string]bool{}}
	if s.headers == nil {
		s.headers = http.Header{}
	}
	if cred.Login != "" {
		if subject == "" || cred.LoginField == "" || cred.Cookie == "" || s.headers.Get("Cookie") != "" {
			return nil, invalid("fixture_error")
		}
		resp, f := request(ctx, h.request, "POST", cred.Login, s.headers, map[string]any{cred.LoginField: subject})
		if f.code != "" {
			return nil, f
		}
		if resp.Status < 200 || resp.Status >= 300 {
			return nil, gap("auth_expired")
		}
		cookies := (&http.Response{Header: resp.Header}).Cookies()
		if len(cookies) != 1 || cookies[0].Name != cred.Cookie || cookies[0].Value == "" || h.seenCookies[cookies[0].Value] {
			return nil, invalid("auth_expired")
		}
		h.seenCookies[cookies[0].Value] = true
		s.headers.Set("Cookie", (&http.Cookie{Name: cred.Cookie, Value: cookies[0].Value}).String())
	}
	resp, f := request(ctx, h.request, "GET", cred.Path, s.headers, nil)
	if f.code != "" {
		return nil, f
	}
	if resp.Status != 200 {
		return nil, gap("auth_expired")
	}
	if media(resp.Header) != "application/json" || cred.RolePointer != "" && jsonField(resp, cred.RolePointer) != role {
		return nil, invalid("auth_expired")
	}
	if cred.SubjectPointer != "" {
		s.subject, _ = jsonField(resp, cred.SubjectPointer).(string)
	}
	if cred.SubjectPointer != "" && s.subject == "" || subject != "" && (s.subject != subject || cred.Login == "") {
		return nil, invalid("fixture_error")
	}
	for name, required := range cred.Flags {
		actual, ok := jsonField(resp, name).(bool)
		if !ok {
			return nil, gap("flag_unknown")
		}
		s.flags[name] = actual
		if actual != required {
			return s, gap("flag_mismatch")
		}
	}
	return s, outcome{}
}

func (h *httpRun) resolve(ctx context.Context, step scenario.Action) (*session, outcome) {
	if s := h.sessions[step.Session]; s != nil {
		return s, outcome{}
	}
	role, subject := h.plan.Principal, ""
	for _, actor := range h.plan.Actors {
		if actor.ID == step.Actor {
			role, subject = actor.Role, actor.Subject
		}
	}
	s, f := h.login(ctx, role, step.Actor, subject)
	if f.code != "" {
		return s, f
	}
	for _, v := range h.sessions {
		if (v.actor == s.actor) != (v.subject == s.subject) {
			return nil, invalid("fixture_error")
		}
	}
	h.sessions[step.Session] = s
	return s, outcome{}
}

func (h *httpRun) seed(ctx context.Context, op registry.Operation, step scenario.Action, s *session, args map[string]any) outcome {
	cfg := h.Recipe.Fixtures
	if cfg == nil || op.Method != "POST" || op.Path == "" || cfg.ID == "" || cfg.Owner == "" || s.subject == "" || len(cfg.Header) == 0 || maps.EqualFunc(cfg.Header, s.headers, slices.Equal[[]string]) {
		return invalid("fixture_error")
	}
	resp, f := request(ctx, h.request, op.Method, op.Path, cfg.Header, args)
	if f.code != "" {
		return f
	}
	id, _ := jsonField(resp, "/"+cfg.ID).(string)
	if resp.Status < 200 || resp.Status >= 300 || media(resp.Header) != "application/json" || id == "" || h.fixtures[id] != nil {
		return invalid("fixture_error")
	}
	row := maps.Clone(args)
	row[cfg.ID] = id
	row[cfg.Owner] = s.subject
	h.fixtures[id] = row
	resp, f = request(ctx, h.request, "GET", op.Path, cfg.Header, nil)
	if f.code != "" {
		return f
	}
	rows, ok := jsonField(resp, "").([]any)
	if !ok || resp.Status != 200 || media(resp.Header) != "application/json" || len(rows) != len(h.fixtures) || len(rows) > h.check.Limits.Rows {
		return invalid("fixture_error")
	}
	seen := map[string]bool{}
	for _, raw := range rows {
		got, ok := raw.(map[string]any)
		key, _ := got[cfg.ID].(string)
		if !ok || seen[key] || h.fixtures[key] == nil {
			return invalid("fixture_error")
		}
		seen[key] = true
		for k, v := range h.fixtures[key] {
			val, exists := got[k]
			if !exists || !reflect.DeepEqual(val, v) {
				return invalid("fixture_error")
			}
		}
	}
	if op.Outputs[cfg.ID] != "string" {
		return invalid("contract_drift")
	}
	h.values[step.ID+"."+cfg.ID] = scenario.Value{Present: true, Data: id}
	return outcome{}
}

func (h *httpRun) correlate(step scenario.Action, s *session, b Binding, resp probe.Response) outcome {
	if resp.Status < 200 || resp.Status >= 300 {
		return outcome{}
	}
	if step.Actor != "" && b.ActorPointer == "" {
		return invalid("binding_mismatch")
	}
	if b.ActorPointer != "" && (s.subject == "" || jsonField(resp, b.ActorPointer) != s.subject) {
		return invalid("binding_mismatch")
	}
	for p, want := range b.Fields {
		if jsonField(resp, p) != want {
			return invalid("binding_mismatch")
		}
	}
	if b.AttemptHeader != "" {
		value, _ := jsonField(resp, b.AttemptPointer).(string)
		if value == "" || len(resp.Header.Values(b.AttemptHeader)) != 1 || value != resp.Header.Get(b.AttemptHeader) {
			return invalid("binding_mismatch")
		}
		for _, old := range h.attempts {
			if old == value {
				return invalid("binding_mismatch")
			}
		}
		if b.FinalPointer != "" && jsonField(resp, b.FinalPointer) != true {
			return gap("not_final")
		}
		h.attempts[step.ID] = value
	}
	if origin := h.Recipe.Independent[step.ID]; origin != "" && b.AttemptPointer != "" {
		got, ok := jsonField(resp, b.AttemptPointer).(string)
		if !ok || got != "" && got != h.attempts[origin] {
			return invalid("binding_mismatch")
		}
		if b.AttemptState != "" && jsonField(resp, b.AttemptState) != (got != "") {
			return invalid("binding_mismatch")
		}
	}
	return outcome{}
}

func (h *httpRun) prerequisites(step scenario.Action, op registry.Operation) outcome {
	for _, key := range h.Recipe.Requires[step.ID] {
		prior, exists := h.results[key]
		if exists && prior.result == "invalid" {
			return invalid("binding_mismatch")
		}
		if !exists || prior.result != "satisfied" {
			return gap("precondition_unconfirmed")
		}
	}
	if origin := h.Recipe.Independent[step.ID]; origin != "" {
		found := false
		for _, prev := range h.plan.Actions {
			if prev.ID == step.ID {
				break
			}
			if prev.Session == step.Session && (prev.Actor != step.Actor || h.ops[prev.Operation].Effect != "read" || h.Recipe.Independent[prev.ID] != origin) {
				return invalid("binding_mismatch")
			}
			if prev.ID == origin && prev.Actor == step.Actor && h.ops[prev.Operation].Effect == "write" && h.attempts[origin] != "" {
				found = true
			}
		}
		if !found || op.Effect != "read" || step.Actor == "" {
			return invalid("binding_mismatch")
		}
	}
	for _, p := range op.Preconditions {
		switch p {
		case "reader_verified", "role_verified", "identity_verified":
		case "complete":
			if !h.Recipe.Operations[op.ID].Unpaged {
				return gap("unsupported")
			}
		case "fixture_verified":
			if len(h.fixtures) == 0 {
				return invalid("fixture_error")
			}
		case "independent":
			if h.Recipe.Independent[step.ID] == "" {
				return invalid("binding_mismatch")
			}
		default:
			return gap("unsupported")
		}
	}
	return outcome{}
}

func (a *attempt) http(ctx context.Context, send exchange) outcome {
	h := httpRun{attempt: a, request: send, sessions: map[string]*session{}, seenCookies: map[string]bool{}, attempts: map[string]string{}, values: scenario.Results{}, fixtures: map[string]map[string]any{}}
	subjects := map[string]bool{}
	for _, actor := range a.plan.Actors {
		if subjects[actor.Subject] {
			return invalid("fixture_error")
		}
		subjects[actor.Subject] = true
	}
	for _, step := range a.plan.Actions {
		op := a.ops[step.Operation]
		b := a.Recipe.Operations[op.ID]
		args, err := h.values.Arguments(step.ID, a.plan, a.Approval)
		f := h.prerequisites(step, op)
		if err != nil {
			f = invalid("fixture_error")
		}
		var s *session
		if f.code == "" {
			s, f = h.resolve(ctx, step)
		}
		if op.Effect == "fixture_write" {
			if f.code != "" {
				return f
			}
			if f = h.seed(ctx, op, step, s, args); f.code != "" {
				return f
			}
			continue
		}
		var resp probe.Response
		if f.code == "" {
			resp, f = request(ctx, send, op.Method, op.Path, s.headers, args)
			if f.code == "" {
				f = h.correlate(step, s, b, resp)
			}
		}
		if f.code == "" {
			for field := range op.Outputs {
				v, err := extract(op, field, b, resp, h.check.Limits.Rows)
				if err == nil {
					h.values[step.ID+"."+field] = v
				}
			}
		}
		for _, v := range a.plan.Assertions {
			id, key, _ := strings.Cut(v.Actual.Ref, ".")
			if id != step.ID {
				continue
			}
			out := f
			if out.code == "" {
				out = h.evaluate(ctx, v, op, key, b, resp)
			}
			out.facts.Status = resp.Status
			out.facts.MediaType = media(resp.Header)
			if s != nil {
				out.facts.Flags = maps.Clone(s.flags)
			}
			out.facts.Parameters = map[string]bool{}
			for k, val := range args {
				if flag, ok := val.(bool); ok {
					out.facts.Parameters[k] = flag
				}
			}
			a.results[v.ID] = out
		}
	}
	return outcome{}
}
