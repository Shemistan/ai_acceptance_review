package eval

import (
	"context"
	"crypto/cipher"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/Shemistan/taskcheck/internal/checks"
	"github.com/Shemistan/taskcheck/internal/checks/probe"
	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/gobuild"
	"github.com/Shemistan/taskcheck/internal/planner"
	"github.com/Shemistan/taskcheck/internal/sandbox"
)

// Exercise the same app.Engine path as --checks sandbox with a wire-level
// double. Only the HTTP payloads and the compiled image are simulated here.
type wireEngine struct {
	channel cipher.AEAD
	values  map[string]any
}

type container struct{ logs []byte }

func (c container) Wait(context.Context) (int, error)            { return 0, nil }
func (c container) Logs(context.Context) ([]byte, []byte, error) { return c.logs, nil, nil }
func (c container) Stop(context.Context) error                   { return nil }

func (e wireEngine) Build(context.Context, gobuild.Request) (gobuild.Binary, error) {
	data := []byte("synthetic service")
	return gobuild.Binary{Data: data, Digest: "sha256:" + hash(data), Toolchain: "go1.27.5"}, nil
}
func (wireEngine) ImagePresent(context.Context, string) (bool, error) { return true, nil }
func (wireEngine) BuildImageFromScratch(_ context.Context, data []byte, l sandbox.Labels) (string, error) {
	return "sha256:" + hash(data), l.Validate()
}
func (wireEngine) CreateNetwork(context.Context, sandbox.Labels) (string, error) {
	return strings.Repeat("a", 64), nil
}
func (wireEngine) Reap(context.Context, sandbox.Labels) error { return nil }
func (e wireEngine) Run(_ context.Context, s sandbox.ContainerSpec) (sandbox.Container, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	if s.NetworkAlias == "service" {
		return container{}, nil
	}
	raw, err := probe.Open(e.channel, s.Args[0], nil)
	if err != nil {
		return nil, err
	}
	var q probe.Request
	if err = json.Unmarshal(raw, &q); err != nil {
		return nil, err
	}
	role := strings.TrimPrefix(q.Header.Get("Cookie"), "role=")
	r := probe.Response{Status: 200, Header: http.Header{"Content-Type": {"application/json"}}}
	switch q.Path {
	case "/me":
		r.Body = fmt.Appendf(nil, `{"role":%q}`, role)
	case "/api/contacts/A":
		value := e.values["api"]
		if role == "authorized" {
			value = e.values["privileged"]
		}
		r.Body = fmt.Appendf(nil, `{"id":"A","phone":%q}`, value)
	case "/contacts/A":
		r.Header.Set("Content-Type", "text/html")
		r.Body = fmt.Appendf(nil, `<html><span id="phone">%s</span></html>`, e.values["html"])
	case "/contacts.csv":
		r.Header.Set("Content-Type", "text/csv")
		r.Body = fmt.Appendf(nil, "id,phone\nA,%s\n", e.values["export"].([]any)[0])
	default:
		return nil, fmt.Errorf("unexpected operation %q", q.Path)
	}
	body, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	return container{[]byte(probe.Seal(e.channel, body, []byte(s.Args[0])))}, nil
}

func TestT53_AppEngineReplay(t *testing.T) {
	in := fixture(t)
	p := in.suite.Pairs[0]
	c := planner.Catalogs{p.Project: in.catalogs[p.Project]}
	cfg := config.Defaults()
	cfg.Checks.Mode = "sandbox"
	cfg.Checks.Allowed = []string{"card-viewer", "csv-viewer"}
	recipes := bind(in.conditions, c.Offer(cfg.Checks.Allowed))
	for _, variant := range p.Variants {
		snap, err := capture(in.root, p.Project, variant)
		if err != nil {
			t.Fatal(err)
		}
		channel, err := probe.Channel(make([]byte, 32))
		if err != nil {
			t.Fatal(err)
		}
		w := wireEngine{channel, in.observations[snap.ID]}
		n := 0
		r := checks.Runner{Engine: w, Builder: w, Arch: "arm64", Now: fixed, NewID: func() string { n++; return fmt.Sprintf("attempt-%d", n) }}
		r.Replay(channel, nil)
		a := newAssessment(sample{pair: p}, snap, strategies[0], c, cfg, recipes, "eval-control")
		if err = a.prepare(t.Context(), in.controls[p.Task]); err != nil {
			t.Fatal(err)
		}
		x, err := a.measure(t.Context(), replayEngine{c, recipes, w.values}, in.dir)
		if err != nil {
			t.Fatal(err)
		}
		y, err := a.measure(t.Context(), sandboxEngine(c, cfg, r, fixed), in.dir)
		if err != nil {
			t.Fatal(err)
		}
		if y.Execution != "replay" || !y.Evaluation || !y.Simulation || len(y.Observations) != 3 || x.Exit != y.Exit {
			t.Fatalf("projected=%d app=%d execution=%s observations=%d gaps=%v", x.Exit, y.Exit, y.Execution, len(y.Observations), y.Gaps)
		}
		for i, v := range y.Observations {
			if !v.Verified || v.Result != x.Observations[i].Result || v.Assertion != x.Observations[i].Assertion {
				t.Fatal(v.Assertion, v.Result, v.Reason)
			}
		}
	}
}
