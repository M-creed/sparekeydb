package core

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Expectations is what should land, from the dump itself or from a manifest
// taken on the source database.
type Expectations struct {
	Source      string
	Tables      []string
	RowsByTable map[string]int64
	RowsTotal   int64
	Extensions  []string
	Setvals     map[string]int64
}

type Checker struct {
	Eng            Engine
	Dump           *DumpInfo
	Exp            *Expectations
	ChecksumTables []string
	// ChecksumRequested is what --checksum-tables named, before the plan
	// dropped the tables that could not be compared. It lets a skip say the
	// flag matched nothing instead of telling the user to set the flag.
	ChecksumRequested []string
	// ChecksumIdent maps a table's plain name to the identifier COPY needs.
	ChecksumIdent map[string]string
	ChecksumWant  map[string]string
	ChecksumRows  map[string]int64
	// DumpRows is what the dump itself says each table holds, so a manifest
	// table with no expected count can still be compared with something.
	DumpRows map[string]int64
	// DumpObjects is what the dump's own statements say it holds, used when
	// there is no archive listing: a plain SQL dump has no listing to read.
	DumpObjects *TOCHeader
	// ChecksumFromManifest records where the checksum plan came from: the
	// manifest's digests, or the dump's own sample.
	ChecksumFromManifest bool
	// DumpUnreliable is set when the dump's own text could not be read to the
	// end of a statement. Anything derived from it is partial, so the checks
	// that use it say they could not run instead of comparing against half a
	// dump.
	DumpUnreliable string
	ChecksumSkip   map[string]string
	CrossVersion   bool
	SkipChecksums  bool
	TOC            *TOCHeader
	Manifest       *Manifest
}

const qTables = `SELECT n.nspname||'.'||c.relname FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace ` +
	`WHERE c.relkind IN ('r','p') AND n.nspname NOT IN ('pg_catalog','information_schema') ` +
	`AND n.nspname NOT LIKE 'pg_toast%' ORDER BY 1`

// qCountableTables lists every ordinary table twice: once as an identifier that
// can be pasted into a query, once as the plain name the report uses.
//
// Counting used to go through query_to_xml, which needs a server built with
// libxml. libxml is optional in PostgreSQL, so on a server without it the count
// query failed and the check was skipped -- and a drill whose row counts were
// never taken still came out PASS. Counting is now generated SQL, which every
// server can run.
const qCountableTables = `SELECT format('%I.%I', n.nspname, c.relname)||E'\t'||(n.nspname||'.'||c.relname) ` +
	`FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace ` +
	`WHERE c.relkind='r' AND n.nspname NOT IN ('pg_catalog','information_schema') ` +
	`AND n.nspname NOT LIKE 'pg_toast%' ORDER BY 1`

// countedTable is one table the server can count.
type countedTable struct {
	ident string // schema.table, quoted where PostgreSQL needs it
	name  string // schema.table, as the report and the manifest write it
}

// queryFunc runs one statement and returns its tab-separated text. The restored
// database and the capture source answer the same questions through different
// engines, so the counting helpers take a query instead of an engine.
type queryFunc func(sql string) (string, error)

// countableTables asks the restored database which tables it holds.
func countableTables(ctx context.Context, eng Engine) ([]countedTable, error) {
	return countableTablesWith(func(sql string) (string, error) { return eng.Query(ctx, sql) })
}

func countableTablesWith(query queryFunc) ([]countedTable, error) {
	out, err := query(qCountableTables)
	if err != nil {
		return nil, err
	}
	var tables []countedTable
	for _, line := range splitLines(out) {
		parts := strings.SplitN(line, "\t", 2)
		if len(parts) != 2 {
			continue
		}
		tables = append(tables, countedTable{ident: parts[0], name: stripQuotes(parts[1])})
	}
	return tables, nil
}

// countsQuery builds one statement that counts every table in a single round
// trip. The first column is the index into tables, so the answer is matched by
// position instead of by name and does not depend on row order. Both columns go
// out as one tab-separated text value, because psql prints two columns with a
// pipe and every parser here reads tabs.
func countsQuery(tables []countedTable) string {
	var b strings.Builder
	for i, t := range tables {
		if i > 0 {
			b.WriteString(" UNION ALL ")
		}
		fmt.Fprintf(&b, "SELECT %d::text||E'\\t'||count(*)::text FROM %s", i, t.ident)
	}
	return b.String()
}

// countRows returns exact row counts keyed by the plain table name.
func countRows(ctx context.Context, eng Engine, tables []countedTable) (map[string]int64, error) {
	return countRowsWith(func(sql string) (string, error) { return eng.Query(ctx, sql) }, tables)
}

func countRowsWith(query queryFunc, tables []countedTable) (map[string]int64, error) {
	counts := make(map[string]int64, len(tables))
	if len(tables) == 0 {
		return counts, nil
	}
	out, err := query(countsQuery(tables))
	if err != nil {
		return nil, err
	}
	for _, line := range splitLines(out) {
		parts := strings.SplitN(line, "\t", 2)
		if len(parts) != 2 {
			continue
		}
		idx, err := strconv.Atoi(strings.TrimSpace(parts[0]))
		if err != nil || idx < 0 || idx >= len(tables) {
			continue
		}
		n, err := strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 64)
		if err != nil {
			continue
		}
		counts[tables[idx].name] = n
	}
	return counts, nil
}

const qSequences = `SELECT format('%I.%I', schemaname, sequencename)||E'\t'||COALESCE(last_value,0) FROM pg_sequences ORDER BY 1`

// qSeqOwners names, for every sequence, the table and column it belongs to.
// The owning table's max value is asked for separately, as generated SQL: the
// query_to_xml version needed libxml and failed on servers built without it.
const qSeqOwners = `SELECT format('%I.%I', sn.nspname, s.relname)||E'\t'||format('%I.%I', tn.nspname, t.relname)||E'\t'||format('%I', a.attname) ` +
	`FROM pg_class s JOIN pg_namespace sn ON sn.oid=s.relnamespace ` +
	`JOIN pg_depend d ON d.objid=s.oid AND d.classid='pg_class'::regclass AND d.refclassid='pg_class'::regclass AND d.deptype IN ('a','i') ` +
	`JOIN pg_class t ON t.oid=d.refobjid JOIN pg_namespace tn ON tn.oid=t.relnamespace ` +
	`JOIN pg_attribute a ON a.attrelid=t.oid AND a.attnum=d.refobjsubid ` +
	`WHERE s.relkind='S' AND sn.nspname NOT IN ('pg_catalog','information_schema')`

const qExtensions = `SELECT extname FROM pg_extension ORDER BY 1`

const qSchemas = `SELECT nspname FROM pg_namespace WHERE nspname NOT IN ('pg_catalog','information_schema') ` +
	`AND nspname NOT LIKE 'pg_toast%' AND nspname NOT LIKE 'pg_temp%' ORDER BY 1`

const qTableSizes = `SELECT n.nspname||'.'||c.relname||E'\t'||pg_total_relation_size(c.oid) ` +
	`FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE c.relkind='r' ` +
	`AND n.nspname NOT IN ('pg_catalog','information_schema') AND n.nspname NOT LIKE 'pg_toast%' ORDER BY 1`

