package core

import (
	"context"
	"strings"
	"testing"
)

// When the comparisons contradict the manifest, the completeness sentence has
// to say so instead of still claiming a match.
func TestCompletenessProseSaysItDidNotMatch(t *testing.T) {
	eng := &drillEngine{server: "16.4", version: "16.4", restored: "1\n"}
	eng.rowCount = "0\t2" // the manifest expects one row, the restore has two
	useEngine(t, eng)

	rep, err := RunDrill(context.Background(), Options{
		DumpPath:     "../../test/fixtures/good.dump",
		ManifestPath: writeManifest(t, strings.Repeat("0", 64)),
		TargetKind:   "docker",
	})
	if err != nil {
		t.Fatalf("drill: %v", err)
	}
	var comp *Check
	for i := range rep.Verification.Checks {
		if rep.Verification.Checks[i].ID == "verify.completeness" {
			comp = &rep.Verification.Checks[i]
		}
	}
	if comp == nil {
		t.Fatal("no completeness check")
	}
	if comp.Status != StatusFail {
		t.Fatalf("completeness = %s, want fail", comp.Status)
	}
	if strings.Contains(comp.Detail, "matches a manifest") {
		t.Errorf("the detail still claims a match: %q", comp.Detail)
	}
	if !strings.Contains(comp.Detail, "does not match") {
		t.Errorf("the detail does not say it did not match: %q", comp.Detail)
	}
	// The comparisons contradicted the manifest, so the report says "failed": a
	// comparison that could not be made is the other word, and the console, the
	// page and the JSON all read this one.
	if rep.Run.Completeness != CompletenessFailed {
		t.Errorf("Run.Completeness = %q, want failed: the comparisons contradicted the manifest", rep.Run.Completeness)
	}
}
