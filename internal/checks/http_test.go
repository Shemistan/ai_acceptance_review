package checks

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/Shemistan/taskcheck/internal/registry"
	"github.com/Shemistan/taskcheck/internal/scenario"
)

type directory struct {
	name, role, privileged, header, identity, roleField, page, api, csv, key, id, phone, number, selector string
	delimiter                                                                                             rune
}

var contacts = directory{"contacts", "viewer", "authorized", "Cookie", "/me", "role", "/contacts/A", "/api/contacts/A", "/contacts.csv", "id", "A", "phone", "+12025550146", "#phone", ','}
var members = directory{"members", "guest", "manager", "X-Group", "/identity", "group", "/club/M7", "/directory/M7", "/roster", "member_key", "M7", "cell", "+12025550198", "p", ';'}

func (d directory) catalog() *catalog {
	c := newCatalog(d.name, d.role)
	id, value := d.key, d.phone
	if d.header != "Cookie" {
		id, value = "key", "mobile"
	}
	for _, role := range []string{d.role, d.privileged} {
		v := role
		if d.header == "Cookie" {
			v = "role=" + role
		}
		c.service.Roles[role] = "session"
		c.recipe.Roles[role] = Identity{Header: http.Header{d.header: {v}}, Path: d.identity, RolePointer: "/" + d.roleField}
	}
	for _, o := range []struct{ id, surface, path, selector, criterion string }{
		{"html", "http_html", d.page, d.selector, "AC-01"}, {"api", "http_json", d.api, "/" + value, "AC-01"}, {"export", "http_csv", d.csv, d.key + "/" + d.phone, "AC-02"},
	} {
		c.op(o.id, o.surface, o.path, map[string]string{"value": "string"}, map[string]string{"value": o.selector}, "phone_digits_v1")
		c.recipe.Operations[o.id] = Binding{Delimiter: d.delimiter, RowKey: d.id, VerifyRole: d.privileged, VerifyPath: d.api, IDPointer: "/" + id, ValuePointer: "/" + value, Unpaged: true}
		c.step(o.id, o.id, nil)
		c.assert(o.id, o.criterion, o.id+".value", "phone_digits_v1", "absence", d.number)
	}
	return c
}

