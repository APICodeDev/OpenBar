package main

import (
	"context"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"candle/lang"
	"candle/pine"
	"candle/trading"

	"github.com/egoist/mygo/ui"
)

// queuedPoster keeps posted work on the test goroutine, as the UI thread
// would, instead of running it inside a spawned worker.
func queuedPoster() (func(func()), func()) {
	var queue []func()
	post := func(f func()) { queue = append(queue, f) }
	flush := func() {
		for len(queue) > 0 {
			f := queue[0]
			queue = queue[1:]
			f()
		}
	}
	return post, flush
}

// order logs are written newest-first and survive a reload from disk.
func TestAutoOrderLogPersistence(t *testing.T) {
	dir := t.TempDir()
	a := testApp()
	a.file = filepath.Join(dir, "settings.json")

	a.appendAutoOrder(autoOrderLog{Strategy: "MA", Signal: "Long", Action: "买入", Symbol: "BTCUSDT.P", Interval: "1h", Amount: 0.002, Price: 100})
	a.appendAutoOrder(autoOrderLog{Strategy: "MA", Signal: "Long", Action: "平仓", Symbol: "BTCUSDT.P", Interval: "1h", Amount: 0.002, Price: 110})

	if len(a.autoOrders) != 2 {
		t.Fatalf("orders = %d, want 2", len(a.autoOrders))
	}
	if !strings.Contains(a.autoOrders[0].Time, "T") {
		t.Fatalf("order time not RFC3339: %q", a.autoOrders[0].Time)
	}
	b, err := filepath.Glob(filepath.Join(dir, "trading", "auto-orders.json"))
	if err != nil || len(b) != 1 {
		t.Fatalf("order log not written: %v %v", b, err)
	}

	// A fresh app reading the same file must see both, newest first.
	b2 := testApp()
	b2.file = a.file
	b2.loadAutoOrders()
	if len(b2.autoOrders) != 2 {
		t.Fatalf("reloaded orders = %d, want 2", len(b2.autoOrders))
	}
	if b2.autoOrders[0].Action != b2.autoOrders[1].Action && b2.autoOrders[0].Time < b2.autoOrders[1].Time {
		t.Fatalf("reloaded orders not newest first: %v", b2.autoOrders)
	}
}

// sortAutoOrders puts a mixed-up list in descending time order stably.
func TestAutoOrderSortNewestFirst(t *testing.T) {
	a := testApp()
	a.autoOrders = []autoOrderLog{
		{Time: "2026-01-01T00:00:00Z", Signal: "old"},
		{Time: "2026-03-01T00:00:00Z", Signal: "new"},
		{Time: "2026-02-01T00:00:00Z", Signal: "mid"},
	}
	a.sortAutoOrders()
	if a.autoOrders[0].Signal != "new" || a.autoOrders[2].Signal != "old" {
		t.Fatalf("sort = %v", a.autoOrders)
	}
}

// armRun / stopRun drive an extra run independently. One market may only have
// one run, so the primary is stopped before the extra on the same chart starts.
func TestAutoExtraRunStartStop(t *testing.T) {
	a, _ := armedAuto(t)
	a.stopRun(&a.autoTrade)
	run := a.newAutoRunOn(999, "RSI 策略", a.symbol, a.interval)
	a.registerRun(run)
	stored := a.findAutoRun(run.Key)
	if stored == nil {
		t.Fatalf("run not registered: %v", a.autoRuns)
	}
	a.startRun(stored)
	if !stored.On {
		t.Fatalf("extra run did not arm: %s", stored.Error)
	}
	runs := a.runningAutoRuns()
	if len(runs) != 1 || runs[0].Key != stored.Key {
		t.Fatalf("running runs = %d, want only the extra run", len(runs))
	}
	a.stopRun(stored)
	if a.findAutoRun(run.Key).On {
		t.Fatal("extra run still on after stop")
	}
}

// runSignals recomputes a run's own chart strategy, so parked runs keep
// producing signals even though they are not the active vm result.
func TestRunSignalsRecomputesFromChart(t *testing.T) {
	a, _ := armedAuto(t)
	run := a.newAutoRunOn(a.set.AutoTrade.IndID, "MA", a.symbol, a.interval)
	if got := a.runSignals(run); got == nil {
		t.Fatal("runSignals returned nil for a chart with a strategy")
	}
	// A run on a market with no cell has no bars and no signals.
	missing := &autoTradeRuntime{IndID: 1, Symbol: "NOPE", Interval: "1h"}
	if got := a.runSignals(missing); got != nil {
		t.Fatalf("runSignals for absent market = %v, want nil", got)
	}
}

// Starting a different strategy parks the previous primary as an extra run,
// so both remain armed.
func TestArmNewStrategyStopsOldOnSameSymbol(t *testing.T) {
	a, _ := armedAuto(t)
	first := a.autoState()
	first.IndID = a.set.AutoTrade.IndID
	first.Key = autoRunKey(first.IndID, a.symbol, a.interval)
	first.Strategy = "MA 策略"
	first.On = true
	oldID := first.IndID
	// Add a second strategy to the same chart and select it. Two runs on one
	// market would share a single position, so the old one must be stopped.
	a.addIndicator(kindOfMust(t, "strat_ma_cross"))
	secondID := a.indicators[len(a.indicators)-1].ID
	a.set.AutoTrade.IndID = secondID
	a.armAutoTrade()
	if !a.autoTrade.On || a.autoTrade.IndID != secondID {
		t.Fatalf("new primary not armed: %+v", a.autoTrade)
	}
	if len(a.autoRuns) != 1 || a.autoRuns[0].On {
		t.Fatalf("old run on the same market must be stopped: %v", a.autoRuns)
	}
	if a.autoRuns[0].IndID != oldID {
		t.Fatalf("parked run lost its strategy: %+v", a.autoRuns[0])
	}
	if !strings.Contains(a.autoRuns[0].LastMessage, "同一品种") {
		t.Fatalf("stopped run has no explanation: %q", a.autoRuns[0].LastMessage)
	}
}

// The manager tab renders the run list and order records without a panic,
// and the new tab label is present.
func TestAutoDialogManagerTab(t *testing.T) {
	a := testApp()
	a.autoState().Dialog = true
	a.autoTab = 1
	a.autoOrders = []autoOrderLog{{Time: "2026-01-01T00:00:00Z", Strategy: "MA", Action: "买入", Symbol: "BTCUSDT.P", Signal: "Long"}}
	tt := newTester(a, true)
	tt.Frame()
	for _, want := range []string{"运行管理", "自动交易记录", "运行中的策略"} {
		if !tt.HasText(want) {
			t.Fatalf("manager tab missing %q: %v", want, tt.Texts())
		}
	}
	if tt.HasText("导出 CSV") {
		t.Fatal("manager tab must not show the order table")
	}
	shot(t, tt, "auto-manager-tab")
}

// The manager and the records tab must read the same source: a mirrored order
// stays in the run status even after re-arming zeros the session counters.
func TestAutoManagerStatusUsesOrderLogAfterRearm(t *testing.T) {
	a, f := multiAuto(t)
	a.file = filepath.Join(t.TempDir(), "settings.json")
	a.armAutoTrade()
	if !a.autoTrade.On {
		t.Fatalf("primary did not arm: %s", a.autoTrade.Error)
	}
	run := a.autoState()
	bars := a.cells[0].live()
	run.LastBarT = bars[len(bars)-2].T
	sig := pine.StrategySignal{Time: bars[len(bars)-1].T, Kind: "entry", ID: "L", Side: 1,
		Price: 100, SL: math.NaN(), TP: math.NaN()}
	a.autoEntry(run, sig)
	if len(f.places) != 1 || len(a.autoOrders) != 1 || run.Orders != 1 {
		t.Fatalf("order not placed/logged: places=%d logs=%d runOrders=%d err=%q",
			len(f.places), len(a.autoOrders), run.Orders, run.Error)
	}

	// Re-arming the same run clears only its live counters; the order log is
	// untouched, so the manager must still show the historical order.
	a.armAutoTrade()
	if a.autoTrade.Orders != 0 {
		t.Fatalf("re-armed orders = %d, want session reset to 0", a.autoTrade.Orders)
	}
	orders, lastAt, msg := a.autoRunActivity(&a.autoTrade)
	if orders != 1 || lastAt.IsZero() || !strings.Contains(msg, "已提交 L 信号买入请求") {
		t.Fatalf("derived activity = %d %v %q", orders, lastAt, msg)
	}

	a.autoState().Dialog = true
	a.autoTab = 1
	tt := newTester(a, true)
	tt.Frame()
	if !tt.HasText("1 笔") {
		t.Fatalf("manager status missing logged order count: %v", tt.Texts())
	}
	if !tt.HasText("已提交 L 信号买入请求 BTCUSDT") {
		t.Fatalf("manager status missing last order message: %v", tt.Texts())
	}
	if tt.HasText("已启动 · 0 笔") {
		t.Fatalf("manager still shows the stale re-armed count: %v", tt.Texts())
	}
}

// multiAuto builds two charts (BTC 1h and ETH 4h), each with its own strategy,
// on one Binance perpetual account. Bars are cloned so each cell owns its own
// series and can produce its own signals independently.
func multiAuto(t *testing.T) (*application, *autoFakeAPI) {
	t.Helper()
	a := testApp()
	a.open("BTCUSDT.P", "1h")
	a.loading, a.bars, a.atStart, a.stream = false, fakeBars(600, 3_600_000), true, live
	a.addIndicator(kindOfMust(t, "strat_ma_cross"))
	btcID := a.indicators[0].ID
	a.cells[0].indicators = a.indicators

	eth := newCell(a.cells[0].saved(), a.set.Chart)
	eth.symbol, eth.interval = "ETHUSDT.P", "4h"
	eth.loading, eth.bars, eth.atStart, eth.stream = false, fakeBars(600, 4*3_600_000), true, live
	ethIndicator := indicator{ID: btcID + 1, Kind: "strat_ma_cross"}
	eth.indicators = []indicator{ethIndicator}
	a.cells = append(a.cells, eth)

	a.set.AutoTrade.IndID = btcID
	a.set.AutoTrade.SizeMode, a.set.AutoTrade.Amount = "fixed", "0.002"
	a.set.AutoTrade.AllowShort = true
	a.trading.Profiles = []trading.Config{{
		ID: "acct", Name: "acct", Default: true, Exchange: trading.Binance,
		Market: trading.Perpetual, APIKey: "key", Secret: "secret",
	}}
	id, err := a.realIdentity()
	if err != nil {
		t.Fatal(err)
	}
	a.realTrade.On = true
	a.bindRealIdentity(id)
	a.realTrade.Updated = time.Now()
	a.realTrade.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "900"}}
	f := &autoFakeAPI{}
	f.balances = a.realTrade.Balances
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return f, nil }
	a.spawn = func(fn func()) { fn() }
	a.realTrade.schedule = func(context.Context, func()) {}
	return a, f
}

