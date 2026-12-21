package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Options struct {
	DumpPath        string
	TargetKind      string // docker | local
	Image           string
	DSN             string
	JSONPath        string
	HTMLPath        string
	ManifestPath    string
	RequireManifest bool
	IgnoreErrors    []string
	ChecksumTables  []string
	NoChecksum      bool
	Jobs            int
	Timeout         time.Duration
	KeepContainer   bool
	PreserveOwner   bool
	// ExpectDatabase, when set, is the database name the dump must record.
	ExpectDatabase string
	Logf           func(format string, a ...any)
}

const ToolVersion = "0.1.7"

type drill struct {
	preflightMS    int64
	cleanupMS      int64
	rep            *Report
	opts           Options
	logf           func(string, ...any)
	eng            Engine
	dump           *DumpInfo
	stats          *StreamStats
	toc            *TOCHeader
	tocErr         error
	dumpUnreliable string
	manifest       *Manifest
	ignores        []*regexp.Regexp
}

// Run performs one drill and always returns a report, even when it stops early.
func RunDrill(ctx context.Context, opts Options) (*Report, error) {
	start := time.Now()
	rep := &Report{SchemaVersion: SchemaVersion, Notes: []string{}}
	rep.Run.ID = newRunID()
	rep.Run.StartedAt = start.UTC().Format(time.RFC3339)
	rep.Run.FailureReasons = []Reason{}
	// Completeness is an enum in the schema, not a field that may be blank: a
	// run that ends before the comparisons start has still not compared a
	// manifest, and the report says so instead of leaving the field empty.
	rep.Run.Completeness = CompletenessUnverified
	// The report names the file it was given even when that file turns out not
	// to be a dump: a report that cannot say which file failed is not evidence.
	rep.Dump.Path = opts.DumpPath
	rep.ManifestPath = opts.ManifestPath
	rep.Restore.Status = RestoreNotRun
	rep.Restore.ExitCode = -1
	rep.Restore.Errors = []RestoreError{}
	fillEnvironment(rep)

	logf := opts.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}

	var ignores []*regexp.Regexp
	for _, p := range opts.IgnoreErrors {
		re, err := regexp.Compile(p)
		if err != nil {
			return nil, fmt.Errorf("bad --ignore-error pattern %q: %w", p, err)
		}
		ignores = append(ignores, re)
	}

	d := &drill{rep: rep, opts: opts, logf: logf, ignores: ignores}
	d.execute(ctx)

	rep.Run.FinishedAt = time.Now().UTC().Format(time.RFC3339)
	total := msCeil(time.Since(start))
	rep.Run.DurationMS = total
	rep.Timing.TotalMS = total
	rep.Timing.PreflightMS = d.preflightMS
	rep.Timing.StartupMS = rep.Target.StartupMS
	rep.Timing.RestoreMS = rep.Restore.DurationMS
	rep.Timing.VerifyMS = rep.Verification.DurationMS
	rep.Timing.CleanupMS = d.cleanupMS
	fillTiming(&rep.Timing, total)
	rep.Timing.Note = "each phase is timed on its own and rounded up to the nearest millisecond, so the phases can add up to more than total_ms by up to one millisecond per phase; overhead_ms is the part of the run that belongs to none of them (sparekeydb's own start, assembly of the report)"
	if len(rep.Verification.Checks) == 0 {
		// The fixed check list is always present: a drill that stopped early
		// reports every check as skipped with the reason, never omits them.
		detail := "the drill stopped before verification"
		if len(rep.Run.FailureReasons) > 0 {
			detail += ": " + rep.Run.FailureReasons[0].Message
		}
		rep.Verification.Checks = skippedChecks(detail)
		summarize(rep)
	}
	rep.Finalize()
	return rep, nil
}

