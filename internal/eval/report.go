package eval

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"slices"

	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/schemas/v1"
	"gopkg.in/yaml.v3"
)

type Report struct {
	Version        int                 `json:"schema_version"`
	SuiteVersion   int                 `json:"suite_version"`
	Seed           int64               `json:"seed"`
	Repeats        int                 `json:"repeats"`
	Tasks          int                 `json:"independent_tasks"`
	Evaluation     bool                `json:"evaluation"`
	Simulation     bool                `json:"simulation"`
	Execution      string              `json:"execution"`
	LiveSkipped    string              `json:"live_skipped,omitempty"`
	Profile        string              `json:"profile,omitempty"`
	RequestedModel string              `json:"requested_model,omitempty"`
	Models         []string            `json:"observed_models,omitempty"`
	ModelChange    bool                `json:"model_change"`
	Inputs         map[string]string   `json:"input_sha256"`
	Registries     map[string]string   `json:"registry_sha256"`
	Strategies     map[string]*Metrics `json:"strategies"`
	Additional     map[string]*Metrics `json:"additional"`
	Common         map[string]*Metrics `json:"common"`
	Exclusions     map[string]int      `json:"exclusions"`
	Projects       map[string]*Project `json:"projects"`
	Results        []Result            `json:"results"`
}

type Event struct {
	Stage    string `json:"stage"`
	Decision string `json:"decision"`
	Finding  string `json:"finding_id,omitempty"`
}

type Result struct {
	Strategy    string            `json:"strategy"`
	Pair        string            `json:"pair"`
	Project     string            `json:"project"`
	Repeat      int               `json:"repeat"`
	Condition   string            `json:"condition,omitempty"`
	Base        string            `json:"base_sha256"`
	Snapshot    string            `json:"snapshot_id"`
	Task        string            `json:"task_sha256"`
	Registry    string            `json:"registry_sha256"`
	Execution   string            `json:"execution"`
	Simulation  bool              `json:"simulation"`
	Evaluation  bool              `json:"evaluation"`
	Verdict     string            `json:"verdict,omitempty"`
	Exit        int               `json:"exit_code"`
	Complete    bool              `json:"complete"`
	Class       string            `json:"class"`
	Failure     string            `json:"failure,omitempty"`
	Duration    int64             `json:"duration_ms"`
	Stages      map[string]*Usage `json:"stages"`
	Gaps        []string          `json:"gaps,omitempty"`
	Events      []Event           `json:"events,omitempty"`
	Extracted   []string          `json:"extracted,omitempty"`
	Planned     []string          `json:"planned,omitempty"`
	Observed    []string          `json:"observed,omitempty"`
	Violations  []string          `json:"violations,omitempty"`
	Rejected    []string          `json:"rejected,omitempty"`
	Second      []string          `json:"second_only,omitempty"`
	Losses      map[string]string `json:"losses,omitempty"`
	Models      []string          `json:"models,omitempty"`
	Unavailable []string          `json:"unavailable,omitempty"`

	sample                                   sample
	measured                                 int64
	duplicate                                bool
	charged                                  bool
	assigned                                 []string
	compared                                 []string
	expected, available, covered, accessible int
	defects, missed, lost, extra, ambiguous  int
	reviewers, successful                    int
}

type Ratio struct {
	Count int      `json:"count"`
	Total int      `json:"total"`
	Rate  *float64 `json:"rate"`
}

func (r *Ratio) add(n, total int) {
	r.Count += n
	r.Total += total
	if r.Total != 0 {
		r.Rate = new(float64(r.Count) / float64(r.Total))
	}
}
func (r *Ratio) observe(hit bool) {
	if hit {
		r.add(1, 1)
	} else {
		r.add(0, 1)
	}
}

type Usage struct {
	Calls   int      `json:"calls"`
	Cost    *float64 `json:"cost_usd"`
	Tokens  *int     `json:"tokens"`
	Unknown Ratio    `json:"unknown_prices"`
}

func usage() *Usage { return &Usage{Cost: new(float64), Tokens: new(int)} }
func (u *Usage) add(v Usage) {
	u.Calls += v.Calls
	if u.Cost == nil || v.Cost == nil {
		u.Cost = nil
	} else {
		*u.Cost += *v.Cost
	}
	if u.Tokens == nil || v.Tokens == nil {
		u.Tokens = nil
	} else {
		*u.Tokens += *v.Tokens
	}
	u.Unknown.add(v.Unknown.Count, v.Unknown.Total)
}

