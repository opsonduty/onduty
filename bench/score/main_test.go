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
