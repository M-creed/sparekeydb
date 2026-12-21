package core

import (
	"context"
	"os"
	"strings"
	"testing"
)

// An extension the target does not have has to be reported as such. The fixture
// names an extension no distribution ships, so the case is produced on every
// machine: a real one such as postgis can be installed on the machine running
// the test, and then the restore would succeed and prove nothing.
//
// The dump is plain SQL, so the target is a scratch database on the server the
// test is given. Without a DSN the test cannot run, and in CI the DSN is always
// there.
func TestAMissingExtensionIsReported(t *testing.T) {
	dsn := os.Getenv("SPAREKEYDB_TEST_DSN")
	if dsn == "" {
		if os.Getenv("SPAREKEYDB_REQUIRE_CAPTURE_TESTS") != "" {
			t.Fatal("SPAREKEYDB_REQUIRE_CAPTURE_TESTS is set but SPAREKEYDB_TEST_DSN is not: the extension test would have been skipped")
		}
		t.Skip("set SPAREKEYDB_TEST_DSN to a server to run the missing-extension test")
	}
	rep, err := RunDrill(context.Background(), Options{
		DumpPath:   "../../test/fixtures/missing-extension.sql",
		TargetKind: "local",
		DSN:        dsn,
		Logf:       func(string, ...any) {},
	})
	if err != nil {
		t.Fatalf("drill: %v", err)
	}
	if rep.Run.Result != ResultFail {
		t.Fatalf("result = %q, want fail; reasons: %+v", rep.Run.Result, rep.Run.FailureReasons)
	}
	var named bool
	for _, r := range rep.Run.FailureReasons {
		if r.Code == "verify.extension_missing" && strings.Contains(r.Detail, "sparekeydb_no_such_extension") {
			named = true
		}
	}
	if !named {
		t.Fatalf("no verify.extension_missing naming the extension; reasons: %+v", rep.Run.FailureReasons)
	}
	var check *Check
	for i := range rep.Verification.Checks {
		if rep.Verification.Checks[i].ID == "verify.extensions" {
			check = &rep.Verification.Checks[i]
		}
	}
	if check == nil {
		t.Fatal("the extension check is missing from the report")
	}
	if check.Status != StatusFail {
		t.Fatalf("verify.extensions = %q, want fail", check.Status)
	}
}
