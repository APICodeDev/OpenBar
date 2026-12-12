package pine

import (
	"math"
	"strings"
	"testing"

	"candle/market"
)

func bar(i int, o, h, l, c float64) market.Bar {
	return market.Bar{T: int64(i) * 3_600_000, O: o, H: h, L: l, C: c, V: 100}
}

func TestStrategyDeclDefaults(t *testing.T) {
	// Default percent_of_equity -> 100%, initial_capital 10000.
	s1, err := Compile(`//@version=6
strategy("Default Strat", overlay = true)
plot(close)
`)
	if err != nil {
		t.Fatal(err)
	}
	if !s1.IsStrategy || !s1.Overlay || s1.Strategy.InitialCapital != 10000 ||
		s1.Strategy.DefaultQtyType != "percent_of_equity" || s1.Strategy.DefaultQtyValue != 100 ||
		s1.Strategy.CommissionType != "percent" || s1.Strategy.CommissionValue != 0 || s1.Strategy.Pyramiding != 0 {
		t.Fatalf("default config mismatch: %+v", s1.Strategy)
	}

	// Explicit strategy.fixed -> default qty 1.
	s2, err := Compile(`//@version=6
strategy("Fixed Strat", default_qty_type = strategy.fixed, initial_capital = 25000, commission_type = strategy.commission.cash_per_order, commission_value = 2.5, slippage = 2, pyramiding = 3)
plot(close)
`)
	if err != nil {
		t.Fatal(err)
	}
	if s2.Strategy.DefaultQtyType != "fixed" || s2.Strategy.DefaultQtyValue != 1 ||
		s2.Strategy.InitialCapital != 25000 || s2.Strategy.CommissionType != "cash_per_order" ||
		s2.Strategy.CommissionValue != 2.5 || s2.Strategy.Slippage != 2 || s2.Strategy.Pyramiding != 3 {
		t.Fatalf("fixed config mismatch: %+v", s2.Strategy)
	}

	// Explicit strategy.cash -> default qty 1000.
	s3, err := Compile(`//@version=6
strategy("Cash Strat", default_qty_type = strategy.cash)
plot(close)
`)
	if err != nil {
		t.Fatal(err)
	}
	if s3.Strategy.DefaultQtyType != "cash" || s3.Strategy.DefaultQtyValue != 1000 {
		t.Fatalf("cash config mismatch: %+v", s3.Strategy)
	}

	// Duplicate strategy() fails cleanly.
	if _, err := Compile("strategy(\"A\")\nstrategy(\"B\")\nplot(close)"); err == nil || !strings.Contains(err.Error(), "只能写一次") {
		t.Fatalf("duplicate strategy error = %v", err)
	}
}