const qIndexNames = `SELECT c.relname FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace ` +
	`WHERE c.relkind='i' AND n.nspname NOT IN ('pg_catalog','information_schema') ` +
	`AND n.nspname NOT LIKE 'pg_toast%' ORDER BY 1`

const qConstraintNames = `SELECT conname FROM pg_constraint WHERE connamespace IN ` +
	`(SELECT oid FROM pg_namespace WHERE nspname NOT IN ('pg_catalog','information_schema')) ORDER BY 1`

const qConstraints = `SELECT (SELECT count(*) FROM pg_index i JOIN pg_class c ON c.oid=i.indexrelid ` +
	`JOIN pg_namespace n ON n.oid=c.relnamespace WHERE NOT i.indisvalid ` +
	`AND n.nspname NOT IN ('pg_catalog','information_schema'))::text||'|'||` +
	`(SELECT count(*) FROM pg_constraint WHERE NOT convalidated)::text`

// RunAll executes the fixed check list in order. A check that cannot run is
// reported as skipped, never dropped.
func (c *Checker) RunAll(ctx context.Context) ([]Check, []Reason) {
	var checks []Check
	var reasons []Reason

	add := func(ch Check, rs []Reason) {
		checks = append(checks, ch)
		reasons = append(reasons, rs...)
	}

	// A cancelled run is not a broken backup. Once the context is done, the
	// remaining checks have not run, and they say so instead of each one failing
	// on the context error and adding up to a report that looks like corruption.
	interrupted := false
	stop := func(ch Check, rs []Reason) {
		if !interrupted && ctx.Err() != nil {
			interrupted = true
			reasons = append(reasons, Reason{Code: "verify.interrupted", Severity: SevError,
				Message: "the drill was interrupted before the checks finished",
				Detail:  ctx.Err().Error(), Check: ch.ID})
		}
		if ctx.Err() != nil {
			ch.Status = StatusSkip
			ch.FailedToRun = true
			ch.Detail = "the drill was interrupted before this check could run"
		}
		add(ch, rs)
	}

	stop(c.checkConnect(ctx))
	stop(c.checkVersion(ctx))
	stop(c.checkTables(ctx))
	stop(c.checkRowCounts(ctx))
	stop(c.checkSequences(ctx))
	stop(c.checkExtensions(ctx))
	stop(c.checkChecksums(ctx))
	stop(c.checkConstraints(ctx))
	stop(c.checkCompleteness(ctx))

	// The completeness claim summarizes the comparisons, so it cannot be
	// greener than they are: a row count that does not match is a dump that did
	// not hold everything the source had, whatever the manifest says. Folded
	// here, after every check has run, so each check stays a single question.
	foldCompleteness(checks)

	return checks, reasons
}

// comparisonCheckIDs are the checks that compare the restored database with the
// source, through the manifest when there is one. verify.completeness is their
// summary.
var comparisonCheckIDs = []string{
	"verify.tables", "verify.rowcounts", "verify.sequences",
	"verify.extensions", "verify.checksums", "verify.constraints",
}

// foldCompleteness moves verify.completeness to the worst status among the
// comparison checks, and names the ones that were not clean.
// completenessProven reports whether verify.completeness ended up clean: pass,
// or warn with a caveat about the manifest's timing. A fail means the checks
// contradicted the manifest, and a skip means there was nothing to compare.
func completenessProven(checks []Check) bool {
	for _, c := range checks {
		if c.ID == "verify.completeness" {
			return c.Status == StatusPass || c.Status == StatusWarn
		}
	}
	return false
}

func foldCompleteness(checks []Check) {
	idx := -1
	for i := range checks {
		if checks[i].ID == "verify.completeness" {
			idx = i
		}
	}
	if idx < 0 || checks[idx].Status == StatusSkip {
		// No manifest, or the check could not say anything: leave it alone. A
		// skip here is already handled by the verdict, not by this fold.
		return
	}
	// A skip is neutral when the check had nothing to compare: a source with no
	// sequences loses nothing by not comparing them. A skip that could not run
	// is different, and it is not allowed to leave completeness reading as
	// proven, because a comparison that did not happen proved nothing.
	rank := map[string]int{StatusPass: 0, StatusSkip: 0, StatusWarn: 1, StatusFail: 2}
	worst := StatusPass
	var named []string
	var couldNotRun []string
	for _, id := range comparisonCheckIDs {
		for _, ch := range checks {
			if ch.ID != id {
				continue
			}
			if ch.Status == StatusSkip && ch.FailedToRun {
				couldNotRun = append(couldNotRun, id)
				continue
			}
			if rank[ch.Status] > rank[worst] {
				worst = ch.Status
			}
			if ch.Status == StatusWarn || ch.Status == StatusFail {
				named = append(named, id+" "+ch.Status)
			}
		}
	}
	// A comparison that ran and disagreed is proof the dump is incomplete. A
	// check that never ran cannot undo that proof, so it steps the verdict down
	// only when nothing failed.
	if len(couldNotRun) > 0 && worst != StatusFail {
		checks[idx].Status = StatusSkip
		// The sentence is built before the comparisons are known and on its own
		// it says the restored database matched. It did not: nothing compared it.
		checks[idx].Detail = strings.Replace(checks[idx].Detail,
			"the restored database matches a manifest", "the restored database could not be compared with a manifest", 1)
		checks[idx].Detail += "; could not run: " + strings.Join(couldNotRun, ", ")
		return
	}
	switch worst {
	case StatusFail:
		checks[idx].Status = StatusFail
		// The sentence is built before the comparisons are known, and on its own
		// it says the restored database matched. It did not.
		checks[idx].Detail = strings.Replace(checks[idx].Detail,
			"the restored database matches a manifest", "the restored database does not match a manifest", 1)
		if len(named) > 0 {
			checks[idx].Detail += "; failed: " + strings.Join(named, ", ")
		}
		if len(couldNotRun) > 0 {
			checks[idx].Detail += "; could not run: " + strings.Join(couldNotRun, ", ")
		}
	case StatusWarn:
		checks[idx].Status = StatusWarn
		if len(named) > 0 {
			checks[idx].Detail += "; with warnings: " + strings.Join(named, ", ")
		}
	}
}

// ref names where the expectations came from, so no check claims to compare
// against the dump when it is really comparing against the source manifest.
func (c *Checker) ref() string {
	if c.Manifest != nil {
		return "the source"
	}
	return "the dump"
}

func newCheck(id, title string) Check {
	return Check{ID: id, Title: title, Items: []any{}}
}

func (c *Checker) checkConnect(ctx context.Context) (Check, []Reason) {
	ch := newCheck("verify.connect", "The restored database accepts queries")
	t0 := time.Now()
	got, err := c.Eng.Query(ctx, "SELECT 1")
	ch.DurationMS = time.Since(t0).Milliseconds()
	ch.Expected = "SELECT 1"
	if err != nil {
		// A cancelled context is not a broken backup: the user stopped the run.
		if ctx.Err() != nil {
			// The interrupt is reported once, by stop, with one message: this
			// check has nothing of its own to add.
			ch.Status = StatusSkip
			ch.FailedToRun = true
			ch.Detail = "the drill was interrupted before the restored database could be checked"
			return ch, nil
		}
		ch.Status = StatusFail
		ch.Actual = "connection failed"
		ch.Detail = err.Error()
		return ch, []Reason{{Code: "verify.connect_failed", Severity: SevFail,
			Message: "the restored database did not answer a query", Detail: err.Error(), Check: ch.ID}}
	}
	ch.Status = StatusPass
	ch.Actual = got
	return ch, nil
}

