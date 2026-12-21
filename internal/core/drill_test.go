package core

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// drillEngine is a target that answers the drill without docker or a server, so
// a test can drive RunDrill from the dump through to the verdict.
type drillEngine struct {
	dbname           string
	tocErr           error
	tables           string
	constraintCounts string
	stream           string
	seqOwners        string
	sequences        string
	maxValue         string
	server           string
	restored         string // what COPY returns for a table
	version          string // what the TOC listing says the dump came from
	failQuery        string // a statement substring that fails, as a dropped connection would
	rowCount         string // what the count query returns
	restoreErr       error
	restoreStderr    string // what the restore command wrote to stderr
}

func (e *drillEngine) Kind() string                    { return "docker" }
func (e *drillEngine) Start(ctx context.Context) error { return nil }
func (e *drillEngine) Stop(ctx context.Context) error  { return nil }
func (e *drillEngine) Info() *TargetInfo {
	return &TargetInfo{Engine: "docker", Image: "postgres:16", Database: "sparekeydb", ContainerName: "sparekeydb-test"}
}
func (e *drillEngine) ServerVersion(ctx context.Context) (string, error) { return e.server, nil }
func (e *drillEngine) Restore(ctx context.Context, dumpRef, format string, args []string) (RestoreOutcome, error) {
	if e.restoreErr != nil {
		return RestoreOutcome{ExitCode: 1, Command: append([]string{"pg_restore"}, args...)}, e.restoreErr
	}
	return RestoreOutcome{ExitCode: 0, Stderr: []byte(e.restoreStderr), Command: append([]string{"pg_restore"}, args...)}, nil
}
func (e *drillEngine) ListTOC(ctx context.Context, _ string, format string) (string, error) {
	if e.tocErr != nil {
		return "", e.tocErr
	}
	name := ""
	if e.dbname != "" {
		name = ";     dbname: " + e.dbname + "\n"
	}
	return name + "; Archive created at 2026-12-21 03:48:25 EET\n" +
		";     Dumped from database version: " + e.version + "\n" +
		";     Dumped by pg_dump version: " + e.version + "\n", nil
}

// SQLStream is the dump's own SQL, which is what the drill counts rows from.
func (e *drillEngine) SQLStream(ctx context.Context, dumpRef, format string) (io.ReadCloser, error) {
	if e.stream != "" {
		return io.NopCloser(strings.NewReader(e.stream)), nil
	}
	return io.NopCloser(strings.NewReader(`--
-- PostgreSQL database dump
--
CREATE TABLE public.t (
    id integer
);
COPY public.t (id) FROM stdin;
1
\.
`)), nil
}

func (e *drillEngine) Query(ctx context.Context, sql string) (string, error) {
	switch {
	case e.failQuery != "" && strings.Contains(sql, e.failQuery):
		return "", errors.New("connection reset by peer")
	case strings.Contains(sql, "SELECT 1"):
		return "1", nil
	case strings.Contains(sql, "count(*)::text FROM"):
		if e.rowCount != "" {
			return e.rowCount, nil
		}
		return "0\t1", nil
	case strings.Contains(sql, "pg_sequences"):
		if e.sequences != "" {
			return e.sequences, nil
		}
		return "public.s\t7", nil
	case strings.Contains(sql, "a.attname"):
		if e.seqOwners != "" {
			return e.seqOwners, nil
		}
		return "public.s\tpublic.t\tid", nil
	case strings.Contains(sql, "max("):
		return e.maxValue, nil
	case strings.Contains(sql, "format('%I.%I'"):
		return "public.t\tpublic.t", nil
	case strings.Contains(sql, "pg_constraint"):
		if e.constraintCounts != "" {
			return e.constraintCounts, nil
		}
		return "0|0", nil
	case strings.Contains(sql, "pg_extension"):
		return "", nil
	case strings.Contains(sql, "pg_class"):
		if e.tables != "" {
			return e.tables, nil
		}
		return "public.t", nil
	}
	return "", nil
}

