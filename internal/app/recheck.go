package app

import (
	"maps"
	"slices"

	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/policy"
)

// Keep owner edits as inputs only. Re-extract requirements and create a new
// routing plan and budget even when the original scenario still applies.
func (e Engine) retain(p *domain.Plan, b Binding, rules []policy.Rule) {
	old := e.Previous
	if old == nil || old.Plan.Edit == nil {
		return
	}
	incompatible := func() {
		p.Questions = append(p.Questions, "Уточнение прежнего плана требует повторного согласования.")
		p.Gaps = append(p.Gaps, domain.Missing("plan", old.Plan.ID, "incompatible_edit", "Изменились входы уточнения", "Сверить требования и операции"))
	}
	if b.SettingsHash != old.Binding.SettingsHash || !slices.Equal(b.SourceHashes, old.Binding.SourceHashes) || !slices.Equal(b.Approvals, old.Binding.Approvals) || !maps.Equal(p.Registries, old.Plan.Registries) || domain.Digest(p.Criteria) != domain.Digest(old.Plan.Criteria) || domain.Digest(rules) != domain.Digest(old.Rules) {
		incompatible()
		return
	}
	if len(old.Edits) == 0 {
		incompatible()
		return
	}
	scenarios := slices.Clone(p.Scenarios)
	for _, patch := range old.Edits {
		for _, change := range patch.Changes {
			switch change.Op {
			case "include_scenario", "replace_scenario":
				index := slices.IndexFunc(old.Plan.Scenarios, func(s domain.Scenario) bool { return s.ID == change.Scenario })
				if index < 0 {
					incompatible()
					return
				}
				item := old.Plan.Scenarios[index]
				if _, err := e.Catalogs.Compile(*p, item, rules, e.Config.Checks.Allowed); err != nil {
					incompatible()
					return
				}
				scenarios = slices.DeleteFunc(scenarios, func(s domain.Scenario) bool { return s.ID == change.Scenario })
				scenarios = append(scenarios, item)
			default:
				incompatible()
				return
			}
		}
	}
	p.Scenarios = scenarios
	p.Edit = old.Plan.Edit
}
