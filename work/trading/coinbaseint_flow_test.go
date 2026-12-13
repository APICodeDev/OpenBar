package trading

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestCoinbaseIntAuthAndFullFlow(t *testing.T) {
	authCalls := 0
	routes := map[string]func(*http.Request) (int, string){
		"POST /api/v2/public/auth": func(r *http.Request) (int, string) {
			authCalls++
			b, _ := io.ReadAll(r.Body)
			var m map[string]any
			_ = json.Unmarshal(b, &m)
			if str(m, "method") != "public/auth" {
				t.Errorf("auth method = %q", str(m, "method"))
			}
			params := obj(m["params"])
			if str(params, "grant_type") != "coinbase_cdp" || !strings.HasPrefix(str(params, "token"), "ey") {
				t.Errorf("auth params = %+v", params)
			}
			return 200, `{"jsonrpc":"2.0","result":{"access_token":"gateway-token","expires_in":900}}`
		},
		"GET /api/v2/private/get_account_summaries": func(r *http.Request) (int, string) {
			if r.Header.Get("Authorization") != "Bearer gateway-token" {
				t.Errorf("bearer token missing")
			}
			return 200, `{"jsonrpc":"2.0","result":{"summaries":[{"currency":"USD","available_funds":"1000","margin_balance":"1100"},{"currency":"BTC","available_funds":"0.5","equity":"0.5"}]}}`
		},
		"GET /api/v2/private/get_positions": func(r *http.Request) (int, string) {
			return 200, `{"jsonrpc":"2.0","result":[{"instrument_name":"BTC-USD-PERP","direction":"buy","size":"0.5","size_currency":"0.5","average_price":"60000","mark_price":"61000","floating_profit_loss":"500","leverage":5}]}`
		},
		"GET /api/v2/private/get_open_orders_by_instrument": func(r *http.Request) (int, string) {
			return 200, `{"jsonrpc":"2.0","result":[{"order_id":"o1","label":"ob1","instrument_name":"BTC-USD-PERP","direction":"buy","order_type":"limit","amount":"0.1","filled_amount":"0","price":"60000","order_state":"open","creation_timestamp":1700000000000}]}`
		},
		"GET /api/v2/private/get_order_history_by_instrument": func(r *http.Request) (int, string) {
			return 200, `{"jsonrpc":"2.0","result":[{"order_id":"o1","label":"ob1","instrument_name":"BTC-USD-PERP","direction":"buy","order_type":"limit","amount":"0.1","filled_amount":"0.1","price":"60000","order_state":"filled","creation_timestamp":1700000000000}]}`
		},
		"GET /api/v2/private/get_leverage": func(r *http.Request) (int, string) {
			return 200, `{"jsonrpc":"2.0","result":{"instrument_name":"BTC-USD-PERP","leverage":5}}`
		},
		"GET /api/v2/private/buy": func(r *http.Request) (int, string) {
			q := r.URL.Query()
			if q.Get("instrument_name") != "BTC-USD-PERP" || q.Get("label") == "" {
				t.Errorf("buy params = %v", q)
			}
			label := q.Get("label")
			return 200, `{"jsonrpc":"2.0","result":{"order":{"order_id":"o2","label":"` + label + `","instrument_name":"BTC-USD-PERP","direction":"buy","order_type":"market","amount":"0.1","filled_amount":"0","order_state":"open","creation_timestamp":1700000000000},"trades":[]}}`
		},
		"GET /api/v2/private/sell": func(r *http.Request) (int, string) {
			label := r.URL.Query().Get("label")
			return 200, `{"jsonrpc":"2.0","result":{"order":{"order_id":"o3","label":"` + label + `","instrument_name":"BTC-USD-PERP","direction":"sell","order_type":"stop_market","amount":"0.1","filled_amount":"0","trigger_price":"55000","order_state":"open","creation_timestamp":1700000000000},"trades":[]}}`
		},
		"GET /api/v2/private/get_order_state_by_label": func(r *http.Request) (int, string) {
			return 200, `{"jsonrpc":"2.0","result":{"order_id":"o2","label":"ob2","instrument_name":"BTC-USD-PERP","direction":"buy","order_type":"market","amount":"0.1","order_state":"open"}}`
		},
		"GET /api/v2/private/cancel": func(r *http.Request) (int, string) {
			if r.URL.Query().Get("order_id") != "o2" {
				t.Errorf("cancel order_id = %q", r.URL.Query().Get("order_id"))
			}
			return 200, `{"jsonrpc":"2.0","result":{"order_id":"o2","order_state":"cancelled"}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: CoinbaseInt, Market: Perpetual, APIKey: "key-name", Secret: testPEMKey}, routes)

	bs, e := c.Balances(context.Background())
	if e != nil || len(bs) != 2 {
		t.Fatalf("balances: %v %+v", e, bs)
	}
	ps, e := c.Positions(context.Background(), "BTC-USD-PERP")
	if e != nil || len(ps) != 1 || ps[0].Side != "long" || ps[0].Leverage != "5" {
		t.Fatalf("positions: %v %+v", e, ps)
	}
	os, e := c.Orders(context.Background(), "BTC-USD-PERP", false)
	if e != nil || len(os) != 1 || os[0].ID != "o1" {
		t.Fatalf("orders: %v %+v", e, os)
	}
	hs, e := c.Orders(context.Background(), "BTC-USD-PERP", true)
	if e != nil || len(hs) != 1 || hs[0].Filled != "0.1" {
		t.Fatalf("history: %v %+v", e, hs)
	}
	lv, e := c.AccountLeverages(context.Background(), "BTC-USD-PERP")
	if e != nil || len(lv) != 1 || lv[0].Value != 5 {
		t.Fatalf("leverage: %v %+v", e, lv)
	}
	o, e := c.Place(context.Background(), OrderRequest{Symbol: "BTC-USD-PERP", Side: "buy", Type: "market", Amount: "0.1", ClientID: "ob2"})
	if e != nil || o.ID != "o2" {
		t.Fatalf("place: %v %+v", e, o)
	}
	if e = c.Cancel(context.Background(), o); e != nil {
		t.Fatalf("cancel: %v", e)
	}
	prot, e := c.Protect(context.Background(), ps[0], "55000", "")
	if e != nil || len(prot) != 1 || !prot[0].Algo || prot[0].TriggerPrice != "55000" {
		t.Fatalf("protect: %v %+v", e, prot)
	}
	if authCalls != 1 {
		t.Errorf("auth called %d times, want 1 (token should be cached)", authCalls)
	}
}

func TestCoinbaseIntTokenRefresh(t *testing.T) {
	authCalls := 0
	routes := map[string]func(*http.Request) (int, string){
		"POST /api/v2/public/auth": func(r *http.Request) (int, string) {
			authCalls++
			return 200, `{"jsonrpc":"2.0","result":{"access_token":"token-` + strconv.Itoa(authCalls) + `","expires_in":900}}`
		},
		"GET /api/v2/private/get_positions": func(r *http.Request) (int, string) {
			return 200, `{"jsonrpc":"2.0","result":[]}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: CoinbaseInt, Market: Perpetual, APIKey: "k", Secret: testPEMKey}, routes)
	if _, e := c.Positions(context.Background(), ""); e != nil {
		t.Fatalf("first positions: %v", e)
	}
	if _, e := c.Positions(context.Background(), ""); e != nil {
		t.Fatalf("second positions: %v", e)
	}
	if authCalls != 1 {
		t.Errorf("auth calls = %d, want 1 (token cached)", authCalls)
	}
	// Force expiry; the next call must re-authenticate.
	c.cbIntTokenExp = c.now().Add(-time.Second)
	if _, e := c.Positions(context.Background(), ""); e != nil {
		t.Fatalf("after expiry: %v", e)
	}
	if authCalls != 2 {
		t.Errorf("auth calls after expiry = %d, want 2", authCalls)
	}
}

