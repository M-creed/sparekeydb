package main

import (
	"io"
	"os"
	"strings"
	"testing"

	"sparekeydb/internal/core"
)

// captureStderr runs f with stderr redirected and returns what it wrote.
func captureStderr(t *testing.T, f func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	saved := os.Stderr
	os.Stderr = w
	done := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	f()
	os.Stderr = saved
	w.Close()
	return <-done
}

// --quiet trims progress chatter. It must not swallow a warning: the person
// running a quiet capture is exactly the one who needs to hear that the source
// held no tables.
func TestQuietKeepsWarnings(t *testing.T) {
	quiet := true
	logf := logfFor(&quiet)
	out := captureStderr(t, func() {
		logf("reading the source database")
		logf("warning: the source database has no tables, so this manifest records an empty database and proves nothing about a dump of anything else")
	})
	if strings.Contains(out, "reading the source database") {
		t.Errorf("--quiet printed progress chatter: %q", out)
	}
	if !strings.Contains(out, "warning: the source database has no tables") {
		t.Errorf("--quiet swallowed the warning: %q", out)
	}
	if !strings.HasPrefix(out, "sparekeydb: warning:") {
		t.Errorf("the warning did not keep the tool's prefix: %q", out)
	}

	loud := false
	out = captureStderr(t, func() {
		logfFor(&loud)("reading the source database")
	})
	if !strings.Contains(out, "reading the source database") {
		t.Errorf("without --quiet the progress line was dropped: %q", out)
	}
}

// The console line about completeness has to say which kind of unverified this
// is. A run whose comparisons failed printed "a comparison could not be made",
// which contradicts the reasons printed just above it.
func TestCompletenessLinesNameTheRightStory(t *testing.T) {
	mismatch := &core.Report{
		Run:      core.RunInfo{Completeness: core.CompletenessUnverified},
		Manifest: &core.ManifestInfo{},
		Verification: core.Verification{Checks: []core.Check{
			{ID: "verify.completeness", Status: core.StatusFail},
		}},
	}
	lines := completenessLines(mismatch)
	if len(lines) != 1 || !strings.Contains(lines[0], "completeness failed") {
		t.Fatalf("a failed comparison got %q", lines)
	}
	if strings.Contains(strings.Join(lines, " "), "could not be made") {
		t.Fatalf("a failed comparison still says it could not be made: %q", lines)
	}

	couldNotRun := &core.Report{
		Run:      core.RunInfo{Completeness: core.CompletenessUnverified},
		Manifest: &core.ManifestInfo{},
		Verification: core.Verification{Checks: []core.Check{
			{ID: "verify.completeness", Status: core.StatusSkip, FailedToRun: true},
		}},
	}
	if lines := completenessLines(couldNotRun); len(lines) != 1 || !strings.Contains(lines[0], "could not be made") {
		t.Fatalf("a comparison that never ran got %q", lines)
	}

	noManifest := &core.Report{Run: core.RunInfo{Completeness: core.CompletenessUnverified}}
	if lines := completenessLines(noManifest); len(lines) != 2 || !strings.Contains(lines[0], "no manifest was supplied") {
		t.Fatalf("a run without a manifest got %q", lines)
	}

	verified := &core.Report{Run: core.RunInfo{Completeness: core.CompletenessVerified}, Manifest: &core.ManifestInfo{}}
	if lines := completenessLines(verified); len(lines) != 0 {
		t.Fatalf("a verified run still printed %q", lines)
	}
}