func majorOf(v string) int {
	v = strings.TrimSpace(v)
	i := 0
	for i < len(v) && v[i] >= '0' && v[i] <= '9' {
		i++
	}
	if i == 0 {
		return 0
	}
	n, _ := strconv.Atoi(v[:i])
	return n
}

func versionNum(v string) int {
	parts := strings.SplitN(strings.TrimSpace(v), ".", 3)
	if len(parts) < 2 {
		return 0
	}
	maj, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
	min, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err1 != nil || err2 != nil {
		return 0
	}
	return maj*10000 + min
}

func (c *Checker) checkVersion(ctx context.Context) (Check, []Reason) {
	ch := newCheck("verify.version", "Dump version is compatible with the restore server")
	t0 := time.Now()
	srv, err := c.Eng.ServerVersion(ctx)
	ch.DurationMS = time.Since(t0).Milliseconds()
	dumpV := ""
	if c.Dump != nil {
		dumpV = c.Dump.DumpedFrom
	}
	shortDump, shortSrv := shortVersion(dumpV), shortVersion(srv)
	ch.Expected = fmt.Sprintf("dump %s <= server %s", orDash(shortDump), orDash(shortSrv))
	ch.Actual = fmt.Sprintf("dump %s, server %s", orDash(shortDump), orDash(shortSrv))
	if err != nil {
		ch.Status = StatusSkip
		ch.FailedToRun = true
		ch.Detail = "could not read the server version: " + err.Error()
		return ch, nil
	}
	if dumpV == "" {
		ch.Status = StatusSkip
		ch.Detail = "the dump header does not record the source server version"
		return ch, nil
	}
	dm, sm := majorOf(dumpV), majorOf(srv)
	switch {
	case dm == 0 || sm == 0:
		ch.Status = StatusSkip
		ch.FailedToRun = true
		ch.Detail = "could not parse one of the versions"
		return ch, nil
	case dm > sm:
		ch.Status = StatusFail
		ch.Detail = fmt.Sprintf("the dump comes from PostgreSQL %d but the target is %d; a newer dump cannot be restored by an older server", dm, sm)
		return ch, []Reason{{Code: "version.dump_newer_than_server", Severity: SevFail,
			Message: fmt.Sprintf("the dump is from PostgreSQL %d and the restore server is %d", dm, sm),
			Detail:  ch.Detail, Check: ch.ID, Object: "dump"}}
	case dm < sm:
		ch.Status = StatusWarn
		ch.Detail = fmt.Sprintf("dump from PostgreSQL %d restored into %d; allowed, but type formatting and planner behaviour can differ", dm, sm)
		return ch, []Reason{{Code: "version.major_mismatch", Severity: SevWarn,
			Message: fmt.Sprintf("the dump is from PostgreSQL %d and the restore server is %d", dm, sm),
			Detail:  ch.Detail, Check: ch.ID, Object: "dump"}}
	}
	ch.Status = StatusPass
	ch.Detail = "same major version"
	return ch, nil
}

// dumpUnreliable reports the check as one that could not run when the dump was
// not read reliably. Partial counts are never published as if they were the
// dump's contents.
// dumpUnreliableIfFromDump applies the guard only when this check's
// expectations came from the dump's own text. A manifest-sourced expectation is
// not affected by a partial parse, and reporting it as unrun would be its own
// false claim.
func (c *Checker) dumpUnreliableIfFromDump(ch Check) (Check, bool) {
	if c.Exp == nil || c.Exp.Source != "dump" {
		return ch, false
	}
	return c.dumpUnreliable(ch)
}

func (c *Checker) dumpUnreliable(ch Check) (Check, bool) {
	if c.DumpUnreliable == "" {
		return ch, false
	}
	ch.Status = StatusSkip
	ch.FailedToRun = true
	ch.Detail = "the dump could not be read reliably: " + c.DumpUnreliable
	return ch, true
}

