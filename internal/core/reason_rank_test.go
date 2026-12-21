package core

import (
	"context"
	"os"
	"regexp"
	"strings"
	"testing"
)

// reasonRank returns len(reasonOrder) for a code that is not in the list, so a
// reason added later sorts last without anyone noticing: the order in the
// schema doc would stop describing the file. This test reads the codes the
// package emits out of its own source and requires each one to have a rank.
//
// It reads four shapes: a Code: "..." field, a literal first argument to
// AddReason, and a literal assigned to a variable called code, which is how
// drill.go passes dump.unsupported_format, dump.truncated and dump.corrupt to
// AddReason. A code assembled by concatenation would be invisible to it; there
// are none today.
func TestEveryEmittedReasonCodeHasARank(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	shapes := []*regexp.Regexp{
		regexp.MustCompile(`Code:\s*"([a-z0-9_.]+)"`),
		regexp.MustCompile(`AddReason\(\s*"([a-z0-9_.]+)"`),
		regexp.MustCompile(`\bcode\s*:?=\s*"([a-z0-9_.]+)"`),
		regexp.MustCompile(`\bcode,\s*\w+\s*:?=\s*"([a-z0-9_.]+)"`),
	}
	// RestoreError codes are a different vocabulary: stderr.go labels a parsed
	// pg_restore line with one of these, and neither is a failure_reason.
	notReasons := map[string]bool{"pg_restore.error": true, "psql.error": true}
	seen := map[string]bool{}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, re := range shapes {
			for _, m := range re.FindAllStringSubmatch(string(src), -1) {
				code := m[1]
				if seen[code] || notReasons[code] {
					continue
				}
				seen[code] = true
				if reasonRank(code) == len(reasonOrder) {
					t.Errorf("%s is emitted but has no rank in reasonOrder, so it would sort last silently", code)
				}
			}
		}
	}
	// The count is a guard against the scan quietly reading nothing. It is 39
	// today: 38 in the schema doc's table plus verify.interrupted.
	if len(seen) < 39 {
		t.Fatalf("only %d codes were found in the source; the scan is not reading it", len(seen))
	}
}

// One event, one reason: the interrupt is reported once, by RunAll, so the
// connect check must not report it as well. It used to, with a different
// message, and a report could say the same thing twice in two ways.
func TestConnectCheckDoesNotReportAnInterruptItself(t *testing.T) {
	eng := &drillEngine{server: "16.4", version: "16.4", restored: "1\n", failQuery: "SELECT 1"}
	c := &Checker{Eng: eng, Dump: &DumpInfo{Path: "x.dump", Format: "custom"}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	ch, reasons := c.checkConnect(ctx)
	if ch.Status != StatusSkip || !ch.FailedToRun {
		t.Fatalf("checkConnect = %s failed_to_run=%v, want a skip that could not run", ch.Status, ch.FailedToRun)
	}
	for _, r := range reasons {
		if r.Code == "verify.interrupted" {
			t.Fatalf("the connect check reports the interrupt as well: %+v", r)
		}
	}
}
