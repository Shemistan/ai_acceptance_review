package scenario

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Shemistan/taskcheck/schemas/v1"
)

type Value struct {
	Present   bool
	Data      any
	Truncated bool
}
type Comparison struct {
	Match          bool
	Missing, Extra []string
}

func array(v any) ([]any, bool) {
	switch a := v.(type) {
	case []any:
		return a, true
	case []string:
		values := make([]any, len(a))
		for i, s := range a {
			values[i] = s
		}
		return values, true
	}
	return nil, false
}
func element(t string) (string, bool) {
	if strings.HasPrefix(t, "array<") && strings.HasSuffix(t, ">") {
		return t[6 : len(t)-1], true
	}
	return "", false
}
func number(v any) (*big.Rat, bool) {
	var s string
	switch n := v.(type) {
	case json.Number:
		s = n.String()
	case int, int32, int64, uint, uint64:
		s = fmt.Sprint(n)
	case float64:
		s = strconv.FormatFloat(n, 'g', -1, 64)
	default:
		return nil, false
	}
	if len(s) > 128 || !json.Valid([]byte(s)) {
		return nil, false
	}
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		e, err := strconv.Atoi(s[i+1:])
		if err != nil || e > 512 || e < -512 {
			return nil, false
		}
	}
	return new(big.Rat).SetString(s)
}
func withinRows(v any, max int) bool {
	n, ok := number(v)
	return ok && n.IsInt() && n.Sign() >= 0 && n.Cmp(big.NewRat(int64(max), 1)) <= 0
}
func matches(v any, t string) bool {
	switch t {
	case "null":
		return v == nil
	case "string":
		_, ok := v.(string)
		return ok
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "number", "integer":
		n, ok := number(v)
		return ok && (t == "number" || n.IsInt())
	}
	if item, ok := element(t); ok {
		a, ok := array(v)
		if !ok {
			return false
		}
		for _, v := range a {
			if !matches(v, item) {
				return false
			}
		}
		return true
	}
	return false
}

func expectedType(t, cmp string, req Requirement, effect string) (string, error) {
	_, collection := element(t)
	switch req.Effect {
	case "collection":
		if !collection || !slices.Contains([]string{"id_set_equal_v1", "set_equal_v1", "list_equal_v1", "multiset_equal_v1"}, cmp) {
			return "", errors.New("collection content requires equality")
		}
	case "state_change":
		if effect != "read" {
			return "", errors.New("independent read required")
		}
	case "preservation":
		if !req.ComparableBaseline {
			return "", errors.New("unverified baseline")
		}
	case "size":
		if cmp != "size_v1" {
			return "", errors.New("expected a size comparison")
		}
	case "membership":
		if cmp != "contains_v1" && cmp != "not_contains_v1" && cmp != "phone_digits_v1" {
			return "", errors.New("expected a membership comparison")
		}
	case "presence":
		if cmp != "present_v1" {
			return "", errors.New("expected a presence comparison")
		}
	case "absence":
		if cmp != "absent_v1" && cmp != "not_contains_v1" && cmp != "phone_digits_v1" {
			return "", errors.New("expected an absence comparison")
		}
	case "value":
	default:
		return "", errors.New("unsupported requirement effect")
	}
	if req.Effect != "size" && cmp == "size_v1" || req.Effect != "presence" && cmp == "present_v1" || req.Effect != "absence" && cmp == "absent_v1" {
		return "", errors.New("comparator too weak for requirement")
	}
	return comparatorType(t, cmp)
}

func comparatorType(t, cmp string) (string, error) {
	item, collection := element(t)
	switch cmp {
	case "equal_v1", "not_equal_v1":
		if !collection {
			return t, nil
		}
	case "lt_v1", "lte_v1", "gt_v1", "gte_v1":
		if t == "number" || t == "integer" {
			return t, nil
		}
	case "present_v1":
		return "boolean", nil
	case "absent_v1":
		return "null", nil
	case "contains_v1", "not_contains_v1":
		if collection {
			return item, nil
		}
	case "size_v1":
		if collection {
			return "integer", nil
		}
	case "id_set_equal_v1":
		if t == "array<string>" {
			return t, nil
		}
	case "set_equal_v1", "list_equal_v1", "multiset_equal_v1":
		if collection {
			return t, nil
		}
	case "phone_digits_v1":
		if t == "string" || t == "array<string>" {
			return "string", nil
		}
	}
	return "", errors.New("unsupported comparator or incompatible type")
}
func equal(a, b any) bool {
	if n, ok := number(a); ok {
		m, ok := number(b)
		return ok && n.Cmp(m) == 0
	}
	return reflect.DeepEqual(a, b)
}
func key(v any) string {
	if n, ok := number(v); ok {
		return n.RatString()
	}
	return fmt.Sprint(v)
}