func (c *Checker) checkTables(ctx context.Context) (Check, []Reason) {
	ch := newCheck("verify.tables", "Every table "+c.ref()+" had exists after restore")
	if ch, done := c.dumpUnreliable(ch); done {
		return ch, nil
	}
	t0 := time.Now()
	out, err := c.Eng.Query(ctx, qTables)
	ch.DurationMS = time.Since(t0).Milliseconds()
	if err != nil {
		ch.Status = StatusSkip
		ch.FailedToRun = true
		ch.Detail = "could not list tables in the restored database: " + err.Error()
		return ch, nil
	}
	actual := map[string]string{}
	for _, line := range splitLines(out) {
		actual[stripQuotes(line)] = line
	}
	expected := map[string]string{}
	for _, t := range c.Exp.Tables {
		expected[stripQuotes(t)] = t
	}
	var missing, extra []string
	for k, t := range expected {
		if _, ok := actual[k]; !ok {
			missing = append(missing, t)
		}
	}
	for k, t := range actual {
		if _, ok := expected[k]; !ok {
			extra = append(extra, t)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)

	ch.Expected = len(expected)
	ch.Actual = len(expected) - len(missing)
	ch.Unit = "tables"
	for _, m := range missing {
		ch.Items = append(ch.Items, TableItem{Table: m, Status: StatusFail})
	}
	for _, e := range extra {
		ch.Items = append(ch.Items, TableItem{Table: e, Status: StatusWarn})
	}

	var reasons []Reason
	switch {
	case len(missing) > 0:
		ch.Status = StatusFail
		ch.Detail = fmt.Sprintf("%d of %d %s from %s %s missing after restore",
			len(missing), len(expected), plural(len(expected), "table", "tables"), c.ref(),
			plural(len(missing), "is", "are"))
		reasons = append(reasons, Reason{Code: "verify.table_missing", Severity: SevFail,
			Message: ch.Detail, Detail: strings.Join(missing, ", "), Check: ch.ID, Object: strings.Join(missing, ", ")})
		reasons = append(reasons, Reason{Code: "verify.table_count_mismatch", Severity: SevFail,
			Message: fmt.Sprintf("dump has %d tables, restored database has %d", len(expected), len(expected)-len(missing)),
			Detail:  "", Check: ch.ID})
	case len(extra) > 0:
		// A table the dump holds and the source did not is the signature of a
		// manifest captured on another database. The run cannot call that a
		// clean pass, and the sentence has to end with what to do about it.
		ch.Status = StatusWarn
		ch.Detail = fmt.Sprintf("%d %s in the restored database but not in %s; capture the manifest against the same database this dump came from",
			len(extra), plural(len(extra), "table is", "tables are"), c.ref())
		reasons = append(reasons, Reason{Code: "verify.table_extra", Severity: SevWarn,
			Message: ch.Detail, Detail: strings.Join(extra, ", "), Check: ch.ID, Object: strings.Join(extra, ", ")})
	default:
		ch.Status = StatusPass
		ch.Detail = fmt.Sprintf("%s%d %s from %s %s present", allPrefix(len(expected)),
			len(expected), plural(len(expected), "table", "tables"), c.ref(),
			plural(len(expected), "is", "are"))
	}
	return ch, reasons
}

func (c *Checker) checkRowCounts(ctx context.Context) (Check, []Reason) {
	t0 := time.Now()
	ch, reasons := c.checkRowCountsInner(ctx)
	ch.DurationMS = time.Since(t0).Milliseconds()
	return ch, reasons
}

func (c *Checker) checkRowCountsInner(ctx context.Context) (Check, []Reason) {
	ch := newCheck("verify.rowcounts", "Row counts match "+c.ref())
	if ch, done := c.dumpUnreliable(ch); done {
		return ch, nil
	}
	ch.Expected = int64(0)
	ch.Actual = int64(0)
	ch.Unit = "rows"
	// A manifest that names a table and carries no count for it cannot prove
	// that table's rows. That is not a clean pass, and it is also not a reason
	// to stop comparing: every table that does have a count is still compared,
	// and a table with no manifest count is compared with the dump's own count
	// when the dump has one.
	uncounted := uncountedTables(c.Exp)
	if len(c.Exp.Tables) == 0 && len(c.Exp.RowsByTable) == 0 {
		// No tables and no counts: the source held nothing to count.
		ch.Status = StatusPass
		ch.Detail = c.ref() + " lists no tables to count"
		return ch, nil
	}

	tables, err := countableTables(ctx, c.Eng)
	if err != nil {
		ch.Status = StatusSkip
		ch.FailedToRun = true
		ch.Detail = "could not list the restored database's tables: " + err.Error()
		return ch, nil
	}

	// Only the tables the expectations name are counted, and only when the
	// restored database actually has them: a missing table is verify.tables' job.
	// The list comes from the table names, not from the counts, so a table the
	// manifest names without a count is still counted on the restored side.
	expected := map[string]bool{}
	for _, table := range c.Exp.Tables {
		expected[stripQuotes(table)] = true
	}
	for table := range c.Exp.RowsByTable {
		expected[stripQuotes(table)] = true
	}
	var want []countedTable
	for _, t := range tables {
		if expected[t.name] {
			want = append(want, t)
		}
	}
	if len(want) == 0 {
		ch.Status = StatusSkip
		ch.Detail = "no table could be compared: the restored database has none of the tables " + c.ref() + " names"
		return ch, nil
	}
	actual, err := countRows(ctx, c.Eng, want)
	if err != nil {
		ch.Status = StatusSkip
		ch.FailedToRun = true
		ch.Detail = "could not count rows in the restored database: " + err.Error()
		return ch, nil
	}

	var mismatches []RowCountItem
	var expTotal, actTotal int64
	compared := 0
	for table, wantN := range c.Exp.RowsByTable {
		got, ok := actual[stripQuotes(table)]
		if !ok {
			continue // absence is verify.tables' job
		}
		compared++
		expTotal += wantN
		actTotal += got
		if wantN != got {
			mismatches = append(mismatches, RowCountItem{
				Table: table, Expected: wantN, Actual: got, Delta: got - wantN, Status: StatusFail,
			})
		}
	}
	sort.Slice(mismatches, func(i, j int) bool {
		return absInt(mismatches[i].Delta) > absInt(mismatches[j].Delta)
	})

	for _, m := range mismatches {
		ch.Items = append(ch.Items, m)
	}
	// A table the manifest does not count is still compared with what the dump
	// itself says it holds. Those two numbers are the restore's own fidelity:
	// if they disagree, the restore lost rows no matter what the manifest says,
	// and that is a failure, not a warning.
	var fidelity []RowCountItem
	var sides []string
	var unmatched []string
	for _, table := range uncounted {
		restored := actual[stripQuotes(table)]
		dumpRows, ok := c.DumpRows[table]
		if !ok {
			dumpRows, ok = c.DumpRows[stripQuotes(table)]
		}
		switch {
		case !ok:
			unmatched = append(unmatched, table)
			sides = append(sides, table+": no expected count in the manifest and none in the dump, not compared")
		case dumpRows != restored:
			fidelity = append(fidelity, RowCountItem{
				Table: table, Expected: dumpRows, Actual: restored, Delta: restored - dumpRows, Status: StatusFail,
			})
			sides = append(sides, fmt.Sprintf("%s: the dump holds %d %s and the restored table has %d", table, dumpRows, plural(int(dumpRows), "row", "rows"), restored))
		default:
			sides = append(sides, fmt.Sprintf("%s: no expected count in the manifest, so the %d restored %s compared with the dump's own count and %s",
				table, restored, plural(int(restored), "row was", "rows were"), plural(int(restored), "matches", "match")))
			// A table compared against the dump was compared, so its rows count
			// towards the totals the report shows. They used to cover only the
			// tables the manifest counts, which is a subset of the comparison
			// the sentence beside them describes.
			expTotal += dumpRows
			actTotal += restored
		}
	}
	for _, f := range fidelity {
		ch.Items = append(ch.Items, f)
	}
	// The two totals are what the report shows as expected and actual rows, and
	// a table compared against the dump's own count is a comparison the run
	// made. Leaving it out of the totals made them describe a subset of the
	// tables the sentence next to them counted.
	for _, f := range fidelity {
		expTotal += f.Expected
		actTotal += f.Actual
	}

	ch.Expected = expTotal
	ch.Actual = actTotal

	// A measured mismatch outranks a table that could not be counted: the run
	// proved something, and proof does not become a warning because another
	// table was left uncounted.
	if len(mismatches) > 0 || len(fidelity) > 0 {
		ch.Status = StatusFail
		// The denominator has to be every table that was actually compared, not
		// only the ones the manifest counts, and the sentence has to say which
		// number came from where: a fidelity item was compared with the dump.
		total := compared + len(fidelity)
		ch.Detail = fmt.Sprintf("%d of %d compared %s %s a different row count (%d against %s, %d against the dump's own count)",
			len(mismatches)+len(fidelity), total, plural(total, "table", "tables"),
			plural(total, "has", "have"), len(mismatches), c.ref(), len(fidelity))
		var bits []string
		for _, m := range mismatches {
			bits = append(bits, fmt.Sprintf("%s %d vs %d", m.Table, m.Expected, m.Actual))
		}
		for _, f := range fidelity {
			bits = append(bits, fmt.Sprintf("%s the dump holds %d %s and the restored table has %d", f.Table, f.Expected, plural(int(f.Expected), "row", "rows"), f.Actual))
		}
		reasons := []Reason{{Code: "verify.rowcount_mismatch", Severity: SevFail,
			Message: ch.Detail, Detail: strings.Join(bits, "; "), Check: ch.ID}}
		if len(uncounted) > 0 {
			ch.Detail += "; " + strings.Join(sides, "; ")
			reasons = append(reasons, uncountedReason(uncounted, c.ref(), len(unmatched) < len(uncounted), c.Exp.Source == "manifest"))
		}
		return ch, reasons
	}
	if len(uncounted) > 0 {
		ch.Status = StatusSkip
		ch.FailedToRun = true
		ch.Detail = strings.Join(sides, "; ")
		return ch, []Reason{uncountedReason(uncounted, c.ref(), len(unmatched) < len(uncounted), c.Exp.Source == "manifest")}
	}
	ch.Status = StatusPass
	ch.Detail = fmt.Sprintf("%s%d %s %s %s row for row (%d %s)", allPrefix(compared),
		compared, plural(compared, "table", "tables"), plural(compared, "matches", "match"), c.ref(),
		expTotal, plural(int(expTotal), "row", "rows"))
	return ch, nil
}

// uncountedTables names the tables the expectations know about but hold no row
// count for, in a stable order.
func uncountedTables(exp *Expectations) []string {
	if exp == nil {
		return nil
	}
	var out []string
	for _, t := range exp.Tables {
		if _, ok := exp.RowsByTable[t]; ok {
			continue
		}
		if _, ok := exp.RowsByTable[stripQuotes(t)]; ok {
			continue
		}
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}

// uncountedReason is the warn that steps a run down when the expectations name
// tables they hold no count for: the rows were not compared, so the dump's
// completeness is not proven.
func uncountedReason(tables []string, ref string, comparedWithDump, fromManifest bool) Reason {
	// The sentence has to be true in both states: with a manifest the missing
	// count is the manifest's, without one it is the dump's own data section.
	detail := strings.Join(tables, ", ")
	message := ""
	if fromManifest {
		message = fmt.Sprintf("%d %s the manifest names %s no expected row count, so %s completeness is not proven",
			len(tables), plural(len(tables), "table", "tables"), plural(len(tables), "has", "have"),
			plural(len(tables), "its", "their"))
		detail += "; a manifest without a per-table count cannot prove that table is complete"
	} else {
		message = fmt.Sprintf("%d %s the dump %s no row count for, so %s completeness is not proven",
			len(tables), plural(len(tables), "table", "tables"), plural(len(tables), "carries", "carry"),
			plural(len(tables), "its", "their"))
		if !comparedWithDump {
			detail += "; the dump records no row count for that table, so nothing was compared for it"
		}
	}
	if comparedWithDump {
		detail += ", and where the dump had a count the rows were compared with the dump instead"
	}
	if fromManifest {
		detail += "; capture the manifest again against the source"
	}
	return Reason{
		Code:     "verify.rowcounts_uncounted",
		Severity: SevWarn,
		Message:  message,
		Detail:   detail,
		Check:    "verify.rowcounts",
		Object:   strings.Join(tables, ", "),
	}
}

func (c *Checker) checkSequences(ctx context.Context) (Check, []Reason) {
	ch := newCheck("verify.sequences", "Sequence positions match "+c.ref())
	if ch, done := c.dumpUnreliableIfFromDump(ch); done {
		return ch, nil
	}
	t0 := time.Now()
	out, err := c.Eng.Query(ctx, qSequences)
	ch.DurationMS = time.Since(t0).Milliseconds()
	if err != nil {
		ch.Status = StatusSkip
		ch.FailedToRun = true
		ch.Detail = "could not read sequences: " + err.Error()
		return ch, nil
	}
	actual := map[string]int64{}
	for _, line := range splitLines(out) {
		parts := strings.SplitN(line, "\t", 2)
		if len(parts) != 2 {
			continue
		}
		n, err := strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 64)
		if err != nil {
			continue
		}
		actual[stripQuotes(parts[0])] = n
	}

	// Owning table and its max value, when the sequence is owned by a column.
	owner := map[string]string{}
	tableMax := map[string]int64{}
	var notRun []string
	if out2, err := c.Eng.Query(ctx, qSeqOwners); err != nil {
		notRun = append(notRun, "the query that finds each sequence's owning table failed: "+err.Error())
	} else {
		type owned struct{ seq, table, column string }
		var rows []owned
		for _, line := range splitLines(out2) {
			parts := strings.Split(line, "\t")
			if len(parts) < 3 {
				continue
			}
			seq := stripQuotes(parts[0])
			owner[seq] = parts[1]
			rows = append(rows, owned{seq: seq, table: parts[1], column: parts[2]})
		}
		// One query per owning table. A single UNION used to carry them all,
		// which meant one column type with no max aggregate (jsonb, bytea, a
		// point) dropped the guard for every sequence at once. Each table now
		// answers for itself, and the ones that could not are named.
		var failed []string
		for _, r := range rows {
			q := fmt.Sprintf("SELECT coalesce(max(%s)::text,'') FROM %s", r.column, r.table)
			out3, err := c.Eng.Query(ctx, q)
			if err != nil {
				failed = append(failed, r.table+"."+r.column)
				continue
			}
			v := strings.TrimSpace(out3)
			if v == "" {
				continue
			}
			if n, err := strconv.ParseInt(v, 10, 64); err == nil {
				tableMax[r.seq] = n
			}
		}
		if len(failed) > 0 {
			notRun = append(notRun, fmt.Sprintf("the highest id could not be read from %d %s (%s), so those sequences were compared with %s alone",
				len(failed), plural(len(failed), "table", "tables"), strings.Join(failed, ", "), c.ref()))
		}
	}

	var items []SequenceItem
	var reasons []Reason
	for seq, want := range c.Exp.Setvals {
		key := stripQuotes(seq)
		got, ok := actual[key]
		if !ok {
			items = append(items, SequenceItem{Sequence: seq, ExpectedLastValue: want, ActualLastValue: 0, Status: StatusFail})
			continue
		}
		it := SequenceItem{Sequence: seq, Table: owner[key], ExpectedLastValue: want, ActualLastValue: got, Status: StatusPass}
		if got != want {
			it.Status = StatusFail
		} else if m, ok := tableMax[key]; ok && got < m {
			it.TableMax = &m
			it.Status = StatusFail
		}
		items = append(items, it)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Sequence < items[j].Sequence })

	fails := 0
	for _, it := range items {
		if it.Status == StatusFail {
			fails++
		}
	}
	ch.Expected = len(c.Exp.Setvals)
	ch.Actual = len(items) - fails
	ch.Unit = "sequences"
	for _, it := range items {
		if it.Status != StatusPass {
			ch.Items = append(ch.Items, it)
		}
	}
	if len(c.Exp.Setvals) == 0 {
		ch.Status = StatusSkip
		ch.Detail = fmt.Sprintf("%s sets no sequence positions", c.ref())
		return ch, nil
	}
	if fails == 0 {
		if len(notRun) > 0 {
			ch.Status = StatusSkip
			ch.FailedToRun = true
			ch.Detail = strings.Join(notRun, "; ")
			return ch, nil
		}
		ch.Status = StatusPass
		ch.Detail = fmt.Sprintf("%s%d sequence %s %s %s", allPrefix(len(items)),
			len(items), plural(len(items), "position", "positions"),
			plural(len(items), "matches", "match"), c.ref())
		return ch, nil
	}
	ch.Status = StatusFail
	ch.Detail = fmt.Sprintf("%d of %d %s %s behind", fails, len(items),
		plural(len(items), "sequence", "sequences"), plural(fails, "is", "are"))
	var bits []string
	for _, it := range items {
		if it.Status != StatusFail {
			continue
		}
		switch {
		case it.TableMax != nil && it.ActualLastValue == it.ExpectedLastValue:
			bits = append(bits, fmt.Sprintf("%s is at %d but %s holds ids up to %d", it.Sequence, it.ActualLastValue, it.Table, *it.TableMax))
		default:
			bits = append(bits, fmt.Sprintf("%s is at %d, %s says %d", it.Sequence, it.ActualLastValue, c.ref(), it.ExpectedLastValue))
		}
	}
	if len(notRun) > 0 {
		ch.Detail += "; " + strings.Join(notRun, "; ")
	}
	reasons = append(reasons, Reason{Code: "verify.sequence_mismatch", Severity: SevFail,
		Message: ch.Detail, Detail: strings.Join(bits, "; "), Check: ch.ID})
	return ch, reasons
}

