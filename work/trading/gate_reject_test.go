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

// Gate answers every order with an id; status and finish_as say whether it
// lived. A resting order and an IOC that filled part of its size are accepted;
// one cancelled with nothing filled is a rejection.
func TestGatePlaceReadsFinishAs(t *testing.T) {
	for _, tc := range []struct {
		name   string
		market Market
		ack    string
		reject bool
	}{
		{"spot limit resting", Spot, `{"id":"1","text":"t-c1","status":"open","finish_as":"open","amount":"0.01","left":"0.01","filled_amount":"0"}`, false},
		{"spot no depth", Spot, `{"id":"1","text":"t-c1","status":"cancelled","finish_as":"depth_not_enough","amount":"0.01","left":"0.01","filled_amount":"0"}`, true},
		{"spot ioc part filled", Spot, `{"id":"1","text":"t-c1","status":"closed","finish_as":"ioc","amount":"0.01","left":"0.004","filled_amount":"0.006"}`, false},
		{"futures limit resting", Perpetual, `{"id":1,"text":"t-c1","status":"open","finish_as":"_new","size":2,"left":2}`, false},
		{"futures reduce-only cancelled", Perpetual, `{"id":1,"text":"t-c1","status":"finished","finish_as":"reduce_only","size":-1,"left":-1}`, true},
		{"futures ioc part filled", Perpetual, `{"id":1,"text":"t-c1","status":"finished","finish_as":"ioc","size":10,"left":4}`, false},
		{"futures filled", Perpetual, `{"id":1,"text":"t-c1","status":"finished","finish_as":"filled","size":10,"left":0}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ack := func(*http.Request) (int, string) { return 200, tc.ack }
			c := newRoutedClient(t, Config{Exchange: Gate, Market: tc.market, APIKey: "k", Secret: "s"}, map[string]func(*http.Request) (int, string){
				"POST /api/v4/spot/orders":         ack,
				"POST /api/v4/futures/usdt/orders": ack,
			})
			_, e := c.Place(context.Background(), OrderRequest{Symbol: "BTC_USDT", Side: "sell", Type: "limit", Amount: "1", Price: "60000", ClientID: "c1"})
			if tc.reject {
				requireVenueRejection(t, e, "")
			} else if e != nil {
				t.Fatalf("accepted order reported as %v", e)
			}
		})
	}
}

// Gate cannot carry TP/SL on the entry: the entry goes out bare and the
// result is Pending so the guardian places the exits after the fill.
func TestGateEntryTakeProfitIsPending(t *testing.T) {
	var body string
	c := newRoutedClient(t, Config{Exchange: Gate, Market: Perpetual, APIKey: "k", Secret: "s"}, map[string]func(*http.Request) (int, string){
		"GET /api/v4/futures/usdt/positions": func(*http.Request) (int, string) { return 200, `[]` },
		"POST /api/v4/futures/usdt/orders": func(r *http.Request) (int, string) {
			b, _ := io.ReadAll(r.Body)
			body = string(b)
			return 200, `{"id":1,"text":"t-e1","status":"finished","finish_as":"filled","size":1,"left":0}`
		},
	})
	res, e := c.PlaceEntry(context.Background(), OrderRequest{Symbol: "BTC_USDT", Side: "buy", Type: "market", Amount: "1", ClientID: "e1"}, "", "70000")
	if e != nil || !res.Pending {
		t.Fatalf("entry = %+v err=%v, want Pending so the take-profit is placed after the fill", res, e)
	}
	if strings.Contains(body, "stp_act") || strings.Contains(body, "70000") {
		t.Fatalf("entry body carries exits Gate ignores or rejects: %s", body)
	}
}
