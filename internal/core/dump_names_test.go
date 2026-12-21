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
