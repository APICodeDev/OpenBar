package main

import (
	"image/color"
	"math"
	"testing"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
)

func findBounds(t *testing.T, tt *ui.Tester, label string) ui.Rect {
	t.Helper()
	r, ok := tt.Find(label)
	if !ok {
		t.Errorf("no visible bounds for %q", label)
	}
	return r
}

func containsBounds(outer, inner ui.Rect) bool {
	return inner.W > 0 && inner.H > 0 && inner.X >= outer.X && inner.Y >= outer.Y &&
		inner.X+inner.W <= outer.X+outer.W && inner.Y+inner.H <= outer.Y+outer.H
}

func TestTradingDialogsScrollAtSmallHeight(t *testing.T) {
	for _, name := range []string{"strategy", "replay"} {
		t.Run(name, func(t *testing.T) {
			a := testApp()
			a.bars = readmeBars(400, 3_600_000)
			panelLabel, tradeLabel, footerLabel := "策略回测", "跳转到第 1 笔交易", "参数设置"
			if name == "strategy" {
				kind, _ := kindOf("strat_ma_cross")
				a.addIndicator(kind)
				a.stratOpen = true
			} else {
				a.cutAt(300)
				a.replay.sim.market(1, 1, 12345, 1000)
				a.replay.sim.market(-1, 1, 13000, 2000)
				a.replay.sim.ReportOpen = true
				panelLabel, tradeLabel, footerLabel = "回放交易统计", a.commaPrice(a.symbol, 12345), "重置模拟账户"
			}
			tt := newTester(a, true)
			tt.Resize(1320, 472) // 440, and the strip of tabs above
			tt.Frame()
			tt.Frame()
			panel := findBounds(t, tt, panelLabel)
			footer := findBounds(t, tt, footerLabel)
			if panel.H > 424 || !containsBounds(panel, footer) {
				t.Errorf("footer %v is outside the 440px window's capped panel %v", footer, panel)
			}
			// As far as the first trade is below the pointer: the fonts set
			// how far that is, a few DIPs more on Windows than on macOS.
			below := findBounds(t, tt, tradeLabel)
			tt.Wheel(testPoint(panel.X+panel.W/2, panel.Y+140), 0, below.Y-(panel.Y+140), false, 0)
			tt.Advance(time.Second)
			if trade, ok := tt.Find(tradeLabel); !ok || !containsBounds(panel, trade) || trade.Y+trade.H > footer.Y {
				t.Errorf("wheel did not reveal the first trade above the footer: %v", trade)
			}
			if got, _ := tt.Find(footerLabel); got != footer {
				t.Errorf("footer moved from %v to %v while scrolling", footer, got)
			}
		})
	}
}

