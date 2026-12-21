package core

import (
	"context"
	"strings"
	"testing"
)

// A measured mismatch is proof. A table the manifest does not count is not, and
// it may never turn a proven mismatch into a warning: the run used to report a
// table that lost 98 of its 99 rows as pass_unverified.
func TestMeasuredMismatchOutranksAnUncountedTable(t *testing.T) {
	eng := &drillEngine{server: "16.4", version: "16.4", rowCount: "0\t1"}
	c := &Checker{
		Eng:  eng,
		Exp:  &Expectations{Source: "manifest", Tables: []string{"public.t", "public.other"}, RowsByTable: map[string]int64{"public.t": 99}},
		Dump: &DumpInfo{Path: "x.dump", Format: "custom"},
	}
	ch, reasons := c.checkRowCounts(context.Background())
	if ch.Status != StatusFail {
		t.Fatalf("verify.rowcounts = %s, want fail: %s", ch.Status, ch.Detail)
	}
	var mismatch *Reason
	for i := range reasons {
		if reasons[i].Code == "verify.rowcount_mismatch" {
			mismatch = &reasons[i]
		}
	}
	if mismatch == nil {
		t.Fatalf("no verify.rowcount_mismatch reason: %+v", reasons)
	}
	if !strings.Contains(mismatch.Detail, "public.t") {
		t.Fatalf("the mismatch does not name the table: %q", mismatch.Detail)
	}
	if len(ch.Items) == 0 {
		t.Fatal("no item for the table that lost rows")
	}
	// The uncounted table still gets its warning: it rides along, it does not
	// replace the failure.
	found := false
	for _, r := range reasons {
		if r.Code == "verify.rowcounts_uncounted" && strings.Contains(r.Object, "public.other") {
			found = true
		}
	}
	if !found {
		t.Fatalf("the uncounted table is no longer named: %+v", reasons)
	}
}

// The dump records how many rows each table's data section holds. Comparing the
// restored count with it is the restore's own fidelity check, and the code used
// to only test that an entry existed and then print that the numbers matched.
func TestRestoredCountDisagreeingWithTheDumpFails(t *testing.T) {
	eng := &drillEngine{server: "16.4", version: "16.4", rowCount: "0\t5"}
	c := &Checker{
		Eng:      eng,
		Exp:      &Expectations{Source: "manifest", Tables: []string{"public.t"}, RowsByTable: map[string]int64{}},
		DumpRows: map[string]int64{"public.t": 1},
		Dump:     &DumpInfo{Path: "x.dump", Format: "custom"},
	}
	ch, reasons := c.checkRowCounts(context.Background())
	if ch.Status != StatusFail {
		t.Fatalf("verify.rowcounts = %s, want fail: %s", ch.Status, ch.Detail)
	}
	var detail string
	for _, r := range reasons {
		if r.Code == "verify.rowcount_mismatch" {
			detail = r.Detail
		}
	}
	if !strings.Contains(detail, "public.t") || !strings.Contains(detail, "5") || !strings.Contains(detail, "1") {
		t.Fatalf("detail does not say the dump holds 1 and the restore has 5: %q", detail)
	}
}

// Without a manifest the expectations come from the dump itself. The sentence
// used to say the manifest named no count when there was no manifest at all.
func TestUncountedTableWithoutAManifestDoesNotBlameTheManifest(t *testing.T) {
	eng := &drillEngine{server: "16.4", version: "16.4", rowCount: "0\t1"}
	c := &Checker{
		Eng:  eng,
		Exp:  &Expectations{Source: "dump", Tables: []string{"public.t"}},
		Dump: &DumpInfo{Path: "x.dump", Format: "custom"},
	}
	_, reasons := c.checkRowCounts(context.Background())
	if len(reasons) != 1 {
		t.Fatalf("reasons = %+v, want one", reasons)
	}
	if strings.Contains(reasons[0].Message, "manifest") {
		t.Fatalf("message blames a manifest that does not exist: %q", reasons[0].Message)
	}
	if !strings.Contains(reasons[0].Message, "the dump") {
		t.Fatalf("message does not say the dump has no count: %q", reasons[0].Message)
	}
}

// The two totals a report shows as expected and actual rows have to cover every
// table the run compared. A table the manifest does not count is still compared,
// against the dump's own count, and leaving it out made the totals describe a
// subset of the tables the sentence beside them counted.
func TestRowTotalsCoverTheTablesComparedWithTheDump(t *testing.T) {
	c := &Checker{
		Eng: &rowCountStub{},
		Exp: &Expectations{
			Source:      "manifest",
			Tables:      []string{"public.t", "public.other"},
			RowsByTable: map[string]int64{"public.t": 7},
		},
		DumpRows: map[string]int64{"public.other": 7},
		Dump:     &DumpInfo{Path: "x.dump", Format: "custom"},
	}
	ch, _ := c.checkRowCounts(context.Background())
	if ch.Expected != int64(14) || ch.Actual != int64(14) {
		t.Fatalf("expected/actual = %d/%d, want 14/14: one table from the manifest and one from the dump", ch.Expected, ch.Actual)
	}
}

// rowCountStub answers the two queries the row-count check makes, with two
// tables of seven rows each.
type rowCountStub struct{ drillEngine }

func (r *rowCountStub) Query(ctx context.Context, sql string) (string, error) {
	switch {
	case strings.Contains(sql, "format('%I.%I'"):
		return "\"public\".\"t\"\tpublic.t\n\"public\".\"other\"\tpublic.other", nil
	case strings.Contains(sql, "count(*)::text FROM"):
		return "0\t7\n1\t7", nil
	}
	return "", nil
}