func (e *drillEngine) CopyOut(ctx context.Context, table string) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader(e.restored)), nil
}

// useEngine makes startTarget hand the drill this engine instead of starting a
// container, and puts the real one back when the test ends.
func useEngine(t *testing.T, eng Engine) {
	t.Helper()
	saved := startTarget
	startTarget = func(ctx context.Context, d *drill) error {
		d.eng = eng
		d.rep.Target = *eng.Info()
		d.rep.Target.ServerVersion = ""
		return nil
	}
	t.Cleanup(func() { startTarget = saved })
}

// writeManifest writes a manifest that matches the fake dump above: one table,
// one row, one digest.
func writeManifest(t *testing.T, digest string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "shop.manifest.json")
	body := `{
  "schema_version": "` + ManifestSchemaVersion + `",
  "tool": "sparekeydb test",
  "captured_at": "2026-12-21T01:48:24Z",
  "source": {"database": "shop", "server_version": "16.4"},
  "tables": ["public.t"],
  "rows_by_table": {"public.t": 1},
  "rows_total": 1,
  "schemas": ["public"],
  "extensions": [],
  "sequences": {},
  "digests": {"public.t": "` + digest + `"},
  "digest_algorithm": "sha256"
}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// C2, through the drill itself: a cross-version run whose table data does not
// match has to end as pass_unverified, not pass. The checks produce the reason
// and Finalize reads it, but only if the drill keeps warning reasons on the
// report at all, which is where this used to break.
func TestCrossVersionChecksumStepsDownThroughTheDrill(t *testing.T) {
	eng := &drillEngine{server: "18.0", version: "16.4", restored: "1\tdifferent\n"}
	useEngine(t, eng)

	rep, err := RunDrill(context.Background(), Options{
		DumpPath:     "../../test/fixtures/good.dump",
		ManifestPath: writeManifest(t, strings.Repeat("0", 64)),
		TargetKind:   "docker",
	})
	if err != nil {
		t.Fatalf("drill: %v", err)
	}
	if !rep.HasReason("verify.checksum_unverified") {
		t.Fatalf("the reason never reached the report; reasons: %v", rep.Run.FailureReasons)
	}
	if rep.Run.Result != ResultPassUnverified || rep.Run.ExitCode != 3 {
		t.Fatalf("verdict = %s exit %d, want pass_unverified exit 3", rep.Run.Result, rep.Run.ExitCode)
	}
}

// A run where the data does match stays a clean pass, warnings included: the
// cross-version version warning must not step the verdict down on its own.
func TestCleanCrossVersionRunStillPasses(t *testing.T) {
	eng := &drillEngine{server: "18.0", version: "16.4", restored: "1\n"}
	useEngine(t, eng)

	// The digest of the single row "1" as hashCopyReader computes it.
	rc := io.NopCloser(strings.NewReader("1\n"))
	digest, _, err := hashCopyReader(rc)
	if err != nil {
		t.Fatal(err)
	}
	_ = rc.Close()

	rep, err := RunDrill(context.Background(), Options{
		DumpPath:     "../../test/fixtures/good.dump",
		ManifestPath: writeManifest(t, digest),
		TargetKind:   "docker",
	})
	if err != nil {
		t.Fatalf("drill: %v", err)
	}
	if rep.HasReason("verify.checksum_unverified") {
		t.Fatalf("a matching table produced verify.checksum_unverified")
	}
	if rep.Run.Result != ResultPass {
		t.Fatalf("verdict = %s exit %d, want pass", rep.Run.Result, rep.Run.ExitCode)
	}
	// The version warning is on the report, and it is only a warning.
	if !rep.HasReason("version.major_mismatch") {
		t.Errorf("the cross-version warning is missing from the report")
	}
}

// A drill that finishes in under a millisecond used to report every phase as
// 1 ms, so the rows added up to more than the run took. The phases are
// truncated now, and this is the run that catches it: the fake target does no
// work, so every phase lands inside the same millisecond.
func TestFastDrillKeepsThePhasesInsideTheTotal(t *testing.T) {
	eng := &drillEngine{server: "16.4", version: "16.4", restored: "1\n"}
	useEngine(t, eng)

	rc := io.NopCloser(strings.NewReader("1\n"))
	digest, _, err := hashCopyReader(rc)
	if err != nil {
		t.Fatal(err)
	}
	_ = rc.Close()

	rep, err := RunDrill(context.Background(), Options{
		DumpPath:     "../../test/fixtures/good.dump",
		ManifestPath: writeManifest(t, digest),
		TargetKind:   "docker",
	})
	if err != nil {
		t.Fatalf("drill: %v", err)
	}
	tm := rep.Timing
	phases := tm.PreflightMS + tm.StartupMS + tm.RestoreMS + tm.VerifyMS + tm.CleanupMS
	if phases > tm.TotalMS {
		t.Fatalf("the phases add up to %d ms but the run took %d ms: %+v", phases, tm.TotalMS, tm)
	}
	if phases+tm.OverheadMS != tm.TotalMS {
		t.Fatalf("phases %d + overhead %d = %d, but the run took %d ms", phases, tm.OverheadMS, phases+tm.OverheadMS, tm.TotalMS)
	}
	if tm.TotalMS < 1 {
		t.Fatalf("a finished run reports a total of %d ms", tm.TotalMS)
	}
}

// The phase rows must never add up to more than the run took. A run that
// finishes inside one millisecond is where this used to break: each phase
// rounded up to 1 ms while the total also rounded up to 1 ms.
func TestFillTimingKeepsThePhasesInsideTheTotal(t *testing.T) {
	tm := &Timing{PreflightMS: 1, StartupMS: 1, RestoreMS: 1, VerifyMS: 1, CleanupMS: 1}
	fillTiming(tm, 1)
	if got := tm.PreflightMS + tm.StartupMS + tm.RestoreMS + tm.VerifyMS + tm.CleanupMS; got > 1 {
		t.Fatalf("the phases add up to %d ms for a run that took 1 ms: %+v", got, tm)
	}
	if tm.PreflightMS+tm.StartupMS+tm.RestoreMS+tm.VerifyMS+tm.CleanupMS+tm.OverheadMS != 1 {
		t.Fatalf("the rows do not add up to the total: %+v", tm)
	}

	// The ordinary case: overhead takes exactly the leftover.
	tm = &Timing{PreflightMS: 100, StartupMS: 20, RestoreMS: 900, VerifyMS: 80, CleanupMS: 15}
	fillTiming(tm, 1200)
	if tm.OverheadMS != 85 {
		t.Fatalf("overhead = %d, want 85", tm.OverheadMS)
	}
}

// A manifest that could not hash a table is not a clean comparison: the run has
// to say so, name the table, and step down to pass_unverified. Equal row counts
// are not equal contents, which is the whole reason the digests exist.
func TestSkippedDigestIsNotACleanPass(t *testing.T) {
	eng := &drillEngine{server: "16.4", version: "16.4", restored: "1\n"}
	useEngine(t, eng)

	path := filepath.Join(t.TempDir(), "shop.manifest.json")
	body := `{
  "schema_version": "` + ManifestSchemaVersion + `",
  "tool": "sparekeydb test",
  "captured_at": "2026-12-21T01:48:24Z",
  "source": {"database": "shop", "server_version": "16.4"},
  "tables": ["public.t"],
  "rows_by_table": {"public.t": 1},
  "rows_total": 1,
  "schemas": ["public"],
  "extensions": [],
  "sequences": {},
  "digest_skipped": {"public.t": "400 MB is over the digest cap"},
  "digest_algorithm": "sha256"
}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	rep, err := RunDrill(context.Background(), Options{
		DumpPath:     "../../test/fixtures/good.dump",
		ManifestPath: path,
		TargetKind:   "docker",
	})
	if err != nil {
		t.Fatalf("drill: %v", err)
	}
	if !rep.HasReason("verify.digest_skipped") {
		t.Fatalf("a manifest with an unhashed table produced no verify.digest_skipped: %v", rep.Run.FailureReasons)
	}
	var noted bool
	for _, n := range rep.Notes {
		if strings.Contains(n, "public.t") && strings.Contains(n, "not compared") {
			noted = true
		}
	}
	if !noted {
		t.Errorf("no note names the table that was not compared: %v", rep.Notes)
	}
	if rep.Run.Result != ResultPassUnverified || rep.Run.ExitCode != 3 {
		t.Fatalf("verdict = %s exit %d, want pass_unverified exit 3", rep.Run.Result, rep.Run.ExitCode)
	}
}

