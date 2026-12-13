package trading

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestBybitRejectedOrderAndFailedClose(t *testing.T) {
	var closeWire bool
	routes := map[string]func(*http.Request) (int, string){
		"GET /v5/account/info": func(r *http.Request) (int, string) {
			return 200, `{"retCode":0,"result":{"positionMode":0}}`
		},
		"GET /v5/position/list": func(r *http.Request) (int, string) {
			return 200, `{"retCode":0,"result":{"list":[{"symbol":"BTCUSDT","side":"Buy","size":"0.01","avgPrice":"59000","markPrice":"60000","unrealisedPnl":"10","leverage":"5","marginMode":"cross","positionIdx":0}]}}`
		},
		"POST /v5/order/create": func(r *http.Request) (int, string) {
			b, _ := io.ReadAll(r.Body)
			if strings.Contains(string(b), `"reduceOnly":true`) && strings.Contains(string(b), `"side":"Sell"`) {
				closeWire = true
			}
			return 200, `{"retCode":170123,"retMsg":"insufficient balance","result":{}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Bybit, Market: Perpetual, APIKey: "k", Secret: "s"}, routes)
	ctx := context.Background()

	_, e := c.Place(ctx, OrderRequest{Symbol: "BTCUSDT", Side: "buy", Type: "limit", Amount: "0.01", Price: "23000", ClientID: "rejbybit1"})
	requireVenueRejection(t, e, "insufficient balance")

	ps, e := c.Positions(ctx, "BTCUSDT")
	if e != nil || len(ps) != 1 {
		t.Fatalf("positions: %v %+v", e, ps)
	}
	_, e = c.Close(ctx, ps[0])
	requireVenueRejection(t, e, "insufficient balance")
	if !closeWire {
		t.Fatal("failed close was not sent as a reduce-only sell")
	}
}
