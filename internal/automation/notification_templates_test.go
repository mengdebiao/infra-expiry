package automation

import (
	"context"
	"testing"
	"time"

	"github.com/mengdebiao/infra-expiry/internal/assets"
)

func TestReminderTemplatesUseProviderAndBusinessTimezone(t *testing.T) {
	for _, tc := range []struct {
		name, timezone, today, table, want string
		asset                              map[string]any
	}{
		{"domain provider", "Asia/Shanghai", "2030-12-11", "domains", "域名：阿里云-example.com\n到期：2030-12-21 23:59:59\n剩余：10 天",
			map[string]any{"name": "example.com", "provider": "阿里云", "expires_on": "2030-12-21T15:59:59.000000000Z"}},
		{"domain without provider", "Asia/Shanghai", "2030-12-11", "domains", "域名：example.com\n到期：2030-12-21 23:59:59\n剩余：10 天",
			map[string]any{"name": "example.com", "expires_on": "2030-12-21T15:59:59.000000000Z"}},
		{"server provider", "Asia/Shanghai", "2030-12-11", "servers", "服务器：Hetzner-德国服务器\n到期：2030-12-16 23:59:59\n剩余：5 天",
			map[string]any{"name": "德国服务器", "provider": "Hetzner", "expires_on": "2030-12-16T15:59:59.000000000Z"}},
		{"server blank provider", "Asia/Shanghai", "2030-12-11", "servers", "服务器：香港服务器\n到期：2030-12-16 23:59:59\n剩余：5 天",
			map[string]any{"name": "香港服务器", "provider": "   ", "expires_on": "2030-12-16T15:59:59.000000000Z"}},
		{"server exact seconds", "Asia/Shanghai", "2030-12-11", "servers", "服务器：Example Cloud-精确期限\n到期：2030-12-11 13:10:30\n剩余：0 天",
			map[string]any{"name": "精确期限", "provider": "Example Cloud", "expires_on": "2030-12-11T13:10:30+08:00"}},
		{"domain fractional seconds", "America/New_York", "2030-07-10", "domains", "域名：example.com\n到期：2030-07-15 22:10:30\n剩余：5 天",
			map[string]any{"name": "example.com", "expires_on": "2030-07-16T02:10:30.123456789Z"}},
		{"SSL Shanghai", "Asia/Shanghai", "2030-12-11", "ssl_monitors", "SSL 证书：官网证书\n到期：2030-12-16 08:00:00\n剩余：5 天",
			map[string]any{"host": "example.com", "alias": "官网证书", "expiry_mode": "manual", "not_after": "2030-12-16T00:00:00Z"}},
		{"SSL offset and fractional seconds", "Asia/Shanghai", "2030-12-11", "ssl_monitors", "SSL 证书：example.com\n到期：2030-12-16 16:15:30\n剩余：5 天",
			map[string]any{"host": "example.com", "expiry_mode": "manual", "not_after": "2030-12-16T10:15:30.123456+02:00"}},
		{"SSL UTC", "UTC", "2030-12-11", "ssl_monitors", "SSL 证书：example.com\n到期：2030-12-16 00:00:00\n剩余：5 天",
			map[string]any{"host": "example.com", "expiry_mode": "manual", "not_after": "2030-12-16T00:00:00Z"}},
		{"SSL New York summer date rollover", "America/New_York", "2030-07-10", "ssl_monitors", "SSL 证书：example.com\n到期：2030-07-15 22:00:00\n剩余：5 天",
			map[string]any{"host": "example.com", "expiry_mode": "manual", "not_after": "2030-07-16T02:00:00Z"}},
		{"SSL New York winter date rollover", "America/New_York", "2030-12-11", "ssl_monitors", "SSL 证书：example.com\n到期：2030-12-15 21:00:00\n剩余：4 天",
			map[string]any{"host": "example.com", "expiry_mode": "manual", "not_after": "2030-12-16T02:00:00Z"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, cfg := fixture(t)
			cfg.BusinessTimezone = tc.timezone
			loc, err := cfg.BusinessLocation()
			if err != nil {
				t.Fatal(err)
			}
			ctx := context.Background()
			asset, err := assets.New(db, loc).Save(ctx, tc.table, 0, tc.asset)
			if err != nil {
				t.Fatal(err)
			}
			s, err := newService(db, cfg, dependencies{})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if _, err := s.ConfigureNotifications(ctx, map[string]any{"enabled": true, "bark_device_key": "isolated-template-fixture"}); err != nil {
				t.Fatal(err)
			}
			now, err := time.ParseInLocation("2006-01-02", tc.today, loc)
			if err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := s.queueReminders(ctx, now); err != nil {
					t.Fatal(err)
				}
			}
			var title, body, expiryVersion string
			if err := db.QueryRowContext(ctx, "SELECT title,body,expiry_version FROM notification_deliveries WHERE resource_type=? AND resource_id=?", tc.table, asset["id"]).Scan(&title, &body, &expiryVersion); err != nil {
				t.Fatal(err)
			}
			if title != "资产到期提醒" || body != tc.want {
				t.Fatalf("notification = %q / %q, want asset reminder / %q", title, body, tc.want)
			}
			field := "expires_on"
			if tc.table == "ssl_monitors" {
				field = "not_after"
			}
			if expiryVersion != asset[field] {
				t.Fatal("display formatting changed the expiry version")
			}
			var count int
			if err := db.QueryRowContext(ctx, "SELECT count(*) FROM notification_deliveries").Scan(&count); err != nil || count != 1 {
				t.Fatalf("daily reminder deduplication changed: count=%d, err=%v", count, err)
			}
		})
	}
}
