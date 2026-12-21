package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html/template"
	"strings"
)

type htmlView struct {
	Rep          *Report
	EmbeddedJSON template.JS
	ResultLabel  string
	ResultClass  string
	Headline     string
	Subline      string
	CheckLine    string
	RestoreNum   string
	RestoreUnit  string
	VerifyNum    string
	VerifyUnit   string
	TotalNum     string
	TotalUnit    string
	StartupMS    string
	SizeHuman    string
	RestoreState string
	DumpedFrom   string
	ExpectedLine string
	TargetLine   string
	DumpKnown    bool
	Unverified   bool
	// CompletenessAdvice picks the sentence under the verdict: which kind of
	// unverified this is. A run nothing was compared against must not be told
	// its comparisons "did not match", which is what the manifest's mere
	// presence used to say.
	CompletenessAdvice string
	HasErrors          bool
	Warnings           int
	TimeRows           []timeRow
}

// timeRow is one phase of the run. Each phase is rounded up to the nearest
// millisecond, so the rows can add up to a little more than the total: up to
// one millisecond per phase. The overhead row covers what the phases did not.
type timeRow struct {
	Label string
	Hint  string
	Value string
	Total bool
}

// RenderHTML produces the one self-contained page. No external CSS, fonts,
// scripts or images: it opens offline and nothing leaves the machine.
//
// Type is set in the reader's own system fonts rather than in the site's Inter
// and JetBrains Mono: at these sizes the difference is invisible, and embedding
// the two families would add about 106 KB to every report the tool writes.
func RenderHTML(rep *Report) (string, error) {
	rep.syncOutcome()
	b, err := json.Marshal(rep)
	if err != nil {
		return "", err
	}
	safe := strings.NewReplacer("<", `\u003c`, ">", `\u003e`, "&", `\u0026`, "\u2028", `\u2028`, "\u2029", `\u2029`).Replace(string(b))

	v := &htmlView{
		Rep:          rep,
		EmbeddedJSON: template.JS(safe),
		StartupMS:    startupText(rep),
		SizeHuman:    humanBytes(rep.Dump.SizeBytes),
		Warnings:     rep.Restore.WarningsTotal,
	}
	v.RestoreNum, v.RestoreUnit = splitUnit(humanMS(rep.Timing.RestoreMS))
	v.VerifyNum, v.VerifyUnit = splitUnit(humanMS(rep.Timing.VerifyMS))
	v.TotalNum, v.TotalUnit = splitUnit(humanMS(rep.Timing.TotalMS))
	v.TimeRows = timeRows(rep)
	switch rep.Run.Result {
	case ResultPass:
		v.ResultLabel, v.ResultClass = "PASS", "pass"
	case ResultPassUnverified:
		v.ResultLabel, v.ResultClass = "PASS, UNVERIFIED", "unverified"
	case ResultFail:
		v.ResultLabel, v.ResultClass = "FAIL", "fail"
	default:
		v.ResultLabel, v.ResultClass = "COULD NOT RUN", "error"
	}
	fileName := rep.Dump.Path
	if i := strings.LastIndexAny(fileName, "/\\"); i >= 0 {
		fileName = fileName[i+1:]
	}
	skipped := rep.skippedCoreChecks()
	switch {
	case firstFailure(rep) != nil:
		v.Headline = firstFailure(rep).Message
	case rep.Run.Result == ResultPassUnverified && len(skipped) > 0:
		v.Headline = fmt.Sprintf("%s restored in %s, but %d %s could not run, so the backup is not proven",
			fileName, v.RestoreNum+v.RestoreUnit, len(skipped), plural(len(skipped), "check", "checks"))
	case rep.Run.Result == ResultPassUnverified && unprovenTableCount(rep) > 0:
		// The restore itself is fine; what is missing is proof about the
		// contents of some tables. Saying "completeness is unverified" here
		// contradicted the subline below, which reports completeness as
		// verified against the manifest. Both were true of different things, so
		// the headline now names the thing that is unproven and leaves
		// completeness to the subline.
		n := unprovenTableCount(rep)
		if n == 1 {
			v.Headline = fmt.Sprintf("%s restored in %s, but the contents of 1 table were not proven",
				fileName, v.RestoreNum+v.RestoreUnit)
		} else {
			v.Headline = fmt.Sprintf("%s restored in %s, but the contents of %d tables were not proven",
				fileName, v.RestoreNum+v.RestoreUnit, n)
		}
	case rep.Run.Result == ResultPassUnverified:
		v.Headline = fmt.Sprintf("%s restored in %s, but completeness is unverified", fileName, v.RestoreNum+v.RestoreUnit)
	default:
		v.Headline = fmt.Sprintf("%s restored in %s and matched the manifest", fileName, v.RestoreNum+v.RestoreUnit)
	}
	// Say which kind of unverified this is: a run that had a manifest and was
	// contradicted is not the same as one that never had a manifest.
	completeness := "completeness verified against the manifest"
	switch rep.CompletenessOutcome() {
	case CompletenessOutcomeMismatch:
		completeness = "completeness failed: the comparisons did not match the manifest"
	case CompletenessOutcomeNotRun:
		completeness = "completeness unverified: a comparison could not be made"
	case CompletenessOutcomeNoManifest:
		completeness = "completeness unverified (no manifest)"
	}
	v.Subline = fmt.Sprintf("%d %s, %d %s expected, restore %s, verification %s, %s",
		rep.Dump.Expected.Tables, plural(rep.Dump.Expected.Tables, "table", "tables"),
		rep.Dump.Expected.RowsTotal, plural(int(rep.Dump.Expected.RowsTotal), "row", "rows"),
		humanMS(rep.Timing.RestoreMS), humanMS(rep.Timing.VerifyMS), completeness)
	v.CheckLine = checkLine(rep)
	v.RestoreState = rep.Restore.Status
	v.DumpKnown = dumpInspected(rep)
	v.DumpedFrom = dumpedFromLine(rep)
	v.ExpectedLine = expectedLine(rep, v.DumpKnown)
	v.TargetLine = targetLine(rep)
	if rep.Run.Result == ResultError {
		v.Subline = "the drill stopped before the restore finished, so nothing was verified"
	}
	// The completeness advice only makes sense when completeness is what is
	// missing. A drill that stepped down because a check could not run says so
	// in the headline instead.
	v.Unverified = rep.Run.Result == ResultPassUnverified && rep.Run.Completeness != CompletenessVerified
	switch rep.CompletenessOutcome() {
	case CompletenessOutcomeMismatch:
		v.CompletenessAdvice = "mismatch"
	case CompletenessOutcomeNotRun:
		v.CompletenessAdvice = "not_run"
	case CompletenessOutcomeNoManifest:
		v.CompletenessAdvice = "no_manifest"
	}
	v.HasErrors = len(rep.Restore.Errors) > 0

	tmpl, err := template.New("report").Funcs(template.FuncMap{
		"statusClass": statusClass,
		"humanMS":     humanMS,
		"humanBytes":  humanBytes,
		"shortHash":   shortHash,
		"shortVer":    shortVersion,
		"count":       countPhrase,
		"val":         valString,
		"itemHead":    itemHead,
		"itemRows":    itemRows,
	}).Parse(reportTemplate)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, v); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// checkLine is the one-line tally under the verdict: "9 checks · 7 pass · 2
