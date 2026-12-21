package core

import (
	"archive/tar"
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// DumpInfo is what we can learn about a dump without restoring it.
type DumpInfo struct {
	Path        string
	Size        int64
	SHA256      string
	Format      string // custom | tar | directory | plain
	Compression string
	ArchiveVer  string
	DumpedFrom  string
	DumpedBy    string
	Date        string
	Encoding    string
	HeaderOK    bool
}

// DumpDateNote marks a dump time for what it is. The archive records the dump
// host's local time and no zone, so the report says so instead of attaching the
// zone of whichever machine happens to be reading the file.
const DumpDateNote = " (dump host local time)"

// DumpDateLabel renders the archive timestamp for the report and the JSON.
func DumpDateLabel(raw string) string {
	if t, ok := parseArchiveWallClock(raw); ok {
		return t.Format("2006-01-02 15:04:05") + DumpDateNote
	}
	return raw
}

// DetectFormat identifies the dump format from the bytes, not the extension.
func DetectFormat(path string) (string, error) {
	st, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !st.IsDir() && st.Size() == 0 {
		return "", fmt.Errorf("%s is empty", path)
	}
	if st.IsDir() {
		if _, err := os.Stat(filepath.Join(path, "toc.dat")); err == nil {
			return "directory", nil
		}
		return "", fmt.Errorf("%s is a directory but has no toc.dat, so it is not a pg_dump directory archive", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	head := make([]byte, 512)
	n, _ := io.ReadFull(f, head)
	head = head[:n]

	// The format is decided by the header the format itself defines, not by a
	// phrase that happens to appear in the first few kilobytes. Looking for
	// "PostgreSQL database dump" anywhere in the head meant a file of junk
	// followed by a real custom archive was read as plain SQL and handed to
	// psql, which then reported a page of binary garbage as restore errors.
	if len(head) >= 5 && string(head[:5]) == "PGDMP" {
		return "custom", nil
	}
	if len(head) >= 262 && string(head[257:262]) == "ustar" {
		return "tar", nil
	}
	// What is left can only be a plain SQL dump, and a plain SQL dump starts
	// with the header pg_dump writes. Text without that header is some other
	// text file, and saying "plain" would send it to psql to fail with SQL
	// errors instead of saying what it is.
	if looksLikeText(head) {
		if bytes.Contains(head[:min(256, len(head))], []byte("PostgreSQL database dump")) {
			return "plain", nil
		}
		return "", fmt.Errorf("%s is text but not a pg_dump plain SQL dump: it does not begin with the pg_dump header", path)
	}
	return "", fmt.Errorf("%s is not a pg_dump archive: it has no PGDMP header, no tar header, and it is not text, so it is not a plain SQL dump either", path)
}

// looksLikeText reports whether the bytes could be the start of a text file: no
// NUL bytes and no control characters other than tab, newline and carriage
// return. Binary noise in the first bytes is what a damaged archive looks like.
func looksLikeText(b []byte) bool {
	if len(b) == 0 {
		return false
	}
	for _, c := range b {
		switch {
		case c == '\t' || c == '\n' || c == '\r':
		case c < 0x20 || c == 0x7f:
			return false
		}
	}
	return utf8.Valid(b)
}

// InspectDump reads size, hash and the archive header without any external tool.
func InspectDump(path string) (*DumpInfo, error) {
	format, err := DetectFormat(path)
	if err != nil {
		return nil, err
	}
	di := &DumpInfo{Path: path, Format: format}
	if format == "directory" {
		sum, size, err := hashDir(path)
		if err != nil {
			return nil, err
		}
		di.SHA256, di.Size = sum, size
		f, err := os.Open(filepath.Join(path, "toc.dat"))
		if err != nil {
			return nil, err
		}
		defer f.Close()
		di.HeaderOK = parsePGDMPHeader(f, di) == nil
		return di, nil
	}

	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return nil, err
	}
	di.SHA256 = hex.EncodeToString(h.Sum(nil))
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	di.Size = st.Size()

	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}

	switch format {
	case "custom":
		di.HeaderOK = parsePGDMPHeader(f, di) == nil
	case "tar":
		if err := parseTarHeader(f, di); err != nil {
			return nil, err
		}
	case "plain":
		parsePlainHeader(f, di)
	}
	return di, nil
}

func hashDir(dir string) (string, int64, error) {
	h := sha256.New()
	var total int64
	err := filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		io.WriteString(h, rel)
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		n, err := io.Copy(h, f)
		f.Close()
		total += n
		return err
	})
	return hex.EncodeToString(h.Sum(nil)), total, err
}