func (d *drill) execute(ctx context.Context) {
	rep := d.rep

	// 1. Pre-flight: read the dump without any external tool.
	d.logf("reading %s", d.opts.DumpPath)
	t0 := time.Now()
	di, err := InspectDump(d.opts.DumpPath)
	d.preflightMS += msFloor(time.Since(t0))
	if err != nil {
		code := "dump.unreadable"
		if strings.Contains(err.Error(), "not a pg_dump archive") {
			code = "dump.unsupported_format"
		}
		// The file is still named, and its size is still reported when it can
		// be stat'ed: a report for a corrupt archive has to say how big the
		// archive was, and 0 reads as an empty file, which is a different fault.
		rep.Dump.Path = d.opts.DumpPath
		if fi, serr := os.Stat(d.opts.DumpPath); serr == nil {
			rep.Dump.SizeBytes = fi.Size()
		}
		rep.AddReason(code, SevError, "the dump file could not be read", err.Error(), "dump.preflight", "")
		return
	}
	d.dump = di
	d.setDumpSection(di)
	if di.Size == 0 {
		rep.AddReason("dump.unreadable", SevError, "the dump file is empty", d.opts.DumpPath, "dump.preflight", "")
		return
	}

	// 1b. The manifest, before anything is started. A manifest that cannot be
	// read ends the run here: there is no reason to pull an image or start a
	// container to find that out.
	if d.opts.ManifestPath != "" {
		m, err := LoadManifest(d.opts.ManifestPath)
		if err != nil {
			rep.AddReason("manifest.invalid", SevError, "the manifest cannot be used", err.Error(), "manifest", "")
			return
		}
		d.manifest = m
		rep.Manifest = &ManifestInfo{
			Path:          d.opts.ManifestPath,
			CapturedAt:    m.CapturedAt,
			SourceVersion: m.Source.ServerVersion,
			Database:      m.Source.Database,
			Tables:        len(m.Tables),
			RowsTotal:     m.RowsTotal,
			HasDigests:    len(m.Digests) > 0,
			DigestSkipped: len(m.DigestSkipped),
		}
	}

	// 2. Target.
	d.logf("starting the %s target", d.opts.TargetKind)
	// Registered before the start so a half-started container is still removed.
	defer func() {
		t := time.Now()
		d.stopEngine()
		d.cleanupMS = msFloor(time.Since(t))
	}()
	if err := startTarget(ctx, d); err != nil {
		return
	}

	srv, err := d.eng.ServerVersion(ctx)
	if err != nil {
		rep.AddReason("environment.target_timeout", SevError, "the target server did not report its version", err.Error(), "target.start", "")
		d.syncTarget()
		return
	}
	rep.Target.ServerVersion = srv
	rep.Target.ServerVersionNum = versionNum(srv)

	// 3. Archive listing, for the header and the object counts.
	t3 := time.Now()
	// The listing is the only thing that says which objects the dump holds. When
	// it cannot be read, the report may not show zeros as if it had counted
	// them, and the checks that compare against it have to say they did not run.
	if listing, err := d.eng.ListTOC(ctx, "", di.Format); err != nil {
		d.tocErr = err
		rep.Notes = append(rep.Notes, "the archive listing could not be read ("+err.Error()+"), so the dump's object counts are unknown")
	} else if listing != "" {
		h := ParseTOCListing(listing)
		d.toc = &h
		// --expect-database is about the dump itself, so it is checked here,
		// with or without a manifest to compare against.
		if d.opts.ExpectDatabase != "" && h.DBName != "" && h.DBName != d.opts.ExpectDatabase {
			rep.AddReason("dump.database_mismatch", SevFail,
				"the dump is not from the database you expected",
				"expected "+d.opts.ExpectDatabase+", dump: "+h.DBName,
				"manifest", h.DBName)
			return
		}
		if h.DumpedFrom != "" {
			di.DumpedFrom = h.DumpedFrom
		}
		if h.DumpedBy != "" {
			di.DumpedBy = h.DumpedBy
		}
		rep.Dump.TOC = &TOC{
			EntriesTotal: h.Entries,
			Tables:       h.Tables,
			Sequences:    h.Sequences,
			Extensions:   h.Extensions,
			Schemas:      h.Schemas,
			LargeObjects: h.LargeObjects,
			Functions:    h.Functions,
			Indexes:      h.Indexes,
		}
		rep.Dump.DumpedFromVersion = di.DumpedFrom
		rep.Dump.DumpedByVersion = di.DumpedBy
		rep.Dump.DumpedFromVersionNum = versionNum(di.DumpedFrom)
		if di.Date == "" && h.ArchiveDate != "" {
			// keep the DumpInfo in step with the report: the manifest ordering
			// check compares against this date
			di.Date = h.ArchiveDate
			rep.Dump.DumpDate = DumpDateLabel(h.ArchiveDate)
		}
		if di.Compression == "" && h.Compression != "" {
			rep.Dump.Compression = h.Compression
		}
	}
	d.preflightMS += msFloor(time.Since(t3))

	dumpMajor := majorOf(di.DumpedFrom)
	serverMajor := majorOf(srv)
	if dumpMajor > 0 && serverMajor > 0 && dumpMajor > serverMajor {
		rep.AddReason("version.dump_newer_than_server", SevFail,
			fmt.Sprintf("the dump is from PostgreSQL %d and the restore server is %d", dumpMajor, serverMajor),
			"a newer dump cannot be read by an older server, so no restore was attempted",
			"version.preflight", "dump")
		rep.Restore.Status = RestoreNotRun
		rep.Restore.ExitCode = -1
		rep.Restore.Errors = []RestoreError{}
		rep.Verification.Checks = skippedChecks("the restore was not attempted: the dump is newer than the target server")
		// The version check did run, and it failed; the rest could not.
		rep.Verification.Checks[1] = versionFailureCheck(di.DumpedFrom, srv,
			"a newer dump cannot be read by an older server")
		summarize(rep)
		return
	}

	// 4. What the dump says it holds.
	d.logf("reading the dump contents")
	t4 := time.Now()
	stats, serr := d.readStream(ctx)
	d.preflightMS += msFloor(time.Since(t4))
	if stats == nil {
		stats = &StreamStats{
			RowsByTable: map[string]int64{}, Checksum: map[string]string{},
			ChecksumRows: map[string]int64{}, ChecksumSkip: map[string]string{}, Setvals: map[string]int64{},
		}
	}
	d.stats = stats
	// The listing that could not be read is not the only list of the dump's
	// indexes and constraints: its own statements name them. Only when they
	// name none is the comparison impossible, and only then does the report say
	// so.
	if d.tocErr != nil && len(stats.IndexNames) == 0 && len(stats.ConstraintNames) == 0 {
		rep.Notes = append(rep.Notes, "the dump's own statements name no indexes or constraints either, so they could not be compared with the restored database")
	}
	if stats.Unclosed != "" {
		// The text ended inside a quote or a body. What was counted before that
		// point is half a dump, so it is reported as unreadable rather than
		// published as the dump's contents.
		d.dumpUnreliable = stats.Unclosed
		rep.Notes = append(rep.Notes, "the dump could not be read reliably: "+stats.Unclosed+"; its counts and names are partial, so the checks that use them did not run")
	}
	if serr != nil {
		msg := serr.Error()
		lower := strings.ToLower(msg)
		if isToolMissing(msg) {
			// The dump is not the problem: the client that reads it is absent.
			// Saying "the dump could not be read to the end" here would send the
			// reader to the wrong place entirely.
			rep.AddReason("environment.tool_missing", SevError,
				"pg_restore is not installed, or not on PATH", msg, "dump.stream", "")
			rep.Restore.Status = RestoreNotRun
			rep.Restore.ExitCode = -1
			rep.Restore.Errors = []RestoreError{}
			rep.Verification.Checks = skippedChecks("the restore was not attempted: pg_restore is not available")
			summarize(rep)
			return
		}
		if strings.Contains(lower, "unsupported version") {
			rep.AddReason("version.pg_restore_too_old", SevError,
				"the pg_restore available here cannot read this dump's archive version", msg, "dump.stream", "")
			rep.Restore.Status = RestoreNotRun
			rep.Restore.ExitCode = -1
			rep.Restore.Errors = []RestoreError{}
			rep.Verification.Checks = skippedChecks("the restore was not attempted: pg_restore cannot read this archive")
			summarize(rep)
			return
		}
		// A damaged archive is still restored: the restore shows how much of the
		// backup survives, and the failure stays loud either way.
		code, message := "dump.corrupt", "the dump could not be read to the end"
		if strings.Contains(lower, "end of file") || strings.Contains(lower, "unexpected eof") ||
			strings.Contains(lower, "could not read from input") {
			code, message = "dump.truncated", "the dump is truncated and could not be read to the end"
		}
		rep.AddReason(code, SevFail, message, msg, "dump.stream", "")
	}
	if stats.Truncated {
		rep.AddReason("dump.truncated", SevFail, "the dump ends inside a COPY block, so the file is truncated",
			"the last table's data stops without a terminator", "dump.stream", "")
	}

	// 5. Expectations. A manifest is the only thing that can prove the dump is
	// complete; the dump's own contents can only prove the restore is faithful.
	exp := &Expectations{
		Source:      "dump",
		Tables:      stats.Tables,
		RowsByTable: stats.RowsByTable,
		RowsTotal:   stats.RowsTotal,
		Extensions:  stats.Extensions,
		Setvals:     stats.Setvals,
	}
	rep.Run.Completeness = CompletenessUnverified
	if m := d.manifest; m != nil {
		exp = &Expectations{
			Source:      "manifest",
			Tables:      m.Tables,
			RowsByTable: m.RowsByTable,
			RowsTotal:   m.RowsTotal,
			Extensions:  m.Extensions,
			Setvals:     m.Sequences,
		}
		// The archive records the database it was taken from, so a manifest
		// that describes a different database cannot support any claim about
		// this dump. Plain SQL dumps record no name: that format cannot support
		// the check, so it gets a note rather than a verdict.
		archiveDB := ""
		if d.toc != nil {
			archiveDB = d.toc.DBName
		}
		switch {
		case archiveDB == "":
			rep.Notes = append(rep.Notes, "the dump records no database name, so the pairing between this dump and the manifest could not be checked")
		case m.Source.Database != "" && archiveDB != m.Source.Database:
			rep.AddReason("dump.database_mismatch", SevFail,
				"the manifest describes a different database than the dump",
				"manifest: "+m.Source.Database+", dump: "+archiveDB+"; a manifest captured on another database cannot prove anything about this dump",
				"manifest", archiveDB)
			return
		}
		rep.Run.Completeness = CompletenessVerified
		rep.Notes = append(rep.Notes, "completeness was checked against a manifest captured at "+orDash(m.CapturedAt))
		if _, ok := parseLooseTime(m.CapturedAt); !ok {
			// The ordering check needs a capture time it can read. A hand-made
			// manifest may have none, and one written by hand may have a value
			// in a shape this build does not parse. Either way the check went
			// quiet, and a quiet check reads like a clean one.
			rep.Notes = append(rep.Notes, "the manifest records no capture time this build can read, so the dump's order against it could not be checked")
		}
		// A table the manifest could not hash is a table whose contents this run
		// cannot prove, and until now the run said nothing about it: the
		// comparison read complete while covering fewer tables.
		if len(m.DigestSkipped) > 0 {
			skipped := make([]string, 0, len(m.DigestSkipped))
			for table := range m.DigestSkipped {
				skipped = append(skipped, table)
			}
			sort.Strings(skipped)
			detail := make([]string, 0, len(skipped))
			for _, table := range skipped {
				detail = append(detail, table+": "+m.DigestSkipped[table])
			}
			rep.Notes = append(rep.Notes, "the manifest has no digest for "+strings.Join(skipped, ", ")+", so their contents were not compared")
			rep.AddReason("verify.digest_skipped", SevWarn,
				fmt.Sprintf("%d %s in the manifest could not be hashed, so their contents are not proven", len(skipped), plural(len(skipped), "table", "tables")),
				strings.Join(detail, "; ")+"; equal row counts do not prove equal contents, so this run is restored but not proven",
				"verification", "")
		}
	} else {
		rep.Notes = append(rep.Notes, "no manifest was supplied: the restore was checked against the dump's own contents, which cannot show data the dump never had")
		if d.opts.RequireManifest {
			rep.AddReason("manifest.missing", SevFail,
				"no manifest was supplied, so the dump's completeness cannot be proven",
				"run `sparekeydb capture` against the source before pg_dump, then pass --manifest here",
				"manifest", "")
		}
	}
	rep.Dump.ExpectedSource = exp.Source
	rep.Dump.Expected = Expected{Tables: len(exp.Tables), RowsByTable: exp.RowsByTable, RowsTotal: exp.RowsTotal}
	// A plain SQL dump has no listing at all, so its own text fills the counts.
	// A listing that was attempted and failed is different: the counts stay
	// unknown rather than being borrowed from a parse of the same file.
	if d.tocErr == nil && rep.Dump.TOC == nil {
		rep.Dump.TOC = &TOC{}
	}
	if rep.Dump.TOC != nil {
		if len(stats.Extensions) > len(rep.Dump.TOC.Extensions) {
			rep.Dump.TOC.Extensions = stats.Extensions
		}
		if rep.Dump.TOC.Tables == 0 {
			rep.Dump.TOC.Tables = len(stats.Tables)
		}
		if rep.Dump.TOC.Sequences == 0 {
			rep.Dump.TOC.Sequences = len(stats.Sequences)
		}
		if rep.Dump.TOC.Schemas == nil {
			rep.Dump.TOC.Schemas = stats.Schemas
		}
		if rep.Dump.TOC.Indexes == 0 {
			rep.Dump.TOC.Indexes = stats.Indexes
		}
		if rep.Dump.TOC.Functions == 0 {
			rep.Dump.TOC.Functions = stats.Functions
		}
	}

	// 6. The restore itself, timed on its own.
	d.logf("restoring")
	var args []string
	if !d.opts.PreserveOwner {
		args = append(args, "--no-owner", "--no-acl")
	}
	if d.opts.Jobs > 1 {
		args = append(args, "--jobs", strconv.Itoa(d.opts.Jobs))
	}
	rep.Restore.Jobs = max(d.opts.Jobs, 1)
	rep.Restore.StartedAt = time.Now().UTC().Format(time.RFC3339)
	outcome, rerr := d.eng.Restore(ctx, "", di.Format, args)
	rep.Restore.DurationMS = outcome.Duration.Milliseconds()
	rep.Restore.Command = outcome.Command
	rep.Restore.ExitCode = outcome.ExitCode
	rep.Restore.StderrBytes = len(outcome.Stderr)
	if !d.opts.PreserveOwner {
		rep.Notes = append(rep.Notes, "ownership and ACLs were not restored (--no-owner --no-acl); pass --preserve-owner to include them")
	}
	if rerr != nil {
		code := "internal.error"
		msg := "the restore process could not be run"
		switch {
		case isToolMissing(rerr.Error()):
			code, msg = "environment.tool_missing", "pg_restore is not installed, or not on PATH"
		case errors.Is(rerr, context.Canceled) || errors.Is(ctx.Err(), context.Canceled):
			// Ctrl-C is not an internal fault: the user stopped the run, and the
			// report should say that rather than blame the tool.
			code, msg = "restore.interrupted", "the drill was interrupted before the restore finished"
		case errors.Is(rerr, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded):
			code, msg = "restore.timeout", "the drill ran out of time before the restore finished"
		}
		rep.AddReason(code, SevError, msg, rerr.Error(), "restore", "")
	}

	errs, warnings := ParseRestoreStderr(outcome.Stderr, d.ignores)
	rep.Restore.Errors = errs
	if rep.Restore.Errors == nil {
		rep.Restore.Errors = []RestoreError{}
	}
	rep.Restore.WarningsTotal = warnings
	rep.Restore.ErrorsTotal = len(errs)
	// psql runs a plain dump with ON_ERROR_STOP=0 so one bad statement does not
	// abandon the rest, and it then exits 0 however many errors it printed. An
	// exit code of 0 next to a failed restore is a contradiction a reader has
	// to resolve by hand, so when errors were reported the code says what
	// pg_restore would have said: non-zero.
	if rep.Restore.ExitCode == 0 && len(errs) > 0 {
		rep.Restore.ExitCode = 1
		rep.Notes = append(rep.Notes, "the restore command exited 0 but reported errors, so the exit code is recorded as 1: a plain SQL dump is replayed with ON_ERROR_STOP=0, which does not fail the process")
	}
	ignored := 0
	var unignored []RestoreError
	for _, e := range errs {
		if e.Ignored {
			ignored++
		} else {
			unignored = append(unignored, e)
		}
	}
	rep.Restore.ErrorsIgnored = ignored

	switch {
	case outcome.TimedOut:
		rep.Restore.Status = RestoreTimeout
		rep.AddReason("restore.timeout", SevError, "the restore did not finish before the timeout", "raise --timeout for a large dump", "restore", "")
	case len(unignored) > 0:
		rep.Restore.Status = RestoreFailed
		detail := summarizeErrors(unignored)
		rep.AddReason("restore.errors", SevFail,
			fmt.Sprintf("the restore reported %d %s that %s not on the ignore list", len(unignored), plural(len(unignored), "error", "errors"), plural(len(unignored), "is", "are")),
			detail, "restore.stderr", firstObject(unignored))
	case ignored > 0:
		// pg_restore exits 1 when it logged errors, even ignored ones.
		rep.Restore.Status = RestoreErrorsIgnored
		rep.Notes = append(rep.Notes, fmt.Sprintf("%d %s ignored by the ignore list", ignored, plural(ignored, "error was", "errors were")))
	case outcome.ExitCode > 0:
		rep.Restore.Status = RestoreFailed
		rep.AddReason("restore.exit_nonzero", SevFail,
			fmt.Sprintf("the restore exited with status %d and printed no parsable error", outcome.ExitCode),
			lastLines(string(outcome.Stderr), 5), "restore.exit", "")
	default:
		rep.Restore.Status = RestoreClean
	}

	// The one restore failure worth naming in its own words: pg_restore says the
	// target cannot resolve a role the dump expects. It stays in addition to
	// restore.errors, never instead of it.
	if roles := MissingRoles(unignored); len(roles) > 0 {
		rep.AddReason("restore.missing_role", SevFail,
			fmt.Sprintf("the target is missing %d %s the dump expects: %s", len(roles), plural(len(roles), "role", "roles"), strings.Join(roles, ", ")),
			"pg_restore could not resolve "+strings.Join(roles, ", ")+" on the target; the dump's objects belong to those roles",
			"restore.stderr", firstObject(unignored))
	}

	// The dump records which roles its objects belong to; that is what was
	// measured here, not what the dump expects the target to have. Under the
	// default --no-owner --no-acl those names never reach the target, so
	// pg_restore reports nothing, and a dump whose objects belong to roles the
	// target lacks would read clean. Say it as a warning: the verdict does not
	// change, but the report no longer hides what was dropped.
	if missing := d.missingRoles(ctx, d.dumpRoles(stats)); len(missing) > 0 {
		detail := "the target does not have " + strings.Join(missing, ", ")
		if !d.opts.PreserveOwner {
			detail += "; ownership was not restored (--no-owner --no-acl), so pg_restore reported nothing about them. Pass --preserve-owner to restore ownership and see the errors"
		}
		// The count comes from every role the dump names: the owners of its
		// objects and the roles its grants hand privileges to. A role that only
		// appears in a grant owns nothing, and leaving it out meant a dump that
		// granted privileges to a role the target does not have said nothing at
		// all about it.
		rep.AddReason("restore.roles_missing", SevWarn,
			fmt.Sprintf("the dump names %d %s the target does not have: %s",
				len(missing), plural(len(missing), "role", "roles"), strings.Join(missing, ", ")),
			detail+"; the roles named here are the ones the dump gives objects to or grants privileges to", "restore", "")
	}

	// 7. Verification, timed separately.
	d.logf("verifying")
	checksumTables, crossVersion := d.checksumPlan(stats, dumpMajor, serverMajor)
	wantDigest := map[string]string{}
	wantRows := map[string]int64{}
	for _, t := range checksumTables {
		if d.manifest != nil {
			if h, ok := d.manifest.Digests[t]; ok {
				wantDigest[t] = h
				wantRows[t] = d.manifest.RowsByTable[t]
				continue
			}
		}
		if h, ok := stats.Checksum[t]; ok {
			wantDigest[t] = h
			wantRows[t] = stats.ChecksumRows[t]
		}
	}
	wantIdent := map[string]string{}
	for _, t := range checksumTables {
		if d.manifest != nil {
			if id, ok := d.manifest.TableIdents[t]; ok && id != "" {
				wantIdent[t] = id
				continue
			}
		}
		wantIdent[t] = quoteIdentPath(t)
	}
	checker := &Checker{
		Eng:                  d.eng,
		Dump:                 di,
		DumpObjects:          d.dumpObjects(stats),
		DumpUnreliable:       d.dumpUnreliable,
		Exp:                  exp,
		ChecksumTables:       checksumTables,
		ChecksumFromManifest: d.manifest != nil && len(d.manifest.Digests) > 0,
		ChecksumRequested:    d.opts.ChecksumTables,
		ChecksumIdent:        wantIdent,
		ChecksumWant:         wantDigest,
		ChecksumRows:         wantRows,
		DumpRows:             stats.RowsByTable,
		ChecksumSkip:         stats.ChecksumSkip,
		CrossVersion:         crossVersion,
		SkipChecksums:        d.opts.NoChecksum,
		TOC:                  d.toc,
		Manifest:             d.manifest,
	}
	vstart := time.Now()
	rep.Verification.StartedAt = vstart.UTC().Format(time.RFC3339)
	checks, reasons := checker.RunAll(ctx)
	rep.Verification.DurationMS = time.Since(vstart).Milliseconds()
	rep.Verification.Checks = checks
	d.recordReasons(reasons)
	summarize(rep)
	// Completeness is a claim about the comparisons, not about a flag. A
	// manifest that was supplied and then contradicted by a failed comparison
	// has proved nothing, so the report may not say it did.
	if d.manifest != nil && !completenessProven(rep.Verification.Checks) {
		// The enum says which of the two stories this is, so the console, the
		// page and the JSON cannot tell different ones.
		rep.Run.Completeness = CompletenessUnverified
		if completenessCheckFailed(rep.Verification.Checks) {
			rep.Run.Completeness = CompletenessFailed
		}
	}
	// A check that could not run steps the verdict down, and the report has to
	// say which one and why: an empty failure_reasons array with exit 3 leaves a
	// pipeline guessing.
	if skipped := rep.skippedCoreChecks(); len(skipped) > 0 {
		rep.AddReason("verify.check_skipped", SevWarn,
			fmt.Sprintf("%d %s could not run", len(skipped), plural(len(skipped), "check", "checks")),
			strings.Join(skipped, "; ")+"; a verdict cannot rest on a check that never ran, so the run is restored but not proven",
			"verification", "")
	}
	d.syncTarget()
}