// One account can arm a strategy on each of several charts. Each run carries
// its own exchange-native symbol and identity, even while another chart is
// active, so their orders go to different markets on the same credentials.
func TestAutoMultiSymbolOneAccount(t *testing.T) {
	a, _ := multiAuto(t)
	btcRun := a.autoState()
	a.armAutoTrade()
	if !btcRun.On {
		t.Fatalf("BTC run did not arm: %s", btcRun.Error)
	}
	if btcRun.Native != "BTCUSDT" {
		t.Fatalf("BTC native = %q, want BTCUSDT", btcRun.Native)
	}

	ethCand := a.newAutoRunOn(a.cells[1].indicators[0].ID, "ETH MA", "ETHUSDT.P", "4h")
	a.addCandidate(*ethCand)
	ethRun := a.findAutoRun(ethCand.Key)
	if ethRun == nil || !ethRun.On {
		t.Fatalf("ETH run did not arm: %v %q", ethRun, ethRun.Error)
	}
	if ethRun.Native != "ETHUSDT" {
		t.Fatalf("ETH native = %q, want ETHUSDT", ethRun.Native)
	}
	if ethRun.Identity.Config != btcRun.Identity.Config {
		t.Fatal("runs did not share one account config")
	}
	if ethRun.Identity.Symbol == btcRun.Identity.Symbol {
		t.Fatal("runs share a symbol; each must keep its own market")
	}
	runs := a.runningAutoRuns()
	if len(runs) != 2 {
		t.Fatalf("running runs = %d, want 2", len(runs))
	}
}

// Signals on a background chart open that chart's market, not the active
// chart's, and each mirrored order is recorded with its strategy, symbol and
// interval. A later exit closes the same market.
func TestAutoMultiSymbolOrdersAndHistory(t *testing.T) {
	a, f := multiAuto(t)
	a.armAutoTrade()
	ethCand := a.newAutoRunOn(a.cells[1].indicators[0].ID, "ETH MA", "ETHUSDT.P", "4h")
	a.addCandidate(*ethCand)

	btcRun := a.autoState()
	ethRun := a.findAutoRun(ethCand.Key)
	// Drive each run with a signal on its own newest closed bar.
	btcBars := a.cells[0].live()
	btcRun.LastBarT = btcBars[len(btcBars)-2].T
	sig := pine.StrategySignal{Time: btcBars[len(btcBars)-1].T, Kind: "entry", ID: "L", Side: 1, Price: 100, SL: math.NaN(), TP: math.NaN()}
	a.autoEntry(btcRun, sig)
	if len(f.places) != 1 || f.places[0].Symbol != "BTCUSDT" {
		t.Fatalf("BTC order = %+v (error %q)", f.places, btcRun.Error)
	}

	a.refreshAutoAccounts() // the account cache is refreshed between orders
	ethBars := a.cells[1].live()
	ethRun.LastBarT = ethBars[len(ethBars)-2].T
	sig2 := pine.StrategySignal{Time: ethBars[len(ethBars)-1].T, Kind: "entry", ID: "L2", Side: 1, Price: 200, SL: math.NaN(), TP: math.NaN()}
	a.autoEntry(ethRun, sig2)
	if len(f.places) != 2 || f.places[1].Symbol != "ETHUSDT" {
		t.Fatalf("ETH order = %+v (error %q)", f.places, ethRun.Error)
	}
	if len(a.autoOrders) != 2 {
		t.Fatalf("order log = %d, want 2", len(a.autoOrders))
	}
	bySymbol := map[string]autoOrderLog{}
	for _, o := range a.autoOrders {
		bySymbol[o.Symbol] = o
	}
	if o, ok := bySymbol["BTCUSDT"]; !ok || o.Interval != "1h" || o.Strategy == "" {
		t.Fatalf("BTC order log missing/wrong: %+v", o)
	}
	if o, ok := bySymbol["ETHUSDT"]; !ok || o.Interval != "4h" || o.Strategy == "" {
		t.Fatalf("ETH order log missing/wrong: %+v", o)
	}

	// An exit on the background market closes that market's position.
	pos := trading.Position{Symbol: "ETHUSDT", Side: "long", Amount: "0.002", MarkPrice: "200", PositionSide: "net", MarginMode: "cross"}
	a.realTrade.Positions = []trading.Position{pos}
	f.positions = []trading.Position{pos}
	a.invalidateAutoAccount(ethRun.Cfg.Account)
	a.refreshAutoAccounts()
	exit := pine.StrategySignal{Time: ethBars[len(ethBars)-1].T, Kind: "exit", ID: "S2", Side: 1, Price: 210}
	a.autoExit(ethRun, exit)
	if len(f.closes) != 1 || f.closes[0].Symbol != "ETHUSDT" {
		t.Fatalf("close = %+v (error %q)", f.closes, ethRun.Error)
	}
	if got := a.autoOrders[0]; got.Symbol != "ETHUSDT" || got.Action != lang.T("平仓") {
		t.Fatalf("exit log = %+v", got)
	}
}

// A failed signal on one run leaves the other free to trade: readiness and
// errors are per-run while the account lock still serializes each order.
func TestAutoMultiSymbolIsolation(t *testing.T) {
	a, f := multiAuto(t)
	a.armAutoTrade()
	ethCand := a.newAutoRunOn(a.cells[1].indicators[0].ID, "ETH MA", "ETHUSDT.P", "4h")
	a.addCandidate(*ethCand)
	ethRun := a.findAutoRun(ethCand.Key)

	// A short entry on ETH while that run's own short setting is off fails
	// there only; changing one run must not change the other.
	ethRun.Cfg.AllowShort = false
	sig := pine.StrategySignal{Time: 1, Kind: "entry", ID: "S", Side: -1, Price: 200}
	a.autoEntry(ethRun, sig)
	if ethRun.Error == "" {
		t.Fatal("expected short rejection on ETH run")
	}
	btcRun := a.autoState()
	btcBars := a.cells[0].live()
	sig2 := pine.StrategySignal{Time: btcBars[len(btcBars)-1].T, Kind: "entry", ID: "L", Side: 1, Price: 100, SL: math.NaN(), TP: math.NaN()}
	a.autoEntry(btcRun, sig2)
	if len(f.sent) != 1 {
		t.Fatalf("BTC order after ETH failure = %v (error %q)", f.sent, btcRun.Error)
	}
}

// Each run trades with the parameters frozen at arm time. Changing the shared
// settings dialog afterwards must not change an already-live run, nor leak one
// run's quantity or protection price into another market's order.
func TestAutoRunsUseTheirOwnConfig(t *testing.T) {
	a, f := multiAuto(t)
	a.armAutoTrade()
	btc := a.autoState()
	ethCand := a.newAutoRunOn(a.cells[1].indicators[0].ID, "ETH MA", "ETHUSDT.P", "4h")
	a.addCandidate(*ethCand)
	eth := a.findAutoRun(ethCand.Key)

	btc.Cfg.SizeMode, btc.Cfg.Amount, btc.Cfg.SL = "fixed", "0.002", "60000"
	eth.Cfg.SizeMode, eth.Cfg.Amount, eth.Cfg.SL = "fixed", "5", "2000"
	// A later dialog change belongs to neither armed run.
	a.set.AutoTrade.Amount, a.set.AutoTrade.SL = "9", "1"

	btcBars := a.cells[0].live()
	a.autoEntry(btc, pine.StrategySignal{Time: btcBars[len(btcBars)-1].T, Kind: "entry", ID: "L", Side: 1, Price: 100, SL: math.NaN(), TP: math.NaN()})
	a.refreshAutoAccounts() // the shared account cache refreshes between runs
	ethBars := a.cells[1].live()
	a.autoEntry(eth, pine.StrategySignal{Time: ethBars[len(ethBars)-1].T, Kind: "entry", ID: "L", Side: 1, Price: 200, SL: math.NaN(), TP: math.NaN()})

	if len(f.places) != 2 {
		t.Fatalf("places = %d, want 2 (errors %q / %q)", len(f.places), btc.Error, eth.Error)
	}
	if f.places[0].Amount != "0.002" || f.places[1].Amount != "5" {
		t.Fatalf("order amounts = %q / %q, want 0.002 / 5", f.places[0].Amount, f.places[1].Amount)
	}
	if !strings.Contains(f.sent[0], "sl=60000") || !strings.Contains(f.sent[1], "sl=2000") {
		t.Fatalf("protection prices = %q, want per-run stops", f.sent)
	}
	for _, o := range a.autoOrders {
		if strings.Contains(o.Params, "数量 9") || strings.Contains(o.Params, "止损 1 ") {
			t.Fatalf("order used global settings instead of run snapshot: %+v", o)
		}
	}
}

// Two runs on the same account and market would fight over one position and
// either close would flatten the other's share, so the second must be refused
// with an explicit reason naming the account.
func TestAutoRunRejectsDuplicateSymbol(t *testing.T) {
	a, _ := multiAuto(t)
	a.armAutoTrade()
	if !a.autoTrade.On {
		t.Fatalf("primary did not arm: %s", a.autoTrade.Error)
	}
	dup := a.newAutoRunOn(a.set.AutoTrade.IndID+99, "duplicate", a.symbol, a.interval)
	if a.armRun(dup) {
		t.Fatal("a second run on the same market was armed")
	}
	if !strings.Contains(dup.Error, "已有运行中的策略") || !strings.Contains(dup.Error, "账户") {
		t.Fatalf("duplicate error = %q", dup.Error)
	}
}

// Changing the toolbar's account must not silently retarget a live run: it
// keeps trading with the credentials captured when it was armed.
func TestAutoRunKeepsItsAccountAfterToolbarSwitch(t *testing.T) {
	a, f := multiAuto(t)
	a.armAutoTrade()
	run := a.autoState()
	armedID := run.Cfg.Account.ID

	var used []trading.Config
	a.trading.makeClient = func(cfg trading.Config, _ *http.Client) (tradingAPI, error) {
		used = append(used, cfg)
		return f, nil
	}

	other := trading.Config{ID: "other", Name: "other", Exchange: trading.Binance,
		Market: trading.Perpetual, APIKey: "other-key", Secret: "other-secret"}
	a.trading.Profiles = append(a.trading.Profiles, other)
	a.realTrade.Config = other
	id, err := a.realIdentity()
	if err != nil {
		t.Fatal(err)
	}
	a.bindRealIdentity(id)
	a.realTrade.Updated = time.Now()

	bars := a.cells[0].live()
	a.autoEntry(run, pine.StrategySignal{Time: bars[len(bars)-1].T, Kind: "entry", ID: "L", Side: 1, Price: 100, SL: math.NaN(), TP: math.NaN()})
	if len(used) == 0 {
		t.Fatalf("no client was used (error %q)", run.Error)
	}
	for _, cfg := range used {
		if cfg.ID != armedID {
			t.Fatalf("order used account %q, want armed account %q", cfg.ID, armedID)
		}
	}
}

