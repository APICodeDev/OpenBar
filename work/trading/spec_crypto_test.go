package trading

import "testing"

func TestCryptoOrderSpecs(t *testing.T) {
	cases := []struct {
		ex                           Exchange
		symbol                       string
		step, minQty, notional, face float64
		contracts                    bool
	}{
		// The coins called out in the rule book, verified against each API.
		{Binance, "SOLUSDT", 0.01, 0.01, 5, 1, false},
		{Binance, "BNBUSDT", 0.01, 0.01, 5, 1, false},
		{Bitget, "SOLUSDT", 0.1, 0.1, 5, 1, false},
		{Bitget, "BNBUSDT", 0.01, 0.01, 5, 1, false},
		{OKX, "SOL-USDT-SWAP", 0.01, 0.01, 0, 1, true},
		{OKX, "BNB-USDT-SWAP", 1, 1, 0, 0.01, true},
		// Common coins that were absent from the hand-written book.
		{Binance, "SUIUSDT", 0.1, 0.1, 5, 1, false},
		{Binance, "ATOMUSDT", 0.01, 0.01, 5, 1, false},
		{Binance, "DOTUSDT", 0.1, 0.1, 5, 1, false},
		{Bitget, "SUIUSDT", 0.1, 0.1, 5, 1, false},
		{Bitget, "ATOMUSDT", 1, 1, 5, 1, false},
		{OKX, "SUI-USDT-SWAP", 1, 1, 0, 1, true},
		{OKX, "DOGE-USDT-SWAP", 0.01, 0.01, 0, 1000, true},
	}
	for _, c := range cases {
		sp, ok := OrderSpec(c.ex, c.symbol)
		if !ok {
			t.Errorf("no order spec for %s %s", c.ex, c.symbol)
			continue
		}
		if sp.Step != c.step || sp.MinQty != c.minQty || sp.MinNotional != c.notional ||
			sp.Face != c.face || sp.Contracts != c.contracts {
			t.Errorf("%s %s = %+v, want step=%v min=%v notional=%v face=%v contracts=%v",
				c.ex, c.symbol, sp, c.step, c.minQty, c.notional, c.face, c.contracts)
		}
	}
}

func TestCryptoOrderSpecsCoverCommonCoins(t *testing.T) {
	// Every exchange must size these without falling back to "rules unknown".
	for _, ex := range []Exchange{Binance, Bitget, OKX} {
		for _, symbol := range []string{"BTC", "ETH", "SOL", "BNB", "XRP", "DOGE", "ADA", "AVAX", "SUI", "LINK"} {
			suffix := "USDT"
			if ex == OKX {
				suffix = "-USDT-SWAP"
			}
			if _, ok := OrderSpec(ex, symbol+suffix); !ok {
				t.Errorf("%s %s%s has no order spec", ex, symbol, suffix)
			}
		}
	}
}

func TestPanelQuantityConversions(t *testing.T) {
	for _, c := range []struct {
		ex                 Exchange
		symbol, wire, base string
	}{
		{Gate, "BTC_USDT", "1500", "0.15"},
		{OKX, "BTC-USDT-SWAP", "15", "0.15"},
	} {
		if got := BaseAmount(c.ex, Perpetual, c.symbol, c.wire); got != c.base {
			t.Errorf("%s %s display %s = %q, want %q", c.ex, c.symbol, c.wire, got, c.base)
		}
	}
	if got := BaseAmount(Gate, Spot, "BTC_USDT", "0.15"); got != "0.15" {
		t.Fatalf("Gate spot amount changed: %q", got)
	}
	for _, c := range []struct {
		ex                 Exchange
		symbol, base, wire string
	}{
		{Gate, "BTC_USDT", "0.15", "1500"},
		{OKX, "BTC-USDT-SWAP", "0.15", "15"},
		{Binance, "BTCUSDT", "0.01", "0.01"},
	} {
		got, err := WireAmount(c.ex, Perpetual, c.symbol, c.base)
		if c.ex == Binance {
			got, err = WireAmount(c.ex, Spot, c.symbol, c.base)
		}
		if err != nil || got != c.wire {
			t.Errorf("%s %s wire %s = %q, %v; want %q", c.ex, c.symbol, c.base, got, err, c.wire)
		}
	}
	base, err := QuoteToBaseAmount(Gate, Perpetual, "BTC_USDT", "9000", "60000")
	if err != nil || base != "0.1500" {
		t.Fatalf("quote conversion = %q, %v; want 0.1500", base, err)
	}
	wire, err := WireAmount(Gate, Perpetual, "BTC_USDT", base)
	if err != nil || wire != "1500" {
		t.Fatalf("converted quote wire = %q, %v; want 1500", wire, err)
	}
}

func TestCryptoPercentAmountForCommonCoins(t *testing.T) {
	// 1000 USDT free, 50% at 1x: each result must land on the exchange step.
	for _, c := range []struct {
		ex       Exchange
		symbol   string
		price    float64
		want     string
		notional float64
	}{
		{Binance, "SOLUSDT", 180, "2.77", 498.6},
		{Binance, "BNBUSDT", 600, "0.83", 498},
		{Bitget, "SOLUSDT", 180, "2.7", 486},
		{Bitget, "BNBUSDT", 600, "0.83", 498},
		{OKX, "SOL-USDT-SWAP", 180, "2.77", 498.6},
		{OKX, "BNB-USDT-SWAP", 600, "83", 498},
	} {
		amount, _, notional, err := PercentAmount(c.ex, c.symbol, c.price, 1000, 0.5, 1)
		if err != nil {
			t.Errorf("%s %s: %v", c.ex, c.symbol, err)
			continue
		}
		if amount != c.want || notional < c.notional-0.01 || notional > c.notional+0.01 {
			t.Errorf("%s %s = %s (%.2f USDT), want %s (%.2f)", c.ex, c.symbol, amount, notional, c.want, c.notional)
		}
	}
}