func TestCoinbaseIntWireAmount(t *testing.T) {
	c := newRoutedClient(t, Config{Exchange: CoinbaseInt, Market: Perpetual, APIKey: "k", Secret: testPEMKey}, nil)
	if got := c.coinbaseIntWireAmount(t.Context(), OrderRequest{Symbol: "BTC-PERPETUAL", Amount: "0.0002", Price: "50000"}); got != "10.00" {
		t.Errorf("base-to-USD amount = %q, want 10.00", got)
	}
	if got := c.coinbaseIntWireAmount(t.Context(), OrderRequest{Symbol: "BTC-PERPETUAL", Amount: "10", QuantityUnit: "quote"}); got != "10" {
		t.Errorf("quote amount = %q, want 10", got)
	}
	// USDC linear contracts take base coins directly; quote-unit callers
	// must be converted from USDC into base coins at the supplied price.
	if got := c.coinbaseIntWireAmount(t.Context(), OrderRequest{Symbol: "BTC_USDC-PERPETUAL", Amount: "0.0002", Price: "50000"}); got != "0.0002" {
		t.Errorf("USDC base amount = %q, want 0.0002", got)
	}
	if got := c.coinbaseIntWireAmount(t.Context(), OrderRequest{Symbol: "BTC_USDC-PERPETUAL", Amount: "10", Price: "50000", QuantityUnit: "quote"}); got != "0.00020000" {
		t.Errorf("USDC quote-to-base amount = %q, want 0.00020000", got)
	}
}

