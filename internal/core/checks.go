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
	ChecksumWant   map[string]string
	ChecksumRows   map[string]int64
	ChecksumSkip   map[string]string
	CrossVersion   bool
	SkipChecksums  bool
	TOC            *TOCHeader
	Manifest       *Manifest
}

const qTables = `SELECT n.nspname||'.'||c.relname FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace ` +
	`WHERE c.relkind IN ('r','p') AND n.nspname NOT IN ('pg_catalog','information_schema') ` +
	`AND n.nspname NOT LIKE 'pg_toast%' ORDER BY 1`

const qRowCounts = `SELECT n.nspname||'.'||c.relname||E'\t'||` +
	`(xpath('/row/c/text()', query_to_xml(format('SELECT count(*) AS c FROM %I.%I', n.nspname, c.relname), false, true, '')))[1]::text ` +
	`FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace ` +
	`WHERE c.relkind='r' AND n.nspname NOT IN ('pg_catalog','information_schema') ` +
	`AND n.nspname NOT LIKE 'pg_toast%' ORDER BY 1`

const qSequences = `SELECT format('%I.%I', schemaname, sequencename)||E'\t'||COALESCE(last_value,0) FROM pg_sequences ORDER BY 1`

const qSeqOwners = `SELECT format('%I.%I', sn.nspname, s.relname)||E'\t'||format('%I.%I', tn.nspname, t.relname)||E'\t'||` +
	`COALESCE((xpath('/row/m/text()', query_to_xml(format('SELECT max(%I) AS m FROM %I.%I', a.attname, tn.nspname, t.relname), false, true, '')))[1]::text,'') ` +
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

	add(c.checkConnect(ctx))
	add(c.checkVersion(ctx))
	add(c.checkTables(ctx))
	add(c.checkRowCounts(ctx))
	add(c.checkSequences(ctx))
	add(c.checkExtensions(ctx))
	add(c.checkChecksums(ctx))
	add(c.checkConstraints(ctx))
	add(c.checkCompleteness(ctx))

	return checks, reasons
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

func (c *Checker) checkTables(ctx context.Context) (Check, []Reason) {
	ch := newCheck("verify.tables", "Every table "+c.ref()+" had exists after restore")
	t0 := time.Now()
	out, err := c.Eng.Query(ctx, qTables)
	ch.DurationMS = time.Since(t0).Milliseconds()
	if err != nil {
		ch.Status = StatusSkip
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
		ch.Detail = fmt.Sprintf("%d of %d tables from %s are missing after restore", len(missing), len(expected), c.ref())
		reasons = append(reasons, Reason{Code: "verify.table_missing", Severity: SevFail,
			Message: ch.Detail, Detail: strings.Join(missing, ", "), Check: ch.ID, Object: strings.Join(missing, ", ")})
		reasons = append(reasons, Reason{Code: "verify.table_count_mismatch", Severity: SevFail,
			Message: fmt.Sprintf("dump has %d tables, restored database has %d", len(expected), len(expected)-len(missing)),
			Detail:  "", Check: ch.ID})
	case len(extra) > 0:
		ch.Status = StatusWarn
		ch.Detail = fmt.Sprintf("%d tables are in the restored database but not in %s", len(extra), c.ref())
	default:
		ch.Status = StatusPass
		ch.Detail = fmt.Sprintf("all %d tables from %s are present", len(expected), c.ref())
	}
	return ch, reasons
}

