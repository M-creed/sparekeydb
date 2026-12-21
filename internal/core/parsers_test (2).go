package core

import (
	"regexp"
	"strings"
	"testing"
)

func TestParseTOCListing(t *testing.T) {
	listing := `;
; Archive created at 2026-12-20 22:08:45 EET
;     dbname: shop
;     TOC Entries: 39
;     Compression: -1
;     Dump Version: 1.14-0
;     Format: CUSTOM
;     Integer: 4 bytes
;     Offset: 8 bytes
;     Dumped from database version: 14.25 (Ubuntu 14.25-0ubuntu0.22.04.2)
;     Dumped by pg_dump version: 14.25 (Ubuntu 14.25-0ubuntu0.22.04.2)
;
6; 2615 16422 SCHEMA - reporting postgres
2; 3079 16385 EXTENSION - pgcrypto 
217; 1259 16462 TABLE public audit postgres
216; 1259 16461 SEQUENCE public audit_id_seq postgres
3390; 0 17211 TABLE DATA public audit postgres
3235; 2606 17192 CONSTRAINT public orders orders_pkey postgres
3244; 2606 17205 FK CONSTRAINT public order_items order_items_order_id_fkey postgres
3233; 1259 17225 INDEX public orders_note_idx postgres
3242; 2606 17223 CONSTRAINT reporting daily_totals daily_totals_pkey postgres
`
	h := ParseTOCListing(listing)

	if h.Entries != 39 {
		t.Errorf("entries = %d, want 39", h.Entries)
	}
	if h.Format != "custom" {
		t.Errorf("format = %q", h.Format)
	}
	if h.Compression != "gzip" {
		t.Errorf("compression = %q", h.Compression)
	}
	if !strings.HasPrefix(h.DumpedFrom, "14.25") {
		t.Errorf("dumped from = %q", h.DumpedFrom)
	}
	if h.Tables != 1 {
		t.Errorf("tables = %d, want 1", h.Tables)
	}
	if h.Sequences != 1 {
		t.Errorf("sequences = %d, want 1", h.Sequences)
	}
	// Only the last column of an entry that prints an owner is a role. The
	// EXTENSION entry ends with its tag ("pgcrypto") and prints no owner, so
	// reading it as one would invent a role the target is then said to be
	// missing.
	if len(h.Owners) != 1 || h.Owners[0] != "postgres" {
		t.Errorf("owners = %v, want [postgres]", h.Owners)
	}
	if len(h.Extensions) != 1 || h.Extensions[0] != "pgcrypto" {
		t.Errorf("extensions = %v", h.Extensions)
	}
	if len(h.Schemas) != 1 || h.Schemas[0] != "reporting" {
		t.Errorf("schemas = %v", h.Schemas)
	}
	if len(h.IndexNames) != 1 || h.IndexNames[0] != "orders_note_idx" {
		t.Errorf("index names = %v", h.IndexNames)
	}
	want := []string{"orders_pkey", "order_items_order_id_fkey", "daily_totals_pkey"}
	if len(h.ConstraintNames) != len(want) {
		t.Fatalf("constraint names = %v, want %v", h.ConstraintNames, want)
	}
	for i, w := range want {
		if h.ConstraintNames[i] != w {
			t.Errorf("constraint[%d] = %q, want %q", i, h.ConstraintNames[i], w)
		}
	}
}

const sampleSQL = `--
-- PostgreSQL database dump
--
CREATE EXTENSION IF NOT EXISTS pgcrypto WITH SCHEMA public;
CREATE SCHEMA reporting;
CREATE TABLE public.users (
    id integer NOT NULL,
    email text
);
CREATE SEQUENCE public.users_id_seq START WITH 1 INCREMENT BY 1;
CREATE TABLE reporting.daily_totals (
    day date NOT NULL
);
COPY public.users (id, email) FROM stdin;
1	a@example.com
2	b@example.com
3	c@example.com
\.
COPY reporting.daily_totals (day) FROM stdin;
2026-12-01
\.
SELECT pg_catalog.setval('public.users_id_seq', 3, true);
`