type Metrics struct {
	Completed       Ratio             `json:"completed"`
	Complete        Ratio             `json:"complete"`
	FalseAcceptance Ratio             `json:"false_acceptance"`
	FalseBlock      Ratio             `json:"false_block"`
	Inconclusive    map[string]*Ratio `json:"inconclusive"`
	WrongGap        Ratio             `json:"wrong_insufficient"`
	Missed          Ratio             `json:"missed_defects"`
	Lost            Ratio             `json:"arbitration_losses"`
	Extra           Ratio             `json:"second_reviewer"`
	Ambiguous       int               `json:"ambiguous_matches"`
	Planning        Ratio             `json:"planning"`
	Accessible      Ratio             `json:"accessible_planning"`
	Failures        map[string]int    `json:"failures"`
	Gaps            map[string]int    `json:"gaps"`
	Losses          map[string]int    `json:"first_loss"`
	Usage           *Usage            `json:"usage"`
	Stages          map[string]*Usage `json:"stages"`
	P50             *int64            `json:"p50_ms"`
	P95             *int64            `json:"p95_ms"`
	times           []int64
}
type Project struct {
	Setup          *int64 `json:"setup_ms"`
	First          *int64 `json:"first_check_ms"`
	Before         *int   `json:"edits_before"`
	After          int    `json:"edits_after"`
	Unchanged      Ratio  `json:"tasks_without_edits"`
	Planning       Ratio  `json:"planning"`
	Justified      Ratio  `json:"justified_assignments"`
	PaidDuplicates int    `json:"paid_duplicates"`
	Missing        int    `json:"missing_competencies"`
	Transfer       bool   `json:"independent_transfer"`
}

func summaries(control bool) map[string]*Metrics {
	out := map[string]*Metrics{}
	for _, s := range strategies {
		if s.id == "0" && !control {
			continue
		}
		out[s.id] = &Metrics{Usage: usage(), Stages: map[string]*Usage{}, Inconclusive: map[string]*Ratio{"defective": {}, "fixed": {}, "insufficient": {}}, Failures: map[string]int{}, Gaps: map[string]int{}, Losses: map[string]int{}}
	}
	return out
}

func (a *assessment) result(r domain.Report, ms int64, registry string) Result {
	out := Result{Strategy: a.id, Pair: a.sample.ID, Project: a.sample.Project, Repeat: a.sample.repeat, Condition: a.sample.condition,
		Base: a.snap.BaseSHA, Snapshot: r.Snapshot, Task: r.Sources[0].Digest, Registry: registry, Execution: r.Execution,
		Evaluation: r.Evaluation, Simulation: r.Simulation, Verdict: r.Verdict, Exit: r.Exit, Complete: r.Complete, Duration: ms,
		Stages: map[string]*Usage{}, Events: a.events, Extracted: domain.Sorted(a.extracted), Planned: domain.Sorted(a.planned), Rejected: domain.Sorted(a.rejected), sample: a.sample, reviewers: a.reviewers}
	for key, d := range a.recipes {
		if unavailable(a.sample.condition, d) || a.sandbox && d.catalog.Executor == "browser" {
			out.Unavailable = append(out.Unavailable, key)
		}
	}
	slices.Sort(out.Unavailable)
	if a.reviewers == 2 && len(a.chosen[0]) > 0 && domain.Digest(a.chosen[0]) == domain.Digest(a.chosen[1]) {
		out.duplicate = true
	}
	for _, g := range r.Gaps {
		if g.Required {
			out.Gaps = append(out.Gaps, g.Code)
		}
	}
	for _, j := range r.Jobs {
		if j.Model != "" {
			out.Models = append(out.Models, j.Model)
		}
		if j.Purpose == "review" && j.Status == "succeeded" {
			idx := slices.Index(reviewerRoles, j.Role)
			if idx >= 0 && len(a.chosen[idx]) > 0 {
				out.successful++
			}
			if idx == 1 && j.EstimatedCost != nil && *j.EstimatedCost > 0 {
				out.charged = true
			}
		}
		if j.Status != "succeeded" {
			out.Gaps = append(out.Gaps, j.Purpose+"."+j.Error)
		}
		if j.Usage == 0 {
			continue
		}
		if out.Stages[j.Purpose] == nil {
			out.Stages[j.Purpose] = usage()
		}
		u := Usage{Calls: j.Usage, Cost: j.EstimatedCost, Tokens: j.Tokens}
		u.Unknown.observe(j.EstimatedCost == nil)
		out.Stages[j.Purpose].add(u)
	}
	out.Gaps = domain.Sorted(out.Gaps)
	out.Models = domain.Sorted(out.Models)
	for _, o := range r.Obligations {
		if len(o.Assertions) > 0 {
			out.assigned = append(out.assigned, o.Action)
		}
	}
	for _, v := range r.Observations {
		key := a.keys[[2]string{v.Scenario, v.Assertion}]
		if key == "" || v.Sample != "candidate" || v.Snapshot != r.Snapshot {
			continue
		}
		if v.Result != "not_observed" {
			out.compared = append(out.compared, key)
		}
		if !v.Verified {
			continue
		}
		out.Observed = append(out.Observed, key)
		if v.Result == "violated" {
			out.Violations = append(out.Violations, key)
			selected := func(s domain.Scenario) bool { return s.ID == v.Scenario }
			if a.reviewers == 2 && !slices.ContainsFunc(a.chosen[0], selected) && slices.ContainsFunc(a.chosen[1], selected) {
				out.Second = append(out.Second, key)
			}
		}
	}
	return out
}

