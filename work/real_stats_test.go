package main

import (
	"math"
	"testing"

	"candle/trading"
)

func TestComputeRealStatsHedgeLongAndShort(t *testing.T) {
	orders := []trading.Order{
		{ID: "1", Symbol: "BTCUSDT", Side: "buy", PositionSide: "long", Filled: "0.1", AvgPrice: "100", Status: "filled", Time: "1700000000000"},
		{ID: "2", Symbol: "BTCUSDT", Side: "sell", PositionSide: "long", Filled: "0.05", AvgPrice: "110", Status: "filled", Time: "1700000001000", ReduceOnly: true},
		{ID: "3", Symbol: "BTCUSDT", Side: "sell", PositionSide: "short", Filled: "0.1", AvgPrice: "200", Status: "filled", Time: "1700000002000"},
		{ID: "4", Symbol: "BTCUSDT", Side: "buy", PositionSide: "short", Filled: "0.1", AvgPrice: "190", Status: "filled", Time: "1700000003000", ReduceOnly: true},
	}
	// Long: +0.5; short: +1.0; total +1.5.
	st := computeRealStats(trading.Binance, orders, 101.5, 0)
	if math.Abs(st.RealizedPnL-1.5) > 1e-9 {
		t.Fatalf("realized PnL = %v, want 1.5", st.RealizedPnL)
	}
	if st.TotalTrades != 2 || st.Wins != 2 || st.Losses != 0 {
		t.Fatalf("trades=%d wins=%d losses=%d", st.TotalTrades, st.Wins, st.Losses)
	}
	if math.Abs(st.WinRate-100) > 1e-9 {
		t.Fatalf("win rate = %v, want 100", st.WinRate)
	}
	if math.Abs(st.PnLByOrder["2"]-0.5) > 1e-9 || math.Abs(st.PnLByOrder["4"]-1) > 1e-9 {
		t.Fatalf("per-order PnL = %v", st.PnLByOrder)
	}
	if math.Abs(st.Initial-100) > 1e-9 {
		t.Fatalf("initial = %v, want 100", st.Initial)
	}
	if len(st.EquityCurve) != 3 || math.Abs(st.EquityCurve[0]-100) > 1e-9 || math.Abs(st.EquityCurve[2]-101.5) > 1e-9 {
		t.Fatalf("equity curve = %v", st.EquityCurve)
	}
}

func TestComputeRealStatsNetFIFOAndDrawdown(t *testing.T) {
	orders := []trading.Order{
		{ID: "1", Symbol: "BTCUSDT", Side: "buy", Filled: "1", Price: "100", Status: "filled", Time: "1700000000000"},
		{ID: "2", Symbol: "BTCUSDT", Side: "sell", Filled: "1", Price: "120", Status: "filled", Time: "1700000001000"},
		{ID: "3", Symbol: "BTCUSDT", Side: "buy", Filled: "1", Price: "110", Status: "filled", Time: "1700000002000"},
		{ID: "4", Symbol: "BTCUSDT", Side: "sell", Filled: "1", Price: "90", Status: "filled", Time: "1700000003000"},
	}
	st := computeRealStats(trading.Binance, orders, 100, 0)
	if math.Abs(st.RealizedPnL) > 1e-9 { // +20 -20
		t.Fatalf("realized PnL = %v, want 0", st.RealizedPnL)
	}
	if st.TotalTrades != 2 || st.Wins != 1 || st.Losses != 1 || math.Abs(st.WinRate-50) > 1e-9 {
		t.Fatalf("trades=%d wins=%d losses=%d win=%v", st.TotalTrades, st.Wins, st.Losses, st.WinRate)
	}
	if math.Abs(st.ProfitFactor-1) > 1e-9 {
		t.Fatalf("profit factor = %v, want 1", st.ProfitFactor)
	}
	// Initial 100 -> peak 120 -> trough 100: a 16.67% drawdown.
	if math.Abs(st.MaxDrawdown-100.0/6.0) > 0.01 {
		t.Fatalf("max drawdown = %v, want ~16.67", st.MaxDrawdown)
	}
}

