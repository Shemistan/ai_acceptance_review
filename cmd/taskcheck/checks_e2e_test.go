package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Shemistan/taskcheck/internal/app"
	"github.com/Shemistan/taskcheck/internal/checks"
	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/registry"
	"github.com/Shemistan/taskcheck/internal/store"
)

// Model the read-only Git object protocol. No personal configuration, checkout,
// write, branch labels or paired candidates are visible to the application.
type demoTree struct {
	head, base string
	trees      map[string][]byte
	blobs      map[string][]byte
}

func (g *demoTree) Run(_ context.Context, _, name string, input []byte, args ...string) ([]byte, error) {
	if name != "git" {
		return nil, errors.New("non-Git process")
	}
	last := args[len(args)-1]
	switch {
	case slices.Contains(args, "--show-prefix"), slices.Contains(args, "ls-files"):
		return nil, nil
	case slices.Contains(args, "--verify"):
		ref := strings.TrimSuffix(last, "^{commit}")
		if ref == "HEAD" {
			ref = g.head
		}
		if g.trees[ref] == nil {
			return nil, errors.New("unknown revision")
		}
		return []byte(ref), nil
	case slices.Contains(args, "merge-base"):
		return []byte(g.base), nil
	case slices.Contains(args, "ls-tree"):
		if last == "HEAD" {
			last = g.head
		}
		return g.trees[last], nil
	case slices.Contains(args, "cat-file"):
		var out bytes.Buffer
		for _, id := range strings.Fields(string(input)) {
			data := g.blobs[id]
			if last == "--batch" {
				fmt.Fprintf(&out, "%s blob %d\n%s\n", id, len(data), data)
			} else {
				fmt.Fprintln(&out, len(data))
			}
		}
		return out.Bytes(), nil
	}
	return nil, fmt.Errorf("unexpected Git operation %s", args)
}

func tree(t *testing.T, dir string, blobs map[string][]byte) []byte {
	t.Helper()
	var out bytes.Buffer
	err := fs.WalkDir(os.DirFS(dir), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data := read(t, filepath.Join(dir, path))
		id := fmt.Sprintf("%x", sha256.Sum256(append(fmt.Appendf(nil, "blob %d\x00", len(data)), data...)))
		if blobs != nil {
			blobs[id] = data
		}
		fmt.Fprintf(&out, "100644 blob %s\t%s\x00", id, path)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}
func treeID(t *testing.T, dir string) string {
	return fmt.Sprintf("%x", sha256.Sum256(tree(t, dir, nil)))
}

func demoTime() time.Time { return time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC) }

type reviewDemo struct {
	serial int
	fixture
	git      *demoTree
	model    *scriptedModel
	engine   *replayEngine
	exec     app.Execution
	approved registry.Approval
	live     bool
}

