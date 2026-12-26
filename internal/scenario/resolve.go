package scenario

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/Shemistan/taskcheck/internal/registry"
)

// Results contains outputs of completed steps keyed by "step_id.field".
// Resolution never interpolates strings or evaluates data as expressions.
type Results map[string]Value

func (r Results) Resolve(value any) (any, error) {
	switch v := value.(type) {
	case Ref:
		result, ok := r[v.Ref]
		if !ok || !result.Present || result.Truncated {
			return nil, fmt.Errorf("unavailable output %q", v.Ref)
		}
		return result.Data, nil
	case map[string]any:
		ref, ok := v["ref"].(string)
		if !ok || len(v) != 1 {
			return nil, errors.New("invalid reference")
		}
		return r.Resolve(Ref{ref})
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			resolved, err := r.Resolve(item)
			if err != nil {
				return nil, err
			}
			out[i] = resolved
		}
		return out, nil
	default:
		return value, nil
	}
}

// Arguments checks runtime values again at the executor boundary. In
// particular, an omitted argument stays omitted regardless of API defaults.
func (r Results) Arguments(stepID string, plan Compiled, a registry.Approval) (map[string]any, error) {
	if plan.RegistryDigest != a.Digest || a.Service.Digest() != a.Digest || plan.Digest != digest(a.Digest, plan.Scenario) {
		return nil, errors.New("stale plan")
	}
	for _, step := range plan.Actions {
		if step.ID != stepID {
			continue
		}
		for _, check := range a.Service.Checks {
			if check.ID != plan.Check {
				continue
			}
			for _, op := range check.Operations {
				if op.ID != step.Operation || op.Excluded {
					continue
				}
				args := map[string]any{}
				for _, key := range slices.Sorted(maps.Keys(step.Args)) {
					resolved, err := r.Resolve(step.Args[key])
					if err != nil {
						return nil, err
					}
					if !matches(resolved, op.Inputs[key].Type) {
						return nil, fmt.Errorf("invalid output for %s", key)
					}
					if values, ok := array(resolved); ok && len(values) > check.Limits.Rows {
						return nil, errors.New("max_rows exceeded")
					}
					args[key] = resolved
				}
				return args, nil
			}
		}
	}
	return nil, errors.New("unknown step")
}
