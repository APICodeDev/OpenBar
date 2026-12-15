package trading

import (
	"net/http"
	"testing"
	"time"
)

// Bybit rejects a signed request when the local clock is outside recvWindow.
// The adapter must learn the venue's clock from /v5/market/time, apply the
// offset to the signed timestamp, and retry once after a 10002 rejection.
func TestBybitClockOffsetAndTimestampRetry(t *testing.T) {
	when := time.Unix(1700000000, 0)
	var stamps []string
	calls := 0
	routes := map[string]func(*http.Request) (int, string){
		"GET /v5/market/time": func(*http.Request) (int, string) {
			return 200, `{"retCode":0,"result":{"time":"1700000008000"}}`
		},
		"GET /v5/position/list": func(r *http.Request) (int, string) {
			calls++
			stamps = append(stamps, r.Header.Get("X-BAPI-TIMESTAMP"))
			if calls == 1 {
				return 200, `{"retCode":10002,"retMsg":"server timestamp out of range"}`
			}
			return 200, `{"retCode":0,"result":{"list":[]}}`
		},
	}
	c := fixedNowClient(t, Config{Exchange: Bybit, Market: Perpetual, APIKey: "k", Secret: "s"}, when, routes)
	if _, e := c.Positions(t.Context(), ""); e != nil {
		t.Fatalf("positions after timestamp retry: %v", e)
	}
	if calls != 2 {
		t.Fatalf("position calls = %d, want 2 with one timestamp retry", calls)
	}
	for _, ts := range stamps {
		if ts != "1700000008000" {
			t.Fatalf("signed timestamp = %s, want local clock + 8s offset", ts)
		}
	}
}

// Binance uses the same clock discipline with error -1021. A cancelled order
// is a safe retry: the venue rejected the timestamp before accepting it.
func TestBinanceClockOffsetAndTimestampRetry(t *testing.T) {
	when := time.Unix(1700000000, 0)
	var stamps []string
	calls := 0
	routes := map[string]func(*http.Request) (int, string){
		"GET /api/v3/time": func(*http.Request) (int, string) {
			return 200, `{"serverTime":1700000008000}`
		},
		"DELETE /api/v3/order": func(r *http.Request) (int, string) {
			calls++
			stamps = append(stamps, r.URL.Query().Get("timestamp"))
			if calls == 1 {
				return 400, `{"code":-1021,"msg":"Timestamp for this request is outside of the recvWindow."}`
			}
			return 200, `{"orderId":1,"symbol":"BTCUSDT","status":"CANCELED"}`
		},
	}
	c := fixedNowClient(t, Config{Exchange: Binance, Market: Spot, APIKey: "k", Secret: "s"}, when, routes)
	if e := c.Cancel(t.Context(), Order{ID: "1", Symbol: "BTCUSDT"}); e != nil {
		t.Fatalf("cancel after timestamp retry: %v", e)
	}
	if calls != 2 {
		t.Fatalf("cancel calls = %d, want 2", calls)
	}
	for _, ts := range stamps {
		if ts != "1700000008000" {
			t.Fatalf("signed timestamp = %s, want local clock + 8s offset", ts)
		}
	}
}
