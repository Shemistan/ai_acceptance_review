package eval

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Shemistan/taskcheck/internal/app"
	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/providers"
	"github.com/Shemistan/taskcheck/internal/registry"
	"github.com/Shemistan/taskcheck/internal/snapshot"
	"github.com/Shemistan/taskcheck/schemas/v1"
)

const suitePath = "../../testdata/projects/suite.yaml"

func fixed() time.Time { return time.Unix(1, 0) }
func fixture(t *testing.T) *inputs {
	t.Helper()
	in, close, err := load(t.Context(), suitePath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(close)
	return in
}

type observedFS struct {
	fs.FS
	opened bool
}

func (f *observedFS) Open(name string) (fs.File, error) {
	if strings.HasPrefix(name, "eval-answers/") || name == "eval/defects.json" {
		f.opened = true
	}
	return f.FS.Open(name)
}

type spy struct {
	providers.Provider
	before func(providers.Invocation) error
}

func (p spy) Run(ctx context.Context, inv providers.Invocation) (providers.Completion, error) {
	if err := p.before(inv); err != nil {
		return providers.Completion{}, err
	}
	return p.Provider.Run(ctx, inv)
}
func ratio(t *testing.T, actual Ratio, n, d int) {
	t.Helper()
	if actual.Count != n || actual.Total != d || d == 0 && actual.Rate != nil || d > 0 && (actual.Rate == nil || *actual.Rate != float64(n)/float64(d)) {
		t.Fatalf("got %+v, want %d/%d", actual, n, d)
	}
}

func TestT53_T78_Series(t *testing.T) {
	in := fixture(t)
	root := &observedFS{FS: in.root}
	in.root = root
	sessions, calls := 0, 0
	opts := Options{Now: fixed, Permission: &Permission{Provider: forbidden{}}, wrap: func(p providers.Provider) providers.Provider {
		sessions++
		return spy{p, func(inv providers.Invocation) error {
			calls++
			raw, _ := json.Marshal(inv)
			if root.opened || bytes.Contains(raw, []byte("TASKCHECK-SEALED-ANSWER")) || bytes.Contains(raw, []byte("topic-")) || bytes.Contains(raw, []byte("eval-answers")) || bytes.Contains(raw, []byte("controls.json")) {
				t.Fatal("grading information reached provider")
			}
			if inv.Role == "requirements-extractor" || inv.Purpose == "audit" {
				for _, field := range []string{`"files"`, `"snapshot_id"`, `"catalog"`, `"changes"`} {
					if bytes.Contains(inv.Data, []byte(field)) {
						t.Fatal("non-blind stage", inv.Purpose)
					}
				}
			}
			if inv.Purpose == "review" {
				var packet app.ReviewPacket
				if err := json.Unmarshal(inv.Data, &packet); err != nil {
					t.Fatal(err)
				}
				for _, o := range packet.Obligations {
					if len(o.Assertions) > 0 {
						t.Fatal("shared reviewer bindings")
					}
				}
			}
			if inv.Purpose == "plan" && bytes.Contains(inv.Data, []byte(`"script"`)) {
				t.Fatal("prebuilt scenario in plan packet")
			}
			return nil
		}}
	}}
	r, err := in.run(t.Context(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if !root.opened || !r.Evaluation || !r.Simulation || r.Execution != "replay" || r.LiveSkipped == "" || len(r.Results) != 240 || sessions != 192 || r.Tasks != 20 || len(r.Exclusions) > 0 || len(r.Common) != 4 {
		t.Fatalf("invalid series: %d results, %d sessions", len(r.Results), sessions)
	}
	b, err := r.JSON()
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(b, []byte("+1202555")) || bytes.Contains(b, []byte("topic-")) {
		t.Fatal("raw fixture or branch name in report")
	}
	if schemas.Validate("eval_report", bytes.Replace(b, []byte(`"evaluation":true`), []byte(`"evaluation":false`), 1)) == nil {
		t.Fatal("working report accepted")
	}
	var decoded Report
	if err = schemas.Decode(b, &decoded); err != nil {
		t.Fatal(err)
	}
	// The published report is the output of the command handler with
	// real clocks. Its other fields must reproduce exactly.
	saved, err := os.ReadFile("../../testdata/eval/eval_report.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := schemas.Validate("eval_report", saved); err != nil {
		t.Fatal(err)
	}
	var example Report
	if err := schemas.Decode(saved, &example); err != nil {
		t.Fatal(err)
	}
	for i := range example.Results {
		example.Results[i].Duration = 0
	}
	for _, project := range example.Projects {
		if project.First != nil {
			*project.First = 0
		}
	}
	for _, group := range []map[string]*Metrics{example.Strategies, example.Common, example.Additional} {
		for _, metrics := range group {
			if metrics.P50 != nil {
				*metrics.P50 = 0
			}
			if metrics.P95 != nil {
				*metrics.P95 = 0
			}
		}
	}
	if !reflect.DeepEqual(example, decoded) {
		t.Fatal("published replay differs from current series")
	}
	seen := map[string]bool{}
	total := 0
	for batch := range slices.Chunk(decoded.Results, 5) {
		for i, v := range batch {
			ref := batch[0]
			if v.Strategy != strategies[i].id || v.Task != ref.Task || v.Pair != ref.Pair || v.Snapshot != ref.Snapshot || v.Base != ref.Base || v.Registry != r.Registries[v.Project] || v.Condition != ref.Condition || !v.Simulation || !v.Evaluation {
				t.Fatal("unequal or unbound inputs", v)
			}
			for _, u := range v.Stages {
				total += u.Calls
			}
			if i == 0 && len(v.Stages) > 0 {
				t.Fatal("model call in control")
			}
			if v.Condition == "" && i == 0 {
				key := v.Pair + v.Snapshot
				if seen[key] {
					t.Fatal("repeated candidate")
				}
				seen[key] = true
			}
		}
	}
	if total != calls || len(seen) != 40 {
		t.Fatal(total, calls, len(seen))
	}
	// Hand count from the independent omissions in the recordings. A loses
	// five defective approvals and leaves two inconclusive. B misses two at
	// extraction and four at assignment. C recovers the four. D corrects two.
	for _, tc := range []struct {
		id                                                                        string
		accept, unknownBad, unknownGood, missed, extra, planned, calls, gapErrors int
	}{
		{"0", 0, 0, 3, 0, 0, 114, 0, 0}, {"A", 5, 2, 3, 7, 0, 96, 120, 1}, {"B", 2, 4, 6, 6, 0, 100, 120, 1}, {"C", 2, 0, 3, 2, 4, 110, 200, 1}, {"D", 0, 0, 3, 0, 4, 114, 310, 0},
	} {
		t.Run(tc.id, func(t *testing.T) {
			m := decoded.Strategies[tc.id]
			ratio(t, m.Completed, 40, 40)
			ratio(t, m.FalseAcceptance, tc.accept, 20)
			ratio(t, m.FalseBlock, 0, 20)
			ratio(t, *m.Inconclusive["defective"], tc.unknownBad, 20)
			ratio(t, *m.Inconclusive["fixed"], tc.unknownGood, 20)
			ratio(t, m.Missed, tc.missed, 20)
			ratio(t, m.Lost, 0, 20)
			ratio(t, m.Extra, tc.extra, 20)
			ratio(t, m.Planning, tc.planned, 120)
			ratio(t, m.Accessible, tc.planned, 114)
			ratio(t, decoded.Additional[tc.id].WrongGap, tc.gapErrors, 8)
			ratio(t, m.Usage.Unknown, tc.calls, tc.calls)
			if m.Usage.Calls != tc.calls || tc.calls == 0 && (m.Usage.Cost == nil || *m.Usage.Cost != 0) || tc.calls > 0 && (m.Usage.Cost != nil || m.Usage.Tokens != nil) {
				t.Fatal(m.Usage)
			}
			if tc.id != "0" && !reflect.DeepEqual(m, decoded.Common[tc.id]) {
				t.Fatal("unequal common comparison")
			}
		})
	}
}

func TestT53_ManualMetrics(t *testing.T) {
	m := summaries(true)["D"]
	// Four negatives, two positives, one failed assessment, three extra
	// controls. A valid rejected finding is counted once for two symptoms.
	for i, tc := range []struct{ class, verdict string }{
		{"defective", "accepted_with_notes"}, {"defective", "accepted"}, {"defective", "inconclusive"}, {"defective", "changes_requested"},
		{"fixed", "changes_requested"}, {"fixed", "inconclusive"}, {"insufficient", "inconclusive"}, {"insufficient", "accepted"}, {"insufficient", "changes_requested"},
	} {
		v := Result{Class: tc.class, Verdict: tc.verdict, Duration: int64(i + 1), Stages: map[string]*Usage{"review": {Calls: 1, Tokens: new(2), Cost: new(0.25), Unknown: Ratio{Total: 1}}}}
		if i == 3 {
			v.Rejected = []string{"x", "y"}
		}
		v.score(nil, [][]string{{"x", "y"}}, nil)
		m.add(v)
	}
	m.add(Result{Failure: "unavailable"})
	ratio(t, m.Completed, 9, 10)
	ratio(t, m.FalseAcceptance, 2, 4)
	ratio(t, m.FalseBlock, 1, 2)
	ratio(t, m.Lost, 1, 4)
	ratio(t, m.WrongGap, 2, 3)
	ratio(t, *m.Inconclusive["defective"], 1, 4)
	ratio(t, *m.Inconclusive["fixed"], 1, 2)
	ratio(t, *m.Inconclusive["insufficient"], 1, 3)
	if m.Usage.Calls != 9 || *m.Usage.Cost != 2.25 || *m.Usage.Tokens != 18 {
		t.Fatal(m.Usage)
	}
	m.add(Result{Failure: "timeout", Stages: map[string]*Usage{"arbiter": {Calls: 1, Unknown: Ratio{Count: 1, Total: 1}}}})
	if m.Usage.Cost != nil || m.Usage.Tokens != nil {
		t.Fatal("unknown cost became zero")
	}
	ratio(t, m.Usage.Unknown, 1, 10)
}

func TestT53_StrictSuiteAndSeed(t *testing.T) {
	in := fixture(t)
	for _, path := range []string{suitePath, "../../testdata/eval/suite.yaml"} {
		data, err := os.ReadFile(path)
		if err != nil || hash(data) != in.hashes["suite"] {
			t.Fatal("suite copies diverged")
		}
		for _, bad := range []string{"seed: 312\n" + string(data), string(data) + "strategy: A\n", strings.Replace(string(data), "repeats: 1", "repeats: 0", 1)} {
			if config.Decode([]byte(bad), "eval_suite", &suite{}) == nil {
				t.Fatal("invalid suite accepted")
			}
		}
	}
	s := in.suite
	s.Repeats = 2
	a, err := s.order()
	b, _ := s.order()
	s.Seed++
	c, _ := s.order()
	if err != nil || len(a) != 96 || !reflect.DeepEqual(a, b) || reflect.DeepEqual(a, c) {
		t.Fatal("unstable seed or repeat")
	}
	s.Pairs = append(s.Pairs, s.Pairs[0])
	if _, err = s.order(); err == nil {
		t.Fatal("accepted duplicate pair")
	}
}

type forbidden struct{}

func (forbidden) Probe(context.Context, config.Profile) (providers.Capabilities, error) {
	panic("unexpected live probe")
}
func (forbidden) Run(context.Context, providers.Invocation) (providers.Completion, error) {
	panic("unexpected live request")
}

func TestT53_LiveAdmission(t *testing.T) {
	in := fixture(t)
	in.suite.Pairs = in.suite.Pairs[:1]
	in.suite.Gaps = nil
	p := Permission{Config: config.Defaults(), Profile: "p", Provider: forbidden{}, MaxCalls: 96, Preview: &bytes.Buffer{}}
	p.Config.Privacy.AllowedProfiles = []string{"p"}
	v := config.Profile{Model: "explicit", DataClasses: []string{"task", "source", "metadata"}}
	p.Config.Profiles = map[string]config.Profile{"p": v}
	if _, err := in.run(t.Context(), Options{Live: true, Permission: &p}); err == nil {
		t.Fatal("missing data permission")
	}
	v.DataClasses = append(v.DataClasses, "artifacts")
	p.Config.Profiles["p"] = v
	p.MaxCalls = 95
	if _, err := in.run(t.Context(), Options{Live: true, Permission: &p}); err == nil {
		t.Fatal("insufficient series budget")
	}
	p.MaxCalls = 96
	p.Provider = liveProbe{p.Preview.(*bytes.Buffer)}
	if err := p.admit(t.Context(), 2); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
}

type liveProbe struct{ preview *bytes.Buffer }

func (p liveProbe) Probe(context.Context, config.Profile) (providers.Capabilities, error) {
	if !strings.Contains(p.preview.String(), "96") || !strings.Contains(p.preview.String(), "10") {
		panic("missing preview before probe")
	}
	return providers.Capabilities{}, errors.New("unavailable")
}
func (liveProbe) Run(context.Context, providers.Invocation) (providers.Completion, error) {
	panic("unavailable provider")
}

func TestT78_RegistryAndPairIsolation(t *testing.T) {
	in := fixture(t)
	p := in.suite.Pairs[0]
	a, err := capture(in.root, p.Project, p.Variants[0])
	if err != nil {
		t.Fatal(err)
	}
	b, err := capture(in.root, p.Project, p.Variants[1])
	if err != nil {
		t.Fatal(err)
	}
	if a.ID == b.ID || a.BaseSHA != b.BaseSHA {
		t.Fatal("bad pair")
	}
	dir, err := snapshot.Export(t.Context(), a, in.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	for _, f := range a.Files {
		data, err := os.ReadFile(filepath.Join(dir, f.Path))
		if err != nil || !bytes.Equal(data, f.Data) || bytes.Contains(data, []byte("TASKCHECK-SEALED-ANSWER")) {
			t.Fatal(f.Path, err)
		}
		for _, other := range b.Files {
			if f.Path == other.Path && f.OID != other.OID && bytes.Equal(data, other.Data) {
				t.Fatal("paired version in export")
			}
		}
	}
	root := t.TempDir()
	if err = os.CopyFS(root, os.DirFS("../../testdata/registries")); err != nil {
		t.Fatal(err)
	}
	parent := t.TempDir()
	if err = os.Rename(root, filepath.Join(parent, "registries")); err != nil {
		t.Fatal(err)
	}
	fsys := os.DirFS(parent)
	frozen, err := freeze(fsys)
	if err != nil || !maps.Equal(frozen.hashes, in.frozen.hashes) {
		t.Fatal(err)
	}
	path := filepath.Join(parent, "registries", p.Project+".yaml")
	s := frozen.catalogs[p.Project].Service
	late := s.Checks[len(s.Checks)-1]
	late.ID = "late-ticket"
	s.Checks = append(s.Checks, late)
	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = registry.Decode(raw); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if frozen.current(fsys, p.Project) {
		t.Fatal("late edit counted as transfer")
	}
	in.root = registryOverlay{in.root, fsys}
	in.suite.Pairs, in.suite.Gaps = []pair{p}, nil
	r, err := in.run(t.Context(), Options{Now: fixed})
	if err != nil {
		t.Fatal(err)
	}
	project := r.Projects[p.Project]
	if project.After != 1 || project.Transfer || project.Unchanged.Count != 0 || r.Registries[p.Project] != frozen.hashes[p.Project] {
		t.Fatal(project)
	}
	if _, err = freeze(fsys); err == nil {
		t.Fatal("accepted invalid checksum")
	}
}

type registryOverlay struct {
	fs.FS
	modified fs.FS
}

func (r registryOverlay) Open(name string) (fs.File, error) {
	if strings.HasPrefix(name, "registries/") {
		return r.modified.Open(name)
	}
	return r.FS.Open(name)
}
