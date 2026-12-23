package eval

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/planner"
	"github.com/Shemistan/taskcheck/internal/providers"
	"github.com/Shemistan/taskcheck/schemas/v1"
)

type captureDriver struct{ providers.Driver }

func (captureDriver) Args(_ config.Profile, _ string, b []byte) ([]string, error) {
	return []string{string(b)}, nil
}
func (captureDriver) Parse(raw []byte, _ string, _ int) (providers.Completion, error) {
	return providers.Completion{Result: raw}, nil
}

func TestT53_LiveContracts(t *testing.T) {
	d := Driver{captureDriver{}}
	for schema, field := range map[string]string{"criteria": "effect_type", "planner_response": "script"} {
		raw, err := schemas.ModelResponse(schema, "job")
		if err != nil {
			t.Fatal(err)
		}
		args, err := d.Args(config.Profile{}, "", raw)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Count([]byte(args[0]), []byte(`"`+field+`"`)) != 2 {
			t.Fatalf("missing required %s", field)
		}
	}
	in := fixture(t)
	p := in.suite.Pairs[0]
	c := planner.Catalogs{p.Project: in.catalogs[p.Project]}
	html := bind(in.conditions, c.Offer([]string{"card-viewer"}))["html"]
	s := html.script(domain.Obligation{ID: "O-test", Criterion: "AC-01"})
	envelope := func(script string) []byte {
		raw, err := json.Marshal(map[string]any{"job_id": "job", "result": map[string]any{"scenarios": []any{map[string]any{"script": script}}}})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	v, err := d.Parse(envelope(string(s.Script)), "", 1<<20)
	if err != nil || !bytes.Contains(v.Result, []byte(`"script":{`)) {
		t.Fatal("missing compiled scenario input", err)
	}
	for _, bad := range []string{`{}`, `{"a":1,"a":2}`, `{"scenario_id":false}`} {
		if _, err = d.Parse(envelope(bad), "", 1<<20); !errors.Is(err, providers.ErrInvalid) {
			t.Fatal("accepted invalid script", err)
		}
	}
}
