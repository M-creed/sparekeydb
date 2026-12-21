package core

import (
	"context"
	"testing"
)

// The guard follows where the expectation came from, not the check's name: a
// dump-sourced expectation cannot be compared against a partial parse, while a
// manifest-sourced one is unaffected by it.
func TestDumpSourcedChecksDoNotRunOnAPartialParse(t *testing.T) {
	eng := &drillEngine{server: "16.4", version: "16.4", restored: "1\n"}

	dumpSourced := &Checker{Eng: eng, Dump: &DumpInfo{Path: "x.dump"},
		Exp: &Expectations{Source: "dump", Setvals: map[string]int64{"public.s": 1}}, DumpUnreliable: "a string literal is still open"}

	if ch, _ := dumpSourced.checkSequences(context.Background()); ch.Status != StatusSkip || !ch.FailedToRun {
		t.Fatalf("dump-sourced sequences = %s failed_to_run=%v, want skip with failed_to_run", ch.Status, ch.FailedToRun)
	}
	if ch, _ := dumpSourced.checkExtensions(context.Background()); ch.Status != StatusSkip || !ch.FailedToRun {
		t.Fatalf("dump-sourced extensions = %s failed_to_run=%v, want skip with failed_to_run", ch.Status, ch.FailedToRun)
	}
	// A checksum plan with no manifest digests comes from the dump's sample.
	if ch, _ := dumpSourced.checkChecksums(context.Background()); ch.Status != StatusSkip || !ch.FailedToRun {
		t.Fatalf("dump-sourced checksums = %s failed_to_run=%v, want skip with failed_to_run", ch.Status, ch.FailedToRun)
	}

	manifestSourced := &Checker{Eng: eng, Dump: &DumpInfo{Path: "x.dump"},
		Exp:            &Expectations{Source: "manifest", Setvals: map[string]int64{"public.s": 1}},
		Manifest:       &Manifest{SchemaVersion: SchemaVersion, Digests: map[string]string{"public.t": "abc"}},
		ChecksumTables: []string{"public.t"}, ChecksumWant: map[string]string{"public.t": "abc"},
		DumpUnreliable: "a string literal is still open"}
	if ch, _ := manifestSourced.checkSequences(context.Background()); ch.Status == StatusSkip && ch.FailedToRun {
		t.Fatalf("a manifest-sourced check was reported as unrun: %s", ch.Detail)
	}
}
