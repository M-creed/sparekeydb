// SpareKeyDB proves that a PostgreSQL backup restores, and that it held
// everything the source database had.
//
// Two commands do the work:
//
//	capture  reads the source database before pg_dump and writes a manifest
//	run      restores the dump and checks it against that manifest
//
// The split exists because pg_restore carries on after errors, and because a
// dump that is missing data still restores cleanly and still matches its own
// contents. Only counts taken on the source can prove a dump is complete.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"sparekeydb/internal/core"
)

const usage = `SpareKeyDB - prove that a PostgreSQL backup restores, and that it is complete.

Usage:
  sparekeydb capture --dsn DSN --out FILE [options]
  sparekeydb run --dump FILE [--manifest FILE] [options]
  sparekeydb version

capture options (run before pg_dump, against the source database):
  --dsn DSN               source database, postgres://user:pass@host:port/db
  --out FILE              where to write the manifest
  --digests               also hash each table's data (slower, stronger)
  --digest-tables LIST    comma separated tables to hash
  --digest-max-bytes N    skip hashing tables bigger than this (default 512 MiB)
  --quiet                 print only the one-line summary

run options:
  --dump PATH             dump to test (custom, tar, directory or plain SQL)
  --manifest PATH         manifest from capture; without it completeness is unverified
  --require-manifest      treat a missing manifest as a failure
  --target docker|local   where to restore (default docker)
  --image TAG             Postgres image for the docker target (default postgres:16)
  --dsn DSN               server for the local target
  --json PATH             JSON report path (default ./sparekeydb-<run>.json)
  --html PATH             HTML report path (default next to the JSON)
  --ignore-error REGEX    treat a restore error matching this as expected (repeatable)
  --checksum-tables LIST  comma separated tables to checksum
  --no-checksum           skip data checksums
  --jobs N                pg_restore --jobs, 1 to 8 (default 1)
  --timeout DURATION      whole drill timeout, as 15m or 90s (default 15m)
  --keep-container        leave the container running for inspection (docker target only)
  --preserve-owner        restore ownership and ACLs instead of --no-owner --no-acl
  --expect-database NAME  fail unless the dump records this database name
  --quiet                 only print the verdict

Exit status:
  0  pass: the restore worked and a manifest proved the dump was complete
  1  fail: the backup, the dump or the restore is not sound
  2  error: the drill could not be run (no Docker, unreadable file, bad manifest)
  3  restored, but not proven: no manifest was supplied, or a check the verdict rests on could not run
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	switch os.Args[1] {
	case "run":
		os.Exit(cmdRun(os.Args[2:]))
	case "capture":
		os.Exit(cmdCapture(os.Args[2:]))
	case "manifest":
		// the command was called manifest before completeness became a verdict
		fmt.Fprintln(os.Stderr, "sparekeydb: manifest is now called capture")
		os.Exit(cmdCapture(os.Args[2:]))
	case "version", "--version", "-v":
		fmt.Printf("sparekeydb %s (schema %s)\n", core.ToolVersion, core.SchemaVersion)
	case "help", "--help", "-h":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", os.Args[1], usage)
		os.Exit(2)
	}
}

type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error {
	*s = append(*s, v)
	return nil
}

func splitList(v string) []string {
	var out []string
	for _, part := range strings.Split(v, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

func cmdCapture(args []string) int {
	fs := flag.NewFlagSet("capture", flag.ExitOnError)
	var (
		dsn       = fs.String("dsn", "", "source database")
		out       = fs.String("out", "sparekeydb-manifest.json", "where to write the manifest")
		digests   = fs.Bool("digests", false, "also hash each table's data")
		digTables = fs.String("digest-tables", "", "comma separated tables to hash")
		digMax    = fs.Int64("digest-max-bytes", 0, "skip hashing tables bigger than this")
		quiet     = fs.Bool("quiet", false, "only print the summary")
	)
	fs.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	_ = fs.Parse(args)

	if *dsn == "" {
		fmt.Fprintln(os.Stderr, "sparekeydb capture: --dsn is required")
		return 2
	}
	// --digest-tables names the tables to hash; without --digests it used to be
	// read and then ignored, which looks exactly like a manifest that hashed
	// them. It implies --digests, and the log says so.
	if strings.TrimSpace(*digTables) != "" && !*digests {
		*digests = true
		logfFor(quiet)("--digest-tables implies --digests, so only the tables it names are hashed")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Hour)
	defer cancel()

	logf := logfFor(quiet)

	m, err := core.Capture(ctx, *dsn, core.CaptureOptions{
		Digests:        *digests,
		DigestTables:   splitList(*digTables),
		DigestMaxBytes: *digMax,
		Logf:           logf,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "sparekeydb capture: %v\n", err)
		return 2
	}
	if err := m.Save(*out); err != nil {
		fmt.Fprintf(os.Stderr, "sparekeydb capture: %v\n", err)
		return 2
	}
	fmt.Printf("captured %s -> %s\n", m.Summary(), *out)
	return 0
}

func cmdRun(args []string) int {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	var (
		dump     = fs.String("dump", "", "dump to test")
		manifest = fs.String("manifest", "", "manifest from capture")
		require  = fs.Bool("require-manifest", false, "treat a missing manifest as a failure")
		target   = fs.String("target", "docker", "docker or local")
		image    = fs.String("image", "postgres:16", "Postgres image")
		dsn      = fs.String("dsn", "", "server for the local target")
		jsonOut  = fs.String("json", "", "JSON report path")
		htmlOut  = fs.String("html", "", "HTML report path")
		checksum = fs.String("checksum-tables", "", "comma separated tables")
		noSum    = fs.Bool("no-checksum", false, "skip data checksums")
		// --jobs and --timeout are read as text and parsed here. Left to the
		// flag package, --timeout abc prints Go's own parse error, which names
		// neither the flag nor the shape a duration has.
		jobsStr    = fs.String("jobs", "1", "pg_restore --jobs")
		timeoutStr = fs.String("timeout", "15m", "whole drill timeout")
		keep       = fs.Bool("keep-container", false, "leave the container running")
		preserve   = fs.Bool("preserve-owner", false, "restore ownership and ACLs")
		expectDB   = fs.String("expect-database", "", "the database the dump must record")
		quiet      = fs.Bool("quiet", false, "only print the verdict")
	)
	var ignore stringList
	fs.Var(&ignore, "ignore-error", "regex for an error to accept (repeatable)")
	fs.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	_ = fs.Parse(args)

	if *dump == "" {
		fmt.Fprintln(os.Stderr, "sparekeydb run: --dump is required")
		return 2
	}
	jobs, jerr := parseJobs(*jobsStr)
	if jerr != "" {
		fmt.Fprintln(os.Stderr, "sparekeydb run: "+jerr)
		return 2
	}
	timeout, terr := parseTimeout(*timeoutStr)
	if terr != "" {
		fmt.Fprintln(os.Stderr, "sparekeydb run: "+terr)
		return 2
	}
	// A flag that cannot mean anything is refused here, by name, instead of
	// reaching pg_restore or the scheduler and failing somewhere that does not
	// say which flag was wrong.
	if bad := badRunFlags(*target, *image, jobs, timeout, *jsonOut, *htmlOut); bad != "" {
		fmt.Fprintln(os.Stderr, "sparekeydb run: "+bad)
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	logf := logfFor(quiet)

	rep, err := core.RunDrill(ctx, core.Options{
		DumpPath:        *dump,
		TargetKind:      *target,
		Image:           *image,
		DSN:             *dsn,
		JSONPath:        *jsonOut,
		HTMLPath:        *htmlOut,
		ManifestPath:    *manifest,
		RequireManifest: *require,
		IgnoreErrors:    ignore,
		ChecksumTables:  splitList(*checksum),
		NoChecksum:      *noSum,
		Jobs:            jobs,
		Timeout:         timeout,
		KeepContainer:   *keep,
		PreserveOwner:   *preserve,
		ExpectDatabase:  *expectDB,
		Logf:            logf,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "sparekeydb: %v\n", err)
		return 2
	}

	if err := core.WriteReports(rep, *jsonOut, *htmlOut); err != nil {
		// The verdict is worth printing, but a drill that cannot write its
		// report has not delivered its result: say so and exit as an error
		// rather than claiming artifacts that are not there.
		fmt.Fprintf(os.Stderr, "sparekeydb: could not write the report: %v\n", err)
		printSummary(rep, *quiet)
		return 2
	}

	printSummary(rep, *quiet)
	return rep.Run.ExitCode
}

// logfFor builds the progress logger. --quiet trims progress chatter, but a
// warning is the one line a person running a quiet command still needs: a
// suppressed warning is a failure they only find later. Core marks warnings
// with a "warning:" prefix so this stays one rule for every call site.
func logfFor(quiet *bool) func(string, ...any) {
	return func(format string, a ...any) {
		line := fmt.Sprintf(format, a...)
		if *quiet && !strings.HasPrefix(line, "warning:") {
			return
		}
		fmt.Fprintf(os.Stderr, "sparekeydb: %s\n", line)
	}
}

func printSummary(rep *core.Report, quiet bool) {
	label := resultLabel(rep.Run.Result)
	fmt.Printf("%-16s %s  restore %s  verify %s\n", label, baseName(rep.Dump.Path),
		ms(rep.Timing.RestoreMS), ms(rep.Timing.VerifyMS))
	// --quiet still says why: a verdict without its reasons leaves the reader
	// to open the JSON to find out what happened. The codes are enough there;
	// the details are not.
	if quiet {
		for _, r := range rep.Run.FailureReasons {
			fmt.Printf("  %s\n", r.Code)
		}
	}
	if !quiet {
		for _, r := range rep.Run.FailureReasons {
			code := r.Code
			if r.Severity == core.SevWarn {
				code += " (warning)"
			}
			fmt.Printf("  %-32s %s\n", code, r.Message)
			// A failure's cause is in the detail, and a person reading the
			// terminal is the one who needs it most. Warnings keep their one
			// line; errors and failures carry the first line of the detail.
			if r.Severity == core.SevFail || r.Severity == core.SevError {
				if line := firstLine(r.Detail); line != "" {
					fmt.Printf("  %-32s %s\n", "", line)
				}
			}
		}
		for _, c := range rep.Verification.Checks {
			if c.Status == core.StatusSkip {
				continue
			}
			fmt.Printf("  %-6s %s\n", c.Status, c.Title)
		}
		for _, line := range completenessLines(rep) {
			fmt.Printf("  %s\n", line)
		}
	}
	if rep.Artifacts.JSON != "" {
		fmt.Printf("  json %s\n", rep.Artifacts.JSON)
	}
	if rep.Artifacts.HTML != "" {
		fmt.Printf("  html %s\n", rep.Artifacts.HTML)
	}
}

// completenessLines is the sentence a person reads about completeness. The
// schema's one word for "not verified" covers a comparison that ran and failed
// and a comparison that never ran, and those are not the same news: the first
// says the dump is missing data, the second says this run proved nothing about
// it. Each gets its own words.
func completenessLines(rep *core.Report) []string {
	if rep.Run.Completeness != core.CompletenessUnverified {
		return nil
	}
	switch rep.CompletenessOutcome() {
	case core.CompletenessOutcomeNoManifest:
		return []string{
			"completeness unverified: no manifest was supplied.",
			"run `sparekeydb capture` against the source before pg_dump to prove the dump is complete.",
		}
	case core.CompletenessOutcomeMismatch:
		return []string{
			"completeness failed: the restored database does not match the manifest; see the reasons above.",
		}
	default:
		return []string{
			"completeness unverified: a comparison could not be made; see the reasons above.",
		}
	}
}

func resultLabel(result string) string {
	switch result {
	case core.ResultPass:
		return "PASS"
	case core.ResultPassUnverified:
		return "PASS UNVERIFIED"
	case core.ResultFail:
		return "FAIL"
	default:
		return "COULD NOT RUN"
	}
}

func ms(v int64) string {
	switch {
	case v < 1000:
		return fmt.Sprintf("%dms", v)
	case v < 60000:
		return fmt.Sprintf("%.1fs", float64(v)/1000)
	default:
		return fmt.Sprintf("%dm%ds", v/60000, (v%60000)/1000)
	}
}

func baseName(p string) string {
	if i := strings.LastIndexAny(p, "/\\"); i >= 0 {
		return p[i+1:]
	}
	return p
}

// badRunFlags names the first flag whose value cannot work, or "" when they all
// can. Each message names the flag so the reader does not have to guess.
// maxJobs is the most restore workers the tool will start. pg_restore opens a
// connection per job, and past a handful they queue on the same server: 999
// accepted today, and the restore it produced was broken rather than faster.
const maxJobs = 8

// parseJobs reads --jobs. The flag package's own message for a non-number is
// Go's parse error, which does not say what the flag is for.
func parseJobs(v string) (int, string) {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return 0, fmt.Sprintf("--jobs %q is not a number; it is how many parallel restore workers to use, 1 to %d", v, maxJobs)
	}
	return n, ""
}

// parseTimeout reads --timeout. Same reason: a duration is parsed here so the
// message can say what a duration looks like.
func parseTimeout(v string) (time.Duration, string) {
	d, err := time.ParseDuration(strings.TrimSpace(v))
	if err != nil {
		return 0, fmt.Sprintf("--timeout %q is not a duration; write it as 15m, 90s or 1h30m", v)
	}
	return d, ""
}

func badRunFlags(target, image string, jobs int, timeout time.Duration, jsonOut, htmlOut string) string {
	switch target {
	case "docker", "local":
	default:
		return fmt.Sprintf("--target %q is not one of docker, local", target)
	}
	if strings.TrimSpace(image) == "" {
		return "--image is empty; give a Postgres image tag such as postgres:16"
	}
	if jobs < 1 {
		return fmt.Sprintf("--jobs %d is below 1; pg_restore needs at least one job", jobs)
	}
	if jobs > maxJobs {
		return fmt.Sprintf("--jobs %d is above the maximum of %d; pg_restore opens one connection per job and past %d they wait on the same server instead of restoring faster", jobs, maxJobs, maxJobs)
	}
	if timeout <= 0 {
		return fmt.Sprintf("--timeout %s is not positive; give a duration such as 15m", timeout)
	}
	if jsonOut != "" && htmlOut != "" && samePath(jsonOut, htmlOut) {
		return fmt.Sprintf("--json and --html both point at %s; one would overwrite the other", jsonOut)
	}
	return ""
}

// samePath compares two output paths after cleaning them, so ./a.json and
// a.json are the same file.
func samePath(a, b string) bool {
	ca, err1 := filepath.Abs(a)
	cb, err2 := filepath.Abs(b)
	if err1 != nil || err2 != nil {
		return a == b
	}
	return ca == cb
}

// firstLine is the first line of a detail, which is the part that names the
// cause. The rest stays in the report.
func firstLine(detail string) string {
	if i := strings.IndexByte(detail, '\n'); i >= 0 {
		return strings.TrimSpace(detail[:i])
	}
	return strings.TrimSpace(detail)
}
