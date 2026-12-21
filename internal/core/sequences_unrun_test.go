package core

import (
	"context"
	"testing"
)

func sequencesCheck(t *testing.T, eng Engine) (Check, []Reason) {
	t.Helper()
	c := &Checker{
		Eng:  eng,
		Dump: &DumpInfo{Path: "x.dump", Format: "custom"},
		Exp: &Expectations{
			Source:  "manifest",
			Setvals: map[string]int64{"public.s": 7},
		},
	}
	return c.checkSequences(context.Background())
}

// The owner query is part of the check. When it fails the check has not made
// the comparison it names, so it may not read as a pass.
func TestSequencesOwnerQueryFailureIsNotAPass(t *testing.T) {
	eng := &drillEngine{server: "16.4", version: "16.4", failQuery: "a.attname"}
	ch, _ := sequencesCheck(t, eng)
	if ch.Status != StatusSkip || !ch.FailedToRun {
		t.Fatalf("verify.sequences = %s failed_to_run=%v, want skip with failed_to_run", ch.Status, ch.FailedToRun)
	}
}

// One table whose highest id cannot be read used to drop the guard for every
// sequence at once, and the check still passed.
func TestSequencesMaxQueryFailureIsNotAPass(t *testing.T) {
	eng := &drillEngine{server: "16.4", version: "16.4", failQuery: "max("}
	ch, _ := sequencesCheck(t, eng)
	if ch.Status != StatusSkip || !ch.FailedToRun {
		t.Fatalf("verify.sequences = %s failed_to_run=%v, want skip with failed_to_run: %s", ch.Status, ch.FailedToRun, ch.Detail)
	}
}
