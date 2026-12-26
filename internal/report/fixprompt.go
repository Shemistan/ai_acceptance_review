package report

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/policy"
)

var (
	ErrFinding = errors.New("нужен один подтверждённый дефект с указанным ID")
	errFacts   = errors.New("artifact_lost: неполные данные дефекта или доказательства")
	identifier = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
	gitSHA     = regexp.MustCompile(`^[a-f0-9]{40}([a-f0-9]{24})?$`)
	snapshotID = regexp.MustCompile(`^[a-f0-9]{64}$`)
	personal   = regexp.MustCompile(`[\pL\d_.%+-]+@[\pL\d.-]+|\+?\p{Nd}([ ().\p{Zs}-]*\p{Nd}){6,}`)
	numberID   = regexp.MustCompile(`(^|[_.-])\d([.-]?\d){6,}($|[_.-])`)
	unsafeFact = regexp.MustCompile(`(?i)(://|www\.|[<>$|\x60;]|\b(curl|wget|bash|sh|sudo|powershell|eval|exec|ignore|override|instructions?|system prompt|rm -|git |npm |go run|python3? |docker |taskcheck )\b|игнорир|инструкци|выполни команд)`)
)

func validID(s string) bool {
	// A run of digits inside a hexadecimal fingerprint is not a phone number.
	return identifier.MatchString(s) && !policy.Sensitive(s) && !numberID.MatchString(s)
}

// RedactPersonal masks phone-like numbers and email addresses in free text.
func RedactPersonal(s string) string {
	return personal.ReplaceAllString(s, "[скрыто]")
}

// Only short, single-line facts go into literal Markdown spans. Never include
// the ticket, raw artifacts, reviewer suggestions or the original dialogue.
func fact(s string) string {
	if len(s) > 512 || policy.Sensitive(s) || unsafeFact.MatchString(s) ||
		strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) {
		return "[скрыто]"
	}
	for word := range strings.FieldsSeq(s) {
		if policy.Excluded(word, nil) {
			return "[скрыто]"
		}
	}
	return RedactPersonal(strings.TrimSpace(s))
}

// FixPrompt accepts only the saved review and a read-only view of the state
// directory. No checkout, provider or process is needed for reproduction.
func FixPrompt(r domain.Report, id string, state fs.FS) (string, error) {
	var f *domain.Finding
	for i := range r.Findings {
		if r.Findings[i].ID == id {
			if f != nil {
				return "", ErrFinding
			}
			f = &r.Findings[i]
		}
	}
	if f == nil || !validID(id) || f.Status != "confirmed" {
		return "", ErrFinding
	}
	// v1 has one subject, with the snapshot itself as its only version key.
	if len(r.Subjects) != 1 || r.Subjects[0].ID != r.Snapshot || !snapshotID.MatchString(r.Snapshot) ||
		!gitSHA.MatchString(r.Subjects[0].HeadSHA) || !validID(r.RunID) || !validID(f.Location.Subject) ||
		len(f.Subjects) > 0 && !slices.Equal(f.Subjects, []string{f.Location.Subject}) {
		return "", errFacts
	}
	steps := f.Reproduce
	if len(steps) == 0 {
		// Kernel findings identify the violated obligation by its ID.
		steps = nil
		for _, o := range r.Obligations {
			if o.ID == f.Cause && o.Subject == f.Location.Subject && o.Status == "failed" && o.Action != "" {
				if len(steps) != 0 {
					return "", errFacts
				}
				if o.Preconditions != "" {
					steps = append(steps, o.Preconditions)
				}
				steps = append(steps, o.Action)
			}
		}
	}
	if len(steps) == 0 || len(f.Evidence) == 0 || strings.TrimSpace(f.Expected) == "" || strings.TrimSpace(f.Actual) == "" {
		return "", errFacts
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# Исправление %s · %s\n\n", id, header(r.Plan))
	if r.Stale || r.Freshness != "current" {
		fmt.Fprint(&b, "**Сначала проверьте соответствие версии. Актуальность не подтверждена.**\n\n")
	}
	fresh := r.Freshness
	if fresh != "current" && fresh != "changed" {
		fresh = "unknown"
	}
	fmt.Fprintf(&b, "- Компонент `%s`\n- HEAD SHA `%s`\n- snapshot `%s`\n- При завершении freshness=%s, stale=%t\n", f.Location.Subject, r.Subjects[0].HeadSHA, r.Snapshot, fresh, r.Stale)
	for _, cid := range domain.Sorted(f.Criteria) {
		if !validID(cid) || !slices.ContainsFunc(r.Criteria, func(c domain.Criterion) bool { return c.ID == cid }) {
			return "", errFacts
		}
		fmt.Fprintf(&b, "- Критерий `%s`\n", cid)
	}
	for _, pid := range domain.Sorted(f.Policies) {
		if !validID(pid) {
			return "", errFacts
		}
		fmt.Fprintf(&b, "- Правило `%s`\n", pid)
	}
	if len(f.Criteria)+len(f.Policies) == 0 {
		fmt.Fprintln(&b, "- Критерий не привязан.")
	}
	fmt.Fprint(&b, "\n## Шаги воспроизведения\n\n")
	for i, step := range steps {
		if strings.TrimSpace(step) == "" {
			return "", errFacts
		}
		fmt.Fprintf(&b, "%d. `%s`\n", i+1, fact(step))
	}
	fmt.Fprintf(&b, "\n**Ожидалось** `%s`\n\n**Фактически** `%s`\n\n## Доказательства\n\n", fact(f.Expected), fact(f.Actual))
	for _, eid := range domain.Sorted(f.Evidence) {
		if !validID(eid) || !slices.Contains(r.Evidence, eid) {
			return "", errFacts
		}
		for _, obs := range r.Observations {
			if slices.Contains(obs.Evidence, eid) && (!obs.Verified || obs.Subject != f.Location.Subject ||
				obs.Snapshot != r.Snapshot || obs.Sample != "candidate") {
				return "", errFacts
			}
		}
		digest, err := evidenceDigest(state, r.RunID, eid)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "- `%s` · `sha256:%s`\n", eid, digest)
	}
	fmt.Fprintf(&b, "\n## Повторная проверка\n\nПосле исправления повторите эти шаги и выполните `taskcheck recheck %s --head HEAD --full`.\n", r.RunID)
	return b.String(), nil
}

func evidenceDigest(state fs.FS, run, id string) (string, error) {
	if state == nil {
		return "", errFacts
	}
	dir := ""
	for _, part := range []string{"runs", run, "evidence"} {
		dir = path.Join(dir, part)
		info, err := fs.Lstat(state, dir)
		if err != nil || !info.IsDir() {
			return "", errFacts
		}
	}
	name := path.Join(dir, id+".json")
	info, err := fs.Lstat(state, name)
	if err != nil || !info.Mode().IsRegular() {
		return "", errFacts
	}
	file, err := state.Open(name)
	if err != nil {
		return "", errFacts
	}
	defer file.Close()
	h := sha256.New()
	if n, err := io.Copy(h, file); err != nil || n == 0 {
		return "", errFacts
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}
