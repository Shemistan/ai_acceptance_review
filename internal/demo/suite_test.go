package demo

import (
	"maps"
	"os"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"
)

type pair struct {
	ID, Family, Project, Task string
	Variants                  []string
}
type gap struct{ Pair, Variant, Condition string }
type suite struct {
	Version, Seed, Repeats int
	Pairs                  []pair
	Gaps                   []gap
}

func loadSuite(t *testing.T) suite {
	t.Helper()
	var s suite
	if err := yaml.Unmarshal(read(t, projects, "suite.yaml"), &s); err != nil {
		t.Fatal(err)
	}
	return s
}
func TestT53_T78_Pairs(t *testing.T) {
	s := loadSuite(t)
	if s.Version != 1 || s.Repeats != 1 || s.Seed == 0 || len(s.Gaps) == 0 {
		t.Fatal("missing suite metadata or controls")
	}
	families := map[string]int{}
	seen := map[string]string{}
	for _, p := range s.Pairs {
		if !slices.Contains(names, p.Project) || p.ID == "" || seen[p.ID] != "" || p.Task == "" || len(p.Variants) != 2 || p.Variants[0] == p.Variants[1] {
			t.Fatal(p)
		}
		for _, v := range p.Variants {
			if !slices.Contains(variants(t, p.Project), v) {
				t.Fatal(p)
			}
		}
		seen[p.ID] = p.Project
		families[p.Family]++
	}
	if !maps.Equal(families, map[string]int{"backend": 6, "ui": 5, "fullstack": 5, "contract": 4}) {
		t.Fatal(families)
	}
	for _, g := range s.Gaps {
		if seen[g.Pair] == "" || g.Condition == "" || !slices.Contains(variants(t, seen[g.Pair]), g.Variant) {
			t.Fatal(g)
		}
	}
}

// Called by the host only after every HTTP subtest for this project reported.
// The answers never enter a build, probe, or temporary repository.
func checkAnswers(t *testing.T, project string) {
	t.Helper()
	type answer struct {
		Code   *int
		Reason string
	}
	var keys struct {
		Marker         string
		Version        int
		Variants, Gaps map[string]answer
	}
	data := read(t, os.DirFS("../../testdata/eval-answers"), project+".yaml")
	if err := yaml.Unmarshal(data, &keys); err != nil {
		t.Fatal(err)
	}
	s := loadSuite(t)
	versions := variants(t, project)
	if keys.Marker != sealed || keys.Version != s.Version || len(keys.Variants) != len(versions) {
		t.Fatal("incorrect answer set")
	}
	for _, v := range versions {
		a := keys.Variants[v]
		if a.Code == nil || !slices.Contains([]int{0, 10, 20}, *a.Code) || a.Reason == "" {
			t.Fatalf("missing answer for %s", v)
		}
	}
	for _, p := range s.Pairs {
		if p.Project != project {
			continue
		}
		var codes []int
		for _, v := range p.Variants {
			a, ok := keys.Variants[v]
			if !ok {
				t.Fatal(v)
			}
			codes = append(codes, *a.Code)
		}
		slices.Sort(codes)
		if !slices.Equal(codes, []int{0, 10}) {
			t.Error(p.ID)
		}
		for _, g := range s.Gaps {
			if g.Pair == p.ID {
				a := keys.Gaps[g.Condition]
				if a.Code == nil || *a.Code != 20 || a.Reason == "" {
					t.Error(g)
				}
			}
		}
	}
}
