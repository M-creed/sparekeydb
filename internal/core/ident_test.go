package core

import (
	"context"
	"io"
	"strings"
	"testing"
)

// A mixed-case table has to be copied out with its identifier quoted, or the
// COPY reads a lower-cased name that does not exist. The manifest records the
// identifier the catalog gave; the checker passes it through untouched.
func TestChecksumCopyOutUsesTheQuotedIdentifier(t *testing.T) {
	eng := &recordingEngine{rows: "1\n"}
	c := &Checker{
		Eng:           eng,
		ChecksumIdent: map[string]string{"public.MyTable": `public."MyTable"`},
	}
	if _, err := c.hashRestoredTable(context.Background(), "public.MyTable"); err != nil {
		t.Fatal(err)
	}
	if got := eng.lastTable; got != `public."MyTable"` {
		t.Fatalf("COPY ran on %q, want the quoted identifier", got)
	}
}

// A manifest from before the field existed still gets a quoted identifier.
func TestChecksumCopyOutQuotesWhenTheManifestHasNoIdent(t *testing.T) {
	eng := &recordingEngine{rows: "1\n"}
	c := &Checker{Eng: eng}
	if _, err := c.hashRestoredTable(context.Background(), "public.MyTable"); err != nil {
		t.Fatal(err)
	}
	if got := eng.lastTable; got != `"public"."MyTable"` {
		t.Fatalf("COPY ran on %q, want a quoted identifier", got)
	}
}

func TestQuoteIdentPath(t *testing.T) {
	cases := map[string]string{
		"public.t":           `"public"."t"`,
		"public.MyTable":     `"public"."MyTable"`,
		`public."My Table"`:  `"public"."My Table"`,
		"odd schema.odd tbl": `"odd schema"."odd tbl"`,
		// A dump listing writes a mixed-case table already quoted. Leaving the
		// whole string alone produced a COPY with an unclosed quote, so the
		// table was never compared; each part has to be re-quoted on its own.
		`public."MixedCaseOrders"`: `"public"."MixedCaseOrders"`,
		`"MixedCaseOrders"`:        `"MixedCaseOrders"`,
		// A dot inside a quoted part is part of the name, not a separator.
		`public."a.b"`: `"public"."a.b"`,
		// An escaped quote inside a quoted part survives, doubled once more.
		`public."we""ird"`: `"public"."we""ird"`,
		// normalizeName trims the quotes off the ends of the whole string, so
		// this is what the drill actually hands over for a quoted mixed-case
		// table: one quote, unbalanced. It still has to come out quoted.
		`public."MixedCaseOrders`: `"public"."MixedCaseOrders"`,
	}
	for in, want := range cases {
		if got := quoteIdentPath(in); got != want {
			t.Errorf("quoteIdentPath(%q) = %q, want %q", in, got, want)
		}
	}
}

// identFor prefers what the manifest recorded and falls back to quoting.
func TestIdentFor(t *testing.T) {
	m := &Manifest{TableIdents: map[string]string{"public.MyTable": `public."MyTable"`}}
	if got := identFor(m, "public.MyTable"); got != `public."MyTable"` {
		t.Errorf("recorded ident not used: %q", got)
	}
	if got := identFor(m, "public.other"); got != `"public"."other"` {
		t.Errorf("missing ident not quoted: %q", got)
	}
	if got := identFor(nil, "public.other"); got != `"public"."other"` {
		t.Errorf("nil manifest not quoted: %q", got)
	}
}

type recordingEngine struct {
	rows      string
	lastTable string
}

func (e *recordingEngine) Kind() string                                          { return "fake" }
func (e *recordingEngine) Start(ctx context.Context) error                       { return nil }
func (e *recordingEngine) Stop(ctx context.Context) error                        { return nil }
func (e *recordingEngine) Info() *TargetInfo                                     { return &TargetInfo{} }
func (e *recordingEngine) ServerVersion(ctx context.Context) (string, error)     { return "16.4", nil }
func (e *recordingEngine) Query(ctx context.Context, sql string) (string, error) { return "", nil }
func (e *recordingEngine) Restore(ctx context.Context, dumpRef, format string, args []string) (RestoreOutcome, error) {
	return RestoreOutcome{}, nil
}
func (e *recordingEngine) SQLStream(ctx context.Context, dumpRef, format string) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader("")), nil
}
func (e *recordingEngine) ListTOC(ctx context.Context, dumpRef, format string) (string, error) {
	return "", nil
}
func (e *recordingEngine) CopyOut(ctx context.Context, table string) (io.ReadCloser, error) {
	e.lastTable = table
	return io.NopCloser(strings.NewReader(e.rows)), nil
}
