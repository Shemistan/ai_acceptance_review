package scenario

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/Shemistan/taskcheck/internal/registry"
)

// Response is produced by a trusted runner. Elements are indexed by approved
// element IDs, never by selectors supplied by the scenario.
type Response struct {
	Status     int
	Headers    http.Header
	Body       []byte
	Elements   map[string]any
	Delimiter  rune
	RowKey     string
	Incomplete bool
	MockUI     bool
}

// Extract uses only the binding from the operation, with no expression language.
// CSV selectors are a column or "key-column/value-column" for one selected row.
func Extract(op registry.Operation, output string, r Response, maxRows int) (Value, error) {
	if op.Excluded || op.Outputs[output] == "" {
		return Value{}, errors.New("output not granted")
	}
	if maxRows <= 0 || r.Incomplete {
		return Value{}, errors.New("incomplete response or invalid row limit")
	}
	if len(r.Body) > 8<<20 {
		return Value{}, errors.New("response limit exceeded")
	}
	selector, ok := op.Extract[output]
	if !ok {
		return Value{}, errors.New("missing output binding")
	}
	var v Value
	var err error
	switch {
	case selector == "$status":
		v = Value{Present: r.Status != 0, Data: r.Status}
	case strings.HasPrefix(selector, "header:"):
		key := http.CanonicalHeaderKey(strings.TrimPrefix(selector, "header:"))
		switch key {
		case "Cookie", "Set-Cookie", "Authorization", "Proxy-Authorization":
			return Value{}, errors.New("private header")
		}
		values := r.Headers.Values(key)
		if len(values) > 1 {
			return Value{}, errors.New("ambiguous header")
		}
		if len(values) == 1 {
			v = Value{Present: true, Data: values[0]}
		}
	case op.Surface == "http_json":
		v, err = JSONPointer(r.Body, selector)
	case op.Surface == "http_csv":
		v, err = csvValue(r, selector, maxRows)
	case op.Surface == "http_html" || op.Surface == "browser":
		v.Data, v.Present = r.Elements[selector]
	default:
		return Value{}, fmt.Errorf("unsupported surface %q", op.Surface)
	}
	if err != nil {
		return Value{}, err
	}
	if a, ok := array(v.Data); ok && len(a) > maxRows {
		return Value{}, errors.New("max_rows exceeded")
	}
	return v, nil
}
func csvValue(r Response, selector string, maxRows int) (Value, error) {
	decoder := csv.NewReader(bytes.NewReader(r.Body))
	if r.Delimiter != 0 {
		decoder.Comma = r.Delimiter
	}
	head, err := decoder.Read()
	if err != nil {
		return Value{}, err
	}
	seen := map[string]bool{}
	for _, name := range head {
		if seen[name] {
			return Value{}, errors.New("duplicate CSV header")
		}
		seen[name] = true
	}
	key, column, one := strings.Cut(selector, "/")
	if !one {
		column = selector
	}
	k, i := slices.Index(head, key), slices.Index(head, column)
	if i < 0 || one && (k < 0 || r.RowKey == "") {
		return Value{}, errors.New("missing CSV column or key")
	}
	values := []string{}
	for count := 0; ; count++ {
		row, err := decoder.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return Value{}, err
		}
		if count >= maxRows {
			return Value{}, errors.New("max_rows exceeded")
		}
		if !one || row[k] == r.RowKey {
			values = append(values, row[i])
		}
	}
	if !one {
		return Value{Present: true, Data: values}, nil
	}
	if len(values) > 1 {
		return Value{}, errors.New("ambiguous CSV key")
	}
	if len(values) == 0 {
		return Value{}, nil
	}
	return Value{Present: true, Data: values[0]}, nil
}

// Evaluate compares an already resolved expectation, retaining the registered
// effect and binding even when the caller supplies a simulated UI response.
func Evaluate(op registry.Operation, output string, r Response, maxRows int, req Requirement, cmp string, expected any) (Comparison, error) {
	if r.MockUI && (req.Effect == "state_change" || req.Effect == "preservation") {
		return Comparison{}, errors.New("unsupported: mocked UI cannot confirm persistence")
	}
	if !slices.Contains(op.Comparators, cmp) {
		return Comparison{}, errors.New("comparator not granted")
	}
	t := op.Outputs[output]
	if _, err := expectedType(t, cmp, req, op.Effect); err != nil {
		return Comparison{}, err
	}
	v, err := Extract(op, output, r, maxRows)
	if err != nil {
		return Comparison{}, err
	}
	result, err := Compare(cmp, t, v, expected)
	if err == nil && cmp == "phone_digits_v1" && req.Effect == "absence" {
		if fields, ok := array(v.Data); ok && len(fields) == 0 {
			return Comparison{}, errors.New("empty sample cannot confirm absence")
		}
		result.Match = !result.Match
	}
	return result, err
}
