package trading

import (
	"context"
	"net/http"
	"testing"
)

func TestCoinbaseSpotBuyAndExitRejections(t *testing.T) {
	routes := map[string]func(*http.Request) (int, string){
		"POST /api/v3/brokerage/orders": func(r *http.Request) (int, string) {
			return 200, `{"success":false,"error_response":{"code":"UNKNOWN","msg":"account is not available"}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Coinbase, Market: Spot, APIKey: "key", Secret: testPEMKey}, routes)
	ctx := context.Background()
	for _, side := range []string{"buy", "sell"} {
		_, e := c.Place(ctx, OrderRequest{Symbol: "BTC-USDC", Side: side, Type: "limit", Amount: "0.0001", Price: "20000", ClientID: "rejcb" + side})
		requireVenueRejection(t, e, "account is not available")
	}
}
