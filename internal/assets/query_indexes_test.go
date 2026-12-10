package assets

import (
	"database/sql"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Catches a migration that leaves common expiry sorts scanning and sorting all assets.
func TestCommonExpirySortUsesIndexWithoutChangingRows(t *testing.T) {
	for _, table := range []string{"domains", "servers"} {
		t.Run(table, func(t *testing.T) {
			s, db := assetFixture(t)
			seedSortAssets(t, db, table, 2000)
			at := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
			args := s.expiryArgsAt(table, at)
			index := table + "_expiry_id"
			for _, column := range []string{"expires_on", "_expiry"} {
				for _, direction := range []string{"ASC", "DESC"} {
					query := s.expiryCTE(table) + fmt.Sprintf("SELECT * FROM filtered WHERE _management_status!='archived' ORDER BY %s %s,id %s LIMIT 20 OFFSET 20", column, direction, direction)
					plan := expiryQueryPlan(t, db, query, args)
					if !strings.Contains(plan, "USING INDEX "+index) || strings.Contains(plan, "USE TEMP B-TREE FOR ORDER BY") {
						t.Fatalf("%s %s did not use expiry index: %s", column, direction, plan)
					}
					indexed := expiryQueryRows(t, db, query, args)
					if _, err := db.Exec("DROP INDEX " + index); err != nil {
						t.Fatal(err)
					}
					withoutIndex := expiryQueryPlan(t, db, query, args)
					if !strings.Contains(withoutIndex, "USE TEMP B-TREE FOR ORDER BY") {
						t.Fatalf("missing baseline full sort: %s", withoutIndex)
					}
					baseline := expiryQueryRows(t, db, query, args)
					if !reflect.DeepEqual(indexed, baseline) {
						t.Fatalf("%s %s index changed returned rows", column, direction)
					}
					if _, err := db.Exec("CREATE INDEX " + index + " ON " + table + "(expires_on,id)"); err != nil {
						t.Fatal(err)
					}
				}
			}
		})
	}
}

func expiryQueryPlan(t *testing.T, db *sql.DB, query string, args []any) string {
	t.Helper()
	rows, err := db.Query("EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err = rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(plan, "; ")
}

func expiryQueryRows(t *testing.T, db *sql.DB, query string, args []any) []map[string]any {
	t.Helper()
	rows, err := db.Query(query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var result []map[string]any
	for rows.Next() {
		row, err := scanRow(rows)
		if err != nil {
			t.Fatal(err)
		}
		result = append(result, row)
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	return result
}
