package core

import (
	"context"
	"testing"
)

// Ctrl-C while the checks are running must not read as a corrupt backup: the
// checks that did not run say so, and the reason is an interrupt at error
// severity, not a connection failure at fail.
func TestInterruptDuringVerificationIsNotABrokenBackup(t *testing.T) {
	eng := &drillEngine{server: "16.4", version: "16.4", restored: "1\n"}
	useEngine(t, eng)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	rep, err := RunDrill(ctx, Options{
		DumpPath:   "../../test/fixtures/good.dump",
		TargetKind: "docker",
		Logf:       func(string, ...any) {},
	})
	if err != nil {
		t.Fatalf("drill: %v", err)
	}
	if rep.HasReason("verify.connect_failed") {
		t.Fatalf("an interrupt is reported as a failed connection: %+v", rep.Run.FailureReasons)
	}
	if !rep.HasReason("verify.interrupted") {
		t.Fatalf("no verify.interrupted reason: %+v", rep.Run.FailureReasons)
	}
	if rep.Run.Result != ResultError || rep.Run.ExitCode != 2 {
		t.Fatalf("verdict = %s exit %d, want error exit 2", rep.Run.Result, rep.Run.ExitCode)
	}
}
