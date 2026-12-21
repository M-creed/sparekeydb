package main

import (
	"testing"
	"time"
)

// A flag that cannot mean anything is refused by name, before the drill runs.
func TestBadRunFlagsNamesTheFlag(t *testing.T) {
	cases := []struct {
		name    string
		target  string
		image   string
		jobs    int
		timeout time.Duration
		json    string
		html    string
		want    string
	}{
		{"target", "kubernetes", "postgres:16", 1, time.Minute, "", "", "--target"},
		{"image", "docker", "  ", 1, time.Minute, "", "", "--image"},
		{"jobs", "docker", "postgres:16", 0, time.Minute, "", "", "--jobs"},
		{"timeout", "docker", "postgres:16", 1, 0, "", "", "--timeout"},
		{"same path", "docker", "postgres:16", 1, time.Minute, "/tmp/r.json", "/tmp/r.json", "--json and --html"},
	}
	for _, tc := range cases {
		got := badRunFlags(tc.target, tc.image, tc.jobs, tc.timeout, tc.json, tc.html)
		if got == "" || !contains(got, tc.want) {
			t.Fatalf("%s: got %q, want it to name %q", tc.name, got, tc.want)
		}
	}
	if got := badRunFlags("docker", "postgres:16", 1, time.Minute, "a.json", "b.html"); got != "" {
		t.Fatalf("a good set was refused: %q", got)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