func (d *reviewDemo) load(t *testing.T, variant string) {
	t.Helper()
	project := "../../testdata/projects/" + d.model.project
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(project+"/base")); err != nil {
		t.Fatal(err)
	}
	if variant != "base" {
		cmd := exec.CommandContext(t.Context(), "patch", "-p1", "-s", "-f")
		cmd.Dir = dir
		cmd.Env = []string{"LC_ALL=C", "PATH=/usr/bin:/bin", "TMPDIR=" + t.TempDir()}
		cmd.Stdin = bytes.NewReader(read(t, project+"/patches/topic-"+variant+".patch"))
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("demo patch %s: %v %s", variant, err, output)
		}
	}
	raw := tree(t, dir, d.git.blobs)
	id := fmt.Sprintf("%x", sha256.Sum256(raw))
	d.git.trees[id] = raw
	d.git.head = id
	d.engine.builds[id] = variant
	if variant == "base" {
		d.git.base = id
	}
}
func setupReview(t *testing.T, project, mode string, live bool) *reviewDemo {
	t.Helper()
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("TASKCHECK_CHILD", "")
	t.Setenv("CI", "1")
	d := &reviewDemo{live: live, git: &demoTree{trees: map[string][]byte{}, blobs: map[string][]byte{}}, model: &scriptedModel{project: project, status: mode == "status"}}
	d.fixture = fixture{repo: t.TempDir(), task: filepath.Join(home, "task.md"), answers: filepath.Join(home, "answers.json"), proc: d.git}
	d.engine = &replayEngine{t: t, project: project, root: d.repo, builds: map[string]string{}}
	d.load(t, "base")
	file := project + ".yaml"
	if mode == "partial" {
		file = "orders-partial.yaml"
	}
	const dir = "../../testdata/registries/"
	raw := read(t, dir+file)
	if !strings.Contains(string(read(t, dir+"SHA256SUMS")), fmt.Sprintf("%x  %s\n", sha256.Sum256(raw), file)) {
		t.Fatal("changed registry before ticket")
	}
	svc, err := registry.Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	var allowed []string
	for _, ck := range svc.Checks {
		allowed = append(allowed, ck.ID)
	}
	cfg := string(read(t, "../../testdata/config/solo.yaml"))
	if mode == "parallel" {
		cfg = strings.ReplaceAll(cfg, "parallel: 1", "parallel: 4")
	}
	cfg = strings.Replace(cfg, "[go-tests, card-viewer, csv-viewer, csv-authorized]", "["+strings.Join(allowed, ", ")+"]", 1)
	if (project == "contacts" || project == "members") && !d.model.status {
		cfg += "\npolicy_id: regression\n"
		rule := strings.Replace(string(read(t, contacts+"policy.yaml")), "policy_id: contacts", "policy_id: regression", 1)
		rule = strings.Replace(rule, "    when:", "    effect_type: membership\n    when:", 1)
		if project == "members" {
			rule = strings.Replace(rule, "csv-authorized", "csv-manager", 1)
		}
		write(t, filepath.Join(config.Dir(), "policies/regression.yaml"), []byte(rule))
	}
	write(t, filepath.Join(config.Dir(), "config.yaml"), []byte(cfg))
	c, err := config.Parse([]byte(cfg))
	if err != nil {
		t.Fatal(err)
	}
	files, err := registry.Open(d.repo)
	if err != nil {
		t.Fatal(err)
	}
	if mode != "missing-registry" {
		d.approved, err = registry.Approve(t.Context(), files, svc, files.Project(), registry.Settings(c), "owner", demoTime, func(string) bool { return true })
		if err != nil {
			t.Fatal(err)
		}
	}
	// Only now reveal the ticket. Never add an operation after this point.
	write(t, d.task, []byte(d.model.ticket()))
	write(t, d.answers, []byte(`{"review":[]}`))
	d.approve(t)
	if !live {
		d.exec.Open = d.engine.open
		if project == "web" {
			d.exec.Web = replayReferences(t, mode)
		}
	}
	if mode == "no-engine" {
		d.exec.Open = func(context.Context, string) (checks.Runner, error) {
			return checks.Runner{}, errors.New("unavailable")
		}
	}
	return d
}
func (d *reviewDemo) args(command string) []string {
	args := []string{command, "--task", d.task, "--demo", d.answers, "--repo", d.repo, "--base", d.git.base, "--checks", "sandbox"}
	if command == "plan" {
		args = append(args, "--explain")
	}
	return args
}
func (d *reviewDemo) dispatch(t *testing.T, want int, dst any, args ...string) []byte {
	t.Helper()
	if !slices.Contains(args, "--format") {
		args = append(args, "--format", "json")
	}
	o, err := parse(args)
	if err != nil {
		t.Fatal(err)
	}
	if !d.live {
		o.now = demoTime
		o.newID = func() string { d.serial++; return fmt.Sprintf("demo-%06d", d.serial) }
	}
	o.execution = d.exec
	o.demoProvider = d.model
	var buf bytes.Buffer
	code, err := execute(t.Context(), o, nil, &buf, d.proc)
	if err != nil {
		t.Fatalf("%s: exit=%d: %v", args[0], code, err)
	}
	if dst != nil {
		if err = json.Unmarshal(buf.Bytes(), dst); err != nil {
			t.Fatal(err)
		}
	}
	if code != want {
		if report, ok := dst.(*domain.Report); ok {
			t.Logf("gaps %+v, jobs %+v", report.Gaps, report.Jobs)
			for _, v := range report.Observations {
				t.Log(v.Assertion, v.Result, v.Reason, v.Verified)
			}
		}
		t.Fatalf("%s: got %d want %d", args[0], code, want)
	}
	return buf.Bytes()
}
func (d *reviewDemo) review(t *testing.T, variant string, want int) domain.Report {
	t.Helper()
	d.load(t, variant)
	var r domain.Report
	d.dispatch(t, want, &r, d.args("review")...)
	if d.approved.Digest != "" {
		files, err := registry.Open(d.repo)
		if err != nil {
			t.Fatal(err)
		}
		after, err := files.Load(t.Context(), d.model.project)
		if err != nil || after.Digest != d.approved.Digest {
			t.Fatal("registry changed after ticket")
		}
	}
	if !r.Simulation || r.Evaluation || r.Exit != want || r.Snapshot == "" || r.Freshness != "current" || r.Registries[d.model.project] != d.approved.Digest {
		t.Fatalf("invalid run: %s %s %s", r.Execution, r.Freshness, r.Registries)
	}
	if len(r.Observations) > 0 && d.model.project != "web" {
		expected := "replay"
		if d.live {
			expected = "real"
		}
		if r.Execution != expected {
			t.Fatalf("execution=%s", r.Execution)
		}
	}
	if want == 10 && (len(r.Findings) == 0 || !slices.Contains(r.Findings[0].Reviewers, "kernel") || len(r.Findings[0].Basis) == 0) {
		t.Fatal("missing kernel finding")
	}
	if want == 20 && (r.Complete || len(r.Gaps) == 0) {
		t.Fatal("missing gap")
	}
	if want == 0 && (!r.Complete || len(r.Gaps) > 0) {
		t.Fatal(r.Gaps)
	}
	state, _ := store.Dir()
	for _, id := range r.Evidence {
		raw := read(t, filepath.Join(state, "runs", r.RunID, "evidence", id+".json"))
		if fmt.Sprintf("E-%x", sha256.Sum256(raw)) != id || bytes.Contains(raw, []byte("55501")) {
			t.Fatal("unsafe or mismatched artifact")
		}
	}
	if entries, err := os.ReadDir(d.repo); err != nil || len(entries) != 0 {
		t.Fatal("checkout modified")
	}
	return r
}
func observation(t *testing.T, r domain.Report, id string) domain.Observation {
	t.Helper()
	for _, v := range r.Observations {
		if v.Assertion == id && v.Sample == "candidate" {
			return v
		}
	}
	t.Fatalf("%s absent. Gaps %+v", id, r.Gaps)
	return domain.Observation{}
}
func TestT21_T34_T35_T37_T50_T67_T78_ReplayContacts(t *testing.T) { contactsCases(t, false) }
func contactsCases(t *testing.T, live bool) {
	d := setupReview(t, "contacts", "", live)
	bad := d.review(t, "a", 10)
	if observation(t, bad, "export").Result != "violated" || observation(t, bad, "api").Result != "satisfied" || observation(t, bad, "privileged").Result != "satisfied" {
		t.Fatal(bad.Observations)
	}
	if !slices.ContainsFunc(d.model.reviews, func(p app.ReviewPacket) bool {
		return slices.ContainsFunc(p.Observations, func(v domain.Observation) bool {
			return v.Assertion == "export" && v.Result == "violated" && len(v.Evidence) > 0
		})
	}) {
		t.Fatal("reviewer did not receive the artifact")
	}
	fixed := d.review(t, "b", 0)
	if fixed.Registries["contacts"] != bad.Registries["contacts"] {
		t.Fatal("registry changed")
	}
	if observation(t, d.review(t, "c", 10), "export").Result != "violated" {
		t.Fatal("formatted phone")
	}
	if observation(t, d.review(t, "k", 10), "api").Result != "violated" {
		t.Fatal("API leak")
	}
	if observation(t, d.review(t, "l", 20), "export").Result != "not_observed" {
		t.Fatal("empty CSV")
	}
	status := setupReview(t, "contacts", "status", live)
	if observation(t, status.review(t, "n", 10), "status").Comparator != "status_equals" {
		t.Fatal("status")
	}
	if !live {
		status.engine.builds[status.git.head] = "auth"
		var missing domain.Report
		status.dispatch(t, 20, &missing, status.args("review")...)
		if v := observation(t, missing, "status"); v.Verified || v.Result == "violated" {
			t.Fatal(v)
		}
	}
	unavailable := setupReview(t, "contacts", "no-engine", live)
	gap := unavailable.review(t, "b", 20)
	if gap.Execution != "none" || gap.Coverage.Completed == 0 || len(gap.Observations) != 0 {
		t.Fatal("static review not preserved")
	}
	args := unavailable.args("review")
	args[len(args)-1] = "off"
	unavailable.exec.Open = func(context.Context, string) (checks.Runner, error) {
		t.Fatal("opened Docker with --checks off")
		return checks.Runner{}, nil
	}
	var off domain.Report
	unavailable.dispatch(t, 20, &off, args...)
	if off.Execution != "none" || off.Coverage.Completed == 0 || len(off.Observations) != 0 || !slices.ContainsFunc(off.Gaps, func(g domain.Gap) bool { return g.Code == "checks_off" }) {
		t.Fatal("checks off", off.Gaps)
	}
	setupReview(t, "contacts", "missing-registry", live).review(t, "b", 20)
}
func TestT45_ReplayMembers(t *testing.T) { membersCases(t, false) }
func membersCases(t *testing.T, live bool) {
	d := setupReview(t, "members", "", live)
	d.review(t, "a", 10)
	d.review(t, "b", 0)
	setupReview(t, "members", "missing-registry", live).review(t, "b", 20)
}
func TestT57_T69_T78_ReplayOrders(t *testing.T) { ordersCases(t, false) }
func ordersCases(t *testing.T, live bool) {
	d := setupReview(t, "orders", "", live)
	for _, tc := range []struct {
		version string
		code    int
	}{{"a", 10}, {"b", 0}, {"c", 10}, {"c", 10}} {
		r := d.review(t, tc.version, tc.code)
		t.Logf("orders %s execution=%s observations=%d %s (%d)", tc.version, r.Execution, len(r.Observations), r.Verdict, r.Exit)
		if len(r.Observations) != 4 {
			t.Fatal("expected four projections")
		}
		for _, id := range []string{"json0", "json1", "csv0", "csv1"} {
			v := observation(t, r, id)
			if strings.HasSuffix(id, "1") != bytes.Contains(v.Actual, []byte(`"include_archived":true`)) || bytes.Contains(v.Actual, []byte(`"include_archived":false`)) {
				t.Fatal(id, string(v.Actual))
			}
			if tc.version == "c" && strings.HasSuffix(id, "0") && (!bytes.Contains(v.Actual, []byte("a.id")) || !bytes.Contains(v.Actual, []byte("b.id"))) {
				t.Fatal(string(v.Actual))
			}
		}
	}
	gap := setupReview(t, "orders", "partial", live).review(t, "b", 20)
	t.Logf("orders partial execution=%s observations=%d %s (%d)", gap.Execution, len(gap.Observations), gap.Verdict, gap.Exit)
	if len(gap.Obligations) != 4 || len(gap.Observations) != 2 || gap.Criteria[2].Status != "not_verified" || gap.Criteria[3].Status != "not_verified" {
		t.Fatal("lost CSV obligations")
	}
}
func TestT73_T74_T75_ReplayLearning(t *testing.T) { learningCases(t, false) }
func learningCases(t *testing.T, live bool) {
	d := setupReview(t, "learning", "", live)
	for _, tc := range []struct {
		version, assertion, result string
		code                       int
	}{
		{"a", "progress", "violated", 10}, {"b", "again", "satisfied", 0}, {"c", "still", "violated", 10}, {"d", "private", "violated", 10}, {"e", "right", "invalid", 20}, {"f", "right", "invalid", 20},
	} {
		r := d.review(t, tc.version, tc.code)
		v := observation(t, r, tc.assertion)
		if v.Actor == "" || v.Session == "" || v.Result != tc.result {
			t.Fatal(tc)
		}
	}
	// An embedded client shares the build, but HTTP never establishes a UI claim.
	d.model.requireUI = true
	incomplete := d.review(t, "b", 20)
	if incomplete.Criteria[5].Status != "not_verified" || observation(t, incomplete, "progress").Result != "satisfied" {
		t.Fatal("API substituted for UI")
	}
}
func TestT70_T71_T72_ReplayWeb(t *testing.T) {
	d := setupReview(t, "web", "", false)
	bad := d.review(t, "a", 10)
	if observation(t, bad, "narrow-bounds").Result != "violated" || observation(t, bad, "wide-bounds").Result != "satisfied" || observation(t, bad, "narrow-filtered").Result != "satisfied" || observation(t, bad, "narrow-panel").Result != "violated" {
		t.Fatal("narrow geometry")
	}
	d.review(t, "b", 0)
	wrong := d.review(t, "c", 10)
	if observation(t, wrong, "wide-panel").Result != "satisfied" || observation(t, wrong, "narrow-filtered").Result != "violated" {
		t.Fatal("visual result masked behavior")
	}
	for mode, result := range map[string]string{"missing": "not_observed", "stale": "invalid"} {
		r := setupReview(t, "web", mode, false).review(t, "b", 20)
		if observation(t, r, "narrow-panel").Result != result || observation(t, r, "wide-panel").Result != "satisfied" || observation(t, r, "narrow-filtered").Result != "satisfied" {
			t.Fatal(mode)
		}
	}
}

