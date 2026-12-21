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

// A duration that is not a duration gets the tool's own sentence, not Go's
// parse error: "invalid value "abc" for flag -timeout" names neither the shape a
// duration has nor what the flag does.
func TestABadTimeoutIsRefusedInTheToolsOwnWords(t *testing.T) {
	var code int
	out := captureStderr(t, func() {
		code = cmdRun([]string{"--dump", "x.dump", "--timeout", "abc"})
	})
	if code != 2 {
		t.Fatalf("exit code %d, want 2", code)
	}
	for _, want := range []string{"--timeout", "abc", "not a duration", "15m"} {
		if !contains(out, want) {
			t.Fatalf("the message does not say %q: %s", want, out)
		}
	}
	if contains(out, "invalid value") {
		t.Fatalf("the message is Go's parse error: %s", out)
	}
}

func TestABadJobsValueIsRefusedInTheToolsOwnWords(t *testing.T) {
	var code int
	out := captureStderr(t, func() {
		code = cmdRun([]string{"--dump", "x.dump", "--jobs", "many"})
	})
	if code != 2 {
		t.Fatalf("exit code %d, want 2", code)
	}
	for _, want := range []string{"--jobs", "many", "not a number"} {
		if !contains(out, want) {
			t.Fatalf("the message does not say %q: %s", want, out)
		}
	}
}

// --jobs 999 used to be accepted and produced a broken restore. pg_restore opens
// a connection per job; past the cap they queue on the same server.
func TestJobsIsCapped(t *testing.T) {
	if got := badRunFlags("docker", "postgres:16", 999, time.Minute, "", ""); !contains(got, "--jobs 999") || !contains(got, "maximum") {
		t.Fatalf("999 jobs was not refused by name: %q", got)
	}
	if got := badRunFlags("docker", "postgres:16", maxJobs, time.Minute, "", ""); got != "" {
		t.Fatalf("the cap itself was refused: %q", got)
	}
}