func directoryHandler(csv func() string, identity, api string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		role := strings.TrimPrefix(r.Header.Get("Cookie"), "role=")
		switch r.URL.Path {
		case "/me":
			if role == "viewer" && identity != "" {
				fmt.Fprint(w, identity)
			} else {
				fmt.Fprintf(w, `{"role":%q}`, role)
			}
		case contacts.api:
			phone := api
			if role == "authorized" {
				phone = contacts.number
			}
			fmt.Fprintf(w, `{"id":"A","phone":%q}`, phone)
		case contacts.page:
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<!doctype html><html lang="ru"><meta charset="utf-8"><title>Клиент</title><h1>Клиент A</h1><span id="phone">***</span></html>`)
		case contacts.csv:
			w.Header().Set("Content-Type", "text/csv")
			fmt.Fprint(w, csv())
		default:
			w.WriteHeader(404)
		}
	}
}
func TestT34_T59_CSVScopeAndPrivacy(t *testing.T) {
	for _, tc := range []struct{ body, result string }{
		{"A,+1 (202) 555-0146,n", "violated"},
		{"A,***,n\nB,***,\"extra, call +1 (202) 555-0146 today\"", "violated"},
		{"B,***,call +12025550146 now", "violated"},
		{"A,***,+12025550147", "satisfied"},
		{"A,***,+120255501460", "satisfied"},
		{"A,12025,550146", "satisfied"},
		{"B,***,masked", "not_observed"},
		{"", "not_observed"},
		{"A,***,\"unterminated", "not_observed"},
	} {
		r, _ := double(t, directoryHandler(func() string { return "id,phone,note\n" + tc.body }, "", "***"))
		obs := run(t, r, contacts.catalog())
		results(t, obs, "satisfied", "satisfied", tc.result)
		for _, o := range obs {
			raw, err := r.Store.Get(t.Context(), o.Evidence[0][2:]+".json")
			if err != nil || strings.Contains(string(raw), "555") || strings.Contains(string(raw), "Cookie") || strings.Contains(string(raw), "role=") {
				t.Fatal("private artifact", err)
			}
		}
	}
}

func TestT42_T50_RepeatedIndependentSurfaces(t *testing.T) {
	calls := 0
	r, e := double(t, directoryHandler(func() string {
		calls++
		if calls == 1 {
			return "id,phone\nA," + contacts.number
		}
		return "id,phone\nA,***"
	}, "", contacts.number))
	p := contacts.catalog().compile(t, &r)
	env := environment(p)
	env.Attempts = 2
	obs, ev := r.Run(t.Context(), p, env)
	results(t, obs, "satisfied", "violated", "violated", "satisfied", "violated", "satisfied")
	if !obs[2].Unstable || !obs[5].Unstable || obs[0].Unstable || obs[0].Attempt == obs[3].Attempt || len(ev) != 6 || len(e.jobs) != 2 {
		t.Fatal("lost attempt")
	}
	e.handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) })
	env.Attempts = 1
	obs, _ = r.Run(t.Context(), p, env)
	results(t, obs, "not_observed", "not_observed", "not_observed")
}

func TestT55_FlagProof(t *testing.T) {
	for identity, want := range map[string]string{`{"role":"other"}`: "invalid", `{"role":"viewer"}`: "not_observed", `{"role":"viewer","masking":false}`: "not_observed", `{"role":"viewer","masking":true}`: "satisfied"} {
		r, _ := double(t, directoryHandler(func() string { return "id,phone\nA,***" }, identity, "***"))
		c := contacts.catalog()
		id := c.recipe.Roles["viewer"]
		id.Flags = map[string]bool{"/masking": true}
		c.recipe.Roles["viewer"] = id
		obs := run(t, r, c)
		results(t, obs, want, want, want)
		if want == "satisfied" && !obs[2].Actual.Flags["/masking"] {
			t.Fatal(obs)
		}
	}
}

func TestT60_BadComparator(t *testing.T) {
	r, _ := double(t, directoryHandler(func() string { return "id,phone\nA,***" }, "", "***"))
	r.compare = func(cmp, typ string, v scenario.Value, w any) (scenario.Comparison, error) {
		if typ == "array<string>" {
			return scenario.Comparison{Match: true}, nil
		}
		return scenario.Compare(cmp, typ, v, w)
	}
	results(t, run(t, r, contacts.catalog()), "satisfied", "satisfied", "invalid")
	r, _ = double(t, directoryHandler(func() string { return "id,phone\nA," + contacts.number }, "", contacts.number))
	p := contacts.catalog().compile(t, &r)
	env := environment(p)
	env.Controls = []Control{control(p, map[string]string{"export": "satisfied"})}
	obs, _ := r.Run(t.Context(), p, env)
	results(t, obs, "satisfied", "violated", "violated", "satisfied", "violated", "invalid")
}

func TestT67_StatusAndNull(t *testing.T) {
	c := newCatalog("files", "viewer")
	c.recipe.Roles["viewer"] = Identity{Path: "/me", RolePointer: "/role"}
	c.op("get", "http_json", "/file", map[string]string{"status": "integer", "present": "string", "missing": "string", "empty": "null"}, map[string]string{"status": "$status", "present": "/value", "missing": "/missing", "empty": "/value"}, "absent_v1", "equal_v1")
	c.step("get", "get", nil)
	c.assert("status", "deny", "get.status", "equal_v1", "value", 403)
	c.assert("present", "field", "get.present", "absent_v1", "absence", nil)
	c.assert("missing", "field", "get.missing", "absent_v1", "absence", nil)
	c.assert("empty", "field", "get.empty", "equal_v1", "value", nil)
	for _, login := range []bool{true, false} {
		r, _ := double(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !login {
				w.WriteHeader(401)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"role":"viewer","value":null}`)
		}))
		obs := run(t, r, c)
		if login {
			results(t, obs, "violated", "violated", "satisfied", "satisfied")
		} else {
			results(t, obs, "not_observed", "not_observed", "not_observed", "not_observed")
		}
	}
}

