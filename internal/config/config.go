// Package config validates user settings before applying defaults.
package config

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/Shemistan/taskcheck/schemas/v1"
	"gopkg.in/yaml.v3"
)

type Profile struct {
	Binary       string   `json:"binary,omitempty"`
	Endpoint     string   `json:"endpoint,omitempty"`
	MaxCalls     int      `json:"max_calls,omitempty"`
	CostBound    *float64 `json:"max_cost_usd_per_call,omitempty"`
	ContextBytes int      `json:"max_context_bytes,omitempty"`
	DataClasses  []string `json:"data_classes,omitzero"`
	Family       string   `json:"family,omitempty"`
	Adapter      string   `json:"adapter"`
	Model        string   `json:"model"`
	Auth         string   `json:"auth"`
	Capabilities []string `json:"capabilities"`
	MaxParallel  int      `json:"max_parallel"`
	QuotaGroup   string   `json:"quota_group,omitempty"`
	APIKeyEnv    string   `json:"api_key_env,omitempty"`
	// Login selects the sign-in used by auth: cli. The default "owner" is the
	// owner's existing Claude or Codex sign-in; "clean" is the dedicated
	// TaskCheck profile under cli-home, chosen explicitly.
	Login string `json:"login,omitempty"`
}

// A text review may contain task excerpts, source code and metadata. An
// explicitly narrower grant can still be used for blind service jobs.
func (p Profile) Allows(purpose string, size int) bool {
	if p.ContextBytes > 0 && size > p.ContextBytes {
		return false
	}
	if p.DataClasses == nil {
		return true
	}
	if !slices.Contains(p.DataClasses, "task") {
		return false
	}
	switch purpose {
	case "extract", "audit":
		return true
	case "plan":
		return slices.Contains(p.DataClasses, "metadata")
	default:
		return slices.Contains(p.DataClasses, "source") && slices.Contains(p.DataClasses, "metadata")
	}
}

type Orchestration struct {
	Orchestrator  string              `json:"orchestrator"`
	Extractor     string              `json:"extractor,omitempty"`
	Auditor       string              `json:"auditor,omitempty"`
	Reviewers     []string            `json:"reviewers"`
	Mode          string              `json:"mode"`
	Manual        map[string][]string `json:"manual,omitempty"`
	ManualDefault []string            `json:"manual_default,omitempty"`
	Hybrid        struct {
		DuplicateFrom    string `json:"duplicate_from,omitempty"`
		DistinctProfiles int    `json:"distinct_profiles,omitempty"`
		DistinctFamilies bool   `json:"require_distinct_families"`
	} `json:"hybrid"`
	Fallback        []string `json:"fallback,omitempty"`
	MaxDynamicRoles int      `json:"max_dynamic_roles"`
	MaxExtraRounds  int      `json:"max_extra_rounds"`
}
type Limits struct {
	Parallel    int      `json:"parallel"`
	MaxCalls    int      `json:"max_calls"`
	RunTimeout  string   `json:"run_timeout"`
	JobTimeout  string   `json:"job_timeout"`
	MaxRetries  int      `json:"max_retries"`
	InputBytes  int      `json:"max_input_bytes_per_call"`
	OutputBytes int      `json:"max_output_bytes_per_call"`
	MaxCost     *float64 `json:"max_cost_usd"`
	CostPolicy  string   `json:"cost_policy"`
}
type Engine struct {
	Socket string `json:"socket,omitempty"`
}
type Checks struct {
	Engine    Engine   `json:"engine,omitzero"`
	Mode      string   `json:"mode"`
	Allowed   []string `json:"allowed"`
	Generated bool     `json:"generated_tests"`
	Mutations bool     `json:"mutations"`
}
type Privacy struct {
	AllowedProfiles []string `json:"allowed_profiles"`
	Exclude         []string `json:"exclude"`
	SaveRaw         bool     `json:"save_raw_responses"`
	HostOutput      string   `json:"host_output"`
	Models          string   `json:"models"`
	Network         string   `json:"network"`
	RemoteSources   []string `json:"remote_sources"`
	RetentionDays   int      `json:"retention_days"`
}
type RoleSettings struct {
	Approved     map[string]string   `json:"approved_project,omitempty"`
	Replacements map[string]string   `json:"replacements,omitempty"`
	Checks       map[string][]string `json:"checks,omitempty"`
}
type Sources struct {
	Roots   []string          `json:"roots,omitempty"`
	Remotes map[string]string `json:"remotes,omitempty"`
	Jira    struct {
		ID       string   `json:"id"`
		Origin   string   `json:"origin"`
		Fields   []string `json:"fields,omitempty"`
		Comments []string `json:"comments,omitempty"`
	} `json:"jira,omitzero"`
	CriteriaDigest string `json:"criteria_sha256,omitempty"`
	CIRegistry     string `json:"ci_registry,omitempty"`
}
type Config struct {
	Sources   Sources        `json:"sources,omitzero"`
	Roles     RoleSettings   `json:"roles,omitzero"`
	Quotas    map[string]int `json:"quota_groups,omitempty"`
	Providers map[string]int `json:"provider_max_calls,omitempty"`
	Version   int            `json:"version"`
	Language  string         `json:"language"`
	PolicyID  string         `json:"policy_id,omitempty"`
	Git       struct {
		Base string `json:"base,omitempty"`
	} `json:"git,omitzero"`
	Profiles      map[string]Profile `json:"profiles"`
	Orchestration Orchestration      `json:"orchestration"`
	Limits        Limits             `json:"limits"`
	Checks        Checks             `json:"checks"`
	Privacy       Privacy            `json:"privacy"`
	Requirements  struct {
		SourcePolicy string `json:"source_policy"`
	} `json:"requirements"`
	Memory struct {
		Enabled     bool `json:"enabled"`
		AutoPromote bool `json:"auto_promote"`
	} `json:"memory"`
	Verdict struct {
		Block     []string `json:"block_severities"`
		Mandatory bool     `json:"require_all_mandatory"`
	} `json:"verdict"`
}

