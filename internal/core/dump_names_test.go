package core

import (
	"strings"
	"testing"
)

func parseNames(t *testing.T, body string) *StreamStats {
	t.Helper()
	st, err := ParseSQLStream(strings.NewReader(body), StreamOpts{})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return st
}

// pg_dump writes a constraint over two lines. The parser has to join them.
func TestConstraintNamesFromTheTwoLineForm(t *testing.T) {
	st := parseNames(t, `ALTER TABLE ONLY public.t
    ADD CONSTRAINT t_pkey PRIMARY KEY (id);
`)
	if len(st.ConstraintNames) != 1 || st.ConstraintNames[0] != "t_pkey" {
		t.Fatalf("ConstraintNames = %v, want [t_pkey]", st.ConstraintNames)
	}
}

func TestConstraintNamesFromTheSingleLineForm(t *testing.T) {
	st := parseNames(t, "ALTER TABLE public.t ADD CONSTRAINT t_fk FOREIGN KEY (a) REFERENCES public.u(id);\n")
	if len(st.ConstraintNames) != 1 || st.ConstraintNames[0] != "t_fk" {
		t.Fatalf("ConstraintNames = %v, want [t_fk]", st.ConstraintNames)
	}
}

// The name that lands in the list has to be the one pg_class reports: bare, and
// unquoted, whatever the statement looked like.
func TestIndexNamesAreTheBareNamesPgClassReports(t *testing.T) {
	st := parseNames(t, `CREATE INDEX idx_a ON public.t USING btree (a);
CREATE UNIQUE INDEX "My Idx" ON public.t USING btree (b);
CREATE INDEX public.idx_c ON public.t USING btree (c);
`)
	want := []string{"idx_a", "My Idx", "idx_c"}
	if len(st.IndexNames) != len(want) {
		t.Fatalf("IndexNames = %v, want %v", st.IndexNames, want)
	}
	for i, w := range want {
		if st.IndexNames[i] != w {
			t.Fatalf("IndexNames = %v, want %v", st.IndexNames, want)
		}
	}
}

// The data itself is not a statement. A COPY block whose text mentions these
// words must not contribute a name, or a healthy dump would fail the presence
// check with an object that never existed.
func TestNamesInsideCopyDataAreNotNames(t *testing.T) {
	st := parseNames(t, `COPY public.notes (id, body) FROM stdin;
1	ADD CONSTRAINT fake_pkey PRIMARY KEY (id)
2	CREATE INDEX fake_idx ON public.t (a)
\.
`)
	if len(st.ConstraintNames) != 0 || len(st.IndexNames) != 0 {
		t.Fatalf("data produced names: constraints=%v indexes=%v", st.ConstraintNames, st.IndexNames)
	}
}

// A comment or another statement that mentions a constraint name is not a
// constraint either.
func TestMentionsOfNamesElsewhereAreNotNames(t *testing.T) {
	st := parseNames(t, `--
-- Name: t t_pkey; Type: CONSTRAINT; Schema: public; Owner: postgres
--
COMMENT ON CONSTRAINT t_pkey ON public.t IS 'ADD CONSTRAINT t_pkey PRIMARY KEY';
`)
	if len(st.ConstraintNames) != 0 {
		t.Fatalf("ConstraintNames = %v, want none", st.ConstraintNames)
	}
}

// pg_dump writes a function body verbatim, so a line inside it can start at
// column 0 and look exactly like a statement. Reading it as one invents an
// index the dump does not have, and the presence check then fails a healthy
// dump.
func TestFunctionBodyLineIsNotAStatement(t *testing.T) {
	st := parseNames(t, `CREATE FUNCTION public.make_idx() RETURNS void LANGUAGE sql AS $$
CREATE INDEX fake_idx ON public.t (name);
$$;
CREATE INDEX idx_t ON public.t (name);
`)
	if len(st.IndexNames) != 1 || st.IndexNames[0] != "idx_t" {
		t.Fatalf("IndexNames = %v, want [idx_t]", st.IndexNames)
	}
}

// The same with a named tag and indented body, which must also produce nothing.
func TestTaggedFunctionBodyProducesNoNames(t *testing.T) {
	st := parseNames(t, `CREATE FUNCTION public.f() RETURNS void LANGUAGE plpgsql AS $body$
BEGIN
    ALTER TABLE ONLY public.t ADD CONSTRAINT fake_key UNIQUE (name);
END
$body$;
`)
	if len(st.ConstraintNames) != 0 || len(st.IndexNames) != 0 {
		t.Fatalf("function body produced names: %v %v", st.ConstraintNames, st.IndexNames)
	}
}

// pg_dump does not escape newlines inside a comment string, so the second line
// of one starts at column 0 too.
func TestCommentStringLiteralContinuationIsNotAStatement(t *testing.T) {
	st := parseNames(t, `COMMENT ON TABLE public.t IS 'first line
ALTER TABLE ONLY public.t ADD CONSTRAINT fake_key UNIQUE (name);';
`)
	if len(st.ConstraintNames) != 0 {
		t.Fatalf("ConstraintNames = %v, want none", st.ConstraintNames)
	}
}