func TestStrategyNoLookaheadAndReversal(t *testing.T) {
	// Signal on bar 1 fills on bar 2 open (102); reverse signal on bar 3 fills on bar 4 open (112);
	// close on bar 5 fills on bar 6 open (104); signal on last bar 6 must NOT fill (no lookahead).
	bars := []market.Bar{
		bar(0, 100, 101, 99, 100),
		bar(1, 100, 102, 99, 101),  // entry Long queued
		bar(2, 102, 106, 101, 105), // fills Long @ 102
		bar(3, 105, 113, 104, 110), // reversal Short queued
		bar(4, 112, 113, 107, 108), // closes Long @ 112, opens Short @ 112
		bar(5, 108, 109, 103, 105), // close_all queued
		bar(6, 104, 106, 103, 105), // closes Short @ 104; new entry queued here must stay pending
	}
	src := `//@version=6
strategy("NoLookahead", overlay = true, initial_capital = 10000, default_qty_type = strategy.fixed, default_qty_value = 10)
if bar_index == 1
    strategy.entry("L1", strategy.long)
if bar_index == 3
    strategy.entry("S1", strategy.short)
if bar_index == 5
    strategy.close_all("Flat")
if bar_index == 6
    strategy.entry("L2", strategy.long)
plot(strategy.position_size)
plot(strategy.position_avg_price)
plot(strategy.closedtrades)
`
	_, m := run(t, src, bars)
	res := m.Strategy
	if res == nil {
		t.Fatal("missing StrategyResult")
	}
	if res.PosSide != 0 || res.PosSize != 0 {
		t.Fatalf("expected flat at end (last bar order must not fill), got side=%d size=%v", res.PosSide, res.PosSize)
	}
	if len(res.Trades) != 2 {
		t.Fatalf("trades = %d, want 2: %+v", len(res.Trades), res.Trades)
	}
	// Trade 1: Long 10 @ 102 -> 112 => PnL = +100, EntryBar=2, ExitBar=4
	tr1 := res.Trades[0]
	if tr1.Side != 1 || tr1.EntryBar != 2 || tr1.ExitBar != 4 || !near(tr1.Entry, 102) || !near(tr1.Exit, 112) || !near(tr1.PnL, 100) || tr1.EntryID != "L1" || tr1.ExitID != "S1" {
		t.Fatalf("trade 1 mismatch: %+v", tr1)
	}
	// Trade 2: Short 10 @ 112 -> 104 => PnL = +80, EntryBar=4, ExitBar=6
	tr2 := res.Trades[1]
	if tr2.Side != -1 || tr2.EntryBar != 4 || tr2.ExitBar != 6 || !near(tr2.Entry, 112) || !near(tr2.Exit, 104) || !near(tr2.PnL, 80) || tr2.EntryID != "S1" || tr2.ExitID != "Flat" {
		t.Fatalf("trade 2 mismatch: %+v", tr2)
	}
	if !near(res.NetProfit, 180) || !near(res.Equity, 10180) || !near(res.WinRate, 100) || !math.IsInf(res.ProfitFactor, 1) {
		t.Fatalf("summary mismatch: %+v", res)
	}
	// Every fill also becomes a live-tradable signal, in chronological order.
	if len(res.Signals) != 4 {
		t.Fatalf("signals = %d, want 4: %+v", len(res.Signals), res.Signals)
	}
	wantKinds := []string{"entry", "exit", "entry", "exit"}
	wantIDs := []string{"L1", "S1", "S1", "Flat"}
	for i, sg := range res.Signals {
		if sg.Kind != wantKinds[i] || sg.ID != wantIDs[i] || sg.Bar != []int{2, 4, 4, 6}[i] {
			t.Errorf("signal %d = %+v", i, sg)
		}
	}
	// Check strategy.position_size, strategy.position_avg_price, strategy.closedtrades seen by script each bar.
	checkPlot(t, m, 0, 0, 0, 10, 10, -10, -10, 0)
	checkPlot(t, m, 1, na, na, 102, 102, 112, 112, na)
	checkPlot(t, m, 2, 0, 0, 0, 0, 1, 1, 2)
}

// strategy.entry called on every bar opens once without pyramiding; the
// refused repeats must not show up as signals, or live trading would buy
// again on every bar.
func TestStrategyRefusedEntryEmitsNoSignal(t *testing.T) {
	var bars []market.Bar
	for i := range 8 {
		bars = append(bars, bar(i, 100, 101, 99, 100))
	}
	_, m := run(t, `//@version=6
strategy("Repeat", overlay = true, default_qty_type = strategy.fixed, default_qty_value = 1)
strategy.entry("L", strategy.long)
plot(strategy.position_size)
`, bars)
	res := m.Strategy
	if res.PosSize != 1 {
		t.Fatalf("position = %v, want 1", res.PosSize)
	}
	if len(res.Signals) != 1 || res.Signals[0].Kind != "entry" || res.Signals[0].Bar != 1 {
		t.Fatalf("signals = %+v, want one entry on bar 1", res.Signals)
	}
}

func TestStrategyCloseAndCancel(t *testing.T) {
	bars := []market.Bar{
		bar(0, 100, 101, 99, 100),
		bar(1, 100, 102, 99, 101), // queue L1 and cancel it before next bar
		bar(2, 102, 103, 101, 102),
		bar(3, 102, 105, 101, 104), // queue L2
		bar(4, 105, 108, 104, 107), // fills L2 @ 105; queue partial close 50%
		bar(5, 110, 112, 109, 111), // closes 50% @ 110 (+25); close remaining immediately @ 111 (+30)
		bar(6, 111, 113, 110, 112),
	}
	src := `//@version=6
strategy("CloseCancel", default_qty_type = strategy.fixed, default_qty_value = 10)
if bar_index == 1
    strategy.entry("L1", strategy.long)
    strategy.cancel("L1")
if bar_index == 3
    strategy.entry("L2", strategy.long)
if bar_index == 4
    strategy.close("L2", qty_percent = 50, comment = "Half")
if bar_index == 5
    strategy.close("L2", immediately = true, comment = "Rest")
plot(strategy.position_size)
`
	_, m := run(t, src, bars)
	res := m.Strategy
	if len(res.Trades) != 2 {
		t.Fatalf("trades = %d, want 2: %+v", len(res.Trades), res.Trades)
	}
	if !near(res.Trades[0].Qty, 5) || !near(res.Trades[0].Exit, 110) || !near(res.Trades[0].PnL, 25) || res.Trades[0].ExitID != "Half" {
		t.Fatalf("partial close mismatch: %+v", res.Trades[0])
	}
	if !near(res.Trades[1].Qty, 5) || !near(res.Trades[1].Exit, 111) || !near(res.Trades[1].PnL, 30) || res.Trades[1].ExitID != "Rest" {
		t.Fatalf("immediate close mismatch: %+v", res.Trades[1])
	}
	if res.PosSide != 0 || !near(res.NetProfit, 55) {
		t.Fatalf("end state mismatch: %+v", res)
	}
}

