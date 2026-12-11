package assets

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestDashboardPrioritizesExactExpiryAcrossManagedAssets(t *testing.T) {
	s, _ := assetFixture(t)
	ctx := context.Background()
	day := time.Now().In(s.loc).AddDate(0, 0, -2)
	start := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, s.loc)
	want := []string{}
	for _, table := range []string{"domains", "servers"} {
		for i := 12; i >= 1; i-- {
			_, err := s.Save(ctx, table, 0, map[string]any{"name": fmt.Sprintf("%s-%02d.example", table, i), "expires_on": start.Add(time.Duration(i) * time.Second).Format(time.RFC3339)})
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	for i := 1; i <= 6; i++ {
		want = append(want, fmt.Sprintf("domains-%02d.example", i), fmt.Sprintf("servers-%02d.example", i))
	}
	dashboard, err := s.Dashboard(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rows := dashboard["attention"].([]map[string]any)
	if len(rows) != len(want) {
		t.Fatalf("attention length=%d", len(rows))
	}
	for i, row := range rows {
		if row["name"] != want[i] {
			t.Fatalf("attention[%d]=%v, want %s", i, row["name"], want[i])
		}
	}
}

// Losing the time or comparing offsets as text must not change the expiry boundary.
func TestManagedAssetsKeepExactExpiryAndArchiveAtDeadline(t *testing.T) {
	for _, table := range []string{"domains", "servers"} {
		t.Run(table, func(t *testing.T) {
			s, db := assetFixture(t)
			row, err := s.Save(context.Background(), table, 0, map[string]any{"name": "deadline.example", "expires_on": "2030-12-11T13:10:30+08:00"})
			if err != nil {
				t.Fatal(err)
			}
			if row["expires_on"] != "2030-12-11T05:10:30.000000000Z" {
				t.Fatalf("stored expiry = %v", row["expires_on"])
			}
			if _, err = db.Exec("UPDATE " + table + " SET management_status='retiring'"); err != nil {
				t.Fatal(err)
			}
			for _, tc := range []struct{ at, status, state string }{
				{"2030-12-11T05:10:29.999999999Z", "due_today", "retiring"},
				{"2030-12-11T05:10:30Z", "expired", "archived"},
				{"2030-12-11T05:10:31Z", "expired", "archived"},
			} {
				at, _ := time.Parse(time.RFC3339Nano, tc.at)
				var status, state string
				if err = db.QueryRow(s.expiryCTE(table)+"SELECT _status,_management_status FROM filtered", s.expiryArgsAt(table, at)...).Scan(&status, &state); err != nil {
					t.Fatal(err)
				}
				if status != tc.status || state != tc.state {
					t.Fatalf("at %s: %s/%s, want %s/%s", tc.at, status, state, tc.status, tc.state)
				}
			}
		})
	}
}

// Renewal validation must compare the real instants, including offset changes.
func TestRenewalAndCorrectionUseExactInstants(t *testing.T) {
	s, _ := assetFixture(t)
	ctx := context.Background()
	row, err := s.Save(ctx, "servers", 0, map[string]any{"name": "renew-deadline", "purchased_on": "2020-01-01", "expires_on": "2030-12-11T13:10:30+08:00"})
	if err != nil {
		t.Fatal(err)
	}
	id := row["id"].(int64)
	input := map[string]any{"request_key": "10101010-1010-4010-8010-101010101010", "mode": "record", "renewed_on": "2026-01-01", "previous_expires_on": "2030-12-11T05:10:30Z", "expires_on": "2030-12-11T05:10:31Z", "currency": "CNY"}
	renewal, err := s.CreateRenewal(ctx, "servers", id, input)
	if err != nil {
		t.Fatal(err)
	}
	if renewal["expires_on"] != "2030-12-11T05:10:31.000000000Z" {
		t.Fatal(renewal)
	}
	corrected, err := s.CorrectExpiry(ctx, "servers", id, map[string]any{"source": "manual", "expires_on": "2030-12-11T13:10:32+08:00", "expected_expires_on": "2030-12-11T05:10:31.000000000Z"})
	if err != nil || corrected["expires_on"] != "2030-12-11T05:10:32.000000000Z" {
		t.Fatalf("correction=%v, err=%v", corrected, err)
	}
	input["request_key"] = "20202020-2020-4020-8020-202020202020"
	input["expires_on"] = "2030-12-11T06:10:29+01:00"
	if _, err = s.CreateRenewal(ctx, "servers", id, input); err == nil {
		t.Fatal("accepted an earlier expiry disguised by offset")
	}
}

func TestExpiryInputRejectsDatesAndRetainsFractionalSeconds(t *testing.T) {
	s, _ := assetFixture(t)
	ctx := context.Background()
	for _, invalid := range []string{"2030-12-11", "2030-12-11T13:10:30", "2030-02-30T13:10:30+08:00", "2030-12-11T13:10:60+08:00"} {
		if _, err := s.Save(ctx, "servers", 0, map[string]any{"name": "invalid", "expires_on": invalid}); err == nil {
			t.Fatalf("accepted %s", invalid)
		}
	}
	asset, err := s.Save(ctx, "servers", 0, map[string]any{"name": "precision", "expires_on": "2030-12-11T13:10:30.123456789+08:00"})
	if err != nil || asset["expires_on"] != "2030-12-11T05:10:30.123456789Z" {
		t.Fatal(asset, err)
	}
}
