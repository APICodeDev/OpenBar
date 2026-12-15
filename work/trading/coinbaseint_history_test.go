package trading

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestCoinbaseIntHistoryFallbackSources(t *testing.T) {
	var gotInclude string
	routes := map[string]func(*http.Request) (int, string){
		"POST /api/v2/public/auth": func(*http.Request) (int, string) {
			return 200, `{"jsonrpc":"2.0","result":{"access_token":"gateway-token","expires_in":900}}`
		},
		"GET /api/v2/private/get_order_history_by_currency": func(r *http.Request) (int, string) {
			gotInclude = r.URL.Query().Get("include_unfilled")
			return 200, `{"jsonrpc":"2.0","result":[]}`
		},
		"GET /api/v2/private/get_order_history_by_instrument": func(r *http.Request) (int, string) {
			gotInclude = r.URL.Query().Get("include_unfilled")
			return 200, `{"jsonrpc":"2.0","result":[]}`
		},
		"GET /api/v2/private/get_open_orders": func(*http.Request) (int, string) {
			return 200, `{"jsonrpc":"2.0","result":[{"order_id":"o-open","label":"ob1","instrument_name":"BTC_USDC-PERPETUAL","direction":"buy","order_type":"limit","amount":"0.0001","filled_amount":"0","price":"30000","order_state":"open","creation_timestamp":1700000000000}]}`
		},
		"GET /api/v2/private/get_open_orders_by_instrument": func(*http.Request) (int, string) {
			return 200, `{"jsonrpc":"2.0","result":[{"order_id":"o-open","label":"ob1","instrument_name":"BTC_USDC-PERPETUAL","direction":"buy","order_type":"limit","amount":"0.0001","filled_amount":"0","price":"30000","order_state":"open","creation_timestamp":1700000000000}]}`
		},
		"GET /api/v2/private/get_trigger_order_history": func(*http.Request) (int, string) {
			return 200, `{"jsonrpc":"2.0","result":{"entries":[
				{"trigger_order_id":"USDC-TPTS-1","instrument_name":"BTC_USDC-PERPETUAL","direction":"sell","order_type":"market","amount":"0.0012","order_state":"cancelled","trigger_price":"93164.4","timestamp":1700000001000},
				{"trigger_order_id":"USDC-SLTS-2","instrument_name":"BTC_USDC-PERPETUAL","direction":"sell","order_type":"market","amount":"0.0012","order_state":"cancelled","trigger_price":"23292","timestamp":1700000002000},
				{"trigger_order_id":"USDC-TPTS-3","instrument_name":"ETH_USDC-PERPETUAL","direction":"sell","order_type":"market","amount":"0.5","order_state":"cancelled","trigger_price":"3000","timestamp":1700000003000}
			]}}`
		},
		"GET /api/v2/private/get_user_trades_by_currency": func(*http.Request) (int, string) {
			return 200, `{"jsonrpc":"2.0","result":{"trades":[{"order_id":"o-fill","label":"ob3","instrument_name":"BTC_USDC-PERPETUAL","direction":"buy","order_type":"market","amount":"0.001","price":"46600","timestamp":1700000004000}]}}`
		},
		"GET /api/v2/private/get_user_trades_by_instrument": func(*http.Request) (int, string) {
			return 200, `{"jsonrpc":"2.0","result":{"trades":[{"order_id":"o-fill","label":"ob3","instrument_name":"BTC_USDC-PERPETUAL","direction":"buy","order_type":"market","amount":"0.001","price":"46600","timestamp":1700000004000}]}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: CoinbaseInt, Market: Perpetual, APIKey: "k", Secret: testPEMKey}, routes)

	history, e := c.Orders(context.Background(), "", true)
	if e != nil {
		t.Fatalf("history: %v", e)
	}
	if len(history) != 5 {
		t.Fatalf("history rows = %d, want open + 3 triggers + 1 fill: %+v", len(history), history)
	}
	if gotInclude != "true" {
		t.Fatalf("history must still ask for unfilled orders, got %q", gotInclude)
	}
	byID := map[string]Order{}
	for _, o := range history {
		byID[o.ID] = o
	}
	if o := byID["USDC-TPTS-1"]; o.Type != "take_market" || o.Status != "cancelled" || o.TriggerPrice != "93164.4" || !o.Algo {
		t.Errorf("trigger TP = %+v", o)
	}
	if o := byID["USDC-SLTS-2"]; o.Type != "stop_market" || o.Price != "23292" {
		t.Errorf("trigger SL = %+v", o)
	}
	if o := byID["o-fill"]; o.Status != "filled" || o.Filled != "0.001" || o.Price != "46600" {
		t.Errorf("fill = %+v", o)
	}
	if o := byID["o-open"]; o.Status != "open" {
		t.Errorf("open order = %+v", o)
	}

	scoped, e := c.Orders(context.Background(), "BTC_USDC-PERPETUAL", true)
	if e != nil {
		t.Fatalf("scoped history: %v", e)
	}
	if len(scoped) != 4 {
		t.Fatalf("scoped history rows = %d, want 4 (other instrument filtered): %+v", len(scoped), scoped)
	}
	for _, o := range scoped {
		if !strings.EqualFold(o.Symbol, "BTC_USDC-PERPETUAL") {
			t.Errorf("scoped history leaked %s", o.Symbol)
		}
	}
}

// A Deribit-gateway short reports a negative size_currency. The direction
// field carries the side; the position amount must be its positive magnitude
// or Close/Protect reject it as an invalid decimal and the short stays open.
func TestCoinbaseIntShortPositionAmountIsPositive(t *testing.T) {
	var closeAmount string
	routes := map[string]func(*http.Request) (int, string){
		"POST /api/v2/public/auth": func(*http.Request) (int, string) {
			return 200, `{"jsonrpc":"2.0","result":{"access_token":"gateway-token","expires_in":900}}`
		},
		"GET /api/v2/private/get_positions": func(*http.Request) (int, string) {
			return 200, `{"jsonrpc":"2.0","result":[{"instrument_name":"BTC-USD-PERP","direction":"sell","size_currency":"-0.0015","size":"-0.0015","average_price":"60000","mark_price":"61000","floating_profit_loss":"15","leverage":5}]}`
		},
		"GET /api/v2/private/buy": func(r *http.Request) (int, string) {
			closeAmount = r.URL.Query().Get("amount")
			label := r.URL.Query().Get("label")
			return 200, `{"jsonrpc":"2.0","result":{"order":{"order_id":"c1","label":"` + label + `","instrument_name":"BTC-USD-PERP","direction":"buy","order_type":"market","amount":"0.0015","filled_amount":"0","order_state":"open","creation_timestamp":1700000000000},"trades":[]}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: CoinbaseInt, Market: Perpetual, APIKey: "key-name", Secret: testPEMKey}, routes)
	ps, e := c.Positions(context.Background(), "BTC-USD-PERP")
	if e != nil || len(ps) != 1 {
		t.Fatalf("positions: %v %+v", e, ps)
	}
	if ps[0].Side != "short" || ps[0].Amount != "0.0015" {
		t.Fatalf("short position = %+v; want side=short amount=0.0015", ps[0])
	}
	if _, e := c.Close(context.Background(), ps[0]); e != nil {
		t.Fatalf("close short failed: %v", e)
	}
	if closeAmount != "0.0015" {
		t.Fatalf("close buy amount = %q, want 0.0015", closeAmount)
	}
}
