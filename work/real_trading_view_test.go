package main

import (
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	mygostyle "github.com/egoist/mygo/style"

	"candle/trading"
)

// The live bar mirrors the paper bar: one lane with the PnL pill, order type,
// size, 买入 / 卖出, the open position's controls, and the close button.
func TestRealTradingBarLayout(t *testing.T) {
	a := testApp()
	a.set.DrawTools = false
	s := &a.realTrade
	s.On = true
	s.Symbol = "BTCUSDT"
	s.Chart = "BTCUSDT"
	s.Config = trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}
	s.Kind = "market"
	s.Amount = "0.001"
	s.MarginMode = "cross"
	s.PositionSide = "long"
	s.Updated = time.Now()
	s.Balances = []trading.Balance{{Asset: "USDT", Total: "1000.00", Free: "900.00"}}

	tt := newTester(a, true)
	fits := func(w int) {
		t.Helper()
		tt.Resize(float32(w), 820)
		tt.Frame()
		tt.Frame()
		bar, ok := tt.Find("真实交易工具栏")
		if !ok {
			t.Fatalf("%dpx: no live bar in %v", w, tt.Texts())
		}
		if bar.X < a.bounds.X-1 || bar.X+bar.W > a.bounds.X+a.plotW+1 {
			t.Fatalf("%dpx: bar %+v over plot %.0f..%.0f", w, bar, a.bounds.X, a.bounds.X+a.plotW)
		}
	}
	fits(1320)
	// The bar is compact: only the control lane plus one merged status/message
	// line, so its total height stays well below the old three-line layout.
	bar, _ := tt.Find("真实交易工具栏")
	if bar.H > 72 {
		t.Fatalf("bar height = %.0f, want a compact two-line bar (<= 72)", bar.H)
	}
	if !tt.HasText("真实交易统计") {
		t.Fatalf("no PnL/统计 pill in %v", tt.Texts())
	}
	if !tt.HasText("固定数量") {
		t.Fatalf("no fixed-size control in %v", tt.Texts())
	}
	if !tt.HasText("账户杠杆") || !tt.HasText("下单数量：固定数量或可用资金百分比") {
		t.Fatalf("no leverage / size-mode control in %v", tt.Texts())
	}
	if !tt.HasText("买入") || !tt.HasText("卖出") {
		t.Fatalf("no 买入 / 卖出 in %v", tt.Texts())
	}
	fits(900)

	// The pill opens 真实交易统计.
	click(t, tt, "真实交易统计")
	if !s.ReportOpen {
		t.Fatal("statistics did not open")
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("真实交易统计") {
		t.Fatalf("report not rendered: %v", tt.Texts())
	}
}

// The clipped right-side status must reveal its full text in a tooltip above
// the live bar when the pointer rests on it.
func TestRealTradingBarHintTooltipShowsFullMessage(t *testing.T) {
	a := testApp()
	a.set.DrawTools = false
	s := &a.realTrade
	s.On = true
	s.Symbol, s.Chart = "BTCUSDT", "BTCUSDT"
	s.Config = trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}
	s.Kind, s.Amount = "market", "0.001"
	s.Updated = time.Now()
	s.Balances = []trading.Balance{{Asset: "USDT", Total: "1000.00", Free: "900.00"}}
	s.Message = "下单失败：币安 API 返回 400，订单数量小于最小名义价值 5 USDT，请调整数量后重试"

	tt := newTester(a, true)
	tt.Resize(1320, 820)
	tt.Frame()
	tt.Frame()
	r, ok := tt.Find(s.Message)
	if !ok {
		t.Fatalf("no status hint in %v", tt.Texts())
	}
	count := func() int {
		n := 0
		for _, text := range tt.Texts() {
			if text == s.Message {
				n++
			}
		}
		return n
	}
	before := count()
	if before != 1 {
		t.Fatalf("status hint appears %d times before hover, want 1: %v", before, tt.Texts())
	}

	tt.MoveTo(testPoint(r.X+r.W/2, r.Y+r.H/2))
	tt.Frame()
	tt.Advance(700 * time.Millisecond)
	tt.Frame()
	if after := count(); after < before+1 {
		t.Fatalf("hover did not show the full message tooltip (%d -> %d): %v", before, after, tt.Texts())
	}
	shot(t, tt, "real-bar-status-tooltip")
}

// When the position sits on another symbol than the chart, the order controls
// still stay: the account's symbol is independent of the chart, and hiding the
// form (or its 止盈止损 entry) took away the #46 fix from upstream/main. Only
// a compact 切过去 is added; percent sizing never uses the chart's price.
func TestRealTradingBarPositionOnOtherSymbolKeepsOrderControls(t *testing.T) {
	a := testApp()
	a.set.DrawTools = false
	s := &a.realTrade
	s.On = true
	// Position is on BTC while the active chart is a different symbol.
	s.Symbol, s.Chart = "BTCUSDT", "BTCUSDT"
	a.symbol = "ETHUSDT"
	s.Config = trading.Config{Exchange: trading.Binance, Market: trading.Spot}
	s.Kind, s.Amount = "market", "0.001"
	s.Updated = time.Now()
	s.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "900"}}
	s.Positions = []trading.Position{{Symbol: "BTCUSDT", Side: "long", Amount: "0.001", EntryPrice: "80000", UnrealizedPnL: "0.5"}}

	if a.realHere() {
		t.Fatal("test setup: expected chart symbol to differ from position symbol")
	}
	tt := newTester(a, true)
	tt.Resize(1320, 820)
	tt.Frame()
	tt.Frame()
	for _, want := range []string{"账户杠杆 / 切换默认 API 账户", "下单数量：固定数量或可用资金百分比", "买入", "卖出", "设置下单止盈止损或修改持仓保护", "隐藏提示", "平仓", "切过去"} {
		if !tt.HasText(want) {
			t.Fatalf("missing %q with position on another symbol: %v", want, tt.Texts())
		}
	}
	if tt.HasText("持仓在 BTCUSDT") {
		t.Fatalf("the cross-symbol position text should be gone: %v", tt.Texts())
	}
	shot(t, tt, "real-bar-position-other-symbol")
}

// The reported case: an ETH chart at 3000, a BTC account at 100000. Percent
// sizing must use the account's mark price, never the ETH chart's 3000 (which
// would size about 30× too large). The order controls stay visible; only the
// price source changes.
func TestRealOrderAmountIgnoresOtherChartPrice(t *testing.T) {
	a := testApp()
	a.set.DrawTools = false
	a.symbol = "ETHUSDT"
	a.bars[len(a.bars)-1].C = 3000
	s := &a.realTrade
	s.On = true
	s.Symbol, s.Chart = "BTCUSDT", "BTCUSDT"
	s.Config = trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}
	s.Kind, s.MarginMode, s.SizeMode, s.SizePct = "market", "cross", "percent", 0.1
	s.Updated = time.Now()
	s.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "900"}}
	s.Positions = []trading.Position{{Symbol: "BTCUSDT", Side: "long", Amount: "1", Leverage: "10", MarkPrice: "100000"}}

	if px, ok := a.livePrice(); !ok || math.Abs(px-3000) > 1e-9 {
		t.Fatalf("test setup: chart price = %v, %v", px, ok)
	}
	if a.realSymbolHere() {
		t.Fatal("the ETH chart must not be treated as the BTC account symbol")
	}
	// 900 * 0.1 * 10 / 100000, not the ETH chart's 3000.
	amt, _ := a.realOrderAmount("buy", "")
	if got := realValue(amt); got < 0.0089 || got > 0.0091 {
		t.Fatalf("cross-symbol amount = %v (%q), want ~0.009 from BTC mark price", got, amt)
	}
	tt := newTester(a, true)
	tt.Resize(1320, 820)
	tt.Frame()
	tt.Frame()
	for _, want := range []string{"买入", "卖出", "下单数量：固定数量或可用资金百分比"} {
		if !tt.HasText(want) {
			t.Fatalf("order controls must stay on another symbol, missing %q: %v", want, tt.Texts())
		}
	}
	if tt.HasText("0.300") || tt.HasText("约 900 USDT") {
		t.Fatalf("ETH chart price leaked into the BTC sizing: %v", tt.Texts())
	}
}