// warn". Only the parts that happened are named, so a clean run does not print
// "0 fail".
func checkLine(rep *Report) string {
	s := rep.Verification.Summary
	var parts []string
	parts = append(parts, countPhrase(s.Total, "check", "checks"))
	parts = append(parts, fmt.Sprintf("%d pass", s.Pass))
	if s.Warn > 0 {
		parts = append(parts, fmt.Sprintf("%d warn", s.Warn))
	}
	if s.Fail > 0 {
		parts = append(parts, fmt.Sprintf("%d fail", s.Fail))
	}
	if s.Skip > 0 {
		parts = append(parts, fmt.Sprintf("%d skipped", s.Skip))
	}
	return strings.Join(parts, " \u00b7 ")
}

// timeRows lists every phase the run spent time in. The values are the numbers
// the drill measured, each rounded up to the nearest millisecond, so their sum
// can exceed total_ms by up to one millisecond per phase.
func timeRows(rep *Report) []timeRow {
	t := rep.Timing
	rows := []timeRow{
		{Label: "read the dump", Hint: "hash, archive header, contents", Value: phase(t.PreflightMS)},
		{Label: "start the target", Hint: targetHint(rep), Value: phase(t.StartupMS)},
		{Label: "restore", Hint: "pg_restore, on its own", Value: phase(t.RestoreMS)},
		{Label: "verification", Hint: countPhrase(len(rep.Verification.Checks), "check", "checks"), Value: phase(t.VerifyMS)},
		{Label: "remove the target", Hint: "container or scratch database", Value: phase(t.CleanupMS)},
	}
	if t.OverheadMS > 0 {
		rows = append(rows, timeRow{Label: "sparekeydb itself", Hint: "process start, report assembly", Value: phase(t.OverheadMS)})
	}
	rows = append(rows, timeRow{Label: "total", Hint: "wall clock of the whole run", Value: phase(t.TotalMS), Total: true})
	return rows
}

func phase(ms int64) string {
	if ms <= 0 {
		return "0 ms"
	}
	return humanMS(ms)
}

func targetHint(rep *Report) string {
	switch {
	case rep.Target.Engine == "" && rep.Target.StartupMS == 0:
		return "not started"
	case rep.Target.Image != "":
		return "container " + rep.Target.Image
	case rep.Target.Engine == "local":
		return "the server at --dsn"
	default:
		return "the restore target"
	}
}

// splitUnit cuts "15.5 s" into the number and its unit so the template can set
// the unit smaller, the way the design does.
func splitUnit(s string) (string, string) {
	if i := strings.LastIndexByte(s, ' '); i > 0 {
		return s[:i], s[i+1:]
	}
	return s, ""
}

