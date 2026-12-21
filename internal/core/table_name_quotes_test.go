package core

import (
	"context"
	"strings"
	"testing"
)

// A quoted identifier can hold a space, a tab or a parenthesis. The CREATE
// line used to be cut at the first space or "(" without looking at quoting,
// while the COPY line was cut at " (", so the two names for the same table
// disagreed: public."Mixed Case" was read as public.Mixed from CREATE and
// public.Mixed Case from COPY. A healthy dump then failed verify.tables with
// the table missing after restore.
const namesWithPunctuationSQL = `SET statement_timeout = 0;
CREATE TABLE public."Mixed Case" (
    id integer,
    note text
);
COPY public."Mixed Case" (id, note) FROM stdin;
1	one
\.
CREATE TABLE public."Mixed(Case)" (
    id integer
);
COPY public."Mixed(Case)" (id) FROM stdin;
2
\.
CREATE TABLE public."tab	inside" (
    id integer
);
COPY public."tab	inside" (id) FROM stdin;
3
\.
`

func TestTableNameWithPunctuationIsReadWhole(t *testing.T) {
	st, err := ParseSQLStream(strings.NewReader(namesWithPunctuationSQL),
		StreamOpts{Checksums: true, PerTableCapBytes: 64 << 20, GlobalCapBytes: 384 << 20})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"public.Mixed Case", "public.Mixed(Case)", "public.tab\tinside"}
	for _, w := range want {
		found := false
		for _, got := range st.Tables {
			if got == w {
				found = true
			}
		}
		if !found {
			t.Fatalf("the dump's tables do not include %q: %v", w, st.Tables)
		}
		if _, ok := st.RowsByTable[w]; !ok {
			t.Fatalf("rows_by_table has no key %q: %v", w, nameKeys(st.RowsByTable))
		}
	}
	if len(st.Tables) != len(want) {
		t.Fatalf("the dump's tables are %v, want exactly %v", st.Tables, want)
	}
	// The COPY name and the CREATE name have to be the same string: that
	// agreement is what the restored database is compared against.
	for name := range st.RowsByTable {
		found := false
		for _, got := range st.Tables {
			if got == name {
				found = true
			}
		}
		if !found {
			t.Fatalf("the COPY name %q is not one of the CREATE names %v", name, st.Tables)
		}
	}
}

// The index half of the same defect: pg_restore -l prints the index name
// unquoted, so "INDEX public Mixed Idx postgres" read as "Mixed" and a healthy
// archive failed verify.constraints. The statements name it, and they are what
// the index half compares when a listing exists.
func TestIndexWithASpaceInTheNameIsNotReportedMissing(t *testing.T) {
	eng := &drillEngine{server: "16.4", version: "16.4", tables: "Mixed Idx"}
	toc := &TOCHeader{IndexNames: []string{"Mixed"}}
	stmts := &TOCHeader{IndexNames: []string{"Mixed Idx"}}
	c := &Checker{
		Eng:         eng,
		Dump:        &DumpInfo{Path: "x.dump", Format: "custom"},
		TOC:         toc,
		DumpObjects: stmts,
		Exp:         &Expectations{Source: "dump", Tables: []string{"public.t"}},
	}
	ch, reasons := c.checkConstraintsInner(context.Background())
	if ch.Status == StatusFail {
		t.Fatalf("verify.constraints = fail on a healthy archive: %s (reasons: %+v)", ch.Detail, reasons)
	}
}