// --- PGDMP header -------------------------------------------------------
//
// The archive header is written by pg_backup_archiver.c WriteHead(). Reading
// it ourselves means the pre-flight check does not depend on which pg_restore
// version happens to be installed on the machine.

type pgdmp struct {
	r                *bufio.Reader
	intSize          int
	vmaj, vmin, vrev int
}

func (p *pgdmp) readInt() (int64, error) {
	buf := make([]byte, p.intSize)
	if _, err := io.ReadFull(p.r, buf); err != nil {
		return 0, err
	}
	var v int64
	for i, b := range buf { // little endian
		v |= int64(b) << (8 * i)
	}
	return v, nil
}

func (p *pgdmp) readStr() (string, error) {
	n, err := p.readInt()
	if err != nil {
		return "", err
	}
	if n <= 0 {
		return "", nil
	}
	if n > 1<<20 {
		return "", fmt.Errorf("implausible string length %d in archive header", n)
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(p.r, buf); err != nil {
		return "", err
	}
	if len(buf) > 0 && buf[len(buf)-1] == 0 {
		buf = buf[:len(buf)-1]
	}
	return string(buf), nil
}

func parsePGDMPHeader(r io.Reader, di *DumpInfo) error {
	br := bufio.NewReaderSize(r, 1<<16)
	magic := make([]byte, 5)
	if _, err := io.ReadFull(br, magic); err != nil {
		return err
	}
	if string(magic) != "PGDMP" {
		return fmt.Errorf("no PGDMP magic")
	}
	var vb [3]byte
	if _, err := io.ReadFull(br, vb[:]); err != nil {
		return err
	}
	p := &pgdmp{r: br, vmaj: int(vb[0]), vmin: int(vb[1]), vrev: int(vb[2])}
	di.ArchiveVer = fmt.Sprintf("%d.%d.%d", p.vmaj, p.vmin, p.vrev)

	var sizes [3]byte
	if _, err := io.ReadFull(br, sizes[:]); err != nil {
		return err
	}
	p.intSize = int(sizes[0])
	format := int(sizes[2])
	if p.intSize < 1 || p.intSize > 8 {
		return fmt.Errorf("implausible int size %d", p.intSize)
	}

	// Compression is only unambiguous in the 1.15+ header, where it is a single
	// algorithm byte. Older archives are read from the pg_restore -l listing.
	if p.vmaj > 1 || (p.vmaj == 1 && p.vmin >= 15) {
		b, err := br.ReadByte()
		if err != nil {
			return err
		}
		switch b {
		case 0:
			di.Compression = "none"
		case 1:
			di.Compression = "gzip"
		case 2:
			di.Compression = "lz4"
		case 3:
			di.Compression = "zstd"
		default:
			di.Compression = "unknown"
		}
	}
	if di.Format == "" {
		switch format {
		case 1:
			di.Format = "custom"
		case 2:
			di.Format = "directory"
		case 3:
			di.Format = "tar"
		case 4:
			di.Format = "plain"
		}
	}
	return nil
}

func parseTarHeader(f *os.File, di *DumpInfo) error {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	tr := tar.NewReader(f)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return fmt.Errorf("tar archive has no toc.dat")
		}
		if err != nil {
			return err
		}
		if strings.HasSuffix(hdr.Name, "toc.dat") {
			di.HeaderOK = parsePGDMPHeader(tr, di) == nil
			if !di.HeaderOK {
				return fmt.Errorf("toc.dat header is unreadable")
			}
			return nil
		}
	}
}

// headerValue pulls the text after a label, tolerating an optional colon.
func headerValue(line, label string) string {
	i := strings.Index(line, label)
	if i < 0 {
		return ""
	}
	v := strings.TrimSpace(line[i+len(label):])
	v = strings.TrimSpace(strings.TrimPrefix(v, ":"))
	return v
}

