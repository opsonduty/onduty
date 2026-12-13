package main

import "testing"

func rep(ids ...string) report {
	var r report
	for _, id := range ids {
		r.Findings = append(r.Findings, map[string]any{"id": id, "summary": id + " text with /data and locaton"})
	}
	return r
}

func TestScore(t *testing.T) {
	two := []want{{Finding: "disk-full", Keywords: []string{"/data"}}, {Finding: "service-down", Keywords: []string{"locaton"}}}
	cases := []struct {
		name string
		exp  expected
		rep  report
		pass bool
	}{
		{"healthy clean", expected{Exact: true}, rep(), true},
		{"healthy with a finding", expected{Exact: true}, rep("high-load"), false},
		{"two found", expected{Expect: two, Exact: true}, rep("service-down", "disk-full"), true},
		{"one of two", expected{Expect: two, Exact: true}, rep("disk-full"), false},
		{"extra finding, exact", expected{Expect: two, Exact: true}, rep("disk-full", "service-down", "oom-kill"), false},
		{"extra finding, not exact", expected{Expect: two}, rep("disk-full", "service-down", "oom-kill"), true},
		{"keyword only in id", expected{Expect: []want{{Finding: "oom-kill", Keywords: []string{"oom-kill"}}}}, report{Findings: []map[string]any{{"id": "oom-kill", "summary": "x"}}}, false},
	}
	for _, tc := range cases {
		if got, why := score(tc.exp, tc.rep); got != tc.pass {
			t.Errorf("%s: pass=%v (%s), want %v", tc.name, got, why, tc.pass)
		}
	}
}

func TestScoreAny(t *testing.T) {
	f := func(id, summary string) map[string]any { return map[string]any{"id": id, "summary": summary} }
	disk := []want{{Finding: "disk-full", Keywords: []string{"/data"}}}
	cases := []struct {
		name string
		exp  expected
		rep  report
		pass bool
	}{
		{"other id, keyword hit", expected{Expect: disk, Exact: true}, report{Findings: []map[string]any{f("disk-growing", "/data grows")}}, true},
		{"right id, no keyword", expected{Expect: disk}, report{Findings: []map[string]any{f("disk-full", "/var is full")}}, false},
		{"keyword only in id", expected{Expect: []want{{Finding: "x", Keywords: []string{"oom"}}}}, report{Findings: []map[string]any{f("oom-kill", "killed")}}, false},
		{"unrelated extra, exact", expected{Expect: disk, Exact: true}, report{Findings: []map[string]any{f("a", "/data"), f("b", "load")}}, false},
		{"two findings same keyword, exact", expected{Expect: disk, Exact: true}, report{Findings: []map[string]any{f("a", "/data"), f("b", "/data too")}}, true},
		{"healthy", expected{Exact: true}, report{}, true},
		{"healthy with finding", expected{Exact: true}, report{Findings: []map[string]any{f("a", "x")}}, false},
	}
	for _, tc := range cases {
		if got, why := scoreAny(tc.exp, tc.rep); got != tc.pass {
			t.Errorf("%s: pass=%v (%s), want %v", tc.name, got, why, tc.pass)
		}
	}
}

// TestScorersKeepFindingIDs: scoring must not consume the report, so the
// false-positive line of either scorer names the finding (it used to read
// "false positive: " with -any, after score had deleted every id).
func TestScorersKeepFindingIDs(t *testing.T) {
	r := rep("service-down")
	for name, scorer := range map[string]func(expected, report) (bool, string){"score": score, "scoreAny": scoreAny} {
		for range 2 {
			if _, why := scorer(expected{Exact: true}, r); why != "false positive: service-down" {
				t.Errorf("%s: %q", name, why)
			}
		}
	}
}