// --checksum-tables naming a table that matches nothing used to leave no trace
// at all when a manifest was supplied: the plan came back empty and the
// checksums check told the user to set the flag they had just set. It has to
// say which name matched nothing, in both branches, and it may not change the
// verdict.
func TestChecksumTablesMatchingNothingWithManifest(t *testing.T) {
	eng := &drillEngine{server: "16.4", version: "16.4", restored: "1\n"}
	useEngine(t, eng)

	rep, err := RunDrill(context.Background(), Options{
		DumpPath:       "../../test/fixtures/good.dump",
		ManifestPath:   writeManifest(t, "irrelevant-because-nothing-matches"),
		TargetKind:     "docker",
		ChecksumTables: []string{"public.nope"},
	})
	if err != nil {
		t.Fatalf("drill: %v", err)
	}
	var named, empty bool
	for _, n := range rep.Notes {
		if strings.Contains(n, "no manifest digest for public.nope") {
			named = true
		}
		if strings.Contains(n, "none of the tables named by --checksum-tables") {
			empty = true
		}
	}
	if !named {
		t.Errorf("no note says public.nope had no manifest digest: %v", rep.Notes)
	}
	if !empty {
		t.Errorf("no note says the flag compared nothing: %v", rep.Notes)
	}
	ch := findCheck(rep.Verification.Checks, "verify.checksums")
	if ch == nil {
		t.Fatal("no verify.checksums check in the report")
	}
	if !strings.Contains(ch.Detail, "public.nope") {
		t.Errorf("the skip detail does not name the table the flag named: %q", ch.Detail)
	}
	if strings.Contains(ch.Detail, "set --checksum-tables") {
		t.Errorf("the skip detail tells the user to set the flag they set: %q", ch.Detail)
	}
	if rep.Run.Result != ResultPass {
		t.Fatalf("verdict = %s, want pass: naming a missing table is not a verdict change", rep.Run.Result)
	}
}

