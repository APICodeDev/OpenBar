package trading

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestKrakenFuturesRejectedOrderAndFailedClose(t *testing.T) {
	var closeWire bool
	routes := map[string]func(*http.Request) (int, string){
		"GET /derivatives/api/v3/openpositions": func(r *http.Request) (int, string) {
			return 200, `{"result":"success","openPositions":[{"symbol":"PF_XBTUSD","side":"long","size":"1","price":"60000","markPrice":"61000","unrealizedPnl":"1000","leverage":"5"}]}`
		},
		"POST /derivatives/api/v3/sendorder": func(r *http.Request) (int, string) {
			b, _ := io.ReadAll(r.Body)
			if strings.Contains(string(b), "reduceOnly=true") && strings.Contains(string(b), "side=sell") {
				closeWire = true
			}
			return 200, `{"result":"success","sendStatus":{"order_id":"","status":"insufficientAvailableFunds","reason":"Insufficient available funds"}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: KrakenFutures, Market: Perpetual, APIKey: "api-key", Secret: base64.StdEncoding.EncodeToString([]byte("test-secret"))}, routes)
	ctx := context.Background()

	_, e := c.Place(ctx, OrderRequest{Symbol: "PF_XBTUSD", Side: "buy", Type: "limit", Amount: "1", Price: "23000", ClientID: "rejkf1"})
	requireVenueRejection(t, e, "Insufficient available funds")

	ps, e := c.Positions(ctx, "PF_XBTUSD")
	if e != nil || len(ps) != 1 {
		t.Fatalf("positions: %v %+v", e, ps)
	}
	_, e = c.Close(ctx, ps[0])
	requireVenueRejection(t, e, "Insufficient available funds")
	if !closeWire {
		t.Fatal("failed close was not sent as a reduce-only sell")
	}
}
