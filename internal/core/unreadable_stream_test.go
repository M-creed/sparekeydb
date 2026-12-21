package core

import (
	"context"
	"strings"
	"testing"
)

// The parser names the state the stream ended in, so a reader can tell which
// kind of half-read dump it is looking at.
func TestUnclosedNamesTheOpenState(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{"string", "CREATE TABLE public.t (id integer);\nCOMMENT ON TABLE public.t IS 'cut\n", "string literal"},
		{"body", "CREATE FUNCTION public.f() RETURNS void LANGUAGE sql AS $fn$\nSELECT 1;\n", "dollar-quoted body"},
		{"identifier", "CREATE TABLE public.\"cut (id integer);\n", "quoted identifier"},
	}
	for _, tc := range cases {
		st := parseNames(t, tc.body)
		if st.Unclosed == "" || !strings.Contains(st.Unclosed, tc.want) {
			t.Fatalf("%s: Unclosed = %q, want it to name %q", tc.name, st.Unclosed, tc.want)
		}
	}
}

// The drill publishes nothing from a stream it could not read to the end: the
// note says so, and the three checks that use the dump's own counts and names
// report that they could not run, so the verdict steps down.
func TestUnreadableStreamPublishesNoPartialCounts(t *testing.T) {
	eng := &drillEngine{server: "16.4", version: "16.4", restored: "1\n",
		stream: "CREATE TABLE public.t (id integer);\nCOPY public.t (id) FROM stdin;\n1\n\\.\nCOMMENT ON TABLE public.t IS 'cut\n"}
	useEngine(t, eng)

	rep, err := RunDrill(context.Background(), Options{
		DumpPath:   "../../test/fixtures/good.dump",
		TargetKind: "docker",
	})
	if err != nil {
		t.Fatalf("drill: %v", err)
	}
	notes := strings.Join(rep.Notes, "\n")
	if !strings.Contains(notes, "could not be read reliably") {
		t.Fatalf("no note about the unreadable stream: %q", notes)
	}
	for _, id := range []string{"verify.tables", "verify.rowcounts", "verify.constraints"} {
		var ch *Check
		for i := range rep.Verification.Checks {
			if rep.Verification.Checks[i].ID == id {
				ch = &rep.Verification.Checks[i]
			}
		}
		if ch == nil {
			t.Fatalf("no %s check", id)
		}
		if ch.Status != StatusSkip || !ch.FailedToRun {
			t.Fatalf("%s = %s failed_to_run=%v, want skip with failed_to_run", id, ch.Status, ch.FailedToRun)
		}
	}
	if rep.Run.ExitCode != 3 {
		t.Fatalf("exit = %d, want 3", rep.Run.ExitCode)
	}
	if !rep.HasReason("verify.check_skipped") {
		t.Fatalf("no verify.check_skipped reason: %+v", rep.Run.FailureReasons)
	}
}