// The same flag without a manifest: the dump-side branch already noted each
// name it could not sample, and the skip detail has to be as honest there.
func TestChecksumTablesMatchingNothingWithoutManifest(t *testing.T) {
	eng := &drillEngine{server: "16.4", version: "16.4", restored: "1\n"}
	useEngine(t, eng)

	rep, err := RunDrill(context.Background(), Options{
		DumpPath:       "../../test/fixtures/good.dump",
		TargetKind:     "docker",
		ChecksumTables: []string{"public.nope"},
	})
	if err != nil {
		t.Fatalf("drill: %v", err)
	}
	var sampled, empty bool
	for _, n := range rep.Notes {
		if strings.Contains(n, "no table named public.nope in the dump, so it was not checksummed") {
			sampled = true
		}
		if strings.Contains(n, "none of the tables named by --checksum-tables") {
			empty = true
		}
	}
	if !sampled {
		t.Errorf("no note says public.nope is not in the dump: %v", rep.Notes)
	}
	if !empty {
		t.Errorf("no note says the flag compared nothing: %v", rep.Notes)
	}
	ch := findCheck(rep.Verification.Checks, "verify.checksums")
	if ch == nil {
		t.Fatal("no verify.checksums check in the report")
	}
	if !strings.Contains(ch.Detail, "public.nope") {
		t.Errorf("the skip detail does not name the table the flag named: %q", ch.Detail)
	}
	// No manifest means the run was already pass_unverified on its own; naming a
	// table that matches nothing must not move the verdict either way.
	if rep.Run.Result != ResultPassUnverified {
		t.Fatalf("verdict = %s, want pass_unverified as before", rep.Run.Result)
	}
}