func parsePlainHeader(f *os.File, di *DumpInfo) {
	sc := bufio.NewScanner(f)
	buf := make([]byte, 0, 1<<16)
	sc.Buffer(buf, 1<<20)
	for i := 0; i < 200 && sc.Scan(); i++ {
		line := sc.Text()
		switch {
		// pg_dump writes "-- Dumped from database version 17.12 (Ubuntu ...)";
		// some versions add a colon, so accept both.
		case strings.Contains(line, "Dumped from database version"):
			di.DumpedFrom = headerValue(line, "Dumped from database version")
		case strings.Contains(line, "Dumped by pg_dump version"):
			di.DumpedBy = headerValue(line, "Dumped by pg_dump version")
		case strings.HasPrefix(line, "SET client_encoding"):
			if v := strings.Index(line, "'"); v >= 0 {
				rest := line[v+1:]
				if e := strings.Index(rest, "'"); e > 0 {
					di.Encoding = rest[:e]
				}
			}
		}
	}
	di.Compression = "none"
	di.HeaderOK = true
}

// --- SQL stream ---------------------------------------------------------

type StreamOpts struct {
	Checksums        bool
	PerTableCapBytes int64
	GlobalCapBytes   int64
}

// StreamStats is what the dump says it contains, derived from its own SQL.
type StreamStats struct {
	Tables       []string
	RowsByTable  map[string]int64
	RowsTotal    int64
	Checksum     map[string]string
	ChecksumRows map[string]int64
	ChecksumSkip map[string]string
	Extensions   []string
	Sequences    []string
	Setvals      map[string]int64
	Schemas      []string
	Indexes      int
	// The plain parser counts indexes and constraints today; it also keeps
	// their names, which is what lets verify.constraints check presence for a
	// dump that has no archive listing to read.
	IndexNames      []string
	ConstraintNames []string
	Functions       int
	CopyBlocks      int
	Owners          []string
	// Grantees are the roles a GRANT or REVOKE statement names. A role that
	// only receives privileges owns nothing, so it is not in Owners, and a dump
	// whose grants name a role the target lacks would otherwise say nothing
	// about it at all.
	Grantees  []string
	Truncated bool
	// Unclosed is set when the stream ended inside a string, an identifier or a
	// dollar-quoted body. Counts and names gathered before that point are
	// partial, so nothing may report them as the dump's contents.
	Unclosed string
}