// With an open position the lane adds 平仓; 止盈止损 stays the single control
// after 买入 / 卖出, which already edits this position's protection.
func TestRealTradingBarWithPosition(t *testing.T) {
	a := testApp()
	a.set.DrawTools = false
	s := &a.realTrade
	s.On = true
	s.Symbol = "BTCUSDT"
	s.Chart = "BTCUSDT"
	s.Config = trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}
	s.Kind = "market"
	s.Amount = "0.001"
	s.MarginMode = "cross"
	s.PositionSide = "long"
	s.Updated = time.Now()
	s.Balances = []trading.Balance{{Asset: "USDT", Total: "1000.00", Free: "900.00"}}
	s.Positions = []trading.Position{{Symbol: "BTCUSDT", Side: "long", Amount: "0.001", EntryPrice: "80000", MarkPrice: "80500", UnrealizedPnL: "0.5", MarginMode: "cross", PositionSide: "long"}}

	tt := newTester(a, true)
	tt.Resize(1320, 820)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("平仓") {
		t.Fatalf("no 平仓 control in %v", tt.Texts())
	}
	if !tt.HasText("设置下单止盈止损或修改持仓保护") {
		t.Fatalf("no 止盈止损 control in %v", tt.Texts())
	}
	if tt.HasText("给真实持仓设止损和止盈") {
		t.Fatalf("duplicate 止盈止损 control next to 平仓: %v", tt.Texts())
	}

	// The chart tag shows the live PnL of the open position.
}

// On a perpetual chart the exchange spells the symbol differently
// (BTC-USDT-SWAP at OKX); an open position there is still this chart's, so
// the bar keeps its order controls instead of offering to switch away.
func TestRealTradingBarPerpetualPositionIsHere(t *testing.T) {
	a := testApp()
	a.open("BTCUSDT.P", "1h")
	a.loading, a.bars = false, fakeBars(600, 3_600_000)
	a.set.DrawTools = false
	s := &a.realTrade
	s.On = true
	s.Symbol, s.Chart = "BTC-USDT-SWAP", "BTCUSDT.P"
	s.Config = trading.Config{Exchange: trading.OKX, Market: trading.Perpetual}
	s.Kind, s.Amount, s.MarginMode = "market", "1", "cross"
	s.Updated = time.Now()
	s.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "900"}}
	s.Positions = []trading.Position{{Symbol: "BTC-USDT-SWAP", Side: "long", Amount: "1", EntryPrice: "80000", MarkPrice: "80500", MarginMode: "cross", PositionSide: "net"}}
	tt := newTester(a, true)
	if !tt.HasText("买入") || tt.HasText("切过去") {
		t.Fatalf("perpetual position hid the order controls: %v", tt.Texts())
	}
}

// The eye toggle after 止盈止损 hides the chart's order/PnL pills, keeps the
// price lines, and can bring the pills back.
func TestRealTagsToggleHidesChartPills(t *testing.T) {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	a.set.DrawTools = false
	a.trading.Profiles = []trading.Config{{
		ID: "test", Name: "test", Default: true,
		Exchange: trading.Binance, Market: trading.Spot,
		APIKey: "key", Secret: "secret",
	}}
	a.toggleRealTrading()
	s := &a.realTrade
	s.Symbol, s.Chart = "BTCUSDT", "BTCUSDT"
	s.Kind, s.Amount = "market", "0.001"
	s.MarginMode, s.PositionSide = "cross", "long"
	s.Updated = time.Now()
	s.Balances = []trading.Balance{{Asset: "USDT", Total: "1000.00", Free: "900.00"}}
	s.Positions = []trading.Position{{Symbol: "BTCUSDT", Side: "long", Amount: "0.001", EntryPrice: "80000", MarkPrice: "80500", UnrealizedPnL: "0.5", MarginMode: "cross", PositionSide: "long"}}

	tt := newTester(a, true)
	tt.Resize(1320, 820)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("隐藏提示") {
		t.Fatalf("no 隐藏提示 button after 止盈止损: %v", tt.Texts())
	}
	if !tt.HasText("多 80,000.00") {
		t.Fatalf("chart PnL pill missing before hiding: %v", tt.Texts())
	}
	if r := findBounds(t, tt, "多 80,000.00"); r.X > 200 {
		t.Fatalf("chart PnL pill is not on the left: x=%.0f w=%.0f", r.X, r.W)
	}
	shot(t, tt, "real-chart-tags-visible")

	click(t, tt, "隐藏提示")
	if !a.set.RealTagsHidden {
		t.Fatal("hide did not persist")
	}
	if tt.HasText("多 80,000.00") {
		t.Fatalf("chart PnL pill still visible after hiding: %v", tt.Texts())
	}
	if !tt.HasText("显示提示") {
		t.Fatalf("toggle did not switch to 显示提示: %v", tt.Texts())
	}
	if got := loadSettings(a.file); !got.RealTagsHidden {
		t.Fatal("hidden state not saved")
	}
	shot(t, tt, "real-chart-tags-hidden")

	click(t, tt, "显示提示")
	if a.set.RealTagsHidden {
		t.Fatal("show did not restore the pills")
	}
	if !tt.HasText("多 80,000.00") {
		t.Fatalf("chart PnL pill missing after showing: %v", tt.Texts())
	}
}

// The live bar's leverage/account button lists saved API accounts. Picking
// one makes it the default, rebinds the live bar and refreshes its data.
func TestRealAccountSwitchFromToolbar(t *testing.T) {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	first := trading.Config{ID: "acct-a", Name: "账户A", Default: true, Exchange: trading.Binance, Market: trading.Spot, APIKey: "key-a", Secret: "secret-a"}
	second := trading.Config{ID: "acct-b", Name: "账户B", Exchange: trading.Binance, Market: trading.Spot, APIKey: "key-b", Secret: "secret-b"}
	a.trading.Profiles = []trading.Config{first, second}
	a.trading.Config = first
	a.toggleRealTrading()
	if !a.realTrade.On {
		t.Fatalf("live trading did not start: %q", a.realTrade.Message)
	}
	// Stale data from the old account must be dropped by the rebind.
	s := &a.realTrade
	s.Balances = []trading.Balance{{Asset: "USDT", Total: "1000"}}
	s.Orders = []trading.Order{{ID: "old"}}
	s.AccountLeverages = []trading.LeverageSetting{{Symbol: "BTCUSDT", Value: 10}}

	tt := newTester(a, true)
	tt.Resize(1320, 820)
	tt.Frame()
	tt.Frame()
	click(t, tt, "账户杠杆 / 切换默认 API 账户")
	target := tradingProfileLabel(second)
	if !tt.HasText(target) {
		t.Fatalf("account menu missing %q: %v", target, tt.Texts())
	}
	shot(t, tt, "real-account-switch-menu")

	click(t, tt, target)
	if a.trading.Config.ID != second.ID {
		t.Fatalf("default account = %q, want %q", a.trading.Config.ID, second.ID)
	}
	if !a.trading.Profiles[1].Default || a.trading.Profiles[0].Default {
		t.Fatalf("saved defaults = %+v", a.trading.Profiles)
	}
	if s.Config.ID != second.ID || s.identity.Config.ID != second.ID {
		t.Fatalf("live bar still bound to %q: %+v", s.Config.ID, s.identity)
	}
	if len(s.Balances) != 0 || len(s.Orders) != 0 || len(s.AccountLeverages) != 0 || len(s.History) != 0 {
		t.Fatalf("old account data not cleared: balances=%+v orders=%+v", s.Balances, s.Orders)
	}
	if !strings.Contains(s.Message, "账户B") {
		t.Fatalf("switch message = %q", s.Message)
	}
	saved, err := trading.LoadConfigs(a.tradingPath())
	if err != nil || len(saved) != 2 || !saved[1].Default || saved[0].Default {
		t.Fatalf("persisted defaults = %+v, err %v", saved, err)
	}
	shot(t, tt, "real-account-switched")
}