func orders() *catalog {
	c := newCatalog("orders", "reader")
	c.recipe.Roles["reader"] = Identity{Header: http.Header{"X-Role": {"reader"}}, Path: "/me", RolePointer: "/role", SubjectPointer: "/id"}
	c.recipe.Fixtures = &Fixtures{Header: http.Header{"X-Role": {"fixture"}}, ID: "id", Owner: "owner"}
	op := c.op("seed", "fixture", "/fixtures/orders", map[string]string{"id": "string"}, nil)
	op.Effect, op.Method = "fixture_write", "POST"
	op.Inputs["state"] = registry.Input{Type: "string", Required: true, Enum: []string{"active", "archived"}}
	c.step("a", "seed", map[string]any{"state": "active"})
	c.step("b", "seed", map[string]any{"state": "archived"})
	for i, id := range []string{"json", "csv"} {
		path, sel := "/orders", "/id"
		if i > 0 {
			path, sel = "/orders.csv", "id"
		}
		op = c.op(id, "http_"+id, path, map[string]string{"ids": "array<string>"}, map[string]string{"ids": sel}, "id_set_equal_v1")
		op.Inputs["include_archived"] = registry.Input{Type: "boolean"}
		op.Preconditions = []string{"reader_verified", "complete", "fixture_verified"}
		c.recipe.Operations[id] = Binding{Unpaged: true, Column: map[string]string{"ids": "id"}}
		for j := 0; j < 2; j++ {
			name := fmt.Sprintf("%s%d", id, j)
			args := map[string]any{}
			want := []scenario.Ref{{Ref: "a.id"}}
			if j > 0 {
				args["include_archived"] = true
				want = append(want, scenario.Ref{Ref: "b.id"})
			}
			c.step(name, id, args)
			c.assert(name, fmt.Sprintf("AC-%02d", 2*i+j+1), name+".ids", "id_set_equal_v1", "collection", want)
		}
	}
	return c
}
func TestT57_T69_SetNotCount(t *testing.T) {
	var queries []string
	var rows []map[string]string
	serial := 0
	r, _ := double(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/me":
			if r.Header.Get("X-Role") != "reader" {
				t.Fatal("role")
			}
			fmt.Fprint(w, `{"role":"reader","id":"owner"}`)
		case "/fixtures/orders":
			if r.Header.Get("X-Role") != "fixture" {
				t.Fatal("leaked grant")
			}
			if r.Method == "POST" {
				var row map[string]string
				if json.NewDecoder(r.Body).Decode(&row) != nil {
					t.Fatal("seed")
				}
				serial++
				row["id"], row["owner"] = fmt.Sprint("o", serial), "owner"
				rows = append(rows, row)
				json.NewEncoder(w).Encode(row)
			} else {
				json.NewEncoder(w).Encode(rows)
			}
		default:
			queries = append(queries, r.URL.RawQuery)
			got := rows
			if r.URL.RawQuery == "" {
				got = rows[1:]
			}
			if r.URL.Path == "/orders" {
				json.NewEncoder(w).Encode(got)
				return
			}
			w.Header().Set("Content-Type", "text/csv")
			fmt.Fprintln(w, "id")
			for _, row := range got {
				fmt.Fprintln(w, row["id"])
			}
		}
	}))
	for range 2 {
		rows = nil
		obs := run(t, r, orders())
		results(t, obs, "violated", "satisfied", "violated", "satisfied")
		if !slices.Equal(obs[0].Actual.Missing, []string{"a.id"}) || !slices.Equal(obs[0].Actual.Extra, []string{"b.id"}) {
			t.Fatal(obs)
		}
	}
	if !slices.Equal(queries, []string{"", "include_archived=true", "", "include_archived=true", "", "include_archived=true", "", "include_archived=true"}) {
		t.Fatal(queries)
	}
}

func TestT45_AlternateDirectory(t *testing.T) {
	for _, tc := range []struct{ row, result string }{{"M7;" + members.number, "violated"}, {"M7;•••", "satisfied"}, {"", "not_observed"}} {
		r, _ := double(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			role := r.Header.Get("X-Group")
			if r.Header.Get("Cookie") != "" || role != "manager" && role != "guest" {
				t.Fatal("wrong authentication method")
			}
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/identity":
				fmt.Fprintf(w, `{"group":%q}`, role)
			case "/directory/M7":
				phone := "•••"
				if role == "manager" {
					phone = members.number
				}
				fmt.Fprintf(w, `{"key":"M7","mobile":%q}`, phone)
			case "/club/M7":
				w.Header().Set("Content-Type", "text/html")
				fmt.Fprint(w, "<p>•••</p>")
			case "/roster":
				w.Header().Set("Content-Type", "text/csv")
				fmt.Fprintln(w, "member_key;cell")
				fmt.Fprintln(w, tc.row)
			default:
				t.Fatal(r.URL)
			}
		}))
		results(t, run(t, r, members.catalog()), "satisfied", "satisfied", tc.result)
	}
}

func (d directory) authorized() *catalog {
	c := d.catalog()
	c.plan.Principal = d.privileged
	for i := range c.service.Checks[0].Operations {
		c.service.Checks[0].Operations[i].Roles = []string{d.privileged}
	}
	for id, req := range c.context.Requirements {
		req.Effect = "membership"
		c.context.Requirements[id] = req
	}
	return c
}

func TestT21_SeparateAuthorizedSession(t *testing.T) {
	c := contacts.authorized()
	r, _ := double(t, directoryHandler(func() string { return "id,phone\nA,***\nB," + contacts.number }, "", "***"))
	// A matching value in somebody else's row cannot satisfy authorized access.
	obs := run(t, r, c)
	results(t, obs, "violated", "satisfied", "violated")
}