// Compare evaluates one registered comparator. It cannot confer evidence status.
func Compare(cmp, t string, actual Value, expected any) (Comparison, error) {
	var out Comparison
	typ, err := comparatorType(t, cmp)
	if err != nil || !matches(expected, typ) {
		return out, errors.New("invalid comparator or expected type")
	}
	if actual.Truncated {
		return out, errors.New("incomplete observation")
	}
	if cmp == "present_v1" {
		out.Match = actual.Present == expected.(bool)
		return out, nil
	}
	if cmp == "absent_v1" {
		out.Match = !actual.Present
		return out, nil
	}
	if !actual.Present || !matches(actual.Data, t) {
		return out, errors.New("missing or invalid actual value")
	}
	a := actual.Data
	values, _ := array(a)
	switch cmp {
	case "equal_v1":
		out.Match = equal(a, expected)
	case "not_equal_v1":
		out.Match = !equal(a, expected)
	case "gt_v1", "gte_v1", "lt_v1", "lte_v1":
		l, _ := number(a)
		r, _ := number(expected)
		c := l.Cmp(r)
		out.Match = map[string]bool{"gt_v1": c > 0, "gte_v1": c >= 0, "lt_v1": c < 0, "lte_v1": c <= 0}[cmp]
	case "contains_v1", "not_contains_v1":
		out.Match = slices.ContainsFunc(values, func(v any) bool { return equal(v, expected) }) == (cmp == "contains_v1")
	case "size_v1":
		out.Match = equal(len(values), expected)
	case "list_equal_v1":
		want, _ := array(expected)
		out.Match = slices.EqualFunc(values, want, equal)
	case "id_set_equal_v1", "set_equal_v1", "multiset_equal_v1":
		want, _ := array(expected)
		counts := func(vs []any) map[string]int {
			m := map[string]int{}
			for _, v := range vs {
				k := key(v)
				if cmp == "multiset_equal_v1" {
					m[k]++
				} else {
					m[k] = 1
				}
			}
			return m
		}
		got, need := counts(values), counts(want)
		for k, n := range need {
			for range n - got[k] {
				out.Missing = append(out.Missing, k)
			}
		}
		for k, n := range got {
			for range n - need[k] {
				out.Extra = append(out.Extra, k)
			}
		}
		slices.Sort(out.Missing)
		slices.Sort(out.Extra)
		out.Match = len(out.Missing)+len(out.Extra) == 0
	case "phone_digits_v1":
		if t == "string" {
			values = []any{a}
		}
		want := digits(expected.(string))
		if want == "" {
			return out, errors.New("empty phone")
		}
		for _, v := range values {
			for _, part := range phone.FindAllString(v.(string), -1) {
				if digits(part) == want {
					out.Match = true
					return out, nil
				}
			}
		}
	}
	return out, nil
}

var phone = regexp.MustCompile(`\+?[0-9][0-9() \t-]*`)

func digits(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, s)
}

// Boundary returns the three integer inputs around a ticket threshold.
// Each value must still pass the catalog's constraints when compiled.
func Boundary(n int64) ([3]int64, error) {
	if n == math.MinInt64 || n == math.MaxInt64 {
		return [3]int64{}, errors.New("no representable neighbor")
	}
	return [3]int64{n - 1, n, n + 1}, nil
}

func JSONPointer(raw []byte, p string) (Value, error) {
	if schemas.Decode(raw, new(json.RawMessage)) != nil || p != "" && !strings.HasPrefix(p, "/") {
		return Value{}, errors.New("invalid JSON or pointer")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return Value{}, err
	}
	if p != "" {
		for _, part := range strings.Split(p[1:], "/") {
			if strings.Contains(strings.NewReplacer("~1", "", "~0", "").Replace(part), "~") {
				return Value{}, errors.New("invalid pointer escape")
			}
			k := strings.NewReplacer("~1", "/", "~0", "~").Replace(part)
			switch obj := v.(type) {
			case map[string]any:
				var ok bool
				v, ok = obj[k]
				if !ok {
					return Value{}, nil
				}
			case []any:
				i, err := strconv.Atoi(k)
				if err != nil || i < 0 || i >= len(obj) || strconv.Itoa(i) != k {
					return Value{}, nil
				}
				v = obj[i]
			default:
				return Value{}, nil
			}
		}
	}
	return Value{Present: true, Data: v}, nil
}