// --- pieces -------------------------------------------------------------

// dumpObjects is what the dump's own statements say it holds, for a dump with no
// archive listing to read. The archive listing wins when there is one: it is the
// dump's own record and it is what the presence half was written against.
func (d *drill) dumpObjects(stats *StreamStats) *TOCHeader {
	if stats == nil {
		return nil
	}
	if len(stats.IndexNames) == 0 && len(stats.ConstraintNames) == 0 {
		return nil
	}
	return &TOCHeader{IndexNames: stats.IndexNames, ConstraintNames: stats.ConstraintNames}
}

// dumpRoles is every role the dump says its objects belong to: from the archive
// listing for custom, tar and directory dumps, from the OWNER TO statements for
// plain SQL.
func (d *drill) dumpRoles(stats *StreamStats) []string {
	var roles []string
	if d.toc != nil {
		for _, r := range d.toc.Owners {
			roles = appendUnique(roles, r)
		}
	}
	if stats != nil {
		for _, r := range stats.Owners {
			roles = appendUnique(roles, r)
		}
		for _, r := range stats.Grantees {
			roles = appendUnique(roles, r)
		}
	}
	return roles
}

// missingRoles asks the target which of the dump's roles it does not have. A
// target that cannot answer leaves this silent: verify.connect reports that.
func (d *drill) missingRoles(ctx context.Context, want []string) []string {
	if len(want) == 0 || d.eng == nil {
		return nil
	}
	got, err := d.eng.Query(ctx, "SELECT coalesce(string_agg(rolname, E'\\n'), '') FROM pg_roles")
	if err != nil {
		return nil
	}
	have := map[string]bool{}
	for _, name := range strings.Split(got, "\n") {
		have[strings.TrimSpace(name)] = true
	}
	var missing []string
	for _, r := range want {
		if r != "" && !have[r] {
			missing = append(missing, r)
		}
	}
	return missing
}

