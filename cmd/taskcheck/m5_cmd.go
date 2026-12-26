package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/Shemistan/taskcheck/internal/app"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/evidence"
	"github.com/Shemistan/taskcheck/internal/feedback"
	"github.com/Shemistan/taskcheck/internal/memory"
	"github.com/Shemistan/taskcheck/internal/recheck"
	"github.com/Shemistan/taskcheck/internal/recheck/review"
	"github.com/Shemistan/taskcheck/internal/report"
	"github.com/Shemistan/taskcheck/internal/runner"
	"github.com/Shemistan/taskcheck/internal/snapshot"
	"github.com/Shemistan/taskcheck/internal/stats"
	"github.com/Shemistan/taskcheck/internal/store"
	"github.com/Shemistan/taskcheck/prompts"
)

type selectiveKey struct{}

// m5Command is called after the host and nested-command checks in execute.
func m5Command(ctx context.Context, o options, in io.Reader, out io.Writer, proc runner.Process) (int, error) {
	root, err := store.Dir()
	if err != nil {
		return failure(err)
	}
	if o.command == "report" {
		if o.get("format") != "html" || !o.has("out") || !o.only("format out non-interactive") {
			return 2, errors.New("нужны --format html и --out")
		}
		raw, meta, err := report.SavedHTML(ctx, root, o.args[0])
		if err != nil {
			return failure(err)
		}
		if meta.Project == "" {
			return 2, store.ErrConflict
		}
		f, err := openExport(meta.Project, o.get("out"), true)
		if err != nil {
			return 4, errors.New("--out: нужен новый файл вне рабочей копии")
		}
		_, err = f.Write(raw)
		if err = errors.Join(err, f.Close()); err != nil {
			return failure(err)
		}
		return 0, nil
	}
	s, err := openSession(o, in, out, proc)
	if err != nil {
		return failure(err)
	}
	defer s.db.Close()
	if o.command == "recheck" {
		if !id.MatchString(o.args[0]) {
			return 2, store.ErrMissing
		}
		return s.recheck(context.WithValue(ctx, selectiveKey{}, !o.has("full")))
	}
	owner := "uid:" + strconv.Itoa(os.Getuid())
	if o.command == "feedback" {
		if !o.only("decision reason assertion criterion non-interactive") {
			return 2, errors.New("unsupported: feedback parameters")
		}
		r, _, err := report.SavedReview(ctx, root, o.args[0])
		if err != nil {
			return failure(err)
		}
		input := feedback.Input{Assertion: o.get("assertion"), Decision: o.get("decision"), Reason: o.get("reason")}
		if len(o.args) == 2 {
			input.Finding = o.args[1]
		}
		err = memory.Annotate(ctx, s.db, r, input, o.get("criterion"), owner, s.now, s.id)
		if err != nil {
			if errors.Is(err, feedback.ErrTarget) || errors.Is(err, feedback.ErrDecision) || errors.Is(err, feedback.ErrReason) {
				return 2, err
			}
			return failure(err)
		}
		if _, err = fmt.Fprintln(out, "Отзыв сохранён. Исходный отчёт и вердикт не изменены."); err != nil {
			return failure(err)
		}
		return 0, nil
	}
	db, err := memory.Open(ctx, root, s.now)
	if err != nil {
		return failure(err)
	}
	defer db.Close()
	repo, err := canonical(".")
	if err != nil {
		return failure(err)
	}
	project := domain.Digest(repo)
	var value any
	if !o.only("by run format out non-interactive memory stats") {
		return 2, errors.New("unsupported: параметры команды")
	}
	switch o.command {
	case "memory list":
		value, err = db.List(ctx, project)
	case "memory approve", "memory forget":
		if !id.MatchString(o.args[0]) || o.has("out") {
			return 2, store.ErrConflict
		}
		if o.command == "memory approve" {
			err = db.Approve(ctx, project, o.args[0], owner)
		} else {
			err = db.Forget(ctx, project, o.args[0])
		}
		value = map[string]string{"action": o.command, "id": o.args[0]}
	case "purge":
		if !id.MatchString(o.get("run")) || o.has("out") {
			return 2, store.ErrConflict
		}
		p, e := db.Preview(ctx, o.get("run"))
		if e != nil {
			return failure(e)
		}
		p.Memory, p.Stats = o.has("memory"), o.has("stats")
		raw, _ := json.Marshal(p)
		removed := false
		if s.terminal() && s.confirm(string(raw)) {
			if err = db.Purge(ctx, p); err != nil {
				return failure(err)
			}
			removed = true
		}
		value = struct {
			memory.Preview
			Removed bool `json:"removed"`
		}{p, removed}
	case "stats":
		samples, e := db.Samples(ctx, project)
		if e != nil {
			return failure(e)
		}
		var by []string
		if o.has("by") {
			by = strings.Split(o.get("by"), ",")
		}
		value, err = stats.Aggregate(samples, by, 20)
		if err != nil {
			return 2, err
		}
	default:
		return 2, errors.New("unsupported: M5 command")
	}
	if err != nil {
		return failure(err)
	}
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return failure(err)
	}
	return s.write(repo, "", value, "~~~json\n"+string(raw)+"\n~~~", report.Summary{}, 0)
}

