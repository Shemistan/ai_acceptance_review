// Package domain contains the v1 records shared by planning, execution and reporting.
package domain

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/discovery"
	"github.com/Shemistan/taskcheck/internal/roles"
	"github.com/Shemistan/taskcheck/internal/snapshot"
	"github.com/Shemistan/taskcheck/internal/source"
)

// Digest is only used on JSON records (no floats with non-finite values).
func Digest(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf("%x", sha256.Sum256(b))
}
func Sorted(ids []string) []string {
	ids = slices.Clone(ids)
	slices.Sort(ids)
	return slices.Compact(ids)
}

type Quote struct {
	ID        string `json:"id"`
	Start     int    `json:"start_byte"`
	End       int    `json:"end_byte"`
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
	Text      string `json:"quote"`
}
type Criterion struct {
	Subjects      []string   `json:"subject_ids,omitempty"`
	EffectType    string     `json:"effect_type,omitempty"`
	ID            string     `json:"criterion_id"`
	Source        Quote      `json:"source"`
	Preconditions []Quote    `json:"precondition_sources"`
	Given         string     `json:"given"`
	When          string     `json:"when"`
	Then          string     `json:"then"`
	Surfaces      []string   `json:"surfaces"`
	Evidence      []string   `json:"evidence_required"`
	Mandatory     bool       `json:"mandatory"`
	Question      string     `json:"question"`
	Status        string     `json:"status,omitempty"`
	ExcludedUntil *time.Time `json:"excluded_until,omitempty"`
}
type Fragment struct {
	Source    Quote  `json:"source"`
	Criterion string `json:"criterion_id"`
	Decision  string `json:"decision"`
	Reason    string `json:"reason"`
}
type Obligation struct {
	ID            string   `json:"obligation_id"`
	Criterion     string   `json:"criterion_id,omitempty"`
	Policy        string   `json:"policy_id,omitempty"`
	Subject       string   `json:"subject_id"`
	Service       string   `json:"service_id"`
	Entry         string   `json:"entrypoint"`
	Principal     string   `json:"principal"`
	Surface       string   `json:"surface"`
	Preconditions string   `json:"preconditions"`
	Action        string   `json:"action"`
	Effect        string   `json:"effect"`
	Evidence      []string `json:"evidence_required"`
	Required      bool     `json:"required"`
	Assertions    []string `json:"assertion_ids"`
	Gaps          []string `json:"gap_ids"`
	Status        string   `json:"status,omitempty"`
}
type Gap struct {
	ID       string   `json:"gap_id"`
	Scope    string   `json:"scope"`
	Related  []string `json:"related_ids"`
	Required bool     `json:"required"`
	Code     string   `json:"reason_code"`
	Reason   string   `json:"reason"`
	Remedy   string   `json:"remedy"`
}

func Missing(scope, id, code, reason, remedy string) Gap {
	return Gap{"G-" + Digest([]string{scope, id, code})[:16], scope, []string{id}, true, code, reason, remedy}
}

type RoleOption struct {
	Role     string   `json:"role_id"`
	Profiles []string `json:"profiles"`
}
type Question struct {
	Services       []string     `json:"service_ids,omitempty"`
	ID             string       `json:"question_id"`
	Obligations    []string     `json:"obligation_ids"`
	Risks          []string     `json:"risk_ids"`
	Subject        string       `json:"subject_id"`
	Competency     string       `json:"competency"`
	Fact           string       `json:"fact"`
	Question       string       `json:"question"`
	Expected       string       `json:"expected"`
	Required       bool         `json:"required"`
	Reason         string       `json:"reason"`
	Risk           string       `json:"risk,omitempty"`
	RequiredRole   string       `json:"required_role,omitempty"`
	Independent    bool         `json:"independent,omitempty"`
	Implementation bool         `json:"implementation,omitempty"`
	Options        []RoleOption `json:"options"`
}
type Assignment struct {
	Question    string   `json:"question_id"`
	Questions   []string `json:"question_ids,omitempty"`
	Text        string   `json:"question,omitempty"`
	Fact        string   `json:"fact,omitempty"`
	Origin      string   `json:"origin,omitempty"`
	Code        string   `json:"reason_code,omitempty"`
	Gap         string   `json:"gap_id,omitempty"`
	Obligations []string `json:"obligation_ids"`
	Risks       []string `json:"risk_ids"`
	Competency  string   `json:"competency"`
	Role        string   `json:"role_id"`
	Profile     string   `json:"profile_id"`
	Criteria    []string `json:"criterion_ids"`
	Risk        string   `json:"risk"`
	Required    bool     `json:"required"`
	Reason      string   `json:"reason"`
	Decision    string   `json:"decision"`
	Scenarios   []string `json:"scenario_ids"`
	Evidence    []string `json:"evidence_required"`
	Limitations []string `json:"limitations"`
}

// Measurements have no reviewer. The v1 wire format distinguishes null
// from both a role ID and the literal string "null".
func (a Assignment) MarshalJSON() ([]byte, error) {
	type fields Assignment
	if a.Role == "" {
		return json.Marshal(struct {
			fields
			Role *string `json:"role_id"`
		}{fields(a), nil})
	}
	return json.Marshal(fields(a))
}

