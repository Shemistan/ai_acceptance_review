package registry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/discovery"
	"github.com/Shemistan/taskcheck/internal/snapshot"
	"github.com/Shemistan/taskcheck/schemas/v1"
)

func example(t *testing.T) Service {
	t.Helper()
	data, err := os.ReadFile("../../testdata/discovery/orders.yaml")
	if err != nil {
		t.Fatal(err)
	}
	s, err := Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
func files(t *testing.T) Files {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	f, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return f
}
func now() time.Time { return time.Unix(12345, 0) }
func grant(t *testing.T, f Files, s Service) Approval {
	t.Helper()
	a, err := Approve(t.Context(), f, s, f.Project(), "settings", "owner", now, func(diff string) bool {
		return strings.Contains(diff, "probe_writes") && strings.Contains(diff, "previous")
	})
	if err != nil {
		t.Fatal(err)
	}
	return a
}
func TestT80_Approval(t *testing.T) {
	s := example(t)
	f := files(t)
	if _, err := Approve(t.Context(), f, s, f.Project(), "settings", "owner", now, func(string) bool { return false }); err == nil {
		t.Fatal("approval without confirmation")
	}
	if _, err := f.Load(t.Context(), s.ID); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	a := grant(t, f, s)
	var buf bytes.Buffer
	if err := WriteDraft(&buf, s); err != nil {
		t.Fatal(err)
	}
	decoded, err := Decode(buf.Bytes())
	if err != nil || decoded.Digest() != a.Digest {
		t.Fatal(decoded, err)
	}
	s.ProbeWrites = true
	s.Checks[0].Operations[1].Path = "/other"
	loaded, err := f.Load(t.Context(), s.ID)
	if err != nil || loaded.Digest != a.Digest || loaded.Service.ProbeWrites || loaded.Service.Checks[0].Operations[1].Path != "/orders" || loaded.At.Unix() != 12345 {
		t.Fatal(loaded, err)
	}
	if _, err = Approve(t.Context(), f, s, f.Project(), "settings", "owner", now, func(string) bool { return true }); err == nil {
		t.Fatal("revision reuse")
	}
	other, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = other.Load(t.Context(), s.ID); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	s.Revision++
	if newGrant := grant(t, f, s); newGrant.Digest == a.Digest {
		t.Fatal("same digest")
	}
	if _, err = f.Load(t.Context(), "../../orders"); err == nil {
		t.Fatal("path traversal")
	}
}
func TestT80_RejectInvalid(t *testing.T) {
	f := files(t)
	for _, change := range []func(*Service){
		func(s *Service) { s.Processes[0].Depends = []string{"api"} },
		func(s *Service) { s.Stop = []string{"other"} },
		func(s *Service) { s.Checks[0].Operations[1].Roles = []string{"admin"} },
		func(s *Service) { s.Checks[0].Operations[1].Path = "//host/other" },
		func(s *Service) { s.Checks[0].Operations[1].Next = []string{"other"} },
		func(s *Service) { s.Checks[0].Operations[1].Excluded = true },
		func(s *Service) { s.Checks[0].Operations[1].ID = "seed-order" },
		func(s *Service) { s.Checks[0].Image = "latest" },
		func(s *Service) { s.Unresolved = []string{"auth"} },
	} {
		s := example(t)
		change(&s)
		if _, err := Approve(t.Context(), f, s, f.Project(), "settings", "owner", now, func(string) bool { t.Fatal("invalid approval"); return true }); err == nil {
			t.Fatal("invalid service")
		}
	}
	data, _ := os.ReadFile("../../testdata/discovery/orders.yaml")
	for _, suffix := range []string{"unknown: true", "service_id: other"} {
		if _, err := Decode(append(data, []byte(suffix)...)); err == nil {
			t.Fatal(suffix)
		}
	}
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "in-branch"))
	if _, err := Open(root); err == nil {
		t.Fatal("trusted files in checkout")
	}
}

type fake struct {
	isolated, failed, cleanFail bool
	calls                       []string
}

