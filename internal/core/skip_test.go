package core

import (
	"context"
	"io"
	"strings"
	"testing"
)

// A run that steps down because a check could not run has to say so in the
// report: exit 3 with an empty failure_reasons array leaves a pipeline guessing.
func TestSkippedCoreCheckLeavesAReason(t *testing.T) {
	eng := &drillEngine{server: "16.4", version: "16.4", restored: "1\n"}
	eng.failQuery = "pg_sequence"
	useEngine(t, eng)

	rc := io.NopCloser(strings.NewReader("1\n"))
	digest, _, err := hashCopyReader(rc)
	if err != nil {
		t.Fatal(err)
	}
	_ = rc.Close()

	rep, err := RunDrill(context.Background(), Options{
		DumpPath:     "../../test/fixtures/good.dump",
		ManifestPath: writeManifest(t, digest),
		TargetKind:   "docker",
	})
	if err != nil {
		t.Fatalf("drill: %v", err)
	}
	if rep.Run.ExitCode != 3 {
		t.Fatalf("exit = %d, want 3 (a check could not run)", rep.Run.ExitCode)
	}
	if !rep.HasReason("verify.check_skipped") {
		t.Fatalf("exit 3 with no reason on the report: %v", rep.Run.FailureReasons)
	}
}