func (c *Checker) checkRowCounts(ctx context.Context) (Check, []Reason) {
	ch := newCheck("verify.rowcounts", "Row counts match "+c.ref())
	t0 := time.Now()
	out, err := c.Eng.Query(ctx, qRowCounts)
	ch.DurationMS = time.Since(t0).Milliseconds()
	if err != nil {
		ch.Status = StatusSkip
		ch.Detail = "could not count rows in the restored database: " + err.Error()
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

	var mismatches []RowCountItem
	var expTotal, actTotal int64
	compared := 0
	for table, want := range c.Exp.RowsByTable {
		got, ok := actual[stripQuotes(table)]
		if !ok {
			continue // absence is verify.tables' job
		}
		compared++
		expTotal += want
		actTotal += got
		if want != got {
			mismatches = append(mismatches, RowCountItem{
				Table: table, Expected: want, Actual: got, Delta: got - want, Status: StatusFail,
			})
		}
	}
	sort.Slice(mismatches, func(i, j int) bool {
		return absInt(mismatches[i].Delta) > absInt(mismatches[j].Delta)
	})

	ch.Expected = expTotal
	ch.Actual = actTotal
	ch.Unit = "rows"
	for _, m := range mismatches {
		ch.Items = append(ch.Items, m)
	}
	if compared == 0 {
		ch.Status = StatusSkip
		ch.Detail = "no table could be compared, the restored database has none of the dump's tables"
		return ch, nil
	}
	if len(mismatches) == 0 {
		ch.Status = StatusPass
		ch.Detail = fmt.Sprintf("all %d tables match %s row for row (%d rows)", compared, c.ref(), expTotal)
		return ch, nil
	}
	ch.Status = StatusFail
	ch.Detail = fmt.Sprintf("%d of %d tables %s a different row count than %s", len(mismatches), compared, haveHas(len(mismatches)), c.ref())
	var bits []string
	for _, m := range mismatches {
		bits = append(bits, fmt.Sprintf("%s %d vs %d", m.Table, m.Expected, m.Actual))
	}
	return ch, []Reason{{Code: "verify.rowcount_mismatch", Severity: SevFail,
		Message: ch.Detail, Detail: strings.Join(bits, "; "), Check: ch.ID}}
}

func (c *Checker) checkSequences(ctx context.Context) (Check, []Reason) {
	ch := newCheck("verify.sequences", "Sequence positions match "+c.ref())
	t0 := time.Now()
	out, err := c.Eng.Query(ctx, qSequences)
	ch.DurationMS = time.Since(t0).Milliseconds()
	if err != nil {
		ch.Status = StatusSkip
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
	if out2, err := c.Eng.Query(ctx, qSeqOwners); err == nil {
		for _, line := range splitLines(out2) {
			parts := strings.Split(line, "\t")
			if len(parts) < 2 {
				continue
			}
			owner[stripQuotes(parts[0])] = parts[1]
			if len(parts) > 2 && parts[2] != "" {
				if n, err := strconv.ParseInt(strings.TrimSpace(parts[2]), 10, 64); err == nil {
					tableMax[stripQuotes(parts[0])] = n
				}
			}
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
		ch.Status = StatusPass
		ch.Detail = fmt.Sprintf("all %d sequence positions match %s", len(items), c.ref())
		return ch, nil
	}
	ch.Status = StatusFail
	ch.Detail = fmt.Sprintf("%d of %d sequences are behind", fails, len(items))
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
	reasons = append(reasons, Reason{Code: "verify.sequence_mismatch", Severity: SevFail,
		Message: ch.Detail, Detail: strings.Join(bits, "; "), Check: ch.ID})
	return ch, reasons
}

func (c *Checker) checkExtensions(ctx context.Context) (Check, []Reason) {
	ch := newCheck("verify.extensions", "Every extension "+c.ref()+" had is installed")
	t0 := time.Now()
	out, err := c.Eng.Query(ctx, qExtensions)
	ch.DurationMS = time.Since(t0).Milliseconds()
	if err != nil {
		ch.Status = StatusSkip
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

	if c.SkipChecksums || len(c.ChecksumTables) == 0 {
		ch.Status = StatusSkip
		ch.Detail = "no table was small enough to checksum; set --checksum-tables to force one, or capture a manifest with --digests"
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
	ch.Actual = fmt.Sprintf("%d of %d tables match", len(items)-len(bad), len(items))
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
		ch.Detail = fmt.Sprintf("%d %s match the %s byte for byte", len(items), plural(len(items), "table", "tables"), c.dataReference())
		return ch, nil
	}
	if c.CrossVersion {
		ch.Status = StatusWarn
		ch.Detail = fmt.Sprintf("%d of %d tables differ; the dump and the server are different major versions, so type formatting can differ", len(bad), len(items))
		return ch, nil
	}
	ch.Status = StatusFail
	ch.Detail = fmt.Sprintf("%d of %d tables %s different data than %s", len(bad), len(items), haveHas(len(bad)), c.ref())
	return ch, []Reason{{Code: "verify.checksum_mismatch", Severity: SevFail,
		Message: ch.Detail, Detail: strings.Join(bad, ", "), Check: ch.ID, Object: strings.Join(bad, ", ")}}
}

func (c *Checker) hashRestoredTable(ctx context.Context, table string) (string, error) {
	rc, err := c.Eng.CopyOut(ctx, table)
	if err != nil {
		return "", err
	}
	defer rc.Close()
	sum, _, err := hashCopyReader(rc)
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

	out, err := c.Eng.Query(ctx, qConstraints)
	if err != nil {
		ch.Status = StatusSkip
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
	// dump's own list is what says whether it landed.
	var missing []string
	if c.TOC != nil {
		if have, err := c.Eng.Query(ctx, qIndexNames); err == nil {
			missing = append(missing, missingNames(c.TOC.IndexNames, have, "index")...)
		}
		if have, err := c.Eng.Query(ctx, qConstraintNames); err == nil {
			missing = append(missing, missingNames(c.TOC.ConstraintNames, have, "constraint")...)
		}
	}
	for _, m := range missing {
		ch.Items = append(ch.Items, TableItem{Table: m, Status: StatusFail})
	}

	expected := "0 invalid"
	if c.TOC != nil {
		expected = fmt.Sprintf("0 invalid, %d indexes and %d constraints present",
			len(c.TOC.IndexNames), len(c.TOC.ConstraintNames))
	}
	actual := fmt.Sprintf("%d invalid indexes, %d unvalidated constraints, %d missing",
		badIdx, badCon, len(missing))
	ch.Expected = expected
	ch.Actual = actual

	if len(missing) == 0 && badIdx == 0 && badCon == 0 {
		ch.Status = StatusPass
		ch.Detail = "every index and constraint is valid"
		return ch, nil
	}
	ch.Status = StatusFail
	switch {
	case len(missing) > 0:
		ch.Detail = fmt.Sprintf("%d %s in the dump did not land: %s",
			len(missing), plural(len(missing), "index or constraint", "indexes or constraints"), strings.Join(missing, ", "))
	case badIdx > 0:
		ch.Detail = fmt.Sprintf("%d indexes are marked invalid", badIdx)
	default:
		ch.Detail = fmt.Sprintf("%d constraints are not validated", badCon)
	}
	return ch, []Reason{{Code: "verify.constraints_invalid", Severity: SevFail,
		Message: "the restored database is missing indexes or constraints the dump contains",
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
	ch.Actual = fmt.Sprintf("%d tables, %d rows, %d sequences",
		len(m.Tables), m.RowsTotal, len(m.Sequences))
	ch.Detail = fmt.Sprintf("the restored database matches a manifest taken on %s at %s",
		orDash(m.Source.Database), orDash(m.CapturedAt))
	if len(m.Digests) > 0 {
		ch.Detail += fmt.Sprintf(", with data digests on %d tables", len(m.Digests))
	}
	ch.Status = StatusPass

	// Ordering matters. A manifest taken after the dump can hold rows the dump
	// cannot have, and a manifest taken long before it can miss rows the dump
	// does have. Both would show up as mismatches that are not the backup's
	// fault, so they are called out here rather than left to the counts.
	if c.Dump != nil {
		mt, mok := parseLooseTime(m.CapturedAt)
		dt, dok := parseLooseTime(c.Dump.Date)
		switch {
		case mok && dok && mt.After(dt):
			ch.Status = StatusWarn
			ch.Detail = "the manifest was captured after the dump was taken, so its counts may include rows the dump cannot have"
			return ch, []Reason{{Code: "manifest.after_dump", Severity: SevWarn,
				Message: "the manifest was captured after the dump",
				Detail:  "captured " + m.CapturedAt + ", dump taken " + c.Dump.Date,
				Check:   ch.ID}}
		case mok && dok && dt.Sub(mt) > time.Hour:
			ch.Status = StatusWarn
			ch.Detail = "the manifest was captured " + shortDuration(dt.Sub(mt)) + " before the dump; rows changed in between will show as mismatches"
			return ch, []Reason{{Code: "manifest.stale", Severity: SevWarn,
				Message: "the manifest is older than the dump by " + shortDuration(dt.Sub(mt)),
				Detail:  "captured " + m.CapturedAt + ", dump taken " + c.Dump.Date + "; capture immediately before pg_dump for a clean comparison",
				Check:   ch.ID}}
		}
	}
	return ch, nil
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
