package trading

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"
)

func TestBybitProtectOneWayPositionIdx(t *testing.T) {
	var gotIdx string
	routes := map[string]func(*http.Request) (int, string){
		"GET /v5/account/info": func(r *http.Request) (int, string) {
			return 200, `{"retCode":0,"result":{"positionMode":0}}`
		},
		"GET /v5/position/list": func(r *http.Request) (int, string) {
			return 200, `{"retCode":0,"result":{"list":[{"symbol":"BTCUSDT","side":"Buy","size":"0.01","positionIdx":0,"markPrice":"60000","marginMode":"cross","leverage":"5"}]}}`
		},
		"POST /v5/order/create": func(r *http.Request) (int, string) {
			b, _ := io.ReadAll(r.Body)
			var m map[string]any
			json.Unmarshal(b, &m)
			gotIdx = str(m, "positionIdx")
			return 200, `{"retCode":0,"result":{"orderId":"p1","orderLinkId":"sl1"}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Bybit, Market: Perpetual, APIKey: "k", Secret: "s"}, routes)
	p := Position{Symbol: "BTCUSDT", Side: "long", Amount: "0.01", MarkPrice: "60000", PositionSide: "net", MarginMode: "cross"}
	_, e := c.ProtectWithClientIDs(context.Background(), p, "55000", "", "sl1", "")
	if e != nil {
		t.Fatalf("protect: %v", e)
	}
	if gotIdx != "0" {
		t.Fatalf("positionIdx = %q, want 0 for one-way account", gotIdx)
	}
}