// A real constraint after a closed string literal is still read.
func TestStatementAfterAClosedLiteralIsRead(t *testing.T) {
	st := parseNames(t, `COMMENT ON TABLE public.t IS 'one line';
ALTER TABLE ONLY public.t
    ADD CONSTRAINT t_pkey PRIMARY KEY (id);
`)
	if len(st.ConstraintNames) != 1 || st.ConstraintNames[0] != "t_pkey" {
		t.Fatalf("ConstraintNames = %v, want [t_pkey]", st.ConstraintNames)
	}
}

// A one-line body opens and closes on the same line. Everything after it must
// still be read: this is the shape pg_dump emits for an inline SQL function.
func TestOneLineFunctionBodyClosesWhereItOpens(t *testing.T) {
	st := parseNames(t, `CREATE FUNCTION public.f() RETURNS integer
    LANGUAGE sql
    AS $$SELECT 1$$;
CREATE INDEX idx_t ON public.t (a);
ALTER TABLE ONLY public.t
    ADD CONSTRAINT t_pkey PRIMARY KEY (a);
`)
	if len(st.IndexNames) != 1 || st.IndexNames[0] != "idx_t" {
		t.Fatalf("IndexNames = %v, want [idx_t]", st.IndexNames)
	}
	if len(st.ConstraintNames) != 1 || st.ConstraintNames[0] != "t_pkey" {
		t.Fatalf("ConstraintNames = %v, want [t_pkey]", st.ConstraintNames)
	}
}

// A dollar sign inside a string literal is text, not a body delimiter.
func TestDollarSignsInsideAStringAreNotABody(t *testing.T) {
	st := parseNames(t, `COMMENT ON TABLE public.t IS 'costs $b$ to $c$';
CREATE INDEX idx_t ON public.t (a);
`)
	if len(st.IndexNames) != 1 || st.IndexNames[0] != "idx_t" {
		t.Fatalf("IndexNames = %v, want [idx_t]", st.IndexNames)
	}
}

// An apostrophe inside a quoted identifier is part of the name, not the start
// of a string literal, so the table is still recorded and its data counted.
func TestApostropheInQuotedIdentifierIsNotAString(t *testing.T) {
	st := parseNames(t, `CREATE TABLE public."it's" (id integer);
COPY public."it's" (id) FROM stdin;
1
\.
`)
	if len(st.Tables) != 1 || st.Tables[0] != `public.it's` {
		t.Fatalf("Tables = %v, want the quoted name", st.Tables)
	}
	if len(st.RowsByTable) != 1 {
		t.Fatalf("RowsByTable = %v, want one table", st.RowsByTable)
	}
}

// A body that mentions its own tag in a comment does not close there.
func TestBodyCommentMentioningItsTagDoesNotClose(t *testing.T) {
	st := parseNames(t, `CREATE FUNCTION public.f() RETURNS void LANGUAGE plpgsql AS $$
BEGIN
    -- we quote with $$ in this project
    EXECUTE format('CREATE INDEX fake_idx ON public.t (a)');
END
$$;
CREATE INDEX idx_t ON public.t (a);
`)
	if len(st.IndexNames) != 1 || st.IndexNames[0] != "idx_t" {
		t.Fatalf("IndexNames = %v, want [idx_t]", st.IndexNames)
	}
}

// E'...' is an escape string: \' does not close it, so the statement after it
// is still read.
func TestEscapeStringLiteralDoesNotCloseAtBackslashQuote(t *testing.T) {
	st := parseNames(t, `COMMENT ON TABLE public.t IS E'it\'s fine';
CREATE INDEX idx_t ON public.t (a);
`)
	if len(st.IndexNames) != 1 || st.IndexNames[0] != "idx_t" {
		t.Fatalf("IndexNames = %v, want [idx_t]", st.IndexNames)
	}
}

// $1$ is a parameter placeholder, not a dollar-quote tag.
func TestPositionalParameterIsNotADollarTag(t *testing.T) {
	st := parseNames(t, `SELECT $1$2;
CREATE INDEX idx_t ON public.t (a);
`)
	if len(st.IndexNames) != 1 || st.IndexNames[0] != "idx_t" {
		t.Fatalf("IndexNames = %v, want [idx_t]", st.IndexNames)
	}
}

// A stream cut mid-string leaves a state open, and the parser says so instead of
// reporting the counts it happened to gather as the dump's contents.
func TestTruncatedStreamIsReportedAsUnclosed(t *testing.T) {
	st := parseNames(t, `CREATE TABLE public.t (id integer);
COPY public.t (id) FROM stdin;
1
\.
COMMENT ON TABLE public.t IS 'cut off here
`)
	if st.Unclosed == "" {
		t.Fatal("a stream cut inside a string was not reported as unclosed")
	}
}