func TestStrategyTesterUI(t *testing.T) {
	a := testApp()
	a.bars = readmeBars(400, 3_600_000)
	a.set.DrawTools = false
	tt := newTester(a, true)
	k := paletteFor(true)

	// 1. Alt+B with no strategies opens clean empty state with one-click strategy buttons.
	press(tt, ui.Alt, ui.KeyB)
	if !a.stratOpen || !a.modalOpen() {
		t.Fatalf("Alt+B did not open Strategy Tester: stratOpen=%v modalOpen=%v", a.stratOpen, a.modalOpen())
	}
	for _, want := range []string{"策略回测", "当前图表还没有回测策略", "添加双均线交叉策略", "添加超级趋势策略"} {
		if !tt.HasText(want) {
			t.Errorf("empty Strategy Tester missing %q in %v", want, tt.Texts())
		}
	}
	// One-click add from empty state immediately adds the strategy and shows the report.
	click(t, tt, "添加双均线交叉策略")
	if len(a.indicators) != 1 || a.indicators[0].Kind != "strat_ma_cross" {
		t.Fatalf("empty state add failed: %+v", a.indicators)
	}
	if !tt.HasText("净利润") || !tt.HasText("成交明细") {
		t.Fatalf("Strategy Tester did not transition to report after one-click add: %v", tt.Texts())
	}
	click(t, tt, "关闭")
	if a.stratOpen || a.modalOpen() {
		t.Fatal("Strategy Tester stayed open after 关闭")
	}
	a.deleteIndicator(a.indicators[0].ID)
	tt.Frame()
	tt.Frame()

	// 2. Add "双均线交叉策略" via the "指标" dialog under the new "策略" category.
	click(t, tt, "指标")
	for _, want := range []string{"策略", "双均线交叉策略", "超级趋势策略"} {
		if !tt.HasText(want) {
			t.Errorf("Indicators dialog missing %q in %v", want, tt.Texts())
		}
	}
	click(t, tt, "添加 EMA Cross")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if len(a.indicators) != 1 || a.indicators[0].Kind != "strat_ma_cross" {
		t.Fatalf("expected strat_ma_cross on chart, got %+v", a.indicators)
	}
	ind := &a.indicators[0]
	s := a.seriesFor(ind)
	if s == nil || s.vm == nil || s.vm.Err != nil || s.vm.Strategy == nil {
		t.Fatalf("strategy did not execute cleanly: series=%+v", s)
	}
	res := s.vm.Strategy
	if res.TotalTrades < 2 || len(res.EquityCurve) != len(a.bars) {
		t.Fatalf("unexpected backtest output: trades=%d curve=%d bars=%d", res.TotalTrades, len(res.EquityCurve), len(a.bars))
	}

	// Verify chart canvas renders execution markers (green/red triangles & trade connectors) in the visible range.
	tt.MoveTo(testPoint(1319, 819))
	tt.Frame()
	tt.Frame()
	from, to := a.view.span(a.plotW, len(a.bars))
	visibleEntries := 0
	markerInk := 0
	for _, tr := range res.Trades {
		if tr.EntryBar >= from && tr.EntryBar <= to {
			visibleEntries++
			x := chartLeft(a) + a.view.x(tr.EntryBar, a.plotW, len(a.bars))
			var box ui.Rect
			var col mygostyle.Color
			if tr.Side > 0 {
				y := chartTop(a) + a.shown.y(a.bars[tr.EntryBar].L, a.axis)
				box = ui.Rect{X: x - 10, Y: y, W: 20, H: 20}
				col = k.up
			} else {
				y := chartTop(a) + a.shown.y(a.bars[tr.EntryBar].H, a.axis)
				box = ui.Rect{X: x - 10, Y: y - 20, W: 20, H: 20}
				col = k.down
			}
			markerInk += inkIn(tt, box, col)
		}
	}
	if visibleEntries == 0 {
		t.Fatalf("expected visible strategy entries in [%d..%d], trades=%+v", from, to, res.Trades)
	}
	if markerInk < 25 {
		t.Fatalf("expected visible strategy execution triangle pixels, found only %d across %d entries", markerInk, visibleEntries)
	}
	shot(t, tt, "strategy-chart-dark")

	// 3. Verify legend shows clickable backtest return pill and clicking it opens Strategy Tester modal.
	wantPill := lang.F("回测 %s (%d笔)", pctText(res.NetProfitPct, 1), res.TotalTrades)
	if !tt.HasText(wantPill) {
		t.Fatalf("legend missing backtest return pill %q in %v", wantPill, tt.Texts())
	}
	click(t, tt, "EMA Cross 策略回测")
	if !a.stratOpen || !a.modalOpen() {
		t.Fatal("clicking legend return pill did not open Strategy Tester")
	}

	// Verify all 8 KPI cards, equity curve canvas pixels, and trade rows.
	for _, want := range []string{"策略回测", "净利润", "胜率", "盈亏比", "最大回撤", "夏普比率", "总成交", "平均盈利", "平均亏损", "资金曲线与回撤", "成交明细", "回测区间", "最近30天", "最近60天", "最近180天", "最近1年", "开始日期", "结束日期", "时间", "方向", "信号", "开仓价", "平仓价", "收益率", "净盈亏", strategyTradeTime(res.Trades[0]), a.commaPrice(a.symbol, res.Trades[0].Entry)} {
		if !tt.HasText(want) {
			t.Errorf("Strategy Tester modal missing %q in %v", want, tt.Texts())
		}
	}
	panelR, ok := tt.Find("策略回测")
	if !ok {
		t.Fatal("could not find Strategy Tester panel")
	}
	curveCol := k.up
	if res.NetProfit < 0 {
		curveCol = k.down
	}
	curveArea := ui.Rect{X: panelR.X + 20, Y: panelR.Y + 230, W: panelR.W - 40, H: 185}
	curvePx := countPixels(tt.Image(), curveArea, func(p color.RGBA) bool { return near8(p, curveCol, 70) })
	if curvePx < 200 {
		t.Fatalf("expected colored equity curve in Strategy Tester, found only %d pixels in %+v", curvePx, curveArea)
	}
	// Presets resolve to dates from the newest loaded bar and can be switched.
	click(t, tt, "最近30天")
	tt.Frame()
	tt.Frame()
	if a.stratRange.Preset != "30d" || a.stratRange.From == "" || a.stratRange.To == "" {
		t.Fatalf("30-day preset not applied: %+v", a.stratRange)
	}
	click(t, tt, "最近1年")
	tt.Frame()
	tt.Frame()
	if a.stratRange.Preset != "1y" || a.stratRange.From == "" {
		t.Fatalf("1-year preset not applied: %+v", a.stratRange)
	}
	tt.MoveTo(testPoint(1319, 819))
	tt.Frame()
	tt.Frame()
	shot(t, tt, "strategy-tester-dark")

	// 4. Clicking a trade row jumps the chart view to that trade's EntryBar and closes the dialog.
	firstTrade := res.Trades[0]
	click(t, tt, "跳转到第 1 笔交易")
	if a.stratOpen {
		t.Fatal("clicking trade row did not close Strategy Tester")
	}
	centerBar := a.view.index(a.plotW/2, a.plotW, len(a.bars))
	if math.Abs(float64(centerBar)-float64(firstTrade.EntryBar)) > 2.5 {
		t.Fatalf("chart did not jump to trade #1 entry bar %d: centerBar=%.1f", firstTrade.EntryBar, centerBar)
	}

	// 5. Verify multi-strategy tab switching works.
	stKind, _ := kindOf("strat_supertrend")
	a.addIndicator(stKind)
	tt.Frame()
	tt.Frame()
	press(tt, ui.Alt, ui.KeyB)
	if !a.stratOpen {
		t.Fatal("Alt+B failed with multiple strategies")
	}
	click(t, tt, "超级趋势策略")
	if a.stratID != a.indicators[1].ID {
		t.Fatalf("tab click did not switch to SuperTrend strategy: stratID=%d want=%d", a.stratID, a.indicators[1].ID)
	}
	click(t, tt, "关闭")

	// 6. Verify English mode renders zero Chinese across empty state, chart pill, and Strategy Tester modal.
	lang.Set("en")
	t.Cleanup(func() { lang.Set("") })
	aEn := testApp()
	aEn.bars = readmeBars(400, 3_600_000)
	aEn.set.DrawTools = false
	ttEn := newTester(aEn, false)
	noChinese := func(where string) {
		t.Helper()
		ttEn.Frame()
		ttEn.Frame()
		for _, txt := range ttEn.Texts() {
			if han(txt) {
				t.Errorf("English %s showed Chinese: %q", where, txt)
			}
		}
	}
	press(ttEn, ui.Alt, ui.KeyB)
	noChinese("empty strategy tester")
	click(t, ttEn, "Add EMA Cross strategy")
	noChinese("populated strategy tester")
	ttEn.MoveTo(testPoint(1319, 819))
	ttEn.Frame()
	ttEn.Frame()
	shot(t, ttEn, "strategy-tester-light-en")
	click(t, ttEn, "Close")
	noChinese("chart with strategy legend pill")
	ttEn.MoveTo(testPoint(1319, 819))
	ttEn.Frame()
	ttEn.Frame()
	shot(t, ttEn, "strategy-chart-light-en")
}