func (d *drill) setDumpSection(di *DumpInfo) {
	d.rep.Dump = DumpSection{
		Path:                 di.Path,
		SizeBytes:            di.Size,
		SHA256:               di.SHA256,
		Format:               di.Format,
		Compression:          di.Compression,
		DumpedFromVersion:    di.DumpedFrom,
		DumpedByVersion:      di.DumpedBy,
		DumpedFromVersionNum: versionNum(di.DumpedFrom),
		DumpDate:             di.Date,
		Encoding:             di.Encoding,
		ArchiveVersion:       di.ArchiveVer,
	}
}

func (d *drill) startEngine(ctx context.Context) error {
	switch d.opts.TargetKind {
	case "docker":
		eng := NewDockerEngine(d.opts.Image, d.rep.Run.ID, d.opts.DumpPath, d.dump.Format, d.opts.KeepContainer)
		d.eng = eng
		if err := eng.Start(ctx); err != nil {
			msg := err.Error()
			// Three different failures, three different codes. A container that
			// started but never became ready is a startup failure, not an image
			// problem: calling it image_pull_failed sends the reader looking in
			// the wrong place.
			code := "target.start"
			switch {
			case strings.Contains(msg, "daemon is not reachable") || strings.Contains(msg, "executable file not found"):
				code = "environment.docker_unavailable"
			case isPullFailure(msg):
				code = "environment.image_pull_failed"
			}
			d.rep.AddReason(code, SevError, "the restore target could not be started", msg, "target.start", "")
			d.rep.Target = *eng.Info()
			d.rep.Target.ServerVersion = ""
			return err
		}
		d.rep.Environment.DockerVersion = eng.dockerVer
		return nil
	case "local":
		eng, err := NewLocalEngine(d.opts.DSN, d.opts.DumpPath, d.dump.Format)
		if err != nil {
			d.rep.AddReason("internal.error", SevError, "the local target could not be configured", err.Error(), "target.start", "")
			return err
		}
		d.eng = eng
		if err := eng.Start(ctx); err != nil {
			if isToolMissing(err.Error()) {
				d.rep.AddReason("environment.tool_missing", SevError, "psql is not installed, or not on PATH", err.Error(), "target.start", "")
				return err
			}
			// A scratch database that cannot be created is not a timeout: naming
			// the real failure sends the reader to the right place.
			if errors.Is(err, ErrCreateDatabase) {
				d.rep.AddReason("target.create_database", SevError,
					"the scratch database could not be created on the local target", err.Error(), "target.start", "")
				return err
			}
			msg := "the local target could not be reached"
			if errors.Is(err, context.DeadlineExceeded) || strings.Contains(strings.ToLower(err.Error()), "deadline exceeded") {
				msg = "the drill timed out before the local target answered"
			}
			d.rep.AddReason("environment.target_timeout", SevError, msg, err.Error(), "target.start", "")
			return err
		}
		if v, err := pgRestoreVersion(); err == nil {
			d.rep.Environment.PGClientVer = v
		}
		d.rep.Environment.PGRestorePath = whichPgRestore()
		return nil
	default:
		err := fmt.Errorf("unknown target %q, use docker or local", d.opts.TargetKind)
		d.rep.AddReason("internal.error", SevError, "unknown target", err.Error(), "target.start", "")
		return err
	}
}