func (b *fake) Open(_ context.Context, _ string, c Check) (Sandbox, error) {
	b.calls = append(b.calls, "open")
	for _, op := range c.Operations {
		if op.Effect != "read" {
			return nil, errors.New("write exposed")
		}
	}
	return b, nil
}
func (b *fake) Isolated() bool { return b.isolated }
func (b *fake) StartAndWait(_ context.Context, p Process) error {
	b.calls = append(b.calls, p.Unit)
	return nil
}
func (b *fake) VerifySession(_ context.Context, role, method string) error {
	b.calls = append(b.calls, role)
	return nil
}
func (b *fake) VerifyFixture(_ context.Context, id string, write bool) error {
	if write {
		return errors.New("unexpected write")
	}
	b.calls = append(b.calls, id)
	return nil
}
func (b *fake) Run(_ context.Context, op Operation) error {
	b.calls = append(b.calls, op.ID)
	if b.failed {
		return errors.New("run failed")
	}
	return nil
}
func (b *fake) Cleanup(_ context.Context, order []string, _ string) error {
	b.calls = append(b.calls, "cleanup-"+strings.Join(order, ","))
	if b.cleanFail {
		return errors.New("cleanup failed")
	}
	return nil
}
func TestT80_Probe(t *testing.T) {
	f, s := files(t), example(t)
	grant(t, f, s)
	rights := config.Checks{Mode: "sandbox", Allowed: []string{"orders-http"}}
	probe := func(runner ProbeRunner) (ProbeResult, error) {
		r, err := Probe(t.Context(), f, s.ID, strings.Repeat("a", 64), "test", "settings", rights, runner)
		data, _ := json.Marshal(r)
		if e := schemas.Validate("service_probe", data); e != nil {
			t.Fatal(e)
		}
		return r, err
	}
	if _, err := probe(nil); err == nil || !strings.Contains(err.Error(), "unsupported") {
		t.Fatal(err)
	}
	for _, box := range []*fake{{isolated: true}, {isolated: false}, {isolated: true, failed: true}, {isolated: true, cleanFail: true}} {
		_, err := probe(box)
		wantErr := !box.isolated || box.failed || box.cleanFail
		if (err != nil) != wantErr || box.calls[len(box.calls)-1] != "cleanup-api" {
			t.Fatal(box, err)
		}
		if !box.isolated && len(box.calls) != 2 {
			t.Fatal(box.calls)
		}
		if !wantErr && !slices.Equal(box.calls, []string{"open", "api", "empty-tenant", "reader", "list-orders", "cleanup-api"}) {
			t.Fatal(box.calls)
		}
	}
	s.Revision++
	s.Checks[0].Operations[0].Probe = true
	grant(t, f, s)
	box := &fake{isolated: true}
	if _, err := probe(box); err == nil || !strings.Contains(err.Error(), "denied") || slices.Contains(box.calls, "seed-order") {
		t.Fatal(err, box)
	}
	rights.Mode = "off"
	box.calls = nil
	if _, err := probe(box); err == nil || len(box.calls) != 0 {
		t.Fatal(err, box)
	}
}
func TestT83_UnknownHTTP(t *testing.T) {
	data, err := os.ReadFile("../../testdata/discovery/unknown/contract.yaml")
	if err != nil {
		t.Fatal(err)
	}
	d := discovery.Index(snapshot.Snapshot{Files: []snapshot.File{{Path: "contract.yaml", Data: data}}})
	s, err := Draft(d, "")
	if err != nil {
		t.Fatal(err)
	}
	s.Unresolved = nil
	s.Roles = map[string]string{"reader": "synthetic"}
	s.Fixtures = []string{"empty"}
	s.Cleanup = "discard"
	s.Processes[0].Start = []string{"app"}
	s.Processes[0].Ready = "/ready"
	c := &s.Checks[0]
	c.Limits = Limits{1, 1, 10}
	c.Image = "local@sha256:" + strings.Repeat("a", 64)
	op := &c.Operations[0]
	op.Outputs["ok"] = "boolean"
	op.Roles = []string{"reader"}
	op.Probe = true
	op.Comparators = []string{"equal_v1"}
	c.First = []string{op.ID}
	f := files(t)
	grant(t, f, s)
	box := &fake{isolated: true}
	_, err = Probe(t.Context(), f, s.ID, strings.Repeat("b", 64), "test", "settings", config.Checks{Mode: "sandbox", Allowed: []string{c.ID}}, box)
	if err != nil || !slices.Contains(box.calls, op.ID) {
		t.Fatal(err, box)
	}
}
