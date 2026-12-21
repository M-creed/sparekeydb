package core

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"
)

// Manifest is what the source database held when the dump was taken.
//
// A dump made with --exclude-table-data, or a backup that silently stopped
// early, still restores cleanly and still matches its own contents. Only counts
// taken on the source, before pg_dump runs, can prove the dump is complete.
type Manifest struct {
	SchemaVersion string     `json:"schema_version"`
	Tool          string     `json:"tool"`
	CapturedAt    string     `json:"captured_at"`
	Source        SourceInfo `json:"source"`
	Tables        []string   `json:"tables"`
	// TableIdents maps the plain table name to the identifier PostgreSQL needs
	// in a statement: schema and table each quoted, so a mixed-case or
	// reserved-word name works. Without it a COPY of "MyTable" reads as mytable.
	TableIdents map[string]string `json:"table_idents,omitempty"`
	RowsByTable map[string]int64  `json:"rows_by_table"`
	RowsTotal   int64             `json:"rows_total"`
	Schemas     []string          `json:"schemas"`
	Extensions  []string          `json:"extensions"`
	Sequences   map[string]int64  `json:"sequences"`
	Digests     map[string]string `json:"digests,omitempty"`
	// DigestRequested is what --digest-tables named, so the manifest records the
	// request even when the source had no such table to hash.
	DigestRequested []string          `json:"digest_requested,omitempty"`
	DigestAlgorithm string            `json:"digest_algorithm,omitempty"`
	DigestSkipped   map[string]string `json:"digest_skipped,omitempty"`
}

type SourceInfo struct {
	DSNRedacted      string `json:"dsn_redacted"`
	Database         string `json:"database"`
	ServerVersion    string `json:"server_version"`
	ServerVersionNum int    `json:"server_version_num"`
	Encoding         string `json:"encoding"`
}

type CaptureOptions struct {
	Digests        bool
	DigestTables   []string
	DigestMaxBytes int64
	Logf           func(format string, a ...any)
}

const defaultDigestMaxBytes int64 = 512 << 20

// Capture reads the source database and writes what a complete dump must
// contain: the table list, per-table row counts, sequences, extensions and
// schemas, plus per-table data digests when asked for.
func Capture(ctx context.Context, dsn string, opts CaptureOptions) (*Manifest, error) {
	logf := opts.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	if opts.DigestMaxBytes <= 0 {
		opts.DigestMaxBytes = defaultDigestMaxBytes
	}

	eng, err := NewLocalEngine(dsn, "", "")
	if err != nil {
		return nil, err
	}

	m := &Manifest{
		SchemaVersion: ManifestSchemaVersion,
		Tool:          "sparekeydb " + ToolVersion,
		CapturedAt:    time.Now().UTC().Format(time.RFC3339),
		Source:        SourceInfo{DSNRedacted: redactDSN(dsn)},
		RowsByTable:   map[string]int64{},
		Sequences:     map[string]int64{},
		TableIdents:   map[string]string{},
	}

	logf("reading the source database")
	info, err := eng.queryDSN(ctx, dsn, `SELECT current_database()||E'\t'||current_setting('server_version')||E'\t'||current_setting('server_encoding')`)
	if err != nil {
		return nil, fmt.Errorf("cannot read the source database: %w", err)
	}
	f := strings.Split(info, "\t")
	if len(f) >= 3 {
		m.Source.Database = f[0]
		m.Source.ServerVersion = f[1]
		m.Source.ServerVersionNum = versionNum(f[1])
		m.Source.Encoding = f[2]
	}

	out, err := eng.queryDSN(ctx, dsn, qTables)
	if err != nil {
		return nil, err
	}
	m.Tables = splitLines(out)
	warnAboutCapture(m, logf)

	logf("counting rows")
	// The source is read through the DSN itself: the engine's own Query talks to
	// a scratch database that only a restore creates.
	query := func(sql string) (string, error) { return eng.queryDSN(ctx, dsn, sql) }
	tables, err := countableTablesWith(query)
	if err != nil {
		return nil, err
	}
	counts, err := countRowsWith(query, tables)
	if err != nil {
		return nil, err
	}
	for _, t := range tables {
		n, ok := counts[t.name]
		if !ok {
			continue
		}
		m.RowsByTable[t.name] = n
		m.TableIdents[t.name] = t.ident
		m.RowsTotal += n
	}

	out, err = eng.queryDSN(ctx, dsn, qSequences)
	if err != nil {
		return nil, err
	}
	for _, line := range splitLines(out) {
		parts := strings.SplitN(line, "\t", 2)
		if len(parts) != 2 {
			continue
		}
		var n int64
		if _, err := fmt.Sscanf(strings.TrimSpace(parts[1]), "%d", &n); err != nil {
			continue
		}
		m.Sequences[parts[0]] = n
	}

	out, err = eng.queryDSN(ctx, dsn, qExtensions)
	if err != nil {
		return nil, err
	}
	m.Extensions = splitLines(out)

	out, err = eng.queryDSN(ctx, dsn, qSchemas)
	if err != nil {
		return nil, err
	}
	m.Schemas = splitLines(out)

	if opts.Digests {
		captureDigests(ctx, eng, dsn, m, opts, logf)
	}
	return m, nil
}