func TestStrategySuperTrendEndToEnd(t *testing.T) {
	a := testApp()
	a.bars = readmeBars(400, 3_600_000)
	a.set.DrawTools = false
	tt := newTester(a, true)
	k := paletteFor(true)

	// 1. Add "超级趋势策略" from the empty Strategy Tester modal.
	press(tt, ui.Alt, ui.KeyB)
	if !a.stratOpen {
		t.Fatal("Alt+B did not open Strategy Tester")
	}
	click(t, tt, "添加超级趋势策略")
	if len(a.indicators) != 1 || a.indicators[0].Kind != "strat_supertrend" {
		t.Fatalf("expected strat_supertrend on chart, got %+v", a.indicators)
	}
	ind := &a.indicators[0]
	s := a.seriesFor(ind)
	if s == nil || s.vm == nil || s.vm.Err != nil || s.vm.Strategy == nil {
		t.Fatalf("SuperTrend strategy did not execute cleanly: series=%+v", s)
	}
	res := s.vm.Strategy
	if res.TotalTrades < 2 || len(res.EquityCurve) != len(a.bars) {
		t.Fatalf("expected non-zero SuperTrend trades across reversals: trades=%d curve=%d bars=%d", res.TotalTrades, len(res.EquityCurve), len(a.bars))
	}

	// 2. Verify Strategy Tester modal renders KPI cards, equity curve pixels, and SuperTrend trade rows.
	firstTrade := res.Trades[0]
	for _, want := range []string{
		"策略回测", "净利润", "胜率", "盈亏比", "最大回撤", "夏普比率", "总成交", "平均盈利", "平均亏损",
		"资金曲线与回撤", "成交明细",
		strategySignalText(firstTrade),
		a.commaPrice(a.symbol, firstTrade.Entry),
		a.commaPrice(a.symbol, firstTrade.Exit),
	} {
		if !tt.HasText(want) {
			t.Errorf("SuperTrend Strategy Tester missing %q in %v", want, tt.Texts())
		}
	}
	panelR, ok := tt.Find("策略回测")
	if !ok {
		t.Fatal("could not find Strategy Tester panel")
	}
	curveCol := k.up
	if res.NetProfit < 0 {
		curveCol = k.down
	}
	curveArea := ui.Rect{X: panelR.X + 20, Y: panelR.Y + 230, W: panelR.W - 40, H: 185}
	if px := countPixels(tt.Image(), curveArea, func(p color.RGBA) bool { return near8(p, curveCol, 70) }); px < 200 {
		t.Fatalf("expected colored equity curve for SuperTrend, found only %d pixels", px)
	}

	// 3. Click first trade row to jump the chart to its EntryBar and close the modal.
	click(t, tt, "跳转到第 1 笔交易")
	if a.stratOpen {
		t.Fatal("clicking SuperTrend trade row did not close Strategy Tester")
	}
	centerBar := a.view.index(a.plotW/2, a.plotW, len(a.bars))
	if math.Abs(float64(centerBar)-float64(firstTrade.EntryBar)) > 2.5 {
		t.Fatalf("chart did not jump to SuperTrend trade #1 entry bar %d: centerBar=%.1f", firstTrade.EntryBar, centerBar)
	}

	// 4. Verify chart legend displays the SuperTrend backtest return pill.
	wantPill := lang.F("回测 %s (%d笔)", pctText(res.NetProfitPct, 1), res.TotalTrades)
	if !tt.HasText(wantPill) {
		t.Fatalf("legend missing SuperTrend backtest pill %q in %v", wantPill, tt.Texts())
	}
}

