package core

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The manifest is the only thing that can prove a dump is complete, so the code
// that writes it is held to the same standard as the code that reads it. These
// tests fail if a field that carries a proof is dropped, renamed, or written
// with a value the reader cannot use.

func fullManifest() *Manifest {
	return &Manifest{
		SchemaVersion:   SchemaVersion,
		Tool:            "sparekeydb " + ToolVersion,
		CapturedAt:      "2026-12-21T09:32:50Z",
		Source:          SourceInfo{Database: "shop", ServerVersion: "16.4", DSNRedacted: "postgres://user:***@db.internal/shop"},
		Tables:          []string{"public.orders", "public.users"},
		TableIdents:     map[string]string{"public.orders": `"public"."orders"`},
		RowsByTable:     map[string]int64{"public.orders": 5000, "public.users": 1200},
		RowsTotal:       6200,
		Schemas:         []string{"public"},
		Extensions:      []string{"pgcrypto"},
		Sequences:       map[string]int64{"public.orders_id_seq": 5000},
		Digests:         map[string]string{"public.orders": "abc123", "public.users": "def456"},
		DigestAlgorithm: "sha256",
	}
}

func TestManifestSaveKeepsEveryFieldThatProvesCompleteness(t *testing.T) {
	m := fullManifest()
	path := filepath.Join(t.TempDir(), "manifest.json")
	if err := m.Save(path); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(raw), "\n") {
		t.Fatal("the manifest does not end with a newline")
	}
	var back Manifest
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("the manifest does not parse: %v", err)
	}
	if back.SchemaVersion != m.SchemaVersion || back.Tool != m.Tool || back.CapturedAt != m.CapturedAt {
		t.Fatalf("header lost: %+v", back)
	}
	if back.Source.Database != "shop" || back.Source.ServerVersion != "16.4" {
		t.Fatalf("source lost: %+v", back.Source)
	}
	if len(back.Tables) != 2 || back.RowsTotal != 6200 {
		t.Fatalf("tables or rows lost: %v %d", back.Tables, back.RowsTotal)
	}
	for _, tbl := range []string{"public.orders", "public.users"} {
		if _, ok := back.RowsByTable[tbl]; !ok {
			t.Fatalf("no row count for %s: %v", tbl, back.RowsByTable)
		}
		if _, ok := back.Digests[tbl]; !ok {
			t.Fatalf("no digest for %s: %v", tbl, back.Digests)
		}
	}
	if len(back.Sequences) != 1 || len(back.Extensions) != 1 || len(back.Schemas) != 1 {
		t.Fatalf("sequences, extensions or schemas lost: %+v", back)
	}
	if back.TableIdents["public.orders"] != `"public"."orders"` {
		t.Fatalf("table idents lost: %v", back.TableIdents)
	}
	if back.DigestAlgorithm != "sha256" {
		t.Fatalf("digest algorithm lost: %q", back.DigestAlgorithm)
	}
}

// The summary is the line a person reads in the console. It may not claim more
// than the manifest holds: every number in it is counted from the manifest.
func TestManifestSummaryCountsWhatTheManifestHolds(t *testing.T) {
	m := fullManifest()
	got := m.Summary()
	for _, want := range []string{"2 tables", "6200 rows", "1 sequences", "digests on 2 tables"} {
		if !strings.Contains(got, want) {
			t.Fatalf("summary %q does not say %q", got, want)
		}
	}
	empty := &Manifest{}
	got = empty.Summary()
	if !strings.Contains(got, "0 tables") || strings.Contains(got, "digests") {
		t.Fatalf("an empty manifest summarizes as %q", got)
	}
}

func TestHeaderValueReadsTheLabelAndNothingElse(t *testing.T) {
	cases := map[string]string{
		";     dbname: shop":   "shop",
		";     dbname:shop":    "shop",
		";     dbname: my db ": "my db",
		";     Dumped from database version: 16.4 (Debian)": "16.4 (Debian)",
		";     something else":                              "",
	}
	for line, want := range cases {
		label := "dbname:"
		if strings.Contains(line, "Dumped from") {
			label = "Dumped from database version:"
		}
		if got := headerValue(line, label); got != want {
			t.Fatalf("headerValue(%q) = %q, want %q", line, got, want)
		}
	}
}

// InspectDump is what every run calls first: it decides the format, hashes the
// file and reads its header. Each of the four formats has a fixture.
func TestInspectDumpReadsEveryFormat(t *testing.T) {
	cases := []struct{ path, format string }{
		{"../../test/fixtures/good.dump", "custom"},
		{"../../test/fixtures/good.tar", "tar"},
		{"../../test/fixtures/good.dir", "directory"},
		{"../../test/fixtures/good.sql", "plain"},
	}
	for _, c := range cases {
		di, err := InspectDump(c.path)
		if err != nil {
			t.Fatalf("%s: %v", c.path, err)
		}
		if di.Format != c.format {
			t.Fatalf("%s: format %q, want %q", c.path, di.Format, c.format)
		}
		if di.Size <= 0 || len(di.SHA256) != 64 {
			t.Fatalf("%s: size %d sha %q", c.path, di.Size, di.SHA256)
		}
		// The plain header is text and carries the pg_dump version. A custom
		// or tar archive keeps that in the TOC listing, which the drill reads
		// later, so the binary header only has to have been recognised.
		if c.format == "plain" {
			if di.DumpedFrom == "" {
				t.Fatalf("%s: the plain header was not read: %+v", c.path, di)
			}
		} else if !di.HeaderOK && di.ArchiveVer == "" && di.Date == "" {
			t.Fatalf("%s: the archive header was not read: %+v", c.path, di)
		}
	}
}

