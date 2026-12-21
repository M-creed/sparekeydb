package core

import (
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
