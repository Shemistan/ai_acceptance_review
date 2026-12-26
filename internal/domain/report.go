package domain

import (
	"encoding/json"
	"time"

	"github.com/Shemistan/taskcheck/internal/browser"
)

type Environment struct {
	browser.Environment
	BuildLocation string `json:"build_location"`
	ImageDigest   string `json:"image_digest"`
	Toolchain     string `json:"toolchain"`
}

// Observation is the kernel's projection of a verified comparison. Never
// deserialize a reviewer's claim as an observation.
type Observation struct {
	Revisions   map[string]string `json:"tested_revisions,omitempty"`
	Scenario    string            `json:"scenario_id,omitempty"`
	Assertion   string            `json:"assertion_id,omitempty"`
	Attempt     string            `json:"attempt_id,omitempty"`
	Actor       string            `json:"actor_ref,omitempty"`
	Session     string            `json:"session_ref,omitempty"`
	Comparator  string            `json:"comparator,omitempty"`
	Expected    string            `json:"expected,omitempty"`
	Actual      json.RawMessage   `json:"actual,omitempty"`
	Environment *Environment      `json:"environment,omitempty"`
	Reason      string            `json:"reason_code,omitempty"`
	Unstable    bool              `json:"unstable,omitempty"`

	Obligation string   `json:"obligation_id"`
	Snapshot   string   `json:"snapshot_id"`
	Subject    string   `json:"subject_id"`
	Sample     string   `json:"sample"`
	Result     string   `json:"result"`
	Evidence   []string `json:"evidence_ids"`
	Kind       string   `json:"kind"`
	Verified   bool     `json:"verified"`
}
type Coverage struct {
	Applicable  int            `json:"applicable"`
	ByStatus    map[string]int `json:"by_status"`
	PassedRatio *float64       `json:"passed_ratio"`
	Completed   int            `json:"completed_jobs"`
	Total       int            `json:"required_jobs"`
	Fragments   int            `json:"fragments"`
	Unresolved  int            `json:"unresolved_fragments"`
	Skipped     int            `json:"skipped_scenarios"`
}
type Run struct {
	RunID     string    `json:"run_id"`
	Request   string    `json:"request_id"`
	ParentRun *string   `json:"parent_run_id"`
	Execution string    `json:"execution"`
	State     string    `json:"state"`
	Started   time.Time `json:"started_at"`
	Finished  time.Time `json:"finished_at"`
}
type Report struct {
	ModelIsolation string            `json:"model_isolation,omitempty"`
	Recheck        map[string]string `json:"recheck,omitempty"`
	Plan
	Run
	Verdict      string        `json:"verdict"`
	Exit         int           `json:"exit_code"`
	Original     int           `json:"original_exit"`
	Complete     bool          `json:"complete"`
	Stale        bool          `json:"stale"`
	Freshness    string        `json:"freshness"`
	DiscoveryRef string        `json:"discovery_ref"`
	Observations []Observation `json:"observations"`
	Evidence     []string      `json:"evidence"`
	Coverage     Coverage      `json:"coverage"`
	Findings     []Finding     `json:"findings"`
	Jobs         []Job         `json:"jobs"`
	Usage        Usage         `json:"usage"`
	Limitations  []string      `json:"limitations"`
	Next         []string      `json:"next_actions"`
}

// ModelIsolation reports the least isolated profile used by any job, from
// owner_profile (owner context may reach the model) through client_flags
// (owner sign-in, owner context off by client flags) and clean_profile to api.
func ModelIsolation(jobs []Job) string {
	rank := map[string]int{"owner_profile": 1, "client_flags": 2, "clean_profile": 3, "api": 4}
	var level string
	for _, j := range jobs {
		if r := rank[j.ModelIsolation]; r > 0 && (level == "" || r < rank[level]) {
			level = j.ModelIsolation
		}
	}
	return level
}
