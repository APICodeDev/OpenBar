package trading

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestGateRejectedOrderAndFailedClose(t *testing.T) {
	var closeWire bool
	routes := map[string]func(*http.Request) (int, string){
		"GET /api/v4/futures/usdt/positions": func(r *http.Request) (int, string) {
			return 200, `[{"contract":"BTC_USDT","size":"1","entry_price":"59000","mark_price":"60000","unrealised_pnl":"1","leverage":"5","margin_mode":"cross"}]`
		},
		"POST /api/v4/futures/usdt/orders": func(r *http.Request) (int, string) {
			b, _ := io.ReadAll(r.Body)
			if strings.Contains(string(b), `"reduce_only":true`) && strings.Contains(string(b), `"size":-1`) {
				closeWire = true
			}
			return 400, `{"label":"INSUFFICIENT_FUNDS","message":"insufficient available margin"}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Gate, Market: Perpetual, APIKey: "k", Secret: "s"}, routes)
	ctx := context.Background()

	_, e := c.Place(ctx, OrderRequest{Symbol: "BTC_USDT", Side: "buy", Type: "limit", Amount: "1", Price: "23000", ClientID: "trejgate1"})
	requireVenueRejection(t, e, "insufficient available margin")

	ps, e := c.Positions(ctx, "BTCUSDT")
	if e != nil || len(ps) != 1 {
		t.Fatalf("positions: %v %+v", e, ps)
	}
	_, e = c.Close(ctx, ps[0])
	requireVenueRejection(t, e, "insufficient available margin")
	if !closeWire {
		t.Fatal("failed close was not sent as a negative reduce-only contract size")
	}
}