func TestCoinbaseIntBlankSymbolOrderQueries(t *testing.T) {
	var gotInclude, gotCurrency string
	routes := map[string]func(*http.Request) (int, string){
		"POST /api/v2/public/auth": func(*http.Request) (int, string) {
			return 200, `{"jsonrpc":"2.0","result":{"access_token":"gateway-token","expires_in":900}}`
		},
		"GET /api/v2/private/get_open_orders": func(*http.Request) (int, string) {
			return 200, `{"jsonrpc":"2.0","result":[{"order_id":"o-open","label":"ob1","instrument_name":"BTC_USDC-PERPETUAL","direction":"buy","order_type":"limit","amount":"0.0001","filled_amount":"0","price":"30000","order_state":"open","creation_timestamp":1700000000000}]}`
		},
		"GET /api/v2/private/get_order_history_by_currency": func(r *http.Request) (int, string) {
			gotInclude = r.URL.Query().Get("include_unfilled")
			gotCurrency = r.URL.Query().Get("currency")
			return 200, `{"jsonrpc":"2.0","result":[{"order_id":"o-cancel","label":"ob2","instrument_name":"BTC_USDC-PERPETUAL","direction":"buy","order_type":"market","amount":"0.0001","filled_amount":"0","price":"0","average_price":"46600","order_state":"cancelled","creation_timestamp":1700000000000}]}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: CoinbaseInt, Market: Perpetual, APIKey: "k", Secret: testPEMKey}, routes)
	open, e := c.Orders(context.Background(), "", false)
	if e != nil || len(open) != 1 || open[0].ID != "o-open" {
		t.Fatalf("open orders: %v %+v", e, open)
	}
	hist, e := c.Orders(context.Background(), "", true)
	if e != nil || len(hist) != 1 {
		t.Fatalf("history: %v %+v", e, hist)
	}
	if gotInclude != "true" || gotCurrency != "USDC" {
		t.Fatalf("history params: include_unfilled=%q currency=%q", gotInclude, gotCurrency)
	}
	o := hist[0]
	if o.ID != "o-cancel" || o.Status != "cancelled" || o.Price != "46600" || o.Symbol != "BTC_USDC-PERPETUAL" {
		t.Fatalf("history row = %+v", o)
	}
}

func TestCoinbaseIntTakeProfitUsesTakeMarket(t *testing.T) {
	var orderType, trigger string
	routes := map[string]func(*http.Request) (int, string){
		"POST /api/v2/public/auth": func(*http.Request) (int, string) {
			return 200, `{"jsonrpc":"2.0","result":{"access_token":"gateway-token","expires_in":900}}`
		},
		"GET /api/v2/private/get_positions": func(*http.Request) (int, string) {
			return 200, `{"jsonrpc":"2.0","result":[{"instrument_name":"BTC-USD-PERP","direction":"buy","size":"0.0012","size_currency":"0.0012","average_price":"46776.333","mark_price":"46866.59","leverage":5}]}`
		},
		"GET /api/v2/private/sell": func(r *http.Request) (int, string) {
			q := r.URL.Query()
			orderType, trigger = q.Get("type"), q.Get("trigger_price")
			return 200, `{"jsonrpc":"2.0","result":{"order":{"order_id":"tp1","label":"` + q.Get("label") + `","instrument_name":"BTC-USD-PERP","direction":"sell","order_type":"take_market","amount":"0.0012","filled_amount":"0","trigger_price":"46968","order_state":"untriggered"}}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: CoinbaseInt, Market: Perpetual, APIKey: "key-name", Secret: testPEMKey}, routes)
	orders, e := c.Protect(context.Background(), Position{Symbol: "BTC-USD-PERP", Side: "long", Amount: "0.0012", PositionSide: "net"}, "", "46968")
	if e != nil || len(orders) != 1 {
		t.Fatalf("protect: %v %+v", e, orders)
	}
	if orderType != "take_market" || trigger != "46968" {
		t.Fatalf("sell params: type=%q trigger=%q", orderType, trigger)
	}
	if orders[0].ClientID == "" || orders[0].Symbol != "BTC-USD-PERP" {
		t.Fatalf("protected order = %+v", orders[0])
	}
}
