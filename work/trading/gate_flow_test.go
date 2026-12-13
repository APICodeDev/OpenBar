package trading

import (
	"context"
	"net/http"
	"testing"
)

func TestGateFullFlow(t *testing.T) {
	routes := map[string]func(*http.Request) (int, string){
		"GET /api/v4/futures/usdt/accounts": func(r *http.Request) (int, string) {
			if r.Header.Get("SIGN") == "" {
				t.Error("missing Gate signature")
			}
			// Gate expects a seconds timestamp; milliseconds are rejected as a
			// >60s clock skew on the real venue.
			if ts := r.Header.Get("Timestamp"); len(ts) != 10 {
				t.Errorf("Gate Timestamp = %q, want 10-digit seconds", ts)
			}
			return 200, `{"total":"120","available":"100","locked":"20"}`
		},
		"GET /api/v4/futures/usdt/orders": func(r *http.Request) (int, string) {
			return 200, `[{"id":"1","text":"t-ob1","contract":"BTC_USDT","side":"buy","size":"1","price":"0","status":"open","create_time":"1700000000000"}]`
		},
		"GET /api/v4/futures/usdt/positions": func(r *http.Request) (int, string) {
			return 200, `[{"contract":"BTC_USDT","size":"1","entry_price":"59000","mark_price":"60000","unrealised_pnl":"1","leverage":"5","margin_mode":"cross"}]`
		},
		"POST /api/v4/futures/usdt/orders": func(r *http.Request) (int, string) {
			return 200, `{"id":"2","text":"` + bodyField(t, r, "text") + `"}`
		},
		"DELETE /api/v4/futures/usdt/orders/2": func(r *http.Request) (int, string) {
			return 200, `{"id":"2","text":"t-ob2"}`
		},
		"GET /api/v4/futures/usdt/price_orders": func(r *http.Request) (int, string) {
			return 200, `[]`
		},
		"POST /api/v4/futures/usdt/price_orders": func(r *http.Request) (int, string) {
			return 200, `{"id":"3"}`
		},
		"DELETE /api/v4/futures/usdt/price_orders/3": func(r *http.Request) (int, string) {
			return 200, `[]`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Gate, Market: Perpetual, APIKey: "k", Secret: "s"}, routes)
	bs, e := c.Balances(context.Background())
	if e != nil || len(bs) != 1 || bs[0].Free != "100" {
		t.Fatalf("balances: %v %+v", e, bs)
	}
	os, e := c.Orders(context.Background(), "BTC_USDT", false)
	if e != nil || len(os) != 1 || os[0].Symbol != "BTCUSDT" {
		t.Fatalf("orders: %v %+v", e, os)
	}
	ps, e := c.Positions(context.Background(), "BTC_USDT")
	if e != nil || len(ps) != 1 || ps[0].Amount != "1" {
		t.Fatalf("positions: %v %+v", e, ps)
	}
	o, e := c.Place(context.Background(), OrderRequest{Symbol: "BTC_USDT", Side: "buy", Type: "market", Amount: "1", ClientID: "ob2"})
	if e != nil || o.ID != "2" {
		t.Fatalf("place: %v %+v", e, o)
	}
	if e = c.Cancel(context.Background(), o); e != nil {
		t.Fatalf("cancel: %v", e)
	}
	if _, e = c.Protect(context.Background(), ps[0], "55000", "65000"); e != nil {
		t.Fatalf("protect: %v", e)
	}
}
