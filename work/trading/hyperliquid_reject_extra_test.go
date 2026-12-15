package trading

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestHyperliquidRejectedOrderAndFailedClose(t *testing.T) {
	const secret = "012345678901234567890123456789012345678901234567890123456789abcd"
	const addr = "0x0000000000000000000000000000000000000001"
	var closeWire bool
	routes := map[string]func(*http.Request) (int, string){
		"POST /info type=meta": func(r *http.Request) (int, string) {
			return 200, `{"universe":[{"name":"BTC","szDecimals":5,"maxLeverage":50}]}`
		},
		"POST /info type=clearinghouseState": func(r *http.Request) (int, string) {
			return 200, `{"marginSummary":{"accountValue":"120"},"withdrawable":"100","assetPositions":[{"position":{"coin":"BTC","szi":"0.01","entryPx":"59000","markPx":"60000","unrealizedPnl":"10","leverage":{"value":"5","type":"cross"}}}]}`
		},
		"POST /info type=l2Book": func(r *http.Request) (int, string) {
			return 200, `{"coin":"BTC","levels":[[{"px":"59900","sz":"2"}],[{"px":"60100","sz":"2"}]],"time":"1700000000000"}`
		},
		"POST /exchange": func(r *http.Request) (int, string) {
			b, _ := io.ReadAll(r.Body)
			if strings.Contains(string(b), `"r":true`) && strings.Contains(string(b), `"b":false`) {
				closeWire = true
			}
			return 200, `{"status":"ok","response":{"type":"order","data":{"statuses":[{"error":"Insufficient margin"}]}}}`
		},
	}
	c, e := NewClient(Config{Exchange: Hyperliquid, Market: Perpetual, APIKey: addr, Secret: secret}, &http.Client{Transport: bodyAwareRoundTripper{routes: routes}})
	if e != nil {
		t.Fatal(e)
	}
	ctx := context.Background()

	_, e = c.Place(ctx, OrderRequest{Symbol: "BTCUSDT", Side: "buy", Type: "limit", Amount: "0.001", Price: "23000", ClientID: "rejhl1"})
	requireVenueRejection(t, e, "Insufficient margin")

	ps, e := c.Positions(ctx, "BTCUSDT")
	if e != nil || len(ps) != 1 {
		t.Fatalf("positions: %v %+v", e, ps)
	}
	_, e = c.Close(ctx, ps[0])
	requireVenueRejection(t, e, "Insufficient margin")
	if !closeWire {
		t.Fatal("failed close was not sent as a reduce-only sell")
	}
}