func (c *Checker) checkExtensions(ctx context.Context) (Check, []Reason) {
	ch := newCheck("verify.extensions", "Every extension "+c.ref()+" had is installed")
	if ch, done := c.dumpUnreliableIfFromDump(ch); done {
		return ch, nil
	}
	t0 := time.Now()
	out, err := c.Eng.Query(ctx, qExtensions)
	ch.DurationMS = time.Since(t0).Milliseconds()
	if err != nil {
		ch.Status = StatusSkip
		ch.FailedToRun = true
		ch.Detail = "could not list extensions: " + err.Error()
		return ch, nil
	}
	have := map[string]bool{}
	for _, l := range splitLines(out) {
		have[strings.TrimSpace(l)] = true
	}
	var missing []string
	for _, e := range c.Exp.Extensions {
		if !have[e] {
			missing = append(missing, e)
			ch.Items = append(ch.Items, ExtensionItem{Extension: e, Status: StatusFail})
		}
	}
	sort.Strings(missing)
	ch.Expected = c.Exp.Extensions
	ch.Actual = nonMissing(c.Exp.Extensions, missing)
	if len(c.Exp.Extensions) == 0 {
		ch.Status = StatusSkip
		ch.Detail = fmt.Sprintf("%s installs no extensions", c.ref())
		return ch, nil
	}
	if len(missing) == 0 {
		ch.Status = StatusPass
		ch.Detail = fmt.Sprintf("%d %s from %s %s installed", len(c.Exp.Extensions), plural(len(c.Exp.Extensions), "extension", "extensions"), c.ref(), plural(len(c.Exp.Extensions), "is", "are"))
		return ch, nil
	}
	ch.Status = StatusFail
	ch.Detail = "missing: " + strings.Join(missing, ", ")
	return ch, []Reason{{Code: "verify.extension_missing", Severity: SevFail,
		Message: fmt.Sprintf("%d %s in the dump %s not installed after restore", len(missing), plural(len(missing), "extension", "extensions"), plural(len(missing), "is", "are")),
		Detail:  strings.Join(missing, ", "), Check: ch.ID, Object: strings.Join(missing, ", ")}}
}