// The manager finds strategies on every chart, including those not active,
// so a user can bind a different strategy/market/interval from one place.
func TestAutoCandidatesAcrossCharts(t *testing.T) {
	a, _ := multiAuto(t)
	cands := a.autoCandidates()
	if len(cands) != 2 {
		t.Fatalf("candidates = %d, want both charts' strategies", len(cands))
	}
	var c autoTradeRuntime
	found := false
	for _, cand := range cands {
		if cand.Symbol == "ETHUSDT.P" && cand.Interval == "4h" {
			c, found = cand, true
		}
	}
	if !found {
		t.Fatalf("ETH candidate missing: %+v", cands)
	}
	a.addCandidate(c)
	if len(a.autoCandidates()) != 1 {
		t.Fatalf("added candidate still listed: %+v", a.autoCandidates())
	}
}

// autoOrderPnL signs realized PnL by the position side and rejects missing prices.
func TestAutoOrderPnL(t *testing.T) {
	if pnl, ok := autoOrderPnL(100, 110, 2, "long"); !ok || math.Abs(pnl-20) > 1e-9 {
		t.Fatalf("long PnL = %v, ok=%v, want 20", pnl, ok)
	}
	if pnl, ok := autoOrderPnL(100, 90, 2, "short"); !ok || math.Abs(pnl-20) > 1e-9 {
		t.Fatalf("short PnL = %v, ok=%v, want 20", pnl, ok)
	}
	if pnl, ok := autoOrderPnL(100, 110, 2, "net"); !ok || math.Abs(pnl-20) > 1e-9 {
		t.Fatalf("net PnL = %v, ok=%v, want 20", pnl, ok)
	}
	if _, ok := autoOrderPnL(0, 110, 2, "long"); ok {
		t.Fatal("missing entry must not produce PnL")
	}
	if _, ok := autoOrderPnL(100, 110, 0, "long"); ok {
		t.Fatal("zero quantity must not produce PnL")
	}
}

// autoOrderFee charges 万分之五 on both the entry and the exit notional.
func TestAutoOrderFee(t *testing.T) {
	// entry 100, exit 110, qty 2 → (100+110)*2*0.0005 = 0.21
	if fee := autoOrderFee(100, 110, 2); math.Abs(fee-0.21) > 1e-9 {
		t.Fatalf("fee = %v, want 0.21", fee)
	}
	if fee := autoOrderFee(0, 110, 2); fee != 0 {
		t.Fatalf("zero entry gave fee %v", fee)
	}
}

// autoOrderCumulativePnL sums net estimates (P&L minus fee) in trading order:
// newest-first rows walk from the oldest tail forward, so the newest row
// carries the grand total and rows without an estimate contribute nothing.
func TestSignedAmountNoUnit(t *testing.T) {
	cases := []struct {
		v    float64
		want string
	}{
		{0, "0.00"},
		{0.02, "+0.02"},
		{-0.02, "-0.02"},
		{0.015, "+0.01"},
		{0.004, "0.00"},
	}
	for _, tc := range cases {
		if got := signedAmountNoUnit(tc.v); got != tc.want {
			t.Fatalf("signedAmountNoUnit(%v) = %q, want %q", tc.v, got, tc.want)
		}
	}
}

func TestAutoOrderCumulativePnL(t *testing.T) {
	rows := []autoOrderLog{
		{Time: "2026-01-03T00:00:00Z", PnL: 2, Fee: 0.2, HasPnL: true},    // newest, net 1.8
		{Time: "2026-01-02T00:00:00Z", Action: "买入"},                      // no estimate
		{Time: "2026-01-01T00:00:00Z", PnL: -0.5, Fee: 0.1, HasPnL: true}, // oldest, net -0.6
	}
	got := autoOrderCumulativePnL(rows)
	// oldest net -0.6 → +0 → newest net +1.8 = 1.2; each row holds the total up to it.
	want := []float64{1.2, -0.6, -0.6}
	for i := range want {
		if math.Abs(got[i]-want[i]) > 1e-9 {
			t.Fatalf("cumulative[%d] = %v, want %v", i, got[i], want[i])
		}
	}
	if c := autoOrderCumulativePnL(nil); len(c) != 0 {
		t.Fatalf("nil rows gave %v", c)
	}
}

// exportAutoOrdersCSV writes a header and every record, with PnL only on closes.
func TestExportAutoOrdersCSV(t *testing.T) {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	a.autoOrders = []autoOrderLog{
		{Time: "2026-01-01T00:00:00Z", Strategy: "MA", Signal: "Long", Action: "买入", Symbol: "BTCUSDT", Interval: "1h", Amount: 0.002, Price: 100, Account: "Binance"},
		{Time: "2026-01-02T00:00:00Z", Strategy: "MA", Signal: "Exit", Action: "平仓", Symbol: "BTCUSDT", Interval: "1h", Amount: 0.002, Price: 110, Entry: 100, Side: "long", PnL: 0.02, Fee: 0.005, HasPnL: true, Account: "Binance"},
	}
	var savedName string
	var saved []byte
	a.saveCSV = func(name string, data []byte) (string, error) {
		savedName, saved = name, data
		return "/tmp/" + name, nil
	}
	a.exportAutoOrdersCSV(nil)
	if !strings.HasPrefix(savedName, "auto-orders-") || !strings.HasSuffix(savedName, ".csv") {
		t.Fatalf("bad CSV name %q", savedName)
	}
	text := string(saved)
	if !strings.HasPrefix(text, "time,symbol,interval,strategy,signal,signal_key,action,side,amount,price,entry,pnl,pnl_currency,fee,cumulative_pnl,account,status,params,size_basis,hook_on,hook_state,hook_status,hook_payload\n") {
		t.Fatalf("bad CSV header: %q", text)
	}
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) != 3 {
		t.Fatalf("CSV lines = %d, want header + 2: %q", len(lines), text)
	}
	if !strings.Contains(lines[1], "BTCUSDT,1h,MA,Long") {
		t.Fatalf("entry row missing fields: %q", lines[1])
	}
	// Entry row has empty pnl; close row has a numeric pnl and a currency.
	if strings.Contains(lines[1], ",USDT,") {
		t.Fatalf("entry row must not carry PnL currency: %q", lines[1])
	}
	if !strings.Contains(lines[2], ",0.02000000,USDT,") {
		t.Fatalf("close row missing PnL: %q", lines[2])
	}
	// Fields after currency are fee then cumulative net P&L. The entry row has
	// an empty currency/fee; the close row has USDT and a 0.005 fee. Both carry
	// a cumulative net of 0.015 (0.02 estimate − 0.005 fee).
	if !strings.Contains(lines[1], ",,,0.01500000,Binance") || !strings.Contains(lines[2], ",USDT,0.00500000,0.01500000,Binance") {
		t.Fatalf("rows missing fee / cumulative net P&L: %q / %q", lines[1], lines[2])
	}
}

// The trade-log tab renders a table header and a close row's PnL value.
func TestAutoDialogTradeLogTab(t *testing.T) {
	a := testApp()
	a.autoState().Dialog = true
	a.autoTab = 2
	a.autoOrders = []autoOrderLog{
		{Time: "2026-01-01T00:00:00Z", Strategy: "MA", Signal: "Long", Action: "买入", Symbol: "BTCUSDT", Interval: "1h", Amount: 0.002, Price: 100},
		{Time: "2026-01-02T00:00:00Z", Strategy: "MA", Signal: "Exit", Action: "平仓", Symbol: "BTCUSDT", Interval: "1h", Amount: 0.002, Price: 110, Entry: 100, Side: "long", PnL: 0.02, Fee: 0.01, HasPnL: true},
	}
	tt := newTester(a, true)
	tt.Frame()
	for _, want := range []string{"导出 CSV", "标的 / 策略", "盈亏", "累计盈亏", "BTCUSDT · 1h", "+0.02", "+0.01"} {
		if !tt.HasText(want) {
			t.Fatalf("trade-log tab missing %q: %v", want, tt.Texts())
		}
	}
	// The fee column is hidden in the table (kept only in CSV and cumulative math).
	for _, text := range tt.Texts() {
		if text == lang.T("手续费") {
			t.Fatalf("fee column still shown in trade log: %v", tt.Texts())
		}
	}
	// P&L figures carry no currency suffix.
	for _, text := range tt.Texts() {
		if strings.Contains(text, "+0.02 USDT") || strings.Contains(text, "+0.01 USDT") {
			t.Fatalf("P&L still shows a currency unit: %v", tt.Texts())
		}
	}
	shot(t, tt, "auto-trade-log-tab")
}

// The middle column of a trade-log row clips its single-line fields; hovering
// it reveals their full text in a tooltip, including the strategy, signal,
// account and parameters that would not otherwise fit.
func TestAutoDialogTradeLogRowHoverShowsFullText(t *testing.T) {
	a := testApp()
	a.autoState().Dialog = true
	a.autoTab = 2
	longStrategy := "超级趋势均线交叉加仓策略长名称"
	a.autoOrders = []autoOrderLog{{
		Time: "2026-01-01T00:00:00Z", Strategy: longStrategy, Signal: "LongBreakout",
		Action: "买入", Symbol: "BTCUSDT", Interval: "1h", Amount: 0.002, Price: 100,
		Account: "币安真钱主账户A", Params: "fast=12 slow=26 threshold=0.0045",
		SizeBasis: "按账户保证金 1000 USDT 与杠杆 5x 计算",
		Status:    "API 返回 400，订单数量小于最小名义价值 5 USDT",
	}}
	tt := newTester(a, true)
	tt.Frame()
	tt.Frame()
	// A tooltip renders each line as its own node, so count the nodes carrying
	// each clipped field before and after the hover.
	fields := []string{"超级趋势均线交叉加仓策略长名称", "LongBreakout", "币安真钱主账户A", "fast=12 slow=26 threshold=0.0045", "按账户保证金 1000 USDT 与杠杆 5x 计算"}
	countWith := func(substr string) int {
		n := 0
		for _, text := range tt.Texts() {
			if strings.Contains(text, substr) {
				n++
			}
		}
		return n
	}
	before := make(map[string]int, len(fields))
	for _, f := range fields {
		before[f] = countWith(f)
	}
	r, ok := tt.Find("BTCUSDT · 1h")
	if !ok {
		t.Fatalf("no symbol line in row: %v", tt.Texts())
	}
	tt.MoveTo(testPoint(r.X+r.W/2, r.Y+r.H/2))
	tt.Frame()
	tt.Advance(700 * time.Millisecond)
	tt.Frame()
	// The tooltip carries every clipped field, so each shows once more.
	for _, f := range fields {
		if got := countWith(f); got <= before[f] {
			t.Fatalf("hover did not reveal %q (%d -> %d): %v", f, before[f], got, tt.Texts())
		}
	}
	shot(t, tt, "auto-trade-log-row-hover")
}

