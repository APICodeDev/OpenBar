package trading

import (
	"context"
	"net/http"
	"testing"
)

// Perpetual positions show a liquidation price in the exchange API panel.
// Each venue names the field differently; these regressions pin the wire
// field we read so the column does not silently go blank after an API change.

func TestPositionLiquidationPrice(t *testing.T) {
	cases := []struct {
		name  string
		cfg   Config
		route string
		body  string
		want  string
	}{
		{
			name:  "binance",
			cfg:   Config{Exchange: Binance, Market: Perpetual, APIKey: "k", Secret: "s"},
			route: "GET /fapi/v2/positionRisk",
			body:  `[{"symbol":"BTCUSDT","positionAmt":"0.01","positionSide":"LONG","entryPrice":"80000","markPrice":"80100","unRealizedProfit":"1","marginType":"cross","liquidationPrice":"61234.5"}]`,
			want:  "61234.5",
		},
		{
			name:  "bybit",
			cfg:   Config{Exchange: Bybit, Market: Perpetual, APIKey: "k", Secret: "s"},
			route: "GET /v5/position/list",
			body:  `{"retCode":0,"result":{"list":[{"symbol":"BTCUSDT","side":"Buy","size":"0.01","avgPrice":"80000","markPrice":"80100","unrealisedPnl":"1","liqPrice":"61100.5","positionIdx":0}]}}`,
			want:  "61100.5",
		},
		{
			name:  "okx",
			cfg:   Config{Exchange: OKX, Market: Perpetual, APIKey: "k", Secret: "s", Passphrase: "p"},
			route: "GET /api/v5/account/positions",
			body:  `{"code":"0","data":[{"instId":"BTC-USDT-SWAP","pos":"0.01","posSide":"net","avgPx":"80000","markPx":"80100","upl":"1","mgnMode":"cross","liqPx":"61000.25"}]}`,
			want:  "61000.25",
		},
		{
			name:  "bitget",
			cfg:   Config{Exchange: Bitget, Market: Perpetual, APIKey: "k", Secret: "s", Passphrase: "p"},
			route: "GET /api/v2/mix/position/all-position",
			body:  `{"code":"00000","data":[{"symbol":"BTCUSDT","total":"0.01","holdSide":"long","posMode":"one_way_mode","openPriceAvg":"80000","markPrice":"80100","unrealizedPL":"1","liquidationPrice":"60900.5"}]}`,
			want:  "60900.5",
		},
		{
			name:  "gate",
			cfg:   Config{Exchange: Gate, Market: Perpetual, APIKey: "k", Secret: "s"},
			route: "GET /api/v4/futures/usdt/positions",
			body:  `[{"contract":"BTC_USDT","size":"0.01","entry_price":"80000","mark_price":"80100","unrealised_pnl":"1","liq_price":"60800.5"}]`,
			want:  "60800.5",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			routes := map[string]func(*http.Request) (int, string){
				tc.route: func(r *http.Request) (int, string) { return 200, tc.body },
			}
			c := newRoutedClient(t, tc.cfg, routes)
			ps, err := c.Positions(context.Background(), "")
			if err != nil {
				t.Fatalf("%s positions: %v", tc.name, err)
			}
			if len(ps) != 1 {
				t.Fatalf("%s: got %d positions, want 1: %+v", tc.name, len(ps), ps)
			}
			if ps[0].LiquidationPrice != tc.want {
				t.Fatalf("%s liquidation price: got %q, want %q", tc.name, ps[0].LiquidationPrice, tc.want)
			}
		})
	}
}