func TestStrategyExitStopLimitGapAndConservativeTieBreak(t *testing.T) {
	// Test 1: Same-bar both stop and limit touched -> conservative fills stop first.
	// Test 2: Gap down open below stop -> fills at bar.O (not stop).
	// Test 3: Take profit hit cleanly.
	bars := []market.Bar{
		bar(0, 100, 101, 99, 100),  // queue Long1 + exit (stop 95, limit 110)
		bar(1, 100, 112, 94, 108),  // fills Long1 @ 100, BOTH stop (95) and limit (110) touched -> stop fills @ 95
		bar(2, 100, 101, 99, 100),  // queue Long2 + exit (stop 95)
		bar(3, 100, 101, 99, 100),  // fills Long2 @ 100
		bar(4, 90, 96, 89, 92),     // gap down open 90 < stop 95 -> fills at open 90!
		bar(5, 100, 101, 99, 100),  // queue Long3 + exit (stop 95, limit 110)
		bar(6, 100, 102, 99, 101),  // fills Long3 @ 100
		bar(7, 105, 112, 104, 111), // limit 110 hit -> fills @ 110
	}
	src := `//@version=6
strategy("ExitBrackets", default_qty_type = strategy.fixed, default_qty_value = 10)
if bar_index == 0
    strategy.entry("L1", strategy.long)
    strategy.exit("X1", "L1", stop = 95, limit = 110, comment_loss = "SL", comment_profit = "TP")
if bar_index == 2
    strategy.entry("L2", strategy.long)
    strategy.exit("X2", "L2", stop = 95, comment_loss = "GapSL")
if bar_index == 5
    strategy.entry("L3", strategy.long)
    strategy.exit("X3", "L3", stop = 95, limit = 110, comment_loss = "SL", comment_profit = "TP")
plot(close)
`
	_, m := run(t, src, bars)
	res := m.Strategy
	if len(res.Trades) != 3 {
		t.Fatalf("trades = %d, want 3: %+v", len(res.Trades), res.Trades)
	}
	if !near(res.Trades[0].Exit, 95) || !near(res.Trades[0].PnL, -50) || res.Trades[0].ExitID != "SL" {
		t.Fatalf("conservative tie-break failed: %+v", res.Trades[0])
	}
	if !near(res.Trades[1].Exit, 90) || !near(res.Trades[1].PnL, -100) || res.Trades[1].ExitID != "GapSL" {
		t.Fatalf("gap down stop fill failed: %+v", res.Trades[1])
	}
	if !near(res.Trades[2].Exit, 110) || !near(res.Trades[2].PnL, 100) || res.Trades[2].ExitID != "TP" {
		t.Fatalf("take profit fill failed: %+v", res.Trades[2])
	}
}