// ParseSQLStream walks plain SQL as produced by pg_dump or by `pg_restore -f -`
// and records what the dump holds: tables, rows per table, sequences with their
// setval positions, extensions, schemas, and an optional per-table checksum of
// the COPY data.
func ParseSQLStream(r io.Reader, opts StreamOpts) (*StreamStats, error) {
	pendingAlter := ""
	var scan scanner
	st := &StreamStats{
		RowsByTable:  map[string]int64{},
		Checksum:     map[string]string{},
		ChecksumRows: map[string]int64{},
		ChecksumSkip: map[string]string{},
		Setvals:      map[string]int64{},
	}
	seenTable := map[string]bool{}
	seenExt := map[string]bool{}
	seenSchema := map[string]bool{}

	br := bufio.NewReaderSize(r, 1<<20)

	var (
		inCopy     bool
		curTable   string
		curRows    int64
		curBytes   int64
		curLines   []string
		buffered   bool
		globalUsed int64
	)

	finishCopy := func(terminated bool) {
		if !terminated {
			st.Truncated = true
		}
		if curTable != "" {
			st.RowsByTable[curTable] += curRows
			st.RowsTotal += curRows
			if buffered && opts.Checksums {
				st.Checksum[curTable] = hashSorted(normalizeCopyTimezone(curLines))
				st.ChecksumRows[curTable] = curRows
			} else if opts.Checksums {
				st.ChecksumSkip[curTable] = "table larger than the checksum cap"
			}
		}
		inCopy = false
		curTable = ""
		curRows = 0
		curBytes = 0
		curLines = nil
		buffered = false
	}

	for {
		line, err := br.ReadString('\n')
		if len(line) > 0 {
			trimmed := strings.TrimRight(line, "\r\n")
			if inCopy {
				if trimmed == "\\." {
					finishCopy(true)
				} else {
					curRows++
					if opts.Checksums && buffered {
						curBytes += int64(len(trimmed)) + 1
						globalUsed += int64(len(trimmed)) + 1
						if curBytes > opts.PerTableCapBytes || globalUsed > opts.GlobalCapBytes {
							buffered = false
							curLines = nil
						} else {
							curLines = append(curLines, trimmed)
						}
					}
				}
			} else {
				// Whether this line begins a statement, or begins inside one, is
				// decided by a character-level scan of everything before it: a
				// dollar-quoted body, a string literal, a quoted identifier and a
				// line comment all hide statement text, and pg_dump writes each of
				// them verbatim, sometimes starting at column 0.
				startsClean := !scan.dollarOpen() && !scan.single && !scan.double
				scan.advance(trimmed)
				if !startsClean {
					continue
				}
				// pg_dump writes a constraint as two lines: "ALTER TABLE ONLY
				// t" then "    ADD CONSTRAINT name ...". The statement has to be
				// joined before its name can be read.
				if pendingAlter != "" {
					if trimmed == "" {
						continue
					}
					if n := constraintName(pendingAlter + " " + trimmed); n != "" {
						st.ConstraintNames = appendUnique(st.ConstraintNames, n)
					}
					pendingAlter = ""
					continue
				}
				if strings.HasPrefix(trimmed, "ALTER TABLE") &&
					!strings.Contains(trimmed, "ADD CONSTRAINT") &&
					!strings.Contains(trimmed, " OWNER TO ") {
					pendingAlter = trimmed
					continue
				}
				switch {
				case strings.HasPrefix(trimmed, "COPY "):
					name := copyTarget(trimmed)
					if name != "" {
						inCopy = true
						curTable = name
						st.CopyBlocks++
						buffered = opts.Checksums
					}
				case strings.HasPrefix(trimmed, "CREATE TABLE "):
					if n := createTableName(trimmed); n != "" && !seenTable[n] {
						seenTable[n] = true
						st.Tables = append(st.Tables, n)
					}
				case strings.HasPrefix(trimmed, "CREATE EXTENSION "):
					if n := extensionName(trimmed); n != "" && !seenExt[n] {
						seenExt[n] = true
						st.Extensions = append(st.Extensions, n)
					}
				case strings.HasPrefix(trimmed, "CREATE SCHEMA "):
					if n := simpleName(trimmed, "CREATE SCHEMA "); n != "" && !seenSchema[n] {
						seenSchema[n] = true
						st.Schemas = append(st.Schemas, n)
					}
				case strings.HasPrefix(trimmed, "CREATE SEQUENCE "):
					if n := simpleName(trimmed, "CREATE SEQUENCE "); n != "" {
						st.Sequences = appendUnique(st.Sequences, n)
					}
				case strings.HasPrefix(trimmed, "CREATE INDEX "),
					strings.HasPrefix(trimmed, "CREATE UNIQUE INDEX "):
					st.Indexes++
					if n := indexName(trimmed); n != "" {
						st.IndexNames = appendUnique(st.IndexNames, n)
					}
				case strings.HasPrefix(trimmed, "CREATE FUNCTION "),
					strings.HasPrefix(trimmed, "CREATE OR REPLACE FUNCTION "):
					st.Functions++
				case strings.HasPrefix(trimmed, "ALTER ") && strings.Contains(trimmed, " ADD CONSTRAINT "):
					if n := constraintName(trimmed); n != "" {
						st.ConstraintNames = appendUnique(st.ConstraintNames, n)
					}
				case strings.HasPrefix(trimmed, "ALTER ") && strings.Contains(trimmed, " OWNER TO "):
					if n := ownerName(trimmed); n != "" {
						st.Owners = appendUnique(st.Owners, n)
					}
				case strings.HasPrefix(trimmed, "GRANT "),
					strings.HasPrefix(trimmed, "REVOKE "),
					strings.HasPrefix(trimmed, "ALTER DEFAULT PRIVILEGES"):
					for _, n := range granteeNames(trimmed) {
						st.Grantees = appendUnique(st.Grantees, n)
					}
				case strings.HasPrefix(trimmed, "SELECT pg_catalog.setval("):
					if seq, v, ok := parseSetval(trimmed); ok {
						st.Setvals[seq] = v
						st.Sequences = appendUnique(st.Sequences, seq)
					}
				}
			}
		}
		if err != nil {
			if inCopy {
				finishCopy(false)
			}
			if err == io.EOF {
				// A stream that ends with a quote or a body still open was not
				// read to the end of a statement: everything counted from it is
				// partial, and the caller has to know that rather than publish it.
				switch {
				case scan.tag != "":
					st.Unclosed = "a dollar-quoted body (" + scan.tag + ") is still open at the end of the file"
				case scan.single:
					st.Unclosed = "a string literal is still open at the end of the file"
				case scan.double:
					st.Unclosed = "a quoted identifier is still open at the end of the file"
				}
				return st, nil
			}
			return st, err
		}
	}
}

