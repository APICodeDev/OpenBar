package trading

import (
	"context"
	"net/http"
	"testing"
)

// Coinbase's batch endpoint can return orders for products other than the one
// requested. The adapter must send product_ids (plural) and filter the result
// by product, or an account-wide query leaks unrelated orders into a symbol
// page.
func TestCoinbaseOrdersFilterByProduct(t *testing.T) {
	routes := map[string]func(*http.Request) (int, string){
		"GET /api/v3/brokerage/orders/historical/batch": func(r *http.Request) (int, string) {
			if got := r.URL.Query().Get("product_ids"); got != "BTC-USDC" {
				t.Errorf("product_ids = %q, want BTC-USDC", got)
			}
			if got := r.URL.Query().Get("product_id"); got != "" {
				t.Errorf("unexpected legacy product_id param = %q", got)
			}
			return 200, `{"orders":[
				{"order_id":"b1","client_order_id":"ob1","product_id":"BTC-USDC","side":"BUY","order_type":"LIMIT","status":"OPEN","order_configuration":{"limit_limit_gtc":{"base_size":"0.01","limit_price":"60000"}}},
				{"order_id":"e1","client_order_id":"ob2","product_id":"ETH-USDC","side":"BUY","order_type":"LIMIT","status":"OPEN","order_configuration":{"limit_limit_gtc":{"base_size":"0.5","limit_price":"3000"}}}
			]}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Coinbase, Market: Spot, APIKey: "key", Secret: testPEMKey}, routes)
	orders, e := c.Orders(context.Background(), "BTC-USDC", false)
	if e != nil {
		t.Fatalf("orders: %v", e)
	}
	if len(orders) != 1 || orders[0].Symbol != "BTC-USDC" {
		t.Fatalf("orders leaked other products: %+v", orders)
	}
}
