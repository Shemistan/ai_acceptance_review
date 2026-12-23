package main

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/roles"
)

func roleCatalog(ctx context.Context, repo string, c config.Config) (*roles.Catalog, string, error) {
	opt := roles.Options{Project: repo, ApprovedProject: c.Roles.Approved, Replacements: c.Roles.Replacements, MaxTemporary: &c.Orchestration.MaxDynamicRoles, Checks: map[string][]string{}}
	if config.Dir() != "" {
		opt.UserDir = filepath.Join(config.Dir(), "roles")
	}
	for role, checks := range c.Roles.Checks {
		for _, id := range checks {
			if c.Checks.Mode == "sandbox" && slices.Contains(c.Checks.Allowed, id) {
				opt.Checks[role] = append(opt.Checks[role], id)
			}
		}
	}
	cat, err := roles.Load(ctx, opt)
	if err != nil {
		return nil, "", err
	}
	var list []roles.Role
	for _, id := range cat.IDs() {
		r, _ := cat.Lookup(id)
		list = append(list, r)
	}
	for id := range c.Orchestration.Manual {
		if _, ok := cat.Lookup(id); !ok {
			return nil, "", fmt.Errorf("manual: unknown role %s", id)
		}
	}
	return cat, domain.Digest(list), nil
}
