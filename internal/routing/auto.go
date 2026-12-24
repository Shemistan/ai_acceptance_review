// Package routing limits Auto to the intersection of user choices,
// profile capabilities and project rights.
package routing

import (
	"context"
	"slices"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/providers"
)

type Proposal struct {
	Question string `json:"question_id"`
	Role     string `json:"role_id"`
	Profile  string `json:"profile_id"`
	Risk     string `json:"risk"`
	Fact     string `json:"fact"`
	Reason   string `json:"reason"`
}
type Specialization struct {
	Question string `json:"question_id"`
	Markdown string `json:"markdown"`
	Reason   string `json:"reason"`
}
type Response struct {
	Specializations []Specialization  `json:"specializations,omitempty"`
	Version         int               `json:"schema_version"`
	Assignments     []Proposal        `json:"assignments"`
	Scenarios       []domain.Scenario `json:"scenarios"`
}

func Compatible(ctx context.Context, c config.Config, p providers.Provider, id string) bool {
	_, ok := Probe(ctx, c, p, id)
	return ok
}

func Probe(ctx context.Context, c config.Config, p providers.Provider, id string) (providers.Capabilities, bool) {
	profile, ok := c.Profiles[id]
	if !ok || !slices.Contains(c.Privacy.AllowedProfiles, id) || !slices.Contains(profile.Capabilities, "text") || !slices.Contains(profile.Capabilities, "structured") {
		return providers.Capabilities{}, false
	}
	caps, err := p.Probe(ctx, profile)
	return caps, err == nil && caps.Text && caps.Structured && (caps.Local || c.Privacy.Models != "local_only" && c.Privacy.Network != "offline")
}
func Pool(ctx context.Context, c config.Config, p providers.Provider) []string {
	var ids []string
	for _, id := range c.Orchestration.Reviewers {
		if c.Profiles[id].Allows("review", 0) && Compatible(ctx, c, p, id) {
			ids = append(ids, id)
		}
	}
	return ids
}

// Independent preserves owner preference within each class. Unknown model
// families never satisfy an explicit distinct-family requirement.
func Independent(c config.Config, pool []string, previous string) string {
	prev := c.Profiles[previous]
	best, rank := "", -1
	for _, id := range pool {
		p := c.Profiles[id]
		score := 0
		switch {
		case p.Family != "" && prev.Family != "" && p.Family != prev.Family:
			score = 3
		case c.Orchestration.Hybrid.DistinctFamilies:
			continue
		case p.Model != prev.Model || p.Adapter != prev.Adapter:
			score = 2
		case id != previous:
			score = 1
		}
		if score > rank {
			best, rank = id, score
		}
	}
	return best
}
