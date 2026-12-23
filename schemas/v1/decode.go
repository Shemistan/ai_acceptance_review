package schemas

import (
	"bytes"
	"encoding/json"
	"errors"
	"unicode/utf8"
)

// Decode rejects ambiguous objects before encoding/json can merge their keys.
func Decode(raw []byte, v any) error {
	if !utf8.Valid(raw) || !json.Valid(raw) {
		return errors.New("invalid JSON")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	var walk func(int) error
	walk = func(depth int) error {
		if depth > 32 {
			return errors.New("JSON depth exceeded")
		}
		token, err := d.Token()
		if err != nil {
			return err
		}
		if token != json.Delim('{') && token != json.Delim('[') {
			return nil
		}
		keys := map[string]bool{}
		for d.More() {
			if token == json.Delim('{') {
				k, err := d.Token()
				if err != nil {
					return err
				}
				key := k.(string)
				if keys[key] {
					return errors.New("duplicate JSON key")
				}
				keys[key] = true
			}
			if err := walk(depth + 1); err != nil {
				return err
			}
		}
		_, err = d.Token()
		return err
	}
	if err := walk(0); err != nil {
		return err
	}
	d = json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(v)
}