func TestT49_ReplayFullRecheck(t *testing.T) { recheckCases(t, false) }
func recheckCases(t *testing.T, live bool) {
	d := setupReview(t, "contacts", "", live)
	d.load(t, "a")
	var p, edited domain.Plan
	d.dispatch(t, 0, &p, d.args("plan")...)
	var script json.RawMessage
	for _, s := range p.Scenarios {
		if s.ID == "csv-viewer" {
			script = bytes.Replace(s.Script, []byte(`"assertion_id":"export"`), []byte(`"assertion_id":"owner-export"`), 1)
		}
	}
	path := filepath.Join(config.Dir(), "edit.json")
	write(t, path, fmt.Appendf(nil, `{"version":1,"reason":"Уточнить контроль выгрузки","changes":[{"op":"replace_scenario","scenario_id":"csv-viewer","check_id":"csv-viewer","criterion_ids":["AC-02"],"script":%s}]}`, script))
	d.dispatch(t, 0, &edited, "plan", "--revise", p.ID, "--patch", path)
	var bad, fixed, unavailable domain.Report
	d.dispatch(t, 10, &bad, "review", "--plan", edited.ID)
	d.load(t, "b")
	d.dispatch(t, 0, &fixed, "recheck", bad.RunID, "--full", "--head", "HEAD", "--checks", "sandbox")
	old := observation(t, bad, "owner-export")
	fresh := observation(t, fixed, "owner-export")
	if fixed.Edit == nil || fixed.Edit.Reason != edited.Edit.Reason || fixed.Budget == bad.Budget || fixed.ParentRun == nil || *fixed.ParentRun != bad.RunID || fixed.Recheck[bad.Findings[0].ID] != "fixed" || old.Result != "violated" || fresh.Result != "satisfied" || old.Snapshot == fresh.Snapshot || fresh.Snapshot != fixed.Snapshot || old.Evidence[0] == fresh.Evidence[0] {
		t.Fatal("lost edit, control or new evidence", fixed.Recheck)
	}
	if !slices.ContainsFunc(fixed.Observations, func(v domain.Observation) bool {
		return v.Sample == "control" && v.Snapshot == bad.Snapshot && v.Assertion == "owner-export" && v.Result == "violated" && !v.Verified
	}) {
		t.Fatal("control absent")
	}
	d.dispatch(t, 20, &unavailable, "recheck", bad.RunID, "--full", "--checks", "off")
	if unavailable.Recheck[bad.Findings[0].ID] != "not_rechecked" || len(unavailable.Observations) > 0 {
		t.Fatal(unavailable.Recheck)
	}
}
func TestT21_ReplayExamples(t *testing.T) {
	dir := os.Getenv("TASKCHECK_REPORT_EXAMPLES")
	if dir == "" {
		return
	}
	d := setupReview(t, "contacts", "", false)
	save := func(r domain.Report) {
		if r.Execution != "replay" {
			t.Fatal(r.Execution)
		}
		var stored domain.Report
		d.dispatch(t, 0, &stored, "report", r.RunID)
		if stored.Exit != r.Exit || stored.Freshness != "current" || stored.Verdict != r.Verdict {
			t.Fatal("report did not round trip")
		}
		data, err := json.MarshalIndent(stored, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(dir, r.Verdict+".json"), append(data, '\n'))
		md := d.dispatch(t, 0, nil, "report", r.RunID, "--format", "md")
		// Empty optional fields can leave spaces at the ends of exported lines.
		write(t, filepath.Join(dir, r.Verdict+".md"), regexp.MustCompile(`(?m)[ \t]+$`).ReplaceAll(md, nil))
		t.Logf("simulation=true execution=replay %s (%d)", r.Verdict, r.Exit)
	}
	bad := d.review(t, "a", 10)
	save(bad)
	d.load(t, "b")
	var accepted domain.Report
	d.dispatch(t, 0, &accepted, "recheck", bad.RunID, "--full", "--head", "HEAD", "--checks", "sandbox")
	if accepted.Recheck[bad.Findings[0].ID] != "fixed" {
		t.Fatal("expected fresh control")
	}
	save(accepted)
	save(d.review(t, "l", 20))
}