// startTarget starts the restore target. A test replaces it to run the whole
// drill against a fake engine, without docker and without a server.
var startTarget = func(ctx context.Context, d *drill) error { return d.startEngine(ctx) }

// recordReasons keeps every reason the checks produced, warnings included. A
// warning is not a failure, but Finalize has to see it: verify.checksum_unverified
// is what steps a cross-version run down to pass_unverified, and dropping
// warnings here made that step unreachable, so the run read PASS.
func (d *drill) recordReasons(reasons []Reason) {
	for _, r := range reasons {
		d.rep.AddReason(r.Code, r.Severity, r.Message, r.Detail, r.Check, r.Object)
	}
}

func (d *drill) stopEngine() {
	if d.eng == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := d.eng.Stop(ctx); err != nil {
		d.rep.Notes = append(d.rep.Notes, "cleanup reported: "+err.Error())
	}
	d.syncTarget()
}

func (d *drill) syncTarget() {
	if d.eng == nil {
		return
	}
	info := d.eng.Info()
	if info == nil {
		return
	}
	info.ServerVersion = d.rep.Target.ServerVersion
	d.rep.Target = *info
}

func (d *drill) readStream(ctx context.Context) (*StreamStats, error) {
	rc, err := d.eng.SQLStream(ctx, "", d.dump.Format)
	if err != nil {
		return nil, err
	}
	opts := StreamOpts{Checksums: !d.opts.NoChecksum, PerTableCapBytes: 64 << 20, GlobalCapBytes: 384 << 20}
	stats, perr := ParseSQLStream(rc, opts)
	cerr := rc.Close()
	if perr != nil {
		return stats, perr
	}
	if cerr != nil {
		return stats, cerr
	}
	return stats, nil
}