// A direct API order still pushes the configured signal webhook: an alert
// follows the signal, not the execution channel.
func TestAutoOrderSignalWebhookStatus(t *testing.T) {
	a, f := multiAuto(t)
	a.file = filepath.Join(t.TempDir(), "settings.json")
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body = string(b)
	}))
	defer srv.Close()
	a.webhookHTTP = srv.Client()
	a.set.AutoTrade.SignalHook = true
	a.set.AutoTrade.SignalWebhook = srv.URL
	a.set.AutoTrade.SignalMessage = "{{ticker}} {{signal}} {{id}}"
	a.armAutoTrade()

	run := a.autoState()
	bars := a.cells[0].live()
	sig := pine.StrategySignal{Time: bars[len(bars)-1].T, Kind: "entry", ID: "L", Side: 1,
		Price: 100, SL: math.NaN(), TP: math.NaN()}
	a.autoEntry(run, sig)
	if len(f.places) != 1 || len(a.autoOrders) != 1 {
		t.Fatalf("order/log = %d/%d", len(f.places), len(a.autoOrders))
	}
	o := a.autoOrders[0]
	if !o.HookOn || o.HookID == "" || len(a.autoHooks) != 1 {
		t.Fatalf("running strategy did not push the signal webhook: %+v hooks=%v", o, a.autoHooks)
	}
	if !strings.Contains(body, "BTCUSDT.P") {
		t.Fatalf("signal webhook body = %q", body)
	}

	a.autoState().Dialog = true
	a.autoTab = 2
	tt := newTester(a, true)
	tt.Frame()
	for _, want := range []string{"Webhook 已推送", "信号 Webhook：已启用 · " + srv.URL} {
		if !tt.HasText(want) {
			t.Fatalf("trade log missing %q: %v", want, tt.Texts())
		}
	}
	shot(t, tt, "auto-order-webhook-status")
}

// With the signal webhook off, an order says so and no push is recorded.
func TestAutoOrderSignalWebhookDisabled(t *testing.T) {
	a, f := multiAuto(t)
	a.file = filepath.Join(t.TempDir(), "settings.json")
	a.armAutoTrade()
	run := a.autoState()
	bars := a.cells[0].live()
	sig := pine.StrategySignal{Time: bars[len(bars)-1].T, Kind: "entry", ID: "L", Side: 1,
		Price: 100, SL: math.NaN(), TP: math.NaN()}
	a.autoEntry(run, sig)
	if len(f.places) != 1 || len(a.autoOrders) != 1 {
		t.Fatalf("order/log = %d/%d", len(f.places), len(a.autoOrders))
	}
	o := a.autoOrders[0]
	if o.HookOn || o.HookID != "" || len(a.autoHooks) != 0 {
		t.Fatalf("disabled webhook still recorded: %+v hooks=%v", o, a.autoHooks)
	}
	a.autoState().Dialog = true
	a.autoTab = 2
	tt := newTester(a, true)
	tt.Frame()
	if !tt.HasText("Webhook 未启用") {
		t.Fatalf("trade log did not report disabled webhook: %v", tt.Texts())
	}
}

// A standalone signal webhook records delivery failures without API orders.
func TestAutoStandaloneSignalWebhookFailure(t *testing.T) {
	a, f := multiAuto(t)
	a.file = filepath.Join(t.TempDir(), "settings.json")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	a.webhookHTTP = srv.Client()
	a.set.AutoTrade.SignalHook = true
	a.set.AutoTrade.SignalWebhook = srv.URL
	a.armAutoTrade()
	run := a.autoState()
	a.stopRun(run)
	bars := a.cells[0].live()
	sig := pine.StrategySignal{Time: bars[len(bars)-1].T, Kind: "entry", ID: "L", Side: 1,
		Price: 100, SL: math.NaN(), TP: math.NaN()}
	hookID := a.postSignalAlert(run.Key, run.Symbol, run.Interval, a.autoRunEntry(run), sig, sig.Time)
	h := a.findAutoHook(hookID)
	if h == nil || !h.Done || h.Status != "HTTP 500 Internal Server Error" {
		t.Fatalf("failed push not recorded: %+v", h)
	}
	if len(f.places) != 0 {
		t.Fatal("standalone webhook also submitted an API order")
	}
	if len(a.autoOrders) != 1 || !strings.Contains(a.autoOrders[0].Status, "信号 Webhook 推送失败") {
		t.Fatalf("standalone webhook has no audit record: %+v", a.autoOrders)
	}
	a.autoState().Dialog = true
	a.autoTab = 2
	tt := newTester(a, true)
	tt.Frame()
	if !tt.HasText("推送失败：HTTP 500") {
		t.Fatalf("trade log did not report push failure: %v", tt.Texts())
	}
}

// A pushed strategy signal leaves an audit row even when no API order is ever
// sent. This is the "webhook arrived, records tab empty" case: the chart frame
// alerts independently of the run, so it must journal the signal itself.
func TestSignalWebhookCreatesAuditRecordWithoutOrder(t *testing.T) {
	a, f := multiAuto(t)
	a.file = filepath.Join(t.TempDir(), "settings.json")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	a.webhookHTTP, a.spawn = srv.Client(), func(fn func()) { fn() }
	a.set.AutoTrade.SignalHook, a.set.AutoTrade.SignalWebhook = true, srv.URL
	a.armAutoTrade()
	run := a.autoState()
	a.stopRun(run)
	bars := a.cells[0].live()
	sig := pine.StrategySignal{Time: bars[len(bars)-1].T, Kind: "entry", ID: "L", Side: 1,
		Price: 100, SL: math.NaN(), TP: math.NaN()}
	hookID := a.postSignalAlert(run.Key, run.Symbol, run.Interval, a.autoRunEntry(run), sig, sig.Time)
	if hookID == "" {
		t.Fatal("signal webhook was not recorded")
	}
	if len(f.places) != 0 {
		t.Fatalf("standalone alert submitted %d API orders", len(f.places))
	}
	if len(a.autoOrders) != 1 {
		t.Fatalf("signal audit rows = %d, want 1", len(a.autoOrders))
	}
	o := a.autoOrders[0]
	if o.Sig != hookID || !strings.HasPrefix(o.Status, "待确认：") || !o.HookOn {
		t.Fatalf("signal audit row = %+v, hook=%q", o, hookID)
	}
	a.autoState().Dialog = true
	a.autoTab = 2
	tt := newTester(a, true)
	tt.Frame()
	if !tt.HasText("状态：待确认：") {
		t.Fatalf("records tab did not show the pending signal: %v", tt.Texts())
	}
}

// Hook results survive a restart and are matched back to their signal id.
func TestAutoHookLogPersistence(t *testing.T) {
	dir := t.TempDir()
	a := testApp()
	a.file = filepath.Join(dir, "settings.json")
	a.appendAutoHook(autoHookLog{ID: "id-1", Key: "k", Kind: "signal", Payload: "first", Done: true})
	a.appendAutoHook(autoHookLog{ID: "id-2", Key: "k", Kind: "signal", Payload: "second", Done: true,
		Status: "HTTP 500 Internal Server Error"})
	b, err := os.ReadFile(filepath.Join(dir, "trading", "auto-webhooks.json"))
	if err != nil || !strings.Contains(string(b), "id-2") {
		t.Fatalf("hook log not written: %v %s", err, b)
	}
	c := testApp()
	c.file = a.file
	c.loadAutoHooks()
	if len(c.autoHooks) != 2 {
		t.Fatalf("reloaded hooks = %d, want 2", len(c.autoHooks))
	}
	if h := c.findAutoHook("id-2"); h == nil || h.Payload != "second" || h.Status == "" {
		t.Fatalf("lookup by id failed: %+v", h)
	}
	if h := c.lastAutoHook("k"); h == nil || h.ID != "id-2" {
		t.Fatalf("latest hook = %+v", h)
	}
}

// Restarting a run must replace the stale "已停止" label with "已启动", for
// both the primary run and an extra run.
func TestAutoRunStatusRestart(t *testing.T) {
	a, _ := armedAuto(t)
	a.armAutoTrade()
	if got := a.autoRunStatus(&a.autoTrade); got != "已启动" {
		t.Fatalf("primary status after arm = %q, want 已启动", got)
	}
	a.disarmAutoTrade()
	if got := a.autoRunStatus(&a.autoTrade); got != "已停止" {
		t.Fatalf("primary status after stop = %q, want 已停止", got)
	}
	a.armAutoTrade()
	if got := a.autoRunStatus(&a.autoTrade); got != "已启动" {
		t.Fatalf("primary status after restart = %q, want 已启动", got)
	}

	run := a.newAutoRunOn(a.set.AutoTrade.IndID, "MA", a.symbol, a.interval)
	a.registerRun(run)
	stored := a.findAutoRun(run.Key)
	a.startRun(stored)
	if got := a.autoRunStatus(stored); got != "已启动" {
		t.Fatalf("extra status after start = %q, want 已启动", got)
	}
	a.stopRun(stored)
	if got := a.autoRunStatus(stored); got != "已停止" {
		t.Fatalf("extra status after stop = %q, want 已停止", got)
	}
	a.startRun(stored)
	if got := a.autoRunStatus(stored); got != "已启动" {
		t.Fatalf("extra status after restart = %q, want 已启动", got)
	}
}

// The manager's start/stop buttons must toggle the run and its status text.
func TestAutoManagerStartStopButtons(t *testing.T) {
	a, _ := armedAuto(t)
	// Keep only one run in the manager so the buttons are unambiguous.
	a.autoTrade.On, a.autoTrade.Key, a.autoTrade.Strategy = false, "", ""
	run := a.newAutoRunOn(a.set.AutoTrade.IndID, "MA", a.symbol, a.interval)
	a.registerRun(run)
	stored := a.findAutoRun(run.Key)
	a.stopRun(stored)
	a.autoState().Dialog = true
	a.autoTab = 1
	tt := newTester(a, true)
	tt.Frame()
	if !tt.HasText("启动") {
		t.Fatalf("start button missing: %v", tt.Texts())
	}
	click(t, tt, "启动")
	if !stored.On {
		t.Fatal("start button did not arm the run")
	}
	if !tt.HasText("已启动") {
		t.Fatalf("status after start = %v, want 已启动", tt.Texts())
	}
	shot(t, tt, "auto-manager-started")
	if !tt.HasText("停止") {
		t.Fatalf("stop button missing: %v", tt.Texts())
	}
	click(t, tt, "停止")
	if stored.On {
		t.Fatal("stop button did not disarm the run")
	}
	if !tt.HasText("已停止") {
		t.Fatalf("status after stop = %v, want 已停止", tt.Texts())
	}
	shot(t, tt, "auto-manager-stopped")
}

