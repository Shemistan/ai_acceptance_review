// Package policy loads owner-controlled data. Candidate files never grant access.
package policy

import (
	"context"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Shemistan/taskcheck/internal/config"
)

type Project struct {
	Version int    `json:"version"`
	ID      string `json:"policy_id"`
	Rules   []Rule `json:"rules"`
}

type Rule struct {
	EffectType string     `json:"effect_type,omitempty"`
	ID         string     `json:"id"`
	When       Conditions `json:"when"`
	Roles      []string   `json:"required_roles"`
	Surfaces   []string   `json:"required_surfaces"`
	Evidence   []string   `json:"evidence_required"`
	Checks     []string   `json:"required_checks"`
	Reason     string     `json:"reason"`
}

type Conditions struct {
	Services   []string `json:"service_ids"`
	Areas      []string `json:"areas_any"`
	WorkTypes  []string `json:"work_types_any"`
	Paths      []string `json:"paths_any"`
	Operations []string `json:"operation_ids_any"`
}

// Load resolves only validated IDs in the user's registry, never in .taskcheck.
func Load(ctx context.Context, id string) (Project, error) {
	if id == "" {
		return Project{}, nil
	}
	if config.Dir() == "" || filepath.Base(id) != id || id == "." || id == ".." {
		return Project{}, errors.New("policy_id: invalid registry or id")
	}
	raw, err := config.ReadFile(ctx, filepath.Join(config.Dir(), "policies", id+".yaml"))
	if err != nil {
		return Project{}, err
	}
	var p Project
	if err = config.Decode(raw, "project_policy", &p); err != nil {
		return Project{}, err
	}
	if p.ID != id {
		return Project{}, errors.New("policy_id: registry mismatch")
	}
	seen := map[string]bool{}
	for i, r := range p.Rules {
		if seen[r.ID] {
			return Project{}, fmt.Errorf("rules[%d].id: duplicate", i)
		}
		seen[r.ID] = true
		for _, pattern := range r.When.Paths {
			if !ValidGlob(pattern) {
				return Project{}, fmt.Errorf("rules[%d].when.paths_any: invalid glob", i)
			}
		}
	}
	return p, nil
}

func ValidGlob(pattern string) bool {
	for part := range strings.SplitSeq(pattern, "/") {
		if _, err := path.Match(part, ""); err != nil {
			return false
		}
	}
	return true
}

// Match implements ** as zero or more whole path segments.
func Match(pattern, name string) bool {
	parts := strings.Split(pattern, "/")
	names := strings.Split(name, "/")
	i, j, star, start := 0, 0, -1, 0
	for j < len(names) {
		if i < len(parts) {
			if parts[i] == "**" {
				star, start = i, j
				i++
				continue
			}
			if ok, _ := path.Match(parts[i], names[j]); ok {
				i++
				j++
				continue
			}
		}
		if star < 0 {
			return false
		}
		start++
		j = start
		i = star + 1
	}
	for i < len(parts) && parts[i] == "**" {
		i++
	}
	return i == len(parts)
}

func anyOf(want, got []string) bool {
	return len(want) == 0 || slices.ContainsFunc(got, func(v string) bool { return slices.Contains(want, v) })
}

func (c Conditions) Matches(facts Conditions) bool {
	if !anyOf(c.Services, facts.Services) || !anyOf(c.Areas, facts.Areas) || !anyOf(c.WorkTypes, facts.WorkTypes) || !anyOf(c.Operations, facts.Operations) {
		return false
	}
	for _, pattern := range c.Paths {
		for _, name := range facts.Paths {
			if Match(pattern, name) {
				return true
			}
		}
	}
	return len(c.Paths) == 0
}

// Intersect distinguishes an inherited restriction from an explicit empty list.
func Intersect(allowed, restriction []string) []string {
	if restriction == nil {
		return slices.Clone(allowed)
	}
	result := []string{}
	for _, id := range allowed {
		if slices.Contains(restriction, id) {
			result = append(result, id)
		}
	}
	return result
}

func Excluded(name string, extra []string) bool {
	lower := strings.ToLower(name)
	for part := range strings.SplitSeq(lower, "/") {
		switch part {
		case ".git", ".ssh", ".aws", ".gnupg", ".kube", "secrets", ".npmrc", ".netrc", ".git-credentials", "id_rsa", "id_ed25519", "auth.json", "credentials.json":
			return true
		}
		if strings.HasPrefix(part, ".env") || strings.HasSuffix(part, ".key") || strings.HasSuffix(part, ".pem") {
			return true
		}
	}
	for _, pattern := range extra {
		if Match(pattern, name) {
			return true
		}
	}
	return false
}
