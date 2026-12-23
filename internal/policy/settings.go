package policy

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/Shemistan/taskcheck/internal/config"
)

// The registry holds the approved copy, indexed by canonical checkout path.
// Never treat .taskcheck/config.yaml from the current candidate as approved.
func projectFile(repo string) (string, error) {
	root, err := filepath.Abs(repo)
	if err != nil {
		return "", err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	if config.Dir() == "" {
		return "", errors.New("config: no home directory")
	}
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(root)))
	return filepath.Join(config.Dir(), "projects", key, "config.yaml"), nil
}

func Effective(ctx context.Context, repo string, user config.Config) (config.Config, error) {
	file, err := projectFile(repo)
	if err != nil {
		return user, err
	}
	raw, err := config.ReadFile(ctx, file)
	if errors.Is(err, os.ErrNotExist) {
		return user, nil
	}
	if err != nil {
		return user, err
	}
	return restrict(user, raw)
}

func restrict(user config.Config, raw []byte) (config.Config, error) {
	// Inherit scalar values. Lists need nil for absence and [] for denial.
	p := user
	if user.Limits.MaxCost != nil {
		p.Limits.MaxCost = new(*user.Limits.MaxCost)
	}
	p.Checks.Allowed = nil
	p.Privacy.AllowedProfiles = nil
	p.Privacy.RemoteSources = nil
	p.Privacy.Exclude = nil
	if err := config.Decode(raw, "project_config", &p); err != nil {
		return user, err
	}
	if user.PolicyID != "" && p.PolicyID != user.PolicyID {
		return user, errors.New("policy_id: owner policy cannot be replaced")
	}
	if p.Checks.Engine != user.Checks.Engine {
		return user, errors.New("checks.engine: user configuration only")
	}
	p.Checks.Allowed = Intersect(user.Checks.Allowed, p.Checks.Allowed)
	if user.Checks.Mode == "off" {
		p.Checks.Mode = "off"
	}
	p.Checks.Generated = p.Checks.Generated && user.Checks.Generated
	p.Checks.Mutations = p.Checks.Mutations && user.Checks.Mutations
	a, b := user.Privacy, &p.Privacy
	b.AllowedProfiles = Intersect(a.AllowedProfiles, b.AllowedProfiles)
	b.RemoteSources = Intersect(a.RemoteSources, b.RemoteSources)
	b.Exclude = append(slices.Clone(a.Exclude), b.Exclude...)
	slices.Sort(b.Exclude)
	b.Exclude = slices.Compact(b.Exclude)
	b.SaveRaw = b.SaveRaw && a.SaveRaw
	b.RetentionDays = min(a.RetentionDays, b.RetentionDays)
	if a.Network == "offline" {
		b.Network = "offline"
	}
	if a.Models == "local_only" {
		b.Models = "local_only"
	}
	if a.HostOutput == "deny" || a.HostOutput == "summary" && b.HostOutput == "full" {
		b.HostOutput = a.HostOutput
	}
	if user.Requirements.SourcePolicy == "approved_only" {
		p.Requirements.SourcePolicy = "approved_only"
	}
	prev, next := user.Limits, &p.Limits
	next.MaxCalls = min(prev.MaxCalls, next.MaxCalls)
	next.Parallel = min(prev.Parallel, next.Parallel)
	next.InputBytes = min(prev.InputBytes, next.InputBytes)
	next.OutputBytes = min(prev.OutputBytes, next.OutputBytes)
	next.MaxRetries = min(prev.MaxRetries, next.MaxRetries)
	if prev.MaxCost != nil && (next.MaxCost == nil || *prev.MaxCost < *next.MaxCost) {
		next.MaxCost = prev.MaxCost
	}
	if prev.CostPolicy == "hard" || prev.CostPolicy == "soft" && next.CostPolicy == "observe" {
		next.CostPolicy = prev.CostPolicy
	}
	if next.CostPolicy != "observe" && next.MaxCost == nil {
		return user, errors.New("limits.max_cost_usd: missing limit")
	}
	for _, entry := range []struct {
		key, old string
		val      *string
	}{
		{"run_timeout", prev.RunTimeout, &next.RunTimeout}, {"job_timeout", prev.JobTimeout, &next.JobTimeout},
	} {
		d, err := time.ParseDuration(*entry.val)
		if err != nil || d <= 0 {
			return user, fmt.Errorf("limits.%s: invalid duration", entry.key)
		}
		old, _ := time.ParseDuration(entry.old)
		if d > old {
			*entry.val = entry.old
		}
	}
	return p, nil
}
