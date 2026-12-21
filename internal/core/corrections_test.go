package core

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

// fakeEngine answers the checks without a database, so each correction can be
// exercised on its own. queryErr lets a test make one statement fail the way a
// dropped connection would.
type fakeEngine struct {
	server    string
	queryErr  map[string]error // keyed by a substring of the statement
	rows      string           // what COPY returns
	closeErr  error            // what Close reports after COPY
	copyOutNo int
}

func (f *fakeEngine) Kind() string                    { return "fake" }
func (f *fakeEngine) Start(ctx context.Context) error { return nil }
func (f *fakeEngine) Stop(ctx context.Context) error  { return nil }
func (f *fakeEngine) Info() *TargetInfo               { return &TargetInfo{} }
func (f *fakeEngine) Restore(ctx context.Context, dumpRef, format string, args []string) (RestoreOutcome, error) {
	return RestoreOutcome{}, nil
}
func (f *fakeEngine) SQLStream(ctx context.Context, dumpRef, format string) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader("")), nil
}
func (f *fakeEngine) ListTOC(ctx context.Context, dumpRef, format string) (string, error) {
	return "", nil
}
func (f *fakeEngine) ServerVersion(ctx context.Context) (string, error) { return f.server, nil }

func (f *fakeEngine) Query(ctx context.Context, sql string) (string, error) {
	for needle, err := range f.queryErr {
		if strings.Contains(sql, needle) {
			return "", err
		}
	}
	switch {
	case strings.Contains(sql, "SELECT 1"):
		return "1", nil
	case strings.Contains(sql, "count(*)::text FROM"):
		return "0\t2", nil // two rows in the restored table
	case strings.Contains(sql, "format('%I.%I'"):
		return "public.t\tpublic.t", nil
	case strings.Contains(sql, "pg_constraint"):
		return "0|0", nil
	case strings.Contains(sql, "pg_extension"):
		return "plpgsql", nil
	case strings.Contains(sql, "pg_class"):
		return "public.t", nil
	}
	return "", nil
}

func (f *fakeEngine) CopyOut(ctx context.Context, table string) (io.ReadCloser, error) {
	f.copyOutNo++
	return &closeErrReader{Reader: strings.NewReader(f.rows), err: f.closeErr}, nil
}

type closeErrReader struct {
	io.Reader
	err error
}

func (c *closeErrReader) Close() error { return c.err }

// manifestFor builds a manifest that expects three rows in public.t, against a
// restored database that reports two.
func manifestFor() *Manifest {
	return &Manifest{
		SchemaVersion: SchemaVersion,
		CapturedAt:    "2026-12-21T01:48:24Z",
		Source:        SourceInfo{Database: "shop"},
		Tables:        []string{"public.t"},
		RowsByTable:   map[string]int64{"public.t": 3},
		RowsTotal:     3,
		Extensions:    []string{"plpgsql"},
		Sequences:     map[string]int64{},
	}
}

func checkerFor(eng Engine) *Checker {
	m := manifestFor()
	return &Checker{
		Eng:  eng,
		Dump: &DumpInfo{Path: "shop.dump", Format: "custom", DumpedFrom: "16.4"},
		Exp: &Expectations{
			Source:      "manifest",
			Tables:      m.Tables,
			RowsByTable: m.RowsByTable,
			RowsTotal:   m.RowsTotal,
			Extensions:  m.Extensions,
			Setvals:     m.Sequences,
		},
		Manifest: m,
	}
}

func findCheck(checks []Check, id string) *Check {
	for i := range checks {
		if checks[i].ID == id {
			return &checks[i]
		}
	}
	return nil
}