func (c *Checker) checkChecksums(ctx context.Context) (Check, []Reason) {
	t0 := time.Now()
	ch, reasons := c.checkChecksumsInner(ctx)
	ch.DurationMS = time.Since(t0).Milliseconds()
	return ch, reasons
}

func (c *Checker) checkChecksumsInner(ctx context.Context) (Check, []Reason) {
	title := "Table data matches the dump"
	if c.Manifest != nil && len(c.Manifest.Digests) > 0 {
		title = "Table data matches the source"
	}
	ch := newCheck("verify.checksums", title)
	// Only a plan built from the dump's own sample is affected by a partial
	// parse. Where the plan came from is carried, not inferred from whether it
	// happens to be empty: a truncated stream still leaves a sample.
	if c.DumpUnreliable != "" && !c.ChecksumFromManifest {
		if ch, done := c.dumpUnreliable(ch); done {
			return ch, nil
		}
	}

	if c.SkipChecksums || len(c.ChecksumTables) == 0 {
		ch.Status = StatusSkip
		switch {
		case c.SkipChecksums:
			ch.Detail = "checksums were turned off with --no-checksum"
		case len(c.ChecksumRequested) > 0:
			// The flag was given and matched nothing, so nothing was compared.
			// Saying "no table was small enough" here would be wrong: the user
			// named the tables, and none of them could be compared.
			ch.Detail = "--checksum-tables named " + strings.Join(c.ChecksumRequested, ", ") +
				", and none of them could be compared, so no table data was checked"
		default:
			// --checksum-tables cannot force a table the sample left out: the
			// sample only holds tables whose data fit the per-table cap, and the
			// flag narrows that list rather than raising the cap. The advice has
			// to name a lever that exists.
			ch.Detail = "no table was small enough to checksum; the sample only covers tables whose data fits the per-table cap, so --checksum-tables cannot add one. Capture a manifest with --digests to compare data instead"
		}
		return ch, nil
	}
	var items []ChecksumItem
	var bad []string
	for _, table := range c.ChecksumTables {
		want, ok := c.ChecksumWant[table]
		if !ok {
			continue
		}
		got, err := c.hashRestoredTable(ctx, table)
		if err != nil {
			ch.Status = StatusSkip
			ch.FailedToRun = true
			ch.Detail = "could not read " + table + " back: " + err.Error()
			return ch, nil
		}
		it := ChecksumItem{Table: table, Algorithm: digestAlgorithm, Expected: want, Actual: got, Rows: c.ChecksumRows[table], Status: StatusPass}
		if want != got {
			it.Status = StatusFail
			bad = append(bad, table)
		}
		items = append(items, it)
	}
	ch.Expected = "sha256 of sorted COPY rows"
	ch.Actual = fmt.Sprintf("%d of %d %s %s", len(items)-len(bad), len(items),
		plural(len(items), "table", "tables"), plural(len(items)-len(bad), "matches", "match"))
	for _, it := range items {
		if it.Status != StatusPass {
			ch.Items = append(ch.Items, it)
		}
	}
	if len(items) == 0 {
		ch.Status = StatusSkip
		ch.Detail = "no sampled table had a dump-side checksum"
		return ch, nil
	}
	if len(bad) == 0 {
		ch.Status = StatusPass
		ch.Detail = fmt.Sprintf("%d %s %s the %s byte for byte", len(items),
			plural(len(items), "table", "tables"), plural(len(items), "matches", "match"), c.dataReference())
		return ch, nil
	}
	if c.CrossVersion {
		ch.Status = StatusWarn
		ch.Detail = fmt.Sprintf("%d of %d %s %s; the dump and the server are different major versions, so type formatting can differ",
			len(bad), len(items), plural(len(items), "table", "tables"), plural(len(bad), "differs", "differ"))
		// Allowed, but not proven: the bytes differ and the tool cannot tell a
		// formatting difference from lost data across major versions, so the run
		// may not end as a plain pass.
		return ch, []Reason{{Code: "verify.checksum_unverified", Severity: SevWarn,
			Message: ch.Detail,
			Detail:  strings.Join(bad, ", ") + "; the tables were compared byte for byte against " + c.ref() + ", and a difference across major versions can be formatting rather than lost data",
			Check:   ch.ID, Object: strings.Join(bad, ", ")}}
	}
	ch.Status = StatusFail
	ch.Detail = fmt.Sprintf("%d of %d %s %s different data than %s",
		len(bad), len(items), plural(len(items), "table", "tables"), haveHas(len(bad)), c.ref())
	return ch, []Reason{{Code: "verify.checksum_mismatch", Severity: SevFail,
		Message: ch.Detail, Detail: strings.Join(bad, ", "), Check: ch.ID, Object: strings.Join(bad, ", ")}}
}

