package core

import (
	"context"
	"testing"
)

// A plain SQL dump has no archive listing, but its own statements name the
// indexes and constraints it holds. The presence half runs from those names, so
// a plain dump can still pass, and an index the restored database lacks is
// still a failure.
func TestPlainDumpPresenceHalfFailsOnAMissingIndex(t *testing.T) {
	eng := &drillEngine{server: "16.4", version: "16.4", restored: "1\n"}
	useEngine(t, eng)
	c := &Checker{
		Eng:         eng,
		Dump:        &DumpInfo{Path: "x.sql", Format: "plain"},
		Exp:         &Expectations{Source: "manifest"},
		DumpObjects: &TOCHeader{IndexNames: []string{"idx_gone"}, ConstraintNames: []string{"users_pkey"}},
	}
	ch, reasons := c.checkConstraints(context.Background())
	if ch.Status != StatusFail {
		t.Fatalf("verify.constraints = %s, want fail: %s", ch.Status, ch.Detail)
	}
	found := false
	for _, r := range reasons {
		if r.Code == "verify.constraints_invalid" {
			found = true
		}
	}
	if !found {
		t.Fatalf("no verify.constraints_invalid reason: %+v", reasons)
	}
}

// The same path passes when the dump's own names are all there.
func TestPlainDumpPresenceHalfPassesWhenNamesMatch(t *testing.T) {
	eng := &drillEngine{server: "16.4", version: "16.4", restored: "1\n"}
	useEngine(t, eng)
	c := &Checker{
		Eng:         eng,
		Dump:        &DumpInfo{Path: "x.sql", Format: "plain"},
		Exp:         &Expectations{Source: "manifest"},
		DumpObjects: &TOCHeader{IndexNames: []string{"public.t"}},
	}
	ch, _ := c.checkConstraints(context.Background())
	if ch.Status != StatusPass {
		t.Fatalf("verify.constraints = %s, want pass: %s", ch.Status, ch.Detail)
	}
}
