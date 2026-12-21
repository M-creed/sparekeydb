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
	RestoreMS    string
	VerifyMS     string
	TotalMS      string
	StartupMS    string
	SizeHuman    string
	RestoreState string
	DumpedFrom   string
	ExpectedLine string
	TargetLine   string
	DumpKnown    bool
	Unverified   bool
	HasErrors    bool
	Warnings     int
}

// RenderHTML produces the one self-contained page. No external CSS, fonts,
// scripts or images: it opens offline and nothing leaves the machine.
func RenderHTML(rep *Report) (string, error) {
	b, err := json.Marshal(rep)
	if err != nil {
		return "", err
	}
	safe := strings.NewReplacer("<", `\u003c`, ">", `\u003e`, "&", `\u0026`, "\u2028", `\u2028`, "\u2029", `\u2029`).Replace(string(b))

	v := &htmlView{
		Rep:          rep,
		EmbeddedJSON: template.JS(safe),
		RestoreMS:    humanMS(rep.Timing.RestoreMS),
		VerifyMS:     humanMS(rep.Timing.VerifyMS),
		TotalMS:      humanMS(rep.Timing.TotalMS),
		StartupMS:    startupText(rep),
		SizeHuman:    humanBytes(rep.Dump.SizeBytes),
		Warnings:     rep.Restore.WarningsTotal,
	}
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
			fileName, v.RestoreMS, len(skipped), plural(len(skipped), "check", "checks"))
	case rep.Run.Result == ResultPassUnverified:
		v.Headline = fmt.Sprintf("%s restored in %s, but completeness is unverified", fileName, v.RestoreMS)
	default:
		v.Headline = fmt.Sprintf("%s restored in %s and matched the manifest", fileName, v.RestoreMS)
	}
	completeness := "completeness verified against the manifest"
	if rep.Run.Completeness != CompletenessVerified {
		completeness = "completeness unverified (no manifest)"
	}
	v.Subline = fmt.Sprintf("%d %s, %d %s expected, restore %s, verification %s, %s",
		rep.Dump.Expected.Tables, plural(rep.Dump.Expected.Tables, "table", "tables"),
		rep.Dump.Expected.RowsTotal, plural(int(rep.Dump.Expected.RowsTotal), "row", "rows"),
		v.RestoreMS, v.VerifyMS, completeness)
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

