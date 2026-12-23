package checks

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/Shemistan/taskcheck/internal/checks/probe"
	"github.com/Shemistan/taskcheck/internal/registry"
	"github.com/Shemistan/taskcheck/internal/scenario"
)

type compareFunc func(string, string, scenario.Value, any) (scenario.Comparison, error)

func extract(op registry.Operation, key string, b Binding, r probe.Response, limit int) (scenario.Value, error) {
	sel := op.Extract[key]
	response := scenario.Response{Status: r.Status, Headers: r.Header, Body: r.Body, Delimiter: b.Delimiter, RowKey: b.RowKey, Incomplete: r.Incomplete}
	if sel != "$status" && !strings.HasPrefix(sel, "header:") {
		if r.Status < 200 || r.Status >= 300 || r.Incomplete || media(r.Header) != map[string]string{"http_json": "application/json", "http_csv": "text/csv", "http_html": "text/html"}[op.Surface] {
			return scenario.Value{}, errors.New("unavailable payload")
		}
		if op.Surface == "http_html" {
			text, err := htmlText(r.Body, sel)
			if err != nil {
				return scenario.Value{}, err
			}
			response.Elements = map[string]any{sel: text}
		}
		if column, ok := b.Column[key]; ok && op.Surface == "http_json" {
			if sel != "/"+column {
				return scenario.Value{}, errors.New("column not bound to selector")
			}
			rows, ok := jsonField(r, "").([]any)
			if !ok || len(rows) > limit {
				return scenario.Value{}, errors.New("invalid or incomplete rows")
			}
			out := make([]string, len(rows))
			for i, row := range rows {
				obj, _ := row.(map[string]any)
				id, ok := obj[column].(string)
				if !ok || id == "" {
					return scenario.Value{}, errors.New("invalid key")
				}
				out[i] = id
			}
			return scenario.Value{Present: true, Data: out}, nil
		}
	}
	return scenario.Extract(op, key, response, limit)
}

// Restricted HTML selectors: one tag or #id, with nested text. Ambiguous
// markup provides no evidence. No scripts or expressions are evaluated.
func htmlText(body []byte, sel string) (string, error) {
	d := xml.NewDecoder(bytes.NewReader(body))
	d.Strict = false
	d.AutoClose = xml.HTMLAutoClose
	d.Entity = xml.HTMLEntity
	depth, count := 0, 0
	var text strings.Builder
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		switch x := tok.(type) {
		case xml.StartElement:
			match := x.Name.Local == sel
			for _, attr := range x.Attr {
				if attr.Name.Local == "id" && "#"+attr.Value == sel {
					match = true
				}
			}
			if match {
				count++
			}
			if depth > 0 || match {
				depth++
			}
		case xml.EndElement:
			if depth > 0 {
				depth--
			}
		case xml.CharData:
			if depth > 0 {
				text.Write(x)
			}
		}
	}
	if count != 1 || depth != 0 {
		return "", errors.New("ambiguous selector")
	}
	return text.String(), nil
}

// Keep fields separate, including notes on rows other than the target.
func csvFields(data []byte, delimiter rune, selector, rowID string, limit int) ([]string, bool, error) {
	key, column, ok := strings.Cut(selector, "/")
	if !ok || rowID == "" {
		return nil, false, errors.New("missing row binding")
	}
	d := csv.NewReader(bytes.NewReader(data))
	if delimiter != 0 {
		d.Comma = delimiter
	}
	header, err := d.Read()
	if err != nil {
		return nil, false, err
	}
	seen := map[string]bool{}
	for _, name := range header {
		if seen[name] || name == "" {
			return nil, false, errors.New("invalid header")
		}
		seen[name] = true
	}
	index := slices.Index(header, key)
	if index < 0 || !seen[column] {
		return nil, false, errors.New("missing column")
	}
	var fields []string
	found := false
	for n := 0; ; n++ {
		row, err := d.Read()
		if err == io.EOF {
			break
		}
		if err != nil || n >= limit {
			return nil, false, errors.New("incomplete CSV")
		}
		if row[index] == rowID {
			if found {
				return nil, false, errors.New("duplicate row")
			}
			found = true
		}
		fields = append(fields, row...)
	}
	return fields, found, nil
}

