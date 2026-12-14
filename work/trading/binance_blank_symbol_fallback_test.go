package trading

import (
	"context"
	"net/http"
	"sync"
	"testing"
)

// With a blank symbol filter Binance rejects the account-wide userTrades call
// (-1102) because symbol is mandatory. The adapter must still derive candidate
// markets from open positions so filled/cancelled orders show up.
func TestBinanceBlankSymbolHistoryFromPositions(t *testing.T) {
	queried := map[string]bool{}
	var mu sync.Mutex
	routes := map[string]func(*http.Request) (int, string){
		"GET /fapi/v1/openOrders":     func(*http.Request) (int, string) { return 200, `[]` },
		"GET /fapi/v1/openAlgoOrders": func(*http.Request) (int, string) { return 200, `[]` },
		// Real gateway behaviour: no symbol => -1102 rejection.
		"GET /fapi/v1/userTrades": func(*http.Request) (int, string) {
			return 400, `{"code":-1102,"msg":"Mandatory parameter 'symbol' was not sent"}`
		},
		"GET /fapi/v2/positionRisk": func(*http.Request) (int, string) {
			return 200, `[{"symbol":"BTCUSDT","positionAmt":"0.01","entryPrice":"30000","markPrice":"31000","unRealizedProfit":"100","marginType":"cross","positionSide":"BOTH","leverage":"5"}]`
		},
		"GET /fapi/v1/allOrders": func(r *http.Request) (int, string) {
			sym := r.URL.Query().Get("symbol")
			mu.Lock()
			queried[sym] = true
			mu.Unlock()
			if sym == "BTCUSDT" {
				return 200, `[{"orderId":"2","clientOrderId":"ob-old","symbol":"BTCUSDT","side":"BUY","type":"LIMIT","origQty":"0.003","price":"23205","executedQty":"0","status":"CANCELED","time":1796979926000}]`
			}
			return 200, `[]`
		},
		"GET /fapi/v1/allAlgoOrders": func(*http.Request) (int, string) { return 200, `[]` },
	}
	c := newRoutedClient(t, Config{Exchange: Binance, Market: Perpetual, APIKey: "k", Secret: "s"}, routes)
	os, e := c.Orders(context.Background(), "", true)
	if e != nil {
		t.Fatalf("orders: %v", e)
	}
	mu.Lock()
	defer mu.Unlock()
	if !queried["BTCUSDT"] {
		t.Fatalf("allOrders not fetched for position-derived symbol: %v", queried)
	}
	if len(os) != 1 || os[0].Status != "canceled" {
		t.Fatalf("history from position-derived symbol = %+v, want the cancelled BTC order", os)
	}
}