func (d *drill) checksumPlan(stats *StreamStats, dumpMajor, serverMajor int) ([]string, bool) {
	cross := dumpMajor > 0 && serverMajor > 0 && dumpMajor != serverMajor
	if d.opts.NoChecksum {
		return nil, cross
	}

	// A manifest's digests compare the source against the restored database,
	// which is the chain that matters. They win over anything derived from the
	// dump.
	if d.manifest != nil && len(d.manifest.Digests) > 0 {
		var out []string
		for t := range d.manifest.Digests {
			out = append(out, t)
		}
		sort.Strings(out)
		if len(d.opts.ChecksumTables) > 0 {
			have := map[string]bool{}
			for _, t := range out {
				have[t] = true
			}
			wanted := map[string]bool{}
			var named []string
			for _, t := range d.opts.ChecksumTables {
				n := normalizeName(t)
				if wanted[n] {
					continue
				}
				wanted[n] = true
				named = append(named, n)
				if !have[n] {
					d.rep.Notes = append(d.rep.Notes, "no manifest digest for "+n+", it was not compared")
				}
			}
			var kept []string
			for _, t := range out {
				if wanted[t] {
					kept = append(kept, t)
				}
			}
			out = kept
			if len(out) == 0 {
				d.rep.Notes = append(d.rep.Notes, "none of the tables named by --checksum-tables has a manifest digest ("+strings.Join(named, ", ")+"), so no table data was compared")
			}
		}
		if len(out) > 0 {
			d.rep.Notes = append(d.rep.Notes, "checksums compare "+countPhrase(len(out), "table", "tables")+" against the manifest's digests")
		}
		return out, cross
	}

	if len(d.opts.ChecksumTables) > 0 {
		var out []string
		for _, t := range d.opts.ChecksumTables {
			n := normalizeName(t)
			if _, ok := stats.Checksum[n]; ok {
				out = append(out, n)
			} else {
				d.rep.Notes = append(d.rep.Notes, fmt.Sprintf("no table named %s in the dump, so it was not checksummed", n))
			}
		}
		if len(out) == 0 {
			d.rep.Notes = append(d.rep.Notes, "none of the tables named by --checksum-tables was in the dump's checksum sample, so no table data was compared")
		}
		return out, cross
	}

	type cand struct {
		table string
		rows  int64
	}
	var cands []cand
	for t := range stats.Checksum {
		cands = append(cands, cand{table: t, rows: stats.ChecksumRows[t]})
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].rows > cands[j].rows })
	const maxSample = 3
	var out []string
	for _, c := range cands {
		if len(out) >= maxSample {
			break
		}
		out = append(out, c.table)
	}
	if len(out) > 0 {
		d.rep.Notes = append(d.rep.Notes, "checksums cover "+countPhrase(len(out), "sampled table", "sampled tables")+": "+strings.Join(out, ", "))
	}
	return out, cross
}

