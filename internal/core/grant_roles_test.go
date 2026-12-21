package core

import (
	"context"
	"os"
	"strings"
	"testing"
)

// A role that only receives privileges owns nothing. Reading the dump's owners
// alone left it out, so a dump granting to a role the target does not have said
// nothing about it.
func TestGranteeNamesReadsTheRoleList(t *testing.T) {
	cases := []struct {
		stmt string
		want []string
	}{
		{"GRANT SELECT ON TABLE public.users TO app_reader;", []string{"app_reader"}},
		{"GRANT ALL ON SCHEMA public TO app_reader, \"Analyst\";", []string{"app_reader", "Analyst"}},
		{"GRANT SELECT ON TABLE public.users TO app_reader WITH GRANT OPTION;", []string{"app_reader"}},
		{"REVOKE ALL ON TABLE public.users FROM app_reader;", []string{"app_reader"}},
		{"REVOKE ALL ON TABLE public.users FROM PUBLIC;", nil},
		{"GRANT SELECT ON TABLE public.users TO GROUP app_reader;", []string{"app_reader"}},
		{"ALTER DEFAULT PRIVILEGES FOR ROLE postgres IN SCHEMA public GRANT SELECT ON TABLES TO app_reader;", []string{"app_reader"}},
		{"GRANT USAGE ON SCHEMA public TO CURRENT_USER;", nil},
		{"GRANT SELECT ON TABLE public.users TO app_reader, auditor;", []string{"app_reader", "auditor"}},
	}
	for _, c := range cases {
		got := granteeNames(c.stmt)
		if strings.Join(got, "|") != strings.Join(c.want, "|") {
			t.Errorf("%s -> %v, want %v", c.stmt, got, c.want)
		}
	}
}

// The parser walks every dump's SQL, so the grantees have to come out of the
// same pass that reads the owners.
func TestParseSQLStreamCollectsGrantees(t *testing.T) {
	body := `--
-- PostgreSQL database dump
--
CREATE TABLE public.users (
    id integer
);
ALTER TABLE public.users OWNER TO postgres;
GRANT SELECT ON TABLE public.users TO app_reader;
REVOKE ALL ON TABLE public.users FROM PUBLIC;
`
	st, err := ParseSQLStream(strings.NewReader(body), StreamOpts{})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if strings.Join(st.Owners, ",") != "postgres" {
		t.Fatalf("owners = %v", st.Owners)
	}
	if strings.Join(st.Grantees, ",") != "app_reader" {
		t.Fatalf("grantees = %v, want app_reader", st.Grantees)
	}
}

// And the drill has to say it out loud: the warning names the role, instead of
// the report staying silent about a grant the target cannot honour.
func TestAMissingGrantRoleIsNamedInTheReport(t *testing.T) {
	eng := &drillEngine{
		server: "16.4", version: "16.4",
		stream: `--
-- PostgreSQL database dump
--
CREATE TABLE public.t (
    id integer
);
COPY public.t (id) FROM stdin;
1
\.
ALTER TABLE public.t OWNER TO postgres;
GRANT SELECT ON TABLE public.t TO app_reader;
`,
	}
	useEngine(t, eng)
	rep, err := RunDrill(context.Background(), Options{
		DumpPath:   "../../test/fixtures/good.sql",
		TargetKind: "docker",
		Logf:       func(string, ...any) {},
	})
	if err != nil {
		t.Fatalf("drill: %v", err)
	}
	var found *Reason
	for i := range rep.Run.FailureReasons {
		if rep.Run.FailureReasons[i].Code == "restore.roles_missing" {
			found = &rep.Run.FailureReasons[i]
		}
	}
	if found == nil {
		t.Fatalf("a grant to a role the target does not have was not reported; reasons: %+v", rep.Run.FailureReasons)
	}
	if !strings.Contains(found.Message, "app_reader") {
		t.Fatalf("the warning does not name the role: %q", found.Message)
	}
	if found.Severity != SevWarn {
		t.Fatalf("the warning is severity %q, want warn", found.Severity)
	}
	// postgres is in the dump too, but the fake target has no roles at all, so
	// both are named: the test is about app_reader being there at all.
	if !strings.Contains(found.Message, "postgres") {
		t.Fatalf("the owner role dropped out of the count: %q", found.Message)
	}
}

// A report for a dump that could not be read still says which file it was and
// how big it was. Zero bytes reads as an empty file, which is a different fault
// with a different cause.
func TestAReportForAnUnreadableDumpKeepsTheFileSize(t *testing.T) {
	fi, err := os.Stat("../../test/fixtures/not-a-dump.dump")
	if err != nil {
		t.Fatalf("stat the fixture: %v", err)
	}
	rep, err := RunDrill(context.Background(), Options{
		DumpPath:   "../../test/fixtures/not-a-dump.dump",
		TargetKind: "docker",
		Logf:       func(string, ...any) {},
	})
	if err != nil {
		t.Fatalf("drill: %v", err)
	}
	if rep.Run.Result != ResultError {
		t.Fatalf("result = %q, want error", rep.Run.Result)
	}
	if rep.Dump.Path != "../../test/fixtures/not-a-dump.dump" {
		t.Fatalf("dump.path = %q", rep.Dump.Path)
	}
	if rep.Dump.SizeBytes != fi.Size() {
		t.Fatalf("dump.size_bytes = %d, want %d", rep.Dump.SizeBytes, fi.Size())
	}
}
