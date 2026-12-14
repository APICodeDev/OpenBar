package trading

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"
)

// A hedge-mode account with no open position must still open: Bybit rejects
// positionIdx=0 for hedge accounts. /v5/account/info omits positionMode on
// standard accounts, so the adapter reads positionIdx from the raw list rows.
func TestBybitHedgeNoPositionStillUsesIdx(t *testing.T) {
	var posIdx string
	routes := map[string]func(*http.Request) (int, string){
		"GET /v5/account/info": func(*http.Request) (int, string) {
			return 200, `{"retCode":0,"result":{"accountType":"UNIFIED"}}` // no positionMode
		},
		"GET /v5/position/list": func(*http.Request) (int, string) {
			// Hedge account: idx 1/2 rows even with zero size.
			return 200, `{"retCode":0,"result":{"list":[{"symbol":"BTCUSDT","side":"Buy","size":"0","positionIdx":1},{"symbol":"BTCUSDT","side":"Sell","size":"0","positionIdx":2}]}}`
		},
		"POST /v5/order/create": func(r *http.Request) (int, string) {
			b, _ := io.ReadAll(r.Body)
			var body map[string]any
			_ = json.Unmarshal(b, &body)
			posIdx, _ = body["positionIdx"].(string)
			return 200, `{"retCode":0,"result":{"orderId":"o1","orderLinkId":"cid"}}`
		},
		"GET /v5/market/time": func(*http.Request) (int, string) {
			return 200, `{"retCode":0,"result":{"time":"1700000008000"}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Bybit, Market: Perpetual, APIKey: "k", Secret: "s"}, routes)
	if _, e := c.Place(context.Background(), OrderRequest{Symbol: "BTCUSDT", Side: "buy", Type: "market", Amount: "0.01", ClientID: "cid"}); e != nil {
		t.Fatalf("place: %v", e)
	}
	if posIdx != "1" {
		t.Fatalf("positionIdx = %q, want 1 for hedge-mode buy", posIdx)
	}
}

// Bybit reads attached stops as stopOrderType StopLoss/TakeProfit and trigger
// conditions as Stop; all must be recognised as protective orders with a
// canonical type so ReplaceProtection can find and replace them.
func TestBybitProtectionTypes(t *testing.T) {
	cases := []struct{ wire, wantType string }{
		{"StopLoss", "stop_loss"},
		{"TakeProfit", "take_profit"},
		{"Stop", "stop_loss"},
	}
	for _, c := range cases {
		o := bybitOrder(map[string]any{
			"orderId": "o1", "symbol": "BTCUSDT", "side": "Sell",
			"qty": "0.01", "stopOrderType": c.wire, "triggerPrice": "55000",
		})
		if !o.Algo || o.Type != c.wantType {
			t.Errorf("stopOrderType %q: Algo=%v Type=%q, want Algo=true Type=%q", c.wire, o.Algo, o.Type, c.wantType)
		}
		if !isProtectionType(o.Type) {
			t.Errorf("type %q not recognised as protective", o.Type)
		}
	}
}
