package core

import (
	"context"
	"strings"
	"testing"
)

// One reason code, three faults: the message has to describe the one that
// fired. "missing indexes or constraints" was printed for an invalid index and
// for an unvalidated constraint too, where nothing was missing.
func TestConstraintsMessageMatchesTheFault(t *testing.T) {
	// An invalid index: the constraints query answers "1|0".
	eng := &drillEngine{server: "16.4", version: "16.4", constraintCounts: "1|0"}
	c := &Checker{Eng: eng, Dump: &DumpInfo{Path: "x.dump"}, Exp: &Expectations{Source: "manifest"},
		DumpObjects: &TOCHeader{}}
	ch, reasons := c.checkConstraints(context.Background())
	if ch.Status != StatusFail || len(reasons) != 1 {
		t.Fatalf("status = %s reasons = %+v", ch.Status, reasons)
	}
	if strings.Contains(reasons[0].Message, "missing") {
		t.Fatalf("an invalid index is reported as missing: %q", reasons[0].Message)
	}
	if !strings.Contains(reasons[0].Message, "invalid") {
		t.Fatalf("the message does not say invalid: %q", reasons[0].Message)
	}

	// An unvalidated constraint: the query answers "0|2".
	eng2 := &drillEngine{server: "16.4", version: "16.4", constraintCounts: "0|2"}
	c2 := &Checker{Eng: eng2, Dump: &DumpInfo{Path: "x.dump"}, Exp: &Expectations{Source: "manifest"},
		DumpObjects: &TOCHeader{}}
	_, reasons2 := c2.checkConstraints(context.Background())
	if len(reasons2) != 1 {
		t.Fatalf("reasons = %+v", reasons2)
	}
	if strings.Contains(reasons2[0].Message, "missing") {
		t.Fatalf("an unvalidated constraint is reported as missing: %q", reasons2[0].Message)
	}
	if !strings.Contains(reasons2[0].Message, "not validated") {
		t.Fatalf("the message does not say unvalidated: %q", reasons2[0].Message)
	}
}