// The live bar shows exchange leverage and lets the size switch between a
// fixed quantity and a share of available funds, like the paper bar.
func TestRealTradingBarLeverageAndSizeMode(t *testing.T) {
	a := testApp()
	a.set.DrawTools = false
	s := &a.realTrade
	s.On = true
	s.Symbol, s.Chart = "BTCUSDT", "BTCUSDT"
	s.Config = trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}
	s.Kind, s.MarginMode, s.PositionSide = "market", "cross", "long"
	s.SizeMode, s.SizePct, s.Amount = "fixed", 1, "0.001"
	s.Updated = time.Now()
	s.Balances = []trading.Balance{{Asset: "USDT", Total: "1000.00", Free: "900.00"}}
	s.Positions = []trading.Position{{Symbol: "BTCUSDT", Side: "long", Amount: "0.001", EntryPrice: "80000", MarkPrice: "80500", Leverage: "10"}}

	tt := newTester(a, true)
	tt.Resize(1320, 820)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("10x") {
		t.Fatalf("no exchange leverage in %v", tt.Texts())
	}
	click(t, tt, "下单数量：固定数量或可用资金百分比")
	tt.Frame()
	tt.Frame()
	if !tt.HasText("25%") || !tt.HasText("50%") || !tt.HasText("80%") {
		t.Fatalf("no percentage choices in %v", tt.Texts())
	}
	click(t, tt, "80%")
	tt.Frame()
	tt.Frame()
	if s.SizeMode != "percent" || s.SizePct != 0.8 {
		t.Fatalf("size mode = %s pct = %v", s.SizeMode, s.SizePct)
	}
	if !tt.HasText("80%") {
		t.Fatalf("percent not shown after choosing in %v", tt.Texts())
	}
}

// Opening real trading starts in percentage mode at 50% of available funds.
func TestRealTradingDefaultsToPercent50(t *testing.T) {
	a := testApp()
	a.trading.Profiles = []trading.Config{{
		ID: "test", Name: "test", Default: true,
		Exchange: trading.Binance, Market: trading.Spot,
		APIKey: "key", Secret: "secret",
	}}
	a.toggleRealTrading()
	s := &a.realTrade
	if !s.On {
		t.Fatalf("real trading did not open: %q", s.Message)
	}
	if s.SizeMode != "percent" || s.SizePct != 0.5 {
		t.Fatalf("default size mode = %s pct = %v, want percent/0.5", s.SizeMode, s.SizePct)
	}
	tt := newTester(a, true)
	tt.Resize(1320, 820)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("50%") {
		t.Fatalf("toolbar does not show default 50%% in %v", tt.Texts())
	}
	click(t, tt, "50%")
	tt.Frame()
	tt.Frame()
	if !tt.HasText("80%") {
		t.Fatalf("80%% option missing in %v", tt.Texts())
	}
}

// The chart's 交易 shortcut lives at the end of the floating drawing bar,
// just after 空头盈亏比, and only reveals the live bar — it never closes it.
func TestChartTradeButtonOpensRealTradingBar(t *testing.T) {
	a := testApp()
	a.trading.Profiles = []trading.Config{{
		ID: "test", Name: "test", Default: true,
		Exchange: trading.Binance, Market: trading.Spot,
		APIKey: "key", Secret: "secret",
	}}
	tt := newTester(a, true)
	tt.Resize(1320, 820)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("交易") {
		t.Fatalf("no 交易 button on the chart bar: %v", tt.Texts())
	}
	shot(t, tt, "chart-trade-button")
	click(t, tt, "交易")
	if !a.realTrade.On {
		t.Fatalf("trade button did not open live trading: %q", a.realTrade.Message)
	}
	if _, ok := tt.Find("真实交易工具栏"); !ok {
		t.Fatalf("live toolbar not shown: %v", tt.Texts())
	}
	click(t, tt, "交易")
	if !a.realTrade.On {
		t.Fatal("second click closed the live trading bar")
	}
}

// A profitable short keeps its entry price visible on the red side pill.
func TestRealPositionTagShortProfit(t *testing.T) {
	a := testApp()
	a.set.DrawTools = false
	a.trading.Profiles = []trading.Config{{
		ID: "test", Name: "test", Default: true,
		Exchange: trading.Binance, Market: trading.Spot,
		APIKey: "key", Secret: "secret",
	}}
	a.toggleRealTrading()
	s := &a.realTrade
	s.MarginMode, s.PositionSide = "cross", "short"
	s.Updated = time.Now()
	s.Balances = []trading.Balance{{Asset: "USDT", Total: "1000.00", Free: "900.00"}}
	s.Positions = []trading.Position{{Symbol: "BTCUSDT", Side: "short", Amount: "0.001", EntryPrice: "80000", MarkPrice: "79000", UnrealizedPnL: "10", Leverage: "10"}}

	tt := newTester(a, true)
	tt.Resize(1320, 820)
	tt.Frame()
	tt.Frame()
	shot(t, tt, "real-position-short-profit")
}

// The entry price on the chart pill must stay readable in every PnL state.
// A profitable short used to paint red text on the red side field.
func TestRealPositionEntryInkContrasts(t *testing.T) {
	k := paletteFor(false)
	cases := []struct {
		name, side, pnl string
		want            mygostyle.Color
	}{
		{"long profit", "long", "10", k.up},
		{"short profit", "short", "10", k.down},
		{"long loss", "long", "-10", k.down},
		{"short loss", "short", "-10", k.down},
	}
	for _, tc := range cases {
		tint, ink, _ := realPositionTint(trading.Position{Side: tc.side, UnrealizedPnL: tc.pnl}, k)
		if tint != tc.want {
			t.Fatalf("%s: tint %v want %v", tc.name, tint, tc.want)
		}
		if ink == tint || math.Abs(luma(ink)-luma(tint)) < 0.3 {
			t.Fatalf("%s: ink %v on tint %v lacks contrast", tc.name, ink, tint)
		}
	}
}

// Percent sizing uses available quote, leverage and price; fixed uses the input.
func TestRealOrderAmountModes(t *testing.T) {
	a := testApp()
	s := &a.realTrade
	s.Config = trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}
	s.Symbol = "BTCUSDT"
	s.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "900"}}
	s.Positions = []trading.Position{{Symbol: "BTCUSDT", Side: "long", Amount: "1", Leverage: "10"}}
	s.SizeMode, s.Amount = "fixed", "0.002"
	if amt, _ := a.realOrderAmount("buy", ""); amt != "0.002" {
		t.Fatalf("fixed amount = %q", amt)
	}
	s.SizeMode, s.SizePct = "percent", 0.1
	amt, note := a.realOrderAmount("buy", "1000")
	// 900 * 0.1 * 10 / 1000 = 0.9 base
	if realValue(amt) <= 0 || note == "" {
		t.Fatalf("percent amount = %q note = %q", amt, note)
	}
	if got := realValue(amt); got > 0.91 || got < 0.89 {
		t.Fatalf("percent amount = %v want ~0.9", got)
	}
}