func TestParseSQLStream(t *testing.T) {
	st, err := ParseSQLStream(strings.NewReader(sampleSQL), StreamOpts{
		Checksums: true, PerTableCapBytes: 1 << 20, GlobalCapBytes: 1 << 20,
	})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(st.Tables) != 2 {
		t.Errorf("tables = %v", st.Tables)
	}
	if st.RowsByTable["public.users"] != 3 {
		t.Errorf("users rows = %d", st.RowsByTable["public.users"])
	}
	if st.RowsByTable["reporting.daily_totals"] != 1 {
		t.Errorf("daily rows = %d", st.RowsByTable["reporting.daily_totals"])
	}
	if st.RowsTotal != 4 {
		t.Errorf("rows total = %d", st.RowsTotal)
	}
	if st.Setvals["public.users_id_seq"] != 3 {
		t.Errorf("setval = %v", st.Setvals)
	}
	if len(st.Extensions) != 1 || st.Extensions[0] != "pgcrypto" {
		t.Errorf("extensions = %v", st.Extensions)
	}
	if st.Truncated {
		t.Error("stream marked truncated")
	}
	if st.Checksum["public.users"] == "" {
		t.Error("no checksum for public.users")
	}
}

// A file that stops in the middle of a COPY block is a truncated backup.
func TestParseSQLStreamTruncated(t *testing.T) {
	cut := "CREATE TABLE public.users (id integer);\nCOPY public.users (id) FROM stdin;\n1\n2\n"
	st, err := ParseSQLStream(strings.NewReader(cut), StreamOpts{})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if !st.Truncated {
		t.Error("a COPY block with no terminator should mark the dump truncated")
	}
	if st.RowsByTable["public.users"] != 2 {
		t.Errorf("rows read before the cut = %d, want 2", st.RowsByTable["public.users"])
	}
}

func TestChecksumIgnoresRowOrder(t *testing.T) {
	a := "COPY public.t (id) FROM stdin;\n1\n2\n3\n\\.\n"
	b := "COPY public.t (id) FROM stdin;\n3\n1\n2\n\\.\n"
	opts := StreamOpts{Checksums: true, PerTableCapBytes: 1 << 20, GlobalCapBytes: 1 << 20}
	sa, _ := ParseSQLStream(strings.NewReader(a), opts)
	sb, _ := ParseSQLStream(strings.NewReader(b), opts)
	if sa.Checksum["public.t"] != sb.Checksum["public.t"] {
		t.Error("checksum should not depend on row order")
	}
	c := "COPY public.t (id) FROM stdin;\n1\n2\n4\n\\.\n"
	sc, _ := ParseSQLStream(strings.NewReader(c), opts)
	if sa.Checksum["public.t"] == sc.Checksum["public.t"] {
		t.Error("different data must produce a different checksum")
	}
}

func TestParseRestoreStderr(t *testing.T) {
	stderr := `pg_restore: from TOC entry 3244; 2606 17205 FK CONSTRAINT public order_items order_items_order_id_fkey postgres
pg_restore: error: could not execute query: ERROR:  insert or update on table "order_items" violates foreign key constraint "order_items_order_id_fkey"
pg_restore: warning: errors ignored on restore: 1
`
	errs, warnings := ParseRestoreStderr([]byte(stderr), nil)
	if len(errs) != 1 {
		t.Fatalf("errors = %d, want 1: %+v", len(errs), errs)
	}
	if errs[0].Object != "FK CONSTRAINT public order_items order_items_order_id_fkey" {
		t.Errorf("object = %q", errs[0].Object)
	}
	if !strings.Contains(errs[0].Message, "violates foreign key") {
		t.Errorf("message = %q", errs[0].Message)
	}
	if warnings != 1 {
		t.Errorf("warnings = %d, want 1", warnings)
	}

	ignores := []*regexp.Regexp{regexp.MustCompile("violates foreign key")}
	errs, _ = ParseRestoreStderr([]byte(stderr), ignores)
	if len(errs) != 1 || !errs[0].Ignored {
		t.Errorf("ignore rule did not match: %+v", errs)
	}
	if errs[0].IgnoredBy != "violates foreign key" {
		t.Errorf("ignored_by = %q", errs[0].IgnoredBy)
	}
}