func (c *Checker) hashRestoredTable(ctx context.Context, table string) (string, error) {
	ident := c.ChecksumIdent[table]
	if ident == "" {
		ident = quoteIdentPath(table)
	}
	rc, err := c.Eng.CopyOut(ctx, ident)
	if err != nil {
		return "", err
	}
	defer rc.Close()
	sum, _, err := hashCopyReader(rc)
	// A COPY that fails half way still returns the bytes it managed to send, and
	// hashing those would produce a digest of nothing in particular. Close
	// reports the exit status of psql, so its error decides whether the digest
	// counts.
	if cerr := rc.Close(); cerr != nil {
		if err == nil {
			err = cerr
		} else {
			err = fmt.Errorf("%v; %v", err, cerr)
		}
	}
	return sum, err
}

func (c *Checker) checkConstraints(ctx context.Context) (Check, []Reason) {
	t0 := time.Now()
	ch, reasons := c.checkConstraintsInner(ctx)
	ch.DurationMS = time.Since(t0).Milliseconds()
	return ch, reasons
}

func (c *Checker) checkConstraintsInner(ctx context.Context) (Check, []Reason) {
	ch := newCheck("verify.constraints", "Constraints and indexes are valid after restore")
	if ch, done := c.dumpUnreliable(ch); done {
		return ch, nil
	}

	out, err := c.Eng.Query(ctx, qConstraints)
	if err != nil {
		ch.Status = StatusSkip
		ch.FailedToRun = true
		ch.Detail = "could not inspect constraints: " + err.Error()
		return ch, nil
	}
	parts := strings.Split(strings.TrimSpace(out), "|")
	var badIdx, badCon int64
	if len(parts) == 2 {
		badIdx, _ = strconv.ParseInt(parts[0], 10, 64)
		badCon, _ = strconv.ParseInt(parts[1], 10, 64)
	}

	// An object that failed to restore is not invalid, it is absent, so the
	// dump's own list is what says whether it landed. Without that list this
	// half of the check did not run, and it may not read as if it had: a pass
	// here claimed the dump's indexes and constraints were all present when
	// nothing had compared them.
	// A plain SQL dump has no archive listing, but its own statements name the
	// indexes and constraints it holds, so the presence half can still run.
	// The archive listing prints a name with a space in it unquoted, so
	// "CONSTRAINT public Mixed Case Mixed Case_pkey postgres" cannot say where
	// the table ends and the constraint begins; the dump's own statements can.
	// They are preferred when they name any of these objects, and the listing
	// is the fallback for a dump whose statements could not be read.
	objects := c.TOC
	if objects == nil {
		objects = c.DumpObjects
	}
	// The archive listing prints a name with a space in it unquoted, so
	// "CONSTRAINT public Mixed Case Mixed Case_pkey postgres" cannot say where
	// the table ends and the constraint begins: it read the constraint as
	// "Case" and reported a healthy dump's constraint missing. The dump's own
	// statements name it without ambiguity, so they name the constraints
	// whenever they were read; the listing still says whether there was a list
	// to compare at all.
	constraintNames := []string{}
	indexNames := []string{}
	if objects != nil {
		constraintNames = objects.ConstraintNames
		indexNames = objects.IndexNames
	}
	if c.TOC != nil && c.DumpObjects != nil {
		if len(c.DumpObjects.ConstraintNames) > 0 {
			constraintNames = c.DumpObjects.ConstraintNames
		}
		if len(c.DumpObjects.IndexNames) > 0 {
			indexNames = c.DumpObjects.IndexNames
		}
	}
	var missing []string
	presenceChecked := true
	presenceNote := ""
	if objects == nil {
		presenceChecked = false
		presenceNote = "the archive listing was never read, so the dump's indexes and constraints could not be compared with the restored database"
	} else {
		if have, err := c.Eng.Query(ctx, qIndexNames); err != nil {
			presenceChecked = false
			presenceNote = "the restored database's index list could not be read: " + err.Error()
		} else {
			missing = append(missing, missingNames(indexNames, have, "index")...)
		}
		if have, err := c.Eng.Query(ctx, qConstraintNames); err != nil {
			presenceChecked = false
			if presenceNote != "" {
				presenceNote += "; "
			}
			presenceNote += "the restored database's constraint list could not be read: " + err.Error()
		} else {
			missing = append(missing, missingNames(constraintNames, have, "constraint")...)
		}
	}
	for _, m := range missing {
		ch.Items = append(ch.Items, TableItem{Table: m, Status: StatusFail})
	}

	expected := "0 invalid"
	if objects != nil {
		expected = fmt.Sprintf("0 invalid, %s and %s present",
			countPhrase(len(indexNames), "index", "indexes"),
			countPhrase(len(constraintNames), "constraint", "constraints"))
	}
	actual := fmt.Sprintf("%s, %s, %d missing",
		countPhrase(int(badIdx), "invalid index", "invalid indexes"),
		countPhrase(int(badCon), "unvalidated constraint", "unvalidated constraints"),
		len(missing))
	ch.Expected = expected
	ch.Actual = actual

	if len(missing) == 0 && badIdx == 0 && badCon == 0 {
		if !presenceChecked {
			ch.Status = StatusSkip
			ch.FailedToRun = true
			ch.Detail = presenceNote
			return ch, nil
		}
		ch.Status = StatusPass
		ch.Detail = "every index and constraint is valid"
		return ch, nil
	}
	ch.Status = StatusFail
	// One reason code covers three different faults, so the message has to come
	// from the branch that fired: an invalid index is not a missing object.
	message := ""
	switch {
	case len(missing) > 0:
		ch.Detail = fmt.Sprintf("%d %s in the dump did not land: %s",
			len(missing), plural(len(missing), "index or constraint", "indexes or constraints"), strings.Join(missing, ", "))
		message = "the restored database is missing indexes or constraints the dump contains"
	case badIdx > 0:
		ch.Detail = fmt.Sprintf("%d %s marked invalid", badIdx, plural(int(badIdx), "index is", "indexes are"))
		message = "indexes in the restored database are marked invalid"
	default:
		ch.Detail = fmt.Sprintf("%d %s not validated", badCon, plural(int(badCon), "constraint is", "constraints are"))
		message = "constraints in the restored database are not validated"
	}
	if !presenceChecked {
		ch.Detail += "; " + presenceNote
	}
	return ch, []Reason{{Code: "verify.constraints_invalid", Severity: SevFail,
		Message: message,
		Detail:  ch.Detail, Check: ch.ID}}
}

