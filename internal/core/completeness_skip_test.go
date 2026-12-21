package core

import (
	"strings"
	"testing"
)

// A completeness check that could not run may not keep the sentence that says
// the restored database matched a manifest: nothing compared it.
func TestCompletenessSkipDoesNotClaimAMatch(t *testing.T) {
	checks := []Check{
		{ID: "verify.completeness", Status: StatusPass,
			Detail: "the restored database matches a manifest taken on shop at 2026-12-21T01:48:24Z"},
		{ID: "verify.rowcounts", Status: StatusSkip, FailedToRun: true},
		{ID: "verify.tables", Status: StatusPass},
		{ID: "verify.constraints", Status: StatusPass},
	}
	foldCompleteness(checks)
	if checks[0].Status != StatusSkip {
		t.Fatalf("completeness = %s, want skip", checks[0].Status)
	}
	if strings.Contains(checks[0].Detail, "matches a manifest") {
		t.Fatalf("a skip still claims a match: %q", checks[0].Detail)
	}
	if !strings.Contains(checks[0].Detail, "could not be compared") {
		t.Fatalf("the sentence does not say what happened: %q", checks[0].Detail)
	}
}
