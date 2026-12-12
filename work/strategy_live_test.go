package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
	"candle/pine"
	"candle/trading"
)

// armedAuto sets up an armed strategy → live bridge on a Binance perpetual
// chart with a strategy whose latest signal has already been consumed, so
// tests can add one specific signal and check what the bridge does with it.
func armedAuto(t *testing.T) (*application, *pine.StrategyResult) {
	t.Helper()
	a := testApp()
	a.open("BTCUSDT.P", "1h")
	a.loading, a.bars, a.atStart, a.stream = false, fakeBars(600, 3_600_000), true, live
	a.addIndicator(kindOfMust(t, "strat_ma_cross"))
	res := &pine.StrategyResult{Signals: []pine.StrategySignal{}}
	a.set.AutoTrade.IndID = a.indicators[0].ID
	a.set.AutoTrade.SizeMode = "percent"
	a.set.AutoTrade.SizePct = 0.5
	a.set.AutoTrade.AllowShort = true
	a.trading.Profiles = []trading.Config{{
		ID: "acct", Name: "acct", Default: true, Exchange: trading.Binance,
		Market: trading.Perpetual, APIKey: "key", Secret: "secret",
	}}
	s := &a.realTrade
	s.On = true
	s.Kind = "market"
	s.MarginMode = "cross"
	s.QuantityUnit = "base"
	id, err := a.realIdentity()
	if err != nil {
		t.Fatal(err)
	}
	a.bindRealIdentity(id)
	s.Updated = time.Now()
	s.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "900"}}
	st := a.autoAccountStateFor(id.Config)
	st.Balances = s.Balances
	st.MarginMode = "cross"
	st.Updated = time.Now() // the account poll has refreshed this snapshot
	// The series is fake: inject a result by replacing the vm's strategy.
	at := a.autoState()
	at.On = true
	at.Symbol, at.Interval = a.symbol, a.interval
	at.Cfg = a.snapshotAutoRunCfg()
	at.Identity = id
	at.PolledAt = time.Now()
	return a, res
}

// closeLastBar moves the chart's bars so the last one closed a second ago,
// as the 2s poll sees it right after a bar closes.
func closeLastBar(a *application) market.Bar {
	bars := a.bars
	shift := time.Now().UnixMilli() - time.Second.Milliseconds() - 3_600_000 - bars[len(bars)-1].T
	for i := range bars {
		bars[i].T += shift
	}
	a.clock = 0
	return bars[len(bars)-1]
}

// autoFakeAPI records what the bridge sends, and drops the position it closes.
type autoFakeAPI struct {
	fakeTradingAPI
	sent   []string
	places []trading.OrderRequest
	closes []trading.Position
}

func (f *autoFakeAPI) PlaceEntry(_ context.Context, r trading.OrderRequest, sl, tp string) (trading.EntryResult, error) {
	f.sent = append(f.sent, "entry "+r.Side+" "+r.Amount+" sl="+sl)
	f.places = append(f.places, r)
	return trading.EntryResult{Order: trading.Order{ID: "entry-1", ClientID: r.ClientID}}, nil
}

// rejectingAutoAPI models an exchange that refuses an order: the run must not
// count it as placed, and the journal must carry the reason.
type rejectingAutoAPI struct {
	autoFakeAPI
	err error
}

func (f *rejectingAutoAPI) PlaceEntry(context.Context, trading.OrderRequest, string, string) (trading.EntryResult, error) {
	return trading.EntryResult{}, f.err
}
func (f *autoFakeAPI) Close(_ context.Context, p trading.Position) (trading.Order, error) {
	f.sent = append(f.sent, "close "+p.Side)
	f.closes = append(f.closes, p)
	f.positions = nil
	return trading.Order{ID: "close-1"}, nil
}
func (f *autoFakeAPI) ReplaceProtection(context.Context, trading.Position, []trading.Order, string, string) ([]trading.Order, error) {
	return nil, nil
}
func (f *autoFakeAPI) ProtectWithClientIDs(context.Context, trading.Position, string, string, string, string) ([]trading.Order, error) {
	return nil, nil
}

// liveAuto is armedAuto with requests run at once against a fake exchange,
// so a test sees each order the bridge sends and the refresh after it.
func liveAuto(t *testing.T) (*application, *pine.StrategyResult, *autoFakeAPI) {
	t.Helper()
	a, res := armedAuto(t)
	f := &autoFakeAPI{}
	f.balances = a.realTrade.Balances
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return f, nil }
	a.spawn = func(fn func()) { fn() }
	a.realTrade.schedule = func(context.Context, func()) {}
	a.set.AutoTrade.SizeMode, a.set.AutoTrade.Amount = "fixed", "0.002"
	run := a.autoState()
	run.Cfg = a.snapshotAutoRunCfg()
	st := a.autoAccountStateFor(run.Cfg.Account)
	st.Balances, st.Positions, st.Orders = f.balances, f.positions, f.orders
	st.AccountLeverages, st.PositionMode, st.MarginMode = f.leverages, f.positionMode, "cross"
	st.Updated = time.Now()
	return a, res, f
}

// A rejected order is journaled with its status but never counted as placed:
// the run may retry on the next signal instead of hitting its order limit.
func TestAutoRejectedOrderIsNotCounted(t *testing.T) {
	a, _, _ := liveAuto(t)
	f := &rejectingAutoAPI{err: errors.New("exchange rejected the order")}
	f.balances = a.realTrade.Balances
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return f, nil }
	run := a.autoState()
	last := closeLastBar(a)
	sig := pine.StrategySignal{Time: last.T, Kind: "entry", ID: "L", Side: 1,
		Price: last.O, SL: math.NaN(), TP: math.NaN()}
	a.autoEntry(run, sig)
	if run.Orders != 0 || !run.LastAt.IsZero() {
		t.Fatalf("rejected order counted: orders=%d lastAt=%v", run.Orders, run.LastAt)
	}
	if len(a.autoOrders) != 1 || !strings.Contains(a.autoOrders[0].Status, "exchange rejected the order") {
		t.Fatalf("rejection not journaled with status: %+v", a.autoOrders)
	}
	if !strings.Contains(run.Error, "exchange rejected the order") {
		t.Fatalf("run error = %q, want the rejection reason", run.Error)
	}
}

// A pending-order refresh failure must not freeze new entries: balances and
// positions are fresh, so the run keeps trading and journals the submission.
func TestAutoEntryIgnoresOrderRefreshFailure(t *testing.T) {
	a, _, f := liveAuto(t)
	st := a.autoAccountStateFor(a.autoState().Cfg.Account)
	st.OrderErr = "Exchange request failed on GET /api/v2/mix/order/orders-pending"
	st.Updated = time.Now()
	at := a.autoState()
	last := closeLastBar(a)
	sig := pine.StrategySignal{Time: last.T, Kind: "entry", ID: "L", Side: 1,
		Price: last.O, SL: math.NaN(), TP: math.NaN()}
	a.autoEntry(at, sig)
	if len(f.places) != 1 {
		t.Fatalf("orders placed = %d, want 1 despite the order refresh error", len(f.places))
	}
	if len(a.autoOrders) != 1 || a.autoOrders[0].Signal != "L" {
		t.Fatalf("submission not journaled: %+v", a.autoOrders)
	}
}

// Position and order queries are advisory. A fresh balance is enough to place
// and journal an entry; a read-only failure must not stall real risk.
func TestAutoEntryIgnoresPositionAndOrderRefreshFailures(t *testing.T) {
	a, _, f := liveAuto(t)
	st := a.autoAccountStateFor(a.autoState().Cfg.Account)
	st.PositionErr = "position endpoint down"
	st.OrderErr = "orders-pending unavailable"
	st.Updated = time.Now()
	at := a.autoState()
	last := closeLastBar(a)
	sig := pine.StrategySignal{Time: last.T, Kind: "entry", ID: "L", Side: 1,
		Price: last.O, SL: math.NaN(), TP: math.NaN()}
	a.autoEntry(at, sig)
	if len(f.places) != 1 {
		t.Fatalf("orders placed = %d, want 1 despite position/order errors", len(f.places))
	}
	if len(a.autoOrders) != 1 || a.autoOrders[0].Signal != "L" {
		t.Fatalf("submission not journaled: %+v", a.autoOrders)
	}
}

// An exit is sized from the position itself. A balance outage must never stop
// a signal that reduces exposure, at either the bridge or dispatch layer.
func TestAutoExitDoesNotNeedFreshBalance(t *testing.T) {
	a, _, f := liveAuto(t)
	at := a.autoState()
	st := a.autoAccountStateFor(at.Cfg.Account)
	st.Balances, st.BalanceErr, st.Updated = nil, "balance endpoint down", time.Time{}
	id, err := a.autoIdentityFor(at)
	if err != nil {
		t.Fatal(err)
	}
	pos := trading.Position{Symbol: id.Symbol, Side: "long", Amount: "0.002", MarkPrice: "100", EntryPrice: "95"}
	st.Positions, f.positions = []trading.Position{pos}, []trading.Position{pos}
	last := closeLastBar(a)
	sig := pine.StrategySignal{Time: last.T, Kind: "exit", ID: "X", Side: 1,
		Price: last.C, SL: math.NaN(), TP: math.NaN()}
	a.autoExit(at, sig)
	if len(f.closes) != 1 {
		t.Fatalf("closes = %d, want 1 with a stale balance", len(f.closes))
	}
	if len(a.autoOrders) != 1 || a.autoOrders[0].Signal != "X" || a.autoOrders[0].Action != "平仓" {
		t.Fatalf("exit not journaled: %+v", a.autoOrders)
	}
}