// The current OCI recipe builds the entire root. Use all its files unless
// the trusted build system can supply a narrower transitive dependency set.
func m5Graph(engine app.Engine, saved app.Saved, snap snapshot.Snapshot) recheck.Graph {
	p := saved.Plan
	deps := map[string]recheck.Dependencies{}
	for _, item := range p.Scenarios {
		c, err := engine.Catalogs.Compile(p, item, saved.Rules, saved.Config.Checks.Allowed)
		if err != nil {
			continue
		}
		if c.Check.Executor == "go" {
			// Go tests are compulsory executions, never a source of reused observations.
			d := recheck.Dependencies{Regression: true, Files: recheck.UnitFiles(snap, p.Discovery, nil), Roles: []string{"measurement"}, Build: domain.Digest(c.Approval.Service.Processes), Runner: c.Check.Image, Flags: domain.Digest(c.Check.Env), Comparator: domain.Digest(c.Check), Principal: domain.Digest(c.Approval.Service.Roles)}
			for _, o := range p.Obligations {
				if slices.Contains(item.Criteria, o.Criterion) {
					d.Obligations = append(d.Obligations, o.ID)
				}
			}
			deps[item.ID] = d
			continue
		}
		d := recheck.Dependencies{Files: recheck.UnitFiles(snap, p.Discovery, c.Plan.Units), Build: domain.Digest(c.Approval.Service.Processes), Runner: c.Check.Image,
			Comparator: c.Plan.Digest, Principal: domain.Digest(c.Approval.Service.Roles), Routes: map[string][]string{}}
		if len(c.Check.Env) == 0 {
			d.Flags = domain.Digest(c.Check.Env)
		}
		for _, a := range c.Plan.Assertions {
			d.Obligations = append(d.Obligations, a.Obligation)
			step, _, _ := strings.Cut(a.Actual.Ref, ".")
			for _, action := range c.Plan.Actions {
				if action.ID != step {
					continue
				}
				for _, op := range c.Check.Operations {
					if op.ID != action.Operation {
						continue
					}
					for _, discovered := range p.Discovery.Interfaces {
						if op.Path == discovered.Path && (op.Method == discovered.Method || discovered.Method == "ANY") {
							d.Routes[discovered.ID] = append(d.Routes[discovered.ID], a.ID)
						}
					}
				}
			}
		}
		for _, a := range p.Assignments {
			if slices.Contains(a.Scenarios, item.ID) || slices.ContainsFunc(a.Obligations, func(o string) bool { return slices.Contains(d.Obligations, o) }) {
				d.Roles = append(d.Roles, a.Role)
			}
		}
		if len(d.Roles) == 0 {
			d.Roles = []string{"measurement"}
		}
		for _, rule := range saved.Rules {
			if slices.Contains(rule.Checks, item.Check) {
				d.Regression = true
			}
		}
		deps[item.ID] = d
	}
	settings := domain.Digest([]any{saved.Binding.SettingsHash, saved.Binding.DemoHash, saved.Config, saved.Rules, prompts.Service, prompts.Review})
	return recheck.Build(p, snap, settings, runtime.GOOS+"/"+runtime.GOARCH+"/"+runtime.Version(), deps)
}