func TestStrategyCommissionsSlippageMetricsAndBuiltins(t *testing.T) {
	// Percent commission 0.1% per side, 100% equity, 2 trades (1 win, 1 loss) + drawdown + Sharpe + strategy.* vars.
	bars := []market.Bar{
		bar(0, 100, 101, 99, 100),  // queue Long
		bar(1, 100, 106, 99, 105),  // fills Long @ 100 (qty 100, entryFee 10); close 105 -> openProfit = 500 - 10 = 490
		bar(2, 105, 106, 94, 95),   // dip close 95 -> equity = 10000 - 500 - 10 = 9490 (drawdown from 10490 = 1000!)
		bar(3, 96, 112, 95, 110),   // recovery; queue Short reversal
		bar(4, 110, 112, 108, 109), // closes Long @ 110: gross=1000, exitFee=11, totalFee=21, PnL=979, cash=10979; opens Short @ 110
		bar(5, 112, 116, 111, 115), // queue close_all (losing short)
		bar(6, 115, 116, 114, 115), // closes Short @ 115
	}
	src := `//@version=6
strategy("Metrics", initial_capital = 10000, default_qty_type = strategy.percent_of_equity, default_qty_value = 100, commission_type = strategy.commission.percent, commission_value = 0.1)
if bar_index == 0
    strategy.entry("L", strategy.long)
if bar_index == 3
    strategy.entry("S", strategy.short)
if bar_index == 5
    strategy.close_all("Exit")
plot(strategy.equity)
plot(strategy.netprofit)
plot(strategy.openprofit)
plot(strategy.grossprofit)
plot(strategy.grossloss)
plot(strategy.wintrades)
plot(strategy.losstrades)
plot(strategy.initial_capital)
plot(strategy.position_size[1])
`
	_, m := run(t, src, bars)
	res := m.Strategy
	if res.TotalTrades != 2 || res.WinningTrades != 1 || res.LosingTrades != 1 {
		t.Fatalf("trade counts: %+v", res)
	}
	// Trade 1 exact fee & PnL: qty=100, entry=100, exit=110, entryFee=10, exitFee=11, fee=21, PnL=979.
	if !near(res.Trades[0].Fee, 21) || !near(res.Trades[0].PnL, 979) {
		t.Fatalf("trade 1 fee/pnl = %+v, want fee=21 pnl=979", res.Trades[0])
	}
	// Trade 2 exact math: equity after trade 1 close = 10979, short qty = 10979/110, entryFee = 10.979, exit=115,
	// exitFee = qty*115*0.001, gross = (115-110)*(-1)*qty.
	q2 := 10979.0 / 110.0
	f2 := 10979.0*0.001 + q2*115.0*0.001
	pnl2 := (115.0-110.0)*(-1)*q2 - f2
	if !near(res.Trades[1].PnL, pnl2) {
		t.Fatalf("trade 2 pnl = %v, want %v", res.Trades[1].PnL, pnl2)
	}
	wantPF := 979.0 / (-pnl2)
	if !near(res.WinRate, 50) || !near(res.ProfitFactor, wantPF) {
		t.Fatalf("winRate=%v PF=%v, want 50 / %v", res.WinRate, res.ProfitFactor, wantPF)
	}
	if !near(res.AvgWin, 979) || !near(res.AvgLoss, pnl2) || !near(res.AvgTrade, (979+pnl2)/2) {
		t.Fatalf("avg metrics mismatch: win=%v loss=%v trade=%v", res.AvgWin, res.AvgLoss, res.AvgTrade)
	}
	// Peak at bar 1 = 10490; trough at bar 2 = 9490 => DD >= 1000 (9.532888%).
	if res.MaxDrawdown < 999.9 || res.MaxDrawdownPct < 9.5 {
		t.Fatalf("drawdown too small: $%.2f (%.2f%%)", res.MaxDrawdown, res.MaxDrawdownPct)
	}
	if math.IsNaN(res.SharpeRatio) || math.IsInf(res.SharpeRatio, 0) || res.SharpeRatio == 0 {
		t.Fatalf("expected finite non-zero SharpeRatio, got %v", res.SharpeRatio)
	}
	// Check built-in series values exposed to Pine script.
	checkPlot(t, m, 0, 10000, 10490, 9490)
	checkPlot(t, m, 1, 0, 0, 0, 0, 979, 979, 979+pnl2)
	checkPlot(t, m, 2, 0, 490, -510)
	checkPlot(t, m, 3, 0, 0, 0, 0, 979, 979, 979)
	checkPlot(t, m, 4, 0, 0, 0, 0, 0, 0, -pnl2)
	checkPlot(t, m, 5, 0, 0, 0, 0, 1, 1, 1)
	checkPlot(t, m, 6, 0, 0, 0, 0, 0, 0, 1)
	checkPlot(t, m, 7, 10000, 10000)
	// strategy.position_size[1]: bar 0 -> na, bar 1 -> 0, bar 2 -> 100
	checkPlot(t, m, 8, na, 0, 100)

	// Incremental rerun (from > 0) produces bit-identical StrategyResult.
	s, err := Compile(src)
	if err != nil {
		t.Fatal(err)
	}
	env := Env{IntervalMs: 3_600_000, Period: "60"}
	inc := s.Run(nil, bars[:6], nil, 0, env)
	inc = s.Run(inc, bars, nil, 5, env)
	if inc.lastFrom != 5 {
		t.Fatalf("expected incremental run from 5, got lastFrom=%d", inc.lastFrom)
	}
	if !near(inc.Strategy.NetProfit, res.NetProfit) || len(inc.Strategy.Trades) != len(res.Trades) || !near(inc.Strategy.MaxDrawdownPct, res.MaxDrawdownPct) {
		t.Fatalf("incremental run diverged: %+v vs %+v", inc.Strategy, res)
	}
}