// A busy order slot delays the signal, including past its original deadline.
// It must never turn the signal into a dropped or failed order.
func TestBusyOrderSlotDefersSignalInsteadOfDropping(t *testing.T) {
	a, res, f := liveAuto(t)
	at := a.autoState()
	last := closeLastBar(a)
	bars, _ := a.displayBars()
	at.LastBarT = bars[len(bars)-2].T
	st := a.autoAccountStateFor(at.Cfg.Account)
	st.Updated = time.Now()
	res.Signals = []pine.StrategySignal{{Bar: len(bars) - 1, Time: last.T,
		Kind: "entry", ID: "L", Side: 1, Price: last.C, Qty: 2}}
	injectAutoResult(t, a, res)
	a.realTrade.Writing = true
	a.pollAutoTrade()
	if len(at.Queue) != 1 || len(f.places) != 0 {
		t.Fatalf("signal not deferred: queue=%d orders=%d", len(at.Queue), len(f.places))
	}
	if len(a.autoOrders) != 1 || !strings.Contains(a.autoOrders[0].Status, "信号已接收") {
		t.Fatalf("deferred signal not journaled: %+v", a.autoOrders)
	}
	at.QueueUntil = time.Now().Add(-time.Second)
	a.pollAutoTrade()
	if len(at.Queue) != 1 || strings.Contains(at.Error, "已放弃") {
		t.Fatalf("busy slot expired the signal: queue=%d error=%q", len(at.Queue), at.Error)
	}
	a.realTrade.Writing = false
	a.pollAutoTrade()
	if len(f.places) != 1 || len(at.Queue) != 0 {
		t.Fatalf("deferred signal not sent: orders=%d queue=%d", len(f.places), len(at.Queue))
	}
}

// A halted run cannot send while the exchange answers, but signals on bars
// that closed during the halt still leave an audit row.
func TestHaltedRunJournalsNewSignals(t *testing.T) {
	a, res, f := liveAuto(t)
	at := a.autoState()
	at.Halted = true
	at.Error = "订单结果不确定，等待自动核对"
	last := closeLastBar(a)
	bars, _ := a.displayBars()
	at.LastBarT = bars[len(bars)-2].T
	res.Signals = []pine.StrategySignal{{Bar: len(bars) - 1, Time: last.T,
		Kind: "entry", ID: "L", Side: 1, Price: last.C, Qty: 2}}
	injectAutoResult(t, a, res)
	a.pollAutoTrade()
	if len(f.places) != 0 {
		t.Fatalf("halted run placed an order: %d", len(f.places))
	}
	if len(a.autoOrders) != 1 || !strings.Contains(a.autoOrders[0].Status, "等待自动核对") {
		t.Fatalf("halted signal not journaled: %+v", a.autoOrders)
	}
}

// Every signal lands in the audit journal the moment it enters the queue,
// even when the account is busy and the run cannot place the order yet.
func TestAutoSignalJournaledWhenAccountBusy(t *testing.T) {
	a, res := armedAuto(t)
	at := a.autoState()
	last := closeLastBar(a)
	bars, _ := a.displayBars()
	at.LastBarT = bars[len(bars)-2].T
	st := a.autoAccountStateFor(at.Cfg.Account)
	st.BalanceErr = "balance refresh failed"
	st.Updated = time.Now()
	res.Signals = []pine.StrategySignal{{Bar: len(bars) - 1, Time: last.T,
		Kind: "entry", ID: "L", Side: 1, Price: last.C, Qty: 2}}
	injectAutoResult(t, a, res)
	a.pollAutoTrade()
	if len(a.autoOrders) != 1 || a.autoOrders[0].Signal != "L" {
		t.Fatalf("queued signal not journaled: %+v", a.autoOrders)
	}
	if !strings.Contains(a.autoOrders[0].Status, "信号已接收") {
		t.Fatalf("queued status = %q, want the received placeholder", a.autoOrders[0].Status)
	}
	if len(at.Queue) != 1 {
		t.Fatalf("signal dropped instead of waiting: queue=%d", len(at.Queue))
	}
}

// The auto account's pending-order query has its own budget: a slow order
// endpoint must not consume the 12s balance/position context.
type orderContextAPI struct {
	fakeTradingAPI
	longBudget bool
}

func (f *orderContextAPI) Orders(ctx context.Context, symbol string, history bool) ([]trading.Order, error) {
	if dl, ok := ctx.Deadline(); ok && time.Until(dl) > 12*time.Second {
		f.longBudget = true
	}
	return f.orders, nil
}

func TestAutoAccountOrderQueryHasOwnBudget(t *testing.T) {
	a, _, _ := liveAuto(t)
	f := &orderContextAPI{}
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return f, nil }
	at := a.autoState()
	st := a.autoAccountStateFor(at.Cfg.Account)
	a.refreshAutoAccount(st, []realIdentity{at.Identity})
	if !f.longBudget {
		t.Fatal("pending-order query shared the 12s account context")
	}
}

// A balance reply alone keeps the account usable. Position and order failures
// remain visible, but must not age the snapshot out and freeze new entries.
type positionOrderFailureAPI struct {
	fakeTradingAPI
	bad error
}

func (f *positionOrderFailureAPI) Balances(context.Context) ([]trading.Balance, error) {
	return []trading.Balance{{Asset: "USDT", Total: "1000", Free: "900"}}, nil
}
func (f *positionOrderFailureAPI) Positions(context.Context, string) ([]trading.Position, error) {
	return nil, f.bad
}
func (f *positionOrderFailureAPI) Orders(context.Context, string, bool) ([]trading.Order, error) {
	return nil, f.bad
}

func TestAutoSnapshotFreshWhenOnlyBalanceWorks(t *testing.T) {
	a, _, _ := liveAuto(t)
	f := &positionOrderFailureAPI{bad: errors.New("endpoint down")}
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return f, nil }
	at := a.autoState()
	st := a.autoAccountStateFor(at.Cfg.Account)
	st.Updated = time.Time{}
	a.refreshAutoAccount(st, []realIdentity{at.Identity})
	if st.BalanceErr != "" || st.PositionErr == "" || st.OrderErr == "" {
		t.Fatalf("snapshot errors = balance %q, position %q, order %q", st.BalanceErr, st.PositionErr, st.OrderErr)
	}
	if st.Updated.IsZero() || !a.autoAccountReady(at.Cfg.Account) {
		t.Fatalf("fresh balance must keep the account ready: updated=%v", st.Updated)
	}
}

// A forming bar must never fire an order: only the last CLOSED bar counts,
// and only once, even when the same signal is seen on later frames.
func TestAutoTradeOnlyNewClosedBars(t *testing.T) {
	a, res := armedAuto(t)
	at := a.autoState()
	last := closeLastBar(a)
	bars, _ := a.displayBars()
	at.LastBarT = bars[len(bars)-2].T
	// Two signals: an old one and one on the bar that just closed. Only the
	// latter may be marked seen, and the cursor advances exactly once.
	res.Signals = []pine.StrategySignal{
		{Bar: len(bars) - 4, Time: bars[len(bars)-4].T, Kind: "entry", ID: "old", Side: 1, Price: 1},
		{Bar: len(bars) - 1, Time: last.T, Kind: "exit", ID: "new", Side: 1, Price: 1},
	}
	injectAutoResult(t, a, res)
	a.pollAutoTrade()
	if at.LastBarT != last.T {
		t.Fatalf("cursor = %d, want %d", at.LastBarT, last.T)
	}
	if len(at.Seen) != 1 {
		t.Fatalf("seen = %v, want exactly one signal", at.Seen)
	}
	found := false
	for k := range at.Seen {
		if strings.HasSuffix(k, "|exit|new|1") {
			found = true
		}
	}
	if !found {
		t.Fatalf("wrong signal marked seen: %v", at.Seen)
	}
	// A second poll on the same frame must not reprocess it.
	a.pollAutoTrade()
	if len(at.Seen) != 1 {
		t.Fatalf("signal reprocessed: %v", at.Seen)
	}
}

// Arming refuses to run without live trading, on a spot account, or for a
// chart other than the live bar's; an OKX perpetual, whose exchange symbol
// is spelled differently from the chart's, arms.
func TestAutoTradeArmingGuards(t *testing.T) {
	a := testApp()
	a.open("BTCUSDT.P", "1h")
	a.loading, a.bars = false, fakeBars(600, 3_600_000)
	a.addIndicator(kindOfMust(t, "strat_ma_cross"))
	a.set.AutoTrade.IndID = a.indicators[0].ID
	a.armAutoTrade()
	if a.autoState().On {
		t.Fatal("armed without live trading")
	}
	bind := func(cfg trading.Config, chart string) {
		t.Helper()
		cfg.ID, cfg.Name, cfg.Default, cfg.APIKey, cfg.Secret, cfg.Passphrase = "acct", "acct", true, "key", "secret", "pass"
		if cfg.Exchange == trading.Binance {
			cfg.Passphrase = ""
		}
		a.trading.Profiles = []trading.Config{cfg}
		sym, err := realChartSymbol(cfg, chart)
		if err != nil {
			t.Fatal(err)
		}
		a.realTrade.On = true
		a.bindRealIdentity(realIdentity{cfg, sym, chart})
	}

	bind(trading.Config{Exchange: trading.OKX, Market: trading.Perpetual}, "BTCUSDT.P")
	a.armAutoTrade()
	if !a.autoState().On {
		t.Fatalf("OKX perpetual did not arm: %q", a.autoState().Error)
	}
	a.disarmAutoTrade()

	// The toolbar may be bound to another market: the auto account is chosen
	// in the strategy settings and is derived from the armed chart instead.
	bind(trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}, "ETHUSDT.P")
	a.armAutoTrade()
	if !a.autoState().On {
		t.Fatalf("different toolbar market blocked the auto account: %q", a.autoState().Error)
	}
	a.disarmAutoTrade()

	a.open("BTCUSDT", "1h")
	bind(trading.Config{Exchange: trading.Binance, Market: trading.Spot}, "BTCUSDT")
	a.armAutoTrade()
	if a.autoState().On {
		t.Fatal("armed on a spot account, which cannot follow exits")
	}
}

// A reversal closes the long before it opens the short, one order per poll
// once the account has refreshed; with shorts off it still closes the long.
func TestAutoTradeReversalClosesFirst(t *testing.T) {
	for _, allowShort := range []bool{true, false} {
		a, res, f := liveAuto(t)
		a.set.AutoTrade.AllowShort = allowShort
		a.autoState().Cfg.AllowShort = allowShort // a run trades with its frozen config
		long := trading.Position{Symbol: "BTCUSDT", Side: "long", Amount: "0.002", MarkPrice: "80000", MarginMode: "cross", PositionSide: "net"}
		a.realTrade.Positions, f.positions = []trading.Position{long}, []trading.Position{long}
		a.invalidateAutoAccount(a.autoState().Cfg.Account)
		last := closeLastBar(a)
		bars, _ := a.displayBars()
		a.autoState().LastBarT = bars[len(bars)-2].T
		res.Signals = []pine.StrategySignal{
			{Time: last.T, Kind: "exit", ID: "S", Side: 1, Price: last.O},
			{Time: last.T, Kind: "entry", ID: "S", Side: -1, Price: last.O, SL: math.NaN(), TP: math.NaN()},
		}
		injectAutoResult(t, a, res)
		for range 3 {
			a.pollAutoTrade()
		}
		want := []string{"close long"}
		if allowShort {
			want = append(want, "entry sell 0.002 sl=")
		}
		if strings.Join(f.sent, "; ") != strings.Join(want, "; ") {
			t.Fatalf("allowShort=%v: sent %q, want %q (error %q)", allowShort, f.sent, want, a.autoState().Error)
		}
	}
}

