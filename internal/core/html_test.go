package core

import (
	"strings"
	"testing"
)

// sampleReport is a report with every field the page reads, so the render can
// be checked without running a drill.
func sampleReport() *Report {
	r := &Report{SchemaVersion: SchemaVersion}
	r.Run.ID = "sk-20261221T031428Z-f904b8"
	r.Run.StartedAt = "2026-12-21T03:14:28Z"
	r.Run.FinishedAt = "2026-12-21T03:15:07Z"
	r.Run.Result = ResultPass
	r.Run.ExitCode = 0
	r.Run.Completeness = CompletenessVerified
	r.Run.FailureReasons = []Reason{}
	r.Environment.ToolVersion = ToolVersion
	r.Dump = DumpSection{
		Path:      `.\prod-2026-12-21.dump`,
		SizeBytes: 18318032,
		SHA256:    "ef47789812476a39fd2d5013f45663c259595d0732f06af10a30bd83b92be1ad",
		Format:    "custom",
		DumpDate:  "2026-12-21 03:48:25" + DumpDateNote,
	}
	r.Manifest = &ManifestInfo{Path: `.\prod-2026-12-21.manifest.json`, CapturedAt: "2026-12-21T01:48:24Z", Database: "sk_src2", HasDigests: true}
	r.Target = TargetInfo{Engine: "docker", Image: "postgres:16", ServerVersion: "16.16", Database: "sparekeydb"}
	r.Restore = Restore{Status: "clean", Command: []string{"pg_restore", "-d", "postgres://postgres@127.0.0.1:5433/sparekeydb_3fd1bdffd", "--no-owner", "--no-acl", "/dump/prod-2026-12-21.dump"}}
	r.Timing = Timing{PreflightMS: 1530, StartupMS: 7870, RestoreMS: 15521, VerifyMS: 5845, CleanupMS: 4030, OverheadMS: 82, TotalMS: 34878}
	r.Verification.Checks = []Check{
		{ID: "verify.connect", Title: "The restored database accepts queries", Status: StatusPass},
		{ID: "verify.version", Title: "Dump version is compatible with the restore server", Status: StatusWarn, Detail: "dump from PostgreSQL 14 restored into 16"},
		{ID: "verify.completeness", Title: "The dump held everything the source database had", Status: StatusPass},
	}
	r.Verification.Summary = Summary{Pass: 2, Warn: 1, Total: 3}
	r.Notes = []string{"completeness was checked against a manifest captured at 2026-12-21T01:48:24Z"}
	return r
}

func render(t *testing.T, r *Report) string {
	t.Helper()
	out, err := RenderHTML(r)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	return out
}

// The page must open with nothing else: no external stylesheet, font, script or
// image, so a report read on a machine with no network still renders.
func TestReportIsSelfContained(t *testing.T) {
	out := render(t, sampleReport())
	for _, forbidden := range []string{"http://", "https://", "<link ", "<img", "@import", "<script src"} {
		if strings.Contains(out, forbidden) {
			t.Errorf("the page asks for something outside itself: %q", forbidden)
		}
	}
	if !strings.Contains(out, `<script type="application/json" id="sparekeydb-report">`) {
		t.Error("the embedded JSON is missing")
	}
}

// Direction B: the page has the bar, the verdict hero, the stat row, the dump
// grid, the phase table and the checks table, in that order.
func TestReportKeepsTheBStructure(t *testing.T) {
	out := render(t, sampleReport())
	order := []string{`class="bar"`, `class="hero pass"`, `class="stats"`, "The dump", `class="dg"`,
		">Time<", `class="dg timing"`, "read the dump", "remove the target", ">Checks<", `class="tbl"`, "Notes"}
	at := 0
	for _, marker := range order {
		i := strings.Index(out[at:], marker)
		if i < 0 {
			t.Fatalf("%q is missing or out of order", marker)
		}
		at += i
	}
}

// A hash that is cut short is a hash nobody can compare. It has to be on the
// page in full, not behind a tooltip.
func TestReportShowsTheWholeHash(t *testing.T) {
	r := sampleReport()
	out := render(t, r)
	if !strings.Contains(out, r.Dump.SHA256) {
		t.Fatalf("the full sha256 is not on the page")
	}
	if strings.Contains(out, `title="`+r.Dump.SHA256+`"`) {
		t.Error("the hash is still hidden behind a title attribute")
	}
	if strings.Contains(out, r.Dump.SHA256[:16]+"<span") {
		t.Error("the hash is still truncated")
	}
}

// The footer command has to be copyable as it was run: wrapped between
// arguments, never inside one.
func TestCommandWrapsAtSpacesOnly(t *testing.T) {
	out := render(t, sampleReport())
	i := strings.Index(out, ".cmd{")
	if i < 0 {
		t.Fatal("no .cmd rule")
	}
	rule := out[i : i+strings.Index(out[i:], "}")]
	if !strings.Contains(rule, "white-space:pre-wrap") {
		t.Error(".cmd does not preserve the command's own spaces")
	}
	if strings.Contains(rule, "break-all") || strings.Contains(rule, "overflow-wrap:anywhere") {
		t.Errorf(".cmd may break inside an argument: %s", rule)
	}
	if !strings.Contains(out, "pg_restore -d postgres://postgres@127.0.0.1:5433/sparekeydb_3fd1bdffd --no-owner") {
		t.Error("the command is not emitted with single spaces between its arguments")
	}
}