// C1: the completeness claim cannot be greener than the comparisons it
// summarizes. A row count that does not match is a dump that did not hold
// everything the source had, whatever the manifest says.
func TestCompletenessCannotOutrankComparisons(t *testing.T) {
	eng := &fakeEngine{server: "16.4"}
	checks, _ := checkerFor(eng).RunAll(context.Background())

	rows := findCheck(checks, "verify.rowcounts")
	if rows == nil || rows.Status != StatusFail {
		t.Fatalf("row counts = %v, want fail (the fake restored 2 rows, the manifest expects 3)", rows)
	}
	comp := findCheck(checks, "verify.completeness")
	if comp == nil {
		t.Fatal("verify.completeness missing")
	}
	if comp.Status != StatusFail {
		t.Fatalf("verify.completeness = %s, want fail: row counts failed, so the dump did not hold everything the source had (%s)", comp.Status, comp.Detail)
	}
	if !strings.Contains(comp.Detail, "verify.rowcounts") {
		t.Errorf("completeness detail does not name the failing check: %q", comp.Detail)
	}
}

// C1 also covers the report's own claim: a manifest that was contradicted by a
// failed comparison must not be recorded as verified.
func TestCompletenessProvenOnlyWhenClean(t *testing.T) {
	if completenessProven([]Check{{ID: "verify.completeness", Status: StatusFail}}) {
		t.Error("a failed completeness check counts as proven")
	}
	if completenessProven([]Check{{ID: "verify.completeness", Status: StatusSkip}}) {
		t.Error("a skipped completeness check counts as proven")
	}
	if !completenessProven([]Check{{ID: "verify.completeness", Status: StatusWarn}}) {
		t.Error("a warn about the manifest's timing is still a verified comparison")
	}
}

// C2: a checksum mismatch across major versions is allowed to be formatting, so
// it stays a warning, but it may not leave the run reading PASS.
func TestCrossVersionChecksumIsNotAPass(t *testing.T) {
	eng := &fakeEngine{server: "16.4", rows: "1\tdifferent\n"}
	c := checkerFor(eng)
	c.CrossVersion = true
	c.ChecksumTables = []string{"public.t"}
	c.ChecksumWant = map[string]string{"public.t": "0000000000000000000000000000000000000000000000000000000000000000"}
	c.ChecksumRows = map[string]int64{"public.t": 1}

	ch, reasons := c.checkChecksums(context.Background())
	if ch.Status != StatusWarn {
		t.Fatalf("status = %s, want warn (a byte difference across majors may be formatting)", ch.Status)
	}
	found := false
	for _, r := range reasons {
		if r.Code == "verify.checksum_unverified" {
			found = true
			if r.Severity != SevWarn {
				t.Errorf("severity = %s, want warn", r.Severity)
			}
		}
	}
	if !found {
		t.Fatalf("no verify.checksum_unverified reason, so nothing tells the verdict this data was never proven: %v", reasons)
	}

	// And the verdict itself: warn-only must not be a pass.
	rep := &Report{}
	rep.Run.Completeness = CompletenessVerified
	rep.Verification.Checks = []Check{
		{ID: "verify.connect", Status: StatusPass},
		{ID: "verify.checksums", Status: StatusWarn},
		{ID: "verify.completeness", Status: StatusWarn},
	}
	rep.Run.FailureReasons = []Reason{{Code: "verify.checksum_unverified", Severity: SevWarn}}
	rep.Finalize()
	if rep.Run.Result != ResultPassUnverified || rep.Run.ExitCode != 3 {
		t.Fatalf("verdict = %s exit %d, want pass_unverified exit 3", rep.Run.Result, rep.Run.ExitCode)
	}
}

// H1: a check that skipped because it could not run must not leave the verdict
// at pass. Configuration skips still may.
func TestOperationalSkipDoesNotPass(t *testing.T) {
	eng := &fakeEngine{server: "16.4", queryErr: map[string]error{"pg_sequence": errors.New("connection reset")}}
	checks, _ := checkerFor(eng).RunAll(context.Background())

	seq := findCheck(checks, "verify.sequences")
	if seq == nil || seq.Status != StatusSkip {
		t.Fatalf("sequences = %v, want skip", seq)
	}

	rep := &Report{}
	rep.Run.Completeness = CompletenessVerified
	rep.Verification.Checks = checks
	rep.Finalize()
	if rep.Run.Result == ResultPass || rep.Run.ExitCode == 0 {
		t.Fatalf("verdict = %s exit %d with a check that could not run, want pass_unverified", rep.Run.Result, rep.Run.ExitCode)
	}
	if got := rep.skippedCoreChecks(); len(got) == 0 {
		t.Fatal("the skipped check is not reported as one that could not run")
	}
}