// Signals on bars that closed while the poll was not running (live trading
// off, the machine asleep) are never sent late.
func TestAutoTradeSkipsBarsClosedUnwatched(t *testing.T) {
	a, res, f := liveAuto(t)
	at := a.autoState()
	last := closeLastBar(a)
	bars, _ := a.displayBars()
	at.LastBarT = bars[len(bars)-30].T
	at.PolledAt = time.Now().Add(-time.Hour)
	res.Signals = []pine.StrategySignal{
		{Time: bars[len(bars)-10].T, Kind: "entry", ID: "old", Side: 1, SL: math.NaN(), TP: math.NaN()},
		{Time: last.T, Kind: "entry", ID: "L", Side: 1, SL: math.NaN(), TP: math.NaN()},
	}
	injectAutoResult(t, a, res)
	a.pollAutoTrade()
	a.pollAutoTrade()
	if len(f.sent) != 0 {
		t.Fatalf("sent %q for bars that closed unwatched", f.sent)
	}
	if at.LastBarT != last.T {
		t.Fatalf("cursor = %d, want the newest closed bar %d", at.LastBarT, last.T)
	}
}

// A mirrored order leaves the manual toolbar's size and stops as they were.
func TestAutoTradeKeepsManualToolbar(t *testing.T) {
	a, res, f := liveAuto(t)
	s := &a.realTrade
	s.SizeMode, s.Amount, s.SL, s.TP = "percent", "", "", ""
	a.set.AutoTrade.SL = "70000"
	a.autoState().Cfg.SL = "70000" // the order uses the run's frozen stop
	last := closeLastBar(a)
	bars, _ := a.displayBars()
	a.autoState().LastBarT = bars[len(bars)-2].T
	res.Signals = []pine.StrategySignal{{Time: last.T, Kind: "entry", ID: "L", Side: 1, SL: math.NaN(), TP: math.NaN()}}
	injectAutoResult(t, a, res)
	a.pollAutoTrade()
	if len(f.sent) != 1 || f.sent[0] != "entry buy 0.002 sl=70000" {
		t.Fatalf("sent %q (error %q)", f.sent, a.autoState().Error)
	}
	if s.SizeMode != "percent" || s.Amount != "" || s.SL != "" || s.TP != "" {
		t.Fatalf("toolbar changed to mode=%q amount=%q sl=%q tp=%q", s.SizeMode, s.Amount, s.SL, s.TP)
	}
}

// The auto account is selected in the strategy settings, frozen into a run,
// and unaffected by switching the trading toolbar to another API account.
func TestAutoAccountIgnoresToolbarSwitch(t *testing.T) {
	a, _, f := liveAuto(t)
	cfgA := a.trading.Profiles[0]
	cfgB := cfgA
	cfgB.ID, cfgB.Name, cfgB.APIKey = "acct-b", "acct-b", "key-b"
	a.trading.Profiles = append(a.trading.Profiles, cfgB)
	a.realTrade.Config = cfgB // the toolbar now points at B

	var used trading.Config
	a.trading.makeClient = func(cfg trading.Config, _ *http.Client) (tradingAPI, error) {
		used = cfg
		return f, nil
	}
	st := a.autoAccountStateFor(cfgA)
	st.Balances = []trading.Balance{{Asset: "USDT", Free: "900", Total: "900"}}
	st.Updated = time.Now()
	at := a.autoState()
	last := closeLastBar(a)
	a.autoEntry(at, pine.StrategySignal{Time: last.T, Kind: "entry", ID: "L", Side: 1, Price: 1000})
	if used.APIKey != cfgA.APIKey {
		t.Fatalf("order went to %q, want the auto account %q", used.APIKey, cfgA.APIKey)
	}
	if at.Cfg.Account.APIKey != cfgA.APIKey || at.Entries != 1 || at.Orders != 1 {
		t.Fatalf("run identity/count changed: key=%q entries=%d orders=%d", at.Cfg.Account.APIKey, at.Entries, at.Orders)
	}
}

// A close matches the position from the auto account's own cache, not a
// same-symbol position cached by the trading toolbar for another account.
func TestAutoExitUsesAutoAccountPositions(t *testing.T) {
	a, _, f := liveAuto(t)
	st := a.autoAccountStateFor(a.autoState().Cfg.Account)
	st.Positions = []trading.Position{{Symbol: "BTCUSDT", Side: "long", Amount: "0.002", MarkPrice: "80000", MarginMode: "cross"}}
	st.Updated = time.Now()
	a.realTrade.Positions = []trading.Position{{Symbol: "BTCUSDT", Side: "long", Amount: "9", MarkPrice: "80000"}}
	at := a.autoState()
	last := closeLastBar(a)
	a.autoExit(at, pine.StrategySignal{Time: last.T, Kind: "exit", ID: "S", Side: 1, Price: 80000})
	if len(f.closes) != 1 || f.closes[0].Amount != "0.002" {
		t.Fatalf("closed %+v, want the auto account's 0.002 position", f.closes)
	}
	if at.Orders != 1 || at.Entries != 0 {
		t.Fatalf("exit counted as an entry: orders=%d entries=%d", at.Orders, at.Entries)
	}
}

// An exit may only close a position on the signal's side. An opposite live
// position can belong to a manual trade and must be left untouched.
func TestAutoExitRefusesOppositePosition(t *testing.T) {
	a, _, f := liveAuto(t)
	real := trading.Position{Symbol: "BTCUSDT", Side: "short", Amount: "-0.002",
		EntryPrice: "110", MarkPrice: "100", MarginMode: "cross"}
	st := a.autoAccountStateFor(a.autoState().Cfg.Account)
	st.Positions = []trading.Position{real}
	f.positions = st.Positions
	st.Updated = time.Now()
	at := a.autoState()
	last := closeLastBar(a)
	// The script thinks it is long, but the account holds a short.
	a.autoExit(at, pine.StrategySignal{Time: last.T, Kind: "exit", ID: "S", Side: 1, Price: 100})
	if len(f.closes) != 0 {
		t.Fatalf("long exit closed the short: %+v", f.closes)
	}
	if len(a.autoOrders) != 1 || !strings.Contains(a.autoOrders[0].Status, "没有对应方向的持仓") {
		t.Fatalf("close failure record = %+v", a.autoOrders)
	}
	// A matching short exit still closes that position.
	a.autoExit(at, pine.StrategySignal{Time: last.T, Kind: "exit", ID: "S2", Side: -1, Price: 100})
	if len(f.closes) != 1 || f.closes[0].Side != "short" {
		t.Fatalf("short exit = %+v, want the short position", f.closes)
	}
	if at.ClosingSide != -1 {
		t.Fatalf("closing side = %d, want -1 from the actual position", at.ClosingSide)
	}
}

// Signals dropped before dispatch still land in the audit journal with the
// exact reason, so an alert is never the only trace that a signal existed.
func TestExpiredAutoSignalsAreJournaled(t *testing.T) {
	a, _ := armedAuto(t)
	at := a.autoState()
	sig := pine.StrategySignal{Time: 1700000000000, Kind: "entry", ID: "L", Side: 1,
		Price: 100, SL: math.NaN(), TP: math.NaN()}
	at.Queue = []pine.StrategySignal{sig}
	reason := lang.T("策略数据已重新同步，等待中的信号未下单")
	a.expireAutoQueue(at, reason)
	if len(at.Queue) != 0 || len(a.autoOrders) != 1 {
		t.Fatalf("queue=%v records=%+v", at.Queue, a.autoOrders)
	}
	if a.autoOrders[0].Status != reason || a.autoOrders[0].Sig == "" {
		t.Fatalf("expired record = %+v", a.autoOrders[0])
	}
}

// The entry cap drops new entries but keeps queued exits so an open position
// can always be flattened; reaching the cap does not disarm the run.
func TestAutoEntryCapKeepsExits(t *testing.T) {
	a, res, f := liveAuto(t)
	long := trading.Position{Symbol: "BTCUSDT", Side: "long", Amount: "0.002", MarkPrice: "80000", MarginMode: "cross"}
	f.positions = []trading.Position{long}
	st := a.autoAccountStateFor(a.autoState().Cfg.Account)
	st.Positions = []trading.Position{long}
	st.Updated = time.Now()
	at := a.autoState()
	at.Cfg.MaxOrders, at.Entries, at.Orders = 1, 1, 1
	last := closeLastBar(a)
	at.LastBarT, at.PolledAt, at.QueueUntil = last.T, time.Now(), time.Now().Add(time.Minute)
	at.Queue = []pine.StrategySignal{
		{Time: last.T, Kind: "exit", ID: "S", Side: 1, Price: last.O},
		{Time: last.T, Kind: "entry", ID: "L", Side: -1, Price: last.O},
	}
	injectAutoResult(t, a, res)
	a.pollAutoTrade()
	if !at.On {
		t.Fatalf("entry cap disarmed the run: %q", at.Error)
	}
	if strings.Join(f.sent, "; ") != "close long" {
		t.Fatalf("sent %q, want only the exit (error %q)", f.sent, at.Error)
	}
	if len(at.Queue) != 0 {
		t.Fatalf("queue after exit = %+v, want empty", at.Queue)
	}
}

func TestAutoAccountIDPersists(t *testing.T) {
	set := defaultSettings()
	set.AutoTrade.AccountID = "acct-b"
	b, err := json.Marshal(set)
	if err != nil {
		t.Fatal(err)
	}
	if got := parseSettings(b).AutoTrade.AccountID; got != "acct-b" {
		t.Fatalf("account id = %q, want acct-b", got)
	}
}

