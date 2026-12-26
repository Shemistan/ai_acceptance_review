package criteria

import (
	"errors"
	"maps"
	"time"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/policy"
	"github.com/Shemistan/taskcheck/internal/source"
)

type Approved struct {
	Version   int                `json:"version"`
	Author    string             `json:"approved_by"`
	At        time.Time          `json:"approved_at"`
	Sources   map[string]string  `json:"source_hashes"`
	Criteria  []domain.Criterion `json:"criteria"`
	Fragments []domain.Fragment  `json:"fragments"`
}

// A file cannot approve itself. The owner's independent digest binds both
// the decision and the complete target set, including quotation offsets.
func LoadApproved(raw []byte, digest string, docs []source.Document) (*Approved, error) {
	var a Approved
	invalid := errors.New("criteria: revision_conflict or incomplete approval")
	if source.Hash(string(raw)) != digest || policy.Sensitive(string(raw)) {
		return nil, invalid
	}
	if err := config.Decode(raw, "approved_criteria", &a); err != nil {
		return nil, err
	}
	hashes := map[string]string{}
	for _, d := range docs {
		if d.Purpose == "target" {
			hashes[d.ID] = d.Digest
		}
	}
	p := Blind(docs)
	p.Draft = a.Criteria
	if a.At.IsZero() || !maps.Equal(hashes, a.Sources) || p.CheckDraft(a.Criteria) != nil {
		return nil, invalid
	}
	issues, err := p.CheckAudit(Audit{Version: 1, Fragments: a.Fragments})
	if err != nil || len(issues) > 0 {
		return nil, invalid
	}
	return &a, nil
}