func TestT37_ReplayBlockerOrder(t *testing.T) {
	d := setupReview(t, "contacts", "parallel", false)
	first, second := "backend-developer", "security-engineer"
	var initial domain.Finding
	for i := 0; i < 2; i++ {
		m := d.model
		m.first, m.second, m.gate = first, second, make(chan (<-chan struct{}), 1)
		m.completed, m.reviews = nil, nil
		r := d.review(t, "a", 10)
		if !slices.Equal(m.completed, []string{first, second}) || len(r.Findings) != 1 {
			t.Fatal("unexpected order or finding", m.completed)
		}
		if i == 1 && (r.Findings[0].ID != initial.ID || !slices.Equal(r.Findings[0].Basis, initial.Basis)) {
			t.Fatal("order changed blocking basis")
		}
		initial = r.Findings[0]
		first, second = second, first
	}
}

func TestT42_ReplayRepeatedRead(t *testing.T) {
	d := setupReview(t, "contacts", "", false)
	d.model.repeat = true
	r := d.review(t, "j", 10)
	if observation(t, r, "export").Result != "violated" || observation(t, r, "repeat").Result != "satisfied" {
		t.Fatal("lost repeated observation")
	}
}

func TestT78_ReplayRegistryDrift(t *testing.T) {
	d := setupReview(t, "orders", "partial", false)
	d.load(t, "b")
	var p domain.Plan
	d.dispatch(t, 0, &p, d.args("plan")...)
	files, err := registry.Open(d.repo)
	if err != nil {
		t.Fatal(err)
	}
	svc, err := registry.Decode(read(t, "../../testdata/registries/orders.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	svc.Revision++
	changed, err := registry.Approve(t.Context(), files, svc, files.Project(), d.approved.Settings, "owner", demoTime, func(string) bool { return true })
	if err != nil || changed.Digest == p.Registries["orders"] {
		t.Fatal("registry update failed", err)
	}
	o, err := parse([]string{"review", "--plan", p.ID, "--format", "json"})
	if err != nil {
		t.Fatal(err)
	}
	o.execution = d.exec
	o.demoProvider = d.model
	var buf bytes.Buffer
	code, err := execute(t.Context(), o, nil, &buf, d.proc)
	if code != 2 || !errors.Is(err, store.ErrConflict) || len(d.engine.requests) > 0 {
		t.Fatal("late operation counted for transfer", code, err)
	}
}