// The phases have to add up to the total, and the two the tool used to leave
// out, the pre-flight read and the target removal, have to have their own row.
func TestTimeRowsSumToTotal(t *testing.T) {
	r := sampleReport()
	rows := timeRows(r)
	if len(rows) < 2 || !rows[len(rows)-1].Total {
		t.Fatal("the last row is not the total")
	}
	var labels []string
	for _, row := range rows {
		labels = append(labels, row.Label)
	}
	// The numbers behind the rows have to account for the run exactly: the
	// phases plus the overhead equal the total, and no phase may claim more
	// time than the run took. This is asserted on the milliseconds, not on the
	// printed strings, because printing rounds to a tenth of a second.
	tm := r.Timing
	phases := tm.PreflightMS + tm.StartupMS + tm.RestoreMS + tm.VerifyMS + tm.CleanupMS
	if phases < 0 || tm.OverheadMS < 0 {
		t.Fatalf("a phase is negative: %+v", tm)
	}
	if phases > tm.TotalMS {
		t.Errorf("the phases add up to %d ms but the total is %d ms", phases, tm.TotalMS)
	}
	if phases+tm.OverheadMS != tm.TotalMS {
		t.Errorf("phases %d + overhead %d = %d, but the total is %d", phases, tm.OverheadMS, phases+tm.OverheadMS, tm.TotalMS)
	}
	// And what the page shows: no row may print more than the total prints.
	total := parseShownMS(t, rows[len(rows)-1].Value)
	for _, row := range rows {
		if row.Total {
			continue
		}
		if got := parseShownMS(t, row.Value); got > total {
			t.Errorf("row %q shows %d ms, more than the total's %d ms", row.Label, got, total)
		}
	}
	for _, want := range []string{"read the dump", "start the target", "restore", "verification", "remove the target", "total"} {
		found := false
		for _, l := range labels {
			if l == want {
				found = true
			}
		}
		if !found {
			t.Errorf("no %q row (rows: %v)", want, labels)
		}
	}
}

// parseShownMS reads a value the way the page prints it: "1.5 s", "55 ms".
func parseShownMS(t *testing.T, s string) int64 {
	t.Helper()
	switch {
	case strings.HasSuffix(s, " ms"):
		return atoi64(strings.TrimSuffix(s, " ms"))
	case strings.HasSuffix(s, " s"):
		sec := strings.TrimSuffix(s, " s")
		whole, frac := sec, ""
		if i := strings.IndexByte(sec, '.'); i >= 0 {
			whole, frac = sec[:i], sec[i+1:]
		}
		ms := atoi64(whole) * 1000
		if frac != "" {
			ms += atoi64(frac) * 100
		}
		return ms
	}
	t.Fatalf("unreadable duration %q", s)
	return 0
}

func atoi64(s string) int64 {
	var n int64
	for _, c := range s {
		if c < '0' || c > '9' {
			return n
		}
		n = n*10 + int64(c-'0')
	}
	return n
}

// A drill that stopped before the target must not print phases as if they ran.
func TestTimeRowsForAStoppedDrill(t *testing.T) {
	r := sampleReport()
	r.Target = TargetInfo{}
	r.Timing = Timing{PreflightMS: 40, TotalMS: 45, OverheadMS: 5}
	rows := timeRows(r)
	for _, row := range rows {
		if row.Label == "start the target" && row.Hint != "not started" {
			t.Errorf("start the target says %q, want not started", row.Hint)
		}
	}
}

