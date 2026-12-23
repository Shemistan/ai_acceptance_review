package scenario

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Shemistan/taskcheck/internal/registry"
)

func orders(t *testing.T) (registry.Approval, Scenario, Context) {
	t.Helper()
	data, err := os.ReadFile("../../testdata/discovery/orders.yaml")
	if err != nil {
		t.Fatal(err)
	}
	svc, err := registry.Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	a := registry.Approval{Service: svc, Digest: svc.Digest()}
	s := Scenario{ID: "visibility", Subject: "main", Service: "orders", Units: []string{"api"}, Check: "orders-http", Principal: "reader", Fixture: "empty-tenant", Actors: []Actor{}, Sessions: []Session{}}
	ctx := Context{Allowed: []string{s.Check}, Requirements: map[string]Requirement{}}
	s.Actions = []Action{
		{ID: "a", Operation: "seed-order", Args: map[string]any{"state": "active"}},
		{ID: "b", Operation: "seed-order", Args: map[string]any{"state": "archived"}},
	}
	for i, id := range []string{"j0", "j1", "c0", "c1"} {
		op, surface := "list-orders", "http_json"
		if i >= 2 {
			op, surface = "export-orders", "http_csv"
		}
		args := map[string]any{}
		expected := []Ref{{"a.id"}}
		if i%2 == 1 {
			args["include_archived"] = true
			expected = append(expected, Ref{"b.id"})
		}
		s.Actions = append(s.Actions, Action{ID: id, Operation: op, Args: args})
		criterion := fmt.Sprintf("AC-%02d", i+1)
		s.Assertions = append(s.Assertions, Assertion{ID: id, Obligation: id, Criterion: criterion, Surface: surface, Preconditions: []string{"reader_verified", "complete"}, Actual: Ref{id + ".ids"}, Expected: expected, Comparator: "id_set_equal_v1", Version: 1, Sources: []string{"ticket"}})
		ctx.Requirements[id] = Requirement{Criterion: criterion, Effect: "collection", Sources: []string{"ticket"}}
	}
	return a, s, ctx
}

