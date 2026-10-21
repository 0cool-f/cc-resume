package store

import (
	"reflect"
	"testing"
	"time"
)

var rulesNow = time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)

func ruleFixture() []Session {
	day := 24 * time.Hour
	return []Session{
		{ID: "empty-old", Cwd: "/p/a", Prompts: 0, Messages: 0, Bytes: 1 << 20, LastActive: rulesNow.Add(-90 * day)},
		{ID: "empty-new", Cwd: "/p/b", Prompts: 0, Messages: 1, Bytes: 2 << 20, LastActive: rulesNow.Add(-1 * day)},
		{ID: "busy-old", Cwd: "/p/a", Prompts: 5, Messages: 40, Bytes: 300 << 20, LastActive: rulesNow.Add(-40 * day)},
		{ID: "short-new", Cwd: "/p/a", Prompts: 1, Messages: 2, Bytes: 10 << 10, LastActive: rulesNow.Add(-2 * day)},
		{ID: "live-empty", Cwd: "/p/a", Prompts: 0, Messages: 0, Bytes: 5, LastActive: rulesNow, Live: true},
		{ID: "nocwd", ProjectDir: "-p-x", Prompts: 1, Messages: 9, Bytes: 7, LastActive: rulesNow.Add(-5 * day)},
	}
}

func ids(r RuleResult) []string { return r.IDs }

func TestRuleCriteria(t *testing.T) {
	cases := []struct {
		name string
		rule Rule
		want []string
		live int
	}{
		{"empty", Rule{Empty: true}, []string{"empty-old", "empty-new"}, 1},
		{"older than 30", Rule{Older: true, OlderDays: 30}, []string{"empty-old", "busy-old"}, 0},
		{"fewer than 3", Rule{Fewer: true, FewerMsgs: 3}, []string{"empty-old", "empty-new", "short-new"}, 1},
		{"project a", Rule{InProject: true, Project: "/p/a"}, []string{"empty-old", "busy-old", "short-new"}, 1},
		{"project from dir name", Rule{InProject: true, Project: "-p-x"}, []string{"nocwd"}, 0},
		{"larger than 100 MiB", Rule{Larger: true, LargerMiB: 100}, []string{"busy-old"}, 0},
		{"empty and older", Rule{Empty: true, Older: true, OlderDays: 30}, []string{"empty-old"}, 0},
		{"fewer and project", Rule{Fewer: true, FewerMsgs: 3, InProject: true, Project: "/p/a"}, []string{"empty-old", "short-new"}, 1},
		{"all criteria", Rule{Empty: true, Older: true, OlderDays: 1, Fewer: true, FewerMsgs: 2, InProject: true, Project: "/p/a", Larger: true, LargerMiB: 0}, []string{"empty-old"}, 0},
		{"no criteria", Rule{}, nil, 0},
		{"values without flags", Rule{OlderDays: 1, FewerMsgs: 100, LargerMiB: 1, Project: "/p/a"}, nil, 0},
	}
	for _, c := range cases {
		res := ApplyRule(ruleFixture(), c.rule, rulesNow)
		if !reflect.DeepEqual(ids(res), c.want) || res.Live != c.live {
			t.Errorf("%s: got %v live=%d, want %v live=%d", c.name, res.IDs, res.Live, c.want, c.live)
		}
	}
}

func TestRuleBoundaries(t *testing.T) {
	day := 24 * time.Hour
	s := Session{ID: "x", Prompts: 1, Messages: 3, Bytes: 100 << 20, LastActive: rulesNow.Add(-30 * day)}
	for name, c := range map[string]struct {
		rule Rule
		want bool
	}{
		"exactly N days is not older":     {Rule{Older: true, OlderDays: 30}, false},
		"just past N days is older":       {Rule{Older: true, OlderDays: 29}, true},
		"exactly N messages is not fewer": {Rule{Fewer: true, FewerMsgs: 3}, false},
		"one below N messages is fewer":   {Rule{Fewer: true, FewerMsgs: 4}, true},
		"exactly N MiB is not larger":     {Rule{Larger: true, LargerMiB: 100}, false},
		"one MiB below is larger":         {Rule{Larger: true, LargerMiB: 99}, true},
		"prompt present is not empty":     {Rule{Empty: true}, false},
		"zero days matches any past":      {Rule{Older: true, OlderDays: 0}, true},
		"zero messages never matches":     {Rule{Fewer: true, FewerMsgs: 0}, false},
	} {
		if got := c.rule.Matches(s, rulesNow); got != c.want {
			t.Errorf("%s: got %v", name, got)
		}
	}
}

func TestRuleResultTotals(t *testing.T) {
	res := ApplyRule(ruleFixture(), Rule{Empty: true}, rulesNow)
	if res.Bytes != 3<<20 {
		t.Errorf("bytes = %d, want %d (live session excluded)", res.Bytes, 3<<20)
	}
	for _, id := range res.IDs {
		if id == "live-empty" {
			t.Error("live session listed")
		}
	}
}

func TestPromptsCountedFromFixtures(t *testing.T) {
	s := scan(t, copyTree(t))
	want := map[string]int{idA: 2, idB: 1, idC: 1, idD: 1}
	for id, n := range want {
		if s[id].Prompts != n {
			t.Errorf("%s: Prompts = %d, want %d", id[:8], s[id].Prompts, n)
		}
	}
}