// firstFailure is the first reason that is not a warning. A warning is worth
// printing, but it is not why the run did not pass, so it never becomes the
// headline.
// unprovenTableCount is how many tables this run could not prove the contents
// of: the manifest's unhashed tables, or the tables whose checksums differed
// across major versions. Zero means the step-down came from somewhere else.
func unprovenTableCount(rep *Report) int {
	n := 0
	// The two sets are disjoint: a table whose digest was skipped has no digest
	// to mismatch, and a table that mismatched was hashed. A run can carry both
	// reasons, so the counts add.
	if rep.Manifest != nil {
		n += rep.Manifest.DigestSkipped
	}
	if rep.HasReason("verify.checksum_unverified") {
		for _, c := range rep.Verification.Checks {
			if c.ID == "verify.checksums" {
				n += len(c.Items)
			}
		}
	}
	return n
}

func firstFailure(rep *Report) *Reason {
	for i := range rep.Run.FailureReasons {
		if rep.Run.FailureReasons[i].Severity != SevWarn {
			return &rep.Run.FailureReasons[i]
		}
	}
	return nil
}

// dumpInspected reports whether the dump's own contents were read. A drill that
// stops at the target (no Docker, no server) never inspects the dump, and the
// page must say so rather than print zeroes as if they were facts.
func dumpInspected(rep *Report) bool {
	if rep.Dump.TOC == nil {
		return false
	}
	t := rep.Dump.TOC
	return rep.Dump.DumpedFromVersion != "" || rep.Dump.DumpedByVersion != "" ||
		t.Tables > 0 || t.Sequences > 0 || t.Indexes > 0 || t.Functions > 0 || len(t.Extensions) > 0
}

func dumpedFromLine(rep *Report) string {
	from := shortVersion(rep.Dump.DumpedFromVersion)
	by := shortVersion(rep.Dump.DumpedByVersion)
	switch {
	case from == "" && by == "":
		return "not recorded"
	case from == "":
		return "unknown (pg_dump " + by + ")"
	case by == "":
		return "PostgreSQL " + from
	default:
		return "PostgreSQL " + from + " (pg_dump " + by + ")"
	}
}

func expectedLine(rep *Report, dumpKnown bool) string {
	if !dumpKnown {
		return "not known: the drill stopped before the dump was inspected"
	}
	line := fmt.Sprintf("%d %s, %d %s", rep.Dump.Expected.Tables,
		plural(rep.Dump.Expected.Tables, "table", "tables"),
		rep.Dump.Expected.RowsTotal, plural(int(rep.Dump.Expected.RowsTotal), "row", "rows"))
	if rep.Dump.ExpectedSource != "" {
		line += " (from the " + rep.Dump.ExpectedSource + ")"
	}
	return line
}

// targetLine joins only the parts that exist, so a drill that never reached the
// target reads "not started" instead of a row of stray separators.
func targetLine(rep *Report) string {
	var parts []string
	for _, p := range []string{rep.Target.Engine, rep.Target.Image} {
		if p = strings.TrimSpace(p); p != "" {
			parts = append(parts, p)
		}
	}
	if ver := shortVersion(rep.Target.ServerVersion); ver != "" {
		parts = append(parts, "PostgreSQL "+ver)
	}
	if db := strings.TrimSpace(rep.Target.Database); db != "" {
		parts = append(parts, db)
	}
	if len(parts) == 0 {
		return "not started"
	}
	return strings.Join(parts, " \u00b7 ")
}

// countPhrase renders "1 table" and "3 tables" without the caller repeating the
// number and the noun separately.
func countPhrase(n int, one, many string) string {
	return fmt.Sprintf("%d %s", n, plural(n, one, many))
}

// startupText says what target.startup_ms means for this run. A drill that never
// reached the target has no startup to report, and "0 ms" would read as instant.
func startupText(rep *Report) string {
	if rep.Restore.Status == RestoreNotRun && rep.Target.StartupMS == 0 {
		return "not recorded"
	}
	return humanMS(rep.Target.StartupMS)
}

func statusClass(s string) string {
	switch s {
	case StatusPass:
		return "st-pass"
	case StatusFail:
		return "st-fail"
	case StatusWarn:
		return "st-warn"
	default:
		return "st-skip"
	}
}

func humanMS(ms int64) string {
	switch {
	case ms <= 0:
		return "0 ms"
	case ms < 1000:
		return fmt.Sprintf("%d ms", ms)
	case ms < 60000:
		return fmt.Sprintf("%.1f s", float64(ms)/1000)
	default:
		m := ms / 60000
		s := (ms % 60000) / 1000
		return fmt.Sprintf("%d m %d s", m, s)
	}
}

// humanBytes prints a size the way the number was measured: binary units, so
// the label says MiB rather than MB. The divisor is 1024 and stays 1024; only
// the word changed, which means every size this tool has ever printed keeps its
// number and finally carries a unit that means what it says.
func humanBytes(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(b)/float64(div), "KMGT"[exp])
}

func shortHash(s string) string {
	if len(s) > 16 {
		return s[:16] + "..."
	}
	return s
}