func Defaults() Config {
	c := Config{Version: 1, Language: "ru", Orchestration: Orchestration{Mode: "auto", MaxDynamicRoles: 2},
		Limits:  Limits{Parallel: 1, MaxCalls: 12, RunTimeout: "20m", JobTimeout: "4m", InputBytes: 96000, OutputBytes: 1048576, CostPolicy: "observe"},
		Checks:  Checks{Mode: "off", Allowed: []string{}},
		Privacy: Privacy{AllowedProfiles: []string{}, RemoteSources: []string{}, Exclude: []string{}, HostOutput: "deny", Models: "allowed_profiles", Network: "allowlist", RetentionDays: 14}}
	c.Requirements.SourcePolicy = "owner_input"
	c.Verdict.Mandatory = true
	c.Verdict.Block = []string{"critical", "high"}
	return c
}

const MaxBytes = 1 << 20

// Decode checks keys before converting YAML to JSON, including nested mappings.
func Decode(data []byte, schema string, dst any) error {
	if len(data) > MaxBytes {
		return errors.New("YAML: limit exceeded")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		return fmt.Errorf("YAML: %w", err)
	}
	if dec.Decode(new(yaml.Node)) != io.EOF {
		return errors.New("YAML: expected one document")
	}
	if err := checkNode(doc.Content[0], "$", 0); err != nil {
		return err
	}
	var v any
	if err := doc.Decode(&v); err != nil {
		return err
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err = schemas.Validate(schema, raw); err != nil {
		return err
	}
	return json.Unmarshal(raw, dst)
}

func checkNode(n *yaml.Node, path string, depth int) error {
	if depth > 32 || n.Anchor != "" {
		return fmt.Errorf("%s: nesting or anchor unsupported", path)
	}
	switch n.Kind {
	case yaml.MappingNode:
		seen := map[string]bool{}
		for i := 0; i < len(n.Content); i += 2 {
			k := n.Content[i]
			field := path + "." + k.Value
			if k.Kind != yaml.ScalarNode || k.ShortTag() != "!!str" || k.Anchor != "" {
				return fmt.Errorf("%s: invalid key", path)
			}
			if seen[k.Value] {
				return fmt.Errorf("%s: duplicate key", field)
			}
			seen[k.Value] = true
			if err := checkNode(n.Content[i+1], field, depth+1); err != nil {
				return err
			}
		}
	case yaml.SequenceNode:
		for i, item := range n.Content {
			if err := checkNode(item, fmt.Sprintf("%s[%d]", path, i), depth+1); err != nil {
				return err
			}
		}
	case yaml.ScalarNode:
		switch n.ShortTag() {
		case "!!str", "!!int", "!!float", "!!bool", "!!null":
			return nil
		default:
			return fmt.Errorf("%s: unsupported tag", path)
		}
	default:
		return fmt.Errorf("%s: unsupported YAML", path)
	}
	return nil
}

func Parse(data []byte) (Config, error) {
	c := Defaults()
	if err := Decode(data, "config", &c); err != nil {
		return Config{}, err
	}
	for key, val := range map[string]string{"run_timeout": c.Limits.RunTimeout, "job_timeout": c.Limits.JobTimeout} {
		if d, err := time.ParseDuration(val); err != nil || d <= 0 {
			return Config{}, fmt.Errorf("limits.%s: invalid duration", key)
		}
	}
	if c.Limits.CostPolicy != "observe" && c.Limits.MaxCost == nil {
		return Config{}, errors.New("limits.max_cost_usd: required for cost policy")
	}
	for id, p := range c.Profiles {
		if p.Adapter == "external-json-v1" {
			if (p.Binary == "") == (p.Endpoint == "") || p.Binary != "" && !filepath.IsAbs(p.Binary) || p.Auth != "cli" || p.APIKeyEnv != "" {
				return Config{}, fmt.Errorf("profiles.%s: external-json-v1 requires one trusted binary or endpoint and cli auth", id)
			}
		} else if p.Binary != "" || p.Endpoint != "" || p.CostBound != nil {
			return Config{}, fmt.Errorf("profiles.%s: unsupported transport or price bound", id)
		}
		if p.Login != "" && (p.Auth != "cli" || p.Adapter == "external-json-v1") {
			return Config{}, fmt.Errorf("profiles.%s.login: only for auth cli of claude-code or codex-cli", id)
		}
		if p.Auth == "api" && p.APIKeyEnv == "" {
			return Config{}, fmt.Errorf("profiles.%s.api_key_env: required for API authorization", id)
		}
		if p.MaxParallel == 0 {
			p.MaxParallel = 1
			c.Profiles[id] = p
		}
	}
	o := c.Orchestration
	refs := map[string][]string{"orchestration.orchestrator": {o.Orchestrator}, "orchestration.reviewers": o.Reviewers, "orchestration.manual_default": o.ManualDefault, "orchestration.fallback": o.Fallback, "privacy.allowed_profiles": c.Privacy.AllowedProfiles}
	if o.Extractor != "" {
		refs["orchestration.extractor"] = []string{o.Extractor}
	}
	if o.Auditor != "" {
		refs["orchestration.auditor"] = []string{o.Auditor}
	}
	for role, ids := range o.Manual {
		refs["orchestration.manual."+role] = ids
	}
	for _, field := range slices.Sorted(maps.Keys(refs)) {
		ids := refs[field]
		for i, id := range ids {
			if _, ok := c.Profiles[id]; !ok {
				return Config{}, fmt.Errorf("%s[%d]: unknown profile %q", field, i, id)
			}
		}
	}
	return c, nil
}

func Dir() string {
	root := os.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(root) {
		home, err := os.UserHomeDir()
		if err != nil || !filepath.IsAbs(home) {
			return ""
		}
		root = filepath.Join(home, ".config")
	}
	return filepath.Join(root, "taskcheck")
}

func Load(ctx context.Context, path string, required bool) (Config, error) {
	explicit := path != ""
	if !explicit {
		if Dir() == "" {
			return Config{}, errors.New("config: no home directory")
		}
		path = filepath.Join(Dir(), "config.yaml")
	}
	data, err := ReadFile(ctx, path)
	c := Defaults()
	if err == nil {
		c, err = Parse(data)
	} else if !explicit && !required && errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	if err != nil {
		return Config{}, fmt.Errorf("config: %w", err)
	}
	if os.Getenv("CI") != "" {
		c.Requirements.SourcePolicy = "approved_only"
	}
	return c, nil
}

func ReadFile(ctx context.Context, path string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("expected regular file")
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return nil, errors.New("source_changed")
	}
	return io.ReadAll(io.LimitReader(f, MaxBytes+1))
}

func (c Config) CheckProfiles(orchestrator, reviewers string) error {
	ids := []string{}
	if orchestrator != "" {
		ids = append(ids, orchestrator)
	}
	if reviewers != "" {
		ids = append(ids, strings.Split(reviewers, ",")...)
	}
	for _, id := range ids {
		if _, ok := c.Profiles[id]; !ok || !slices.Contains(c.Privacy.AllowedProfiles, id) {
			return fmt.Errorf("profile %q: unknown or denied", id)
		}
	}
	return nil
}
