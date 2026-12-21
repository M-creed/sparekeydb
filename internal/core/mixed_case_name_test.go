package core

import (
	"context"
	"os"
	"strings"
	"testing"
)

// public."MixedCaseOrders" is the name that broke: trimming the quotes from the
// whole name kept the opening quote and dropped the closing one, so the dump
// side said public."MixedCaseOrders while the restored database said
// public.MixedCaseOrders. verify.tables did not notice, because it strips quotes
// on both sides before comparing, so the damage was quieter: rows_by_table
// carried the broken key in the report, the checksum sample and the note named a
// table that does not exist, and a --checksum-tables request for the table found
// nothing to compare.
//
// test/fixtures/mixed-case.sql is real pg_dump -Fp output for a database with
// public.customers and public."MixedCaseOrders". The statements pg_restore
// writes for that same database as a custom archive are these same statements,
// which is what the dump-side parser reads in either format.
func mixedCaseSQL(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("../../test/fixtures/mixed-case.sql")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func parseMixedCase(t *testing.T) *StreamStats {
	t.Helper()
	st, err := ParseSQLStream(strings.NewReader(mixedCaseSQL(t)),
		StreamOpts{Checksums: true, PerTableCapBytes: 64 << 20, GlobalCapBytes: 384 << 20})
	if err != nil {
		t.Fatal(err)
	}
	if st.Unclosed != "" {
		t.Fatalf("the fixture was not read to the end: %s", st.Unclosed)
	}
	return st
}

func nameKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// The dump side is where the name comes from: the tables it lists, the rows it
// counts per table, and the tables it samples for checksums all have to carry
// the name without quotes.
func TestMixedCaseTableNameIsBareOnTheDumpSide(t *testing.T) {
	st := parseMixedCase(t)

	if got := st.RowsByTable["public.MixedCaseOrders"]; got != 7 {
		t.Fatalf("rows for public.MixedCaseOrders = %d, want 7 (keys: %v)", got, nameKeys(st.RowsByTable))
	}
	found := false
	for _, n := range st.Tables {
		if strings.Contains(n, `"`) {
			t.Fatalf("a table name kept its quotes: %q (all: %v)", n, st.Tables)
		}
		if n == "public.MixedCaseOrders" {
			found = true
		}
	}
	if !found {
		t.Fatalf("public.MixedCaseOrders is not among the dump's tables: %v", st.Tables)
	}
	if _, ok := st.Checksum["public.MixedCaseOrders"]; !ok {
		t.Fatalf("the checksum sample does not key public.MixedCaseOrders: %v", nameKeys(st.Checksum))
	}
	for n := range st.RowsByTable {
		if strings.Contains(n, `"`) {
			t.Fatalf("rows_by_table carries a quoted name: %q", n)
		}
	}
}

// The sentence the user reads has to name the table the way the restored
// database does, because it is the sentence that says what was compared.
func TestMixedCaseTableNameInTheChecksumNote(t *testing.T) {
	st := parseMixedCase(t)
	d := &drill{rep: &Report{}}
	plan, _ := d.checksumPlan(st, 16, 16)
	note := ""
	for _, n := range d.rep.Notes {
		if strings.HasPrefix(n, "checksums cover ") {
			note = n
		}
	}
	if note == "" {
		t.Fatalf("no checksum note: %v", d.rep.Notes)
	}
	if !strings.Contains(note, "public.MixedCaseOrders") || strings.Contains(note, `public."`) {
		t.Fatalf("the note does not name the table as the restored database does: %q", note)
	}
	if len(plan) == 0 {
		t.Fatal("nothing was sampled for checksums")
	}
}

// With and without a manifest, and for both dump formats, a healthy dump of
// these two tables passes verify.tables. The name the dump side produces and
// the name the restored database reports have to be the same string, or a
// healthy dump reports one table missing and one extra.
func TestMixedCaseTableNameMatchesTheRestoredDatabase(t *testing.T) {
	st := parseMixedCase(t)
	for _, format := range []string{"custom", "plain"} {
		for _, withManifest := range []bool{false, true} {
			name := format + ", no manifest"
			if withManifest {
				name = format + ", with a manifest"
			}
			t.Run(name, func(t *testing.T) {
				eng := &drillEngine{server: "16.4", version: "16.4",
					tables: "public.customers\npublic.MixedCaseOrders"}
				c := &Checker{
					Eng:         eng,
					Dump:        &DumpInfo{Path: "mixed-case." + format, Format: format},
					DumpRows:    st.RowsByTable,
					DumpObjects: &TOCHeader{Tables: len(st.Tables)},
				}
				if withManifest {
					c.Exp = &Expectations{
						Source:      "manifest",
						Tables:      []string{"public.customers", "public.MixedCaseOrders"},
						RowsByTable: map[string]int64{"public.customers": 5, "public.MixedCaseOrders": 7},
					}
				} else {
					c.Exp = &Expectations{Source: "dump", Tables: st.Tables, RowsByTable: st.RowsByTable}
				}
				ch, reasons := c.checkTables(context.Background())
				if ch.Status != StatusPass {
					t.Fatalf("verify.tables = %s: %s (reasons: %+v)", ch.Status, ch.Detail, reasons)
				}
				for _, r := range reasons {
					if strings.Contains(r.Object, `"`) || strings.Contains(r.Detail, `"`) {
						t.Fatalf("a reason carries a quoted table name: %+v", r)
					}
				}
			})
		}
	}
}