// The statistics history is a table with a time column.
func TestRealReportHistoryHasTimeColumn(t *testing.T) {
	a := testApp()
	a.set.DrawTools = false
	s := &a.realTrade
	s.On = true
	s.Symbol, s.Chart = "BTCUSDT", "BTCUSDT"
	s.Config = trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}
	s.Updated = time.Now()
	s.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "900"}}
	s.History = []trading.Order{{ID: "o1", Symbol: "BTCUSDT", Side: "buy", Type: "market", Amount: "0.001", Filled: "0.001", Status: "filled", Time: "1733475845000"}}
	s.ReportOpen = true

	tt := newTester(a, true)
	tt.Resize(1320, 820)
	tt.Frame()
	tt.Frame()
	texts := tt.Texts()
	joined := strings.Join(texts, " ")
	if !strings.Contains(joined, "时间") || !strings.Contains(joined, "方向") || !strings.Contains(joined, "状态") {
		t.Fatalf("history table header missing in %v", texts)
	}
	if !strings.Contains(joined, "2024-12-06") && !strings.Contains(joined, "2026-") {
		t.Fatalf("history time missing in %v", texts)
	}
}

// The exchange rule book must match the verified contract specs. In particular
// the OKX face values that were previously wrong (BNB/AVAX/DOGE/TRX).
func TestRealOrderSpecBook(t *testing.T) {
	cases := []struct {
		ex        trading.Exchange
		symbol    string
		step      float64
		face      float64
		contracts bool
	}{
		{trading.Binance, "BTCUSDT", 0.001, 1, false},
		{trading.Binance, "XRPUSDT", 0.1, 1, false},
		{trading.OKX, "BTC-USDT-SWAP", 0.01, 0.01, true},
		{trading.OKX, "ETH-USDT-SWAP", 0.01, 0.1, true},
		{trading.OKX, "XRP-USDT-SWAP", 0.01, 100, true},
		{trading.OKX, "BNB-USDT-SWAP", 1, 0.01, true},
		{trading.OKX, "AVAX-USDT-SWAP", 0.1, 1, true},
		{trading.OKX, "DOGE-USDT-SWAP", 0.01, 1000, true},
		{trading.OKX, "TRX-USDT-SWAP", 0.01, 1000, true},
		{trading.Bitget, "BTCUSDT", 0.0001, 1, false},
		{trading.Bitget, "ETHUSDT", 0.01, 1, false},
		{trading.Bitget, "XRPUSDT", 1, 1, false},
	}
	for _, c := range cases {
		sp, ok := trading.OrderSpec(c.ex, c.symbol)
		if !ok {
			t.Fatalf("no spec for %s %s", c.ex, c.symbol)
		}
		if sp.Step != c.step || sp.Face != c.face || sp.Contracts != c.contracts {
			t.Errorf("%s %s = %+v, want step=%v face=%v contracts=%v", c.ex, c.symbol, sp, c.step, c.face, c.contracts)
		}
	}
}

// Percent sizing must land on the exchange's lot size, never on an arbitrary
// 6-decimal value, and must not exceed the funded notional (round down).
func TestRealOrderAmountPercentRounding(t *testing.T) {
	check := func(ex trading.Exchange, symbol, price, want string, free float64) {
		t.Helper()
		a := testApp()
		s := &a.realTrade
		s.Config = trading.Config{Exchange: ex, Market: trading.Perpetual}
		s.Symbol = symbol
		s.Balances = []trading.Balance{{Asset: "USDT", Free: strconv.FormatFloat(free, 'f', 2, 64)}}
		// Pin leverage to 1x so this test isolates lot-size / face-value rounding.
		s.AccountLeverages = []trading.LeverageSetting{{Symbol: symbol, Value: 1}}
		s.SizeMode, s.SizePct = "percent", 1
		got, note := a.realOrderAmount("buy", price)
		if got != want {
			t.Errorf("%s %s percent = %q want %q (note %q)", ex, symbol, got, want, note)
		}
	}
	// Binance XRP: step 0.1 -> 900/2 = 450, but use odd price so rounding matters.
	check(trading.Binance, "XRPUSDT", "2.0001", "449.9", 900)
	// Binance BTC: step 0.001.
	check(trading.Binance, "BTCUSDT", "1000.05", "0.899", 900)
	// Bitget BTC: step 0.0001.
	check(trading.Bitget, "BTCUSDT", "1000.05", "0.8999", 900)
	// Equity perpetuals: step 0.01 on both Binance and Bitget.
	check(trading.Binance, "QQQUSDT", "647", "1.39", 900)
	check(trading.Bitget, "SPYUSDT", "647", "1.39", 900)
	// Common coins: step differs by exchange (Binance SOL 0.01, Bitget 0.1).
	check(trading.Binance, "SOLUSDT", "180", "5.00", 900)
	check(trading.Bitget, "SOLUSDT", "180", "5.0", 900)
	check(trading.Binance, "BNBUSDT", "600", "1.50", 900)
	check(trading.Bitget, "BNBUSDT", "600", "1.50", 900)
	// OKX BTC: face 0.01, 900/1000/0.01 = 90 contracts, step 0.01.
	check(trading.OKX, "BTC-USDT-SWAP", "1000", "90.00", 900)
	// OKX XRP: face 100 -> 900/2/100 = 4.5 contracts (formatted at step 0.01).
	check(trading.OKX, "XRP-USDT-SWAP", "2", "4.50", 900)
	// OKX BNB: face 0.01, step 1 -> 900/600/0.01 = 150 contracts.
	check(trading.OKX, "BNB-USDT-SWAP", "600", "150", 900)
}

// A spot size rounds down at six decimals: rounding up asks for more quote
// than the account has and the exchange rejects it.
func TestRealOrderAmountSpotRoundsDown(t *testing.T) {
	a := testApp()
	s := &a.realTrade
	s.Config = trading.Config{Exchange: trading.Bitget, Market: trading.Spot}
	s.Symbol, s.QuantityUnit = "BTCUSDT", "quote"
	s.Balances = []trading.Balance{{Asset: "USDT", Free: "10.0000009"}}
	s.SizeMode, s.SizePct = "percent", 1
	if got, note := a.realOrderAmount("buy", ""); got != "10.000000" {
		t.Fatalf("spot quote amount = %q, want 10.000000 (note %q)", got, note)
	}
}

// A tiny percentage that funds less than the minimum notional must be refused
// rather than sent to the exchange and rejected there.
func TestRealOrderAmountPercentBelowMinimum(t *testing.T) {
	a := testApp()
	s := &a.realTrade
	s.Config = trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}
	s.Symbol = "BTCUSDT"
	s.Balances = []trading.Balance{{Asset: "USDT", Free: "100"}}
	// Pin leverage to 1x: 10 USDT notional is below the 50 USDT minimum.
	s.AccountLeverages = []trading.LeverageSetting{{Symbol: "BTCUSDT", Value: 1}}
	s.SizeMode, s.SizePct = "percent", 0.1 // 10 USDT notional < 50 min
	amt, note := a.realOrderAmount("buy", "1000")
	if amt != "" || note == "" {
		t.Fatalf("expected refusal, got amount=%q note=%q", amt, note)
	}
}