func captureDigests(ctx context.Context, eng *LocalEngine, dsn string, m *Manifest, opts CaptureOptions, logf func(string, ...any)) {
	m.DigestAlgorithm = digestAlgorithm
	m.Digests = map[string]string{}
	m.DigestSkipped = map[string]string{}

	wanted := map[string]bool{}
	var requested []string
	for _, t := range opts.DigestTables {
		wanted[normalizeName(t)] = true
		requested = append(requested, stripQuotes(t))
	}
	sort.Strings(requested)
	m.DigestRequested = requested

	sizes := map[string]int64{}
	if out, err := eng.queryDSN(ctx, dsn, qTableSizes); err == nil {
		for _, line := range splitLines(out) {
			parts := strings.SplitN(line, "\t", 2)
			if len(parts) != 2 {
				continue
			}
			var n int64
			if _, err := fmt.Sscanf(strings.TrimSpace(parts[1]), "%d", &n); err == nil {
				sizes[parts[0]] = n
			}
		}
	}

	names := make([]string, 0, len(m.RowsByTable))
	for t := range m.RowsByTable {
		names = append(names, t)
	}
	sort.Strings(names)

	found := map[string]bool{}
	for _, table := range names {
		if len(wanted) > 0 && !wanted[stripQuotes(table)] {
			continue
		}
		found[normalizeName(table)] = true
		if size, ok := sizes[table]; ok && size > opts.DigestMaxBytes {
			m.DigestSkipped[table] = fmt.Sprintf("%d bytes is over the digest cap", size)
			continue
		}
		logf("hashing %s", table)
		rc, err := psqlCopyOut(ctx, dsn, eng.env(), identFor(m, table))
		if err != nil {
			m.DigestSkipped[table] = err.Error()
			continue
		}
		sum, rows, err := hashCopyReader(rc)
		// Close reports the exit status of psql. A COPY that failed half way
		// still sent the rows it managed, so a digest taken without asking is a
		// digest of an unknown subset of the table.
		if cerr := rc.Close(); cerr != nil {
			if err == nil {
				err = cerr
			} else {
				err = fmt.Errorf("%v; %v", err, cerr)
			}
		}
		if err != nil {
			m.DigestSkipped[table] = err.Error()
			continue
		}
		m.Digests[table] = sum
		if _, ok := m.RowsByTable[table]; !ok {
			m.RowsByTable[table] = rows
			m.RowsTotal += rows
		}
	}
	// A name the source does not have is said out loud: silently hashing
	// nothing leaves the user thinking that table was covered.
	for _, name := range requested {
		if !found[normalizeName(name)] {
			logf("no table named %s in the source, so it was not hashed", name)
		}
	}
}