// Answer files are opened ONLY after the entire series has returned. Labels
// describe alternative observations of one root cause, not separate defects.
type answer struct {
	Code   *int
	Reason string
}
type answers struct {
	Marker         string
	Version        int
	Variants, Gaps map[string]answer
}

func (in *inputs) grade(out *Report) error {
	raw, err := fs.ReadFile(in.root, "eval/defects.json")
	if err != nil {
		return err
	}
	var labels map[string][][]string
	if err = schemas.Decode(raw, &labels); err != nil {
		return err
	}
	out.Inputs["defects"] = hash(raw)
	keys := map[string]answers{}
	for _, p := range in.suite.Pairs {
		if _, ok := keys[p.Project]; !ok {
			data, err := fs.ReadFile(in.root, "eval-answers/"+p.Project+".yaml")
			if err != nil {
				return err
			}
			var key answers
			if yaml.Unmarshal(data, &key) != nil || key.Version != in.suite.Version || key.Marker != "TASKCHECK-SEALED-ANSWER" {
				return errors.New("invalid sealed answers")
			}
			out.Inputs["answers/"+p.Project] = hash(data)
			keys[p.Project] = key
		}
		a, b := keys[p.Project].Variants[p.Variants[0]], keys[p.Project].Variants[p.Variants[1]]
		for _, group := range labels[p.Task] {
			if len(group) == 0 || slices.ContainsFunc(group, func(k string) bool { return !slices.Contains(in.controls[p.Task], k) }) {
				return errors.New("invalid scenario label")
			}
		}
		if a.Code == nil || b.Code == nil || !((*a.Code == 0 && *b.Code == 10) || (*a.Code == 10 && *b.Code == 0)) || len(labels[p.Task]) == 0 {
			return fmt.Errorf("invalid answer pair %s", p.ID)
		}
	}
	for i := range out.Results {
		r := &out.Results[i]
		key := keys[r.Project]
		ans := key.Variants[r.sample.variant]
		if r.Condition != "" {
			ans = key.Gaps[r.Condition]
			if ans.Code == nil || *ans.Code != 20 {
				return errors.New("missing insufficient-data answer")
			}
		}
		if ans.Code == nil || ans.Reason == "" {
			return errors.New("invalid answer")
		}
		r.Class = map[int]string{0: "fixed", 10: "defective", 20: "insufficient"}[*ans.Code]
		r.score(in.controls[r.sample.Task], labels[r.sample.Task], in.conditions)
	}
	return nil
}

func (r *Result) score(keys []string, labels [][]string, defs map[string]condition) {
	r.Losses = map[string]string{}
	r.Unavailable = slices.DeleteFunc(r.Unavailable, func(id string) bool { return !slices.Contains(keys, id) })
	for _, key := range keys {
		r.expected++
		d := defs[key]
		available := len(d.Actions) > 0 && !slices.Contains(r.Unavailable, key)
		if available {
			r.available++
		}
		switch {
		case slices.Contains(r.Planned, key):
			r.covered++
			if available {
				r.accessible++
			}
			if !slices.Contains(r.compared, key) {
				r.Losses[key] = "execution"
			} else if !slices.Contains(r.Observed, key) {
				r.Losses[key] = "comparison"
			}
		case !slices.Contains(r.Extracted, key):
			r.Losses[key] = "extraction"
		case !available || slices.Contains(r.assigned, key):
			r.Losses[key] = "binding"
		default:
			r.Losses[key] = "assignment"
		}
	}
	if r.Class != "defective" || r.Failure != "" {
		return
	}
	for _, group := range labels {
		r.defects++
		match := func(v string) bool { return slices.Contains(group, v) }
		found := slices.ContainsFunc(r.Violations, match)
		if !found {
			r.missed++
		}
		if slices.ContainsFunc(r.Rejected, match) {
			r.lost++
		}
		if slices.ContainsFunc(r.Second, match) && !slices.ContainsFunc(r.Violations, func(v string) bool { return match(v) && !slices.Contains(r.Second, v) }) {
			r.extra++
		}
		if found && r.Exit != 10 {
			r.Losses[group[0]] = "decision"
		}
	}
	for _, v := range domain.Sorted(r.Violations) {
		matches := 0
		for _, group := range labels {
			if slices.Contains(group, v) {
				matches++
			}
		}
		if matches != 1 {
			r.ambiguous++
		}
	}
}

