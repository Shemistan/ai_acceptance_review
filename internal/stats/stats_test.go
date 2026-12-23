package stats

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestT28_Contribution(t *testing.T) {
	a := Sample{Project: "p", Run: "r", Role: "qa", Profile: "one", Model: "A", Job: "j", Attempt: 2, Round: "1", Scope: "scope", Independent: true, Completed: true, Decisions: map[string]string{"x": "confirmed", "y": "refuted", "z": "accepted-risk", "w": "disputed"}}
	failed := a
	failed.Attempt, failed.Completed, failed.Cost = 1, false, new(8.0)
	get := func(input ...Sample) Rating {
		t.Helper()
		ratings, err := Aggregate(input, []string{"role", "profile"}, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range ratings {
			if r.By["profile"] == "one" {
				return r
			}
		}
		t.Fatal("missing rating")
		return Rating{}
	}
	single := get(a, failed, a)
	body, _ := json.Marshal(single)
	if single.Jobs != 1 || single.Completed != 1 || single.Unique != 0 || single.Confirmed != 1 || single.Refuted != 1 || single.Disputed != 1 || *single.Usefulness != 0.5 || single.Confidence != "мало данных" || !strings.Contains(string(body), `"cost_usd":null`) {
		t.Fatal(string(body))
	}
	b := a
	b.Job, b.Model, b.Profile, b.Decisions = "j2", "B", "two", nil
	if r := get(a, b); r.Unique != 1 || r.Comparable != 1 || r.Rounds != 1 {
		t.Fatal(r)
	}
	for _, mutate := range []func(*Sample){
		func(s *Sample) { s.Completed = false }, func(s *Sample) { s.Shadow = true }, func(s *Sample) { s.Independent = false },
		func(s *Sample) { s.Model = "A" }, func(s *Sample) { s.Scope = "other" }, func(s *Sample) { s.Project = "other" },
		func(s *Sample) { s.Decisions = map[string]string{"x": "confirmed"} },
	} {
		other := b
		mutate(&other)
		if get(other, a).Unique != 0 {
			t.Fatal(other)
		}
	}
	a.Seconds, a.Cost, a.Tokens = new(2.0), new(0.3), new(10)
	c := a
	c.Job, c.Seconds = "j3", new(5.0)
	samples := []Sample{a, b, c}
	r := get(samples...)
	if *r.P50 != 2 || *r.P95 != 5 || *r.Tokens != 20 || *r.Cost != 0.6 || r.Known != 1 || r.Unique != 1 || r.Confirmed != 1 {
		t.Fatal(r)
	}
	slices.Reverse(samples)
	if get(samples...).Unique != r.Unique {
		t.Fatal("order dependent")
	}
	if _, err := Aggregate(nil, []string{"bogus"}, 0); err == nil {
		t.Fatal("unknown dimension")
	}
}