func valString(v any) string {
	switch x := v.(type) {
	case nil:
		return "-"
	case string:
		if x == "" {
			return "-"
		}
		return x
	case []string:
		if len(x) == 0 {
			return "-"
		}
		return strings.Join(x, ", ")
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return fmt.Sprint(v)
		}
		return string(b)
	}
}

// itemHead and itemRows render the per-object rows behind a failing check
// without the template having to know each item type.
func itemHead(items []any) []string {
	if len(items) == 0 {
		return nil
	}
	switch items[0].(type) {
	case RowCountItem:
		return []string{"table", "expected rows", "actual rows", "delta"}
	case SequenceItem:
		return []string{"sequence", "table", "dump says", "restored", "table max"}
	case ExtensionItem:
		return []string{"extension", "status"}
	case TableItem:
		return []string{"table", "status"}
	case ChecksumItem:
		return []string{"table", "expected sha256", "actual sha256", "rows"}
	}
	return nil
}

func itemRows(items []any) [][]string {
	var out [][]string
	for _, it := range items {
		switch x := it.(type) {
		case RowCountItem:
			out = append(out, []string{x.Table, fmt.Sprint(x.Expected), fmt.Sprint(x.Actual), fmt.Sprintf("%+d", x.Delta)})
		case SequenceItem:
			maxv := "-"
			if x.TableMax != nil {
				maxv = fmt.Sprint(*x.TableMax)
			}
			out = append(out, []string{x.Sequence, orDash(x.Table), fmt.Sprint(x.ExpectedLastValue), fmt.Sprint(x.ActualLastValue), maxv})
		case ExtensionItem:
			out = append(out, []string{x.Extension, x.Status})
		case TableItem:
			out = append(out, []string{x.Table, x.Status})
		case ChecksumItem:
			out = append(out, []string{x.Table, shortHash(x.Expected), shortHash(x.Actual), fmt.Sprint(x.Rows)})
		}
	}
	return out
}