// The report's date filter reruns the strategy on a subset of bars instead of
// merely hiding rows, so KPIs, the equity curve and the trade list agree.
func TestStrategyRangeRerunsBacktest(t *testing.T) {
	a := testApp()
	a.bars = fakeBars(500, 86_400_000) // 500 daily bars
	a.interval = "1d"
	kind, _ := kindOf("strat_ma_cross")
	a.addIndicator(kind)
	entries := a.strategyEntries()
	if len(entries) == 0 {
		t.Fatal("no strategy entry")
	}
	e := entries[0]
	a.stratRange = strategyRangeState{}

	from, to, ok := a.strategyRangeBounds(a.bars)
	if !ok || a.stratRange.Preset != "1y" {
		t.Fatalf("default range = %+v ok=%v", a.stratRange, ok)
	}
	year := a.strategyRangedResult(e, from, to)

	a.stratRange.Preset = "30d"
	a.stratRange.From, a.stratRange.To = "", ""
	a.stratRange.seenFrom, a.stratRange.seenTo = "", ""
	from, to, ok = a.strategyRangeBounds(a.bars)
	if !ok {
		t.Fatal("30-day range did not resolve")
	}
	month := a.strategyRangedResult(e, from, to)
	if year == nil || month == nil {
		t.Fatalf("missing ranged results: year=%+v month=%+v", year, month)
	}
	if month.TotalTrades >= year.TotalTrades || len(month.EquityCurve) >= len(year.EquityCurve) {
		t.Fatalf("30-day range did not narrow the backtest: month=%d/%d year=%d/%d",
			month.TotalTrades, len(month.EquityCurve), year.TotalTrades, len(year.EquityCurve))
	}

	a.stratRange.Preset, a.stratRange.From, a.stratRange.To = "custom", "bad-date", "2026-01-01"
	if _, _, ok := a.strategyRangeBounds(a.bars); ok {
		t.Fatal("invalid custom dates were accepted")
	}
}

