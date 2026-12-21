package core

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// A manifest that cannot be read ends the run before the target starts: there
// is nothing to learn from pulling an image for a run that cannot be judged.
func TestBadManifestStopsBeforeTheTargetStarts(t *testing.T) {
	eng := &drillEngine{server: "16.4", version: "16.4", restored: "1\n"}
	useEngine(t, eng)

	path := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err := RunDrill(context.Background(), Options{
		DumpPath:     "../../test/fixtures/good.dump",
		ManifestPath: path,
		TargetKind:   "docker",
		Logf:         func(string, ...any) {},
	})
	if err != nil {
		t.Fatalf("drill: %v", err)
	}
	if !rep.HasReason("manifest.invalid") {
		t.Fatalf("no manifest.invalid reason: %+v", rep.Run.FailureReasons)
	}
	if rep.Target.Engine != "" || rep.Target.ServerVersion != "" {
		t.Fatalf("the target was started for a manifest that cannot be used: %+v", rep.Target)
	}
	for _, c := range rep.Verification.Checks {
		if c.Status != StatusSkip {
			t.Fatalf("a check ran after the manifest was rejected: %s %s", c.ID, c.Status)
		}
	}
}