func TestT82_OrdersAndDigest(t *testing.T) {
	a, s, ctx := orders(t)
	p, err := Compile(a, s, ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Actions) != 6 || len(p.Assertions) != 4 || len(p.Actions[2].Args) != 0 || len(p.Actions[4].Args) != 0 {
		t.Fatal(p)
	}
	s.Actions[0], s.Actions[1] = s.Actions[1], s.Actions[0]
	swapped, err := Compile(a, s, ctx)
	if err != nil || swapped.Digest == p.Digest {
		t.Fatal(err, swapped)
	}
	s.Actions[3].Args["limit"] = 10
	s.Actions[3].Args["after"] = Ref{"a.id"}
	before, err := Compile(a, s, ctx)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(s)
	reordered := bytes.Replace(data, []byte(`"include_archived":true,"limit":10`), []byte(`"limit":10,"include_archived":true`), 1)
	if bytes.Equal(data, reordered) {
		t.Fatal("fixture did not change")
	}
	v, err := Decode(reordered)
	if err != nil {
		t.Fatal(err)
	}
	after, err := Compile(a, v, ctx)
	if err != nil || before.Digest != after.Digest {
		t.Fatal(err, after)
	}
	for _, bad := range [][]byte{
		bytes.Replace(data, []byte(`"limit":10`), []byte(`"limit":8,"limit":10`), 1),
		bytes.Replace(data, []byte(`"step_id"`), []byte(`"bad_key"`), 1),
		bytes.Replace(data, []byte(`"expected":[{"ref":"a.id"}],`), nil, 1),
	} {
		if _, err = Decode(bad); err == nil {
			t.Fatal("accepted malformed plan")
		}
	}
}
func TestT82_Reject(t *testing.T) {
	for name, change := range map[string]func(*Scenario){
		"future":            func(s *Scenario) { s.Actions[2].Args["after"] = Ref{"future.id"}; s.Actions[3].ID = "future" },
		"wrong type":        func(s *Scenario) { s.Actions[2].Args["include_archived"] = "false" },
		"unknown operation": func(s *Scenario) { s.Actions[2].Operation = "missing" },
		"rows":              func(s *Scenario) { s.Actions[2].Args["limit"] = 101 },
		"steps": func(s *Scenario) {
			s.Actions = append(s.Actions, Action{ID: "last", Operation: "export-orders", Args: map[string]any{}})
		},
		"duplicate":     func(s *Scenario) { s.Actions[1].ID = "a" },
		"self":          func(s *Scenario) { s.Assertions[0].Expected = Ref{"j0.ids"} },
		"weak":          func(s *Scenario) { s.Assertions[0].Expected = 1; s.Assertions[0].Comparator = "size_v1" },
		"role":          func(s *Scenario) { s.Principal = "admin" },
		"preconditions": func(s *Scenario) { s.Assertions[0].Preconditions = []string{} },
		"provenance":    func(s *Scenario) { s.Actions[2].Args["after"] = "untrusted" },
		"extra":         func(s *Scenario) { s.Actions[2].Args["url"] = "https://invalid.example" },
		"source":        func(s *Scenario) { s.Assertions[0].Sources = []string{"other"} },
		"order":         func(s *Scenario) { s.Actions[0], s.Actions[5] = s.Actions[5], s.Actions[0] },
	} {
		t.Run(name, func(t *testing.T) {
			a, s, ctx := orders(t)
			change(&s)
			if _, err := Compile(a, s, ctx); err == nil {
				t.Fatal("accepted")
			}
		})
	}
}
func TestT82_TicketThreshold(t *testing.T) {
	a, s, ctx := orders(t)
	digest := a.Digest
	for _, n := range []int64{10, 21} {
		points, err := Boundary(n)
		if err != nil || points != [3]int64{n - 1, n, n + 1} {
			t.Fatal(points, err)
		}
		s.Actions = nil
		s.Assertions = nil
		for i, v := range points {
			id := fmt.Sprintf("point-%d", i)
			s.Actions = append(s.Actions, Action{ID: id, Operation: "list-orders", Args: map[string]any{"limit": v}})
			s.Assertions = append(s.Assertions, Assertion{ID: id, Criterion: "AC-01", Obligation: id, Surface: "http_json", Preconditions: []string{"reader_verified", "complete"}, Actual: Ref{id + ".accepted"}, Expected: v <= n, Comparator: "equal_v1", Version: 1, Sources: []string{"ticket"}})
			ctx.Requirements[id] = Requirement{Criterion: "AC-01", Effect: "value", Sources: []string{"ticket"}}
			for _, cmp := range []string{"lt_v1", "lte_v1"} {
				result, err := Compare(cmp, "integer", Value{Present: true, Data: v}, n)
				if err != nil || result.Match != (v < n || v == n && cmp == "lte_v1") {
					t.Fatal(v, result, err)
				}
			}
		}
		p, err := Compile(a, s, ctx)
		if err != nil || p.RegistryDigest != digest || p.Assertions[2].Expected != false {
			t.Fatal(err, p)
		}
	}
}
func TestT82_NullAndExactValues(t *testing.T) {
	raw := []byte(`{"a/b":[null,"",[],false,0,1.00000000000000000001]}`)
	for i := 0; i < 6; i++ {
		v, err := JSONPointer(raw, fmt.Sprintf("/a~1b/%d", i))
		if err != nil || !v.Present || (v.Data == nil) != (i == 0) {
			t.Fatal(i, v, err)
		}
	}
	missing, err := JSONPointer(raw, "/missing")
	if err != nil || missing.Present {
		t.Fatal(err, missing)
	}
	v, _ := JSONPointer(raw, "/a~1b/5")
	if r, err := Compare("gt_v1", "number", v, json.Number("1")); err != nil || !r.Match {
		t.Fatal(r, err)
	}
	if _, err := Compare("gt_v1", "number", v, "1"); err == nil {
		t.Fatal("string parsed as number")
	}
	null, _ := JSONPointer(raw, "/a~1b/0")
	if r, err := Compare("absent_v1", "null", null, nil); err != nil || r.Match {
		t.Fatal(r, err)
	}
}
func TestT82_CollectionComparison(t *testing.T) {
	actual := Value{Present: true, Data: []string{"a", "b", "b"}}
	for _, cmp := range []string{"list_equal_v1", "id_set_equal_v1", "multiset_equal_v1"} {
		r, err := Compare(cmp, "array<string>", actual, []string{"b", "a"})
		if err != nil || r.Match != (cmp == "id_set_equal_v1") {
			t.Fatal(cmp, r, err)
		}
	}
	r, err := Compare("id_set_equal_v1", "array<string>", actual, []string{"a", "c"})
	if err != nil || r.Match || !slices.Equal(r.Extra, []string{"b"}) || !slices.Equal(r.Missing, []string{"c"}) {
		t.Fatal(r, err)
	}
	actual.Truncated = true
	if _, err = Compare("id_set_equal_v1", "array<string>", actual, []string{"a", "b"}); err == nil {
		t.Fatal("incomplete")
	}
}

func TestT34_PhoneDigits(t *testing.T) {
	for _, v := range [][]string{{"note: +1 (202) 555-0146!"}, {"+1 (202) 555-0147"}, {"+1202", "5550146"}} {
		r, err := Compare("phone_digits_v1", "array<string>", Value{Present: true, Data: v}, "+12025550146")
		if err != nil || r.Match != strings.HasPrefix(v[0], "note") {
			t.Fatal(v, r, err)
		}
	}
}

func TestT82_ActorsAndShortAction(t *testing.T) {
	a, s, ctx := orders(t)
	s.Principal = ""
	s.Actors = []Actor{{"actor", "reader", "user"}}
	s.Sessions = []Session{{"session", "actor", "synthetic-reader"}}
	for i := range s.Actions {
		s.Actions[i].Actor = "actor"
		s.Actions[i].Session = "session"
	}
	for i := range s.Assertions {
		s.Assertions[i].Actor = "actor"
		s.Assertions[i].Session = "session"
	}
	if _, err := Compile(a, s, ctx); err != nil {
		t.Fatal(err)
	}
	s.Actions[3].Session = ""
	if _, err := Compile(a, s, ctx); err == nil {
		t.Fatal("inherited session")
	}

	a, s, ctx = orders(t)
	s.Actions = s.Actions[:3]
	s.Assertions = s.Assertions[:1]
	s.Assertions[0].Actual = Ref{"list-orders.ids"}
	if err := json.Unmarshal([]byte(`"list-orders"`), &s.Actions[2]); err != nil {
		t.Fatal(err)
	}
	if _, err := Compile(a, s, ctx); err != nil {
		t.Fatal(err)
	}
	s.Actions = append(s.Actions, Action{ID: "again", Operation: "list-orders", Args: map[string]any{}})
	if _, err := Compile(a, s, ctx); err == nil {
		t.Fatal("repeated short action")
	}
}