func TestStrategyPyramidingByEntryID(t *testing.T) {
	t.Run("close_specific_lot", func(t *testing.T) {
		bars := []market.Bar{
			bar(0, 100, 101, 99, 100),  // queue E1
			bar(1, 100, 104, 99, 103),  // fills E1 @ 100 (qty 10)
			bar(2, 104, 111, 103, 109), // queue E2
			bar(3, 110, 115, 109, 114), // fills E2 @ 110 (qty 10); avg = 105, qty = 20
			bar(4, 115, 121, 114, 119), // queue strategy.close("E2")
			bar(5, 120, 123, 119, 121), // closes E2 @ 120 (+100); E1 stays open @ 100 (qty 10)
			bar(6, 121, 126, 120, 125), // E1 still open @ 100
		}
		src := `//@version=6
strategy("PyramidClose", pyramiding = 2, default_qty_type = strategy.fixed, default_qty_value = 10, commission_type = strategy.commission.percent, commission_value = 0.1)
if bar_index == 0
    strategy.entry("E1", strategy.long)
if bar_index == 2
    strategy.entry("E2", strategy.long)
if bar_index == 4
    strategy.close("E2", comment = "CloseE2")
plot(strategy.position_size)
plot(strategy.position_avg_price)
`
		_, m := run(t, src, bars)
		res := m.Strategy
		if len(res.Trades) != 1 {
			t.Fatalf("trades = %d, want 1: %+v", len(res.Trades), res.Trades)
		}
		tr := res.Trades[0]
		// E2: qty 10 @ 110 -> 120, entryFee = 1.1, exitFee = 1.2, fee = 2.3, PnL = 100 - 2.3 = 97.7.
		if tr.EntryID != "E2" || tr.ExitID != "CloseE2" || tr.EntryBar != 3 || tr.ExitBar != 5 ||
			!near(tr.Qty, 10) || !near(tr.Entry, 110) || !near(tr.Exit, 120) || !near(tr.Fee, 2.3) || !near(tr.PnL, 97.7) {
			t.Fatalf("E2 closed trade mismatch: %+v", tr)
		}
		// E1 must remain open with its exact original entry price, qty, entry bar, and ID.
		if res.PosSide != 1 || !near(res.PosSize, 10) || !near(res.PosAvgPrice, 100) || res.PosEntryID != "E1" || res.PosEntryBar != 1 {
			t.Fatalf("remaining E1 position mismatch: side=%d size=%v avg=%v id=%q bar=%d",
				res.PosSide, res.PosSize, res.PosAvgPrice, res.PosEntryID, res.PosEntryBar)
		}
		checkPlot(t, m, 0, 0, 10, 10, 20, 20, 10, 10)
		checkPlot(t, m, 1, na, 100, 100, 105, 105, 100, 100)
	})

	t.Run("exit_from_entry_specific_lot", func(t *testing.T) {
		bars := []market.Bar{
			bar(0, 100, 101, 99, 100),  // queue E1
			bar(1, 100, 104, 99, 103),  // fills E1 @ 100 (qty 10)
			bar(2, 105, 110, 104, 109), // queue E2 + exit X2(from_entry="E2", limit=125)
			bar(3, 110, 118, 109, 116), // fills E2 @ 110 (qty 10); avg = 105, qty = 20
			bar(4, 116, 127, 115, 124), // high 127 hits X2 limit 125 -> closes E2 @ 125 (+150); E1 stays open @ 100
			bar(5, 124, 126, 122, 125), // E1 still open @ 100
		}
		src := `//@version=6
strategy("PyramidExit", pyramiding = 2, default_qty_type = strategy.fixed, default_qty_value = 10)
if bar_index == 0
    strategy.entry("E1", strategy.long)
if bar_index == 2
    strategy.entry("E2", strategy.long)
    strategy.exit("X2", from_entry = "E2", limit = 125, comment_profit = "TP2")
plot(strategy.position_size)
plot(strategy.position_avg_price)
`
		_, m := run(t, src, bars)
		res := m.Strategy
		if len(res.Trades) != 1 {
			t.Fatalf("trades = %d, want 1: %+v", len(res.Trades), res.Trades)
		}
		tr := res.Trades[0]
		if tr.EntryID != "E2" || tr.ExitID != "TP2" || tr.EntryBar != 3 || tr.ExitBar != 4 ||
			!near(tr.Qty, 10) || !near(tr.Entry, 110) || !near(tr.Exit, 125) || !near(tr.PnL, 150) {
			t.Fatalf("E2 exit trade mismatch: %+v", tr)
		}
		if res.PosSide != 1 || !near(res.PosSize, 10) || !near(res.PosAvgPrice, 100) || res.PosEntryID != "E1" || res.PosEntryBar != 1 {
			t.Fatalf("remaining E1 position mismatch: side=%d size=%v avg=%v id=%q bar=%d",
				res.PosSide, res.PosSize, res.PosAvgPrice, res.PosEntryID, res.PosEntryBar)
		}
		checkPlot(t, m, 0, 0, 10, 10, 20, 10, 10)
		checkPlot(t, m, 1, na, 100, 100, 105, 100, 100)
	})

	t.Run("partial_close_and_fifo_reversal", func(t *testing.T) {
		bars := []market.Bar{
			bar(0, 100, 101, 99, 100),  // queue E1
			bar(1, 100, 104, 99, 103),  // fills E1 @ 100 (qty 10)
			bar(2, 104, 111, 103, 109), // queue E2
			bar(3, 110, 115, 109, 114), // fills E2 @ 110 (qty 10)
			bar(4, 115, 121, 114, 119), // queue 50% close of E2
			bar(5, 120, 123, 119, 121), // closes 5 of E2 @ 120 (+50); remaining: E1 10@100 + E2 5@110 => avg = 1550/15
			bar(6, 121, 129, 120, 128), // queue reversal S1
			bar(7, 130, 132, 129, 131), // FIFO closes E1 (10@100->130, +300), E2 (5@110->130, +100); opens S1 short @ 130
		}
		src := `//@version=6
strategy("PyramidPartialRev", pyramiding = 2, default_qty_type = strategy.fixed, default_qty_value = 10)
if bar_index == 0
    strategy.entry("E1", strategy.long)
if bar_index == 2
    strategy.entry("E2", strategy.long)
if bar_index == 4
    strategy.close("E2", qty_percent = 50, comment = "HalfE2")
if bar_index == 6
    strategy.entry("S1", strategy.short)
plot(strategy.position_size)
plot(strategy.position_avg_price)
`
		_, m := run(t, src, bars)
		res := m.Strategy
		if len(res.Trades) != 3 {
			t.Fatalf("trades = %d, want 3: %+v", len(res.Trades), res.Trades)
		}
		if res.Trades[0].EntryID != "E2" || res.Trades[0].ExitID != "HalfE2" || !near(res.Trades[0].Qty, 5) || !near(res.Trades[0].Entry, 110) || !near(res.Trades[0].PnL, 50) {
			t.Fatalf("trade 0 mismatch: %+v", res.Trades[0])
		}
		if res.Trades[1].EntryID != "E1" || res.Trades[1].ExitID != "S1" || !near(res.Trades[1].Qty, 10) || !near(res.Trades[1].Entry, 100) || !near(res.Trades[1].PnL, 300) {
			t.Fatalf("trade 1 mismatch: %+v", res.Trades[1])
		}
		if res.Trades[2].EntryID != "E2" || res.Trades[2].ExitID != "S1" || !near(res.Trades[2].Qty, 5) || !near(res.Trades[2].Entry, 110) || !near(res.Trades[2].PnL, 100) {
			t.Fatalf("trade 2 mismatch: %+v", res.Trades[2])
		}
		if res.PosSide != -1 || !near(res.PosSize, -10) || !near(res.PosAvgPrice, 130) || res.PosEntryID != "S1" {
			t.Fatalf("final short position mismatch: %+v", res)
		}
		checkPlot(t, m, 0, 0, 10, 10, 20, 20, 15, 15, -10)
		checkPlot(t, m, 1, na, 100, 100, 105, 105, 1550.0/15.0, 1550.0/15.0, 130)
	})

	t.Run("process_on_close_zero_limit_stop_is_market", func(t *testing.T) {
		bars := []market.Bar{
			bar(0, 100, 102, 99, 101),  // entry with limit=0, stop=0 fills on bar 0 close (101)
			bar(1, 102, 107, 101, 106), // close_all fills on bar 1 close (106)
		}
		src := `//@version=6
strategy("OnCloseMarket", process_orders_on_close = true, default_qty_type = strategy.fixed, default_qty_value = 10)
if bar_index == 0
    strategy.entry("L1", strategy.long, limit = 0, stop = 0)
if bar_index == 1
    strategy.close_all("Exit")
plot(strategy.position_size)
`
		_, m := run(t, src, bars)
		res := m.Strategy
		if len(res.Trades) != 1 {
			t.Fatalf("trades = %d, want 1: %+v", len(res.Trades), res.Trades)
		}
		tr := res.Trades[0]
		if tr.EntryBar != 0 || tr.ExitBar != 1 || !near(tr.Entry, 101) || !near(tr.Exit, 106) || !near(tr.PnL, 50) {
			t.Fatalf("process_orders_on_close trade mismatch: %+v", tr)
		}
	})
}

