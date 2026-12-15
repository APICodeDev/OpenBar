package trading

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"
)

// A hedge-mode account with no open position must still open: Bybit rejects
// positionIdx=0 for hedge accounts. The fake follows the docs: asked by
// symbol, position/list returns the idx 1 and 2 rows even when flat; asked
// by settleCoin alone, it lists only positions larger than zero.
func TestBybitHedgeNoPositionStillUsesIdx(t *testing.T) {
	var posIdx string
	routes := map[string]func(*http.Request) (int, string){
		"GET /v5/account/info": func(*http.Request) (int, string) {
			return 200, `{"retCode":0,"result":{"accountType":"UNIFIED"}}` // no positionMode
		},
		"GET /v5/position/list": func(r *http.Request) (int, string) {
			if r.URL.Query().Get("symbol") != "BTCUSDT" {
				return 200, `{"retCode":0,"result":{"list":[]}}`
			}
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
	// Protect places both exits as Stop orders; triggerDirection (1 rise,
	// 2 fall) and the close side tell a take-profit from a stop-loss.
	cases := []struct{ wire, side, direction, wantType string }{
		{"StopLoss", "Sell", "2", "stop_loss"},
		{"TakeProfit", "Sell", "1", "take_profit"},
		{"Stop", "Sell", "2", "stop_loss"},
		{"Stop", "Sell", "1", "take_profit"},
		{"Stop", "Buy", "1", "stop_loss"},
		{"Stop", "Buy", "2", "take_profit"},
	}
	for _, c := range cases {
		o := bybitOrder(map[string]any{
			"orderId": "o1", "symbol": "BTCUSDT", "side": c.side, "reduceOnly": true,
			"qty": "0.01", "stopOrderType": c.wire, "triggerPrice": "55000", "triggerDirection": json.Number(c.direction),
		})
		if !o.Algo || o.Type != c.wantType {
			t.Errorf("%s %s direction %s: Algo=%v Type=%q, want Algo=true Type=%q", c.side, c.wire, c.direction, o.Algo, o.Type, c.wantType)
		}
		if !isProtectionType(o.Type) {
			t.Errorf("type %q not recognised as protective", o.Type)
		}
	}
}
