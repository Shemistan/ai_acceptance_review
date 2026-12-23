package gobuild

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"strings"
)

// TestArgs are for the compiled test executable, never for a shell.
func TestArgs() []string { return []string{"-test.count=1", "-test.v=test2json"} }

type Test struct {
	Package, Name, Status string
}

type Results struct {
	Tests  []Test
	Cached bool
}

func (r Results) Executed() int {
	if r.Cached {
		return 0
	}
	n := 0
	for _, t := range r.Tests {
		if t.Status == "pass" || t.Status == "fail" {
			n++
		}
	}
	return n
}

type event struct{ Action, Package, Test, Output string }

// ParseTestJSON reads the JSON events from test2json. Test output is untrusted.
// Execution counts do not establish success or replace the container exit code.
func ParseTestJSON(data []byte) (Results, error) {
	return parse(data, func(line []byte) (event, error) {
		var e event
		err := json.Unmarshal(line, &e)
		return e, err
	})
}

// ParseTestOutput reads stdout of a compiled binary run with TestArgs.
// In this mode testing writes ^V-prefixed frames, not JSON. Never interpret
// ordinary log lines (including JSON and PASS text) as test events.
func ParseTestOutput(pkg string, data []byte) (Results, error) {
	return parse(data, func(line []byte) (event, error) {
		e := event{Package: pkg}
		if len(line) == 0 || line[0] != 0x16 {
			e.Output = string(line)
			return e, nil
		}
		s := strings.TrimSpace(string(line[1:]))
		if name, ok := strings.CutPrefix(s, "=== RUN   "); ok {
			e.Action, e.Test = "run", name
		} else if report, ok := strings.CutPrefix(s, "--- "); ok {
			status, name, _ := strings.Cut(report, ": ")
			e.Action = strings.ToLower(status)
			e.Test, _, _ = strings.Cut(name, " (")
		}
		return e, nil
	})
}

func parse(data []byte, decode func([]byte) (event, error)) (Results, error) {
	const limit = 8 << 20
	if len(data) > limit {
		return Results{}, errors.New("test output limit exceeded")
	}
	var r Results
	running := map[[2]string]bool{}
	scan := bufio.NewScanner(bytes.NewReader(data))
	scan.Buffer(nil, limit)
	for scan.Scan() {
		e, err := decode(scan.Bytes())
		if err != nil {
			return Results{}, err
		}
		if strings.Contains(e.Output, "(cached)") {
			r.Cached = true
		}
		if e.Test == "" {
			continue
		}
		key := [2]string{e.Package, e.Test}
		switch e.Action {
		case "run":
			running[key] = true
		case "pass", "fail", "skip":
			if !running[key] {
				return Results{}, errors.New("test result without start")
			}
			delete(running, key)
			r.Tests = append(r.Tests, Test{Package: e.Package, Name: e.Test, Status: e.Action})
		}
	}
	if err := scan.Err(); err != nil {
		return Results{}, err
	}
	if len(running) != 0 {
		return Results{}, errors.New("incomplete test output")
	}
	return r, nil
}
