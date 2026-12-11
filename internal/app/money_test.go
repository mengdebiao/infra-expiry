package app

import "testing"

func TestServerPriceRejectsInvalidMoneyWithoutWriting(t *testing.T) {
	c := setup(t)
	c.login("a-secure-password-123")
	for _, price := range []any{"中文", "1.001", "-1", "1e3", 29.90} {
		c.request("POST", "/api/v1/servers", map[string]any{"name": "invalid", "renewal_price": price}, 422)
	}
	if data(c.request("GET", "/api/v1/servers", nil, 200))["total"] != float64(0) {
		t.Fatal("invalid amount created a server")
	}
	s := c.request("POST", "/api/v1/servers", map[string]any{"name": "valid", "renewal_price": "0.10"}, 201)
	c.request("PATCH", path("servers", id(s)), map[string]any{"renewal_price": "0.123"}, 422)
	if data(c.request("GET", path("servers", id(s)), nil, 200))["renewal_price"] != "0.10" {
		t.Fatal("invalid update changed the price")
	}
}

func TestRenewalRejectsInvalidMoneyAtomically(t *testing.T) {
	c := setup(t)
	c.login("a-secure-password-123")
	s := c.request("POST", "/api/v1/servers", map[string]any{"name": "VM", "expires_on": "2030-01-01T15:59:59.000000000Z", "renewal_price": "0.10"}, 201)
	n := id(s)
	for _, price := range []any{"中文", "1.001", "-1", "1e3", 29.90} {
		c.request("POST", path("servers", n)+"/renewals", map[string]any{"request_key": "77777777-7777-4777-8777-777777777777", "mode": "record", "renewed_on": "2026-01-01", "expires_on": "2031-01-01T15:59:59.000000000Z", "price": price, "currency": "USD"}, 422)
	}
	if data(c.request("GET", path("servers", n)+"/renewals", nil, 200))["total"] != float64(0) {
		t.Fatal("invalid renewal created history")
	}
	current := data(c.request("GET", path("servers", n), nil, 200))
	if current["expires_on"] != "2030-01-01T15:59:59.000000000Z" || current["renewal_price"] != "0.10" {
		t.Fatal("invalid renewal modified the server")
	}
	c.request("POST", path("servers", n)+"/renewals", map[string]any{"request_key": "77777777-7777-4777-8777-777777777777", "mode": "record", "renewed_on": "2026-01-01", "expires_on": "2031-01-01T15:59:59.000000000Z", "price": "12345678901234567890.01", "currency": "USD"}, 201)
	current = data(c.request("GET", path("servers", n), nil, 200))
	if current["renewal_price"] != "0.10" {
		t.Fatal("actual payment replaced reference price")
	}
}