// Following shorts is off until the user turns it on, and off survives a
// restart.
func TestAutoTradeShortsOffByDefaultAndSaved(t *testing.T) {
	if defaultSettings().AutoTrade.AllowShort {
		t.Fatal("shorts are followed by default")
	}
	set := defaultSettings()
	set.AutoTrade.AllowShort = true
	b, _ := json.Marshal(set)
	if !parseSettings(b).AutoTrade.AllowShort {
		t.Fatal("on did not survive a restart")
	}
	set.AutoTrade.AllowShort = false
	b, _ = json.Marshal(set)
	if parseSettings(b).AutoTrade.AllowShort {
		t.Fatal("off did not survive a restart")
	}
}

// Short signals are skipped when 允许做空 is off.
func TestAutoTradeShortGuard(t *testing.T) {
	a, res := armedAuto(t)
	at := a.autoState()
	a.set.AutoTrade.AllowShort = false
	at.Cfg.AllowShort = false // the run reads its own setting
	last := closeLastBar(a)
	bars, _ := a.displayBars()
	at.LastBarT = bars[len(bars)-2].T
	res.Signals = []pine.StrategySignal{{Bar: len(bars) - 1, Time: last.T, Kind: "entry", ID: "short", Side: -1, Price: last.C}}
	injectAutoResult(t, a, res)
	a.pollAutoTrade()
	if at.Orders != 0 {
		t.Fatalf("short signal produced %d orders with 做空 disabled", at.Orders)
	}
	if at.Error == "" {
		t.Fatal("no reason recorded for the skipped short signal")
	}
}

// The settings dialog opens from the backtest report's apply button.
func TestStrategyReportApplyOpensAutoDialog(t *testing.T) {
	a := testApp()
	a.addIndicator(kindOfMust(t, "strat_ma_cross"))
	a.stratOpen = true
	a.stratID = a.indicators[0].ID
	tt := newTester(a, true)
	tt.Frame()
	click(t, tt, "应用到实盘")
	if !a.autoState().Dialog {
		t.Fatal("auto dialog did not open")
	}
	if a.set.AutoTrade.IndID != a.indicators[0].ID {
		t.Fatalf("bound ind=%d, want %d", a.set.AutoTrade.IndID, a.indicators[0].ID)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("策略自动交易") {
		t.Fatalf("no auto dialog text: %v", tt.Texts())
	}
	shot(t, tt, "auto-trade-dialog")
}

// The auto-trade dialog offers an editable signal message with the list of
// usable placeholders below it.
func TestAutoDialogSignalMessage(t *testing.T) {
	a := testApp()
	a.autoState().Dialog = true
	tt := newTester(a, true)
	tt.Frame()
	for _, want := range []string{
		"策略信号警报", "信号地址", "信号内容",
		"可用参数：" + signalPlaceholders,
	} {
		if !tt.HasText(want) {
			t.Fatalf("auto dialog missing %q: %v", want, tt.Texts())
		}
	}
	shot(t, tt, "auto-signal-message")
}

// The auto-trade dialog lists all strategies, not just those on the chart,
// and switching the strategy rebinds the live bridge.
func TestAutoDialogStrategyPicker(t *testing.T) {
	a := testApp()
	a.autoState().Dialog = true
	tt := newTester(a, true)
	click(t, tt, "选择自动交易策略")
	for _, want := range []string{"添加 · 双均线交叉策略", "添加 · 超级趋势策略", "添加 · 趋势跟踪策略"} {
		if !tt.HasText(want) {
			t.Fatalf("auto strategy menu missing %q: %v", want, tt.Texts())
		}
	}
	shot(t, tt, "auto-strategy-picker")
	click(t, tt, "添加 · 双均线交叉策略")
	if len(a.indicators) != 1 || a.indicators[0].Kind != "strat_ma_cross" {
		t.Fatalf("picked strategy not added: %+v", a.indicators)
	}
	first := a.indicators[0].ID
	if a.set.AutoTrade.IndID != first {
		t.Fatalf("auto strategy ind=%d, want %d", a.set.AutoTrade.IndID, first)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("策略：双均线交叉策略") {
		t.Fatalf("dialog does not show the chosen strategy: %v", tt.Texts())
	}

	click(t, tt, "选择自动交易策略")
	click(t, tt, "添加 · 趋势跟踪策略")
	if len(a.indicators) != 2 || a.set.AutoTrade.IndID != a.indicators[1].ID {
		t.Fatalf("strategy switch failed: indicators=%+v bound=%d", a.indicators, a.set.AutoTrade.IndID)
	}
	click(t, tt, "选择自动交易策略")
	click(t, tt, "双均线交叉策略")
	if a.set.AutoTrade.IndID != first || len(a.indicators) != 2 {
		t.Fatalf("chart strategy reselect failed: bound=%d indicators=%d", a.set.AutoTrade.IndID, len(a.indicators))
	}
}

// The live toolbar shows the auto button and its state.
func TestRealBarAutoButton(t *testing.T) {
	a, _ := armedAuto(t)
	tt := newTester(a, true)
	tt.Frame()
	if !tt.HasText("自动 0") {
		t.Fatalf("no auto button on live bar: %v", tt.Texts())
	}
	click(t, tt, "自动 0")
	if !a.autoState().Dialog {
		t.Fatal("toolbar auto button did not open settings")
	}
}

// The default trend strategy compiles, is a strategy and emits signals.
func TestDefaultTrendStrategyIsUsable(t *testing.T) {
	k, ok := kindOf("strat_trend")
	if !ok || k.script == nil {
		t.Fatal("no built-in trend strategy")
	}
	s := k.script
	if !s.IsStrategy {
		t.Fatal("trend strategy is not a strategy")
	}
	if s.Strategy.InitialCapital <= 0 {
		t.Fatal("trend strategy has no capital config")
	}
	if len(s.Inputs) < 5 {
		t.Fatalf("trend strategy inputs = %d, want the tunable set", len(s.Inputs))
	}
	// Real-history validation is in cmd/stratcheck: as shipped, the script
	// returned +41.9% net, 1.86 profit factor, 22.8% max drawdown on BTC 4h.
	// Here we only check it runs without error over synthetic bars.
	bars := make([]market.Bar, 400)
	base := time.Now().UnixMilli() - int64(len(bars))*3_600_000
	for i := range bars {
		p := 100 + float64(i)*0.2 + 4*math.Sin(float64(i)/9)
		bars[i] = market.Bar{T: base + int64(i)*3_600_000, O: p, H: p + 2, L: p - 2, C: p + 1, V: 100}
	}
	vm := s.Run(nil, bars, nil, 0, pine.Env{Tick: 0.01, IntervalMs: 3_600_000, LastClosed: true})
	if vm.Err != nil || vm.Strategy == nil {
		t.Fatalf("trend strategy failed to run: %v", vm.Err)
	}
}

var _ = mygostyle.Center

// injectAutoResult replaces the strategy series' result without letting
// seriesFor recompute it on the next frame.
func injectAutoResult(t *testing.T, a *application, res *pine.StrategyResult) {
	t.Helper()
	ind := &a.indicators[0]
	k, _ := kindOf(ind.Kind)
	bars, _ := a.displayBars()
	s := a.seriesFor(ind)
	s.vm = &pine.Machine{Strategy: res}
	s.kind, s.src, s.params, s.gen, s.n = k.key, ind.Source, ind.Params, a.gen, len(bars)
	if len(bars) > 0 {
		s.first, s.last = bars[0].T, bars[len(bars)-1]
	}
	if len(bars) > 1 {
		s.prev = bars[len(bars)-2]
	}
	_, envKey := a.pineEnv()
	s.script, s.env = k.script, envKey
}

// Every live order's result sends a desktop notification when enabled, and
// posts a JSON webhook when set, regardless of who placed the order.
func TestNotifyRealTrade(t *testing.T) {
	a := testApp()
	a.set.TradeNotify.On = true
	var desk string
	a.notifyDesktop = func(title, body string) { desk = title + "|" + body }
	action := realAction{Kind: "entry", Request: trading.OrderRequest{Symbol: "BTCUSDT", Side: "buy"}}
	a.notifyRealTrade(action, "order 123", nil)
	if desk == "" || !strings.Contains(desk, "BTCUSDT") {
		t.Fatalf("no desktop notification: %q", desk)
	}
	if !strings.Contains(desk, "已提交") {
		t.Fatalf("no submitted status: %q", desk)
	}
	// Failure is reported too.
	desk = ""
	a.notifyRealTrade(action, "rejected", errors.New("no balance"))
	if !strings.Contains(desk, "失败") {
		t.Fatalf("failure not reported: %q", desk)
	}
}

func TestOrderConfirmSwitches(t *testing.T) {
	a := testApp()
	for _, tc := range []struct {
		kind, side string
	}{
		{"entry", "buy"}, {"entry", "sell"}, {"close", "long"},
		{"protect", "short"}, {"cancel-protection", "long"}, {"cancel", "buy"},
	} {
		if !a.realConfirmNeeded(tc.kind, tc.side) {
			t.Fatalf("%s/%s: default must ask for confirmation", tc.kind, tc.side)
		}
	}
	c := &a.set.OrderConfirm
	c.SkipBuy = true
	if a.realConfirmNeeded("entry", "buy") || !a.realConfirmNeeded("entry", "sell") {
		t.Fatal("买入确认 did not isolate buys")
	}
	c.SkipSell, c.SkipClose, c.SkipStop, c.SkipCancel = true, true, true, true
	if a.realConfirmNeeded("entry", "sell") || a.realConfirmNeeded("close", "long") ||
		a.realConfirmNeeded("protect", "short") || a.realConfirmNeeded("cancel", "buy") {
		t.Fatal("one of the sub-switches did not skip its action")
	}
	c.SkipAll = true
	c.SkipBuy, c.SkipSell, c.SkipClose, c.SkipStop, c.SkipCancel = false, false, false, false, false
	if a.realConfirmNeeded("entry", "buy") || a.realConfirmNeeded("close", "long") {
		t.Fatal("master switch must skip every action")
	}
}

// Strategy signal alerts use TradingView's common JSON field names and are
// sent only once for a newly closed bar.
func TestStrategySignalWebhook(t *testing.T) {
	a, res := armedAuto(t)
	posts := 0
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posts++
		body, _ = io.ReadAll(r.Body)
	}))
	defer srv.Close()
	a.webhookHTTP = srv.Client()
	a.spawn = func(f func()) { f() }
	a.set.AutoTrade.SignalHook = true
	a.set.AutoTrade.SignalWebhook = srv.URL

	last := closeLastBar(a)
	bars, _ := a.displayBars()
	at := a.autoState()
	at.SignalT = bars[len(bars)-2].T
	res.Signals = []pine.StrategySignal{{Bar: len(bars) - 1, Time: last.T, Kind: "entry", ID: "Long", Side: 1, Price: last.C}}
	injectAutoResult(t, a, res)
	a.strategySignalHook()
	if posts != 1 {
		t.Fatalf("posts = %d, want 1; msg=%q", posts, at.SignalMsg)
	}
	var alert struct {
		Symbol, Action, Time, Price                                 string
		PositionSize, PrevMarketPosition, Contracts, MarketPosition string
	}
	if err := json.Unmarshal(body, &alert); err != nil {
		t.Fatalf("webhook body is not JSON: %s (%v)", body, err)
	}
	if alert.Symbol != "BTCUSDT.P" || alert.Action != "buy" || alert.Time == "" {
		t.Fatalf("unexpected alert fields: %+v", alert)
	}
	if alert.Price == "" || alert.MarketPosition != "long" || alert.PrevMarketPosition != "flat" {
		t.Fatalf("unexpected price/position: %+v", alert)
	}
	a.strategySignalHook()
	if posts != 1 {
		t.Fatalf("same bar posted again: %d", posts)
	}
}