// A manifest with tables but no capture time is legitimate, so it is accepted.
// What must not happen is silence: the ordering check needs that time, so when
// it is missing the run says the check could not be made instead of leaving the
// reader to assume it passed.
func TestMissingCaptureTimeIsSaidOutLoud(t *testing.T) {
	eng := &drillEngine{server: "16.4", version: "16.4", restored: "1\n"}
	useEngine(t, eng)

	path := filepath.Join(t.TempDir(), "handmade.manifest.json")
	body := `{
  "schema_version": "` + ManifestSchemaVersion + `",
  "tool": "hand made",
  "source": {"database": "shop", "server_version": "16.4"},
  "tables": ["public.t"],
  "rows_by_table": {"public.t": 1},
  "rows_total": 1,
  "schemas": ["public"],
  "extensions": [],
  "sequences": {},
  "digests": {},
  "digest_algorithm": "sha256"
}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	rep, err := RunDrill(context.Background(), Options{
		DumpPath:     "../../test/fixtures/good.dump",
		ManifestPath: path,
		TargetKind:   "docker",
	})
	if err != nil {
		t.Fatalf("drill: %v", err)
	}
	var noted bool
	for _, n := range rep.Notes {
		if strings.Contains(n, "no capture time this build can read") && strings.Contains(n, "could not be checked") {
			noted = true
		}
	}
	if !noted {
		t.Errorf("no note says the dump order could not be checked: %v", rep.Notes)
	}
	if rep.Run.Result != ResultPass {
		t.Fatalf("verdict = %s, want pass: a missing capture time is a note, not a verdict change", rep.Run.Result)
	}

	// The field being present is not the same as the time being readable. A
	// hand-written manifest can carry a shape this build cannot parse, and the
	// ordering check goes just as quiet on that as on an empty value.
	bad := strings.Replace(body, `"tool": "hand made",`, `"tool": "hand made", "captured_at": "21/12/2026 01:48",`, 1)
	badPath := filepath.Join(t.TempDir(), "unparseable.manifest.json")
	if err := os.WriteFile(badPath, []byte(bad), 0o644); err != nil {
		t.Fatal(err)
	}
	rep2, err := RunDrill(context.Background(), Options{
		DumpPath:     "../../test/fixtures/good.dump",
		ManifestPath: badPath,
		TargetKind:   "docker",
	})
	if err != nil {
		t.Fatalf("drill: %v", err)
	}
	noted = false
	for _, n := range rep2.Notes {
		if strings.Contains(n, "no capture time this build can read") {
			noted = true
		}
	}
	if !noted {
		t.Errorf("a capture time the parser cannot read produced no note: %v", rep2.Notes)
	}
	if rep2.Run.Result != ResultPass {
		t.Fatalf("verdict = %s, want pass for an unreadable capture time too", rep2.Run.Result)
	}
}

// A manifest that names a table but carries no count for it cannot support a
// row-count comparison. Until 0.1.5 that was a PASS with the detail "lists no
// tables to count", so a dump that had lost every row still read clean.
func TestManifestWithoutCountsIsNotACleanPass(t *testing.T) {
	eng := &drillEngine{server: "16.4", version: "16.4", restored: "1\n"}
	useEngine(t, eng)

	path := filepath.Join(t.TempDir(), "countless.manifest.json")
	body := `{
  "schema_version": "` + ManifestSchemaVersion + `",
  "tool": "hand made",
  "captured_at": "2026-12-21T06:00:00Z",
  "source": {"database": "shop", "server_version": "16.4"},
  "tables": ["public.t"],
  "rows_by_table": {},
  "rows_total": 0,
  "schemas": ["public"],
  "extensions": [],
  "sequences": {},
  "digests": {},
  "digest_algorithm": "sha256"
}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	rep, err := RunDrill(context.Background(), Options{
		DumpPath:     "../../test/fixtures/good.dump",
		ManifestPath: path,
		TargetKind:   "docker",
	})
	if err != nil {
		t.Fatalf("drill: %v", err)
	}
	if !rep.HasReason("verify.rowcounts_uncounted") {
		t.Fatalf("a manifest with no row counts produced no verify.rowcounts_uncounted: %v", rep.Run.FailureReasons)
	}
	ch := findCheck(rep.Verification.Checks, "verify.rowcounts")
	if ch == nil || ch.Status != StatusSkip {
		t.Fatalf("row counts = %+v, want a skip", ch)
	}
	if rep.Run.Result != ResultPassUnverified || rep.Run.ExitCode != 3 {
		t.Fatalf("verdict = %s exit %d, want pass_unverified exit 3", rep.Run.Result, rep.Run.ExitCode)
	}
	// The report may not claim completeness while a comparison did not run.
	if rep.Run.Completeness != CompletenessUnverified {
		t.Fatalf("completeness = %q, want unverified: a comparison that could not run proves nothing", rep.Run.Completeness)
	}
	if !ch.FailedToRun {
		t.Error("the row-count skip does not say it could not run")
	}
	if !strings.Contains(ch.Detail, "no expected count in the manifest") || !strings.Contains(ch.Detail, "compared with the dump") {
		t.Errorf("the detail does not say what each table was compared with: %q", ch.Detail)
	}
}

