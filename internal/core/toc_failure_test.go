package core

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// The archive listing is the only record of what the dump holds. When it cannot
// be read, the presence half of verify.constraints never ran, so that check may
// not report every index and constraint valid, and the report may not present
// zero object counts as if it had counted them.
func TestUnreadableListingIsNotACleanConstraintsPass(t *testing.T) {
	eng := &drillEngine{server: "16.4", version: "16.4", restored: "1\n",
		tocErr: errors.New("pg_restore: error: could not read from input file")}
	useEngine(t, eng)

	rep, err := RunDrill(context.Background(), Options{
		DumpPath:   "../../test/fixtures/good.dump",
		TargetKind: "docker",
	})
	if err != nil {
		t.Fatalf("drill: %v", err)
	}
	var ch *Check
	for i := range rep.Verification.Checks {
		if rep.Verification.Checks[i].ID == "verify.constraints" {
			ch = &rep.Verification.Checks[i]
		}
	}
	if ch == nil {
		t.Fatal("no verify.constraints check")
	}
	if ch.Status != StatusSkip || !ch.FailedToRun {
		t.Fatalf("verify.constraints = %s failed_to_run=%v, want skip with failed_to_run", ch.Status, ch.FailedToRun)
	}
	if !strings.Contains(ch.Detail, "archive listing was never read") {
		t.Fatalf("detail does not say why the presence half did not run: %q", ch.Detail)
	}
	notes := strings.Join(rep.Notes, "\n")
	if !strings.Contains(notes, "object counts are unknown") {
		t.Fatalf("notes do not say the object counts are unknown: %q", notes)
	}
	if rep.Run.ExitCode != 3 {
		t.Fatalf("exit = %d, want 3", rep.Run.ExitCode)
	}
}

// The same hole one level down: the listing was read, but the query that lists
// the restored indexes failed. That error used to be dropped on the floor.
func TestFailedIndexListingIsNotACleanConstraintsPass(t *testing.T) {
	eng := &drillEngine{server: "16.4", version: "16.4", restored: "1\n"}
	eng.failQuery = "c.relkind='i'"
	useEngine(t, eng)

	rep, err := RunDrill(context.Background(), Options{
		DumpPath:   "../../test/fixtures/good.dump",
		TargetKind: "docker",
	})
	if err != nil {
		t.Fatalf("drill: %v", err)
	}
	var ch *Check
	for i := range rep.Verification.Checks {
		if rep.Verification.Checks[i].ID == "verify.constraints" {
			ch = &rep.Verification.Checks[i]
		}
	}
	if ch == nil {
		t.Fatal("no verify.constraints check")
	}
	if ch.Status != StatusSkip || !ch.FailedToRun {
		t.Fatalf("verify.constraints = %s failed_to_run=%v, want skip with failed_to_run", ch.Status, ch.FailedToRun)
	}
	if !strings.Contains(ch.Detail, "index list could not be read") {
		t.Fatalf("detail does not name the failed query: %q", ch.Detail)
	}
	if rep.Run.ExitCode != 3 {
		t.Fatalf("exit = %d, want 3", rep.Run.ExitCode)
	}
}