type Scenario struct {
	Script   json.RawMessage `json:"script,omitempty"`
	ID       string          `json:"scenario_id"`
	Check    string          `json:"check_id"`
	Criteria []string        `json:"criterion_ids"`
	Subject  string          `json:"subject_id"`
}
type Usage struct {
	EstimatedCost *float64 `json:"estimated_cost_usd,omitempty"`
	Max           int      `json:"max_calls"`
	Calls         int      `json:"calls"`
	Remaining     int      `json:"remaining_calls"`
	Planned       int      `json:"planned_calls"`
	Checks        int      `json:"checks_run"`
	Cost          *float64 `json:"cost_usd"`
	Tokens        *int     `json:"tokens"`
}
type Revision struct {
	Author  string    `json:"author"`
	Time    time.Time `json:"time"`
	Reason  string    `json:"reason"`
	Changes []string  `json:"changes"`
}
type Plan struct {
	Templates    map[string]roles.Role `json:"role_templates,omitempty"`
	Registries   map[string]string     `json:"registry_digests,omitempty"`
	Version      int                   `json:"schema_version"`
	ID           string                `json:"plan_id"`
	Parent       *string               `json:"parent_plan_id"`
	Revision     int                   `json:"revision"`
	Edit         *Revision             `json:"edit,omitempty"`
	Budget       string                `json:"budget_id"`
	Digest       string                `json:"input_digest"`
	Mode         string                `json:"mode"`
	ReviewType   string                `json:"review_type"`
	Simulation   bool                  `json:"simulation"`
	Evaluation   bool                  `json:"evaluation"`
	Snapshot     string                `json:"snapshot_id"`
	Subjects     []snapshot.Snapshot   `json:"subjects"`
	Discovery    discovery.Result      `json:"discovery"`
	Sources      []source.Document     `json:"authority"`
	Criteria     []Criterion           `json:"criteria"`
	Audit        []Fragment            `json:"requirements_audit"`
	Obligations  []Obligation          `json:"obligations"`
	Work         []string              `json:"work_types"`
	Areas        []string              `json:"areas"`
	ProfileFacts map[string][]string   `json:"profile_facts,omitempty"`
	Review       []Question            `json:"review_questions"`
	Decisions    []Assignment          `json:"routing_decisions"`
	Risks        []string              `json:"risks"`
	Roles        []string              `json:"roles"`
	Assignments  []Assignment          `json:"assignments"`
	Checks       []string              `json:"checks"`
	Scenarios    []Scenario            `json:"scenarios"`
	Questions    []string              `json:"questions"`
	Gaps         []Gap                 `json:"gaps"`
	Limits       config.Limits         `json:"limits"`
	Estimate     Usage                 `json:"estimated_usage"`
}
type Job struct {
	ModelIsolation string   `json:"model_isolation,omitempty"`
	Tokens         *int     `json:"tokens,omitempty"`
	EstimatedCost  *float64 `json:"estimated_cost_usd,omitempty"`
	ID             string   `json:"job_id"`
	Purpose        string   `json:"purpose"`
	Role           string   `json:"role_id"`
	Requested      string   `json:"requested_profile"`
	Profile        string   `json:"effective_profile"`
	Model          string   `json:"model"`
	Criteria       []string `json:"criterion_ids"`
	Subjects       []string `json:"subject_ids"`
	Depends        []string `json:"depends_on"`
	Required       bool     `json:"required"`
	Status         string   `json:"status"`
	Attempts       int      `json:"attempts"`
	Usage          int      `json:"usage"`
	Error          string   `json:"error"`
}
type Location struct {
	Subject string `json:"subject_id"`
	Path    string `json:"path"`
	Side    string `json:"side"`
	Line    int    `json:"line"`
	Symbol  string `json:"symbol"`
}
type Candidate struct {
	Title      string   `json:"title"`
	Cause      string   `json:"cause"`
	Condition  string   `json:"condition"`
	Severity   string   `json:"severity"`
	Criteria   []string `json:"criterion_ids"`
	Expected   string   `json:"expected"`
	Actual     string   `json:"actual"`
	Reproduce  []string `json:"reproduce"`
	Evidence   []string `json:"evidence_ids"`
	Location   Location `json:"location"`
	Suggestion string   `json:"suggestion"`
}
type Adjudication struct {
	Finding  string   `json:"finding_id"`
	Job      string   `json:"job_id"`
	Decision string   `json:"decision"`
	Support  []string `json:"supporting_evidence"`
	Counter  []string `json:"counter_evidence"`
	Reason   string   `json:"reason"`
	Question string   `json:"remaining_question"`
}
type Finding struct {
	Adjudications []Adjudication `json:"adjudications,omitempty"`
	Candidate
	ID          string      `json:"finding_id"`
	Fingerprint string      `json:"fingerprint"`
	Origin      string      `json:"origin"`
	Subjects    []string    `json:"subject_ids"`
	Basis       []string    `json:"blocking_basis"`
	Policies    []string    `json:"policy_ids"`
	Status      string      `json:"status"`
	Reviewers   []string    `json:"reviewer_job_ids"`
	Originals   []Candidate `json:"originals"`
}