// A run that had a manifest and was contradicted is not a run with no manifest.
// The subline has to say which one it was.
func TestUnverifiedWithAManifestSaysWhy(t *testing.T) {
	r := sampleReport()
	r.Run.Result = ResultPassUnverified
	r.Run.ExitCode = 3
	// The enum carries the story: "failed" is a comparison that ran and
	// contradicted the manifest.
	r.Run.Completeness = CompletenessFailed
	for i := range r.Verification.Checks {
		if r.Verification.Checks[i].ID == "verify.completeness" {
			r.Verification.Checks[i].Status = StatusFail
		}
	}

	out := render(t, r)
	if strings.Contains(out, "completeness unverified (no manifest)") {
		t.Error("the page says there was no manifest, but one was supplied")
	}
	if !strings.Contains(out, "did not match the manifest") {
		t.Error("the page does not say the comparisons failed to match the manifest")
	}

	// A comparison that could not run is the other story, and it needs its own
	// words: the page may not tell the reader the dump was contradicted when
	// nothing compared it.
	r3 := sampleReport()
	r3.Run.Result = ResultPassUnverified
	r3.Run.ExitCode = 3
	r3.Run.Completeness = CompletenessUnverified
	for i := range r3.Verification.Checks {
		if r3.Verification.Checks[i].ID == "verify.completeness" {
			r3.Verification.Checks[i].Status = StatusSkip
			r3.Verification.Checks[i].FailedToRun = true
		}
	}
	out3 := render(t, r3)
	if !strings.Contains(out3, "a comparison could not be made") {
		t.Error("the page does not say a comparison could not be made")
	}
	if strings.Contains(out3, "did not match the manifest") {
		t.Error("the page says the comparisons disagreed, but none of them ran")
	}
	// The advice paragraph under the verdict said "the comparisons above did
	// not match it" for any run that merely had a manifest, so a run nothing
	// was compared against was told its comparisons disagreed. The first
	// version of this test looked for "did not match the manifest" and missed
	// the shorter sentence entirely.
	if strings.Contains(out3, "did not match it") {
		t.Error("the advice under the verdict says the comparisons disagreed, but none of them ran")
	}
	if !strings.Contains(out3, "no comparison could be made against it") {
		t.Error("the advice under the verdict does not say no comparison was made")
	}

	// And the other way round: with no manifest, the hint to capture one stays.
	r2 := sampleReport()
	r2.Run.Result = ResultPassUnverified
	r2.Run.ExitCode = 3
	r2.Run.Completeness = CompletenessUnverified
	r2.Manifest = nil
	out2 := render(t, r2)
	if !strings.Contains(out2, "completeness unverified (no manifest)") {
		t.Error("a run without a manifest no longer says so")
	}
	if !strings.Contains(out2, "sparekeydb capture") {
		t.Error("a run without a manifest no longer explains how to prove completeness")
	}
}

// The hero used to contradict itself: the headline said completeness was
// unverified while the subline said it was verified against the manifest, both
// about the same run. A run that stepped down because some tables could not be
// proven says that instead, and leaves completeness to the subline.
func TestHeroNamesWhatIsUnproven(t *testing.T) {
	cases := []struct {
		name  string
		build func(*Report)
		want  string
	}{
		{
			name: "digest-skipped",
			build: func(r *Report) {
				r.Run.Result = ResultPassUnverified
				r.Run.ExitCode = 3
				r.Manifest.DigestSkipped = 2
				r.Run.FailureReasons = []Reason{{Code: "verify.digest_skipped", Severity: SevWarn,
					Message: "2 tables in the manifest could not be hashed, so their contents are not proven"}}
			},
			want: "the contents of 2 tables were not proven",
		},
		{
			name: "checksum-unverified",
			build: func(r *Report) {
				r.Run.Result = ResultPassUnverified
				r.Run.ExitCode = 3
				r.Run.FailureReasons = []Reason{{Code: "verify.checksum_unverified", Severity: SevWarn,
					Message: "1 of 1 table differs; the dump and the server are different major versions"}}
				r.Verification.Checks = append(r.Verification.Checks, Check{
					ID: "verify.checksums", Title: "Table data matches the source", Status: StatusWarn,
					Items: []any{ChecksumItem{Table: "public.t", Status: StatusFail}},
				})
			},
			want: "the contents of 1 table were not proven",
		},
		{
			name: "both-reasons-add-up",
			build: func(r *Report) {
				r.Run.Result = ResultPassUnverified
				r.Run.ExitCode = 3
				r.Manifest.DigestSkipped = 2
				r.Run.FailureReasons = []Reason{
					{Code: "verify.digest_skipped", Severity: SevWarn,
						Message: "2 tables in the manifest could not be hashed, so their contents are not proven"},
					{Code: "verify.checksum_unverified", Severity: SevWarn,
						Message: "1 of 1 table differs; the dump and the server are different major versions"},
				}
				r.Verification.Checks = append(r.Verification.Checks, Check{
					ID: "verify.checksums", Title: "Table data matches the source", Status: StatusWarn,
					Items: []any{ChecksumItem{Table: "public.t", Status: StatusFail}},
				})
			},
			want: "the contents of 3 tables were not proven",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := sampleReport()
			tc.build(r)
			out := render(t, r)
			if !strings.Contains(out, tc.want) {
				t.Errorf("headline does not say %q", tc.want)
			}
			if strings.Contains(out, "completeness is unverified") {
				t.Errorf("the hero still claims completeness is unverified while the subline reports it verified")
			}
			if !strings.Contains(out, "completeness verified against the manifest") {
				t.Errorf("the subline lost the completeness line")
			}
		})
	}
}

// Sizes are binary and now say so. The divisor stays 1024, so every number the
// tool has already printed is unchanged and only the unit is honest.
func TestHumanBytesSaysMiB(t *testing.T) {
	cases := map[int64]string{
		0:         "0 B",
		1023:      "1023 B",
		2048:      "2.0 KiB",
		5610008:   "5.4 MiB",
		512 << 20: "512.0 MiB",
		64 << 20:  "64.0 MiB",
		3 << 30:   "3.0 GiB",
		2 << 40:   "2.0 TiB",
	}
	for in, want := range cases {
		if got := humanBytes(in); got != want {
			t.Errorf("humanBytes(%d) = %q, want %q", in, got, want)
		}
	}
}
