// Package criteria builds the blind payload and validates both directions
// of the independent audit against the original, unnormalized UTF-8 bytes.
package criteria

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/source"
)

type Target struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}
type Packet struct {
	Targets    []Target           `json:"targets"`
	Draft      []domain.Criterion `json:"criteria,omitempty"`
	Correction []domain.Fragment  `json:"correction,omitempty"`
}
type Extraction struct {
	Version  int                `json:"schema_version"`
	Criteria []domain.Criterion `json:"criteria"`
}
type Audit struct {
	Version   int               `json:"schema_version"`
	Fragments []domain.Fragment `json:"fragments"`
}

func Blind(docs []source.Document) Packet {
	var p Packet
	for _, d := range docs {
		if d.Purpose == "target" {
			p.Targets = append(p.Targets, Target{d.ID, d.Text})
		}
	}
	return p
}

func (p Packet) Valid(q domain.Quote) bool {
	for _, t := range p.Targets {
		if t.ID != q.ID {
			continue
		}
		if q.Start < 0 || q.End > len(t.Text) || q.Start >= q.End || strings.TrimSpace(q.Text) == "" || !utf8.ValidString(q.Text) || t.Text[q.Start:q.End] != q.Text {
			return false
		}
		return q.StartLine == 1+strings.Count(t.Text[:q.Start], "\n") && q.EndLine == 1+strings.Count(t.Text[:q.End-1], "\n")
	}
	return false
}
func (p Packet) CheckDraft(d []domain.Criterion) error {
	for i, c := range d {
		if c.ID != fmt.Sprintf("AC-%02d", i+1) || !p.Valid(c.Source) || !c.Mandatory || c.Then == "" || len(c.Evidence) == 0 || len(c.Surfaces) == 0 || c.ExcludedUntil != nil || c.Status != "" {
			return fmt.Errorf("criteria[%d]: invalid requirement or quote", i)
		}
		for _, q := range c.Preconditions {
			if !p.Valid(q) {
				return fmt.Errorf("criteria[%d]: invalid precondition", i)
			}
		}
	}
	return nil
}

func contains(q, r domain.Quote) bool { return q.ID == r.ID && q.Start <= r.Start && q.End >= r.End }

// CheckAudit accepts shared preconditions but never an unapproved exclusion.
// A missed fragment is itself a valid audit result and triggers correction.
func (p Packet) CheckAudit(a Audit) ([]string, error) {
	covered := map[string][]bool{}
	byID := map[string]domain.Criterion{}
	mapped := map[string]bool{}
	for _, t := range p.Targets {
		covered[t.ID] = make([]bool, len(t.Text))
	}
	for _, c := range p.Draft {
		byID[c.ID] = c
	}
	var questions []string
	for _, f := range a.Fragments {
		q := f.Source
		c, known := byID[f.Criterion]
		if !p.Valid(q) || f.Criterion != "" && !known {
			return nil, fmt.Errorf("invalid audit reference")
		}
		switch f.Decision {
		case "mapped", "duplicate":
			linked := contains(c.Source, q)
			for _, pre := range c.Preconditions {
				linked = linked || contains(pre, q)
			}
			if !known || !linked || f.Decision == "duplicate" && f.Reason == "" {
				return nil, fmt.Errorf("unsupported mapping")
			}
			if contains(c.Source, q) && f.Decision == "mapped" {
				mapped[c.ID] = true
			}
		case "missing", "ambiguous", "excluded":
			if f.Reason == "" {
				return nil, fmt.Errorf("missing audit reason")
			}
			questions = append(questions, fmt.Sprintf("%s %q — %s", q.ID, q.Text, f.Reason))
		default:
			return nil, fmt.Errorf("unknown audit decision")
		}
		for i := q.Start; i < q.End; i++ {
			covered[q.ID][i] = true
		}
	}
	for _, c := range p.Draft {
		if !mapped[c.ID] {
			questions = append(questions, c.ID+" — нет подтверждения для "+c.Source.Text)
		}
	}
	for _, t := range p.Targets {
		offset := 0
		for line := range strings.SplitAfterSeq(t.Text, "\n") {
			for i, r := range line {
				if !covered[t.ID][offset+i] && !unicode.IsSpace(r) && !unicode.IsPunct(r) {
					questions = append(questions, t.ID+" — не разобрано: "+strings.TrimSpace(line))
					break
				}
			}
			offset += len(line)
		}
	}
	if len(p.Draft) == 0 {
		questions = append(questions, "Нет проверяемых требований. Уточните ожидаемый результат.")
	}
	return questions, nil
}
