package trading

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"
)

// OKX hedge accounts reject posSide=net. When the caller does not specify a
// position side, the adapter must query the account mode and derive long/short
// from the order side, matching live OKX 51000 "Parameter posSide error".
func TestOKXPlaceHedgeDerivesPosSide(t *testing.T) {
	cases := []struct {
		side string
		want string
	}{
		{"buy", "long"},
		{"sell", "short"},
	}
	for _, tc := range cases {
		t.Run(tc.side, func(t *testing.T) {
			var gotPosSide string
			routes := map[string]func(*http.Request) (int, string){
				"GET /api/v5/account/config": func(r *http.Request) (int, string) {
					return 200, `{"code":"0","data":[{"posMode":"long_short_mode"}]}`
				},
				"POST /api/v5/trade/order": func(r *http.Request) (int, string) {
					b, _ := io.ReadAll(r.Body)
					var m map[string]any
					json.Unmarshal(b, &m)
					gotPosSide = str(m, "posSide")
					return 200, `{"code":"0","data":[{"ordId":"o1","clOrdId":"c1","sCode":"0"}]}`
				},
			}
			c := newRoutedClient(t, Config{Exchange: OKX, Market: Perpetual, APIKey: "k", Secret: "s", Passphrase: "p"}, routes)
			_, e := c.Place(context.Background(), OrderRequest{Symbol: "BTC-USDT-SWAP", Side: tc.side, Type: "limit", Amount: "0.02", Price: "46000", ClientID: "c1"})
			if e != nil {
				t.Fatalf("place: %v", e)
			}
			if gotPosSide != tc.want {
				t.Fatalf("posSide = %q, want %q", gotPosSide, tc.want)
			}
		})
	}
}