func TestComputeRealStatsOKXContractFaceValue(t *testing.T) {
	orders := []trading.Order{
		{ID: "1", Symbol: "BTC-USDT-SWAP", Side: "buy", PositionSide: "long", Filled: "10", AvgPrice: "50000", Status: "filled", Time: "1700000000000"},
		{ID: "2", Symbol: "BTC-USDT-SWAP", Side: "sell", PositionSide: "long", Filled: "10", AvgPrice: "51000", Status: "filled", Time: "1700000001000", ReduceOnly: true},
	}
	// 10 contracts x 0.01 BTC = 0.1 BTC, so +1000 price move yields +100 USDT.
	st := computeRealStats(trading.OKX, orders, 110, 0)
	if math.Abs(st.RealizedPnL-100) > 1e-9 {
		t.Fatalf("OKX realized PnL = %v, want 100", st.RealizedPnL)
	}
	if math.Abs(st.Closed[0].Qty-0.1) > 1e-9 {
		t.Fatalf("OKX close qty = %v, want 0.1 BTC", st.Closed[0].Qty)
	}
}

func TestComputeRealStatsIgnoresOpenOrdersAndUsesAvgFillPrice(t *testing.T) {
	orders := []trading.Order{
		{ID: "open", Symbol: "BTCUSDT", Side: "buy", Amount: "1", Price: "100", Status: "new"},
		{ID: "entry", Symbol: "BTCUSDT", Side: "buy", Filled: "1", Price: "0", AvgPrice: "100.5", Status: "filled", Time: "1700000000000"},
		{ID: "exit", Symbol: "BTCUSDT", Side: "sell", Filled: "1", Price: "0", AvgPrice: "102.5", Status: "filled", Time: "1700000001000"},
	}
	st := computeRealStats(trading.Binance, orders, 102, 0)
	if st.TotalTrades != 1 || math.Abs(st.RealizedPnL-2) > 1e-9 {
		t.Fatalf("trades=%d realized=%v", st.TotalTrades, st.RealizedPnL)
	}
	if _, ok := st.PnLByOrder["open"]; ok {
		t.Fatal("open order must not be counted")
	}
}

func TestOrderTimeValueSortsMissingLast(t *testing.T) {
	if trading.OrderTimeValue("1700000000000") != 1700000000000 {
		t.Fatal("epoch ms not parsed")
	}
	if trading.OrderTimeValue("") != 0 || trading.OrderTimeValue("n/a") != 0 {
		t.Fatal("missing time must map to zero")
	}
	if got := trading.OrderTimeText("1700000000000"); len(got) != 19 {
		t.Fatalf("time text = %q, want full date-time", got)
	}
}

// The order panel queries every symbol when its filter is empty. Pairing must
// stay inside each symbol; otherwise an ETH buy would be matched against a BTC
// sell and the per-order PnL would be nonsense.
func TestComputeRealStatsPairsPerSymbol(t *testing.T) {
	orders := []trading.Order{
		// BTC long: buy 1 @ 100, sell 1 @ 120 => +20
		{ID: "btc-in", Symbol: "BTCUSDT", Side: "buy", Filled: "1", Price: "100", Status: "filled", Time: "1700000000000"},
		// ETH long: buy 10 @ 50, sell 10 @ 40 => -100
		{ID: "eth-in", Symbol: "ETHUSDT", Side: "buy", Filled: "10", Price: "50", Status: "filled", Time: "1700000001000"},
		{ID: "btc-out", Symbol: "BTCUSDT", Side: "sell", Filled: "1", Price: "120", Status: "filled", Time: "1700000002000"},
		{ID: "eth-out", Symbol: "ETHUSDT", Side: "sell", Filled: "10", Price: "40", Status: "filled", Time: "1700000003000"},
	}
	st := computeRealStats(trading.Binance, orders, 100, 0)
	if math.Abs(st.PnLByOrder["btc-out"]-20) > 1e-9 {
		t.Fatalf("BTC per-order PnL = %v, want +20", st.PnLByOrder["btc-out"])
	}
	if math.Abs(st.PnLByOrder["eth-out"]+100) > 1e-9 {
		t.Fatalf("ETH per-order PnL = %v, want -100", st.PnLByOrder["eth-out"])
	}
	if math.Abs(st.RealizedPnL+80) > 1e-9 {
		t.Fatalf("realized PnL = %v, want -80", st.RealizedPnL)
	}
	for _, tr := range st.Closed {
		if tr.Symbol == "BTCUSDT" && (math.Abs(tr.OpenPrice-100) > 1e-9 || math.Abs(tr.ClosePrice-120) > 1e-9) {
			t.Fatalf("BTC pair crossed symbols: %+v", tr)
		}
		if tr.Symbol == "ETHUSDT" && (math.Abs(tr.OpenPrice-50) > 1e-9 || math.Abs(tr.ClosePrice-40) > 1e-9) {
			t.Fatalf("ETH pair crossed symbols: %+v", tr)
		}
	}
}