// Starting a saved row must arm that row's own market, even when the active
// chart is another market with a strategy of the same indicator number.
func TestAutoManagerStartKeepsRowBinding(t *testing.T) {
	a, _ := armedAuto(t)
	a.armAutoTrade()
	btcKey := a.autoTrade.Key
	btcSymbol, btcInterval := a.autoTrade.Symbol, a.autoTrade.Interval
	a.stopRun(&a.autoTrade)

	a.open("ETHUSDT.P", "4h")
	a.loading, a.bars, a.atStart, a.stream = false, fakeBars(600, 4*3_600_000), true, live
	a.addIndicator(kindOfMust(t, "strat_ma_cross"))
	a.set.AutoTrade.IndID = a.indicators[len(a.indicators)-1].ID
	a.autoState().Dialog = true
	a.autoTab = 1

	tt := newTester(a, true)
	tt.Frame()
	click(t, tt, "启动")
	run := a.findAutoRun(btcKey)
	if run == nil {
		t.Fatalf("BTC row was replaced instead of restarted: %v", a.allAutoRuns())
	}
	if !run.On {
		t.Fatalf("BTC row did not start: %s", run.Error)
	}
	if run.Symbol != btcSymbol || run.Interval != btcInterval || run.Key != btcKey {
		t.Fatalf("BTC row was retargeted to %s %s (%s)", run.Symbol, run.Interval, run.Key)
	}
	if other := a.findAutoRun(autoRunKey(a.set.AutoTrade.IndID, "ETHUSDT.P", "4h")); other != nil {
		t.Fatalf("starting the BTC row also armed the active ETH chart: %+v", other)
	}
}

// When the bound chart's interval disappears, the manager must say the run is
// paused rather than showing a healthy "已启动" that never trades.
func TestAutoRunStatusReflectsIntervalSwitch(t *testing.T) {
	a, _ := armedAuto(t)
	a.stopRun(&a.autoTrade)
	a.open("BTCUSDT.P", "1m")
	a.loading, a.bars, a.atStart, a.stream = false, fakeBars(600, 60_000), true, live
	run := a.newAutoRunOn(a.set.AutoTrade.IndID, "MA", a.symbol, a.interval)
	a.registerRun(run)
	stored := a.findAutoRun(run.Key)
	a.startRun(stored)
	if got := a.autoRunStatus(stored); got != "已启动" {
		t.Fatalf("status on 1m chart = %q, want 已启动", got)
	}

	// Same chart cell switched to 1h: the 1m bars are gone.
	a.open("BTCUSDT.P", "1h")
	a.loading, a.bars, a.atStart, a.stream = false, fakeBars(600, 3_600_000), true, live
	a.pollOneAuto(stored)
	if got := a.autoRunStatus(stored); got != "绑定图表周期不可用，已暂停下单" {
		t.Fatalf("status after interval switch = %q, want paused label", got)
	}

	// Switching back restores trading and clears the paused label.
	a.open("BTCUSDT.P", "1m")
	a.loading, a.bars, a.atStart, a.stream = false, fakeBars(600, 60_000), true, live
	a.pollOneAuto(stored)
	if got := a.autoRunStatus(stored); got != "已启动" {
		t.Fatalf("status after switching back = %q, want 已启动", got)
	}
}

// Run bindings survive a settings round trip: both the primary and the extra
// come back stopped, with their binding and order history but no live state.
func TestAutoRunStateRoundTrip(t *testing.T) {
	a, _ := armedAuto(t)
	a.armAutoTrade()
	a.autoTrade.Orders = 3
	a.autoTrade.LastMessage = "已按 Long 信号买入"

	a.addIndicator(kindOfMust(t, "strat_ma_cross")) // a distinct strategy id
	extraID := a.indicators[len(a.indicators)-1].ID
	extra := a.newAutoRunOn(extraID, "RSI", a.symbol, a.interval)
	a.registerRun(extra)
	a.startRun(a.findAutoRun(extra.Key))

	set := a.current()
	post, flush := queuedPoster()
	b := newApplication(set, "", a.bin, post)
	flush()
	if b.autoTrade.On || b.autoTrade.Orders != 3 {
		t.Fatalf("primary not restored stopped: on=%v orders=%d", b.autoTrade.On, b.autoTrade.Orders)
	}
	if b.autoTrade.Key != a.autoTrade.Key || b.autoTrade.Symbol != a.autoTrade.Symbol ||
		b.autoTrade.Interval != a.autoTrade.Interval {
		t.Fatalf("primary binding lost: %+v", b.autoTrade)
	}
	if len(b.autoRuns) != 1 {
		t.Fatalf("extra runs = %d, want 1", len(b.autoRuns))
	}
	er := &b.autoRuns[0]
	if er.On || er.Key != extra.Key || er.Symbol != extra.Symbol {
		t.Fatalf("extra not restored stopped: %+v", er)
	}
	// A restored run must resync instead of replaying: no cursor, queue,
	// seen signals or account identity survive the restart.
	for _, r := range []*autoTradeRuntime{&b.autoTrade, er} {
		if !r.resync || r.LastBarT != 0 || len(r.Queue) != 0 || len(r.Seen) != 0 {
			t.Fatalf("live poll state leaked into restored run: %+v", r)
		}
		if r.Identity.Config.APIKey != "" || r.Identity.Config.Secret != "" {
			t.Fatal("credentials must not be persisted in run state")
		}
	}
}

// A restored run is never armed: even with real trading open, the next poll
// places nothing until the user starts it again.
func TestRestoredRunWaitsForRearm(t *testing.T) {
	a, _ := armedAuto(t)
	a.armAutoTrade()
	post, flush := queuedPoster()
	b := newApplication(a.current(), "", a.bin, post)
	flush()
	if b.autoTrade.On {
		t.Fatal("restored run must be stopped")
	}
	b.pollAutoTrade()
	if b.autoTrade.Orders != 0 || b.autoTrade.LastMessage != "已停止" {
		t.Fatalf("restored run traded on its own: orders=%d msg=%q", b.autoTrade.Orders, b.autoTrade.LastMessage)
	}
}

// Run states survive writing and reading the actual settings file, without
// leaking credentials into it.
func TestAutoRunStateFileRoundTrip(t *testing.T) {
	a, _ := armedAuto(t)
	a.armAutoTrade()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	a.trading.Profiles = []trading.Config{{
		ID: "acct", Name: "acct", Exchange: trading.Binance, Market: trading.Perpetual,
		APIKey: "super-secret-key", Secret: "super-secret-value",
	}}
	a.save()
	data, err := os.ReadFile(a.file)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "super-secret-key") || strings.Contains(string(data), "super-secret-value") {
		t.Fatal("settings file leaked account credentials")
	}
	set := loadSettings(a.file)
	if len(set.AutoTrade.Runs) != 1 {
		t.Fatalf("run state not in settings file: %+v", set.AutoTrade.Runs)
	}
	post, flush := queuedPoster()
	b := newApplication(set, a.file, a.bin, post)
	flush()
	if b.autoTrade.On || b.autoTrade.Symbol != a.autoTrade.Symbol {
		t.Fatal("run binding not restored from settings file")
	}
	// The manager shows the restored run as stopped.
	b.autoState().Dialog = true
	b.autoTab = 1
	tt := newTester(b, true)
	tt.Frame()
	if !tt.HasText("已停止") {
		t.Fatalf("manager does not show restored status: %v", tt.Texts())
	}
}

// A run keeps working after its chart moves to a hidden tab. The poll looks
// up the run's own cell across every tab instead of the visible a.cells, so
// switching tabs cannot pause a live strategy or drop its signals.
func TestAutoRunSurvivesTabSwitch(t *testing.T) {
	a, _ := multiAuto(t)
	a.armAutoTrade()
	run := a.autoState()
	btcBars := a.tabs[a.set.Tab].cells[0].live()
	closed := btcBars[len(btcBars)-1].T

	// The ETH chart on the second cell carries a different strategy. Add a
	// new tab and switch to it: the BTC run's chart is now on a hidden tab.
	a.addTab(tabSettings{})
	if len(a.tabs) < 2 || a.set.Tab == 0 {
		t.Fatalf("tab switch not set up: tabs=%d shown=%d", len(a.tabs), a.set.Tab)
	}
	// Drop every chart from the visible tab so a.cells cannot hold the run's
	// market at all; only allCells can find it now.
	a.cells = nil

	gotClosed, gotPrev, ok := a.runBarTimes(run)
	if !ok {
		t.Fatal("run lost its bars after the tab switch")
	}
	// The newest bar may still be forming; runBarTimes reports the last
	// closed one, which can be the bar before it.
	if gotClosed <= 0 || gotClosed > closed {
		t.Fatalf("closed bar %d out of range (newest %d)", gotClosed, closed)
	}
	_ = gotPrev
	// The run's strategy is still found on the hidden tab's chart.
	cl := a.autoRunCell(run)
	if cl == nil || cl.symbol != run.Symbol || cl.interval != run.Interval {
		t.Fatalf("run cell lost after tab switch: %+v", cl)
	}
	e := a.autoRunEntry(run)
	if e.ind == nil || e.ind.ID != run.IndID {
		t.Fatalf("run strategy lost after tab switch: %+v", e)
	}
}

// Two charts of the same market and interval can carry different strategies.
// A run must follow the chart holding its own indicator, not the first chart
// of that market: otherwise the first chart's missing script yields no signal
// even though the run's strategy is on the second.
func TestAutoRunPicksChartByIndicator(t *testing.T) {
	a, _ := multiAuto(t)
	// A second BTC 1h chart with a different indicator id, placed first.
	dup := newCell(a.cells[0].saved(), a.set.Chart)
	dup.symbol, dup.interval = a.cells[0].symbol, a.cells[0].interval
	dup.bars = a.cells[0].bars
	dup.indicators = []indicator{{ID: a.cells[0].indicators[0].ID + 100, Kind: "strat_ma_cross"}}
	a.cells = append([]*cell{dup}, a.cells...)
	a.set.Tab = 0
	if len(a.tabs) > 0 {
		a.tabs[0].cells = a.cells
	}

	run := a.autoState()
	run.IndID = a.cells[1].indicators[0].ID // the original chart's strategy
	run.Symbol, run.Interval = a.cells[1].symbol, a.cells[1].interval

	cl := a.autoRunCell(run)
	if cl != a.cells[1] {
		t.Fatalf("run bound to the wrong chart: want the second, got %p (cells %p %p)", cl, a.cells[0], a.cells[1])
	}
	bars := cl.live()
	if len(bars) == 0 {
		t.Fatal("bound chart has no bars")
	}
	signals := a.runSignals(run)
	if len(signals) == 0 {
		t.Fatal("run's strategy on the second chart produced no signals")
	}
	entry := a.autoRunEntry(run)
	if entry.ind == nil || entry.ind.ID != run.IndID {
		t.Fatalf("autoRunEntry picked the wrong strategy: %+v", entry)
	}
}