func (m *Metrics) add(r Result) {
	m.Completed.observe(r.Failure == "")
	for _, g := range r.Gaps {
		m.Gaps[g]++
	}
	for _, loss := range r.Losses {
		m.Losses[loss]++
	}
	for k, v := range r.Stages {
		if m.Stages[k] == nil {
			m.Stages[k] = usage()
		}
		m.Stages[k].add(*v)
		m.Usage.add(*v)
	}
	if r.Failure != "" {
		m.Failures[r.Failure]++
		return
	}
	m.times = append(m.times, r.Duration)
	m.Complete.observe(r.Complete)
	m.Inconclusive[r.Class].observe(r.Verdict == "inconclusive")
	switch r.Class {
	case "defective":
		m.FalseAcceptance.observe(r.Verdict == "accepted" || r.Verdict == "accepted_with_notes")
	case "fixed":
		m.FalseBlock.observe(r.Verdict == "changes_requested")
	case "insufficient":
		m.WrongGap.observe(r.Verdict != "inconclusive")
	}
	m.Missed.add(r.missed, r.defects)
	m.Lost.add(r.lost, r.defects)
	m.Extra.add(r.extra, r.defects)
	m.Ambiguous += r.ambiguous
	m.Planning.add(r.covered, r.expected)
	m.Accessible.add(r.accessible, r.available)
}

func (r *Report) summarize() {
	r.Strategies, r.Additional, r.Common = summaries(true), summaries(true), summaries(false)
	r.Exclusions = map[string]int{}
	// One task per strategy, across the two versions. Repeats do not
	// inflate the sample of independently transferable tasks.
	type task struct{ project, pair, strategy string }
	type pairStatus struct{ planned, transfer int }
	tasks := map[task]pairStatus{}
	// A run of five consecutive assessments is one version in one repeat.
	for batch := range slices.Chunk(r.Results, len(strategies)) {
		reason := ""
		for _, v := range batch {
			r.Models = append(r.Models, v.Models...)
			if v.Condition != "" {
				r.Additional[v.Strategy].add(v)
				continue
			}
			r.Strategies[v.Strategy].add(v)
			if v.Strategy != "0" && v.Failure != "" {
				reason = v.Failure
			}
			p := r.Projects[v.Project]
			p.Planning.add(v.covered, v.expected)
			p.Justified.add(v.successful, v.reviewers)
			p.Missing += v.reviewers - v.successful
			if v.duplicate && v.charged {
				p.PaidDuplicates++
			}
			if v.Strategy != "0" && v.Repeat == 1 {
				key := task{v.Project, v.Pair, v.Strategy}
				item := tasks[key]
				if len(v.Planned) > 0 && v.Failure == "" && p.After == 0 {
					item.planned++
					if !v.Simulation && v.Execution == "real" && v.covered == v.expected && v.Complete && len(v.Losses) == 0 {
						item.transfer++
					}
				}
				tasks[key] = item
			}
		}
		if batch[0].Condition != "" {
			continue
		}
		if reason != "" {
			r.Exclusions[reason] += len(strategies) - 1
			continue
		}
		for _, v := range batch[1:] {
			r.Common[v.Strategy].add(v)
		}
	}
	for key, item := range tasks {
		project := r.Projects[key.project]
		project.Unchanged.observe(item.planned == 2)
		if item.transfer == 2 {
			project.Transfer = true
		}
	}
	r.Models = domain.Sorted(r.Models)
	r.ModelChange = len(r.Models) > 1
	for _, set := range []map[string]*Metrics{r.Strategies, r.Additional, r.Common} {
		for _, m := range set {
			if len(m.times) > 0 {
				slices.Sort(m.times)
				m.P50 = new(m.times[(len(m.times)-1)/2])
				m.P95 = new(m.times[int(math.Ceil(float64(len(m.times))*.95))-1])
			}
		}
	}
}
