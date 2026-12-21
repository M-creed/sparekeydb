package core

import (
	"strings"
	"testing"
)

// The row-count check must not depend on query_to_xml: libxml is optional in
// PostgreSQL, and on a server without it the count query used to fail and the
// check was skipped, which still read as PASS.
func TestCountsQueryNeedsNoXML(t *testing.T) {
	tables := []countedTable{
		{ident: "public.users", name: "public.users"},
		{ident: `"odd schema"."odd table"`, name: "odd schema.odd table"},
	}
	q := countsQuery(tables)
	if strings.Contains(strings.ToLower(q), "xml") {
		t.Fatalf("counts query still needs libxml: %s", q)
	}
	if !strings.Contains(q, "SELECT 0::text||E'\\t'||count(*)::text FROM public.users") {
		t.Errorf("first table missing from the query: %s", q)
	}
	if !strings.Contains(q, `SELECT 1::text||E'\t'||count(*)::text FROM "odd schema"."odd table"`) {
		t.Errorf("quoted identifier was not pasted through: %s", q)
	}
	if strings.Count(q, "UNION ALL") != 1 {
		t.Errorf("expected one UNION ALL for two tables: %s", q)
	}
}

// A check that could not run must never leave the verdict at PASS. Checks that
// skip by configuration (no extensions, no sequences, checksums off) must not
// move it either.
func TestFinalizeSkippedChecks(t *testing.T) {
	withSkip := func(id string) *Report {
		r := &Report{}
		r.Run.Completeness = CompletenessVerified
		r.Verification.Checks = []Check{
			{ID: "verify.connect", Status: StatusPass},
			{ID: "verify.tables", Status: StatusPass},
			{ID: "verify.rowcounts", Status: StatusPass},
			{ID: "verify.sequences", Status: StatusSkip, Detail: "the source sets no sequence positions"},
			{ID: "verify.extensions", Status: StatusSkip, Detail: "the source installs no extensions"},
			{ID: "verify.checksums", Status: StatusSkip, Detail: "checksums are off"},
			{ID: "verify.constraints", Status: StatusPass},
			{ID: "verify.completeness", Status: StatusPass},
		}
		for i := range r.Verification.Checks {
			if r.Verification.Checks[i].ID == id {
				r.Verification.Checks[i].Status = StatusSkip
				r.Verification.Checks[i].Detail = "could not count rows in the restored database"
			}
		}
		return r
	}

	// A row count that could not run is not a pass, and not a failure either.
	r := withSkip("verify.rowcounts")
	if got := r.skippedCoreChecks(); len(got) != 1 || !strings.HasPrefix(got[0], "verify.rowcounts") {
		t.Fatalf("skippedCoreChecks = %v", got)
	}
	r.Finalize()
	if r.Run.Result != ResultPassUnverified || r.Run.ExitCode != 3 {
		t.Errorf("a skipped core check gave %s/%d, want pass_unverified/3", r.Run.Result, r.Run.ExitCode)
	}

	// Skips by configuration leave the verdict alone.
	r = withSkip("verify.sequences")
	if got := r.skippedCoreChecks(); len(got) != 0 {
		t.Errorf("a configured skip was treated as a core skip: %v", got)
	}
	r.Finalize()
	if r.Run.Result != ResultPass || r.Run.ExitCode != 0 {
		t.Errorf("a configured skip changed the verdict: %s/%d", r.Run.Result, r.Run.ExitCode)
	}

	// A real failure still wins.
	r = withSkip("verify.rowcounts")
	r.Run.FailureReasons = []Reason{{Code: "verify.rowcount_mismatch", Severity: SevFail}}
	r.Finalize()
	if r.Run.Result != ResultFail || r.Run.ExitCode != 1 {
		t.Errorf("a failure lost to a skip: %s/%d", r.Run.Result, r.Run.ExitCode)
	}
}

// Anything that is not a manifest must be rejected. An empty JSON object used
// to load as "a source with no tables" and every check passed.
func TestLoadManifestRejectsNonManifests(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]string{
		"empty-object": `{}`,
		"schema-only":  `{"schema_version":"1.1"}`,
		"no-version":   `{"source":{"database":"shop"},"tables":["public.t"]}`,
		"not-json":     `this is not json`,
		"empty-file":   ``,
	}
	for name, body := range cases {
		path := dir + "/" + name + ".json"
		if err := writeFile(path, body); err != nil {
			t.Fatal(err)
		}
		if m, err := LoadManifest(path); err == nil {
			t.Errorf("%s loaded as a manifest: %+v", name, m)
		}
	}

	good := `{"schema_version":"1.1","captured_at":"2026-12-20T20:15:02Z",
	          "source":{"dsn_redacted":"postgres://u:****@h:5432/shop","database":"shop","server_version":"16.4"},
	          "tables":["public.t"],"rows_by_table":{"public.t":3},"rows_total":3,"sequences":{}}`
	path := dir + "/good.json"
	if err := writeFile(path, good); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadManifest(path); err != nil {
		t.Errorf("a real manifest was rejected: %v", err)
	}
}