// versionFailureCheck is the version check when the drill stops there: it ran
// and it failed, so it is reported as a failure rather than a skip.
func versionFailureCheck(dumpV, srvV, detail string) Check {
	ch := newCheck("verify.version", "Dump version is compatible with the restore server")
	ch.Status = StatusFail
	ch.Expected = fmt.Sprintf("dump %s <= server %s", orDash(shortVersion(dumpV)), orDash(shortVersion(srvV)))
	ch.Actual = fmt.Sprintf("dump %s, server %s", orDash(shortVersion(dumpV)), orDash(shortVersion(srvV)))
	ch.Detail = detail
	return ch
}

func skippedChecks(detail string) []Check {
	ids := []struct{ id, title string }{
		{"verify.connect", "The restored database accepts queries"},
		{"verify.version", "Dump version is compatible with the restore server"},
		{"verify.tables", "Every table the dump had exists after restore"},
		{"verify.rowcounts", "Row counts match the dump"},
		{"verify.sequences", "Sequence positions match the dump"},
		{"verify.extensions", "Every extension the dump had is installed"},
		{"verify.checksums", "Table data matches the dump"},
		{"verify.constraints", "Constraints and indexes are valid after restore"},
		{"verify.completeness", "The dump held everything the source database had"},
	}
	out := make([]Check, 0, len(ids))
	for _, x := range ids {
		ch := newCheck(x.id, x.title)
		ch.Status = StatusSkip
		ch.Detail = detail
		ch.Expected = "-"
		ch.Actual = "not run"
		out = append(out, ch)
	}
	return out
}

