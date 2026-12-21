package core

import (
	"context"
	"testing"
)

// Ctrl-C is not an internal fault. The report says the run was interrupted, so
// a reader does not go looking for a bug in the tool.
func TestInterruptIsReportedAsInterrupted(t *testing.T) {
	eng := &drillEngine{server: "16.4", version: "16.4", restored: "1\n", restoreErr: context.Canceled}
	useEngine(t, eng)

	rep, err := RunDrill(context.Background(), Options{
		DumpPath:   "../../test/fixtures/good.dump",
		TargetKind: "docker",
		Logf:       func(string, ...any) {},
	})
	if err != nil {
		t.Fatalf("drill: %v", err)
	}
	if !rep.HasReason("restore.interrupted") {
		t.Fatalf("no restore.interrupted reason: %+v", rep.Run.FailureReasons)
	}
	if rep.HasReason("internal.error") {
		t.Fatalf("an interrupt is still reported as an internal error: %+v", rep.Run.FailureReasons)
	}
}
