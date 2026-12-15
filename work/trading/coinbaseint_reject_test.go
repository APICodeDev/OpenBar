package trading

import (
	"context"
	"net/http"
	"net/url"
	"testing"
)

func TestCoinbaseIntRejectedOrderAndFailedClose(t *testing.T) {
	var closeWire bool
	routes := map[string]func(*http.Request) (int, string){
		"POST /api/v2/public/auth": func(r *http.Request) (int, string) {
			return 200, `{"jsonrpc":"2.0","result":{"access_token":"gateway-token","expires_in":900}}`
		},
		"GET /api/v2/private/get_positions": func(r *http.Request) (int, string) {
			return 200, `{"jsonrpc":"2.0","result":[{"instrument_name":"BTC-USD-PERP","direction":"buy","size":"0.5","size_currency":"0.5","average_price":"60000","mark_price":"61000","floating_profit_loss":"500","leverage":5}]}`
		},
		"GET /api/v2/private/buy": func(r *http.Request) (int, string) {
			return 200, `{"jsonrpc":"2.0","error":{"code":10031,"message":"insufficient_funds"}}`
		},
		"GET /api/v2/private/sell": func(r *http.Request) (int, string) {
			if r.URL.Query().Get("reduce_only") == "true" {
				closeWire = true
			}
			return 200, `{"jsonrpc":"2.0","error":{"code":10031,"message":"insufficient_funds"}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: CoinbaseInt, Market: Perpetual, APIKey: "key-name", Secret: testPEMKey}, routes)
	ctx := context.Background()

	_, e := c.Place(ctx, OrderRequest{Symbol: "BTC-USD-PERP", Side: "buy", Type: "limit", Amount: "0.1", Price: "23000", ClientID: "rejci1"})
	requireVenueRejection(t, e, "insufficient_funds")

	ps, e := c.Positions(ctx, "BTC-USD-PERP")
	if e != nil || len(ps) != 1 {
		t.Fatalf("positions: %v %+v", e, ps)
	}
	_, e = c.Close(ctx, ps[0])
	requireVenueRejection(t, e, "insufficient_funds")
	if !closeWire {
		t.Fatal("failed close was not sent as reduce_only")
	}
}

func TestCoinbaseIntProtectedEntryStaysAnEntry(t *testing.T) {
	var buyQuery url.Values
	routes := map[string]func(*http.Request) (int, string){
		"POST /api/v2/public/auth": func(r *http.Request) (int, string) {
			return 200, `{"jsonrpc":"2.0","result":{"access_token":"gateway-token","expires_in":900}}`
		},
		"GET /api/v2/private/get_positions": func(r *http.Request) (int, string) {
			return 200, `{"jsonrpc":"2.0","result":[]}`
		},
		"GET /api/v2/private/buy": func(r *http.Request) (int, string) {
			buyQuery = r.URL.Query()
			return 200, `{"jsonrpc":"2.0","result":{"order":{"order_id":"o2","label":"rejci2","instrument_name":"BTC-USD-PERP","direction":"buy","order_type":"market","amount":"0.1","filled_amount":"0","order_state":"open","creation_timestamp":1700000000000},"trades":[]}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: CoinbaseInt, Market: Perpetual, APIKey: "key-name", Secret: testPEMKey}, routes)
	result, e := c.PlaceEntry(context.Background(),
		OrderRequest{Symbol: "BTC-USD-PERP", Side: "buy", Type: "market", Amount: "0.1", ClientID: "rejci2"}, "50000", "70000")
	if e != nil {
		t.Fatalf("entry: %v", e)
	}
	if !result.Pending {
		t.Fatal("protected CoinbaseInt entry must be Pending so exits are placed after the fill")
	}
	if buyQuery.Get("type") != "market" {
		t.Fatalf("entry type = %q, want market", buyQuery.Get("type"))
	}
	if buyQuery.Has("trigger_price") || buyQuery.Get("type") == "stop_market" || buyQuery.Get("type") == "take_market" {
		t.Fatalf("entry was rewritten into a trigger order: %v", buyQuery)
	}
}
