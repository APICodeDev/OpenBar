package trading

import (
	"strconv"
	"testing"
	"time"
)

func TestOrderTimeText(t *testing.T) {
	if got := OrderTimeText(""); got != "—" {
		t.Fatalf("empty: %q", got)
	}
	ms := time.Date(2026, 12, 6, 13, 4, 5, 0, time.Local).UnixMilli()
	got := OrderTimeText(strconv.FormatInt(ms, 10))
	want := time.UnixMilli(ms).Local().Format("2006-01-02 15:04:05")
	if got != want {
		t.Fatalf("ms: got %q want %q", got, want)
	}
	got = OrderTimeText("2026-12-06T05:04:05Z")
	if got == "" || got == "2026-12-06T05:04:05Z" {
		t.Fatalf("rfc3339: %q", got)
	}
}

func TestOrderTimeParsesSecondsAndFractionalSeconds(t *testing.T) {
	sec := time.Date(2026, 12, 12, 6, 26, 10, 0, time.Local).Unix()
	if got, want := OrderTimeText(strconv.FormatInt(sec, 10)), time.Unix(sec, 0).Local().Format("2006-01-02 15:04:05"); got != want {
		t.Fatalf("epoch seconds: got %q want %q", got, want)
	}
	frac := strconv.FormatFloat(float64(sec)+0.068, 'f', 3, 64)
	when := time.Unix(sec, 68*1e6)
	if got, want := OrderTimeText(frac), when.Local().Format("2006-01-02 15:04:05"); got != want {
		t.Fatalf("fractional seconds: got %q want %q", got, want)
	}
	if got, want := OrderTimeCompact(frac), when.Local().Format("01-02 15:04:05"); got != want {
		t.Fatalf("compact fractional seconds: got %q want %q", got, want)
	}
	if got, want := OrderTimeValue(frac), when.UnixMilli(); got != want {
		t.Fatalf("fractional seconds value: got %d want %d", got, want)
	}
}

func TestExchangeOrderParsesTime(t *testing.T) {
	cases := []struct {
		name  string
		fn    func(map[string]any, bool) Order
		row   map[string]any
		field string
	}{
		{"binance", binanceOrder, map[string]any{"orderId": "1", "symbol": "BTCUSDT", "time": "1733475845000"}, "1733475845000"},
		{"okx", okxOrder, map[string]any{"ordId": "1", "instId": "BTC-USDT-SWAP", "cTime": "1733475845000"}, "1733475845000"},
		{"bitget", bitgetOrder, map[string]any{"orderId": "1", "symbol": "BTCUSDT", "createTime": "1733475845000"}, "1733475845000"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			o := tc.fn(tc.row, false)
			if o.Time != tc.field {
				t.Fatalf("%s: time = %q want %q", tc.name, o.Time, tc.field)
			}
			if OrderTimeText(o.Time) == "—" {
				t.Fatalf("%s: rendered time is empty", tc.name)
			}
		})
	}
}

func TestPositionParsesLeverage(t *testing.T) {
	cases := []struct {
		name string
		fn   func(map[string]any, bool) Position
		row  map[string]any
		want string
	}{
		{"binance", func(r map[string]any, _ bool) Position { return Position{Leverage: firstText(r, "leverage")} }, map[string]any{"leverage": "10"}, "10"},
		{"okx", func(r map[string]any, _ bool) Position { return Position{Leverage: firstText(r, "lever")} }, map[string]any{"lever": "5"}, "5"},
		{"bitget", func(r map[string]any, _ bool) Position { return Position{Leverage: firstText(r, "leverage")} }, map[string]any{"leverage": "20"}, "20"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.fn(tc.row, false).Leverage; got != tc.want {
				t.Fatalf("%s: leverage = %q want %q", tc.name, got, tc.want)
			}
		})
	}
}

// Market orders have no limit price. Filled rows carry the real price only in
// AvgPrice, so the order table must fall back to it instead of showing a dash.
func TestDisplayPriceUsesFillForMarketOrders(t *testing.T) {
	cases := []struct {
		name string
		o    Order
		want string
	}{
		{"okx filled market", Order{Price: "", AvgPrice: "50205.3"}, "50205.3"},
		{"coinbase filled market", Order{Price: "0", AvgPrice: "46285.16"}, "46285.16"},
		{"limit keeps its price", Order{Price: "46067", AvgPrice: ""}, "46067"},
		{"partially filled limit", Order{Price: "46067", AvgPrice: "46067.5"}, "46067"},
		{"canceled market", Order{Price: "", AvgPrice: "0"}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := DisplayPrice(tc.o); got != tc.want {
				t.Fatalf("DisplayPrice = %q want %q", got, tc.want)
			}
		})
	}
}
