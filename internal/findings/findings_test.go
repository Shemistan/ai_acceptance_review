package findings

import (
	"reflect"
	"testing"

	"github.com/Shemistan/taskcheck/internal/domain"
)

func TestT09_FindingIdentity(t *testing.T) {
	c := domain.Candidate{Title: "Пропущена проверка прав", Cause: "unchecked principal", Condition: "viewer", Severity: "high", Criteria: []string{"AC-01"}, Evidence: []string{"E1"}, Location: domain.Location{Subject: "main", Path: "./export.go", Symbol: "export", Line: 10}}
	a := New(c, "J1")
	c.Title = "Ответ доступен без разрешения"
	c.Location.Line = 11
	c.Criteria = []string{"AC-02"}
	c.Evidence = []string{"E2"}
	b := New(c, "J2")
	c.Cause = "stale cache"
	other := New(c, "J2")
	merged := Merge([]domain.Finding{a, b, other})
	if len(merged) != 2 || !reflect.DeepEqual(merged, Merge([]domain.Finding{other, b, a})) {
		t.Fatal(merged)
	}
	for _, f := range merged {
		if f.Fingerprint == a.Fingerprint && (len(f.Criteria) != 2 || len(f.Originals) != 2 || len(f.Evidence) != 2 || len(f.Reviewers) != 2) {
			t.Fatal(f)
		}
	}
}