// A query that started before an order must not overwrite the post-order
// account snapshot when it finally returns. Without a generation bump a slow
// balances reply can put the old free balance back and make the next signal
// size against money that is already committed.
func TestStaleAutoAccountSnapshotDiscardedAfterOrder(t *testing.T) {
	a, _ := multiAuto(t)
	a.armAutoTrade()
	cfg := a.autoState().Cfg.Account
	st := a.autoAccountStateFor(cfg)
	st.Balances = []trading.Balance{{Asset: "USDT", Total: "500", Free: "500"}}
	st.Updated = time.Time{}

	var query func()
	a.spawn = func(fn func()) { query = fn }
	a.refreshAutoAccounts()
	if query == nil {
		t.Fatal("no account query was started")
	}
	a.invalidateAutoAccount(cfg)
	query() // the pre-order reply arrives after the order callback
	if !st.Updated.IsZero() {
		t.Fatalf("stale query refreshed the account: updated=%v", st.Updated)
	}
	if len(st.Balances) != 1 || st.Balances[0].Free != "500" {
		t.Fatalf("stale balances overwrote post-order state: %+v", st.Balances)
	}
	if st.Querying {
		t.Fatal("invalidation left the account cache permanently querying")
	}
}

// Creating a run from the manager must honour the dialog's order cap and
// freeze it into that new run; restarting an existing run must not re-read the
// dialog. A stale entry counter would silently block every entry.
func TestArmRunAppliesCapAndResetsEntries(t *testing.T) {
	a, _ := multiAuto(t)
	a.armAutoTrade()
	cand := a.newAutoRunOn(a.cells[1].indicators[0].ID, "ETH MA", "ETHUSDT.P", "4h")
	atMaxOrders = "2"
	defer func() { atMaxOrders = "" }()
	a.addCandidate(*cand)
	run := a.findAutoRun(cand.Key)
	if run == nil {
		t.Fatal("candidate was not registered")
	}
	run.Entries = 7
	atMaxOrders = "9" // a later global edit must not reach the created run
	if !a.armRun(run) {
		t.Fatalf("re-arm failed: %s", run.Error)
	}
	if run.Entries != 0 {
		t.Fatalf("entry counter not reset: %d", run.Entries)
	}
	if run.Cfg.MaxOrders != 2 || a.set.AutoTrade.MaxOrders != 2 {
		t.Fatalf("order cap not frozen: run=%d settings=%d", run.Cfg.MaxOrders, a.set.AutoTrade.MaxOrders)
	}
}

// Restarting a saved run from the manager must keep that run's market,
// interval and strategy. Only creating a new run may read the active chart.
func TestManagerRestartKeepsExistingBinding(t *testing.T) {
	a, _ := multiAuto(t)
	a.armAutoTrade()
	key, indID := a.autoTrade.Key, a.autoTrade.IndID
	strategy := a.autoTrade.Strategy
	if key == "" {
		t.Fatal("primary run was not armed")
	}
	a.stopRun(&a.autoTrade)

	// The user switches to ETH and selects its strategy in the settings tab.
	ethID := a.cells[1].indicators[0].ID
	a.set.AutoTrade.IndID = ethID
	a.active, a.cell = 1, a.cells[1]

	a.startRun(&a.autoTrade)
	if !a.autoTrade.On {
		t.Fatalf("saved run did not restart: %s", a.autoTrade.Error)
	}
	if a.autoTrade.Symbol != "BTCUSDT.P" || a.autoTrade.Interval != "1h" ||
		a.autoTrade.IndID != indID || a.autoTrade.Key != key || a.autoTrade.Strategy != strategy {
		t.Fatalf("manager restart rebound the run: %s %s ind=%d key=%s strategy=%q",
			a.autoTrade.Symbol, a.autoTrade.Interval, a.autoTrade.IndID, a.autoTrade.Key, a.autoTrade.Strategy)
	}
}

// A per-run cap must survive a manager restart even when the settings dialog's
// global input buffer still holds another value.
func TestManagerRestartKeepsRunMaxOrders(t *testing.T) {
	a, _ := multiAuto(t)
	a.armAutoTrade()
	settings := a.autoSettingsFor(&a.autoTrade)
	settings.MaxOrders = 1
	a.autoTrade.Edit = &settings
	a.stopRun(&a.autoTrade)

	atMaxOrders = "9"
	defer func() { atMaxOrders = "" }()
	a.startRun(&a.autoTrade)
	if !a.autoTrade.On {
		t.Fatalf("run did not restart: %s", a.autoTrade.Error)
	}
	if a.autoTrade.Cfg.MaxOrders != 1 {
		t.Fatalf("per-run cap overwritten: got %d, want 1", a.autoTrade.Cfg.MaxOrders)
	}
	if a.set.AutoTrade.MaxOrders == 9 {
		t.Fatal("restarting a saved run wrote the global dialog cap")
	}
}

// An edited run must use its own parameters on the next arm, not the global
// dialog values, and must pick up a second edit after it is re-armed.
func TestEditedRunUsesNewSettingsOnRearm(t *testing.T) {
	a, _ := multiAuto(t)
	cand := a.newAutoRunOn(a.cells[1].indicators[0].ID, "ETH MA", "ETHUSDT.P", "4h")
	a.addCandidate(*cand)
	run := a.findAutoRun(cand.Key)
	if run == nil {
		t.Fatal("candidate was not registered")
	}
	run.Edit = &autoRunSettings{SizeMode: "fixed", Amount: "0.004", SL: "100", MaxOrders: 3, AccountID: "acct"}
	if !a.armRun(run) {
		t.Fatalf("first arm failed: %s", run.Error)
	}
	if run.Cfg.Amount != "0.004" || run.Cfg.MaxOrders != 3 || run.Cfg.SL != "100" {
		t.Fatalf("first arm ignored edit: %+v", run.Cfg)
	}
	if run.Cfg.Account.ID != "acct" {
		t.Fatalf("edited account not frozen: %+v", run.Cfg.Account)
	}
	a.stopRun(run)

	edited := *run.Edit
	edited.Amount, edited.MaxOrders, edited.SL = "0.006", 5, ""
	run.Edit = &edited
	if !a.armRun(run) {
		t.Fatalf("second arm failed: %s", run.Error)
	}
	if run.Cfg.Amount != "0.006" || run.Cfg.MaxOrders != 5 || run.Cfg.SL != "" {
		t.Fatalf("second arm ignored edit: %+v", run.Cfg)
	}
	if run.Entries != 0 {
		t.Fatal("re-arm did not reset entries")
	}
}

// Edit settings and deletions survive a settings round-trip; a run that is
// still armed cannot be removed from the manager.
func TestRunEditPersistsAndDeleteRequiresStop(t *testing.T) {
	a, _ := multiAuto(t)
	cand := a.newAutoRunOn(a.cells[1].indicators[0].ID, "ETH MA", "ETHUSDT.P", "4h")
	a.addCandidate(*cand)
	run := a.findAutoRun(cand.Key)
	run.Edit = &autoRunSettings{SizeMode: "fixed", Amount: "0.007", AccountID: "acct"}
	a.armRun(run)

	a.deleteAutoRun(run)
	if a.findAutoRun(cand.Key) == nil {
		t.Fatal("armed run was deleted")
	}
	a.stopRun(run)
	saved := a.current()
	a.set = saved
	a.restoreAutoRuns()
	restored := a.findAutoRun(cand.Key)
	if restored == nil || restored.Edit == nil || restored.Edit.Amount != "0.007" || restored.Edit.AccountID != "acct" {
		t.Fatalf("edited settings lost after restore: %+v", restored)
	}
	a.deleteAutoRun(restored)
	if a.findAutoRun(cand.Key) != nil {
		t.Fatal("stopped run was not deleted")
	}
	if len(saved.AutoTrade.Runs) == 0 {
		t.Fatal("save did not capture any runs")
	}
}

// "Apply to live" used to change the bound indicator id without stopping an
// armed run, so the old run silently switched to the new script's signals.
func TestApplyToLiveStopsArmedRun(t *testing.T) {
	a, _ := armedAuto(t)
	a.addIndicator(kindOfMust(t, "strat_ma_cross"))
	second := a.indicators[len(a.indicators)-1].ID
	a.stratOpen, a.stratID = true, second
	tt := newTester(a, true)
	tt.Frame()
	click(t, tt, "应用到实盘")
	if a.autoTrade.On {
		t.Fatal("armed run stayed on after applying a different strategy")
	}
	if a.set.AutoTrade.IndID != second {
		t.Fatalf("new strategy not bound: %d, want %d", a.set.AutoTrade.IndID, second)
	}
	if !strings.Contains(a.autoTrade.LastMessage, "策略已切换") {
		t.Fatalf("no explanation for the stopped run: %q", a.autoTrade.LastMessage)
	}
}

// The settings page's stop button must stop every run, not only the primary:
// leaving a background run armed while the dialog says "stopped" would keep
// placing real orders.
func TestDisarmStopsAllRuns(t *testing.T) {
	a, _ := multiAuto(t)
	a.armAutoTrade()
	cand := a.newAutoRunOn(a.cells[1].indicators[0].ID, "ETH MA", "ETHUSDT.P", "4h")
	a.addCandidate(*cand)
	if n := len(a.runningAutoRuns()); n != 2 {
		t.Fatalf("running runs before stop = %d, want 2", n)
	}
	a.disarmAutoTrade()
	if n := len(a.runningAutoRuns()); n != 0 {
		t.Fatalf("running runs after stop = %d, want 0", n)
	}
}

// A rejected order stays in the records tab for audit, but the manager must
// not show it as a filled trade in the run's count or last-activity message.
func TestAutoRunActivityIgnoresRejectedOrders(t *testing.T) {
	a, _ := multiAuto(t)
	a.file = filepath.Join(t.TempDir(), "settings.json")
	a.armAutoTrade()
	run := &a.autoTrade

	a.appendAutoOrder(autoOrderLog{
		Key: run.Key, Strategy: run.Strategy, Signal: "bad", Action: lang.T("买入"),
		Symbol: run.Symbol, Interval: run.Interval, Amount: 1, Price: 100,
		Status: lang.T("账户尚未就绪，订单未提交"),
	})
	acceptedAt := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339)
	a.appendAutoOrder(autoOrderLog{
		Time: acceptedAt, Key: run.Key, Strategy: run.Strategy, Signal: "good", Action: lang.T("买入"),
		Symbol: run.Symbol, Interval: run.Interval, Amount: 1, Price: 100,
	})

	orders, lastAt, msg := a.autoRunActivity(run)
	if orders != 1 {
		t.Fatalf("manager order count = %d, want only the accepted order", orders)
	}
	if lastAt.IsZero() || lastAt.Format(time.RFC3339) != acceptedAt {
		t.Fatalf("last activity time = %v, want %s", lastAt, acceptedAt)
	}
	if !strings.Contains(msg, "已提交 good 信号买入请求") || strings.Contains(msg, "bad") {
		t.Fatalf("last activity message = %q, want the accepted signal only", msg)
	}
	if len(a.autoOrders) != 2 {
		t.Fatalf("rejected order dropped from records: %d", len(a.autoOrders))
	}
}