func assertStrategyBitIdentical(t *testing.T, label string, got, want *StrategyResult) {
	t.Helper()
	if got == nil || want == nil {
		t.Fatalf("%s: nil StrategyResult: got=%v want=%v", label, got, want)
	}
	eqF := func(a, b float64) bool {
		return math.Float64bits(a) == math.Float64bits(b) || (math.IsNaN(a) && math.IsNaN(b))
	}
	if len(got.Trades) != len(want.Trades) {
		t.Fatalf("%s: trade count %d != %d", label, len(got.Trades), len(want.Trades))
	}
	for i := range want.Trades {
		a, b := got.Trades[i], want.Trades[i]
		if a.ID != b.ID || a.EntryID != b.EntryID || a.ExitID != b.ExitID || a.Side != b.Side ||
			a.EntryBar != b.EntryBar || a.ExitBar != b.ExitBar || a.EntryTime != b.EntryTime || a.ExitTime != b.ExitTime ||
			!eqF(a.Qty, b.Qty) || !eqF(a.Entry, b.Entry) || !eqF(a.Exit, b.Exit) ||
			!eqF(a.Fee, b.Fee) || !eqF(a.PnL, b.PnL) || !eqF(a.ReturnPct, b.ReturnPct) || !eqF(a.CumEquity, b.CumEquity) {
			t.Fatalf("%s: trade[%d] diverged:\n got=%+v\nwant=%+v", label, i, a, b)
		}
	}
	if len(got.EquityCurve) != len(want.EquityCurve) {
		t.Fatalf("%s: equity curve len %d != %d", label, len(got.EquityCurve), len(want.EquityCurve))
	}
	for i := range want.EquityCurve {
		if !eqF(got.EquityCurve[i], want.EquityCurve[i]) {
			t.Fatalf("%s: EquityCurve[%d] = %v, want %v", label, i, got.EquityCurve[i], want.EquityCurve[i])
		}
	}
	if !eqF(got.Equity, want.Equity) || !eqF(got.Cash, want.Cash) ||
		!eqF(got.NetProfit, want.NetProfit) || !eqF(got.NetProfitPct, want.NetProfitPct) ||
		!eqF(got.GrossProfit, want.GrossProfit) || !eqF(got.GrossLoss, want.GrossLoss) ||
		!eqF(got.MaxDrawdown, want.MaxDrawdown) || !eqF(got.MaxDrawdownPct, want.MaxDrawdownPct) ||
		!eqF(got.SharpeRatio, want.SharpeRatio) || !eqF(got.WinRate, want.WinRate) ||
		!eqF(got.ProfitFactor, want.ProfitFactor) ||
		got.PosSide != want.PosSide || !eqF(got.PosSize, want.PosSize) || !eqF(got.PosAvgPrice, want.PosAvgPrice) ||
		got.PosEntryBar != want.PosEntryBar || got.PosEntryTime != want.PosEntryTime || got.PosEntryID != want.PosEntryID {
		t.Fatalf("%s: summary diverged:\n got=%+v\nwant=%+v", label, got, want)
	}
}

