package eval

import (
	"encoding/json"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/providers"
	"github.com/Shemistan/taskcheck/schemas/v1"
)

// Driver adds only the two fields omitted from the general strict CLI
// projection. A dynamic operation's args cannot be a closed JSON object in
// that projection. Carry the script as JSON text and validate the decoded
// object through the existing CLI, scenario schema and frozen compiler.
type Driver struct{ providers.Driver }

func (d Driver) Args(p config.Profile, dir string, raw []byte) ([]string, error) {
	var schema map[string]any
	if err := json.Unmarshal(raw, &schema); err != nil {
		return nil, err
	}
	result := fields(fields(schema)["result"])
	if list, ok := result["criteria"]; ok {
		requireField(list, "effect_type", map[string]any{"type": "string", "enum": []string{"value", "absence", "membership", "collection", "state_change", "presence", "size", "preservation"}})
	}
	if list, ok := result["scenarios"]; ok {
		requireField(list, "script", map[string]any{"type": "string", "description": "JSON service_scenario v1 with scenario_id, subject_id, service_id, unit_ids, check_id, principal, actors, sessions, fixture, actions and assertions"})
	}
	raw, err := json.Marshal(schema)
	if err != nil {
		return nil, err
	}
	return d.Driver.Args(p, dir, raw)
}
func fields(obj any) map[string]any {
	m, _ := obj.(map[string]any)
	f, _ := m["properties"].(map[string]any)
	return f
}
func requireField(list any, name string, field any) {
	m, _ := list.(map[string]any)
	item, _ := m["items"].(map[string]any)
	properties := fields(item)
	if properties == nil {
		return
	}
	required, _ := item["required"].([]any)
	item["required"] = append(required, name)
	properties[name] = field
}

func (d Driver) Parse(raw []byte, dir string, limit int) (providers.Completion, error) {
	c, err := d.Driver.Parse(raw, dir, limit)
	if err != nil {
		return c, err
	}
	var envelope map[string]json.RawMessage
	var payload map[string]json.RawMessage
	if schemas.Decode(c.Result, &envelope) != nil || schemas.Decode(envelope["result"], &payload) != nil {
		return providers.Completion{}, providers.ErrInvalid
	}
	if payload["scenarios"] == nil {
		return c, nil
	}
	var list []map[string]json.RawMessage
	if json.Unmarshal(payload["scenarios"], &list) != nil || list == nil {
		return providers.Completion{}, providers.ErrInvalid
	}
	for _, s := range list {
		var script string
		if json.Unmarshal(s["script"], &script) != nil || schemas.Decode([]byte(script), new(json.RawMessage)) != nil || schemas.Validate("service_scenario", []byte(script)) != nil {
			return providers.Completion{}, providers.ErrInvalid
		}
		s["script"] = json.RawMessage(script)
	}
	payload["scenarios"], err = json.Marshal(list)
	if err != nil {
		return providers.Completion{}, err
	}
	envelope["result"], err = json.Marshal(payload)
	if err != nil {
		return providers.Completion{}, err
	}
	c.Result, err = json.Marshal(envelope)
	return c, err
}
