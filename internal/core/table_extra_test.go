package core

import (
	"context"
	"strings"
	"testing"
)

// A table in the restored database that the manifest does not name is the
// signature of a manifest captured on another database. It cannot be a clean
// pass, and the sentence has to end with the remedy.
func TestExtraTableWarnsWithTheRemedy(t *testing.T) {
	eng := &drillEngine{server: "16.4", version: "16.4", tables: "public.t\npublic.extra"}
	c := &Checker{
		Eng:  eng,
		Dump: &DumpInfo{Path: "x.dump", Format: "custom"},
		Exp:  &Expectations{Source: "manifest", Tables: []string{"public.t"}},
	}
	ch, reasons := c.checkTables(context.Background())
	if ch.Status != StatusWarn {
		t.Fatalf("verify.tables = %s, want warn: %s", ch.Status, ch.Detail)
	}
	var r *Reason
	for i := range reasons {
		if reasons[i].Code == "verify.table_extra" {
			r = &reasons[i]
		}
	}
	if r == nil {
		t.Fatalf("no verify.table_extra reason: %+v", reasons)
	}
	if !strings.Contains(r.Detail, "public.extra") {
		t.Fatalf("the extra table is not named: %q", r.Detail)
	}
	if !strings.Contains(r.Message, "capture the manifest against the same database this dump came from") {
		t.Fatalf("the sentence does not end with the remedy: %q", r.Message)
	}
}