// A skip by configuration is not a failed check and must not move the verdict.
func TestConfigurationSkipStillPasses(t *testing.T) {
	rep := &Report{}
	rep.Run.Completeness = CompletenessVerified
	rep.Verification.Checks = []Check{
		{ID: "verify.connect", Status: StatusPass},
		{ID: "verify.sequences", Status: StatusSkip, Detail: "the source sets no sequence positions"},
		{ID: "verify.extensions", Status: StatusSkip, Detail: "the source installs no extensions"},
		{ID: "verify.completeness", Status: StatusPass},
	}
	rep.Finalize()
	if rep.Run.Result != ResultPass {
		t.Fatalf("verdict = %s, want pass: configuration skips say nothing about the restore", rep.Run.Result)
	}
}

// H3: a COPY that failed must not be recorded as a digest of the table.
func TestFailedCopyProducesNoDigest(t *testing.T) {
	eng := &fakeEngine{server: "16.4", rows: "1\ta\n", closeErr: errors.New("psql: connection lost during COPY")}
	c := &Checker{Eng: eng}
	sum, err := c.hashRestoredTable(context.Background(), "public.t")
	if err == nil {
		t.Fatalf("a COPY that failed on Close returned digest %q and no error", sum)
	}
	if !strings.Contains(err.Error(), "connection lost") {
		t.Errorf("error does not carry the reason: %v", err)
	}
}

// H4: the password must not survive in either connection-string form.
func TestRedactDSN(t *testing.T) {
	cases := []struct{ in, want, mustNotContain string }{
		{"postgres://app:s3cret@db:5432/shop", "postgres://app:****@db:5432/shop", "s3cret"},
		{"host=db user=app password=s3cret dbname=shop", "host=db user=app password=**** dbname=shop", "s3cret"},
		{"host=db user=app password='s3 cret' dbname=shop", "host=db user=app password=**** dbname=shop", "s3 cret"},
		// A password that makes url.Parse fail, and one that makes it misread
		// where the password ends: both used to be returned untouched.
		{"postgres://app:p%zzw@db:5432/shop", "postgres://app:****@db:5432/shop", "p%zzw"},
		{"postgres://app:s3c/cret@db:5432/shop", "postgres://app:****@db:5432/shop", "s3c/cret"},
		{"postgres://app:s3c@ret@db:5432/shop", "postgres://app:****@db:5432/shop", "s3c@ret"},
		// The three shapes the 0.1.3 review found leaking: a key that merely
		// starts with the word, a password mentioned inside another value, and
		// a password carried in a URI query parameter.
		{"host=db user=password_ro password=s3cret", "host=db user=password_ro password=****", "s3cret"},
		{"host=db options='-c password=inner' password=s3cret", "host=db options='-c password=inner' password=****", "s3cret"},
		{"postgres://app@db:5432/shop?password=s3cret&sslmode=require", "postgres://app@db:5432/shop?password=****&sslmode=require", "s3cret"},
		// libpq takes space on either side of the '=', and the password is still
		// the password there.
		{"host=db password = s3cret user=app", "host=db password = **** user=app", "s3cret"},
		{"host=db password =s3cret user=app", "host=db password =**** user=app", "s3cret"},
		{"host=db password= s3cret user=app", "host=db password= **** user=app", "s3cret"},
		{"host=db password = 's3 cret' user=app", "host=db password = **** user=app", "s3 cret"},
	}
	for _, tc := range cases {
		got := redactDSN(tc.in)
		if strings.Contains(got, tc.mustNotContain) {
			t.Errorf("redactDSN(%q) = %q, still contains %q", tc.in, got, tc.mustNotContain)
		}
		if tc.want != "" && got != tc.want {
			t.Errorf("redactDSN(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// The end of this file is deliberately a comment: the GitHub editor
// re-indents the last line of a pasted file, and a comment survives that.