// Percent sizing must use the exchange's available-to-open margin for the
// symbol's margin mode, not the wallet-style "available" amount. On Bitget
// classic these differ: the wallet figure can be smaller because it excludes
// margin released from unrealized PnL, which is what the account page shows.
func TestAutoBalanceUsesOpenMargin(t *testing.T) {
	a, _ := armedAuto(t)
	run := a.autoState()
	st := a.autoAccountStateFor(run.Cfg.Account)
	st.Config.Market = trading.Perpetual
	st.MarginMode = "cross"
	st.Balances = []trading.Balance{{
		Asset: "USDT", Free: "180", Total: "180.5", CrossOpen: "10580.56", IsoOpen: "9400.25",
	}}

	_, free, _ := a.autoBalance(st, "BTCUSDT")
	if math.Abs(free-10580.56) > 1e-6 {
		t.Fatalf("cross free = %v, want 10580.56", free)
	}
	st.MarginMode = "isolated"
	_, free, _ = a.autoBalance(st, "BTCUSDT")
	if math.Abs(free-9400.25) > 1e-6 {
		t.Fatalf("isolated free = %v, want 9400.25", free)
	}

	// A position's own mode takes precedence over the account-level setting.
	st.MarginMode = "cross"
	st.Positions = []trading.Position{{Symbol: "BTCUSDT", MarginMode: "isolated"}}
	_, free, _ = a.autoBalance(st, "BTCUSDT")
	if math.Abs(free-9400.25) > 1e-6 {
		t.Fatalf("position mode free = %v, want 9400.25", free)
	}
	// A different symbol must not borrow that position's mode.
	_, free, _ = a.autoBalance(st, "ETHUSDT")
	if math.Abs(free-10580.56) > 1e-6 {
		t.Fatalf("other symbol free = %v, want 10580.56", free)
	}

	// A missing figure for the selected mode falls back to the wallet amount,
	// never to the other mode's (cross margin may include position offset).
	st.Positions = nil
	st.Balances = []trading.Balance{{Asset: "USDT", Free: "180", CrossOpen: "10580.56"}}
	st.MarginMode = "isolated"
	_, free, _ = a.autoBalance(st, "BTCUSDT")
	if math.Abs(free-180) > 1e-6 {
		t.Fatalf("isolated fallback free = %v, want wallet 180", free)
	}

	// Spot has no separate open-able figure: always use the wallet amount.
	st.Config.Market = trading.Spot
	_, free, _ = a.autoBalance(st, "BTCUSDT")
	if math.Abs(free-180) > 1e-6 {
		t.Fatalf("spot free = %v, want wallet available 180", free)
	}
}

func TestOpenMarginTextShowsBothModes(t *testing.T) {
	b := trading.Balance{Asset: "USDT", Free: "180", CrossOpen: "10580.56", IsoOpen: "9400.25"}
	got := balanceOpenMarginText(b)
	if !strings.Contains(got, "10580.56") || !strings.Contains(got, "9400.25") {
		t.Fatalf("open margin text = %q, want both modes", got)
	}
	if got := balanceOpenMarginText(trading.Balance{Free: "180"}); got != "180" {
		t.Fatalf("wallet fallback = %q, want 180", got)
	}
}

// A run's edited notification and signal-alert settings must be frozen at
// arm time and used by its own alerts, even after the global dialog changes.
func TestRunEditFreezesNotificationAndSignalAlerts(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
	}))
	defer srv.Close()

	a, _ := multiAuto(t)
	cand := a.newAutoRunOn(a.cells[1].indicators[0].ID, "ETH MA", "ETHUSDT.P", "4h")
	a.addCandidate(*cand)
	run := a.findAutoRun(cand.Key)
	run.Edit = &autoRunSettings{
		SizeMode: "fixed", Amount: "0.007", AccountID: "acct",
		NotifyOn: true, NotifyWebhook: srv.URL,
		SignalHook: true, SignalWebhook: "https://hook.invalid/run",
		SignalMessage: `{"run":"eth","contracts":"{{live_amount}}"}`,
	}
	if !a.armRun(run) {
		t.Fatalf("arm failed: %s", run.Error)
	}
	if !run.Cfg.NotifyOn || run.Cfg.NotifyWebhook != srv.URL ||
		!run.Cfg.SignalHook || run.Cfg.SignalWebhook != "https://hook.invalid/run" {
		t.Fatalf("run did not freeze its alerts: %+v", run.Cfg)
	}
	// A later global edit must not retarget this run's alerts.
	a.set.TradeNotify.On, a.set.TradeNotify.Webhook = false, "https://notify.invalid/global"
	a.set.AutoTrade.SignalHook, a.set.AutoTrade.SignalWebhook = false, "https://hook.invalid/global"
	if enabled, why := a.signalHookState(run.Key); !enabled {
		t.Fatalf("running strategy did not use its own signal webhook: %s", why)
	}
	a.stopRun(run)
	if enabled, why := a.signalHookState(run.Key); !enabled {
		t.Fatalf("run's own signal webhook not used after stop: %s", why)
	}
	msg := a.signalAlertMessageOn(pine.StrategySignal{Kind: "entry", Side: 1, Price: 100},
		a.autoRunEntry(run), time.Now().UnixMilli(), run.Symbol, run.Interval)
	if !strings.Contains(msg, `"run":"eth"`) {
		t.Fatalf("run's message template not used: %q", msg)
	}

	a.webhookHTTP, a.spawn = srv.Client(), func(fn func()) { fn() }
	a.notifyRealTrade(realAction{
		Kind: "entry", Auto: true, RunKey: run.Key,
		Notify: notifySettings{On: true, Webhook: run.Cfg.NotifyWebhook}, NotifyCustom: true,
	}, "filled", nil)
	if hits != 1 {
		t.Fatalf("notification webhook hits = %d, want 1 (must not use the global URL)", hits)
	}
}

// Runs are isolated by API account: the same chart strategy can be armed on
// two accounts at once, and a second run on either account is refused.
func TestAutoRunSameSymbolOnDistinctAccounts(t *testing.T) {
	a, _ := multiAuto(t)
	other := trading.Config{ID: "second", Name: "second", Exchange: trading.Binance,
		Market: trading.Perpetual, APIKey: "key-2", Secret: "secret-2"}
	a.trading.Profiles = append(a.trading.Profiles, other)

	a.armAutoTrade()
	first := a.autoState()
	if !first.On {
		t.Fatalf("primary did not arm: %s", first.Error)
	}
	second := a.newAutoRunOn(a.set.AutoTrade.IndID, "same strategy, other account", a.symbol, a.interval, "second")
	if !a.armRun(second) {
		t.Fatalf("second account cannot run the same market: %s", second.Error)
	}
	if first.Key == second.Key {
		t.Fatalf("two accounts share a run key: %s", first.Key)
	}
	if !a.autoTrade.On || !second.On {
		t.Fatalf("both accounts must stay armed: primary=%v second=%v", a.autoTrade.On, second.On)
	}
	if runs := a.findAutoRunsForChart(a.set.AutoTrade.IndID, a.symbol, a.interval); len(runs) != 2 {
		t.Fatalf("chart signal found %d runs, want 2", len(runs))
	}
	third := a.newAutoRunOn(a.set.AutoTrade.IndID, "duplicate", a.symbol, a.interval, "second")
	if a.armRun(third) {
		t.Fatal("second run on the same account and market was armed")
	}
	if !strings.Contains(third.Error, "账户") || !strings.Contains(third.Error, "已有运行中的策略") {
		t.Fatalf("conflict reason = %q", third.Error)
	}
}

// Switching an edited run to an account already trading its market must be
// rejected before the new account and key are saved.
func TestAutoRunAccountSwitchChecksConflict(t *testing.T) {
	a, _ := multiAuto(t)
	other := trading.Config{ID: "second", Name: "second", Exchange: trading.Binance,
		Market: trading.Perpetual, APIKey: "key-2", Secret: "secret-2"}
	thirdParty := trading.Config{ID: "third", Name: "third", Exchange: trading.Binance,
		Market: trading.Perpetual, APIKey: "key-3", Secret: "secret-3"}
	a.trading.Profiles = append(a.trading.Profiles, other, thirdParty)

	a.armAutoTrade()
	second := a.newAutoRunOn(a.set.AutoTrade.IndID, "other account", a.symbol, a.interval, "second")
	if !a.armRun(second) {
		t.Fatalf("second account cannot arm: %s", second.Error)
	}
	first := a.autoState()
	settings := a.autoSettingsFor(first)
	settings.AccountID = "second"
	probe := *first
	probe.AccountID, probe.Edit = "second", &settings
	cfg, err := a.runCfg(&probe)
	if err != nil {
		t.Fatal(err)
	}
	probe.Cfg = cfg
	if a.conflictingAutoRun(&probe, first) == nil {
		t.Fatal("switching to an account already trading this market was allowed")
	}
	settings.AccountID = "third"
	probe.AccountID, probe.Edit = "third", &settings
	cfg, err = a.runCfg(&probe)
	if err != nil {
		t.Fatal(err)
	}
	probe.Cfg = cfg
	if a.conflictingAutoRun(&probe, first) != nil {
		t.Fatal("a free account was treated as a conflict")
	}
}

// A saved run with no account selection is pinned to the default API account
// and its old chart-only key is upgraded to an account-scoped key.
func TestAutoRunLegacyKeyMigratesToDefaultAccount(t *testing.T) {
	a, _ := multiAuto(t)
	a.set.AutoTrade.AccountID = ""
	a.set.AutoTrade.Runs = []autoRunState{{
		Key: autoRunKey(7, "BTCUSDT.P", "1h"), IndID: 7,
		Symbol: "BTCUSDT.P", Interval: "1h", Strategy: "legacy", Primary: true,
	}}
	a.restoreAutoRuns()
	run := &a.autoTrade
	if run.AccountID != "acct" {
		t.Fatalf("legacy run account = %q, want default acct", run.AccountID)
	}
	if want := autoRunKeyForAccount(7, "BTCUSDT.P", "1h", "acct"); run.Key != want {
		t.Fatalf("legacy run key = %q, want %q", run.Key, want)
	}
	cfg, err := a.runCfg(run)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Account.ID != "acct" {
		t.Fatalf("legacy run would trade account %q, want acct", cfg.Account.ID)
	}
}