// A typed date means the local day the trade table shows, not the UTC one:
// in UTC+8, 2026-12-01 starts at 16:00 UTC the day before.
func TestStrategyRangeUsesLocalDays(t *testing.T) {
	a := testApp()
	a.stratRange = strategyRangeState{Preset: "custom", From: "2026-12-01", To: "2026-12-01"}
	from, to, ok := a.strategyRangeIn(a.bars, time.FixedZone("UTC+8", 8*3600))
	if !ok {
		t.Fatalf("custom range refused: %q", a.stratRange.invalid)
	}
	start := time.Date(2026, 11, 30, 16, 0, 0, 0, time.UTC)
	if !from.Equal(start) || !to.Equal(start.Add(24*time.Hour-time.Millisecond)) {
		t.Fatalf("range = %v .. %v, want the local day from %v", from.UTC(), to.UTC(), start)
	}
}

// The backtest window's picker lists every strategy even when the chart is
// empty; choosing one adds it, reruns the report and can apply it to live.
func TestStrategyPickerBacktestAndApply(t *testing.T) {
	a := testApp()
	a.bars = readmeBars(400, 3_600_000)
	a.stratOpen = true
	tt := newTester(a, true)
	if !tt.HasText("选择策略回测") {
		t.Fatalf("backtest picker missing: %v", tt.Texts())
	}
	click(t, tt, "选择策略回测")
	for _, want := range []string{"添加 · 双均线交叉策略", "添加 · 超级趋势策略", "添加 · 趋势跟踪策略"} {
		if !tt.HasText(want) {
			t.Fatalf("strategy menu missing %q: %v", want, tt.Texts())
		}
	}
	shot(t, tt, "backtest-strategy-picker")
	click(t, tt, "添加 · 趋势跟踪策略")
	if len(a.indicators) != 1 || a.indicators[0].Kind != "strat_trend" {
		t.Fatalf("picked strategy not added: %+v", a.indicators)
	}
	if a.stratID != a.indicators[0].ID {
		t.Fatalf("report bound ind=%d, want %d", a.stratID, a.indicators[0].ID)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("净利润") || !tt.HasText("成交明细") {
		t.Fatalf("new strategy did not rerun the backtest: %v", tt.Texts())
	}
	click(t, tt, "应用到实盘")
	if !a.autoState().Dialog || a.set.AutoTrade.IndID != a.indicators[0].ID {
		t.Fatalf("apply to live bound ind=%d dialog=%v", a.set.AutoTrade.IndID, a.autoState().Dialog)
	}
}

// Switching strategies from the report reruns with the new script.
func TestStrategyPickerSwitchBacktest(t *testing.T) {
	a := testApp()
	a.bars = readmeBars(400, 3_600_000)
	a.addIndicator(kindOfMust(t, "strat_ma_cross"))
	a.addIndicator(kindOfMust(t, "strat_supertrend"))
	a.stratID, a.stratOpen = a.indicators[1].ID, true
	tt := newTester(a, true)
	click(t, tt, "选择策略回测")
	// Already added strategies are listed by name, not as "添加 · …".
	for _, want := range []string{"双均线交叉策略", "超级趋势策略"} {
		if !tt.HasText(want) {
			t.Fatalf("menu missing chart strategy %q: %v", want, tt.Texts())
		}
	}
	click(t, tt, "双均线交叉策略")
	if a.stratID != a.indicators[0].ID {
		t.Fatalf("report did not switch: ind=%d, want %d", a.stratID, a.indicators[0].ID)
	}
	if len(a.indicators) != 2 {
		t.Fatalf("switching added a duplicate: %+v", a.indicators)
	}
}