func TestStrategyIncrementalLiveTicksPerformanceAndParity(t *testing.T) {
	all := testBars(320)
	env := Env{IntervalMs: 3_600_000, Period: "60", DayOf: func(t int64) int64 { return t / 86_400_000 }}
	// Strategy combining pyramiding, per-entry exit brackets, reversals, commissions, and an array.
	src := `//@version=6
strategy("IncParity", overlay = true, pyramiding = 2, initial_capital = 10000, default_qty_type = strategy.percent_of_equity, default_qty_value = 40, commission_type = strategy.commission.percent, commission_value = 0.05)
var hist = array.new_float()
fast = ta.ema(close, 8)
slow = ta.ema(close, 21)
if ta.crossover(fast, slow)
    strategy.entry("L1", strategy.long)
if strategy.position_size > 0 and close > strategy.position_avg_price * 1.008
    strategy.entry("L2", strategy.long)
    strategy.exit("X2", from_entry = "L2", limit = close * 1.015, stop = close * 0.99, comment_profit = "TP2", comment_loss = "SL2")
if ta.crossunder(fast, slow)
    strategy.entry("S1", strategy.short)
array.push(hist, strategy.equity)
if array.size(hist) > 10
    array.shift(hist)
plot(fast)
plot(slow)
plot(strategy.equity)
plot(strategy.position_size)
plot(array.avg(hist))
`
	s, err := Compile(src)
	if err != nil {
		t.Fatal(err)
	}

	m := s.Run(nil, all[:200], nil, 0, env)
	if m.Err != nil {
		t.Fatal(m.Err)
	}
	if m.lastFrom != 0 || m.savedAt != 199 {
		t.Fatalf("initial run state: lastFrom=%d savedAt=%d", m.lastFrom, m.savedAt)
	}

	// Simulate live ticks on bars 200..319: each bar arrives with two half-formed ticks before completing.
	for n := 201; n <= len(all); n++ {
		for tick := 0; tick < 2; tick++ {
			partial := append([]market.Bar(nil), all[:n]...)
			last := &partial[n-1]
			frac := 0.35 + float64(tick)*0.3
			last.C = last.O + (last.C-last.O)*frac
			last.H = math.Max(last.O, last.C) * 1.002
			last.L = math.Min(last.O, last.C) * 0.998

			from := n - 1
			if tick == 0 {
				from = n - 2 // previous bar just finalized, new bar just opened (mirrors series.update)
			}
			m = s.Run(m, partial, nil, from, env)
			if m.Err != nil {
				t.Fatalf("n=%d tick=%d: %v", n, tick, m.Err)
			}
			if m.lastFrom != from {
				t.Fatalf("n=%d tick=%d: fell back to lastFrom=%d, want %d (savedAt=%d)", n, tick, m.lastFrom, from, m.savedAt)
			}
			if m.savedAt != n-1 {
				t.Fatalf("n=%d tick=%d: savedAt=%d, want %d", n, tick, m.savedAt, n-1)
			}
		}
		// Final completed tick for bar n-1.
		m = s.Run(m, all[:n], nil, n-1, env)
		if m.Err != nil {
			t.Fatalf("n=%d close: %v", n, m.Err)
		}
		if m.lastFrom != n-1 {
			t.Fatalf("n=%d close: fell back to lastFrom=%d, want %d", n, m.lastFrom, n-1)
		}
	}

	full := s.Run(nil, all, nil, 0, env)
	if full.Err != nil {
		t.Fatal(full.Err)
	}
	var incTrades int
	var sawL1, sawL2, sawS1 bool
	for _, tr := range full.Strategy.Trades {
		if tr.ExitBar >= 200 {
			incTrades++
		}
		switch tr.EntryID {
		case "L1":
			sawL1 = true
		case "L2":
			sawL2 = true
		case "S1":
			sawS1 = true
		}
	}
	if full.Strategy.TotalTrades < 2 || incTrades == 0 || !sawL1 || !sawL2 || !sawS1 {
		t.Fatalf("expected trades covering L1/L2/S1 during incremental window, got total=%d inc=%d L1=%v L2=%v S1=%v",
			full.Strategy.TotalTrades, incTrades, sawL1, sawL2, sawS1)
	}
	assertStrategyBitIdentical(t, "incremental live ticks", m.Strategy, full.Strategy)
	for j := range s.Plots {
		for i := range all {
			a, b := m.Plots[j][i], full.Plots[j][i]
			if math.Float64bits(a) != math.Float64bits(b) && !(math.IsNaN(a) && math.IsNaN(b)) {
				t.Fatalf("plot %d bar %d diverged: got=%v want=%v", j, i, a, b)
			}
		}
	}

	// Out-of-order from != savedAt falls back cleanly to bar 0 and still matches bit-for-bit.
	m = s.Run(m, all, nil, 50, env)
	if m.lastFrom != 0 {
		t.Fatalf("out-of-order from=50 should fall back to 0, got lastFrom=%d", m.lastFrom)
	}
	assertStrategyBitIdentical(t, "fallback rerun", m.Strategy, full.Strategy)
}