// The add-strategy pane is split like the exchange API page: accounts on the
// left, that account's strategies on the right, with an explicit selection.
func TestAddStrategyPaneSplitByAccount(t *testing.T) {
	a, _ := multiAuto(t)
	cfgB := a.trading.Profiles[0]
	cfgB.ID, cfgB.Name, cfgB.APIKey = "acct-b", "Second account", "key-b"
	a.trading.Profiles = append(a.trading.Profiles, cfgB)
	a.autoAddAccountID = "acct-b"
	a.autoState().Dialog = true
	a.autoTab = 1
	tt := newTester(a, true)
	tt.Frame()
	if !tt.HasText("选择 API 账户") || !tt.HasText("可添加策略") {
		t.Fatalf("two-pane add section missing: %v", tt.Texts())
	}
	if !tt.HasText("Second account ·") {
		t.Fatalf("right pane did not show the selected account: %v", tt.Texts())
	}
	if !tt.HasText("默认") {
		t.Fatalf("default-account badge missing: %v", tt.Texts())
	}
	if !tt.HasText("Binance · USDT 永续 · 实盘") {
		t.Fatalf("account card does not describe what it trades: %v", tt.Texts())
	}
}

// Clicking an account in the add pane must repaint both cards and the right
// list. The retained-mode view only rebuilds when the click publishes.
func TestAddStrategyAccountClickRepaints(t *testing.T) {
	a, _ := multiAuto(t)
	cfgB := a.trading.Profiles[0]
	cfgB.ID, cfgB.Name, cfgB.APIKey = "acct-b", "Second account", "key-b"
	a.trading.Profiles = append(a.trading.Profiles, cfgB)
	a.autoAddAccountID = "acct-b"
	a.autoState().Dialog = true
	a.autoTab = 1
	tt := newTester(a, true)
	tt.Frame()
	if !tt.HasText("Second account ·") {
		t.Fatalf("second account not selected initially: %v", tt.Texts())
	}

	click(t, tt, "acct · USDT 永续 · 实盘")
	if a.autoAddAccountID != "acct" {
		t.Fatalf("account click selected %q, want acct", a.autoAddAccountID)
	}
	if !tt.HasText("acct · USDT 永续 · 实盘 · 可添加策略（2）") {
		t.Fatalf("right pane did not repaint after account click: %v", tt.Texts())
	}
}

// The inline run editor's Save and Cancel close the editor. Without a publish
// the model changes but the dialog keeps showing the old editor.
func TestAutoRunEditorSaveAndCancelRepaint(t *testing.T) {
	a, _ := multiAuto(t)
	run := &a.autoTrade
	run.IndID = a.set.AutoTrade.IndID
	run.Symbol, run.Interval, run.AccountID = "BTCUSDT.P", "1h", "acct"
	run.Key = autoRunKeyForAccount(run.IndID, run.Symbol, run.Interval, run.AccountID)
	run.Strategy = "双均线交叉策略"
	run.EditDraft = a.autoSettingsFor(run)
	a.autoState().Dialog = true
	a.autoTab = 1
	tt := newTester(a, true)
	tt.Frame()
	click(t, tt, "编辑")
	if !run.EditOpen {
		t.Fatal("edit button did not open the editor")
	}
	if !tt.HasText("修改后需重新启动该策略才会生效") {
		t.Fatalf("editor not shown after edit: %v", tt.Texts())
	}

	// The editor grows taller than the dialog; bring its action row into view.
	tt.Scroll(ui.Point{X: 400, Y: 400}, 0, 1200)
	tt.Frame()
	click(t, tt, "取消")
	if run.EditOpen {
		t.Fatal("cancel left the editor open")
	}
	if tt.HasText("修改后需重新启动该策略才会生效") {
		t.Fatalf("editor still visible after cancel: %v", tt.Texts())
	}

	run.EditOpen = true
	a.publishUI()
	tt.Frame()
	click(t, tt, "固定数量")
	if run.EditDraft.SizeMode != "fixed" {
		t.Fatalf("size mode = %q, want fixed", run.EditDraft.SizeMode)
	}
	t.Logf("account menu=%v editOpen=%v has account option=%v", run.AccountMenu, run.EditOpen, tt.HasText("API 默认账户"))
	if r, ok := tt.Find("保存"); ok {
		t.Logf("save rect before scroll: %+v", r)
	} else {
		t.Log("save not found before scroll")
	}
	tt.Scroll(ui.Point{X: 400, Y: 400}, 0, 1200)
	tt.Frame()
	if r, ok := tt.Find("保存"); ok {
		t.Logf("save rect after scroll: %+v", r)
	} else {
		t.Log("save not found after scroll")
	}
	click(t, tt, "保存")
	if run.EditOpen {
		t.Fatal("save left the editor open")
	}
	if run.Edit == nil || run.Edit.SizeMode != "fixed" {
		t.Fatalf("saved draft = %+v, want fixed size mode", run.Edit)
	}
	if tt.HasText("修改后需重新启动该策略才会生效") {
		t.Fatalf("editor still visible after save: %v", tt.Texts())
	}
}

// Switching the API account in the inline editor must repaint the menu button
// and, once saved, the account shown in the running-strategy row.
func TestAutoRunEditorAccountSwitchRepaints(t *testing.T) {
	a, _ := multiAuto(t)
	cfgB := a.trading.Profiles[0]
	cfgB.ID, cfgB.Name, cfgB.APIKey = "acct-b", "Second account", "key-b"
	a.trading.Profiles = append(a.trading.Profiles, cfgB)
	run := &a.autoTrade
	run.IndID = a.set.AutoTrade.IndID
	run.Symbol, run.Interval, run.AccountID = "BTCUSDT.P", "1h", "acct"
	run.Key = autoRunKeyForAccount(run.IndID, run.Symbol, run.Interval, run.AccountID)
	run.Strategy = "双均线交叉策略"
	run.EditDraft = a.autoSettingsFor(run)
	a.autoState().Dialog = true
	a.autoTab = 1
	tt := newTester(a, true)
	tt.Frame()
	click(t, tt, "编辑")
	if !run.EditOpen {
		t.Fatal("edit button did not open the editor")
	}

	click(t, tt, "acct · USDT 永续 · 实盘")
	click(t, tt, "Second account · USDT 永续 · 实盘")
	if run.EditDraft.AccountID != "acct-b" {
		t.Fatalf("picked account = %q, want acct-b", run.EditDraft.AccountID)
	}
	if !tt.HasText("Second account · USDT 永续 · 实盘") {
		t.Fatalf("account menu button label did not repaint: %v", tt.Texts())
	}

	tt.Scroll(ui.Point{X: 400, Y: 400}, 0, 1200)
	tt.Frame()
	click(t, tt, "保存")
	if run.EditOpen {
		t.Fatal("save left the editor open")
	}
	if run.AccountID != "acct-b" {
		t.Fatalf("saved account = %q, want acct-b", run.AccountID)
	}
	if !tt.HasText("Second account") {
		t.Fatalf("running row did not show the saved account: %v", tt.Texts())
	}
}

// Adding a candidate must immediately create a row in the running list.
func TestAddCandidateAppearsInRunList(t *testing.T) {
	a, _ := multiAuto(t)
	a.autoState().Dialog = true
	a.autoTab = 1
	tt := newTester(a, true)
	tt.Frame()
	before := len(a.allAutoRuns())
	click(t, tt, "添加")
	if got := len(a.allAutoRuns()); got != before+1 {
		t.Fatalf("runs after add = %d, want %d", got, before+1)
	}
	if !tt.HasText("1 个") {
		t.Fatalf("running count did not repaint: %v", tt.Texts())
	}
	if !tt.HasText("双均线交叉策略 BTCUSDT.P 1h") {
		t.Fatalf("new run row missing: %v", tt.Texts())
	}
}

// Adding a strategy must bring the manager back to the top of its scroll
// area: the new run is listed first and the user should see it without
// having to scroll up. With enough runs to overflow the dialog body, scroll
// down, add one, and assert the body snapped back to the top.
func TestAddCandidateScrollsManagerToTop(t *testing.T) {
	a, _ := multiAuto(t)
	names := []string{"策略甲", "策略乙", "策略丙", "策略丁", "策略戊", "策略己", "策略庚", "策略辛"}
	syms := []string{"AAAUSDT.P", "BBBUSDT.P", "CCCUSDT.P", "DDDUSDT.P", "EEEUSDT.P", "FFFUSDT.P", "GGGUSDT.P", "HHHUSDT.P"}
	for i, name := range names {
		r := a.newAutoRunOn(int64(100+i), name, syms[i], "1h")
		a.autoRuns = append(a.autoRuns, *r)
	}
	a.autoState().Dialog = true
	a.autoTab = 1
	tt := newTester(a, true)
	tt.Frame()
	tt.Frame()

	top, ok := tt.Find("添加策略")
	if !ok {
		t.Fatal("no 添加策略 heading")
	}
	// Scroll the dialog body down; the heading moves up.
	tt.Scroll(testPoint(660, 400), 0, 2000)
	tt.Frame()
	scrolled, _ := tt.Find("添加策略")
	if scrolled.Y >= top.Y-20 {
		t.Fatalf("dialog body did not scroll: heading y %.1f -> %.1f", top.Y, scrolled.Y)
	}

	click(t, tt, "添加")
	if a.autoScrollTop {
		t.Fatal("scroll-to-top flag was not consumed on rebuild")
	}
	after, _ := tt.Find("添加策略")
	// Back at the top: the heading sits at (or below) its original natural
	// position, never still scrolled up. One more run only pushes it down.
	if after.Y < top.Y-2 {
		t.Fatalf("manager did not scroll back to top: heading y %.1f, want >= %.1f", after.Y, top.Y)
	}
}

// The add-strategy pane filters its right-hand list by chart period, so a
// busy account with many charts can be narrowed to one timeframe.
func TestAddStrategyIntervalFilter(t *testing.T) {
	a, _ := multiAuto(t)
	cfgB := a.trading.Profiles[0]
	cfgB.ID, cfgB.Name, cfgB.APIKey = "acct-b", "Second account", "key-b"
	a.trading.Profiles = append(a.trading.Profiles, cfgB)
	a.autoAddAccountID, a.autoAddInterval = "acct", ""
	a.autoState().Dialog = true
	a.autoTab = 1
	tt := newTester(a, true)
	tt.Frame()
	if !tt.HasText("周期筛选") || !tt.HasText("可添加策略（2）") {
		t.Fatalf("interval chips missing: %v", tt.Texts())
	}

	click(t, tt, "周期筛选 4小时")
	if a.autoAddInterval != "4h" {
		t.Fatalf("period filter = %q, want 4h", a.autoAddInterval)
	}
	if !tt.HasText("可添加策略（1）") {
		t.Fatalf("list did not narrow to one period: %v", tt.Texts())
	}

	click(t, tt, "周期筛选 全部")
	if a.autoAddInterval != "" || !tt.HasText("可添加策略（2）") {
		t.Fatalf("All did not restore the list: filter=%q %v", a.autoAddInterval, tt.Texts())
	}

	// A period that the selected account no longer has resets to All.
	a.autoAddInterval = "3m"
	a.publishUI()
	tt.Frame()
	if a.autoAddInterval != "" {
		t.Fatalf("unavailable period kept: %q", a.autoAddInterval)
	}
}