// checkCompleteness is the honest part of the verdict. Without a manifest the
// drill can prove the restore is faithful to the dump, and nothing more.
func (c *Checker) checkCompleteness(ctx context.Context) (Check, []Reason) {
	ch := newCheck("verify.completeness", "The dump held everything the source database had")
	t0 := time.Now()
	ch.DurationMS = time.Since(t0).Milliseconds()

	if c.Manifest == nil {
		ch.Status = StatusSkip
		ch.Expected = "a manifest captured on the source before pg_dump"
		ch.Actual = "no manifest"
		ch.Detail = "no manifest was supplied, so the restore was compared with the dump's own contents; that cannot show data the dump never had"
		return ch, nil
	}

	m := c.Manifest
	ch.Expected = "manifest captured " + orDash(m.CapturedAt)
	ch.Actual = fmt.Sprintf("%s, %s, %s",
		countPhrase(len(m.Tables), "table", "tables"),
		countPhrase(int(m.RowsTotal), "row", "rows"),
		countPhrase(len(m.Sequences), "sequence", "sequences"))
	ch.Detail = fmt.Sprintf("the restored database matches a manifest taken on %s at %s",
		orDash(m.Source.Database), orDash(m.CapturedAt))
	// The clause describes what this run compared, not what the manifest holds.
	// It used to say "with data digests on N tables" whenever the manifest
	// carried digests, including under --no-checksum, where no digest was
	// compared at all.
	switch {
	case c.SkipChecksums:
		ch.Detail += ", with no data digests compared (--no-checksum)"
	case len(c.ChecksumTables) > 0:
		ch.Detail += ", with data digests compared on " + countPhrase(len(c.ChecksumTables), "table", "tables")
	case len(m.Digests) > 0:
		ch.Detail += ", with no data digests compared"
	}
	ch.Status = StatusPass

	// Ordering matters. A manifest taken after the dump can hold rows the dump
	// cannot have, and a manifest taken long before it can miss rows the dump
	// does have. Both would show up as mismatches that are not the backup's
	// fault, so they are called out here rather than left to the counts.
	//
	// The two sides are not the same kind of value. The manifest records a real
	// instant in UTC. The archive records the dump host's wall clock with no
	// zone at all, so the instant it names is only known to within the range of
	// offsets a machine can have. Comparing the wall clock as though it were
	// UTC made the same dump look two hours older on a UTC machine than on a
	// Cairo one, which fired this warning on a dump taken one second after the
	// manifest. The comparison below covers the whole range instead: it warns
	// only when the gap holds for every offset the dump host could have used.
	if c.Dump != nil {
		mt, mok := parseLooseTime(m.CapturedAt)
		wt, wok := parseArchiveWallClock(c.Dump.Date)
		if mok && wok {
			earliest := wt.Add(-maxUTCOffset) // the dump host ran at UTC+14
			latest := wt.Add(-minUTCOffset)   // the dump host ran at UTC-12
			switch {
			case latest.Before(mt.Add(-time.Hour)):
				ch.Status = StatusWarn
				ch.Detail = "the manifest was captured after the dump was taken, so its counts may include rows the dump cannot have"
				return ch, []Reason{{Code: "manifest.after_dump", Severity: SevWarn,
					Message: "the manifest was captured after the dump",
					Detail:  "captured " + m.CapturedAt + ", dump taken " + c.Dump.Date,
					Check:   ch.ID}}
			case earliest.Sub(mt) > time.Hour:
				gap := earliest.Sub(mt)
				ch.Status = StatusWarn
				ch.Detail = "the manifest was captured at least " + shortDuration(gap) + " before the dump; rows changed in between will show as mismatches"
				return ch, []Reason{{Code: "manifest.stale", Severity: SevWarn,
					Message: "the manifest is older than the dump by at least " + shortDuration(gap),
					Detail:  "captured " + m.CapturedAt + ", dump taken " + c.Dump.Date + "; capture immediately before pg_dump for a clean comparison",
					Check:   ch.ID}}
			}
		}
	}
	return ch, nil
}

// The widest UTC offsets a machine can be set to: UTC-12 to UTC+14. A wall
// clock read without a zone can be that far from the instant it came from.
const (
	minUTCOffset = -12 * time.Hour
	maxUTCOffset = 14 * time.Hour
)

// parseArchiveWallClock reads a pg_restore archive timestamp as the wall clock
// it is. pg_dump records the dump host's local time and no zone, and pg_restore
// prints it back with the name of the zone on whichever machine reads it, so a
// trailing UTC or EET says nothing about the dump. The components are returned
// on a UTC clock, which carries the wall clock without claiming it happened at
// that instant.
func parseArchiveWallClock(v string) (time.Time, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return time.Time{}, false
	}
	f := strings.Fields(v)
	if n := len(f); n > 2 && isZoneToken(f[n-1]) {
		f = f[:n-1]
	}
	s := strings.Join(f, " ")
	for _, layout := range []string{
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05",
	} {
		if t, err := time.ParseInLocation(layout, s, time.UTC); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// isZoneToken reports whether a field is a zone name or an offset rather than
// part of the date: UTC, GMT, EET, +02, -0500, +02:00.
func isZoneToken(s string) bool {
	if s == "" {
		return false
	}
	if s[0] == '+' || s[0] == '-' {
		for _, r := range s[1:] {
			if (r < '0' || r > '9') && r != ':' {
				return false
			}
		}
		return true
	}
	for _, r := range s {
		if r < 'A' || r > 'Z' {
			return false
		}
	}
	return true
}

func shortDuration(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d seconds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%d minutes", int(d.Minutes()))
	default:
		return fmt.Sprintf("%d hours", int(d.Hours()))
	}
}

// dataReference names what the checksum comparison is against.
func (c *Checker) dataReference() string {
	if c.Manifest != nil && len(c.Manifest.Digests) > 0 {
		return "source"
	}
	return "dump"
}

func parseLooseTime(v string) (time.Time, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t, true
	}
	// pg_restore prints the archive date in this machine's local zone, with the
	// zone abbreviation, so it has to be read back in that same zone.
	if t, err := time.ParseInLocation("2006-01-02 15:04:05 MST", v, time.Local); err == nil {
		return t, true
	}
	for _, l := range []string{"2006-01-02 15:04:05 -0700", "2006-01-02 15:04:05"} {
		if t, err := time.ParseInLocation(l, v, time.Local); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func missingNames(expected []string, haveList string, kind string) []string {
	have := map[string]bool{}
	for _, l := range splitLines(haveList) {
		have[strings.TrimSpace(l)] = true
	}
	var out []string
	for _, e := range expected {
		if !have[e] {
			out = append(out, kind+" "+e)
		}
	}
	return out
}

// --- small helpers ------------------------------------------------------

func splitLines(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	raw := strings.Split(s, "\n")
	out := make([]string, 0, len(raw))
	for _, l := range raw {
		l = strings.TrimRight(l, "\r")
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}

func stripQuotes(s string) string { return strings.ReplaceAll(s, "\"", "") }

// allPrefix keeps the "all" only where it reads true: "all 5 tables" but not
// "all 1 table".
func allPrefix(n int) string {
	if n > 1 {
		return "all "
	}
	return ""
}

func haveHas(n int) string {
	if n == 1 {
		return "has"
	}
	return "have"
}

func shortVersion(v string) string {
	v = strings.TrimSpace(v)
	i := 0
	dots := 0
	for i < len(v) {
		c := v[i]
		if c >= '0' && c <= '9' {
			i++
			continue
		}
		if c == '.' && dots == 0 {
			dots++
			i++
			continue
		}
		break
	}
	return v[:i]
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func absInt(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

func nonMissing(all, missing []string) []string {
	skip := map[string]bool{}
	for _, m := range missing {
		skip[m] = true
	}
	var out []string
	for _, a := range all {
		if !skip[a] {
			out = append(out, a)
		}
	}
	return out
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