// Without a position the exchange's account leverage setting drives the
// percentage size; an actual position still takes precedence. Another
// symbol's leverage is never borrowed.
func TestRealLeverageFromAccountSetting(t *testing.T) {
	a := testApp()
	s := &a.realTrade
	s.Config = trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}
	s.Symbol = "BTCUSDT"
	s.MarginMode, s.PositionSide = "cross", "long"
	s.Balances = []trading.Balance{{Asset: "USDT", Free: "900"}}
	s.AccountLeverages = []trading.LeverageSetting{
		{Symbol: "BTCUSDT", MarginMode: "isolated", PositionSide: "long", Value: 5},
		{Symbol: "BTCUSDT", MarginMode: "cross", PositionSide: "long", Value: 10},
		{Symbol: "ETHUSDT", MarginMode: "cross", PositionSide: "net", Value: 3},
	}
	if got := a.realLeverage(); got != 10 {
		t.Fatalf("account leverage = %v want 10", got)
	}
	if src := a.realLeverageSource(); src != "来自交易所账户设置" {
		t.Fatalf("source = %q", src)
	}
	s.SizeMode, s.SizePct = "percent", 0.1
	amt, note := a.realOrderAmount("buy", "1000")
	if got := realValue(amt); got < 0.89 || got > 0.91 {
		t.Fatalf("percent amount = %v want ~0.9 (note %q)", got, note)
	}

	// An open position is authoritative even if the account setting differs.
	s.Positions = []trading.Position{{Symbol: "BTCUSDT", Leverage: "3", PositionSide: "long"}}
	if got := a.realLeverage(); got != 3 {
		t.Fatalf("position leverage = %v want 3", got)
	}
	if src := a.realLeverageSource(); src != "来自当前持仓" {
		t.Fatalf("source = %q", src)
	}

	// No setting for this symbol falls back to the default 10x, never another
	// symbol's multiple and never a silent 1x collapse.
	s.Positions = nil
	s.AccountLeverages = []trading.LeverageSetting{{Symbol: "ETHUSDT", MarginMode: "cross", Value: 3}}
	if got := a.realLeverage(); got != defaultRealLeverage {
		t.Fatalf("unrelated leverage = %v want %v", got, defaultRealLeverage)
	}
	if src := a.realLeverageSource(); src != "默认值" {
		t.Fatalf("fallback source = %q", src)
	}
	s.AccountLeverages = nil
	amt, _ = a.realOrderAmount("buy", "1000")
	if got := realValue(amt); got < 0.89 || got > 0.91 {
		t.Fatalf("default percent amount = %v want ~0.9 (10x)", got)
	}

	// Spot has no leverage, so the fallback does not apply there.
	s.Config.Market = trading.Spot
	if got := a.realLeverage(); got != 0 {
		t.Fatalf("spot leverage = %v want 0", got)
	}
}

// The quick stops control sits after 买入 / 卖出 and draws preset lines even
// before the entry order exists.
func TestRealQuickStopsAndChartPresets(t *testing.T) {
	a := testApp()
	a.set.DrawTools = false
	s := &a.realTrade
	s.On = true
	s.Symbol, s.Chart = "BTCUSDT", "BTCUSDT"
	s.Config = trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}
	s.Kind, s.MarginMode, s.PositionMode = "market", "cross", "hedge"
	s.Updated = time.Now()
	s.Balances = []trading.Balance{{Asset: "USDT", Free: "900"}}
	s.SL, s.TP = "78000", "82000"

	tt := newTester(a, true)
	tt.Resize(1320, 820)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("止盈止损已设") {
		t.Fatalf("no quick stops control in %v", tt.Texts())
	}
	click(t, tt, "设置下单止盈止损或修改持仓保护")
	if !tt.HasText("下单止盈止损") || !tt.HasText("清除预设") {
		t.Fatalf("quick stops menu did not open: %v", tt.Texts())
	}
	found := map[string]bool{}
	for _, lv := range realPresetLevels(s) {
		found[lv.Label] = true
	}
	if !found["预设止损"] || !found["预设止盈"] {
		t.Fatalf("preset chart lines = %v", found)
	}
	// Once a position exists the real protection orders own the lines.
	s.Positions = []trading.Position{{Symbol: "BTCUSDT", Side: "long", Amount: "0.001", EntryPrice: "80000"}}
	if got := realPresetLevels(s); len(got) != 0 {
		t.Fatalf("presets with a position = %+v", got)
	}
}

// Entry stops belong to the symbol they were set on. Switching charts must
// not carry another contract's price levels into the toolbar, and coming back
// must restore what was configured for that symbol.
func TestRealQuickStopsArePerSymbol(t *testing.T) {
	a := testApp()
	cfg := trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}
	btc := realIdentity{Config: cfg, Symbol: "BTCUSDT", Chart: "BTCUSDT"}
	eth := realIdentity{Config: cfg, Symbol: "ETHUSDT", Chart: "ETHUSDT"}
	s := &a.realTrade

	a.bindRealIdentity(btc)
	s.SL, s.TP = "78000", "82000"
	a.rememberRealStops()

	a.bindRealIdentity(eth)
	if s.SL != "" || s.TP != "" {
		t.Fatalf("ETH inherited BTC stops: sl=%q tp=%q", s.SL, s.TP)
	}
	s.SL, s.TP = "3100", "3400"
	a.rememberRealStops()

	a.bindRealIdentity(btc)
	if s.SL != "78000" || s.TP != "82000" {
		t.Fatalf("BTC stops after returning = %q / %q, want 78000 / 82000", s.SL, s.TP)
	}
	a.bindRealIdentity(eth)
	if s.SL != "3100" || s.TP != "3400" {
		t.Fatalf("ETH stops after returning = %q / %q, want 3100 / 3400", s.SL, s.TP)
	}

	// Another venue's same native symbol starts blank instead of borrowing
	// the levels set on Binance.
	bitget := realIdentity{Config: trading.Config{Exchange: trading.Bitget, Market: trading.Perpetual}, Symbol: "BTCUSDT", Chart: "BITGET:BTCUSDT.P"}
	a.bindRealIdentity(bitget)
	if s.SL != "" || s.TP != "" {
		t.Fatalf("Bitget BTC inherited Binance stops: sl=%q tp=%q", s.SL, s.TP)
	}

	// Clearing one symbol leaves the others intact.
	a.bindRealIdentity(btc)
	s.SL, s.TP = "", ""
	a.rememberRealStops()
	a.bindRealIdentity(eth)
	if s.SL != "3100" || s.TP != "3400" {
		t.Fatalf("clearing BTC changed ETH stops: %q / %q", s.SL, s.TP)
	}
}

func TestRealQuickStopsPersistPerSymbol(t *testing.T) {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	id := realIdentity{Config: trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}, Symbol: "BTCUSDT", Chart: "BTCUSDT"}

	a.bindRealIdentity(id)
	a.realTrade.SL, a.realTrade.TP = "78000", "82000"
	a.save()

	key := realStopScope(id)
	got := loadSettings(a.file).RealStopPresets[key]
	if got.SL != "78000" || got.TP != "82000" {
		t.Fatalf("saved stops for %q = %+v", key, got)
	}
}