// One table counted and one not is the same defect as none counted: the table
// without a count is named, the rest are still compared, and the run steps down.
func TestManifestWithOneCountedTableStillNamesTheOther(t *testing.T) {
	eng := &drillEngine{server: "16.4", version: "16.4", restored: "1\n"}
	useEngine(t, eng)

	path := filepath.Join(t.TempDir(), "half.manifest.json")
	body := `{
  "schema_version": "` + ManifestSchemaVersion + `",
  "tool": "hand made",
  "captured_at": "2026-12-21T06:00:00Z",
  "source": {"database": "shop", "server_version": "16.4"},
  "tables": ["public.t", "public.other"],
  "rows_by_table": {"public.t": 1},
  "rows_total": 1,
  "schemas": ["public"],
  "extensions": [],
  "sequences": {},
  "digests": {},
  "digest_algorithm": "sha256"
}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err := RunDrill(context.Background(), Options{
		DumpPath:     "../../test/fixtures/good.dump",
		ManifestPath: path,
		TargetKind:   "docker",
	})
	if err != nil {
		t.Fatalf("drill: %v", err)
	}
	var got string
	for _, r := range rep.Run.FailureReasons {
		if r.Code == "verify.rowcounts_uncounted" {
			got = r.Object
		}
	}
	if got != "public.other" {
		t.Fatalf("uncounted tables = %q, want only public.other", got)
	}
	// The fake dump holds only public.t, so public.other is also a missing
	// table and the run fails for that reason. What this test pins is that the
	// uncounted table is named and that a missing table stays a failure.
	if rep.Run.Result != ResultFail || rep.Run.ExitCode != 1 {
		t.Fatalf("verdict = %s exit %d, want fail exit 1", rep.Run.Result, rep.Run.ExitCode)
	}
}

// The archive records the database it came from. A manifest captured on a
// different database cannot prove anything about this dump, so the drill must
// fail and name both databases rather than comparing against the wrong numbers.
func TestManifestForAnotherDatabaseFails(t *testing.T) {
	eng := &drillEngine{server: "16.4", version: "16.4", restored: "1\n", dbname: "h1_src"}
	useEngine(t, eng)

	path := filepath.Join(t.TempDir(), "other.manifest.json")
	body := `{
  "schema_version": "` + ManifestSchemaVersion + `",
  "tool": "hand made",
  "captured_at": "2026-12-21T06:00:00Z",
  "source": {"database": "shop", "server_version": "16.4"},
  "tables": ["public.t"],
  "rows_by_table": {"public.t": 1},
  "rows_total": 1,
  "schemas": ["public"],
  "extensions": [],
  "sequences": {},
  "digests": {},
  "digest_algorithm": "sha256"
}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err := RunDrill(context.Background(), Options{
		DumpPath:     "../../test/fixtures/good.dump",
		TargetKind:   "docker",
		ManifestPath: path,
		Logf:         func(string, ...any) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Run.ExitCode != 1 {
		t.Fatalf("exit code = %d, want 1", rep.Run.ExitCode)
	}
	var found *Reason
	for i := range rep.Run.FailureReasons {
		if rep.Run.FailureReasons[i].Code == "dump.database_mismatch" {
			found = &rep.Run.FailureReasons[i]
		}
	}
	if found == nil {
		t.Fatalf("no dump.database_mismatch reason: %+v", rep.Run.FailureReasons)
	}
	for _, want := range []string{"shop", "h1_src"} {
		if !strings.Contains(found.Detail, want) {
			t.Fatalf("detail %q does not name %q", found.Detail, want)
		}
	}
}

// --expect-database makes the dump's own name part of what the run checks.
func TestExpectDatabase(t *testing.T) {
	eng := &drillEngine{server: "16.4", version: "16.4", restored: "1\n", dbname: "shop"}
	useEngine(t, eng)
	rep, err := RunDrill(context.Background(), Options{
		DumpPath:       "../../test/fixtures/good.dump",
		TargetKind:     "docker",
		ExpectDatabase: "prod",
		Logf:           func(string, ...any) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Run.ExitCode != 1 {
		t.Fatalf("exit code = %d, want 1", rep.Run.ExitCode)
	}
	ok := false
	for _, r := range rep.Run.FailureReasons {
		if r.Code == "dump.database_mismatch" && strings.Contains(r.Detail, "prod") && strings.Contains(r.Detail, "shop") {
			ok = true
		}
	}
	if !ok {
		t.Fatalf("expected a reason naming prod and shop: %+v", rep.Run.FailureReasons)
	}

	eng.dbname = "shop"
	rep, err = RunDrill(context.Background(), Options{
		DumpPath:       "../../test/fixtures/good.dump",
		TargetKind:     "docker",
		ExpectDatabase: "shop",
		Logf:           func(string, ...any) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rep.Run.FailureReasons {
		if r.Code == "dump.database_mismatch" {
			t.Fatalf("a matching database still failed: %+v", r)
		}
	}
}

// A plain SQL dump carries no database name. That format cannot support the
// check, so the drill says so in a note instead of pretending it verified it.
func TestPlainSQLDumpRecordsNoDatabaseName(t *testing.T) {
	eng := &drillEngine{server: "16.4", version: "16.4", restored: "1\n"}
	useEngine(t, eng)
	path := filepath.Join(t.TempDir(), "m.manifest.json")
	body := `{
  "schema_version": "` + ManifestSchemaVersion + `",
  "tool": "hand made",
  "captured_at": "2026-12-21T06:00:00Z",
  "source": {"database": "shop", "server_version": "16.4"},
  "tables": ["public.t"],
  "rows_by_table": {"public.t": 1},
  "rows_total": 1,
  "schemas": ["public"],
  "extensions": [],
  "sequences": {},
  "digests": {},
  "digest_algorithm": "sha256"
}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err := RunDrill(context.Background(), Options{
		DumpPath:     "../../test/fixtures/good.dump",
		TargetKind:   "docker",
		ManifestPath: path,
		Logf:         func(string, ...any) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(rep.Notes, "\n")
	if !strings.Contains(joined, "records no database name") {
		t.Fatalf("notes do not say the name could not be checked: %q", joined)
	}
	if rep.Run.ExitCode != 0 {
		t.Fatalf("a note must not fail the run: exit %d %+v", rep.Run.ExitCode, rep.Run.FailureReasons)
	}
}

func TestParseTOCListingReadsDBName(t *testing.T) {
	h := ParseTOCListing(";     dbname: shop\n;     Dumped from database version: 16.4\n")
	if h.DBName != "shop" {
		t.Fatalf("DBName = %q, want shop", h.DBName)
	}
}
