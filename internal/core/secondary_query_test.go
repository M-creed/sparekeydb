package core

import (
	"context"
	"io"
	"strings"
	"testing"
)

// A check is made of more than its main query. When a query inside it fails,
// the check did not run: it has to say so, the verdict has to step down, and
// the report has to name it. Skipping quietly left the run reading as pass
// while a comparison had never happened.
func TestSecondaryQueryFailureStepsTheVerdictDown(t *testing.T) {
	digest := func() string {
		rc := io.NopCloser(strings.NewReader("1\n"))
		d, _, err := hashCopyReader(rc)
		if err != nil {
			t.Fatal(err)
		}
		_ = rc.Close()
		return d
	}()

	cases := []struct {
		name     string
		fail     string
		server   string
		checkID  string
		compares bool
	}{
		{"tables listing", "relkind IN ('r','p')", "16.4", "verify.tables", true},
		{"countable tables", "relkind='r'", "16.4", "verify.rowcounts", true},
		{"row counts", "count(*)::text FROM", "16.4", "verify.rowcounts", true},
		{"constraints", "NOT convalidated", "16.4", "verify.constraints", true},
		{"version parse", "", "not-a-version", "verify.version", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			eng := &drillEngine{server: tc.server, version: "16.4", restored: "1\n"}
			if tc.fail != "" {
				eng.failQuery = tc.fail
			}
			useEngine(t, eng)

			rep, err := RunDrill(context.Background(), Options{
				DumpPath:     "../../test/fixtures/good.dump",
				ManifestPath: writeManifest(t, digest),
				TargetKind:   "docker",
			})
			if err != nil {
				t.Fatalf("drill: %v", err)
			}
			var ch *Check
			for i := range rep.Verification.Checks {
				if rep.Verification.Checks[i].ID == tc.checkID {
					ch = &rep.Verification.Checks[i]
				}
			}
			if ch == nil {
				t.Fatalf("no %s check on the report", tc.checkID)
			}
			if ch.Status != StatusSkip || !ch.FailedToRun {
				t.Fatalf("%s = %s failed_to_run=%v, want skip with failed_to_run", tc.checkID, ch.Status, ch.FailedToRun)
			}
			if rep.Run.Result != ResultPassUnverified || rep.Run.ExitCode != 3 {
				t.Fatalf("verdict = %s exit %d, want pass_unverified exit 3", rep.Run.Result, rep.Run.ExitCode)
			}
			if !rep.HasReason("verify.check_skipped") {
				t.Fatalf("no verify.check_skipped reason: %v", rep.Run.FailureReasons)
			}
			if tc.compares && rep.Run.Completeness == CompletenessVerified {
				t.Fatalf("completeness reads as verified while %s never ran", tc.checkID)
			}
		})
	}
}