func TestRealQuickSizesArePerSymbol(t *testing.T) {
	a := testApp()
	cfg := trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}
	btc := realIdentity{Config: cfg, Symbol: "BTCUSDT", Chart: "BTCUSDT"}
	eth := realIdentity{Config: cfg, Symbol: "ETHUSDT", Chart: "ETHUSDT"}
	s := &a.realTrade

	a.bindRealIdentity(btc)
	s.SizeMode, s.Amount, s.SizePct = "fixed", "0.01", 0.25
	a.rememberRealSize()

	a.bindRealIdentity(eth)
	if s.SizeMode != defaultRealSizeMode || s.Amount != "" || s.SizePct != defaultRealSizePct {
		t.Fatalf("ETH inherited BTC size: mode=%q amount=%q pct=%v", s.SizeMode, s.Amount, s.SizePct)
	}
	s.SizeMode, s.Amount, s.SizePct = "fixed", "5", 0.5
	a.rememberRealSize()

	a.bindRealIdentity(btc)
	if s.SizeMode != "fixed" || s.Amount != "0.01" {
		t.Fatalf("BTC size after returning = %q / %q / %v, want fixed / 0.01", s.SizeMode, s.Amount, s.SizePct)
	}
	a.bindRealIdentity(eth)
	if s.SizeMode != "fixed" || s.Amount != "5" {
		t.Fatalf("ETH size after returning = %q / %q / %v, want fixed / 5", s.SizeMode, s.Amount, s.SizePct)
	}

	// Another venue's same native symbol starts at the default instead of
	// borrowing the quantity configured on Binance.
	bitget := realIdentity{Config: trading.Config{Exchange: trading.Bitget, Market: trading.Perpetual}, Symbol: "BTCUSDT", Chart: "BITGET:BTCUSDT.P"}
	a.bindRealIdentity(bitget)
	if s.SizeMode != defaultRealSizeMode || s.Amount != "" || s.SizePct != defaultRealSizePct {
		t.Fatalf("Bitget BTC inherited Binance size: mode=%q amount=%q pct=%v", s.SizeMode, s.Amount, s.SizePct)
	}

	// Reverting one symbol to the default leaves the others intact.
	a.bindRealIdentity(btc)
	s.SizeMode, s.Amount, s.SizePct = "percent", "", 0.5
	a.rememberRealSize()
	a.bindRealIdentity(eth)
	if s.SizeMode != "fixed" || s.Amount != "5" {
		t.Fatalf("resetting BTC changed ETH size: %q / %q / %v", s.SizeMode, s.Amount, s.SizePct)
	}
}

func TestRealQuickSizesPersistPerSymbol(t *testing.T) {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	id := realIdentity{Config: trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}, Symbol: "BTCUSDT", Chart: "BTCUSDT"}

	a.bindRealIdentity(id)
	a.realTrade.SizeMode, a.realTrade.Amount, a.realTrade.SizePct = "fixed", "0.002", 0.8
	a.save()

	key := realStopScope(id)
	got := loadSettings(a.file).RealSizePresets[key]
	if got.SizeMode != "fixed" || got.Amount != "0.002" || got.SizePct != 0.8 {
		t.Fatalf("saved size for %q = %+v", key, got)
	}
}

func TestRealTradingRestoresSizeAfterRestart(t *testing.T) {
	a := testApp()
	a.trading.Profiles = []trading.Config{{
		ID: "test", Name: "test", Default: true,
		Exchange: trading.Binance, Market: trading.Spot,
		APIKey: "key", Secret: "secret",
	}}
	a.toggleRealTrading()
	if !a.realTrade.On {
		t.Fatalf("test setup: real trading did not open: %q", a.realTrade.Message)
	}
	a.realTrade.SizeMode, a.realTrade.Amount = "fixed", "0.002"
	a.stopRealTrading()
	a.toggleRealTrading()
	if a.realTrade.SizeMode != "fixed" || a.realTrade.Amount != "0.002" {
		t.Fatalf("size after restart = %q / %q, want fixed / 0.002", a.realTrade.SizeMode, a.realTrade.Amount)
	}
}

func TestRealHistorySortedNewestFirst(t *testing.T) {
	orders := []trading.Order{
		{ID: "old", Time: "1700000000000"},
		{ID: "undated", Time: "n/a"},
		{ID: "new", Time: "1700000001000"},
		{ID: "blank", Time: ""},
	}
	got := sortedRealHistoryDesc(orders)
	want := []string{"new", "old", "undated", "blank"}
	if len(got) != len(want) {
		t.Fatalf("sorted %d orders, want %d", len(got), len(want))
	}
	for i, id := range want {
		if got[i].ID != id {
			t.Fatalf("sorted order[%d] = %s, want %s: %+v", i, got[i].ID, id, got)
		}
	}
	if orders[0].ID != "old" || orders[1].ID != "undated" {
		t.Fatalf("sort mutated the caller's history: %+v", orders)
	}
}

func TestRealReportHasPerformanceStats(t *testing.T) {
	a := testApp()
	s := &a.realTrade
	s.On = true
	s.ReportOpen = true
	s.Symbol, s.Chart = "BTCUSDT", "BTCUSDT"
	s.Config = trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}
	s.Balances = []trading.Balance{{Asset: "USDT", Total: "102.00", Free: "100.00"}}
	s.History = []trading.Order{
		{ID: "1", Symbol: "BTCUSDT", Side: "buy", PositionSide: "long", Filled: "1", AvgPrice: "100", Status: "filled", Time: "1700000000000"},
		{ID: "2", Symbol: "BTCUSDT", Side: "sell", PositionSide: "long", Filled: "1", AvgPrice: "102", Status: "filled", Time: "1700000001000", ReduceOnly: true},
	}

	tt := newTester(a, true)
	tt.Resize(1320, 900)
	tt.Frame()
	tt.Frame()
	for _, want := range []string{"真实交易统计", "账户权益", "已实现盈亏", "胜率", "盈亏比", "最大回撤", "成交笔数", "资金曲线", "收益", "+2.00 USDT", "100.0%"} {
		if !tt.HasText(want) {
			t.Errorf("report modal missing %q in %v", want, tt.Texts())
		}
	}
	for _, hidden := range []string{"计价币余额", "可用计价币", "未实现盈亏"} {
		if tt.HasText(hidden) {
			t.Errorf("report modal still shows hidden tile %q in %v", hidden, tt.Texts())
		}
	}
	// The exchange order history is shown newest first even though the
	// exchange returned it oldest first.
	newTime, oldTime := trading.OrderTimeText("1700000001000"), trading.OrderTimeText("1700000000000")
	newRow, okNew := tt.Find(newTime)
	oldRow, okOld := tt.Find(oldTime)
	if !okNew || !okOld {
		t.Fatalf("history timestamps not rendered: %q=%v %q=%v", newTime, okNew, oldTime, okOld)
	}
	if newRow.Y >= oldRow.Y {
		t.Fatalf("order history not newest-first: %q at y=%.0f, %q at y=%.0f", newTime, newRow.Y, oldTime, oldRow.Y)
	}
	shot(t, tt, "real-report-no-balance-tiles")
}

func TestRealEntryPositionSide(t *testing.T) {
	a := testApp()
	s := &a.realTrade
	s.PositionMode = "hedge"
	for _, tc := range []struct {
		side   string
		reduce bool
		want   string
	}{
		{"buy", false, "long"}, {"sell", false, "short"},
		{"sell", true, "long"}, {"buy", true, "short"},
	} {
		if got := a.realEntryPositionSide(tc.side, tc.reduce); got != tc.want {
			t.Fatalf("hedge %s reduce=%v = %q want %q", tc.side, tc.reduce, got, tc.want)
		}
	}
	s.PositionMode = "net"
	if got := a.realEntryPositionSide("buy", false); got != "net" {
		t.Fatalf("one-way = %q", got)
	}
}

