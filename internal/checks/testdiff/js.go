package testdiff

import (
	"bytes"
	"slices"
	"strings"
	"text/scanner"
)

// Recognize static Jest/Vitest/Mocha test calls, including each tables.
// Strings and comments are indivisible. Dynamic registrations remain risks.
func jsTests(path string, data []byte) []test {
	var s scanner.Scanner
	s.Init(bytes.NewReader(data))
	s.Mode = scanner.GoTokens
	s.Error = func(*scanner.Scanner, string) {} // JS single quotes can contain multiple runes.
	var tokens []string
	var lines []int
	pairs := map[int]int{}
	stack := []int{}
	for s.Scan() != scanner.EOF {
		x := s.TokenText()
		i := len(tokens)
		tokens = append(tokens, x)
		lines = append(lines, s.Line)
		switch x {
		case "(", "[", "{":
			stack = append(stack, i)
		case ")", "]", "}":
			if len(stack) > 0 {
				k := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				pairs[k] = i
			}
		}
	}
	var out []test
	for i, id := range tokens {
		if !slices.Contains([]string{"it", "test", "xit", "xtest"}, id) || i+1 >= len(tokens) {
			continue
		}
		t := test{Location: Location{Path: path, Line: lines[i]}, language: "js", skipped: strings.HasPrefix(id, "x")}
		j := i + 1
		table := ""
		for j+1 < len(tokens) && tokens[j] == "." {
			method := tokens[j+1]
			j += 2
			switch method {
			case "skip", "todo":
				t.skipped = true
			case "each":
				if j < len(tokens) && tokens[j] == "(" && pairs[j] > j {
					table = strings.Join(tokens[j:pairs[j]+1], " ")
					j = pairs[j] + 1
				} else {
					t.uncertain = true
				}
			case "only", "concurrent":
			default:
				t.uncertain = true
			}
		}
		end := pairs[j]
		if end <= j+1 || tokens[j] != "(" {
			continue
		}
		t.EndLine = lines[end]
		name := tokens[j+1]
		if len(name) > 1 && strings.ContainsAny(name[:1], "'\x60\"") {
			t.Name = name[1 : len(name)-1]
		} else {
			t.Name = "<dynamic>"
			t.uncertain = true
		}
		begin := min(j+3, end)
		body := tokens[begin:end]
		t.Digest = fingerprint(table + " " + strings.Join(body, " "))
		t.empty = len(body) == 0 || len(body) >= 2 && body[len(body)-2] == "{" && body[len(body)-1] == "}"
		for k := begin; k < end; k++ {
			if tokens[k] == "if" && k+3 < end && tokens[k+1] == "(" && tokens[k+2] == "false" && tokens[k+3] == ")" {
				t.disabled = true
			}
			if tokens[k] == "skip" && k > begin && tokens[k-1] == "." {
				t.skipped = true
			}
			if tokens[k] != "expect" || k+1 >= end || tokens[k+1] != "(" {
				continue
			}
			close := pairs[k+1]
			if close <= k+1 || close+3 >= end || tokens[close+1] != "." || tokens[close+3] != "(" {
				continue
			}
			argEnd := pairs[close+3]
			if argEnd < close+4 || argEnd > end {
				continue
			}
			actual, expected := tokens[k+2:close], tokens[close+4:argEnd]
			switch tokens[close+2] {
			case "toEqual", "toBe", "toStrictEqual":
				if slices.Equal(actual, expected) || literal(actual) && literal(expected) {
					t.weak = true
				}
			case "toBeTruthy", "toBeFalsy", "toBeDefined":
				if literal(actual) {
					t.weak = true
				}
			}
		}
		out = append(out, t)
	}
	return out
}

func literal(t []string) bool {
	if len(t) != 1 {
		return false
	}
	x := t[0]
	return strings.ContainsAny(x[:1], "'\x60\"0123456789") || slices.Contains([]string{"true", "false", "null", "undefined"}, x)
}