// A close alert must advertise the position actually held in the run's
// account, not the size the entry would have opened. Without one it must be
// zero rather than a number a copy bot could use to leave a partial close.
func TestSignalLiveAmountCloseUsesPosition(t *testing.T) {
	a, _ := armedAuto(t)
	a.armAutoTrade()
	run := &a.autoTrade
	st := a.autoAccountStateFor(run.Cfg.Account)
	st.Positions = []trading.Position{{Symbol: "BTCUSDT", Side: "short", Amount: "-0.05", MarkPrice: "80000", MarginMode: "cross", PositionSide: "net"}}
	sig := pine.StrategySignal{Time: 1, Kind: "exit", ID: "Exit", Side: -1, Price: 80000}
	e := a.autoRunEntry(run)
	qty, ok, configured := a.signalLiveAmount(sig, e, run.Symbol, run.Interval)
	if !configured || !ok || math.Abs(qty-0.05) > 1e-9 {
		t.Fatalf("close live amount = %v, ok=%v configured=%v, want 0.05", qty, ok, configured)
	}
	st.Positions = nil
	qty, ok, configured = a.signalLiveAmount(sig, e, run.Symbol, run.Interval)
	if !configured || ok || qty != 0 {
		t.Fatalf("empty close live amount = %v, ok=%v configured=%v, want 0/false/true", qty, ok, configured)
	}
}

// A run that is already trading posts one alert from the order path, with the
// amount actually submitted. The chart frame must stay silent even though it
// sees the signal first: its price and balance snapshot can both be stale.
func TestArmedRunPostsSignalOnlyFromOrderPath(t *testing.T) {
	a, res := armedAuto(t)
	a.armAutoTrade()
	posts := 0
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posts++
		body, _ = io.ReadAll(r.Body)
	}))
	defer srv.Close()
	a.webhookHTTP = srv.Client()
	a.spawn = func(f func()) { f() }
	a.set.AutoTrade.SignalHook = true
	a.set.AutoTrade.SignalWebhook = srv.URL

	last := closeLastBar(a)
	bars, _ := a.displayBars()
	at := a.autoState()
	at.SignalT = bars[len(bars)-2].T
	res.Signals = []pine.StrategySignal{{Bar: len(bars) - 1, Time: last.T, Kind: "entry", ID: "Long", Side: 1, Price: last.C, Qty: 2}}
	injectAutoResult(t, a, res)
	a.strategySignalHook()
	if posts != 0 {
		t.Fatalf("chart frame posted %d alerts for an armed run: %s", posts, body)
	}
	// The order path supplies the real submitted quantity, not the script's.
	a.postSignalAlert(at.Key, at.Symbol, at.Interval, a.autoRunEntry(at), res.Signals[0], last.T, 0.003)
	if posts != 1 {
		t.Fatalf("order path posts = %d, want 1", posts)
	}
	var alert struct{ Contracts string }
	if err := json.Unmarshal(body, &alert); err != nil || alert.Contracts != "0.003" {
		t.Fatalf("alert = %s (%v), want contracts 0.003", body, err)
	}
}

// A locally rejected entry (here a short with 允许做空 off) must never tell a
// copy bot to open that position: its live amount is explicitly zero.
func TestRejectedEntryAlertHasZeroAmount(t *testing.T) {
	a, _ := armedAuto(t)
	a.armAutoTrade()
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
	}))
	defer srv.Close()
	a.webhookHTTP = srv.Client()
	a.spawn = func(f func()) { f() }
	a.set.AutoTrade.SignalHook = true
	a.set.AutoTrade.SignalWebhook = srv.URL
	a.autoTrade.Cfg.AllowShort = false

	sig := pine.StrategySignal{Time: 99, Kind: "entry", ID: "Short", Side: -1, Price: 80000, Qty: 2}
	a.autoSignalFailure(&a.autoTrade, sig, lang.T("卖出"), a.autoTrade.Symbol, lang.T("策略出现空头信号，但允许做空未开启"))
	var alert struct{ Contracts string }
	if err := json.Unmarshal(body, &alert); err != nil || alert.Contracts != "0" {
		t.Fatalf("rejected entry alert = %s (%v), want contracts 0", body, err)
	}
}

// A custom message template has every {{placeholder}} filled from the signal;
// the shape is whatever the user wrote, JSON or plain text.
func TestSignalMessageTemplate(t *testing.T) {
	a, res := armedAuto(t)
	posts := 0
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posts++
		b, _ := io.ReadAll(r.Body)
		body = string(b)
	}))
	defer srv.Close()
	a.webhookHTTP = srv.Client()
	a.spawn = func(f func()) { f() }
	a.set.AutoTrade.SignalHook = true
	a.set.AutoTrade.SignalWebhook = srv.URL
	a.set.AutoTrade.SignalMessage = "{{ticker}} {{strategy.order.action}} {{strategy.market_position}} qty={{strategy.order.contracts}} size={{strategy.position_size}} sig={{signal}} id={{id}} price={{close}}"

	last := closeLastBar(a)
	bars, _ := a.displayBars()
	at := a.autoState()
	at.SignalT = bars[len(bars)-2].T
	res.Signals = []pine.StrategySignal{{Bar: len(bars) - 1, Time: last.T, Kind: "entry", ID: "Long", Side: 1, Price: 100, Qty: 2}}
	injectAutoResult(t, a, res)
	a.strategySignalHook()
	if posts != 1 {
		t.Fatalf("posts = %d, want 1", posts)
	}
	want := "BTCUSDT.P buy long qty=2 size=2 sig=entry id=Long price=100"
	if body != want {
		t.Fatalf("template body = %q, want %q", body, want)
	}
}

// The documented Bitget and OKX alert templates must render with every
// placeholder filled; a leftover {{...}} would be rejected by the exchange.
func TestSignalMessageExchangeTemplates(t *testing.T) {
	const okx = `{"action":"{{strategy.order.action}}","instrument":"{{ticker}}","signalToken":"TOKEN","timestamp":"{{timenow}}","maxLag":"300","investmentType":"base","amount":"{{strategy.order.contracts}}","id":"{{strategy.order.id}}","marketPositionSize":"{{strategy.market_position_size}}","marketPosition":"{{strategy.market_position}}","prevMarketPosition":"{{strategy.prev_market_position}}","prevMarketPositionSize":"{{strategy.prev_market_position_size}}"}`
	const bitget = `{"action":"{{strategy.order.action}}","symbol":"{{ticker}}","time":"{{timenow}}","price":"{{close}}","positionSize":"{{strategy.position_size}}","prevMarketPosition":"{{strategy.prev_market_position}}","contracts":"{{strategy.order.contracts}}","marketPosition":"{{strategy.market_position}}"}`
	for _, tc := range []struct {
		name, msg, kind string
		side            int
	}{
		{"okx-entry", okx, "entry", 1},
		{"okx-exit", okx, "exit", 1},
		{"bitget-entry", bitget, "entry", 1},
		{"bitget-exit", bitget, "exit", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := armedAuto(t)
			a.set.AutoTrade.SignalMessage = tc.msg
			sig := pine.StrategySignal{Kind: tc.kind, ID: "Long", Side: tc.side, Price: 100, Qty: 2}
			got := a.signalAlertMessage(sig, strategyEntry{}, time.Now().UnixMilli())
			if strings.Contains(got, "{{") || strings.Contains(got, "}}") {
				t.Fatalf("unreplaced placeholder: %s", got)
			}
			if !json.Valid([]byte(got)) {
				t.Fatalf("not valid JSON: %s", got)
			}
			var m map[string]any
			_ = json.Unmarshal([]byte(got), &m)
			if tc.name == "okx-entry" {
				if m["marketPositionSize"] != "2" || m["marketPosition"] != "long" || m["prevMarketPositionSize"] != "0" || m["prevMarketPosition"] != "flat" {
					t.Fatalf("unexpected OKX position fields: %v", m)
				}
			}
			if tc.name == "okx-exit" {
				if m["marketPositionSize"] != "0" || m["marketPosition"] != "flat" || m["prevMarketPositionSize"] != "2" || m["prevMarketPosition"] != "long" {
					t.Fatalf("unexpected OKX exit position fields: %v", m)
				}
			}
		})
	}
}

// A blank message falls back to the default JSON template.
func TestSignalMessageBlankUsesDefault(t *testing.T) {
	a, res := armedAuto(t)
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
	}))
	defer srv.Close()
	a.webhookHTTP = srv.Client()
	a.spawn = func(f func()) { f() }
	a.set.AutoTrade.SignalHook = true
	a.set.AutoTrade.SignalWebhook = srv.URL
	a.set.AutoTrade.SignalMessage = "   "

	last := closeLastBar(a)
	bars, _ := a.displayBars()
	at := a.autoState()
	at.SignalT = bars[len(bars)-2].T
	res.Signals = []pine.StrategySignal{{Bar: len(bars) - 1, Time: last.T, Kind: "entry", ID: "Long", Side: 1, Price: 100}}
	injectAutoResult(t, a, res)
	a.strategySignalHook()
	if !json.Valid(body) || !strings.Contains(string(body), `"marketPosition"`) {
		t.Fatalf("blank message did not fall back to default JSON: %s", body)
	}
}

