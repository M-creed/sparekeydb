package core

import (
	"context"
	"strings"
	"testing"
)

// The completeness sentence describes what this run compared. It used to say
// "with data digests on N tables" whenever the manifest carried digests, even
// under --no-checksum, where no digest was compared at all.
func TestCompletenessSentenceDoesNotClaimSkippedDigests(t *testing.T) {
	m := &Manifest{
		SchemaVersion: SchemaVersion,
		Source:        SourceInfo{Database: "shop", ServerVersion: "16.4"},
		CapturedAt:    "2026-12-21T06:00:00Z",
		Tables:        []string{"public.t"},
		RowsByTable:   map[string]int64{"public.t": 1},
		RowsTotal:     1,
		Digests:       map[string]string{"public.t": "abc"},
	}
	c := &Checker{Manifest: m, SkipChecksums: true}
	ch, _ := c.checkCompleteness(context.Background())
	if !strings.Contains(ch.Detail, "no data digests compared") {
		t.Fatalf("sentence claims digests under --no-checksum: %q", ch.Detail)
	}
	if strings.Contains(ch.Detail, "with data digests on") {
		t.Fatalf("sentence still claims digest coverage: %q", ch.Detail)
	}
}

// When digests were compared, the sentence says how many tables, from the plan
// that actually ran.
func TestCompletenessSentenceNamesTheTablesItCompared(t *testing.T) {
	m := &Manifest{
		SchemaVersion: SchemaVersion,
		Source:        SourceInfo{Database: "shop", ServerVersion: "16.4"},
		CapturedAt:    "2026-12-21T06:00:00Z",
		Tables:        []string{"public.t", "public.u"},
		RowsByTable:   map[string]int64{"public.t": 1, "public.u": 1},
		RowsTotal:     2,
		Digests:       map[string]string{"public.t": "abc", "public.u": "def"},
	}
	c := &Checker{Manifest: m, ChecksumTables: []string{"public.t"}}
	ch, _ := c.checkCompleteness(context.Background())
	if !strings.Contains(ch.Detail, "compared on 1 table") {
		t.Fatalf("sentence does not say what was compared: %q", ch.Detail)
	}
}
