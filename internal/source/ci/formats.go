package ci

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"strings"

	"github.com/Shemistan/taskcheck/schemas/v1"
)

var errFormat = errors.New("ci: malformed or ambiguous test report")

func goTest(data []byte, test Test) (string, error) {
	var run bool
	result := ""
	for line := range bytes.Lines(data) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var event map[string]json.RawMessage
		if schemas.Decode(line, &event) != nil {
			return "", errFormat
		}
		var action, pkg, name string
		if json.Unmarshal(event["Action"], &action) != nil || action == "" ||
			event["Package"] != nil && json.Unmarshal(event["Package"], &pkg) != nil ||
			event["Test"] != nil && json.Unmarshal(event["Test"], &name) != nil {
			return "", errFormat
		}
		if pkg != test.Package || name != test.Name {
			continue
		}
		switch action {
		case "run":
			if run {
				return "", errFormat
			}
			run = true
		case "pass", "fail", "skip":
			if !run || result != "" {
				return "", errFormat
			}
			switch action {
			case "pass":
				result = "satisfied"
			case "fail":
				result = "violated"
			case "skip":
				result = "not_observed"
			}
		case "output", "pause", "cont", "attr":
		default:
			return "", errFormat
		}
	}
	if result == "" {
		return "not_observed", nil
	}
	return result, nil
}

type testCase struct {
	Class    string                       `xml:"classname,attr"`
	Name     string                       `xml:"name,attr"`
	Status   string                       `xml:"status,attr"`
	Children []struct{ XMLName xml.Name } `xml:",any"`
}

func (tc testCase) outcome() (string, error) {
	switch tc.Status {
	case "", "run", "passed":
	case "disabled", "notrun", "skipped":
		return "not_observed", nil
	default:
		return "", errFormat
	}
	result := ""
	for _, child := range tc.Children {
		if child.XMLName.Space != "" {
			return "", errFormat
		}
		switch child.XMLName.Local {
		case "system-out", "system-err", "properties":
			continue
		case "failure", "skipped", "error":
			if result != "" {
				return "", errFormat
			}
			result = "not_observed"
			if child.XMLName.Local == "failure" {
				result = "violated"
			}
		default:
			return "", errFormat
		}
	}
	if result == "" {
		return "satisfied", nil
	}
	return result, nil
}

func junit(data []byte, test Test) (string, error) {
	d := xml.NewDecoder(bytes.NewReader(data))
	var stack []string
	var root bool
	result := ""
	for {
		token, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", errFormat
		}
		switch t := token.(type) {
		case xml.StartElement:
			if t.Name.Space != "" || len(stack) >= 32 || len(stack) == 0 && root {
				return "", errFormat
			}
			// encoding/xml otherwise accepts repeated attributes, including
			// conflicting test names and statuses.
			seen := map[string]bool{}
			for _, attr := range t.Attr {
				if attr.Name.Space != "" || seen[attr.Name.Local] {
					return "", errFormat
				}
				seen[attr.Name.Local] = true
			}
			switch t.Name.Local {
			case "testsuites", "testsuite":
				root = true
				stack = append(stack, t.Name.Local)
			case "testcase":
				var tc testCase
				if len(stack) == 0 || stack[len(stack)-1] != "testsuite" || d.DecodeElement(&tc, &t) != nil {
					return "", errFormat
				}
				if tc.Class == test.Package && tc.Name == test.Name {
					if result != "" {
						return "", errFormat
					}
					result, err = tc.outcome()
					if err != nil {
						return "", err
					}
				}
			case "properties", "system-out", "system-err":
				if len(stack) == 0 || d.Skip() != nil {
					return "", errFormat
				}
			default:
				return "", errFormat
			}
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		case xml.Directive:
			return "", errFormat
		case xml.CharData:
			if strings.TrimSpace(string(t)) != "" {
				return "", errFormat
			}
		}
	}
	if !root || len(stack) != 0 {
		return "", errFormat
	}
	if result == "" {
		return "not_observed", nil
	}
	return result, nil
}