// The signal-alert test builds entry and exit alerts from the chart's
// strategy, market and configured size, then POSTs the preview to the URL.
func TestSimSignalPreviewAndSend(t *testing.T) {
	a, res := armedAuto(t)
	res.Signals = []pine.StrategySignal{
		{Kind: "entry", ID: "Long", Side: 1, Price: 100},
		{Kind: "exit", ID: "Long", Side: 1, Price: 110},
	}
	injectAutoResult(t, a, res)
	a.set.AutoTrade.SizeMode, a.set.AutoTrade.Amount = "fixed", "0.002"
	a.set.AutoTrade.SignalMessage = "{{ticker}} {{strategy.order.action}} {{signal}} {{id}} qty={{strategy.order.contracts}} pos={{strategy.position_size}} mp={{strategy.market_position}} prev={{strategy.prev_market_position}} prevSize={{strategy.prev_market_position_size}}"
	at := a.autoState()

	at.SimKind, at.SimPreview = "entry", ""
	a.buildSimSignalPreview()
	want := "BTCUSDT.P buy entry Long qty=0.002 pos=0.002 mp=long prev=flat prevSize=0"
	if at.SimPreview != want {
		t.Fatalf("entry preview = %q, want %q", at.SimPreview, want)
	}
	at.SimKind = "exit"
	a.buildSimSignalPreview()
	want = "BTCUSDT.P sell exit Long qty=0.002 pos=0 mp=flat prev=long prevSize=0.002"
	if at.SimPreview != want {
		t.Fatalf("exit preview = %q, want %q", at.SimPreview, want)
	}

	var got []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, _ = io.ReadAll(r.Body)
	}))
	defer srv.Close()
	a.webhookHTTP, a.spawn = srv.Client(), func(f func()) { f() }
	a.set.AutoTrade.SignalWebhook = srv.URL
	a.sendSimSignal()
	if string(got) != at.SimPreview {
		t.Fatalf("posted %q, want preview %q", got, at.SimPreview)
	}
	if !strings.Contains(at.SimStatus, "已发送") {
		t.Fatalf("send status = %q", at.SimStatus)
	}
	// An edited preview is what gets sent, and an empty URL is reported.
	at.SimPreview = "edited-test-message"
	a.sendSimSignal()
	if string(got) != "edited-test-message" {
		t.Fatalf("edited preview not posted: %q", got)
	}
	a.set.AutoTrade.SignalWebhook = ""
	a.sendSimSignal()
	if !strings.Contains(at.SimStatus, "请先填写信号地址") {
		t.Fatalf("missing URL status = %q", at.SimStatus)
	}
}

// Percent sizing in the preview follows the live account when connected and
// the strategy's equity when it is not, so the test works before arming.
func TestSimSignalPercentSizing(t *testing.T) {
	a, res := armedAuto(t)
	res.InitialCapital, res.Equity = 2000, 4000
	injectAutoResult(t, a, res)
	a.set.AutoTrade.SizeMode, a.set.AutoTrade.SizePct = "percent", 0.5
	a.realTrade.Balances = nil
	e, ok := a.webhookStrategyEntry()
	if !ok {
		t.Fatal("test setup: no strategy")
	}
	qty := a.simSignalQty(50000, e)
	if qty <= 0 || qty > 4000*0.5*defaultRealLeverage/50000 {
		t.Fatalf("percent qty = %v", qty)
	}
	a.realTrade.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "600"}}
	if withBalance := a.simSignalQty(50000, e); withBalance >= qty {
		t.Fatalf("live balance ignored: qty=%v withBalance=%v", qty, withBalance)
	}
}

// The auto-trade dialog exposes the test controls next to the signal template.
func TestAutoDialogSimSignal(t *testing.T) {
	a := testApp()
	a.autoState().Dialog = true
	a.addIndicator(kindOfMust(t, "strat_ma_cross"))
	a.set.AutoTrade.IndID = a.indicators[0].ID
	tt := newTester(a, true)
	tt.Frame()
	for _, want := range []string{"模拟发送测试", "生成预览", "模拟发送"} {
		if !tt.HasText(want) {
			t.Fatalf("auto dialog missing %q: %v", want, tt.Texts())
		}
	}
	preview, ok := tt.Find("生成预览")
	send, ok2 := tt.Find("模拟发送")
	if !ok || !ok2 {
		t.Fatal("buttons not found")
	}
	if send.X <= preview.X || math.Abs(float64(send.Y+send.H/2-(preview.Y+preview.H/2))) > 4 {
		t.Fatalf("send button must sit right of preview on the same row: preview=%+v send=%+v", preview, send)
	}
	shot(t, tt, "auto-sim-signal")
}

// Retained-mode controls keep their first snapshot unless they read a model
// signal. A changed preview/status and a switched test signal must repaint;
// otherwise the buttons look dead even though their callbacks ran.
func TestAutoDialogSimControlsRepaint(t *testing.T) {
	a := testApp()
	a.autoState().Dialog = true
	a.addIndicator(kindOfMust(t, "strat_ma_cross"))
	a.set.AutoTrade.IndID = a.indicators[0].ID
	at := a.autoState()
	tt := newTester(a, true)
	tt.Frame()

	at.SimPreview, at.SimStatus = "preview-from-model", "status-from-model"
	a.publishUI()
	tt.Frame()
	if !tt.HasText("status-from-model") {
		t.Fatalf("sim status kept its old snapshot: %v", tt.Texts())
	}

	tt.Scroll(ui.Point{X: 400, Y: 400}, 0, 1200)
	tt.Frame()
	click(t, tt, "生成预览")
	if at.SimPreview == "" {
		t.Fatal("Generate preview button did not build a message")
	}
	click(t, tt, "平仓")
	if at.SimKind != "exit" {
		t.Fatalf("sim kind = %q, want exit", at.SimKind)
	}
	if at.SimPreview != "" {
		t.Fatalf("switching signal kept stale preview: %q", at.SimPreview)
	}
}

func TestTradeSettingsOrderConfirm(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	openSettings(t, tt, "交易")
	for _, want := range []string{"下单确认", "启用下单确认", "买入确认", "卖出确认", "平仓确认", "止盈止损确认", "撤单确认", "策略信号通知", "启用策略信号 Webhook"} {
		if !tt.HasText(want) {
			t.Fatalf("trade settings missing %q: %v", want, tt.Texts())
		}
	}
	shot(t, tt, "trade-settings")
	click(t, tt, "买入确认")
	click(t, tt, "确认")
	if !a.set.OrderConfirm.SkipBuy {
		t.Fatalf("buy confirmation not saved: %+v", a.set.OrderConfirm)
	}
}

// Switching a confirmation off submits from the button in one step, with no
// review dialog; with it on, the same button only prepares the action.
func TestSkippedConfirmationSubmitsDirectly(t *testing.T) {
	a, _ := armedAuto(t)
	s := &a.realTrade
	s.SizeMode, s.Amount = "fixed", "0.001"
	a.reviewRealEntryUI("buy")
	if a.set.OrderConfirm.SkipBuy {
		t.Fatal("test setup: buy confirmation already off")
	}
	if s.Pending == nil {
		t.Fatal("default setting must hold the order for confirmation")
	}
	s.Pending, s.Writing = nil, false
	a.set.OrderConfirm.SkipBuy = true
	a.reviewRealEntryUI("buy")
	if s.Pending != nil {
		t.Fatalf("order still waiting for confirmation: %+v", s.Pending)
	}
	if !s.Writing {
		t.Fatalf("order was not submitted: writing=%v msg=%q", s.Writing, s.Message)
	}
}

// Switching the toolbar account must keep manual orders fully working: the
// toolbar rebinds to the new account and reloads its own balance cache, while
// the strategy's isolated account cache stays untouched.
func TestToolbarAccountSwitchKeepsManualOrdersWorking(t *testing.T) {
	a, _ := armedAuto(t)
	s := &a.realTrade
	cfgA := s.Config
	autoSt := a.autoAccountStateFor(cfgA)
	autoSt.Balances = []trading.Balance{{Asset: "USDT", Total: "1234", Free: "1234"}}
	autoSt.Updated = time.Now()

	cfgB := cfgA
	cfgB.ID, cfgB.Name, cfgB.APIKey, cfgB.Secret, cfgB.Default = "acct-b", "acct-b", "key-b", "secret-b", false
	a.trading.Profiles = []trading.Config{cfgA, cfgB}
	for i := range a.trading.Profiles {
		a.trading.Profiles[i].Default = a.trading.Profiles[i].ID == "acct-b"
	}
	a.spawn = func(fn func()) { fn() }
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) {
		return &fakeTradingAPI{balances: []trading.Balance{{Asset: "USDT", Total: "5000", Free: "5000"}}}, nil
	}

	a.realProfilesChanged()
	if got := trading.ProfileID(s.Config); got != trading.ProfileID(cfgB) {
		t.Fatalf("toolbar did not rebind to account B: %q", got)
	}
	_, free, _ := a.realBalance()
	if free != 5000 {
		t.Fatalf("manual sizing used stale cache: free=%v, want 5000", free)
	}

	s.SizeMode, s.Amount = "fixed", "0.001"
	a.reviewRealEntry("buy")
	if s.Pending == nil {
		t.Fatalf("manual order after account switch was not prepared: msg=%q", s.Message)
	}
	if s.Pending.Auto {
		t.Fatal("toolbar order must not be flagged as an auto order")
	}
	if got := s.Pending.Identity.Config.APIKey; got != "key-b" {
		t.Fatalf("manual order went to %q, want account B", got)
	}
	if got := a.autoAccountStateFor(cfgA).Balances[0].Free; got != "1234" {
		t.Fatalf("toolbar switch changed the strategy account cache: %q", got)
	}
}

