package policy

import "regexp"

// Fail closed on common secret formats. This is an additional filter,
// independent of the path exclusions applied before opening a file.
var sensitive = regexp.MustCompile(`(?i)-----BEGIN [A-Z ]*PRIVATE KEY-----|(?:postgres(?:ql)?|mysql|mongodb)://[^\s/@]+:[^\s/@]+@|(?:api[_-]?key|password|secret|access[_-]?token)["']?\s*[:=]\s*["']?[^\s"']{6,}|bearer\s+[a-z0-9._-]{10,}|(?:ghp_|sk-)[a-z0-9_-]{16,}`)

func Sensitive(text string) bool { return sensitive.MatchString(text) }