func (h *httpRun) evaluate(ctx context.Context, v scenario.Assertion, op registry.Operation, key string, b Binding, r probe.Response) outcome {
	expected, err := h.values.Resolve(v.Expected)
	if err != nil {
		return invalid("fixture_error")
	}
	actual, valid := h.values[v.Actual.Ref]
	effect := h.Context.Requirements[v.Obligation].Effect
	if effect == "state_change" && h.Recipe.Independent[strings.SplitN(v.Actual.Ref, ".", 2)[0]] == "" {
		return invalid("binding_mismatch")
	}
	if !valid {
		return gap("contract_drift")
	}
	if strings.HasPrefix(op.Outputs[key], "array<") && !b.Unpaged {
		return gap("limit_reached")
	}
	if v.Comparator == "phone_digits_v1" {
		if expected == "$fixture" {
			expected = b.FixtureValue
		}
		phone, ok := expected.(string)
		if !ok || phone == "" || b.RowKey == "" || b.VerifyRole == "" || b.VerifyPath == "" || b.IDPointer == "" || b.ValuePointer == "" {
			return invalid("fixture_error")
		}
		auth, f := h.login(ctx, b.VerifyRole, "", "")
		if f.code != "" {
			return f
		}
		proof, f := request(ctx, h.request, "GET", b.VerifyPath, auth.headers, nil)
		if f.code != "" {
			return f
		}
		if proof.Status != 200 || media(proof.Header) != "application/json" || jsonField(proof, b.IDPointer) != b.RowKey || jsonField(proof, b.ValuePointer) != phone {
			return invalid("fixture_error")
		}
		if op.Surface == "http_json" && jsonField(r, b.IDPointer) != b.RowKey {
			return invalid("fixture_error")
		}
		target := actual.Present
		typ := op.Outputs[key]
		if op.Surface == "http_csv" {
			if !b.Unpaged {
				return gap("limit_reached")
			}
			fields, found, err := csvFields(r.Body, b.Delimiter, op.Extract[key], b.RowKey, h.check.Limits.Rows)
			if err != nil {
				return gap("contract_drift")
			}
			target = found
			if effect == "absence" {
				actual = scenario.Value{Present: true, Data: fields}
				typ = "array<string>"
			}
		}
		out := h.compareValue(v, typ, actual, expected, h.values)
		out.facts.TargetFound = &target
		if !target && out.result != "violated" && out.result != "invalid" {
			return gap("empty_sample")
		}
		return out
	}
	out := h.compareValue(v, op.Outputs[key], actual, expected, h.values)
	if op.Extract[key] == "$status" && v.Comparator == "equal_v1" {
		out.comparator = "status_equals"
		out.expected = fmt.Sprint(expected)
	}
	return out
}

func (a *attempt) compareValue(v scenario.Assertion, typ string, actual scenario.Value, expected any, values scenario.Results) outcome {
	cmp := v.Comparator
	// Test known positives and negatives with the very same implementation.
	if !a.calibrated(cmp, typ) {
		return invalid("test_bug")
	}
	c, err := a.compare(cmp, typ, actual, expected)
	if err != nil {
		return gap("contract_drift")
	}
	out := outcome{result: "satisfied", expected: "registered value"}
	out.facts.Present = actual.Present
	out.facts.Null = actual.Present && actual.Data == nil
	switch value := actual.Data.(type) {
	case bool:
		out.facts.Boolean = &value
	case []any:
		out.facts.Count = len(value)
	case []string:
		out.facts.Count = len(value)
	}
	if flag, ok := expected.(bool); ok {
		out.expected = fmt.Sprint(flag)
	}
	switch cmp {
	case "phone_digits_v1":
		found := c.Match
		out.facts.PhoneFound = &found
		out.expected = "present"
		if a.Context.Requirements[v.Obligation].Effect == "absence" {
			out.expected = "absent"
			c.Match = !found
		}
	case "absent_v1":
		out.comparator = "field_absent"
		out.expected = "absent"
	case "id_set_equal_v1":
		out.expected = "fixture ID set"
		// Resolve names from fixture outputs only. An untrusted response can
		// neither supply an artifact label nor cause disclosure of another row.
		aliases := map[string]string{}
		for _, step := range a.plan.Actions {
			if op := a.ops[step.Operation]; op.Effect == "fixture_write" {
				for k := range op.Outputs {
					ref := step.ID + "." + k
					if id, ok := values[ref].Data.(string); ok {
						aliases[id] = ref
					}
				}
			}
		}
		label := func(ids []string) []string {
			var result []string
			for _, id := range ids {
				name := aliases[id]
				if name == "" {
					name = "unrecognized"
				}
				result = append(result, name)
			}
			slices.Sort(result)
			return result
		}
		out.facts.Missing, out.facts.Extra = label(c.Missing), label(c.Extra)
	}
	if !c.Match {
		out.result, out.code = "violated", "product_mismatch"
	}
	return out
}

func (a *attempt) calibrated(cmp, typ string) bool {
	var good, bad, want any
	switch cmp {
	case "phone_digits_v1":
		good, bad, want = "call +4 (211) 123-4000 now", "+42111234001", "+42111234000"
		if typ == "array<string>" {
			good = []any{good}
			bad = []any{bad}
		}
	case "id_set_equal_v1":
		good, bad, want = []string{"x", "y"}, []string{"x", "z"}, []string{"y", "x"}
	case "absent_v1", "present_v1":
		if cmp == "present_v1" {
			want = false
		}
		p, err := a.compare(cmp, typ, scenario.Value{}, want)
		q, err2 := a.compare(cmp, typ, scenario.Value{Present: true}, want)
		return err == nil && err2 == nil && p.Match && !q.Match
	case "equal_v1":
		switch typ {
		case "integer", "number":
			good, bad, want = 403, 200, 403
		case "boolean":
			good, bad, want = true, false, true
		case "string":
			good, bad, want = "a", "b", "a"
		default:
			return true
		}
	default:
		return true
	}
	p, err := a.compare(cmp, typ, scenario.Value{Present: true, Data: good}, want)
	q, err2 := a.compare(cmp, typ, scenario.Value{Present: true, Data: bad}, want)
	return err == nil && err2 == nil && p.Match && !q.Match
}
