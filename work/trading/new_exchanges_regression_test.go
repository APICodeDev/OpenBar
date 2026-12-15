package trading

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// Regression coverage for the support matrix: spot paths for Bybit/Gate,
// history streams, and per-exchange market validation. These were initially
// run as temporary overlay tests and are now part of the repository suite.

func inspectBody(t *testing.T, r *http.Request) map[string]any {
	t.Helper()
	b, _ := io.ReadAll(r.Body)
	r.Body = ioNopCloser(strings.NewReader(string(b)))
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	return m
}

func testBase64Secret(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

// Real Bybit UNIFIED accounts leave availableToWithdraw blank and nest coins
// under list[].coin[]. The adapter must parse that shape without rejecting the
// row (found during a live account smoke test).
func TestBybitUnifiedBalanceRealShape(t *testing.T) {
	routes := map[string]func(*http.Request) (int, string){
		"GET /v5/account/wallet-balance": func(r *http.Request) (int, string) {
			return 200, `{"retCode":0,"result":{"list":[{"accountType":"UNIFIED","coin":[{"coin":"USDT","availableToWithdraw":"","equity":"102.0566","walletBalance":"102.0566","locked":"0"}]}]}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Bybit, Market: Perpetual, APIKey: "k", Secret: "s"}, routes)
	bs, e := c.Balances(context.Background())
	if e != nil || len(bs) != 1 || bs[0].Asset != "USDT" || bs[0].Free != "102.0566" {
		t.Fatalf("unified balances: %v %+v", e, bs)
	}
}

func TestBybitUnifiedBalanceSubtractsReservedMargin(t *testing.T) {
	routes := map[string]func(*http.Request) (int, string){
		"GET /v5/account/wallet-balance": func(r *http.Request) (int, string) {
			return 200, `{"retCode":0,"result":{"list":[{"accountType":"UNIFIED","totalAvailableBalance":"20.84909321","coin":[{"coin":"USDT","availableToWithdraw":"","walletBalance":"102.00731486","equity":"102.13625486","totalOrderIM":"76.5678592","totalPositionIM":"4.70365389","locked":"0"}]}]}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Bybit, Market: Spot, APIKey: "k", Secret: "s"}, routes)
	bs, e := c.Balances(context.Background())
	if e != nil || len(bs) != 1 {
		t.Fatalf("unified balances: %v %+v", e, bs)
	}
	if got := bs[0].Free; got != "20.73580177" {
		t.Fatalf("free = %q, want walletBalance minus reserved margin", got)
	}
}

func TestBybitSpotFallsBackToUnifiedWallet(t *testing.T) {
	calls := 0
	routes := map[string]func(*http.Request) (int, string){
		"GET /v5/account/wallet-balance": func(r *http.Request) (int, string) {
			calls++
			account := r.URL.Query().Get("accountType")
			if calls == 1 && account != "SPOT" {
				t.Errorf("first accountType = %q, want SPOT", account)
			}
			if calls == 2 && account != "UNIFIED" {
				t.Errorf("fallback accountType = %q, want UNIFIED", account)
			}
			if calls == 1 {
				return 200, `{"retCode":10001,"retMsg":"accountType only support UNIFIED."}`
			}
			return 200, `{"retCode":0,"result":{"list":[{"accountType":"UNIFIED","coin":[{"coin":"USDT","availableToWithdraw":"42","walletBalance":"42","locked":"0"}]}]}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Bybit, Market: Spot, APIKey: "k", Secret: "s"}, routes)
	bs, e := c.Balances(context.Background())
	if e != nil || calls != 2 || len(bs) != 1 || bs[0].Asset != "USDT" || bs[0].Free != "42" {
		t.Fatalf("unified spot fallback: calls=%d err=%v balances=%+v", calls, e, bs)
	}
}

func TestBybitSpotFlow(t *testing.T) {
	routes := map[string]func(*http.Request) (int, string){
		"GET /v5/account/wallet-balance": func(r *http.Request) (int, string) {
			if got := r.URL.Query().Get("accountType"); got != "SPOT" {
				t.Errorf("accountType = %q, want SPOT", got)
			}
			return 200, `{"retCode":0,"result":{"list":[{"accountType":"UNIFIED","coin":[{"coin":"BTC","availableToWithdraw":"0.5","walletBalance":"0.6","locked":"0.1"}]}]}}`
		},
		"GET /v5/order/realtime": func(r *http.Request) (int, string) {
			if got := r.URL.Query().Get("category"); got != "spot" {
				t.Errorf("category = %q, want spot", got)
			}
			return 200, `{"retCode":0,"result":{"list":[{"orderId":"1","orderLinkId":"ob1","symbol":"BTCUSDT","side":"Buy","orderType":"Limit","qty":"0.01","price":"60000","orderStatus":"New","createTime":"1700000000000"}]}}`
		},
		"POST /v5/order/create": func(r *http.Request) (int, string) {
			m := inspectBody(t, r)
			if got := str(m, "category"); got != "spot" {
				t.Errorf("category = %q, want spot", got)
			}
			if got := str(m, "marketUnit"); got != "quoteCoin" {
				t.Errorf("marketUnit = %q, want quoteCoin", got)
			}
			id := str(m, "orderLinkId")
			return 200, `{"retCode":0,"result":{"orderId":"2","orderLinkId":"` + id + `"}}`
		},
		"POST /v5/order/cancel": func(r *http.Request) (int, string) {
			if got := bodyField(t, r, "category"); got != "spot" {
				t.Errorf("category = %q, want spot", got)
			}
			return 200, `{"retCode":0,"result":{"orderId":"2","orderLinkId":"ob2"}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Bybit, Market: Spot, APIKey: "k", Secret: "s"}, routes)
	ctx := context.Background()
	bs, e := c.Balances(ctx)
	if e != nil || len(bs) != 1 || bs[0].Asset != "BTC" || bs[0].Free != "0.5" {
		t.Fatalf("balances: %v %+v", e, bs)
	}
	os, e := c.Orders(ctx, "BTCUSDT", false)
	if e != nil || len(os) != 1 || os[0].ID != "1" {
		t.Fatalf("orders: %v %+v", e, os)
	}
	o, e := c.Place(ctx, OrderRequest{Symbol: "BTCUSDT", Side: "buy", Type: "market", Amount: "100", QuantityUnit: "quote", ClientID: "ob2"})
	if e != nil || o.ID != "2" || o.ClientID != "ob2" {
		t.Fatalf("place: %v %+v", e, o)
	}
	if e = c.Cancel(ctx, o); e != nil {
		t.Fatalf("cancel: %v", e)
	}
	ps, e := c.Positions(ctx, "")
	if e != nil || len(ps) != 0 {
		t.Fatalf("spot positions: %v %+v", e, ps)
	}
	lev, e := c.AccountLeverages(ctx, "BTCUSDT")
	if e != nil || len(lev) != 0 {
		t.Fatalf("spot leverages: %v %+v", e, lev)
	}
}

func TestGateSpotFlow(t *testing.T) {
	routes := map[string]func(*http.Request) (int, string){
		"GET /api/v4/spot/accounts": func(r *http.Request) (int, string) {
			return 200, `[{"currency":"USDT","available":"100","locked":"20"}]`
		},
		"GET /api/v4/spot/orders": func(r *http.Request) (int, string) {
			if got := r.URL.Query().Get("currency_pair"); got != "BTC_USDT" {
				t.Errorf("currency_pair = %q, want BTC_USDT", got)
			}
			return 200, `[{"id":"1","text":"t-ob1","currency_pair":"BTC_USDT","side":"buy","size":"0.01","price":"60000","status":"open","create_time":"1700000000000"}]`
		},
		"POST /api/v4/spot/orders": func(r *http.Request) (int, string) {
			if got := r.URL.Query().Get("currency_pair"); got != "BTC_USDT" {
				t.Errorf("currency_pair = %q, want BTC_USDT", got)
			}
			m := inspectBody(t, r)
			if got := str(m, "currency_pair"); got != "BTC_USDT" {
				t.Errorf("body currency_pair = %q, want BTC_USDT", got)
			}
			if got := str(m, "symbol"); got != "" {
				t.Errorf("body symbol = %q, want empty", got)
			}
			id := str(m, "text")
			return 200, `{"id":"2","text":"` + id + `"}`
		},
		"DELETE /api/v4/spot/orders/2": func(r *http.Request) (int, string) {
			if got := r.URL.Query().Get("currency_pair"); got != "BTC_USDT" {
				t.Errorf("currency_pair = %q, want BTC_USDT", got)
			}
			return 200, `{"id":"2","text":"t-ob2"}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Gate, Market: Spot, APIKey: "k", Secret: "s"}, routes)
	ctx := context.Background()
	bs, e := c.Balances(ctx)
	if e != nil || len(bs) != 1 || bs[0].Free != "100" || bs[0].Total != "120" {
		t.Fatalf("balances: %v %+v", e, bs)
	}
	os, e := c.Orders(ctx, "BTC_USDT", false)
	if e != nil || len(os) != 1 || os[0].Symbol != "BTC_USDT" {
		t.Fatalf("orders: %v %+v", e, os)
	}
	o, e := c.Place(ctx, OrderRequest{Symbol: "BTC_USDT", Side: "buy", Type: "market", Amount: "100", QuantityUnit: "quote", ClientID: "ob2"})
	if e != nil || o.ID != "2" || o.ClientID != "ob2" {
		t.Fatalf("place: %v %+v", e, o)
	}
	if e = c.Cancel(ctx, o); e != nil {
		t.Fatalf("cancel: %v", e)
	}
	ps, e := c.Positions(ctx, "")
	if e != nil || len(ps) != 0 {
		t.Fatalf("spot positions: %v %+v", e, ps)
	}
	lev, e := c.AccountLeverages(ctx, "BTC_USDT")
	if e != nil || len(lev) != 0 {
		t.Fatalf("spot leverages: %v %+v", e, lev)
	}
}

func TestBybitHistoryOrders(t *testing.T) {
	calls := 0
	routes := map[string]func(*http.Request) (int, string){
		"GET /v5/order/history": func(r *http.Request) (int, string) {
			calls++
			if got := r.URL.Query().Get("category"); got != "linear" {
				t.Errorf("category = %q, want linear", got)
			}
			if r.URL.Query().Get("stopOrder") == "true" {
				return 200, `{"retCode":0,"result":{"list":[]}}`
			}
			return 200, `{"retCode":0,"result":{"list":[{"orderId":"h1","orderLinkId":"ob1","symbol":"BTCUSDT","side":"Buy","orderType":"Limit","qty":"0.01","price":"59000","orderStatus":"Filled","avgPrice":"59500","cumExecQty":"0.01","createTime":"1700000000000"}]}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Bybit, Market: Perpetual, APIKey: "k", Secret: "s"}, routes)
	os, e := c.Orders(context.Background(), "BTCUSDT", true)
	if e != nil || len(os) != 1 || os[0].ID != "h1" || os[0].AvgPrice != "59500" || os[0].Filled != "0.01" {
		t.Fatalf("bybit history: %v %+v", e, os)
	}
	if calls < 2 {
		t.Fatalf("expected real + conditional order streams, calls=%d", calls)
	}
}

func TestGateHistoryOrders(t *testing.T) {
	routes := map[string]func(*http.Request) (int, string){
		"GET /api/v4/futures/usdt/orders": func(r *http.Request) (int, string) {
			if got := r.URL.Query().Get("status"); got != "finished" {
				t.Errorf("status = %q, want finished", got)
			}
			return 200, `[{"id":"h1","text":"t-ob1","contract":"BTC_USDT","size":"1","price":"59000","fill_price":"59500","status":"finished","create_time":"1700000000000"}]`
		},
		"GET /api/v4/futures/usdt/price_orders": func(r *http.Request) (int, string) {
			return 200, `[{"id":"h2","text":"t-ob2","contract":"BTC_USDT","size":"-1","trigger_price":"55000","status":"finished"}]`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Gate, Market: Perpetual, APIKey: "k", Secret: "s"}, routes)
	os, e := c.Orders(context.Background(), "BTC_USDT", true)
	if e != nil || len(os) != 2 {
		t.Fatalf("gate history: %v %+v", e, os)
	}
	found := false
	for _, o := range os {
		if o.ID == "h2" && o.Algo && o.TriggerPrice == "55000" {
			found = true
		}
	}
	if !found {
		t.Fatalf("gate price-order history missing: %+v", os)
	}
}

func TestCoinbaseHistoryOrders(t *testing.T) {
	routes := map[string]func(*http.Request) (int, string){
		"GET /api/v3/brokerage/orders/historical/batch": func(r *http.Request) (int, string) {
			if got := r.URL.Query().Get("product_ids"); got != "BTC-USDC" {
				t.Errorf("product_ids = %q, want BTC-USDC", got)
			}
			if got := r.URL.Query().Get("order_status"); got != "" {
				t.Errorf("order_status = %q, want empty for history", got)
			}
			return 200, `{"orders":[{"order_id":"h1","client_order_id":"ob1","product_id":"BTC-USDC","side":"BUY","order_type":"LIMIT","status":"FILLED","created_time":"2023-11-14T22:13:20Z","filled_size":"0.01","filled_value":"600","average_filled_price":"60000","order_configuration":{"limit_limit_gtc":{"base_size":"0.01","limit_price":"59000"}}}]}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Coinbase, Market: Spot, APIKey: "key", Secret: testPEMKey}, routes)
	os, e := c.Orders(context.Background(), "BTC-USDC", true)
	if e != nil || len(os) != 1 || os[0].ID != "h1" || os[0].Amount != "0.01" || os[0].Price != "59000" || os[0].Filled != "0.01" || os[0].AvgPrice != "60000" || os[0].Time == "" {
		t.Fatalf("coinbase history: %v %+v", e, os)
	}
}

func TestKrakenHistoryOrders(t *testing.T) {
	routes := map[string]func(*http.Request) (int, string){
		"POST /0/private/ClosedOrders": func(r *http.Request) (int, string) {
			return 200, `{"error":[],"result":{"closed":{"OIDH":{"id":"OIDH","pair":"XBTUSD","side":"sell","ordertype":"limit","vol":"0.01","price":"61000","status":"closed","cl_ord_id":"ob1"}}}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Kraken, Market: Spot, APIKey: "key", Secret: testBase64Secret("secret")}, routes)
	os, e := c.Orders(context.Background(), "XBTUSD", true)
	if e != nil || len(os) != 1 || os[0].ID != "OIDH" || os[0].Status != "closed" {
		t.Fatalf("kraken history: %v %+v", e, os)
	}
}

// Kraken's real ClosedOrders puts the pair, side and type inside "descr".
// The earlier flat fixture let the symbol filter silently drop every row.
func TestKrakenHistoryOrdersNestedDescr(t *testing.T) {
	routes := map[string]func(*http.Request) (int, string){
		"POST /0/private/ClosedOrders": func(r *http.Request) (int, string) {
			return 200, `{"error":[],"result":{"closed":{"OIDX":{"cl_ord_id":"ob2","status":"closed","opentm":1796974552.405653,"descr":{"pair":"XBTUSD","type":"buy","ordertype":"market","price":"0"},"vol":"0.0002","vol_exec":"0.0002","price":"46602.7","cost":"9.32"}},"count":1}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Kraken, Market: Spot, APIKey: "key", Secret: testBase64Secret("secret")}, routes)
	os, e := c.Orders(context.Background(), "XBTUSD", true)
	if e != nil || len(os) != 1 {
		t.Fatalf("kraken nested history: %v %+v", e, os)
	}
	o := os[0]
	if o.ID != "OIDX" || o.Symbol != "XBTUSD" || o.Side != "buy" || o.Type != "market" || o.Filled != "0.0002" || o.AvgPrice != "46602.7" {
		t.Fatalf("kraken nested order: %+v", o)
	}
	if o.Time != "1796974552405" {
		t.Fatalf("kraken time = %q, want epoch milliseconds", o.Time)
	}
	if got := OrderTimeCompact(o.Time); got == o.Time {
		t.Fatalf("kraken time still renders as a raw number: %q", got)
	}
	// Kraken's trade history calls the same market XXBTZUSD; it must still
	// match the adapter's XBTUSD symbol.
	if !krakenSamePair("XXBTZUSD", "XBTUSD") {
		t.Error("XXBTZUSD and XBTUSD not matched")
	}
}

// /v5/account/info has no position mode; position/list does. Asked by symbol
// it returns the idx 1 and 2 rows even when flat, asked by settleCoin only
// the positions that are open.
func TestBybitPositionModeAndLeverage(t *testing.T) {
	var placeIdx string
	routes := map[string]func(*http.Request) (int, string){
		"GET /v5/position/list": func(r *http.Request) (int, string) {
			if r.URL.Query().Get("symbol") == "BTCUSDT" {
				return 200, `{"retCode":0,"result":{"list":[{"symbol":"BTCUSDT","side":"","size":"0","positionIdx":1},{"symbol":"BTCUSDT","side":"","size":"0","positionIdx":2}]}}`
			}
			return 200, `{"retCode":0,"result":{"list":[{"symbol":"ETHUSDT","side":"Buy","size":"1","positionIdx":1}]}}`
		},
		"GET /v5/market/instruments-info": func(r *http.Request) (int, string) {
			if r.URL.Query().Get("symbol") != "BTCUSDT" {
				t.Errorf("leverage symbol = %q", r.URL.Query().Get("symbol"))
			}
			return 200, `{"retCode":0,"result":{"list":[{"symbol":"BTCUSDT","leverageFilter":{"minLeverage":"1","maxLeverage":"100","leverageStep":"0.01"}}]}}`
		},
		"POST /v5/order/create": func(r *http.Request) (int, string) {
			placeIdx = bodyField(t, r, "positionIdx")
			return 200, `{"retCode":0,"result":{"orderId":"o1","orderLinkId":"c1"}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Bybit, Market: Perpetual, APIKey: "k", Secret: "s"}, routes)
	mode, e := c.PositionMode(t.Context())
	if e != nil || mode != "hedge" {
		t.Fatalf("position mode = %q, %v", mode, e)
	}
	lv, e := c.AccountLeverages(t.Context(), "BTCUSDT")
	if e != nil || len(lv) != 1 || lv[0].Value != 100 {
		t.Fatalf("leverage = %+v, %v", lv, e)
	}
	if _, e = c.Place(t.Context(), OrderRequest{Symbol: "BTCUSDT", Side: "buy", Type: "limit", Amount: "0.001", Price: "20000", ClientID: "c1"}); e != nil {
		t.Fatalf("place: %v", e)
	}
	if placeIdx != "1" {
		t.Errorf("hedge positionIdx = %q, want 1", placeIdx)
	}
}

func TestMarketSupportMatrix(t *testing.T) {
	cases := []struct {
		name    string
		cfg     Config
		wantErr bool
	}{
		{"bybit spot", Config{Exchange: Bybit, Market: Spot, APIKey: "k", Secret: "s"}, false},
		{"bybit perpetual", Config{Exchange: Bybit, Market: Perpetual, APIKey: "k", Secret: "s"}, false},
		{"gate spot", Config{Exchange: Gate, Market: Spot, APIKey: "k", Secret: "s"}, false},
		{"gate perpetual", Config{Exchange: Gate, Market: Perpetual, APIKey: "k", Secret: "s"}, false},
		{"hyperliquid perpetual", Config{Exchange: Hyperliquid, Market: Perpetual, APIKey: "0x0000000000000000000000000000000000000001", Secret: strings.Repeat("a", 64)}, false},
		{"hyperliquid spot", Config{Exchange: Hyperliquid, Market: Spot, APIKey: "0x0000000000000000000000000000000000000001", Secret: strings.Repeat("a", 64)}, false},
		{"coinbase spot", Config{Exchange: Coinbase, Market: Spot, APIKey: "key", Secret: testPEMKey}, false},
		{"coinbase perpetual", Config{Exchange: Coinbase, Market: Perpetual, APIKey: "key", Secret: testPEMKey}, true},
		{"kraken spot", Config{Exchange: Kraken, Market: Spot, APIKey: "key", Secret: testBase64Secret("secret")}, false},
		{"kraken perpetual", Config{Exchange: Kraken, Market: Perpetual, APIKey: "key", Secret: testBase64Secret("secret")}, true},
	}
	for _, tc := range cases {
		err := tc.cfg.Validate()
		if (err != nil) != tc.wantErr {
			t.Errorf("%s: err=%v, wantErr=%v", tc.name, err, tc.wantErr)
		}
	}
}

func TestSupportedMarketsAndDefaults(t *testing.T) {
	if got := DefaultMarket(Hyperliquid, Spot); got != Spot {
		t.Fatalf("Hyperliquid default market = %q, want spot", got)
	}
	if got := DefaultMarket(Hyperliquid, Perpetual); got != Perpetual {
		t.Fatalf("Hyperliquid default market = %q, want perpetual", got)
	}
	if got := DefaultMarket(Coinbase, Perpetual); got != Spot {
		t.Fatalf("Coinbase default market = %q, want spot", got)
	}
	if got := DefaultMarket(Kraken, Perpetual); got != Spot {
		t.Fatalf("Kraken default market = %q, want spot", got)
	}
	if got := DefaultMarket(Bybit, Spot); got != Spot {
		t.Fatalf("Bybit default market = %q, want spot", got)
	}
}

func TestCoinbaseUSDCSpotSymbol(t *testing.T) {
	c, _ := NewClient(Config{Exchange: Coinbase, Market: Spot, APIKey: "k", Secret: testPEMKey}, nil)
	for _, symbol := range []string{"BTC-USDC", "BTC-USD", "BTC-USDT"} {
		if e := c.validateSymbol(symbol); e != nil {
			t.Errorf("Coinbase spot symbol %q: %v", symbol, e)
		}
	}
	if e := c.validateSymbol("BTCUSDC"); e == nil {
		t.Error("Coinbase should reject a symbol without a quote separator")
	}
	if b := BaseSymbol("BTC-USDC"); b != "BTC" {
		t.Errorf("BaseSymbol BTC-USDC = %q", b)
	}
}