// firstFailure is the first reason that is not a warning. A warning is worth
// printing, but it is not why the run did not pass, so it never becomes the
// headline.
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
	return fmt.Sprintf("%.1f %cB", float64(b)/float64(div), "KMGT"[exp])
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
  --bg:#0d1117; --surface:#161b22; --surface2:#1c2330; --line:#2a3242;
  --ink:#e6edf3; --muted:#8b98a9;
  --pass:#3fb950; --pass-bg:#0f2c1a; --fail:#f85149; --fail-bg:#33151a;
  --warn:#d29922; --warn-bg:#33270e; --accent:#58a6ff; --unverified-bg:#12283d;
  --skip:#8b98a9; --skip-bg:#1c2330;
}
*{box-sizing:border-box}
body{margin:0;background:var(--bg);color:var(--ink);font:15px/1.5 -apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,Helvetica,Arial,sans-serif}
.wrap{max-width:880px;margin:0 auto;padding:24px 16px 40px}
code,.mono{font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;font-size:13px}
h2{font-size:15px;text-transform:uppercase;letter-spacing:1.2px;color:var(--muted);margin:28px 0 12px}
.banner{border-radius:14px;padding:28px 28px 22px;margin-bottom:18px;border:1px solid var(--line)}
.banner .verdict{font-size:44px;font-weight:800;letter-spacing:.5px;line-height:1.1}
.banner .headline{font-size:17px;font-weight:600;margin:10px 0 4px;line-height:1.4}
.banner .sub{color:var(--muted);font-size:14px}
.banner.pass{background:var(--pass-bg);border-color:var(--pass)}
.banner.pass .verdict{color:var(--pass)}
.banner.fail{background:var(--fail-bg);border-color:var(--fail)}
.banner.fail .verdict{color:var(--fail)}
.banner.error{background:var(--warn-bg);border-color:var(--warn)}
.banner.error .verdict{color:var(--warn)}
.banner.unverified{background:var(--unverified-bg);border-color:var(--accent)}
.banner.unverified .verdict{color:var(--accent)}
.reasons{margin:0}
.reason{border:1px solid var(--line);border-left:3px solid var(--fail);border-radius:10px;padding:12px 14px;margin-bottom:10px;background:var(--surface)}
.reason.error{border-left-color:var(--warn)}
.reason.warn{border-left-color:var(--warn)}
.reason .code{font-family:ui-monospace,monospace;font-size:12px;color:var(--muted)}
.reason .msg{font-weight:600;margin:2px 0}
.reason .detail{font-size:13px;color:var(--muted);white-space:pre-wrap}
.timing{display:flex;gap:14px;flex-wrap:wrap}
.tcard{flex:1 1 180px;border:1px solid var(--line);border-radius:12px;padding:16px;background:var(--surface2);text-align:center}
.tcard .n{font-size:30px;font-weight:700;letter-spacing:-.02em}
.tcard .l{font-size:12px;color:var(--muted);text-transform:uppercase;letter-spacing:1px}
.tcard.primary{border-color:var(--accent)}
.tcard.primary .n{font-size:40px;color:var(--accent)}
table{width:100%;border-collapse:collapse;font-size:14px;background:var(--surface);border:1px solid var(--line);border-radius:12px;overflow:hidden}
th{text-align:left;font-weight:600;color:var(--muted);font-size:12px;text-transform:uppercase;letter-spacing:.06em;padding:10px 12px;border-bottom:1px solid var(--line)}
td{padding:10px 12px;border-bottom:1px solid var(--line);vertical-align:top}
tr:last-child td{border-bottom:none}
.grid{display:grid;grid-template-columns:190px 1fr;gap:0;border:1px solid var(--line);border-radius:12px;overflow:hidden;background:var(--surface)}
.grid .k{padding:10px 14px;background:var(--surface2);color:var(--muted);font-size:13px;border-bottom:1px solid var(--line)}
.grid .v{padding:10px 14px;border-bottom:1px solid var(--line);word-break:break-word}
.grid .k:last-of-type,.grid .v:last-of-type{border-bottom:none}
.chip{display:inline-block;font-size:11px;font-weight:700;letter-spacing:.05em;padding:2px 9px;border-radius:999px;text-transform:uppercase}
.st-pass{background:var(--pass-bg);color:var(--pass)}
.st-fail{background:var(--fail-bg);color:var(--fail)}
.st-warn{background:var(--warn-bg);color:var(--warn)}
.st-skip{background:var(--skip-bg);color:var(--skip)}
details summary{cursor:pointer;color:var(--muted);font-size:12.5px;margin-top:6px}
.inner{margin-top:8px;border:1px solid var(--line);border-radius:8px;overflow:hidden}
.muted{color:var(--muted)}
.foot{margin-top:36px;padding-top:14px;border-top:1px solid var(--line);font-size:12.5px;color:var(--muted)}
.foot .cmd{font-family:ui-monospace,monospace;font-size:12px;background:var(--surface2);padding:8px 10px;border-radius:8px;margin-top:8px;white-space:pre-wrap;word-break:break-all}
.err-ignored{opacity:.55}
.notes{margin:0;padding-left:18px;font-size:13.5px;color:var(--muted)}
@media print{.banner{-webkit-print-color-adjust:exact;print-color-adjust:exact}details{display:block}}
</style>
</head>
<body>
<div class="wrap">

  <div class="banner {{.ResultClass}}">
    <div class="verdict">{{.ResultLabel}}</div>
    <p class="headline">{{.Headline}}</p>
    <div class="sub">{{.Subline}}</div>
    {{if .Unverified}}<div class="sub" style="margin-top:8px">To prove completeness, run <span class="mono">sparekeydb capture</span> on the source before pg_dump, then pass the file with <span class="mono">--manifest</span>.</div>{{end}}
  </div>

  {{if .Rep.Run.FailureReasons}}
  <h2>Why</h2>
  <div class="reasons">
    {{range .Rep.Run.FailureReasons}}
    <div class="reason {{if eq .Severity "error"}}error{{else if eq .Severity "warn"}}warn{{end}}">
      <div class="code">{{.Code}}{{if .Check}} &middot; {{.Check}}{{end}}{{if eq .Severity "warn"}} &middot; warning{{end}}</div>
      <div class="msg">{{.Message}}</div>
      {{if .Detail}}<div class="detail">{{.Detail}}</div>{{end}}
    </div>
    {{end}}
  </div>
  {{end}}

  <h2>Timing</h2>
  <div class="timing">
    <div class="tcard primary"><div class="n">{{.RestoreMS}}</div><div class="l">restore</div><div class="muted" style="font-size:12px">pg_restore, on its own</div></div>
    <div class="tcard"><div class="n">{{.VerifyMS}}</div><div class="l">verification</div><div class="muted" style="font-size:12px">all checks, after the restore</div></div>
    <div class="tcard"><div class="n">{{.TotalMS}}</div><div class="l">total</div><div class="muted" style="font-size:12px">target startup {{.StartupMS}}</div></div>
  </div>

  <h2>The dump</h2>
  <div class="grid">
    <div class="k">file</div><div class="v mono">{{.Rep.Dump.Path}}</div>
    <div class="k">size</div><div class="v">{{.SizeHuman}}</div>
    <div class="k">sha256</div><div class="v mono" title="{{.Rep.Dump.SHA256}}">{{shortHash .Rep.Dump.SHA256}}</div>
    <div class="k">format</div><div class="v">{{if .Rep.Dump.Format}}{{.Rep.Dump.Format}}{{if .Rep.Dump.Compression}}, {{.Rep.Dump.Compression}}{{end}}{{else}}<span class="muted">not read</span>{{end}}</div>
    {{if .DumpKnown}}
    <div class="k">dumped from</div><div class="v">{{.DumpedFrom}}</div>
    <div class="k">taken</div><div class="v">{{if .Rep.Dump.DumpDate}}{{.Rep.Dump.DumpDate}}{{else}}<span class="muted">not recorded</span>{{end}}</div>
    <div class="k">contains</div><div class="v">{{count .Rep.Dump.TOC.Tables "table" "tables"}} &middot; {{count .Rep.Dump.TOC.Sequences "sequence" "sequences"}} &middot; {{count .Rep.Dump.TOC.Indexes "index" "indexes"}} &middot; {{count .Rep.Dump.TOC.Functions "function" "functions"}}{{if .Rep.Dump.TOC.Extensions}} &middot; extensions {{val .Rep.Dump.TOC.Extensions}}{{end}}</div>
    {{else}}
    <div class="k">contents</div><div class="v muted">not read: the drill stopped before the dump was inspected</div>
    {{end}}
    <div class="k">compared against</div><div class="v">{{if not .DumpKnown}}<span class="muted">not compared: the drill stopped before verification</span>{{else if .Rep.Manifest}}manifest <span class="mono">{{.Rep.Manifest.Path}}</span>, captured {{.Rep.Manifest.CapturedAt}} on {{.Rep.Manifest.Database}}{{if .Rep.Manifest.HasDigests}}, with data digests{{end}}{{else}}the dump's own contents <span class="muted">(no manifest, so completeness is unverified)</span>{{end}}</div>
    <div class="k">should land</div><div class="v">{{.ExpectedLine}}</div>
    <div class="k">restored into</div><div class="v">{{.TargetLine}}</div>
  </div>

  <h2>Checks</h2>
  <table>
    <thead><tr><th style="width:90px">status</th><th>check</th><th style="width:130px">expected</th><th style="width:130px">actual</th><th style="width:70px">time</th></tr></thead>
    <tbody>
    {{range .Rep.Verification.Checks}}
      <tr>
        <td><span class="chip {{statusClass .Status}}">{{.Status}}</span></td>
        <td><div>{{.Title}}</div>{{if .Detail}}<div class="muted" style="font-size:12.5px">{{.Detail}}</div>{{end}}
          {{if .Items}}
          <details>
            <summary>{{count (len .Items) "item" "items"}}</summary>
            <div class="inner">
              <table>
                <thead><tr>{{range itemHead .Items}}<th>{{.}}</th>{{end}}</tr></thead>
                <tbody>{{range itemRows .Items}}<tr>{{range .}}<td class="mono">{{.}}</td>{{end}}</tr>{{end}}</tbody>
              </table>
            </div>
          </details>
          {{end}}
        </td>
        <td class="mono">{{val .Expected}}</td>
        <td class="mono">{{val .Actual}}</td>
        <td class="mono">{{humanMS .DurationMS}}</td>
      </tr>
    {{end}}
    </tbody>
  </table>

  {{if .HasErrors}}
  <h2>Restore output</h2>
  <table>
    <thead><tr><th style="width:60px">line</th><th>error</th><th style="width:220px">object</th></tr></thead>
    <tbody>
    {{range .Rep.Restore.Errors}}
      <tr class="{{if .Ignored}}err-ignored{{end}}">
        <td class="mono muted">{{.LineNo}}</td>
        <td class="mono">{{.Message}}{{if .Ignored}} <span class="chip st-warn">ignored</span>{{end}}</td>
        <td class="mono muted">{{val .Object}}</td>
      </tr>
    {{end}}
    </tbody>
  </table>
  {{end}}

  {{if .Rep.Notes}}
  <h2>Notes</h2>
  <ul class="notes">{{range .Rep.Notes}}<li>{{.}}</li>{{end}}</ul>
  {{end}}

  <div class="foot">
    <div>SpareKeyDB {{.Rep.Environment.ToolVersion}} &middot; run <span class="mono">{{.Rep.Run.ID}}</span> &middot; started {{.Rep.Run.StartedAt}} &middot; restore status <span class="mono">{{.RestoreState}}</span>{{if .Warnings}} &middot; {{.Warnings}} warning(s){{end}}</div>
    <div class="cmd">{{range $i, $a := .Rep.Restore.Command}}{{if $i}} {{end}}{{$a}}{{end}}</div>
    <div style="margin-top:10px">Generated locally by SpareKeyDB. No data left this machine.</div>
  </div>
</div>
<script type="application/json" id="sparekeydb-report">{{.EmbeddedJSON}}</script>
</body>
</html>
`
