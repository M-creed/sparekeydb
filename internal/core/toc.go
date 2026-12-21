package core

import (
	"regexp"
	"strconv"
	"strings"
)

var tocEntryRe = regexp.MustCompile(`^\d+; \d+ \d+ .*$`)

// compressionName maps the archive compression field to a word. pg_restore
// prints a level for older archives and an algorithm id for newer ones.
func compressionName(v string) string {
	switch v {
	case "":
		return ""
	case "0":
		return "none"
	case "-1":
		return "gzip"
	case "1", "2", "3", "4", "5", "6", "7", "8", "9":
		return "gzip"
	}
	return "unknown"
}

// TOCHeader is the part of `pg_restore -l` output that describes the archive.
type TOCHeader struct {
	Entries         int
	Format          string
	Compression     string
	DBName          string
	DumpedFrom      string
	DumpedBy        string
	ArchiveDate     string
	Extensions      []string
	Schemas         []string
	Tables          int
	Sequences       int
	Functions       int
	Indexes         int
	LargeObjects    int
	IndexNames      []string
	ConstraintNames []string
	Owners          []string
}

// twoWordDescs are the entry descriptions that span more than one word.
var twoWordDescs = map[string]string{
	"TABLE DATA":        "TABLE DATA",
	"TABLE ATTACH":      "TABLE ATTACH",
	"SEQUENCE SET":      "SEQUENCE SET",
	"FK CONSTRAINT":     "FK CONSTRAINT",
	"BLOB COMMENTS":     "BLOB COMMENTS",
	"DEFAULT ACL":       "DEFAULT ACL",
	"MATERIALIZED VIEW": "MATERIALIZED VIEW",
	"FOREIGN TABLE":     "FOREIGN TABLE",
	"TEXT SEARCH":       "TEXT SEARCH",
	"EVENT TRIGGER":     "EVENT TRIGGER",
	"SHELL TYPE":        "SHELL TYPE",
	"USER MAPPING":      "USER MAPPING",
}

// ownerlessDescs are the entries whose last column is a tag rather than an
// owner: pg_restore prints no owner for them, so reading the last field as a
// role would invent a role name.
var ownerlessDescs = map[string]bool{
	"EXTENSION":     true,
	"COMMENT":       true,
	"BLOB":          true,
	"BLOB COMMENTS": true,
	"BLOB METADATA": true,
}

// ParseTOCListing reads the header and entry list that pg_restore prints for
// custom, tar and directory archives. Entry lines look like
//
//	3235; 2606 17192 CONSTRAINT public orders orders_pkey postgres
//	3244; 2606 17205 FK CONSTRAINT public order_items order_items_order_id_fkey postgres
//	2; 3079 16385 EXTENSION - pgcrypto
//
// that is: id; catalog oid, object oid, description, schema, [table,] tag, owner.
func ParseTOCListing(s string) TOCHeader {
	var h TOCHeader
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.HasPrefix(line, ";") {
			body := strings.TrimSpace(strings.TrimPrefix(line, ";"))
			switch {
			case strings.HasPrefix(body, "dbname:"):
				// The archive records the database it came from. It is what
				// lets the drill notice that a manifest describes another one.
				h.DBName = strings.TrimSpace(strings.TrimPrefix(body, "dbname:"))
			case strings.HasPrefix(body, "Dumped from database version:"):
				h.DumpedFrom = strings.TrimSpace(strings.TrimPrefix(body, "Dumped from database version:"))
			case strings.HasPrefix(body, "Dumped by pg_dump version:"):
				h.DumpedBy = strings.TrimSpace(strings.TrimPrefix(body, "Dumped by pg_dump version:"))
			case strings.HasPrefix(body, "Archive created at"):
				h.ArchiveDate = strings.TrimSpace(strings.TrimPrefix(body, "Archive created at"))
			case strings.HasPrefix(body, "TOC Entries:"):
				n, _ := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(body, "TOC Entries:")))
				h.Entries = n
			case strings.HasPrefix(body, "Format:"):
				h.Format = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(body, "Format:")))
			case strings.HasPrefix(body, "Compression:"):
				h.Compression = compressionName(strings.TrimSpace(strings.TrimPrefix(body, "Compression:")))
			}
			continue
		}
		if !tocEntryRe.MatchString(line) {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 6 {
			continue
		}
		rest := f[3:]

		desc := rest[0]
		if len(rest) > 1 {
			if two, ok := twoWordDescs[desc+" "+rest[1]]; ok {
				desc = two
			}
		}
		if desc == "SEQUENCE" && len(rest) > 2 && rest[1] == "OWNED" && rest[2] == "BY" {
			desc = "SEQUENCE OWNED BY"
		}

		after := rest[len(strings.Fields(desc)):]
		if len(after) < 2 {
			continue
		}
		if !ownerlessDescs[desc] {
			if owner := stripQuotes(f[len(f)-1]); owner != "" {
				h.Owners = appendUnique(h.Owners, owner)
			}
		}
		tag := after[1]
		if (desc == "CONSTRAINT" || desc == "FK CONSTRAINT") && len(after) >= 3 {
			tag = after[2]
		}

		switch desc {
		case "TABLE":
			h.Tables++
		case "SEQUENCE":
			h.Sequences++
		case "EXTENSION":
			h.Extensions = append(h.Extensions, tag)
		case "SCHEMA":
			h.Schemas = append(h.Schemas, tag)
		case "FUNCTION", "PROCEDURE":
			h.Functions++
		case "INDEX":
			h.Indexes++
			h.IndexNames = append(h.IndexNames, tag)
		case "CONSTRAINT", "FK CONSTRAINT":
			h.ConstraintNames = append(h.ConstraintNames, tag)
		case "BLOB":
			h.LargeObjects++
		}
	}
	return h
}