const reportTemplate = `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>SpareKeyDB report {{.Rep.Run.ID}}</title>
<style>
:root{
  --bg:#07090d; --panel:#0c1017; --panel2:#0f151f;
  --line:#1a2230; --line2:#141c28; --line3:#26313f;
  --tx:#e9eef6; --tx2:#97a5b7; --tx3:#67768a; --tx4:#4f5f72;
  --green:#3fb950; --green2:#2ea043; --greenbg:#04150a; --greenline:#1d4a2b;
  --red:#f85149; --redbg:#170a0b; --redline:#4a1d1f;
  --amber:#d29922; --amberbg:#1a1408; --amberline:#4a3a12;
  --blue:#58a6ff; --bluebg:#08131f; --blueline:#1b3a56;
  --mono:ui-monospace,SFMono-Regular,'SF Mono',Menlo,Consolas,'Liberation Mono',monospace;
  --sans:system-ui,-apple-system,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;
}
*{box-sizing:border-box}
html{background:var(--bg)}
body{margin:0;background:var(--bg);color:var(--tx);font-family:var(--sans);font-size:15px;line-height:1.6;
     -webkit-font-smoothing:antialiased}
.wrap{max-width:1120px;margin:0 auto;padding:0 24px 52px}

/* top bar */
.bar{display:flex;align-items:baseline;gap:12px;padding:18px 0 16px;border-bottom:1px solid var(--line);
     font-family:var(--mono);font-size:12px;color:var(--tx3)}
.bar .brand{color:var(--tx);font-size:13px;font-weight:700;letter-spacing:.01em}
.bar .ver{color:var(--green)}
.bar .dot{color:var(--line3)}
.bar .right{margin-left:auto;display:flex;gap:10px;align-items:baseline}
.bar .right .k{color:var(--tx4)}
.bar .right .v{color:var(--tx2)}

/* hero */
.hero{display:grid;grid-template-columns:auto minmax(0,1fr);gap:26px;align-items:center;
      margin-top:26px;padding:24px 26px;background:var(--greenbg);border:1px solid var(--greenline);border-radius:6px}
.hero.fail{background:var(--redbg);border-color:var(--redline)}
.hero.error{background:var(--amberbg);border-color:var(--amberline)}
.hero.unverified{background:var(--bluebg);border-color:var(--blueline)}
.vcol{display:flex;flex-direction:column;gap:6px;padding-right:26px;border-right:1px solid #12341f}
.hero.fail .vcol{border-right-color:#3a1416}
.hero.error .vcol{border-right-color:#3a2c10}
.hero.unverified .vcol{border-right-color:#15304a}
.vbig{font-family:var(--mono);font-size:33px;font-weight:700;color:var(--green);letter-spacing:.08em;line-height:1}
.hero.fail .vbig{color:var(--red)}
.hero.error .vbig{color:var(--amber)}
.hero.unverified .vbig{color:var(--blue)}
.vmeta{font-family:var(--mono);font-size:11px;color:#5f8f6d;letter-spacing:.04em;white-space:nowrap}
.hero.fail .vmeta{color:#a86a6a}
.hero.error .vmeta{color:#a88a4f}
.hero.unverified .vmeta{color:#5f86a8}
h1{font-size:19.5px;font-weight:600;margin:0;letter-spacing:-.011em;line-height:1.4;color:var(--tx)}
.vsub{margin:7px 0 0;font-size:13.5px;color:#9fb2a8;line-height:1.55}
.hero.fail .vsub{color:#c9a9a9}
.hero.error .vsub{color:#c9b78f}
.hero.unverified .vsub{color:#a2b4c6}

/* stats */
.stats{display:grid;grid-template-columns:repeat(3,1fr);margin-top:16px;
       border:1px solid var(--line);border-radius:6px;background:var(--panel);overflow:hidden}
.stat{padding:15px 18px 16px;border-right:1px solid var(--line)}
.stat:last-child{border-right:none}
.stat .l{font-family:var(--mono);font-size:10px;letter-spacing:.16em;color:var(--tx3)}
.stat .n{display:flex;align-items:baseline;gap:4px;font-family:var(--mono);font-size:27px;font-weight:500;color:var(--tx);margin-top:5px;letter-spacing:-.015em;line-height:1.1}
.stat .n em{font-style:normal;font-size:14px;color:var(--tx2);letter-spacing:0}
.stat.pri .n{color:var(--green)}
.stat .d{font-size:11.5px;color:var(--tx3);margin-top:3px;line-height:1.4}

/* section head */
.sh{display:flex;align-items:baseline;gap:12px;margin:32px 0 12px}
.sh h2{font-family:var(--mono);font-size:11px;font-weight:700;letter-spacing:.2em;color:var(--tx2);margin:0;text-transform:uppercase}
.sh .n{font-family:var(--mono);font-size:11px;color:var(--tx4)}
.sh .ln{flex:1;height:1px;background:var(--line)}

/* key/value grid, used for the dump and the timing */
.dg{display:grid;grid-template-columns:196px minmax(0,1fr);
    border:1px solid var(--line);border-radius:6px;background:var(--panel);overflow:hidden}
.dg .k{padding:10px 16px;color:var(--tx3);font-size:12.5px;border-top:1px solid var(--line2)}
.dg .v{padding:10px 16px;font-family:var(--mono);font-size:12.5px;color:#cfdbe8;border-top:1px solid var(--line2);word-break:break-word}
.dg .k:nth-child(1),.dg .k:nth-child(2){border-top:none}
.dg .v .dim{color:var(--tx4)}
.dg .v .sep{color:var(--tx4);padding:0 2px}
.dg .v.hash{word-break:break-all}
.dg .k.tot,.dg .v.tot{color:var(--tx);border-top:1px solid var(--line3);font-weight:600}
.dg .v .hint{color:var(--tx4);font-family:var(--sans);font-size:11.5px;margin-left:8px}
.dg.timing{grid-template-columns:196px minmax(0,1fr)}

/* reasons */
.why{display:grid;gap:10px}
.reason{border:1px solid var(--line);border-left:3px solid var(--amber);border-radius:4px;padding:12px 16px;background:var(--panel)}
.reason.fail{border-left-color:var(--red)}
.reason .code{font-family:var(--mono);font-size:11px;color:var(--tx3);letter-spacing:.04em}
.reason .msg{font-weight:600;margin:3px 0 0;font-size:13.5px}
.reason .detail{font-size:12.5px;color:var(--tx2);white-space:pre-wrap;margin-top:2px}

/* checks table */
.tbl{border:1px solid var(--line);border-radius:6px;background:var(--panel);overflow:hidden}
table{width:100%;border-collapse:collapse}
thead th{font-family:var(--mono);font-size:10px;letter-spacing:.16em;color:var(--tx3);text-align:left;
         font-weight:400;padding:11px 16px;background:var(--panel2);border-bottom:1px solid var(--line);white-space:nowrap}
thead th.t{text-align:right}
tbody td{padding:13px 14px;border-top:1px solid var(--line2);vertical-align:top}
tbody tr:first-child td{border-top:none}
td.stw{width:100px}
td.exw{width:252px}
td.acw{width:252px}
td.tmw{width:74px}
.tag{display:inline-block;font-family:var(--mono);font-size:10px;font-weight:700;letter-spacing:.13em;
     padding:3px 7px 3px 8px;border-radius:3px;border:1px solid}
.tag.p{color:var(--green);border-color:var(--greenline);background:var(--greenbg)}
.tag.w{color:var(--amber);border-color:var(--amberline);background:var(--amberbg)}
.tag.f{color:var(--red);border-color:var(--redline);background:var(--redbg)}
.tag.s{color:var(--tx3);border-color:var(--line3);background:var(--panel2)}
.ck{font-size:13.5px;color:var(--tx);line-height:1.45}
.ck .r{font-size:12px;color:#8b98a9;margin-top:3px;line-height:1.5}
td.ex,td.ac{font-family:var(--mono);font-size:11px;color:#a9b8c9;line-height:1.6;overflow-wrap:anywhere}
td.ac{color:#cfdbe8}
.nw{white-space:nowrap}
td.tm{font-family:var(--mono);font-size:11.5px;color:var(--tx2);text-align:right;white-space:nowrap}
tr.warn td:first-child{box-shadow:inset 2px 0 0 var(--amber)}
tr.fail td:first-child{box-shadow:inset 2px 0 0 var(--red)}
details summary{cursor:pointer;color:var(--tx3);font-size:11.5px;margin-top:6px}
.inner{margin-top:8px;border:1px solid var(--line);border-radius:4px;overflow:hidden}
.inner table{font-size:11.5px}
.inner thead th{padding:6px 10px;font-size:9px}
.inner tbody td{padding:6px 10px;border-top:1px solid var(--line2);font-family:var(--mono);color:#a9b8c9;overflow-wrap:anywhere}
.err-ignored{opacity:.55}

/* notes */
.notes{margin:0;padding:0;list-style:none}
.notes li{display:grid;grid-template-columns:14px minmax(0,1fr);gap:10px;padding:3px 0;
          font-size:12.5px;color:var(--tx2);line-height:1.55}
.notes li b{font-family:var(--mono);font-weight:400;color:var(--tx4)}
.notes code{font-family:var(--mono);font-size:11.5px;color:#a9b8c9;background:#0f151f;border:1px solid var(--line2);
            border-radius:3px;padding:1px 4px}

/* footer */
.foot{margin-top:34px;border-top:1px solid var(--line);padding-top:16px}
.meta{font-family:var(--mono);font-size:11.5px;color:var(--tx3);display:flex;flex-wrap:wrap;gap:4px 14px}
.meta .v{color:var(--tx2)}
.meta .g{color:var(--green2)}
.cmd{margin-top:12px;background:var(--panel2);border:1px solid var(--line);border-radius:4px;
     padding:11px 14px;font-family:var(--mono);font-size:11.5px;line-height:1.7;color:#cfdbe8;
     white-space:pre-wrap;overflow-wrap:normal;word-break:normal;hyphens:none}
.cmd .p{color:var(--green);user-select:none}
.gen{margin-top:13px;font-size:11.5px;color:var(--tx4)}

@media (max-width:760px){
  .wrap{padding:0 16px 40px}
  .bar{padding:15px 0 13px;font-size:10.5px;flex-wrap:wrap;gap:3px 10px}
  .bar .brand{font-size:11.5px}
  .bar .right{margin-left:0;width:100%;font-size:10px}
  .hero{grid-template-columns:1fr;gap:14px;padding:18px 16px;margin-top:18px}
  .vcol{flex-direction:row;align-items:baseline;gap:10px;padding:0 0 12px;border-right:none;border-bottom:1px solid #12341f}
  .vbig{font-size:26px}
  .vmeta{font-size:10px;white-space:normal}
  h1{font-size:15.5px;line-height:1.4}
  .vsub{font-size:12px;margin-top:5px}
  .stats{grid-template-columns:1fr;margin-top:12px}
  .stat{display:grid;grid-template-columns:auto 1fr;grid-template-areas:"l n" "l d";column-gap:14px;
        align-items:baseline;padding:12px 14px;border-right:none;border-top:1px solid var(--line)}
  .stat:first-child{border-top:none}
  .stat .l{grid-area:l;font-size:9.5px;letter-spacing:.13em;padding-top:3px}
  .stat .n{grid-area:n;font-size:21px;margin:0}
  .stat .d{grid-area:d;font-size:10.5px;margin:0}
  .sh{margin:24px 0 10px}
  .dg{grid-template-columns:1fr}
  .dg .k{padding:9px 13px 0;border-top:1px solid var(--line2);font-size:10.5px;letter-spacing:.06em;text-transform:uppercase;color:var(--tx4)}
  .dg .v{padding:1px 13px 9px;font-size:11px;border-top:none}
  .dg .k:nth-child(1){border-top:none}
  .dg .v .hint{display:block;margin-left:0}
  .tbl{border-radius:5px}
  table,tbody,tr,td{display:block;width:auto}
  thead{display:none}
  tbody tr{padding:13px 13px 14px;border-top:1px solid var(--line2);position:relative;
        display:grid;grid-template-columns:minmax(0,1fr) minmax(0,1fr);column-gap:12px}
  tbody tr:first-child{border-top:none}
  tr.warn{box-shadow:inset 2px 0 0 var(--amber)}
  tr.fail{box-shadow:inset 2px 0 0 var(--red)}
  tbody td{border:none;padding:0;width:auto}
  td.stw{grid-column:1 / -1;padding-right:80px;margin-bottom:5px}
  td.ck{grid-column:1 / -1}
  td.tm{position:absolute;top:13px;right:13px;font-size:11px}
  td.exw,td.acw{width:auto;min-width:0;margin-top:7px;font-size:10.5px;line-height:1.5;overflow-wrap:anywhere}
  td.exw::before,td.acw::before{display:block;font-family:var(--mono);font-size:9px;letter-spacing:.14em;
        color:var(--tx4);margin-bottom:1px}
  td.exw::before{content:"EXPECTED"}
  td.acw::before{content:"ACTUAL"}
  .ck{font-size:13px}
  .ck .r{font-size:11.5px}
  .notes li{font-size:11.5px}
  .cmd{font-size:10.5px;padding:10px 11px;line-height:1.65}
  .meta{font-size:10.5px;gap:3px 10px}
}

@media print{
  body{background:#fff;color:#111}
  .hero,.stats,.dg,.tbl,.reason{border-color:#999;background:#fff}
  .hero *,.stats *,.dg *,.tbl *{color:#111 !important}
  .vbig{color:#111 !important}
  .tag{border-color:#666}
  .dg,.tbl,.reason,.hero,.stats{break-inside:avoid}
  details{display:block}
  details summary{display:none}
  .cmd{background:#f4f4f4;border-color:#bbb;white-space:pre-wrap}
}
</style>
</head>
<body>
<div class="wrap">

  <div class="bar">
    <span class="brand">sparekeydb</span><span class="ver">{{.Rep.Environment.ToolVersion}}</span>
    <span class="dot">/</span><span>report</span>
    <span class="right"><span><span class="k">run</span> <span class="v">{{.Rep.Run.ID}}</span></span><span><span class="k">started</span> <span class="v">{{.Rep.Run.StartedAt}}</span></span></span>
  </div>

  <div class="hero {{.ResultClass}}">
    <div class="vcol">
      <div class="vbig">{{.ResultLabel}}</div>
      <div class="vmeta">{{.CheckLine}}</div>
    </div>
    <div>
      <h1>{{.Headline}}</h1>
      <p class="vsub">{{.Subline}}</p>
      {{if .Unverified}}{{if eq .CompletenessAdvice "mismatch"}}<p class="vsub">The manifest was supplied, but the comparisons above did not match it, so nothing here proves the dump was complete.</p>{{else if eq .CompletenessAdvice "not_run"}}<p class="vsub">The manifest was supplied, but no comparison could be made against it, so nothing here proves the dump was complete.</p>{{else if eq .CompletenessAdvice "no_manifest"}}<p class="vsub">To prove completeness, run <span class="nw">sparekeydb capture</span> on the source before pg_dump, then pass the file with <span class="nw">--manifest</span>.</p>{{end}}{{end}}
    </div>
  </div>

  <div class="stats">
    <div class="stat pri"><div class="l">RESTORE</div><div class="n">{{.RestoreNum}}<em>{{.RestoreUnit}}</em></div><div class="d">pg_restore, on its own</div></div>
    <div class="stat"><div class="l">VERIFICATION</div><div class="n">{{.VerifyNum}}<em>{{.VerifyUnit}}</em></div><div class="d">all checks, after the restore</div></div>
    <div class="stat"><div class="l">TOTAL</div><div class="n">{{.TotalNum}}<em>{{.TotalUnit}}</em></div><div class="d">every phase below, added up</div></div>
  </div>

  {{if .Rep.Run.FailureReasons}}
  <div class="sh"><h2>Why</h2><span class="ln"></span></div>
  <div class="why">
    {{range .Rep.Run.FailureReasons}}
    <div class="reason {{if ne .Severity "warn"}}fail{{end}}">
      <div class="code">{{.Code}}{{if .Check}} &middot; {{.Check}}{{end}}{{if eq .Severity "warn"}} &middot; warning{{end}}</div>
      <div class="msg">{{.Message}}</div>
      {{if .Detail}}<div class="detail">{{.Detail}}</div>{{end}}
    </div>
    {{end}}
  </div>
  {{end}}

  <div class="sh"><h2>The dump</h2><span class="ln"></span></div>
  <div class="dg">
    <div class="k">file</div><div class="v">{{.Rep.Dump.Path}}</div>
    <div class="k">size</div><div class="v">{{.SizeHuman}}</div>
    <div class="k">sha256</div><div class="v hash">{{if .Rep.Dump.SHA256}}{{.Rep.Dump.SHA256}}{{else}}<span class="dim">not read</span>{{end}}</div>
    <div class="k">format</div><div class="v">{{if .Rep.Dump.Format}}{{.Rep.Dump.Format}}{{if .Rep.Dump.Compression}}, {{.Rep.Dump.Compression}}{{end}}{{else}}<span class="dim">not read</span>{{end}}</div>
    {{if .DumpKnown}}
    <div class="k">dumped from</div><div class="v">{{.DumpedFrom}}</div>
    <div class="k">taken</div><div class="v">{{if .Rep.Dump.DumpDate}}{{.Rep.Dump.DumpDate}}{{else}}<span class="dim">not recorded</span>{{end}}</div>
    <div class="k">contains</div><div class="v">{{count .Rep.Dump.TOC.Tables "table" "tables"}}<span class="sep">&middot;</span>{{count .Rep.Dump.TOC.Sequences "sequence" "sequences"}}<span class="sep">&middot;</span>{{count .Rep.Dump.TOC.Indexes "index" "indexes"}}<span class="sep">&middot;</span>{{count .Rep.Dump.TOC.Functions "function" "functions"}}{{if .Rep.Dump.TOC.Extensions}}<span class="sep">&middot;</span>extensions {{val .Rep.Dump.TOC.Extensions}}{{end}}</div>
    {{else}}
    <div class="k">contents</div><div class="v"><span class="dim">not read: the drill stopped before the dump was inspected</span></div>
    {{end}}
    <div class="k">compared against</div><div class="v">{{if not .DumpKnown}}<span class="dim">not compared: the drill stopped before verification</span>{{else if .Rep.Manifest}}manifest <span class="nw">{{.Rep.Manifest.Path}}</span>, captured {{.Rep.Manifest.CapturedAt}} on {{.Rep.Manifest.Database}}{{if .Rep.Manifest.HasDigests}}, with data digests{{end}}{{else}}the dump's own contents <span class="dim">(no manifest, so completeness is unverified)</span>{{end}}</div>
    <div class="k">should land</div><div class="v">{{.ExpectedLine}}</div>
    <div class="k">restored into</div><div class="v">{{.TargetLine}}</div>
  </div>

  <div class="sh"><h2>Time</h2><span class="ln"></span></div>
  <div class="dg timing">
    {{range .TimeRows}}
    <div class="k{{if .Total}} tot{{end}}">{{.Label}}</div><div class="v{{if .Total}} tot{{end}}">{{.Value}}<span class="hint">{{.Hint}}</span></div>
    {{end}}
  </div>

  <div class="sh"><h2>Checks</h2><span class="n">{{len .Rep.Verification.Checks}}</span><span class="ln"></span></div>
  <div class="tbl">
    <table>
      <thead><tr><th class="stw">Status</th><th>Check</th><th class="exw">Expected</th><th class="acw">Actual</th><th class="tmw t">Time</th></tr></thead>
      <tbody>
      {{range .Rep.Verification.Checks}}
        <tr class="{{if eq .Status "warn"}}warn{{else if eq .Status "fail"}}fail{{end}}">
          <td class="stw"><span class="tag {{if eq .Status "pass"}}p{{else if eq .Status "warn"}}w{{else if eq .Status "fail"}}f{{else}}s{{end}}">{{if eq .Status "skip"}}SKIP{{else}}{{.Status}}{{end}}</span></td>
          <td class="ck">{{.Title}}{{if .Detail}}<div class="r">{{.Detail}}</div>{{end}}
            {{if .Items}}
            <details>
              <summary>{{count (len .Items) "item" "items"}}</summary>
              <div class="inner">
                <table>
                  <thead><tr>{{range itemHead .Items}}<th>{{.}}</th>{{end}}</tr></thead>
                  <tbody>{{range itemRows .Items}}<tr>{{range .}}<td>{{.}}</td>{{end}}</tr>{{end}}</tbody>
                </table>
              </div>
            </details>
            {{end}}
          </td>
          <td class="ex exw">{{val .Expected}}</td>
          <td class="ac acw">{{val .Actual}}</td>
          <td class="tm tmw">{{humanMS .DurationMS}}</td>
        </tr>
      {{end}}
      </tbody>
    </table>
  </div>

  {{if .HasErrors}}
  <div class="sh"><h2>Restore output</h2><span class="n">{{len .Rep.Restore.Errors}}</span><span class="ln"></span></div>
  <div class="tbl">
    <table>
      <thead><tr><th class="stw">Line</th><th>Error</th><th class="acw">Object</th></tr></thead>
      <tbody>
      {{range .Rep.Restore.Errors}}
        <tr class="{{if .Ignored}}err-ignored{{end}}">
          <td class="stw tm">{{.LineNo}}</td>
          <td class="ck">{{.Message}}{{if .Ignored}} <span class="tag w">ignored</span>{{end}}</td>
          <td class="ac acw">{{val .Object}}</td>
        </tr>
      {{end}}
      </tbody>
    </table>
  </div>
  {{end}}

  {{if .Rep.Notes}}
  <div class="sh"><h2>Notes</h2><span class="ln"></span></div>
  <ul class="notes">{{range .Rep.Notes}}<li><b>#</b><span>{{.}}</span></li>{{end}}</ul>
  {{end}}

  <div class="foot">
    <div class="meta">
      <span>SpareKeyDB <span class="g">{{.Rep.Environment.ToolVersion}}</span></span>
      <span>run <span class="v">{{.Rep.Run.ID}}</span></span>
      <span>started {{.Rep.Run.StartedAt}}</span>
      <span>restore status <span class="v">{{.RestoreState}}</span></span>
    </div>
    <div class="cmd"><span class="p">$ </span>{{range $i, $a := .Rep.Restore.Command}}{{if $i}} {{end}}{{$a}}{{end}}</div>
    <div class="gen">Generated locally by SpareKeyDB. No data left this machine.</div>
  </div>
</div>
<script type="application/json" id="sparekeydb-report">{{.EmbeddedJSON}}</script>
</body>
</html>
`