// ownerName reads the role from a plain-SQL "... OWNER TO role;" statement.
func ownerName(line string) string {
	i := strings.LastIndex(line, " OWNER TO ")
	if i < 0 {
		return ""
	}
	v := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(line[i+len(" OWNER TO "):]), ";"))
	v = stripQuotes(v)
	if v == "" || strings.ContainsAny(v, " ,\t") {
		return ""
	}
	return v
}

// granteeNames reads the roles a GRANT or REVOKE statement hands privileges to
// or takes them from. PUBLIC is not a role the target can be missing, and
// CURRENT_USER and SESSION_USER name whoever runs the restore, so none of the
// three is returned.
func granteeNames(stmt string) []string {
	kw := ""
	switch {
	case strings.Contains(stmt, " TO "):
		kw = " TO "
	case strings.Contains(stmt, " FROM "):
		kw = " FROM "
	default:
		return nil
	}
	i := strings.LastIndex(stmt, kw)
	if i < 0 {
		return nil
	}
	rest := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(stmt[i+len(kw):]), ";"))
	// "WITH GRANT OPTION" follows the role list, not part of it.
	if j := strings.Index(strings.ToUpper(rest), " WITH GRANT OPTION"); j >= 0 {
		rest = strings.TrimSpace(rest[:j])
	}
	var out []string
	for _, part := range strings.Split(rest, ",") {
		v := strings.TrimSpace(part)
		// "GROUP role" is the old spelling of a role name in a GRANT.
		if strings.HasPrefix(strings.ToUpper(v), "GROUP ") {
			v = strings.TrimSpace(v[len("GROUP "):])
		}
		v = stripQuotes(v)
		switch strings.ToUpper(v) {
		case "", "PUBLIC", "CURRENT_USER", "SESSION_USER", "CURRENT_ROLE":
			continue
		}
		if strings.ContainsAny(v, " \t\n()") {
			continue
		}
		out = append(out, v)
	}
	return out
}