// A directory dump is identified by the bytes of every file in it, so a change
// to any file has to change the hash; otherwise two different archives share an
// identity in the report.
func TestHashDirFollowsEveryFileInTheDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "toc.dat"), []byte("one"), 0o600); err != nil {
		t.Fatal(err)
	}
	first, size1, err := hashDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if size1 != 3 {
		t.Fatalf("size %d, want 3", size1)
	}
	if err := os.WriteFile(filepath.Join(dir, "toc.dat"), []byte("two"), 0o600); err != nil {
		t.Fatal(err)
	}
	second, _, err := hashDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("the hash did not change when a file changed")
	}
	if err := os.WriteFile(filepath.Join(dir, "extra.dat"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	third, _, err := hashDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if third == second {
		t.Fatal("the hash did not change when a file was added")
	}
}

func TestWhichPgRestoreResolvesAnExecutable(t *testing.T) {
	p := whichPgRestore()
	if p == "" {
		t.Skip("pg_restore is not on PATH on this machine")
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("whichPgRestore returned %q: %v", p, err)
	}
}

// The capture half against a real server. It is skipped unless a DSN is given,
// and CI sets one; the point of the test is that a manifest written from a real
// database carries a count and a digest for every table it names, because a
// manifest missing either proves less than the run it feeds.
func TestCaptureWritesAManifestThatProvesCompleteness(t *testing.T) {
	dsn := os.Getenv("SPAREKEYDB_TEST_DSN")
	if dsn == "" {
		// A skipped test reads like a passing one. Where the tests are required
		// - CI - the absence of a server is a failure, so a green run cannot
		// mean the capture half was never exercised.
		if os.Getenv("SPAREKEYDB_REQUIRE_CAPTURE_TESTS") != "" {
			t.Fatal("SPAREKEYDB_REQUIRE_CAPTURE_TESTS is set but SPAREKEYDB_TEST_DSN is not: the capture tests would have been skipped")
		}
		t.Skip("set SPAREKEYDB_TEST_DSN to a database with tables to run the capture tests")
	}
	// The test builds what it captures, so any empty database will do: a CI
	// service container, a local server, a scratch database.
	ddl := `CREATE SCHEMA IF NOT EXISTS sparekeydb_test;
		CREATE TABLE IF NOT EXISTS sparekeydb_test.orders (id int primary key, note text);
		CREATE TABLE IF NOT EXISTS sparekeydb_test.users (id int primary key);
		INSERT INTO sparekeydb_test.orders SELECT g, md5(g::text) FROM generate_series(1,20) g ON CONFLICT DO NOTHING;
		INSERT INTO sparekeydb_test.users SELECT g FROM generate_series(1,7) g ON CONFLICT DO NOTHING;`
	cmd := exec.Command("psql", dsn, "-X", "-q", "-v", "ON_ERROR_STOP=1", "-c", ddl)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("could not build the tables to capture: %v: %s", err, out)
	}
	m, err := Capture(context.Background(), dsn, CaptureOptions{Digests: true, Logf: func(string, ...any) {}})
	if err != nil {
		t.Fatalf("capture: %v", err)
	}
	if len(m.Tables) == 0 {
		t.Fatal("the manifest names no tables")
	}
	if m.Source.Database == "" || m.CapturedAt == "" {
		t.Fatalf("the manifest does not say where and when it was taken: %+v", m.Source)
	}
	for _, tbl := range m.Tables {
		if _, ok := m.RowsByTable[tbl]; !ok {
			t.Fatalf("no row count for %s: %v", tbl, m.RowsByTable)
		}
		if _, ok := m.Digests[tbl]; !ok {
			if reason, skipped := m.DigestSkipped[tbl]; skipped {
				t.Logf("%s was not hashed: %s", tbl, reason)
				continue
			}
			t.Fatalf("no digest and no skip reason for %s", tbl)
		}
	}
	path := filepath.Join(t.TempDir(), "m.json")
	if err := m.Save(path); err != nil {
		t.Fatal(err)
	}
	back, err := LoadManifest(path)
	if err != nil {
		t.Fatalf("the manifest this code wrote cannot be read back: %v", err)
	}
	if len(back.Tables) != len(m.Tables) || back.RowsTotal != m.RowsTotal {
		t.Fatalf("round trip lost data: %+v", back)
	}
}

// A report has to identify what it looked at, even when what it looked at was
// not a dump, and completeness is an enum in the schema, so an early end may
// not leave it blank.
func TestReportOnAFileThatIsNotADumpStillNamesItAndSaysUnverified(t *testing.T) {
	path := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(path, []byte("this is not a dump at all"), 0o600); err != nil {
		t.Fatal(err)
	}
	rep, err := RunDrill(context.Background(), Options{
		DumpPath:   path,
		TargetKind: "local",
		Logf:       func(string, ...any) {},
	})
	if err != nil {
		t.Fatalf("the run returned an error instead of a report: %v", err)
	}
	if rep.Dump.Path != path {
		t.Fatalf("the report names %q, want the file it was given %q", rep.Dump.Path, path)
	}
	if rep.Run.Completeness != CompletenessUnverified {
		t.Fatalf("completeness is %q, want %q", rep.Run.Completeness, CompletenessUnverified)
	}
	if rep.Run.Result != ResultError || rep.Run.ExitCode != 2 {
		t.Fatalf("verdict %s exit %d, want error exit 2", rep.Run.Result, rep.Run.ExitCode)
	}
}
