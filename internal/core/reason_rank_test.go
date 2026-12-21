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
// package actually emits out of its own source and requires each one to have a
// rank.
//
// It reads string literals, so a code built at run time - fmt.Sprintf("verify.%s")
// - is invisible to it. There are none today; if one is added, this test cannot
// see it and the doc has to be checked by hand.
func TestEveryEmittedReasonCodeHasARank(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	lit := regexp.MustCompile(`(?:Code:\s*"([a-z0-9_.]+)")|AddReason\(\s*"([a-z0-9_.]+)"`)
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
		for _, m := range lit.FindAllStringSubmatch(string(src), -1) {
			code := m[1]
			if code == "" {
				code = m[2]
			}
			if seen[code] {
				continue
			}
			seen[code] = true
			if reasonRank(code) == len(reasonOrder) {
				t.Errorf("%s is emitted but has no rank in reasonOrder, so it would sort last silently", code)
			}
		}
	}
	if len(seen) < 10 {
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