// tstzFieldRe matches a COPY field that holds a timestamp with a UTC offset,
// the shape pg_dump writes for a timestamptz column.
var tstzFieldRe = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2}) (\d{2}:\d{2}:\d{2}(?:\.\d{1,6})?)([+-])(\d{2})(?::?(\d{2}))?$`)

var tstzLayouts = []string{
	"2006-01-02 15:04:05.999999-07:00",
	"2006-01-02 15:04:05.999999-07",
	"2006-01-02 15:04:05-07:00",
	"2006-01-02 15:04:05-07",
}

// normalizeCopyTimezone rewrites timestamps with an offset in a dump's COPY text
// to UTC, so the dump's rendering matches the UTC rendering the drill hashes on
// the restored side.
//
// pg_dump writes a timestamptz in the source server's zone and records nothing
// about which zone that was, so the same rows would otherwise hash differently
// from a restore that runs somewhere else. A dump made by a UTC server is
// unchanged by this; one made anywhere else now compares equal to the restore.
func normalizeCopyTimezone(lines []string) []string {
	out := make([]string, len(lines))
	for i, line := range lines {
		fields := strings.Split(line, "\t")
		for j, f := range fields {
			if !tstzFieldRe.MatchString(f) {
				continue
			}
			for _, layout := range tstzLayouts {
				t, err := time.Parse(layout, f)
				if err != nil {
					continue
				}
				fields[j] = t.UTC().Format("2006-01-02 15:04:05.999999-07")
				break
			}
		}
		out[i] = strings.Join(fields, "\t")
	}
	return out
}

func appendUnique(list []string, v string) []string {
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}

// cutOutsideQuotes returns the index of the first byte of s that is in stops
// and is not inside a quoted identifier, or len(s) when there is none. A quoted
// identifier can hold a space, a tab or a parenthesis, so a statement may not be
// cut on those without looking at quoting first: public."Mixed Case" used to be
// read as public.Mixed while its COPY line was read as public.Mixed Case, and a
// healthy dump then reported the table missing.
func cutOutsideQuotes(s, stops string) int {
	inQuote := false
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '"':
			// "" inside a quoted identifier is one literal quote.
			if inQuote && i+1 < len(s) && s[i+1] == '"' {
				i++
				continue
			}
			inQuote = !inQuote
		case !inQuote && strings.IndexByte(stops, s[i]) >= 0:
			return i
		}
	}
	return len(s)
}

// indexOutsideQuotes is cutOutsideQuotes for a multi-byte separator.
func indexOutsideQuotes(s, sep string) int {
	inQuote := false
	for i := 0; i < len(s); i++ {
		if s[i] == '"' {
			if inQuote && i+1 < len(s) && s[i+1] == '"' {
				i++
				continue
			}
			inQuote = !inQuote
			continue
		}
		if !inQuote && strings.HasPrefix(s[i:], sep) {
			return i
		}
	}
	return -1
}

func normalizeName(n string) string {
	// Quotes belong to the part they wrap: trimming them from the whole string
	// turned public."it's" into public."it's and lost the closing quote.
	parts := strings.Split(n, ".")
	for i, p := range parts {
		parts[i] = strings.Trim(p, `"`)
	}
	n = strings.Join(parts, ".")
	if !strings.Contains(n, ".") {
		return "public." + n
	}
	return n
}

func copyTarget(line string) string {
	s := strings.TrimPrefix(line, "COPY ")
	if i := indexOutsideQuotes(s, " FROM stdin"); i >= 0 {
		s = s[:i]
	}
	if i := indexOutsideQuotes(s, " ("); i >= 0 {
		s = s[:i]
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	return normalizeName(s)
}

func createTableName(line string) string {
	s := strings.TrimPrefix(line, "CREATE TABLE ")
	s = strings.TrimPrefix(s, "IF NOT EXISTS ")
	s = strings.TrimSpace(s)
	if i := cutOutsideQuotes(s, " (\t"); i < len(s) {
		s = s[:i]
	}
	if i := indexOutsideQuotes(s, " PARTITION OF"); i >= 0 {
		s = s[:i]
	}
	if s == "" {
		return ""
	}
	return normalizeName(s)
}

func extensionName(line string) string {
	s := strings.TrimPrefix(line, "CREATE EXTENSION ")
	s = strings.TrimPrefix(s, "IF NOT EXISTS ")
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, " \t;"); i >= 0 {
		s = s[:i]
	}
	return strings.Trim(s, `"`)
}

func simpleName(line, prefix string) string {
	s := strings.TrimPrefix(line, prefix)
	s = strings.TrimPrefix(s, "IF NOT EXISTS ")
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, " \t;("); i >= 0 {
		s = s[:i]
	}
	if s == "" {
		return ""
	}
	return normalizeName(s)
}

func parseSetval(line string) (string, int64, bool) {
	i := strings.Index(line, "setval('")
	if i < 0 {
		return "", 0, false
	}
	rest := line[i+len("setval('"):]
	j := strings.Index(rest, "'")
	if j <= 0 {
		return "", 0, false
	}
	seq := normalizeName(rest[:j])
	rest = rest[j+1:]
	rest = strings.TrimPrefix(rest, ",")
	rest = strings.TrimSpace(rest)
	k := strings.IndexAny(rest, ",)")
	if k < 0 {
		return "", 0, false
	}
	v, err := strconv.ParseInt(strings.TrimSpace(rest[:k]), 10, 64)
	if err != nil {
		return "", 0, false
	}
	return seq, v, true
}