func TestStrategyPreservesExitForPendingEntryOnFlat(t *testing.T) {
	src := `//@version=5
strategy("Pending Entry Exit", overlay=true, initial_capital=10000, default_qty_type=strategy.fixed, default_qty_value=1, pyramiding=2)
if bar_index == 0
    strategy.entry("L1", strategy.long)
    strategy.exit("X1", from_entry="L1", limit=105)
if bar_index == 1
    strategy.entry("L2", strategy.long, limit=95)
    strategy.exit("X2", from_entry="L2", limit=110)
`
	s, err := Compile(src)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	bars := []market.Bar{
		{T: 0, O: 100, H: 101, L: 99, C: 100},    // bar 0: queues L1 + X1
		{T: 60, O: 100, H: 102, L: 99, C: 101},   // bar 1: fills L1 @100; queues limit L2@95 + X2@110
		{T: 120, O: 101, H: 106, L: 100, C: 105}, // bar 2: X1 fills @105 (flat!), L2 still pending, X2 must survive
		{T: 180, O: 98, H: 99, L: 94, C: 96},     // bar 3: L2 limit fills @95
		{T: 240, O: 96, H: 112, L: 96, C: 111},   // bar 4: X2 fills @110
	}
	m := s.Run(nil, bars, nil, 0, Env{})
	if m.Err != nil {
		t.Fatalf("run: %v", m.Err)
	}
	if len(m.Strategy.Trades) != 2 {
		t.Fatalf("trades = %d, want 2 (L1->X1 and L2->X2): %+v", len(m.Strategy.Trades), m.Strategy.Trades)
	}
	if tr := m.Strategy.Trades[1]; tr.EntryID != "L2" || tr.ExitID != "X2" || tr.Exit != 110 {
		t.Fatalf("second trade = %+v, want EntryID=L2 ExitID=X2 Exit=110", tr)
	}
}
