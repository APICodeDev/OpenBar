package trading

import (
	"context"
	"net/http"
	"testing"
)

func TestBybitFullFlow(t *testing.T) {
	routes := map[string]func(*http.Request) (int, string){
		"GET /v5/account/wallet-balance": func(r *http.Request) (int, string) {
			if r.Header.Get("X-BAPI-SIGN") == "" {
				t.Error("missing Bybit signature")
			}
			return 200, `{"retCode":0,"result":{"list":[{"accountType":"UNIFIED","coin":[{"coin":"USDT","availableToWithdraw":"100","walletBalance":"120","locked":"20"}]}]}}`
		},
		"GET /v5/order/realtime": func(r *http.Request) (int, string) {
			return 200, `{"retCode":0,"result":{"list":[{"orderId":"1","orderLinkId":"ob1","symbol":"BTCUSDT","side":"Buy","orderType":"Limit","qty":"0.01","price":"60000","orderStatus":"New","createTime":"1700000000000"}]}}`
		},
		"GET /v5/position/list": func(r *http.Request) (int, string) {
			return 200, `{"retCode":0,"result":{"list":[{"symbol":"BTCUSDT","side":"Buy","size":"0.01","avgPrice":"59000","markPrice":"60000","unrealisedPnl":"10","leverage":"5","marginMode":"cross","positionIdx":0}]}}`
		},
		"POST /v5/order/create": func(r *http.Request) (int, string) {
			id := bodyField(t, r, "orderLinkId")
			return 200, `{"retCode":0,"result":{"orderId":"2","orderLinkId":"` + id + `"}}`
		},
		"POST /v5/order/cancel": func(r *http.Request) (int, string) {
			id := bodyField(t, r, "orderLinkId")
			if id == "" {
				id = bodyField(t, r, "orderId")
			}
			return 200, `{"retCode":0,"result":{"orderId":"2","orderLinkId":"` + id + `"}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Bybit, Market: Perpetual, APIKey: "k", Secret: "s"}, routes)
	bs, e := c.Balances(context.Background())
	if e != nil || len(bs) != 1 || bs[0].Free != "100" {
		t.Fatalf("balances: %v %+v", e, bs)
	}
	os, e := c.Orders(context.Background(), "BTCUSDT", false)
	if e != nil || len(os) != 1 || os[0].ID != "1" {
		t.Fatalf("orders: %v %+v", e, os)
	}
	ps, e := c.Positions(context.Background(), "BTCUSDT")
	if e != nil || len(ps) != 1 || ps[0].Side != "long" || ps[0].MarkPrice != "60000" {
		t.Fatalf("positions: %v %+v", e, ps)
	}
	o, e := c.Place(context.Background(), OrderRequest{Symbol: "BTCUSDT", Side: "buy", Type: "market", Amount: "0.01", ClientID: "ob2"})
	if e != nil || o.ID != "2" || o.ClientID != "ob2" {
		t.Fatalf("place: %v %+v", e, o)
	}
	if e = c.Cancel(context.Background(), o); e != nil {
		t.Fatalf("cancel: %v", e)
	}
	if _, e = c.Protect(context.Background(), ps[0], "55000", "65000"); e != nil {
		t.Fatalf("protect: %v", e)
	}
}
