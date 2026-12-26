package policy

import (
	"encoding/json"
	"regexp"
)

// Fail closed on common secret formats. This is an additional filter,
// independent of the path exclusions applied before opening a file.
var sensitive = regexp.MustCompile(`(?i)-----BEGIN [A-Z ]*PRIVATE KEY-----|(?:postgres(?:ql)?|mysql|mongodb(?:\+srv)?|rediss?|https?)://[^\s/@]+:[^\s/@]+@|(?:api[_-]?key|password|secret|(?:access[_-]?)?token)["']?\s*[:=]\s*["']?[^\s"',}]{6,}|bearer\s+[a-z0-9._-]{10,}|(?:gh[pousr]_|github_pat_|sk-|AKIA)[a-z0-9_-]{16,}`)

func Sensitive(text string) bool { return sensitive.MatchString(text) }

// Check decoded strings as well, so JSON escaping cannot hide a credential.
func SensitiveJSON(raw []byte) bool {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return true
	}
	var check func(any) bool
	check = func(v any) bool {
		switch x := v.(type) {
		case string:
			return Sensitive(x)
		case map[string]any:
			for key, value := range x {
				if Sensitive(key) || check(value) {
					return true
				}
				if s, ok := value.(string); ok && Sensitive(key+"="+s) {
					return true
				}
			}
		case []any:
			for _, value := range x {
				if check(value) {
					return true
				}
			}
		}
		return false
	}
	return check(v)
}
