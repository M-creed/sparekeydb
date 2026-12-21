package core

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// A listing that was never read is not a dump with zero tables: the JSON says
// null, so a reader cannot mistake an unmeasured count for a measured zero.
func TestUnreadListingIsNullNotZero(t *testing.T) {
	eng := &drillEngine{server: "16.4", version: "16.4", restored: "1\n",
		tocErr: errors.New("pg_restore: error: could not read from input file")}
	useEngine(t, eng)

	rep, err := RunDrill(context.Background(), Options{
		DumpPath:   "../../test/fixtures/good.dump",
		TargetKind: "docker",
		Logf:       func(string, ...any) {},
	})
	if err != nil {
		t.Fatalf("drill: %v", err)
	}
	if rep.Dump.TOC != nil {
		t.Fatalf("an unread listing produced counts: %+v", rep.Dump.TOC)
	}
	b, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"toc":null`) {
		t.Fatalf("the JSON does not say the listing was never read: %s", string(b)[:400])
	}
}
