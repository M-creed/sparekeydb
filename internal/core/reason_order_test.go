package core

import (
	"bufio"
	"os"
	"strings"
	"testing"
)

// The schema doc says failure_reasons are in detection order. The list in
// report.go is that order, and this test keeps the two from drifting: every
// code the doc documents must be in the list, in the same order.
func TestReasonOrderMatchesTheSchemaDoc(t *testing.T) {
	f, err := os.Open("../../docs/report-schema.md")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	var documented []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "| `") {
			continue
		}
		parts := strings.Split(line, "|")
		if len(parts) < 4 {
			continue
		}
		code := strings.Trim(strings.TrimSpace(parts[1]), "`")
		sev := strings.TrimSpace(parts[2])
		if sev != "fail" && sev != "warn" && sev != "error" {
			continue
		}
		documented = append(documented, code)
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if len(documented) == 0 {
		t.Fatal("no reason codes found in the doc")
	}
	if len(documented) != len(reasonOrder) {
		t.Fatalf("doc lists %d codes, reasonOrder has %d", len(documented), len(reasonOrder))
	}
	for i := range documented {
		if documented[i] != reasonOrder[i] {
			t.Fatalf("position %d: doc says %q, code says %q", i, documented[i], reasonOrder[i])
		}
	}
}

// A report with reasons added out of order comes out in the documented order.
func TestReasonsAreReportedInDetectionOrder(t *testing.T) {
	rep := &Report{SchemaVersion: SchemaVersion, Notes: []string{}}
	rep.AddReason("restore.errors", SevFail, "b", "", "", "")
	rep.AddReason("dump.truncated", SevFail, "a", "", "", "")
	rep.Finalize()
	if rep.Run.FailureReasons[0].Code != "dump.truncated" || rep.Run.FailureReasons[1].Code != "restore.errors" {
		t.Fatalf("order = %v", []string{rep.Run.FailureReasons[0].Code, rep.Run.FailureReasons[1].Code})
	}
}