// The live trading bar can be dragged by its grip and remembers where it
// was dropped, like the favourites bar.
func TestRealTradingBarDraggable(t *testing.T) {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	a.set.DrawTools = false
	s := &a.realTrade
	s.On = true
	s.Symbol, s.Chart = "BTCUSDT", "BTCUSDT"
	s.Config = trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}
	s.Kind, s.Amount = "market", "0.001"
	s.Updated = time.Now()
	s.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "900"}}

	tt := newTester(a, true)
	tt.Resize(1320, 820)
	tt.Frame()
	tt.Frame()
	g, ok := tt.Find("拖动真实交易工具栏")
	if !ok {
		t.Fatal("no drag grip on the live bar")
	}
	x0, y0 := center(g)
	tt.MoveTo(testPoint(x0, y0))
	tt.Frame()
	tt.Press(testPoint(x0, y0), 0)
	tt.Frame()
	for k := float32(1); k <= 8; k++ {
		tt.MoveTo(testPoint(x0-20*k, y0-15*k))
		tt.Frame()
	}
	tt.Release(testPoint(x0-160, y0-120))
	tt.Frame()
	tt.Frame()
	if a.set.RealBarX >= 0.5 || a.set.RealBarY >= 1 {
		t.Fatalf("drag did not move the bar: %v, %v", a.set.RealBarX, a.set.RealBarY)
	}
	if got := loadSettings(a.file); got.RealBarX != a.set.RealBarX || got.RealBarY != a.set.RealBarY {
		t.Fatalf("position not saved: %v, %v", got.RealBarX, got.RealBarY)
	}
}

// The live bar floats over the chart like the paper bar: its grip can drop it
// anywhere in the window, flush against the price axis on the right and the
// chart edges on the left/top. It used to reserve a fixed 900px lane, so the
// content-sized bar could never reach the right edge (a dead strip remained).
func TestRealTradingBarMovesAnywhere(t *testing.T) {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	a.set.DrawTools = false
	s := &a.realTrade
	s.On = true
	s.Symbol, s.Chart = "BTCUSDT", "BTCUSDT"
	s.Config = trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}
	s.Kind, s.Amount = "market", "0.001"
	s.Updated = time.Now()
	s.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "900"}}

	tt := newTester(a, true)
	tt.Resize(1320, 820)
	tt.Frame()
	tt.Frame()
	drag := func(dx, dy float32) {
		g, ok := tt.Find("拖动真实交易工具栏")
		if !ok {
			t.Fatal("no drag grip on the live bar")
		}
		x0, y0 := center(g)
		tt.MoveTo(testPoint(x0, y0))
		tt.Frame()
		tt.Press(testPoint(x0, y0), 0)
		tt.Frame()
		for k := float32(1); k <= 10; k++ {
			tt.MoveTo(testPoint(x0+dx*k/10, y0+dy*k/10))
			tt.Frame()
		}
		tt.Release(testPoint(x0+dx, y0+dy))
		tt.Frame()
		tt.Frame()
	}

	// Pull far to the bottom-right: the bar's right edge reaches the price
	// axis and its bottom edge the time axis, with no dead strip.
	drag(3000, 3000)
	bar, _ := tt.Find("真实交易工具栏")
	if got := bar.X + bar.W; abs32(got-(chartLeft(a)+a.plotW)) > 2 {
		t.Fatalf("bar right edge = %.1f, want price axis at %.1f", got, chartLeft(a)+a.plotW)
	}
	if a.set.RealBarX <= 0.5 || a.set.RealBarY < 1 {
		t.Fatalf("drag to bottom-right not persisted: %v, %v", a.set.RealBarX, a.set.RealBarY)
	}
	if got := loadSettings(a.file); got.RealBarX != a.set.RealBarX || got.RealBarY != a.set.RealBarY {
		t.Fatalf("position not saved: %v, %v", got.RealBarX, got.RealBarY)
	}

	// Pull far to the top-left: it reaches the chart's top-left corner.
	drag(-6000, -6000)
	bar, _ = tt.Find("真实交易工具栏")
	if abs32(bar.X-chartLeft(a)) > 2 || abs32(bar.Y-chartTop(a)) > 2 {
		t.Fatalf("bar pulled to top-left sits at %.1f, %.1f, want %.1f, %.1f", bar.X, bar.Y, chartLeft(a), chartTop(a))
	}
}

// The bar is a single line now: the old status line moved to the right of
// the controls, so its height stays within one lane.
func TestRealTradingBarSingleLine(t *testing.T) {
	a := testApp()
	a.set.DrawTools = false
	s := &a.realTrade
	s.On = true
	s.Symbol, s.Chart = "BTCUSDT", "BTCUSDT"
	s.Config = trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}
	s.Kind, s.Amount = "market", "0.001"
	s.Updated = time.Now()
	s.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "900"}}

	tt := newTester(a, true)
	tt.Resize(1320, 820)
	tt.Frame()
	tt.Frame()
	bar, ok := tt.Find("真实交易工具栏")
	if !ok {
		t.Fatal("no live bar")
	}
	if bar.H > 46 {
		t.Fatalf("bar height = %.0f, want a single line (<= 46)", bar.H)
	}
	if !tt.HasText("15:") && !tt.HasText("刷新") {
		t.Fatalf("status/refresh missing from the bar: %v", tt.Texts())
	}
}

// The bar fits its controls: no dead empty patch on the right. It used to use
// a fixed 900px lane, leaving ~170px of bare background after the last button.
func TestRealTradingBarFitsContent(t *testing.T) {
	a := testApp()
	a.set.DrawTools = false
	s := &a.realTrade
	s.On = true
	s.Symbol, s.Chart = "BTCUSDT", "BTCUSDT"
	s.Config = trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}
	s.Kind, s.Amount = "market", "0.001"
	s.Updated = time.Now()
	s.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "900"}}

	tt := newTester(a, true)
	tt.Resize(1320, 820)
	tt.Frame()
	tt.Frame()
	bar, ok := tt.Find("真实交易工具栏")
	if !ok {
		t.Fatal("no live bar")
	}
	off, ok := tt.Find("关闭真实交易")
	if !ok {
		t.Fatal("no close button on the live bar")
	}
	gap := (bar.X + bar.W) - (off.X + off.W)
	if gap > 16 {
		t.Fatalf("bar leaves %.0fpx empty after the last control; want it to fit content", gap)
	}
}

// The right-hand status/message slot is half as wide as before, and its text
// is elided rather than stretching the toolbar.
func TestRealTradingBarStatusWidth(t *testing.T) {
	a := testApp()
	a.set.DrawTools = false
	s := &a.realTrade
	s.On = true
	s.Symbol, s.Chart = "BTCUSDT", "BTCUSDT"
	s.Config = trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}
	s.Kind, s.Amount = "market", "0.001"
	s.Updated = time.Now()
	s.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "900"}}
	long := "策略信号已提交交易所并等待成交确认，订单编号 1234567890"
	s.Message = long

	tt := newTester(a, true)
	tt.Resize(1320, 820)
	tt.Frame()
	tt.Frame()
	shot(t, tt, "real-bar-status-elided")
	bar, ok := tt.Find("真实交易工具栏")
	if !ok {
		t.Fatal("no live bar")
	}
	msg, ok := tt.Find(long)
	if !ok {
		t.Fatalf("status message not shown: %v", tt.Texts())
	}
	if msg.W > 100 {
		t.Fatalf("status width = %.0f, want <= 100 (half the old 190)", msg.W)
	}
	if msg.X+msg.W > bar.X+bar.W {
		t.Fatalf("status text overflows the bar: msg=%+v bar=%+v", msg, bar)
	}
	if !tt.HasText("刷新") {
		t.Fatalf("refresh control missing: %v", tt.Texts())
	}
}

