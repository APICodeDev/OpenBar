package trading

import (
	"context"
	"encoding/base64"
	"net/http"
	"testing"
)

func TestKrakenSpotBuyAndExitRejections(t *testing.T) {
	routes := map[string]func(*http.Request) (int, string){
		"POST /0/private/AddOrder": func(r *http.Request) (int, string) {
			return 200, `{"error":["EOrder:Insufficient funds"],"result":{}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Kraken, Market: Spot, APIKey: "key", Secret: base64.StdEncoding.EncodeToString([]byte("test-secret"))}, routes)
	ctx := context.Background()
	for _, side := range []string{"buy", "sell"} {
		_, e := c.Place(ctx, OrderRequest{Symbol: "XBTUSD", Side: side, Type: "limit", Amount: "0.0001", Price: "20000", ClientID: "rejkr" + side})
		requireVenueRejection(t, e, "Insufficient funds")
	}
}