// A percentage order must use the exchange's real leverage. Assuming 10x on
// a 1x account would size an order at the full available balance and get
// rejected (Bitget 40762). When leverage is unknown, sizing falls back to 1x
// and the note discloses the guess.
func TestAutoPercentSizingUsesRealLeverage(t *testing.T) {
	a, _ := armedAuto(t)
	run := a.autoState()
	st := a.autoAccountStateFor(run.Cfg.Account)
	run.Cfg.SizePct = 0.01
	st.Balances = []trading.Balance{{Asset: "USDT", Total: "47400", Free: "47400"}}
	st.AccountLeverages = nil
	st.Positions = nil

	amount, note := a.autoOrderAmount(&run.Cfg, st, "BTCUSDT", "47400")
	if got := realValue(amount); math.Abs(got-0.01) > 1e-9 {
		t.Fatalf("unknown leverage amount = %s (%v), want 0.01 at 1x", amount, got)
	}
	if !strings.Contains(note, "未知") {
		t.Fatalf("note does not disclose the leverage guess: %q", note)
	}

	st.AccountLeverages = []trading.LeverageSetting{{Symbol: "BTCUSDT", MarginMode: "cross", Value: 1}}
	amount, note = a.autoOrderAmount(&run.Cfg, st, "BTCUSDT", "47400")
	if got := realValue(amount); math.Abs(got-0.01) > 1e-9 {
		t.Fatalf("1x leverage amount = %s (%v), want 0.01", amount, got)
	}
	if strings.Contains(note, "未知") {
		t.Fatalf("known 1x leverage still flagged unknown: %q", note)
	}

	st.AccountLeverages = []trading.LeverageSetting{{Symbol: "BTCUSDT", MarginMode: "cross", Value: 10}}
	amount, _ = a.autoOrderAmount(&run.Cfg, st, "BTCUSDT", "47400")
	if got := realValue(amount); math.Abs(got-0.1) > 1e-9 {
		t.Fatalf("10x leverage amount = %s (%v), want 0.1", amount, got)
	}
}

// The default signal alert must carry an account-sized quantity, not the
// strategy script's backtest quantity. A copy bot reading contracts=0.2054
// would try to open ~9700 USDT on a 180 USDT account and be rejected.
func TestSignalAlertUsesAccountSizedAmount(t *testing.T) {
	a, _ := armedAuto(t)
	a.set.AutoTrade.SignalMessage = defaultSignalMessage
	a.set.AutoTrade.SizePct = 0.01
	run := a.autoState()
	st := a.autoAccountStateFor(run.Cfg.Account)
	run.Cfg.SizePct = 0.01
	st.Balances = []trading.Balance{{Asset: "USDT", Total: "47400", Free: "47400"}}
	st.AccountLeverages = []trading.LeverageSetting{{Symbol: "BTCUSDT", MarginMode: "cross", Value: 1}}
	st.Positions = nil

	sig := pine.StrategySignal{Kind: "entry", ID: "S", Side: -1, Price: 47400, Qty: 0.20548061791241878}
	msg := a.signalAlertMessageOn(sig, strategyEntry{}, time.Now().UnixMilli(), "BTCUSDT.P", "1m")
	var got map[string]string
	if err := json.Unmarshal([]byte(msg), &got); err != nil {
		t.Fatalf("alert is not valid JSON: %v (%s)", err, msg)
	}
	if got["contracts"] != "0.01" {
		t.Fatalf("alert contracts = %s, want account-sized 0.01", got["contracts"])
	}
	if got["positionSize"] != "-0.01" || got["marketPosition"] != "short" {
		t.Fatalf("alert position = %s/%s, want -0.01/short", got["positionSize"], got["marketPosition"])
	}

	// An exact submitted amount wins, so the alert always matches the order.
	msg = a.signalAlertMessageOn(sig, strategyEntry{}, time.Now().UnixMilli(), "BTCUSDT.P", "1m", 0.0004)
	if err := json.Unmarshal([]byte(msg), &got); err != nil {
		t.Fatal(err)
	}
	if got["contracts"] != "0.0004" {
		t.Fatalf("alert ignored the submitted amount: %s", got["contracts"])
	}
}

// The records tab must say why a webhook was not sent. A running strategy is
// no longer a reason: an enabled alert follows the signal either way.
func TestSignalHookStateReasons(t *testing.T) {
	a, _ := armedAuto(t)
	a.set.AutoTrade.SignalHook, a.set.AutoTrade.SignalWebhook = true, "https://hook.invalid/signal"
	at := a.autoState()
	at.On, at.Key = true, autoRunKey(at.IndID, at.Symbol, at.Interval)
	if on, why := a.signalHookState(at.Key); !on || why != "" {
		t.Fatalf("armed run hook = %v/%q, want enabled while running", on, why)
	}
	at.On = false
	if on, why := a.signalHookState(at.Key); !on || why != "" {
		t.Fatalf("stopped run hook = %v/%q, want enabled", on, why)
	}
	a.set.AutoTrade.SignalWebhook = ""
	if on, why := a.signalHookState(at.Key); on || !strings.Contains(why, "地址未配置") {
		t.Fatalf("empty URL hook = %v/%q", on, why)
	}
	a.set.AutoTrade.SignalHook = false
	if on, why := a.signalHookState(at.Key); on || !strings.Contains(why, "Webhook 未启用") {
		t.Fatalf("disabled hook = %v/%q", on, why)
	}
}

// A rejected signal is journaled with its full reason and still raises the
// configured alert. No order was submitted, but the signal happened.
func TestAutoEntryFailureRecordedAndAlerts(t *testing.T) {
	a, _ := armedAuto(t)
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body = string(b)
	}))
	defer srv.Close()
	a.webhookHTTP, a.spawn = srv.Client(), func(fn func()) { fn() }
	a.set.AutoTrade.SignalHook = true
	a.set.AutoTrade.SignalWebhook = srv.URL
	a.set.AutoTrade.SignalMessage = "{{ticker}} {{signal}} {{id}}"
	at := a.autoState()
	at.Cfg.AllowShort = false
	sig := pine.StrategySignal{Time: 1700000000000, Kind: "entry", ID: "S", Side: -1,
		Price: 100, Qty: 0.1, SL: math.NaN(), TP: math.NaN()}
	a.autoEntry(at, sig)
	if len(a.autoOrders) != 1 {
		t.Fatalf("failed signal produced %d order records", len(a.autoOrders))
	}
	o := a.autoOrders[0]
	if !strings.Contains(o.Status, "允许做空") {
		t.Fatalf("record has no failure reason: %+v", o)
	}
	if !o.HookOn || o.HookID == "" || len(a.autoHooks) != 1 || !strings.Contains(body, "BTCUSDT.P") {
		t.Fatalf("failed signal did not push alert: %+v hooks=%v body=%q", o, a.autoHooks, body)
	}
	a.autoState().Dialog = true
	a.autoTab = 2
	tt := newTester(a, true)
	tt.Frame()
	if !tt.HasText("失败原因：" + o.Status) {
		t.Fatalf("records tab did not show the failure detail: %v", tt.Texts())
	}
}

// A close signal with no live position is likewise recorded, not just shown
// as a transient run error, and the alert still goes out.
func TestAutoExitFailureRecordedAndAlerts(t *testing.T) {
	a, _ := armedAuto(t)
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body = string(b)
	}))
	defer srv.Close()
	a.webhookHTTP, a.spawn = srv.Client(), func(fn func()) { fn() }
	a.set.AutoTrade.SignalHook, a.set.AutoTrade.SignalWebhook = true, srv.URL
	at := a.autoState()
	sig := pine.StrategySignal{Time: 1700000000000, Kind: "exit", ID: "X", Side: -1,
		Price: 100, Qty: 0.1, SL: math.NaN(), TP: math.NaN()}
	a.autoExit(at, sig)
	if len(a.autoOrders) != 1 {
		t.Fatalf("failed close produced %d order records", len(a.autoOrders))
	}
	o := a.autoOrders[0]
	if !strings.Contains(o.Status, "没有对应方向的持仓") || o.Action != "平仓" {
		t.Fatalf("close failure record = %+v", o)
	}
	if !o.HookOn || o.HookID == "" || len(a.autoHooks) != 1 || body == "" {
		t.Fatalf("close failure did not push alert: %+v hooks=%v body=%q", o, a.autoHooks, body)
	}
}

// A failed balance refresh must not make a chart-driven webhook advertise the
// script's backtest size: a copy bot would order an amount the account cannot
// fund. With an account configured, live_* stays at zero until sizing works;
// the legacy script quantity remains available under strategy.order.*.
func TestSignalAlertStaleBalanceNeverUsesScriptQty(t *testing.T) {
	a, _ := armedAuto(t)
	a.set.AutoTrade.SignalMessage = `{"contracts":"{{live_amount}}","positionSize":"{{live_position_size}}","script":"{{strategy.order.contracts}}"}`
	st := a.autoAccountStateFor(a.autoState().Cfg.Account)
	st.Updated = time.Time{}
	st.BalanceErr = "connection reset"

	sig := pine.StrategySignal{Kind: "entry", ID: "S", Side: -1, Price: 47400, Qty: 0.20548061791241878}
	msg := a.signalAlertMessageOn(sig, strategyEntry{}, time.Now().UnixMilli(), "BTCUSDT.P", "1m")
	var got map[string]string
	if err := json.Unmarshal([]byte(msg), &got); err != nil {
		t.Fatalf("alert is not valid JSON: %v (%s)", err, msg)
	}
	if got["contracts"] != "0" || got["positionSize"] != "-0" {
		t.Fatalf("live size from stale balance = %s/%s, want 0", got["contracts"], got["positionSize"])
	}
	if got["script"] != "0.20548061791241878" {
		t.Fatalf("script quantity changed: %s", got["script"])
	}
}

// A balance refresh failure must be visible on the run instead of looking
// like a silently stuck "信号待处理", and must clear once the account recovers.
func TestAutoAccountRefreshFailureVisibleInRunStatus(t *testing.T) {
	a, _ := armedAuto(t)
	at := a.autoState()
	st := a.autoAccountStateFor(at.Cfg.Account)
	st.BalanceErr = "429 too many requests"
	st.Querying = true // keep the poll from replacing this snapshot
	closedT, _, ok := a.runBarTimes(at)
	if !ok {
		t.Fatal("no closed bar for the armed run")
	}
	at.LastBarT = closedT // keep the poll from rebuilding the injected queue
	at.Queue = []pine.StrategySignal{{Kind: "entry", ID: "S", Side: 1, Price: 100}}
	at.QueueUntil = time.Now().Add(time.Minute)

	a.pollOneAuto(at)
	if !strings.Contains(at.Wait, "余额刷新失败") || !strings.Contains(at.Wait, "429") {
		t.Fatalf("wait = %q, want the balance error", at.Wait)
	}
	if status := a.autoRunStatus(at); !strings.Contains(status, "429") {
		t.Fatalf("run status = %q, want the balance error", status)
	}

	st.BalanceErr, st.Querying, st.Updated = "", false, time.Now()
	at.Queue = nil
	a.pollOneAuto(at)
	if at.Wait != "" {
		t.Fatalf("wait not cleared after recovery: %q", at.Wait)
	}
}