// Stop lines are red and take-profit lines green, and their chart labels
// carry only the price — no 真实止损 / 真实止盈 words.
func TestRealStopLineColorsAndLabels(t *testing.T) {
	k := paletteFor(true)
	if got := realStopColor("sl", k.accent, k.down, k.up); got != k.down {
		t.Fatalf("stop-loss colour = %v, want red", got)
	}
	if got := realStopColor("tp", k.accent, k.down, k.up); got != k.up {
		t.Fatalf("take-profit colour = %v, want green", got)
	}

	a := testApp()
	a.set.DrawTools = false
	a.trading.Profiles = []trading.Config{{
		Name: "test", Exchange: trading.Binance, Market: trading.Spot,
		APIKey: "key", Secret: "secret", Default: true,
	}}
	s := &a.realTrade
	s.On = true
	s.Symbol, s.Chart = "BTCUSDT", "BTCUSDT"
	s.Config = trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}
	s.Revision = 1
	s.Updated = time.Now()
	s.Positions = []trading.Position{{Symbol: "BTCUSDT", Side: "long", Amount: "0.001", EntryPrice: "80000", MarkPrice: "80500", UnrealizedPnL: "0.5"}}
	s.Orders = []trading.Order{{Symbol: "BTCUSDT", Algo: true, StopLoss: "79000", TakeProfit: "82000"}}
	if id, err := a.realIdentity(); err == nil {
		s.identity, s.MappingErr = id, ""
	} else {
		t.Fatalf("no default account: %v", err)
	}

	tt := newTester(a, true)
	tt.Resize(1320, 820)
	tt.Frame()
	tt.Frame()
	tones := map[string]string{}
	for _, lv := range s.Levels {
		tones[lv.Tone] = lv.Label
	}
	for _, tone := range []string{"sl", "tp"} {
		if label, ok := tones[tone]; !ok || label != "" {
			t.Fatalf("tone %q label = %q, want empty (price only); levels %+v", tone, label, s.Levels)
		}
	}
	found := false
	for _, lv := range s.Levels {
		if lv.Kind == "position" && lv.Label != "" {
			found = true
		}
	}
	if !found {
		t.Fatalf("position label lost: %+v", s.Levels)
	}
}

// Stop/target prices are painted in the draw pass, with the very same
// price->pixel map as their dashed lines. Zooming, panning or switching
// charts must keep each tag glued to its line: no lagging overlay frame and
// no "step aside" nudge pushing the price away from the line.
func TestRealStopTagsStickToLines(t *testing.T) {
	a := testApp()
	a.set.DrawTools = false
	a.trading.Profiles = []trading.Config{{
		Name: "test", Exchange: trading.Binance, Market: trading.Spot,
		APIKey: "key", Secret: "secret", Default: true,
	}}
	s := &a.realTrade
	s.On = true
	s.Symbol, s.Chart = "BTCUSDT", "BTCUSDT"
	s.Config = trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}
	s.Revision = 1
	s.Updated = time.Now()
	if id, err := a.realIdentity(); err == nil {
		s.identity, s.MappingErr = id, ""
	} else {
		t.Fatalf("no default account: %v", err)
	}
	s.Positions = []trading.Position{{Symbol: "BTCUSDT", Side: "long", Amount: "0.001", EntryPrice: "80000", MarkPrice: "80500", UnrealizedPnL: "0.5"}}
	s.Orders = []trading.Order{{Symbol: "BTCUSDT", Algo: true, StopLoss: "79000", TakeProfit: "82000"}}

	tt := newTester(a, true)
	tt.Resize(1320, 820)
	for _, stage := range []struct {
		name   string
		lo, hi float64
		manual bool
	}{
		{name: "auto"},
		{name: "zoomed", lo: 78000, hi: 83000, manual: true},
		{name: "panned", lo: 75500, hi: 80500, manual: true},
		{name: "edge", lo: 79000, hi: 87000, manual: true}, // SL sits on the top edge: the old clamp used to push its tag away
	} {
		if stage.manual {
			a.scale.manual, a.scale.lo, a.scale.hi = true, stage.lo, stage.hi
		} else {
			a.scale.manual = false
		}
		tt.Frame()
		tt.Frame()
		for _, lv := range s.Levels {
			if lv.Tone != "sl" && lv.Tone != "tp" {
				continue
			}
			lineY := a.bounds.Y + a.shown.y(lv.Price, a.axis)
			if math.IsNaN(float64(lineY)) || math.IsInf(float64(lineY), 0) {
				continue // off-screen price: no line, no tag
			}
			if want := lineY - a.bounds.Y - 11; math.Abs(float64(lv.Y-want)) > 0.5 {
				t.Fatalf("%s: %s tag at Y=%.2f, want %.2f glued to line %.2f", stage.name, lv.Tone, lv.Y, want, lineY)
			}
		}
		stops := 0
		for _, lv := range s.Levels {
			if lv.Tone == "sl" || lv.Tone == "tp" {
				stops++
			}
		}
		if stops != 2 {
			t.Fatalf("%s: got %d stop levels, want 2: %+v", stage.name, stops, s.Levels)
		}
	}
}

// realProfileLabel stays blank when no account is set, so the report never
// shows orphan bullets, and formats configured accounts in words.
func TestRealReportEmptyProfileNoOrphanBullets(t *testing.T) {
	a, _ := tradingTestApp()
	a.trading.Open = false
	a.realTrade.ReportOpen = true
	tt := newTester(a, false)
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, "· ·") || strings.HasPrefix(strings.TrimSpace(txt), "·") {
			t.Fatalf("report showed orphan bullet text: %q", txt)
		}
	}
	if got := realProfileLabel(trading.Config{Exchange: trading.Binance, Market: trading.Spot, Demo: true}); strings.Contains(got, "binance") || strings.Contains(got, "spot") {
		t.Fatalf("realProfileLabel exposed raw keys: %q", got)
	}
}

// The live bar fits its controls instead of stretching across the plot: on a
// wide chart it leaves no empty band to the right of the last button.
func TestRealTradingBarFitsItsControls(t *testing.T) {
	a := testApp()
	a.set.DrawTools = false
	s := &a.realTrade
	s.On = true
	s.Symbol, s.Chart = "BTCUSDT", "BTCUSDT"
	s.Config = trading.Config{Exchange: trading.Binance, Market: trading.Spot}
	s.Kind, s.Amount = "market", "0.001"
	s.Updated = time.Now()
	s.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "900"}}

	tt := newTester(a, true)
	tt.Resize(1440, 820)
	tt.Frame()
	tt.Frame()
	bar := findBounds(t, tt, "真实交易工具栏")
	off := findBounds(t, tt, "关闭真实交易")
	if bar.W <= 0 || off.X+off.W > bar.X+bar.W {
		t.Fatalf("bar does not fit its last control: bar=%+v off=%+v", bar, off)
	}
	// The old fixed bar spanned min(1060, plotW-20); the content-sized bar
	// should be noticeably narrower on a wide chart.
	if bar.W > 900 {
		t.Fatalf("bar still stretches across the plot: width=%.0f", bar.W)
	}
}

// A failed order query must not present an empty exchange book as "没有订单".
func TestRealReportShowsQueryErrorInsteadOfEmptyBook(t *testing.T) {
	a := testApp()
	s := &a.realTrade
	s.On = true
	s.ReportOpen = true
	s.Symbol, s.Chart = "BTCUSDT", "BTCUSDT"
	s.Config = trading.Config{Exchange: trading.Bitget, Market: trading.Perpetual}
	s.Balances = []trading.Balance{{Asset: "USDT", Total: "100", Free: "100"}}
	s.OrderErr = "Exchange request failed: context deadline exceeded"
	s.HistoryErr = "Exchange request failed: context deadline exceeded"

	tt := newTester(a, true)
	tt.Resize(1320, 900)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("查询失败，点刷新重试") {
		t.Fatalf("query error not shown in empty tables: %v", tt.Texts())
	}
	if tt.HasText("没有订单") {
		t.Fatalf("failed query shown as an empty book: %v", tt.Texts())
	}
}
