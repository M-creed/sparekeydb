package core

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The format is decided by the header each format defines. A damaged custom
// archive used to be read as plain SQL because the words "PostgreSQL database
// dump" appeared somewhere in its first 8 KB, and it then went to psql, which
// reported a page of binary garbage as restore errors.
func TestDetectFormatRefusesAFileThatOnlyContainsTheWords(t *testing.T) {
	dir := t.TempDir()
	good, err := os.ReadFile("../../test/fixtures/good.dump")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "damaged.dump")
	junk := make([]byte, 300)
	for i := range junk {
		junk[i] = byte(i % 251)
	}
	if err := os.WriteFile(path, append(junk, good...), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := DetectFormat(path)
	if err == nil {
		t.Fatalf("a damaged archive was detected as %q", got)
	}
	if !strings.Contains(err.Error(), "not a pg_dump archive") {
		t.Fatalf("the error does not say what is wrong: %v", err)
	}
}

// The four real formats are still recognised by their own headers.
func TestDetectFormatReadsEveryFixtureHeader(t *testing.T) {
	cases := map[string]string{
		"../../test/fixtures/good.dump":      "custom",
		"../../test/fixtures/good.tar":       "tar",
		"../../test/fixtures/good.dir":       "directory",
		"../../test/fixtures/good.sql":       "plain",
		"../../test/fixtures/mixed-case.sql": "plain",
	}
	for path, want := range cases {
		got, err := DetectFormat(path)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if got != want {
			t.Fatalf("%s: detected %q, want %q", path, got, want)
		}
	}
}

// Text that is not a dump is not a plain SQL dump either.
func TestDetectFormatRefusesTextThatIsNotADump(t *testing.T) {
	path := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(path, []byte("shopping list\nmilk\neggs\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := DetectFormat(path); err == nil {
		t.Fatalf("a text file was detected as %q", got)
	}
}

// A directory without toc.dat is not a directory archive, and an empty file is
// not any format.
func TestDetectFormatRefusesEmptyFilesAndDirectoriesWithoutATOC(t *testing.T) {
	dir := t.TempDir()
	empty := filepath.Join(dir, "empty.dump")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := DetectFormat(empty); err == nil || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("an empty file: %q %v", got, err)
	}
	bare := filepath.Join(dir, "adir")
	if err := os.Mkdir(bare, 0o700); err != nil {
		t.Fatal(err)
	}
	if got, err := DetectFormat(bare); err == nil || !strings.Contains(err.Error(), "toc.dat") {
		t.Fatalf("a directory without toc.dat: %q %v", got, err)
	}
}

// psql replays a plain dump with ON_ERROR_STOP=0, so it exits 0 even when it
// printed errors. A report whose restore status is failed and whose exit code is
// 0 asks the reader to work out which one to believe.
func TestARestoreThatReportedErrorsDoesNotKeepExitCodeZero(t *testing.T) {
	eng := &drillEngine{
		server: "16.4", version: "16.4",
		restoreStderr: "ERROR:  syntax error at or near \"creat\"\n",
	}
	useEngine(t, eng)
	rep, err := RunDrill(context.Background(), Options{
		DumpPath:   "../../test/fixtures/good.sql",
		TargetKind: "docker",
		Logf:       func(string, ...any) {},
	})
	if err != nil {
		t.Fatalf("drill: %v", err)
	}
	if len(rep.Restore.Errors) == 0 {
		t.Fatalf("the fake wrote an error and none was parsed: %+v", rep.Restore)
	}
	if rep.Restore.ExitCode == 0 {
		t.Fatalf("the restore reported %d errors and still says exit 0", len(rep.Restore.Errors))
	}
	found := false
	for _, n := range rep.Notes {
		if strings.Contains(n, "exited 0 but reported errors") {
			found = true
		}
	}
	if !found {
		t.Fatalf("the note explaining the exit code is missing: %v", rep.Notes)
	}
}
