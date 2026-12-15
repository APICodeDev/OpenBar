package trading

import (
	"context"
	"encoding/base64"
	"net/http"
	"testing"
)

func TestKrakenFullFlow(t *testing.T) {
	routes := map[string]func(*http.Request) (int, string){
		"POST /0/private/Balance": func(r *http.Request) (int, string) {
			if r.Header.Get("API-Sign") == "" {
				t.Error("missing Kraken signature")
			}
			return 200, `{"error":[],"result":{"XXBT":"1.5","ZUSD":"1000.0"}}`
		},
		"POST /0/private/OpenOrders": func(r *http.Request) (int, string) {
			return 200, `{"error":[],"result":{"open":{"OID1":{"id":"OID1","pair":"XBTUSD","side":"buy","ordertype":"limit","vol":"0.01","price":"60000","status":"open","cl_ord_id":"ob1"}}}}`
		},
		"POST /0/private/AddOrder": func(r *http.Request) (int, string) {
			return 200, `{"error":[],"result":{"txid":["OID2"]}}`
		},
		"POST /0/private/CancelOrder": func(r *http.Request) (int, string) {
			return 200, `{"error":[],"result":{"count":1}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Kraken, Market: Spot, APIKey: "key", Secret: base64.StdEncoding.EncodeToString([]byte("secret"))}, routes)
	bs, e := c.Balances(context.Background())
	if e != nil || len(bs) != 2 {
		t.Fatalf("balances: %v %+v", e, bs)
	}
	os, e := c.Orders(context.Background(), "XBTUSD", false)
	if e != nil || len(os) != 1 || os[0].ID != "OID1" {
		t.Fatalf("orders: %v %+v", e, os)
	}
	o, e := c.Place(context.Background(), OrderRequest{Symbol: "XBTUSD", Side: "buy", Type: "market", Amount: "0.01", ClientID: "ob2"})
	if e != nil || o.ID != "OID2" {
		t.Fatalf("place: %v %+v", e, o)
	}
	if e = c.Cancel(context.Background(), o); e != nil {
		t.Fatalf("cancel: %v", e)
	}
}
