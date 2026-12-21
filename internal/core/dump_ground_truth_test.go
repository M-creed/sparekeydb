package core

import (
	"os"
	"sort"
	"testing"
)

// The fixture is real pg_dump output, so it is the best guard the parser has:
// what it records has to match what pg_restore -l reports for the matching
// archive. Values below come from `pg_restore -l test/fixtures/good.dump`.
func TestParserMatchesTheArchiveListing(t *testing.T) {
	f, err := os.Open("../../test/fixtures/good.sql")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	st, err := ParseSQLStream(f, StreamOpts{})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	wantTables := []string{"public.audit", "public.order_items", "public.orders", "public.users", "reporting.daily_totals"}
	wantIndexes := []string{"orders_note_idx", "orders_user_idx"}
	wantConstraints := []string{
		"audit_pkey", "daily_totals_pkey", "order_items_order_id_fkey", "order_items_pkey",
		"orders_pkey", "orders_user_id_fkey", "users_email_key", "users_pkey",
	}

	gotTables := append([]string(nil), st.Tables...)
	sort.Strings(gotTables)
	if !equalStrings(gotTables, wantTables) {
		t.Fatalf("tables = %v, want %v", gotTables, wantTables)
	}
	gotIndexes := append([]string(nil), st.IndexNames...)
	sort.Strings(gotIndexes)
	if !equalStrings(gotIndexes, wantIndexes) {
		t.Fatalf("index names = %v, want %v", gotIndexes, wantIndexes)
	}
	gotConstraints := append([]string(nil), st.ConstraintNames...)
	sort.Strings(gotConstraints)
	if !equalStrings(gotConstraints, wantConstraints) {
		t.Fatalf("constraint names = %v, want %v", gotConstraints, wantConstraints)
	}
	if len(st.RowsByTable) != 5 {
		t.Fatalf("rows_by_table has %d tables, want 5: %v", len(st.RowsByTable), st.RowsByTable)
	}
	if len(st.Owners) != 1 || st.Owners[0] != "postgres" {
		t.Fatalf("owners = %v, want [postgres]", st.Owners)
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
