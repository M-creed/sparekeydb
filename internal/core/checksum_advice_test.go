package core

import (
	"context"
	"strings"
	"testing"
)

// --checksum-tables narrows the dump's checksum sample; it cannot add a table
// the sample left out. The advice used to tell the reader to do exactly that.
func TestChecksumAdviceNamesALeverThatWorks(t *testing.T) {
	eng := &drillEngine{server: "16.4", version: "16.4"}
	c := &Checker{
		Eng:  eng,
		Dump: &DumpInfo{Path: "x.dump", Format: "custom"},
		Exp:  &Expectations{Source: "manifest"},
	}
	ch, _ := c.checkChecksums(context.Background())
	if ch.Status != StatusSkip {
		t.Fatalf("verify.checksums = %s, want skip: %s", ch.Status, ch.Detail)
	}
	if strings.Contains(ch.Detail, "set --checksum-tables to force one") {
		t.Fatalf("the advice still cannot work: %q", ch.Detail)
	}
	if !strings.Contains(ch.Detail, "--digests") {
		t.Fatalf("the advice does not name a lever that works: %q", ch.Detail)
	}
}