func LoadManifest(path string) (*Manifest, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var raw struct {
		Manifest
		Setvals map[string]int64 `json:"setvals"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, fmt.Errorf("%s is not a SpareKeyDB manifest: %w", path, err)
	}
	m := raw.Manifest
	// A manifest is a contract, not a hint. One from a schema this build does not
	// know may count things differently, and an empty one has nothing to prove:
	// either way the drill must refuse it instead of reporting a confident pass
	// against expectations nobody established.
	if m.SchemaVersion == "" {
		return nil, fmt.Errorf("%s is not a SpareKeyDB manifest: schema_version is missing", path)
	}
	if !supportedManifestSchema(m.SchemaVersion) {
		return nil, fmt.Errorf("%s declares manifest schema %q; this build reads %s",
			path, m.SchemaVersion, strings.Join(ManifestSchemas, " and "))
	}
	// No tables is not the same as no manifest. A source that really held no
	// tables captures an empty list, and refusing that manifest would make the
	// tool unable to verify a restore of an empty database. What cannot be
	// accepted is a file that has no tables and no sign of having been
	// captured: that is a malformed manifest, not an empty source.
	if len(m.Tables) == 0 && (m.CapturedAt == "" || m.Source.Database == "") {
		return nil, fmt.Errorf("%s lists no tables and does not record when and from which database it was captured, so it cannot prove anything about a dump", path)
	}
	if m.RowsByTable == nil {
		m.RowsByTable = map[string]int64{}
	}
	if m.Sequences == nil {
		// manifests written before schema 1.1 called this setvals
		m.Sequences = raw.Setvals
	}
	if m.Sequences == nil {
		m.Sequences = map[string]int64{}
	}
	return &m, nil
}

// ManifestSchemas are the manifest schema versions this build can read.
var ManifestSchemas = []string{"1.0", "1.1"}

// ManifestSchemaVersion is what this build writes. It is its own constant: the
// report schema and the manifest schema change for different reasons, and tying
// them together meant bumping the report made every new manifest unreadable.
const ManifestSchemaVersion = "1.1"

func supportedManifestSchema(v string) bool {
	for _, s := range ManifestSchemas {
		if v == s {
			return true
		}
	}
	return false
}

func (m *Manifest) Save(path string) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

// Summary is the one line capture prints when it is done.
func (m *Manifest) Summary() string {
	bits := []string{
		fmt.Sprintf("%d tables", len(m.Tables)),
		fmt.Sprintf("%d rows", m.RowsTotal),
		fmt.Sprintf("%d sequences", len(m.Sequences)),
	}
	if len(m.Digests) > 0 {
		bits = append(bits, fmt.Sprintf("digests on %d tables", len(m.Digests)))
	}
	if len(m.DigestSkipped) > 0 {
		bits = append(bits, fmt.Sprintf("%d tables not hashed", len(m.DigestSkipped)))
	}
	return strings.Join(bits, ", ")
}

// --- shared COPY reading ------------------------------------------------

// copyTimezone pins the session timezone for every COPY that gets hashed.
// timestamptz renders in the session's zone, so the same rows hash differently
// in Cairo and in a UTC container unless both sessions agree. Both sides of a
// comparison go through here, so the digests do not depend on where the drill
// runs.
const copyTimezone = "UTC"

// psqlCopyOut runs COPY for one table. ident is the quoted identifier, not the
// plain name: an unquoted COPY public.MyTable reads as public.mytable and fails
// on every mixed-case table.
func psqlCopyOut(ctx context.Context, dsn string, env []string, ident string) (io.ReadCloser, error) {
	argv := []string{"psql", dsn, "-X", "-q", "-tA",
		"-c", "SET TIME ZONE '" + copyTimezone + "'",
		"-c", "COPY " + ident + " TO STDOUT"}
	return startPipe(ctx, argv, env)
}

// identFor returns the quoted identifier a manifest recorded for a table, and
// quotes the name itself when the manifest predates that field.
func identFor(m *Manifest, table string) string {
	if m != nil {
		if id, ok := m.TableIdents[table]; ok && id != "" {
			return id
		}
	}
	return quoteIdentPath(table)
}

// quoteIdentPath quotes a possibly schema-qualified name the way PostgreSQL
// needs it: every part in double quotes, embedded quotes doubled.
//
// It parses rather than guesses. A name can arrive already quoted, from a dump
// listing that writes public."MixedCaseOrders"; stripping the quotes off the
// whole string would leave public, then a stray quote, then the table - a COPY
// statement with an unclosed quote, which fails and leaves that table's data
// uncompared. So the name is split on the dots that are outside double quotes,
// each part loses its own surrounding quotes, and each part is quoted again
// with any embedded quote doubled.
func quoteIdentPath(name string) string {
	var parts []string
	var cur strings.Builder
	inQuotes := false
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case c == '"':
			// A doubled quote inside a quoted part is an escaped quote.
			if inQuotes && i+1 < len(name) && name[i+1] == '"' {
				cur.WriteByte('"')
				i++
				continue
			}
			inQuotes = !inQuotes
		case c == '.' && !inQuotes:
			parts = append(parts, cur.String())
			cur.Reset()
		default:
			cur.WriteByte(c)
		}
	}
	parts = append(parts, cur.String())
	for i, p := range parts {
		parts[i] = "\"" + strings.ReplaceAll(p, "\"", "\"\"") + "\""
	}
	return strings.Join(parts, ".")
}

// hashCopyReader hashes COPY text the same way on the source and on the
// restored database, so the two digests are comparable.
func hashCopyReader(rc io.ReadCloser) (string, int64, error) {
	br := bufio.NewReaderSize(rc, 1<<20)
	var lines []string
	for {
		line, err := br.ReadString('\n')
		if len(line) > 0 {
			lines = append(lines, strings.TrimRight(line, "\r\n"))
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", 0, err
		}
	}
	return hashSorted(lines), int64(len(lines)), nil
}

// warnAboutCapture says what a manifest cannot prove, at the moment it is
// written, so the person capturing hears it before they rely on it. The drill
// accepts an empty source's manifest as an honest record of an empty database;
// this is where the tool says that is all it is.
func warnAboutCapture(m *Manifest, logf func(string, ...any)) {
	if len(m.Tables) == 0 {
		logf("warning: the source database has no tables, so this manifest records an empty database and proves nothing about a dump of anything else")
	}
}