// indexName reads the name out of CREATE [UNIQUE] INDEX name ON table.
func indexName(line string) string {
	rest := strings.TrimPrefix(line, "CREATE ")
	rest = strings.TrimPrefix(rest, "UNIQUE ")
	rest = strings.TrimPrefix(rest, "INDEX ")
	name := firstIdent(rest)
	// pg_class reports the bare name, so a schema-qualified statement has to
	// lose its qualifier or the presence check would look for "public.idx".
	if !strings.HasPrefix(strings.TrimSpace(rest), "\"") {
		if i := strings.LastIndex(name, "."); i >= 0 {
			name = name[i+1:]
		}
	}
	return name
}

// constraintName reads the name out of ALTER TABLE ... ADD CONSTRAINT name ...
func constraintName(line string) string {
	i := strings.Index(line, " ADD CONSTRAINT ")
	if i < 0 {
		return ""
	}
	return firstIdent(line[i+len(" ADD CONSTRAINT "):])
}

// firstIdent returns the first identifier of a statement, unquoted. It stops at
// the first space, which is where the name ends for both statements above.
func firstIdent(rest string) string {
	rest = strings.TrimSpace(rest)
	if rest == "" {
		return ""
	}
	if rest[0] == '"' {
		if j := strings.Index(rest[1:], "\""); j >= 0 {
			return rest[1 : 1+j]
		}
		return ""
	}
	if i := strings.IndexAny(rest, " \t(;"); i >= 0 {
		return rest[:i]
	}
	return strings.TrimSuffix(rest, ";")
}

// scanner tracks the lexical state a line of a dump leaves behind. Only the
// state at the start of a line matters for statement matching: a line that
// starts inside a string, an identifier or a dollar-quoted body is not a
// statement, however much it looks like one.
type scanner struct {
	tag    string // the open dollar-quote tag, "" when none is open
	single bool   // inside a '...' string
	escape bool   // that string is E'...', where a backslash escapes
	double bool   // inside a "..." identifier
}

func (s *scanner) dollarOpen() bool { return s.tag != "" }

// advance scans one line and leaves the scanner in the state the line ends in.
func (s *scanner) advance(line string) {
	for i := 0; i < len(line); i++ {
		switch {
		case s.tag != "":
			// A body can talk about dollar quoting in its own comments. A tag
			// after -- on a line is text, not the end of the body.
			if line[i] == '-' && i+1 < len(line) && line[i+1] == '-' {
				return
			}
			if strings.HasPrefix(line[i:], s.tag) {
				i += len(s.tag) - 1
				s.tag = ""
			}
		case s.single:
			if s.escape && line[i] == '\\' {
				i++ // the next character is escaped, whatever it is
				continue
			}
			if line[i] == '\'' {
				if i+1 < len(line) && line[i+1] == '\'' {
					i++
					continue
				}
				s.single = false
				s.escape = false
			}
		case s.double:
			if line[i] == '"' {
				if i+1 < len(line) && line[i+1] == '"' {
					i++
					continue
				}
				s.double = false
			}
		default:
			switch {
			case line[i] == '-' && i+1 < len(line) && line[i+1] == '-':
				return // a line comment runs to the end of the line
			case line[i] == '\'':
				s.single = true
				// E'...' is an escape string: a backslash escapes the next
				// character, so ' does not close it.
				s.escape = i > 0 && (line[i-1] == 'E' || line[i-1] == 'e') &&
					(i == 1 || !isIdentChar(line[i-2]))
			case line[i] == '"':
				s.double = true
			case line[i] == '$':
				if tag, ok := dollarTagAt(line, i); ok {
					s.tag = tag
					i += len(tag) - 1
				}
			}
		}
	}
}

// dollarTagAt reports whether a dollar-quote tag opens at i. A tag is $name$ or
// $$, and it is only a tag when the dollar is not inside a string or identifier,
// which is the caller's state to know.
func dollarTagAt(line string, i int) (string, bool) {
	if i >= len(line) || line[i] != '$' {
		return "", false
	}
	for j := i + 1; j < len(line); j++ {
		if line[j] == '$' {
			tag := line[i : j+1]
			body := tag[1 : len(tag)-1]
			for k, r := range body {
				ok := r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
				if k > 0 {
					ok = ok || r >= '0' && r <= '9'
				}
				if !ok {
					return "", false // $1$ is a parameter placeholder, not a tag
				}
			}
			return tag, true
		}
	}
	return "", false
}

func isIdentChar(b byte) bool {
	return b == '_' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9'
}
