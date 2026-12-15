package trading

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestCoinbaseFullFlow(t *testing.T) {
	routes := map[string]func(*http.Request) (int, string){
		"GET /api/v3/brokerage/accounts": func(r *http.Request) (int, string) {
			if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
				t.Error("missing Coinbase JWT")
			}
			return 200, `{"accounts":[{"uuid":"1","currency":"USDT","available_balance":{"value":"100"},"hold":{"value":"20"}}]}`
		},
		"GET /api/v3/brokerage/orders/historical/batch": func(r *http.Request) (int, string) {
			if got := r.URL.Query().Get("product_ids"); got != "BTC-USDC" {
				t.Errorf("product_ids = %q, want BTC-USDC", got)
			}
			if got := r.URL.Query().Get("order_status"); got != "OPEN" {
				t.Errorf("order_status = %q, want OPEN", got)
			}
			return 200, `{"orders":[{"order_id":"1","client_order_id":"ob1","product_id":"BTC-USDC","side":"BUY","order_type":"LIMIT","status":"OPEN","created_time":"2023-11-14T22:13:20Z","filled_size":"0","filled_value":"0","average_filled_price":"0","order_configuration":{"limit_limit_gtc":{"base_size":"0.01","limit_price":"60000","post_only":false}}}]}`
		},
		"POST /api/v3/brokerage/orders": func(r *http.Request) (int, string) {
			return 200, `{"success":true,"order":{"order_id":"2"}}`
		},
		"POST /api/v3/brokerage/orders/batch_cancel": func(r *http.Request) (int, string) {
			return 200, `{"results":[{"order_id":"2","success":true}]}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Coinbase, Market: Spot, APIKey: "key", Secret: testPEMKey}, routes)
	bs, e := c.Balances(context.Background())
	if e != nil || len(bs) != 1 || bs[0].Free != "100" || bs[0].Total != "120" {
		t.Fatalf("balances: %v %+v", e, bs)
	}
	os, e := c.Orders(context.Background(), "BTC-USDC", false)
	if e != nil || len(os) != 1 || os[0].ID != "1" || os[0].Amount != "0.01" || os[0].Price != "60000" {
		t.Fatalf("orders: %v %+v", e, os)
	}
	o, e := c.Place(context.Background(), OrderRequest{Symbol: "BTC-USDC", Side: "buy", Type: "market", Amount: "0.01", ClientID: "ob2", QuantityUnit: "base"})
	if e != nil || o.ID != "2" {
		t.Fatalf("place: %v %+v", e, o)
	}
	if e = c.Cancel(context.Background(), o); e != nil {
		t.Fatalf("cancel: %v", e)
	}
}

func TestCoinbasePlaceSurfacesRejection(t *testing.T) {
	routes := map[string]func(*http.Request) (int, string){
		"POST /api/v3/brokerage/orders": func(r *http.Request) (int, string) {
			return 200, `{"success":false,"error_response":{"code":"UNKNOWN","msg":"account is not available"}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Coinbase, Market: Spot, APIKey: "key", Secret: testPEMKey}, routes)
	_, e := c.Place(context.Background(), OrderRequest{Symbol: "BTC-USDC", Side: "buy", Type: "limit", Amount: "0.0001", Price: "20000", ClientID: "rej"})
	if e == nil {
		t.Fatal("expected a Coinbase rejection")
	}
	if !strings.Contains(e.Error(), "account is not available") {
		t.Fatalf("rejection detail lost: %v", e)
	}
	if _, ok := e.(*UnknownOutcome); ok {
		t.Error("definitive rejection must not be reported as UnknownOutcome")
	}
}

func TestCoinbasePlaceAcceptsTopLevelOrderID(t *testing.T) {
	routes := map[string]func(*http.Request) (int, string){
		"POST /api/v3/brokerage/orders": func(r *http.Request) (int, string) {
			return 200, `{"success":true,"order_id":"top-1","client_order_id":"cid1"}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Coinbase, Market: Spot, APIKey: "key", Secret: testPEMKey}, routes)
	o, e := c.Place(context.Background(), OrderRequest{Symbol: "BTC-USDC", Side: "buy", Type: "limit", Amount: "0.0001", Price: "20000", ClientID: "cid1"})
	if e != nil {
		t.Fatalf("place: %v", e)
	}
	if o.ID != "top-1" {
		t.Fatalf("order id = %q, want top-1", o.ID)
	}
}

func TestCoinbasePlaceAcceptsSuccessResponseID(t *testing.T) {
	routes := map[string]func(*http.Request) (int, string){
		"POST /api/v3/brokerage/orders": func(r *http.Request) (int, string) {
			return 200, `{"success":true,"success_response":{"order_id":"sr-1","client_order_id":"cid2","product_id":"BTC-USDC","side":"BUY"}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Coinbase, Market: Spot, APIKey: "key", Secret: testPEMKey}, routes)
	o, e := c.Place(context.Background(), OrderRequest{Symbol: "BTC-USDC", Side: "buy", Type: "limit", Amount: "0.0001", Price: "20000", ClientID: "cid2"})
	if e != nil {
		t.Fatalf("place: %v", e)
	}
	if o.ID != "sr-1" {
		t.Fatalf("order id = %q, want sr-1", o.ID)
	}
}