// A percentage order must never be sized from a stale balance snapshot.
// After a fill, a deposit or a released margin the cached free amount can be
// minutes old; trading on it produces the wrong size (and Bitget 40762). The
// sizing path must refuse the order until the account poll refreshes it.
func TestAutoPercentSizingRequiresFreshBalance(t *testing.T) {
	a, _ := armedAuto(t)
	run := a.autoState()
	st := a.autoAccountStateFor(run.Cfg.Account)
	run.Cfg.SizePct = 0.1
	st.Balances = []trading.Balance{{Asset: "USDT", Total: "4740", Free: "4740"}}
	st.AccountLeverages = []trading.LeverageSetting{{Symbol: "BTCUSDT", MarginMode: "cross", Value: 1}}
	st.Positions = nil

	// Fresh snapshot: sizing proceeds and records the basis.
	st.Updated = time.Now()
	amount, note := a.autoOrderAmount(&run.Cfg, st, "BTCUSDT", "47400")
	if got := realValue(amount); math.Abs(got-0.01) > 1e-9 {
		t.Fatalf("fresh amount = %s (%v), want 0.01", amount, got)
	}
	if !strings.Contains(note, "4740") {
		t.Fatalf("basis does not disclose the available balance: %q", note)
	}

	// A snapshot inside the shared 12s freshness window is still usable.
	st.Updated = time.Now().Add(-8 * time.Second)
	amount, note = a.autoOrderAmount(&run.Cfg, st, "BTCUSDT", "47400")
	if got := realValue(amount); math.Abs(got-0.01) > 1e-9 {
		t.Fatalf("8s-old amount = %s (%v), want 0.01; note=%q", amount, got, note)
	}

	// Stale snapshot: refuse rather than trade on an outdated balance.
	st.Updated = time.Now().Add(-time.Minute)
	amount, note = a.autoOrderAmount(&run.Cfg, st, "BTCUSDT", "47400")
	if amount != "" {
		t.Fatalf("stale balance still produced an order: %s", amount)
	}
	if !strings.Contains(note, "刷新") {
		t.Fatalf("stale balance note does not explain the skip: %q", note)
	}
}

// A manual order left open for confirmation must not hold up any strategy.
// The two paths use separate slots; only an in-flight exchange write delays
// an automatic order.
func TestManualPendingDoesNotBlockAutoOrder(t *testing.T) {
	a, res, f := liveAuto(t)
	at := a.autoState()
	last := closeLastBar(a)
	bars, _ := a.displayBars()
	at.LastBarT = bars[len(bars)-2].T
	res.Signals = []pine.StrategySignal{{Bar: len(bars) - 1, Time: last.T,
		Kind: "entry", ID: "L", Side: 1, Price: last.C, Qty: 2}}
	injectAutoResult(t, a, res)
	a.realTrade.Pending = &realAction{Kind: "entry", Identity: a.realTrade.identity,
		Request: trading.OrderRequest{Symbol: "BTCUSDT", Side: "buy", Amount: "0.001"}}
	a.pollAutoTrade()
	if len(f.places) != 1 {
		t.Fatalf("manual confirmation dialog blocked the auto order: places=%d wait=%q", len(f.places), at.Wait)
	}
	if a.realTrade.Pending == nil {
		t.Fatal("auto path consumed the manual dialog's pending action")
	}
}

// Two accounts on the same chart must each receive their own frozen template
// when neither is armed. Taking the first match previously silenced or
// mis-priced the second account's alert.
func TestStoppedAccountsOnSharedChartGetOwnAlerts(t *testing.T) {
	a, res := armedAuto(t)
	a.file = filepath.Join(t.TempDir(), "settings.json")
	hook := &bridgeHookTransport{}
	a.webhookHTTP = &http.Client{Transport: hook}
	a.spawn = func(fn func()) { fn() }
	a.autoState().IndID = a.indicators[0].ID

	cfgB := a.trading.Profiles[0]
	cfgB.ID, cfgB.Name, cfgB.APIKey = "acct-b", "acct-b", "key-b"
	a.trading.Profiles = append(a.trading.Profiles, cfgB)

	first := a.autoState()
	first.Key = autoRunKeyForAccount(first.IndID, a.symbol, a.interval, "acct")
	first.RunID, first.Session, first.On = "run-a", "session-a", false
	first.Cfg.AlertCustom, first.Cfg.SignalHook = true, true
	first.Cfg.SignalWebhook, first.Cfg.SignalMessage = "https://hook.invalid/a", "A-{{live_amount}}"

	second := a.newAutoRunOn(first.IndID, "other", a.symbol, a.interval, "acct-b")
	second.RunID, second.Session, second.On = "run-b", "session-b", false
	second.Cfg = a.snapshotAutoRunCfg()
	second.Cfg.Account = cfgB
	second.Cfg.AlertCustom, second.Cfg.SignalHook = true, true
	second.Cfg.SignalWebhook, second.Cfg.SignalMessage = "https://hook.invalid/b", "B-{{live_amount}}"
	a.autoRuns = append(a.autoRuns, *second)

	last := closeLastBar(a)
	bars, _ := a.displayBars()
	first.SignalT = bars[len(bars)-2].T
	res.Signals = []pine.StrategySignal{{Bar: len(bars) - 1, Time: last.T,
		Kind: "entry", ID: "L", Side: 1, Price: 100, Qty: 2}}
	injectAutoResult(t, a, res)
	a.strategySignalHook()
	if len(hook.payloads) != 2 {
		t.Fatalf("alerts = %d, want one per account: %q", len(hook.payloads), hook.payloads)
	}
	joined := strings.Join(hook.payloads, "|")
	if !strings.Contains(joined, "A-") || !strings.Contains(joined, "B-") {
		t.Fatalf("alerts did not use each run's template: %q", hook.payloads)
	}
	if a.autoState().SignalKey != autoRunKey(first.IndID, a.symbol, a.interval) {
		t.Fatalf("signal cursor left the chart binding: %q", a.autoState().SignalKey)
	}
}

// Editing a run's account changes its key while the exchange is still
// answering. The stable binding id must carry the result to the same run.
func TestAutoResultFollowsRunIDAfterKeyChange(t *testing.T) {
	a, _, _ := liveAuto(t)
	run := a.autoState()
	run.RunID, run.Session, run.Key = "stable-id", "session-1", "old-key"
	other := autoTradeRuntime{Key: "old-key", RunID: "other-id", Session: "session-1"}
	if got := a.autoResultRun(run.RunID, "old-key", run.Session, &other); got != run {
		t.Fatalf("callback did not find its own run: %v", got)
	}
	run.Key = "new-key|acct-b"
	if got := a.autoResultRun(run.RunID, "old-key", run.Session, &other); got != run {
		t.Fatalf("account edit lost the in-flight callback: %v", got)
	}
	if got := a.autoResultRun(run.RunID, "old-key", "different-session", &other); got != nil {
		t.Fatalf("old session was accepted: %v", got)
	}
}

// A close whose position query keeps failing must not silently release the
// guard: the run halts until a human verifies the venue, because an old
// position could otherwise be added to or hedged by the next signal.
func TestClosingGuardHaltsRun(t *testing.T) {
	a, res, f := liveAuto(t)
	at := a.autoState()
	last := closeLastBar(a)
	bars, _ := a.displayBars()
	at.LastBarT = bars[len(bars)-2].T
	res.Signals = []pine.StrategySignal{{Bar: len(bars) - 1, Time: last.T,
		Kind: "entry", ID: "L", Side: 1, Price: last.C, Qty: 2}}
	injectAutoResult(t, a, res)
	f.positions = []trading.Position{{Symbol: "BTCUSDT", Side: "long", Amount: "0.002", MarkPrice: "100"}}
	st := a.autoAccountStateFor(at.Cfg.Account)
	st.Positions = f.positions
	at.ClosingSide, at.ClosingAt = 1, time.Now().Add(-2*autoCloseGuardTimeout)
	a.pollAutoTrade()
	if at.ClosingSide != 0 {
		t.Fatalf("stale closing guard was not released: %d", at.ClosingSide)
	}
	if !at.Halted {
		t.Fatal("guard expiry did not halt the run")
	}
	if len(at.Queue) != 0 {
		t.Fatalf("guard expiry left queued signals: %d", len(at.Queue))
	}
	if !strings.Contains(at.Error, "持仓无法确认") {
		t.Fatalf("guard expiry has no visible reason: %q", at.Error)
	}
	if !at.resync {
		t.Fatal("guard expiry did not resync the bar cursor")
	}
}

// A long exit must never close a short that happens to be the only position
// on the account: that short may belong to a manual trade.
func TestExitDoesNotCloseOppositePosition(t *testing.T) {
	pos := []trading.Position{{Symbol: "BTCUSDT", Side: "short", Amount: "-1", MarkPrice: "100"}}
	id := realIdentity{Config: trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}, Symbol: "BTCUSDT"}
	if got := autoPositionForExit(pos, id, 1); got != nil {
		t.Fatalf("long exit picked the short: %+v", got)
	}
	if got := autoPositionForExit(pos, id, -1); got == nil || got.Side != "short" {
		t.Fatalf("short exit lost its own position: %+v", got)
	}
}

// Changing a bound indicator into a non-strategy must visibly stop the run
// instead of leaving it armed with no signals.
func TestNonStrategyIndicatorPausesRun(t *testing.T) {
	a, _, _ := liveAuto(t)
	at := a.autoState()
	at.IndID = a.indicators[0].ID
	if len(a.indicators) == 0 {
		t.Fatal("test setup: no indicator")
	}
	a.indicators[0].Kind = "ma"
	a.pollAutoTrade()
	if at.On {
		t.Fatal("run stayed armed after its strategy was changed")
	}
	if !strings.Contains(at.Error, "非策略") {
		t.Fatalf("pause reason = %q", at.Error)
	}
}