// m5Review replaces the Review call in perform, after the normal fresh Build.
// A legacy run without a graph is eligible only for a full repeat.
func (s *session) m5Review(ctx context.Context, engine app.Engine, saved app.Saved, snap snapshot.Snapshot) (domain.Report, error) {
	root, err := store.Dir()
	if err != nil {
		return domain.Report{}, err
	}
	db, err := memory.Open(ctx, root, s.now)
	if err != nil {
		return domain.Report{}, err
	}
	defer db.Close()
	graph := m5Graph(engine, saved, snap)
	if len(saved.Plan.Subjects) != 1 || len(saved.Plan.Subjects[0].Files) != len(snap.Files) {
		// Never persist excluded filenames.
		graph.Unknown = true
		graph.Files = nil
		graph.Consumers = nil
		for id, n := range graph.Scenarios {
			n.Files = nil
			graph.Scenarios[id] = n
		}
	}
	runReview := func(ctx context.Context, p domain.Plan) (domain.Report, error) {
		work := saved
		work.Plan = p
		return engine.Review(ctx, work, snap)
	}
	var r domain.Report
	var selection recheck.Selection
	var sources []string
	if saved.Config.Memory.Enabled && s.parent != "" {
		hints, e := db.ForPlan(ctx, domain.Digest(saved.Binding.Git.Repo), graph.Requirements, "", false)
		if e != nil {
			return r, e
		}
		for _, entry := range hints {
			if entry.Kind == "recurring" {
				for id, node := range graph.Scenarios {
					if slices.Contains(node.Obligations, entry.Obligation) {
						node.Regression = true
						graph.Scenarios[id] = node
					}
				}
			}
		}
	}
	if s.parent == "" {
		r, err = runReview(ctx, saved.Plan)
	} else {
		var history []domain.Report
		seen := map[string]bool{}
		for key := s.parent; key != ""; {
			if seen[key] {
				return r, store.ErrConflict
			}
			seen[key] = true
			parent, meta, e := report.SavedReview(ctx, root, key)
			if errors.Is(e, store.ErrMissing) && len(history) > 0 {
				break
			}
			if e != nil {
				return r, e
			}
			if meta.Project != saved.Binding.Git.Repo {
				return r, store.ErrConflict
			}
			history = append(history, parent)
			if parent.ParentRun == nil {
				break
			}
			key = *parent.ParentRun
		}
		slices.Reverse(history)
		var old recheck.Graph
		selective, _ := ctx.Value(selectiveKey{}).(bool)
		lost, e := db.Lost(ctx, s.parent)
		if e != nil {
			return r, e
		}
		if lost || db.Stage(ctx, s.parent, "m5:graph", &old) != nil {
			old.Unknown = true
		}
		var files recheck.Reader
		if selective && !old.Unknown {
			dir, e := recheck.OpenEvidence(root, s.parent)
			if e == nil {
				defer dir.Close()
				files = evidence.Files{Root: dir, Prefix: "E-"}
			}
		}
		r, selection, err = review.Execute(ctx, saved.Plan, history, old, graph, files, !selective, saved.Config.Verdict.Block, s.now, runReview)
		if err == nil {
			if len(selection.Links) > 0 {
				sources = []string{s.parent}
			}
			if selection.Full {
				r.Limitations = append(r.Limitations, "Полный повтор без переноса доказательств. "+selection.Reason)
			}
			err = s.db.Stage(ctx, engine.Run, "m5:selection", selection)
		}
	}
	if err != nil {
		return r, err
	}
	if err = s.db.Stage(ctx, engine.Run, "m5:graph", graph); err != nil {
		return r, err
	}
	project := domain.Digest(saved.Binding.Git.Repo)
	r.RunID = engine.Run
	var samples []stats.Sample
	if !r.Simulation && !r.Evaluation {
		samples = stats.Samples(project, domain.Digest(prompts.Review), r)
		if err = db.Durations(ctx, engine.Run, samples); err != nil {
			return r, err
		}
	}
	if err = db.Record(ctx, project, engine.Run, samples, sources); err != nil {
		return r, err
	}
	if saved.Config.Memory.Enabled && !r.Simulation && !r.Evaluation {
		for _, f := range r.Findings {
			if f.Status != "confirmed" || f.Fingerprint == "" {
				continue
			}
			entry := memory.Entry{ID: f.ID, Kind: "recurring", Text: f.Title, Source: engine.Run, Scope: graph.Requirements, Review: s.now().AddDate(0, 0, saved.Config.Privacy.RetentionDays)}
			for _, o := range r.Obligations {
				if o.ID == f.Cause {
					entry.Obligation = o.ID
				}
			}
			if err = db.Propose(ctx, project, entry); err != nil {
				r.Limitations = append(r.Limitations, "Не удалось сохранить предложение проверки в памяти проекта.")
			}
		}
	}
	return r, nil
}