func TestVersionHelpers(t *testing.T) {
	cases := map[string]int{
		"16.4":                                  16,
		"14.25 (Ubuntu 14.25-0ubuntu0.22.04.2)": 14,
		"17":                                    17,
		"":                                      0,
	}
	for in, want := range cases {
		if got := majorOf(in); got != want {
			t.Errorf("majorOf(%q) = %d, want %d", in, got, want)
		}
	}
	if shortVersion("14.25 (Ubuntu 14.25)") != "14.25" {
		t.Errorf("shortVersion = %q", shortVersion("14.25 (Ubuntu 14.25)"))
	}
	if versionNum("16.4") != 160004 {
		t.Errorf("versionNum = %d", versionNum("16.4"))
	}
}

func TestDetectFormatNeedsRealFile(t *testing.T) {
	path := getenv("RP_TEST_DUMP")
	if path == "" {
		t.Skip("set RP_TEST_DUMP to a dump file")
	}
	di, err := InspectDump(path)
	if err != nil {
		t.Fatalf("inspect: %v", err)
	}
	if di.Format != "custom" {
		t.Errorf("format = %q", di.Format)
	}
	if di.SHA256 == "" || di.Size == 0 {
		t.Error("hash and size should be filled")
	}
}

func TestFinalizeVerdicts(t *testing.T) {
	cases := []struct {
		name         string
		reasons      []Reason
		completeness string
		want         string
		wantExit     int
	}{
		{"clean and complete", nil, CompletenessVerified, ResultPass, 0},
		{"clean but unproven", nil, CompletenessUnverified, ResultPassUnverified, 3},
		{"a failure beats everything", []Reason{{Severity: SevFail}}, CompletenessUnverified, ResultFail, 1},
		{"cannot run", []Reason{{Severity: SevError}}, CompletenessVerified, ResultError, 2},
	}
	for _, c := range cases {
		r := &Report{}
		r.Run.FailureReasons = c.reasons
		r.Run.Completeness = c.completeness
		r.Finalize()
		if r.Run.Result != c.want || r.Run.ExitCode != c.wantExit {
			t.Errorf("%s: got %s/%d, want %s/%d", c.name, r.Run.Result, r.Run.ExitCode, c.want, c.wantExit)
		}
	}
}

func TestLoadManifestOldShape(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/old.json"
	old := `{"schema_version":"1.0","tables":["public.t"],"rows_by_table":{"public.t":3},
	         "rows_total":3,"extensions":["pgcrypto"],"setvals":{"public.t_id_seq":3}}`
	if err := writeFile(path, old); err != nil {
		t.Fatal(err)
	}
	m, err := LoadManifest(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if m.Sequences["public.t_id_seq"] != 3 {
		t.Errorf("setvals were not carried over: %v", m.Sequences)
	}
	if m.RowsByTable["public.t"] != 3 {
		t.Errorf("rows = %v", m.RowsByTable)
	}
}

func TestParseLooseTime(t *testing.T) {
	if _, ok := parseLooseTime("2026-12-20T20:15:02Z"); !ok {
		t.Error("RFC3339 should parse")
	}
	if _, ok := parseLooseTime("2026-12-20 22:08:45 EET"); !ok {
		t.Error("pg_restore archive dates should parse")
	}
	if _, ok := parseLooseTime(""); ok {
		t.Error("an empty string is not a time")
	}
}

func TestNormalizeCopyTimezone(t *testing.T) {
	lines := []string{
		"1\talice\t2026-12-20 21:50:38.294162+02",
		"2\tbob\t2026-12-20 19:50:38+00",
		"3\tcarol\t2026-12-20 14:50:38.5-05:00",
		"4\tdan\tnot a timestamp",
	}
	got := normalizeCopyTimezone(lines)
	want := []string{
		"1\talice\t2026-12-20 19:50:38.294162+00",
		"2\tbob\t2026-12-20 19:50:38+00",
		"3\tcarol\t2026-12-20 19:50:38.5+00",
		"4\tdan\tnot a timestamp",
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("line %d: got %q, want %q", i, got[i], want[i])
		}
	}
	// The same rows rendered in two zones must hash the same once normalized:
	// this is the whole point of the normalisation.
	cairo := []string{"7\t2026-12-20 21:50:38+02"}
	tokyo := []string{"7\t2026-12-21 04:50:38+09"}
	if hashSorted(normalizeCopyTimezone(cairo)) != hashSorted(normalizeCopyTimezone(tokyo)) {
		t.Fatal("the same instant in two zones hashed differently")
	}
}
