package scenario

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/Shemistan/taskcheck/internal/registry"
)

func TestT82_ResolveAndEvaluate(t *testing.T) {
	a, s, ctx := orders(t)
	s.Actions[3].Args["after"] = Ref{"a.id"}
	p, err := Compile(a, s, ctx)
	if err != nil {
		t.Fatal(err)
	}
	results := Results{"a.id": {Present: true, Data: "first"}, "b.id": {Present: true, Data: "second"}}
	args, err := results.Arguments("j0", p, a)
	if err != nil || len(args) != 0 {
		t.Fatal(err, args)
	}
	args, err = results.Arguments("j1", p, a)
	if err != nil || args["after"] != "first" || args["include_archived"] != true {
		t.Fatal(err, args)
	}
	for i, v := range p.Assertions {
		expected, err := results.Resolve(v.Expected)
		if err != nil {
			t.Fatal(err)
		}
		op := a.Service.Checks[0].Operations[1+i/2]
		response := Response{Body: []byte(`{"ids":["first"]}`)}
		if i == 1 {
			response.Body = []byte(`{"ids":["second","first"]}`)
		}
		if i >= 2 {
			response.Body = []byte("order_id\nfirst\nsecond\n")
		}
		got, err := Evaluate(op, "ids", response, 100, ctx.Requirements[v.Obligation], v.Comparator, expected)
		if err != nil || got.Match != (i != 2) || i == 2 && !slices.Equal(got.Extra, []string{"second"}) {
			t.Fatal(v.ID, got, err)
		}
	}
	delete(results, "a.id")
	if _, err = results.Arguments("j1", p, a); err == nil {
		t.Fatal("missing result")
	}
	p.Actions[3].Args["include_archived"] = false
	if _, err = results.Arguments("j1", p, a); err == nil {
		t.Fatal("modified plan")
	}
}
func TestT34_CSVColumnAndKey(t *testing.T) {
	op := registry.Operation{Surface: "http_csv", Outputs: map[string]string{"phone": "string", "notes": "array<string>"}, Extract: map[string]string{"phone": "id/phone", "notes": "note"}}
	r := Response{Delimiter: ';', RowKey: "b", Body: []byte("id;phone;note\na;123;other\nb;+1 (202) 555-0146;\"a;b\"\n")}
	v, err := Extract(op, "phone", r, 2)
	if err != nil || v.Data != "+1 (202) 555-0146" {
		t.Fatal(err, v)
	}
	v, err = Extract(op, "notes", r, 2)
	if err != nil || !slices.Equal(v.Data.([]string), []string{"other", "a;b"}) {
		t.Fatal(err, v)
	}
	if _, err = Extract(op, "phone", r, 1); err == nil {
		t.Fatal("truncated")
	}
	r.Body = append(r.Body, []byte("b;other;text\n")...)
	if _, err = Extract(op, "phone", r, 3); err == nil {
		t.Fatal("ambiguous key")
	}
}
func TestT83_PublicInterfaceAndMockUI(t *testing.T) {
	op := registry.Operation{Effect: "read", Surface: "http_json", Outputs: map[string]string{"status": "integer", "type": "string", "visible": "boolean"}, Extract: map[string]string{"status": "$status", "type": "header:Content-Type", "visible": "/visible"}, Comparators: []string{"equal_v1"}}
	r := Response{Body: []byte(`{"visible":true}`), Status: 200, Headers: http.Header{"Content-Type": {"application/json"}}}
	for name, want := range map[string]any{"status": 200, "type": "application/json", "visible": true} {
		got, err := Evaluate(op, name, r, 10, Requirement{Effect: "value"}, "equal_v1", want)
		if err != nil || !got.Match {
			t.Fatal(got, err)
		}
	}
	op.Surface = "native"
	if _, err := Evaluate(op, "visible", r, 10, Requirement{Effect: "value"}, "equal_v1", true); err == nil || !strings.Contains(err.Error(), "unsupported") {
		t.Fatal(err)
	}
	op.Surface = "browser"
	op.Extract["visible"] = "saved"
	r.Elements = map[string]any{"saved": true}
	r.MockUI = true
	if _, err := Evaluate(op, "visible", r, 10, Requirement{Effect: "state_change"}, "equal_v1", true); err == nil {
		t.Fatal("mocked persistence")
	}
}