func summarize(rep *Report) {
	s := Summary{}
	for _, c := range rep.Verification.Checks {
		switch c.Status {
		case StatusPass:
			s.Pass++
		case StatusWarn:
			s.Warn++
		case StatusFail:
			s.Fail++
		case StatusSkip:
			s.Skip++
		}
	}
	s.Total = len(rep.Verification.Checks)
	rep.Verification.Summary = s
}

func fillEnvironment(rep *Report) {
	rep.Environment = Environment{
		ToolVersion: ToolVersion,
		GoVersion:   runtime.Version(),
		OS:          runtime.GOOS,
		Arch:        runtime.GOARCH,
		CPUs:        runtime.NumCPU(),
		MemoryBytes: totalMemory(),
	}
}

func totalMemory() int64 {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "MemTotal:") {
			f := strings.Fields(line)
			if len(f) >= 2 {
				kb, err := strconv.ParseInt(f[1], 10, 64)
				if err == nil {
					return kb * 1024
				}
			}
		}
	}
	return 0
}

func pgRestoreVersion() (string, error) {
	out, err := exec.Command("pg_restore", "--version").Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func whichPgRestore() string {
	p, err := exec.LookPath("pg_restore")
	if err != nil {
		return ""
	}
	return p
}

// msFloor truncates to the millisecond. Phases are truncated rather than
// rounded up so that their sum can never exceed the run's own total.
func msFloor(d time.Duration) int64 {
	if d <= 0 {
		return 0
	}
	return d.Milliseconds()
}

// msCeil rounds up, so a drill that finished always reports at least 1 ms
// rather than a 0 that reads like "nothing was measured". Only the total uses
// it: a total that rounds up still leaves room for the phases below it.
func msCeil(d time.Duration) int64 {
	ms := d.Milliseconds()
	if ms == 0 && d > 0 {
		return 1
	}
	return ms
}

// fillTiming gives overhead whatever the phases did not account for, so the
// rows on the page always add up to the total. The phases are truncated to the
// millisecond, which keeps their sum at or below the total; if it ever is not,
// the total wins, because it is the number the run actually measured.
func fillTiming(t *Timing, total int64) {
	phases := t.PreflightMS + t.StartupMS + t.RestoreMS + t.VerifyMS + t.CleanupMS
	if phases > total {
		t.PreflightMS = total
		t.StartupMS, t.RestoreMS, t.VerifyMS, t.CleanupMS = 0, 0, 0, 0
		phases = total
	}
	t.OverheadMS = total - phases
}

func newRunID() string {
	return "sk-" + time.Now().UTC().Format("20060102T150405Z") + "-" + randomToken(3)
}

func summarizeErrors(errs []RestoreError) string {
	var bits []string
	seen := map[string]bool{}
	for _, e := range errs {
		k := e.Message
		if seen[k] {
			continue
		}
		seen[k] = true
		if e.Object != "" {
			bits = append(bits, e.Object+": "+e.Message)
		} else {
			bits = append(bits, e.Message)
		}
		if len(bits) >= 5 {
			break
		}
	}
	return strings.Join(bits, "; ")
}

func firstObject(errs []RestoreError) string {
	for _, e := range errs {
		if e.Object != "" {
			return e.Object
		}
	}
	return ""
}

// isToolMissing reports whether the client binary itself could not be started,
// as opposed to the dump or the server being wrong.
func isToolMissing(msg string) bool {
	lower := strings.ToLower(msg)
	return strings.Contains(lower, "executable file not found") ||
		strings.Contains(lower, "no such file or directory") && strings.Contains(lower, "exec")
}

// isPullFailure reports whether docker could not get the image at all, as
// opposed to getting it and failing to start a server from it.
func isPullFailure(msg string) bool {
	lower := strings.ToLower(msg)
	for _, s := range []string{
		"pull access denied",
		"manifest unknown",
		"no such image",
		"not found: manifest",
		"error pulling image",
		"failed to pull",
		"unable to find image",
		"image not found",
	} {
		if strings.Contains(lower, s) {
			return true
		}
	}
	return false
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// WriteReports writes the JSON report and the HTML page and fills Artifacts.
func WriteReports(rep *Report, jsonPath, htmlPath string) error {
	if jsonPath == "" {
		jsonPath = filepath.Join(".", "sparekeydb-"+rep.Run.ID+".json")
	}
	if htmlPath == "" {
		htmlPath = strings.TrimSuffix(jsonPath, filepath.Ext(jsonPath)) + ".html"
	}
	// The paths belong in the report the moment it is written, so the file on
	// disk and the JSON embedded in the page are the same document. A path is
	// cleared again only if writing it failed, so a summary never points at a
	// path that was never written.
	// The HTML page is written first, so the JSON that names it is only written
	// when the page is actually on disk. Writing the JSON first let it name an
	// HTML file whose render or write then failed, and the summary repeated the
	// claim to the reader.
	// Both paths are in the report before anything is rendered. The page embeds
	// the report, and rendering before Artifacts.HTML was set left the embedded
	// copy saying artifacts.html: "" while the JSON beside it named the page:
	// two documents that were supposed to be the same one.
	rep.Artifacts = Artifacts{JSON: jsonPath, HTML: htmlPath}
	rep.syncOutcome()
	html, herr := RenderHTML(rep)
	if herr == nil {
		if werr := os.WriteFile(htmlPath, []byte(html), 0o644); werr != nil {
			herr = werr
		}
	}
	if herr != nil {
		// There is no page on disk, so no report may name one.
		rep.Artifacts.HTML = ""
	}
	b, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(jsonPath, append(b, '\n'), 0o644); err != nil {
		rep.Artifacts.JSON = ""
		return err
	}
	return herr
}
