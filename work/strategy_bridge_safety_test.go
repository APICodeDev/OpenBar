package main

import (
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"candle/pine"
	"candle/trading"
)

func TestPrimaryAutoArmWaitsForBoundChartBaseline(t *testing.T) {
	a, _, _ := liveAuto(t)
	a.loading = true
	a.armAutoTrade()
	at := a.autoState()
	if !at.On || !at.resync || at.LastBarT != 0 {
		t.Fatalf("armed with unavailable baseline: on=%v resync=%v cursor=%d", at.On, at.resync, at.LastBarT)
	}
}

func TestSignalHookCorruptJournalPreventsPost(t *testing.T) {
	for _, failure := range []string{"corrupt", "write-fails"} {
		t.Run(failure, func(t *testing.T) {
			a, res := armedAuto(t)
			a.file = filepath.Join(t.TempDir(), "settings.json")
			path := a.autoHooksPath()
			if failure == "corrupt" {
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("{broken"), 0600); err != nil {
					t.Fatal(err)
				}
			} else {
				a.loadAutoHooks()
				if err := os.MkdirAll(path, 0700); err != nil {
					t.Fatal(err)
				}
			}
			hook := &bridgeHookTransport{}
			a.webhookHTTP = &http.Client{Transport: hook}
			a.spawn = func(fn func()) { fn() }
			a.set.AutoTrade.SignalHook, a.set.AutoTrade.SignalWebhook = true, "https://hook.invalid/trade"
			last := closeLastBar(a)
			a.autoState().SignalT = a.bars[len(a.bars)-2].T
			res.Signals = []pine.StrategySignal{{Time: last.T, Kind: "entry", ID: "L", Side: 1}}
			injectAutoResult(t, a, res)
			a.strategySignalHook()
			if len(hook.payloads) != 0 {
				t.Fatalf("unrecordable signal was transmitted: %q", hook.payloads)
			}
			if a.autoState().SignalMsg == "" {
				t.Fatal("journal failure was not exposed in signal status")
			}
		})
	}
}

func TestAutoAcceptedEntryWaitsForObservedFullPosition(t *testing.T) {
	a, res, f := liveAuto(t)
	at := a.autoState()
	last := closeLastBar(a)
	at.LastBarT = last.T
	a.autoEntry(at, pine.StrategySignal{Time: last.T, Kind: "entry", ID: "first", Side: 1, SL: math.NaN(), TP: math.NaN()})
	at.Queue = []pine.StrategySignal{{Time: last.T, Kind: "entry", ID: "second", Side: 1, SL: math.NaN(), TP: math.NaN()}}
	at.QueueUntil = time.Now().Add(time.Minute)
	injectAutoResult(t, a, res)
	a.pollAutoTrade()
	if len(f.places) != 1 {
		t.Fatalf("second entry preceded first observed fill: %+v", f.places)
	}
	f.positions = []trading.Position{{Symbol: "BTCUSDT", Side: "long", Amount: "0.001", MarkPrice: "80000"}}
	a.invalidateAutoAccount(at.Cfg.Account)
	a.pollAutoTrade()
	if len(f.places) != 1 {
		t.Fatal("partial fill released second entry")
	}
	f.positions[0].Amount = "0.002"
	a.invalidateAutoAccount(at.Cfg.Account)
	a.pollAutoTrade()
	if len(f.places) != 2 {
		t.Fatalf("observed full position did not release next entry: %d", len(f.places))
	}
}

func TestAutoEntryCapRejectsFreshBarEntry(t *testing.T) {
	a, res, f := liveAuto(t)
	at := a.autoState()
	at.Cfg.MaxOrders, at.Entries = 1, 1
	last := closeLastBar(a)
	at.LastBarT = a.bars[len(a.bars)-2].T
	res.Signals = []pine.StrategySignal{{Time: last.T, Kind: "entry", ID: "second", Side: 1, SL: math.NaN(), TP: math.NaN()}}
	injectAutoResult(t, a, res)
	a.pollAutoTrade()
	a.pollAutoTrade()
	if len(f.places) != 0 {
		t.Fatalf("fresh bar bypassed entry cap: %+v", f.places)
	}
	if !at.On {
		t.Fatal("entry cap must leave the run armed for exits")
	}
}

type bridgeHookTransport struct{ payloads []string }

func (h *bridgeHookTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	b, _ := io.ReadAll(r.Body)
	h.payloads = append(h.payloads, string(b))
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("ok")), Header: make(http.Header)}, nil
}

func TestSignalHookChangingChartResetsItsCursor(t *testing.T) {
	a, res := armedAuto(t)
	hook := &bridgeHookTransport{}
	a.webhookHTTP = &http.Client{Transport: hook}
	a.spawn = func(fn func()) { fn() }
	a.set.AutoTrade.SignalHook, a.set.AutoTrade.SignalWebhook = true, "https://hook.invalid/signals"
	last := closeLastBar(a)
	at := a.autoState()
	at.SignalT = a.bars[len(a.bars)-2].T
	res.Signals = []pine.StrategySignal{{Time: last.T, Kind: "entry", ID: "L", Side: 1}}
	injectAutoResult(t, a, res)
	a.strategySignalHook()
	if len(hook.payloads) != 1 {
		t.Fatalf("initial chart posts=%d, want 1", len(hook.payloads))
	}
	// A shorter timeframe's newest closed bar can precede the previous
	// chart's cursor. It must establish its own baseline on a chart switch.
	a.interval = "1m"
	at.SignalT = time.Now().Add(time.Hour).UnixMilli()
	injectAutoResult(t, a, res)
	a.strategySignalHook()
	closed, _, _ := a.closedBarTimes()
	if at.SignalT != closed {
		t.Fatalf("new chart retained old cursor=%d, want current baseline=%d", at.SignalT, closed)
	}
	if len(hook.payloads) != 1 {
		t.Fatal("chart switch replayed a historical signal")
	}
}

func TestRunSignalMessageUsesFrozenExchange(t *testing.T) {
	a, _ := armedAuto(t)
	at := a.autoState()
	at.IndID = a.indicators[0].ID
	at.Key = autoRunKey(at.IndID, at.Symbol, at.Interval)
	a.set.AutoTrade.SignalMessage = "{{exchange}} {{ticker}}"
	a.realTrade.Config.Exchange = trading.OKX
	got := a.signalAlertMessageOn(pine.StrategySignal{Kind: "entry", Side: 1}, a.autoRunEntry(at), 0, at.Symbol, at.Interval)
	if got != "BINANCE BTCUSDT.P" {
		t.Fatalf("run signal changed exchange with toolbar: %q", got)
	}
}

func TestAutoDelayedResultFollowsMovedRun(t *testing.T) {
	a, _, f := liveAuto(t)
	at := a.autoState()
	at.IndID = a.indicators[0].ID
	at.Key = autoRunKey(at.IndID, at.Symbol, at.Interval)
	oldKey := at.Key
	var jobs []func()
	a.spawn = func(fn func()) { jobs = append(jobs, fn) }
	a.autoEntry(at, pine.StrategySignal{Kind: "entry", ID: "L", Side: 1, SL: math.NaN(), TP: math.NaN()})
	if len(jobs) != 1 {
		t.Fatalf("submission jobs=%d, want 1", len(jobs))
	}
	a.autoRuns = append(a.autoRuns, *at)
	a.autoTrade = autoTradeRuntime{Key: "new-run", Session: "new-session", On: true}
	jobs[0]()
	old := a.findAutoRun(oldKey)
	if len(f.places) != 1 || old == nil || old.Orders != 1 || a.autoTrade.Orders != 0 {
		t.Fatalf("result applied to wrong run: old=%+v new=%+v orders=%d", old, a.autoTrade, len(f.places))
	}
}

func TestAutoDelayedResultDoesNotUpdateRestartedSession(t *testing.T) {
	a, _, _ := liveAuto(t)
	at := a.autoState()
	at.IndID = a.indicators[0].ID
	at.Key = autoRunKey(at.IndID, at.Symbol, at.Interval)
	at.Session = "old-session"
	var jobs []func()
	a.spawn = func(fn func()) { jobs = append(jobs, fn) }
	a.autoEntry(at, pine.StrategySignal{Kind: "entry", ID: "L", Side: 1, SL: math.NaN(), TP: math.NaN()})
	at.Session = "restarted-session"
	jobs[0]()
	if at.Orders != 0 || at.Entries != 0 {
		t.Fatalf("old request updated restarted session: orders=%d entries=%d", at.Orders, at.Entries)
	}
	if len(a.autoOrders) != 1 {
		t.Fatal("original request must remain in the historical journal")
	}
}

func TestAutoDelayedResultSurvivesRunSliceGrowth(t *testing.T) {
	a, _, _ := liveAuto(t)
	a.autoTrade.IndID = a.indicators[0].ID
	a.autoTrade.Key = autoRunKey(a.autoTrade.IndID, a.autoTrade.Symbol, a.autoTrade.Interval)
	a.autoRuns = append(a.autoRuns, a.autoTrade)
	a.autoTrade = autoTradeRuntime{}
	run := &a.autoRuns[0]
	key := run.Key
	var jobs []func()
	a.spawn = func(fn func()) { jobs = append(jobs, fn) }
	a.autoEntry(run, pine.StrategySignal{Kind: "entry", ID: "L", Side: 1, SL: math.NaN(), TP: math.NaN()})
	a.autoRuns = append(a.autoRuns, make([]autoTradeRuntime, cap(a.autoRuns)+1)...)
	jobs[0]()
	if got := a.findAutoRun(key); got == nil || got.Orders != 1 {
		t.Fatalf("delayed result lost after run slice growth: %+v", got)
	}
}

func TestAutoUnknownOrderOutcomeStopsRun(t *testing.T) {
	a, _, _ := liveAuto(t)
	f := &rejectingAutoAPI{err: &trading.UnknownOutcome{ClientID: "uncertain-entry"}}
	f.balances = a.realTrade.Balances
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return f, nil }
	at := a.autoState()
	a.autoEntry(at, pine.StrategySignal{Kind: "entry", ID: "L", Side: 1, SL: math.NaN(), TP: math.NaN()})
	if !at.Halted || len(at.Queue) != 0 || !strings.Contains(at.Error, "核对交易所") {
		t.Fatalf("uncertain order left run active: on=%v queue=%v error=%q", at.On, at.Queue, at.Error)
	}
}

func TestAutoDelayedUnknownOutcomePausesCurrentExposure(t *testing.T) {
	for _, rebind := range []bool{false, true} {
		t.Run(map[bool]string{false: "same-key-restart", true: "rebound-alias"}[rebind], func(t *testing.T) {
			a, _, _ := liveAuto(t)
			f := &rejectingAutoAPI{err: &trading.UnknownOutcome{ClientID: "old-session-entry"}}
			f.balances = a.realTrade.Balances
			a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return f, nil }
			at := a.autoState()
			at.IndID = a.indicators[0].ID
			at.Key, at.Session = autoRunKey(at.IndID, at.Symbol, at.Interval), "old-session"
			cfg := at.Cfg
			var jobs []func()
			a.spawn = func(fn func()) { jobs = append(jobs, fn) }
			a.autoEntry(at, pine.StrategySignal{Kind: "entry", ID: "old", Side: 1, SL: math.NaN(), TP: math.NaN()})
			at.Session = "new-session"
			if rebind {
				at.Symbol, at.IndID = "BYBIT:BTCUSDT.P", 999
				at.Key = autoRunKey(at.IndID, at.Symbol, at.Interval)
			}
			at.Queue = []pine.StrategySignal{{Kind: "entry", ID: "new", Side: 1}}
			a.autoRuns = append(a.autoRuns, autoTradeRuntime{Key: "unrelated", On: true, Symbol: "ETHUSDT.P", Cfg: cfg})
			otherAccount := cfg
			otherAccount.Account.ID, otherAccount.Account.APIKey = "other-account", "other-api-key"
			a.autoRuns = append(a.autoRuns, autoTradeRuntime{Key: "other-account", On: true, Symbol: "BTCUSDT.P", Cfg: otherAccount})
			jobs[0]()
			if !at.Halted || len(at.Queue) != 0 || !strings.Contains(at.Error, "核对交易所") {
				t.Fatalf("new session escaped uncertain exposure: halted=%v queue=%v error=%q", at.Halted, at.Queue, at.Error)
			}
			if at.Orders != 0 || at.Entries != 0 || a.autoRuns[0].Halted || a.autoRuns[1].Halted {
				t.Fatalf("result crossed unrelated accounting or exposure: orders=%d entries=%d unrelatedHalted=%v", at.Orders, at.Entries, a.autoRuns[0].Halted)
			}
		})
	}
}

func TestAutoDirectAPIPushesSignalWebhook(t *testing.T) {
	a, res, f := liveAuto(t)
	at := a.autoState()
	at.IndID = a.indicators[0].ID
	at.Key = autoRunKey(at.IndID, at.Symbol, at.Interval)
	hook := &bridgeHookTransport{}
	a.webhookHTTP = &http.Client{Transport: hook}
	a.set.AutoTrade.SignalHook, a.set.AutoTrade.SignalWebhook = true, "https://hook.invalid/trade"
	last := closeLastBar(a)
	at.LastBarT, at.SignalT = a.bars[len(a.bars)-2].T, a.bars[len(a.bars)-2].T
	res.Signals = []pine.StrategySignal{{Time: last.T, Kind: "entry", ID: "L", Side: 1, SL: math.NaN(), TP: math.NaN()}}
	injectAutoResult(t, a, res)
	a.strategySignalHook()
	a.pollAutoTrade()
	if len(f.places) != 1 || len(hook.payloads) != 1 {
		t.Fatalf("direct API + signal alert: orders=%d hooks=%q", len(f.places), hook.payloads)
	}
}

func TestSignalExecutionWebhookIsPausedDuringReplay(t *testing.T) {
	a, res := armedAuto(t)
	hook := &bridgeHookTransport{}
	a.webhookHTTP = &http.Client{Transport: hook}
	a.spawn = func(fn func()) { fn() }
	a.set.AutoTrade.SignalHook, a.set.AutoTrade.SignalWebhook = true, "https://hook.invalid/trade"
	last := closeLastBar(a)
	a.autoState().SignalT = a.bars[len(a.bars)-2].T
	res.Signals = []pine.StrategySignal{{Time: last.T, Kind: "entry", ID: "L", Side: 1}}
	injectAutoResult(t, a, res)
	a.replay.active = true
	a.strategySignalHook()
	if len(hook.payloads) != 0 {
		t.Fatalf("replay emitted execution-capable webhook: %q", hook.payloads)
	}
}

func TestAutoTestSignalWarningVisible(t *testing.T) {
	a := testApp()
	a.autoState().Dialog = true
	tt := newTester(a, true)
	tt.Frame()
	if !tt.HasText("仅发送测试消息；接收端可能执行真实交易，请勿使用交易回调地址测试") {
		t.Fatal("test signal view hides remote execution risk")
	}
}

type failedCloseAutoAPI struct{ autoFakeAPI }

func (f *failedCloseAutoAPI) Close(context.Context, trading.Position) (trading.Order, error) {
	f.sent = append(f.sent, "close rejected")
	return trading.Order{}, errors.New("close rejected by exchange")
}

func TestAutoFailedCloseBlocksQueuedReversalEntry(t *testing.T) {
	a, res, _ := liveAuto(t)
	f := &failedCloseAutoAPI{}
	f.balances = a.realTrade.Balances
	f.positions = []trading.Position{{Symbol: "BTCUSDT", Side: "long", Amount: "0.002", MarkPrice: "80000", MarginMode: "cross"}}
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return f, nil }
	at := a.autoState()
	st := a.autoAccountStateFor(at.Cfg.Account)
	st.Positions, st.Updated = f.positions, time.Now()
	last := closeLastBar(a)
	at.LastBarT = a.bars[len(a.bars)-2].T
	res.Signals = []pine.StrategySignal{
		{Time: last.T, Kind: "exit", ID: "reverse", Side: 1},
		{Time: last.T, Kind: "entry", ID: "reverse", Side: -1, SL: math.NaN(), TP: math.NaN()},
	}
	injectAutoResult(t, a, res)
	for range 3 {
		a.pollAutoTrade()
	}
	if len(f.places) != 0 {
		t.Fatalf("entry submitted after failed close: %q", f.sent)
	}
	if !strings.Contains(at.Error, "close rejected") {
		t.Fatalf("lost close failure: %q", at.Error)
	}
}

type pendingCloseAutoAPI struct{ autoFakeAPI }

func (f *pendingCloseAutoAPI) Close(context.Context, trading.Position) (trading.Order, error) {
	f.sent = append(f.sent, "close accepted")
	return trading.Order{ID: "close-pending"}, nil
}

func TestAutoReversalWaitsForObservedClose(t *testing.T) {
	a, res, _ := liveAuto(t)
	f := &pendingCloseAutoAPI{}
	f.balances = a.realTrade.Balances
	f.positions = []trading.Position{{Symbol: "BTCUSDT", Side: "long", Amount: "0.002", MarkPrice: "80000", MarginMode: "cross"}}
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return f, nil }
	at := a.autoState()
	st := a.autoAccountStateFor(at.Cfg.Account)
	st.Positions, st.Updated = f.positions, time.Now()
	last := closeLastBar(a)
	at.LastBarT = a.bars[len(a.bars)-2].T
	res.Signals = []pine.StrategySignal{
		{Time: last.T, Kind: "exit", ID: "reverse", Side: 1},
		{Time: last.T, Kind: "entry", ID: "reverse", Side: -1, SL: math.NaN(), TP: math.NaN()},
	}
	injectAutoResult(t, a, res)
	for range 3 {
		a.pollAutoTrade()
	}
	if len(f.places) != 0 {
		t.Fatalf("entry submitted before observed close: %q", f.sent)
	}
	f.positions = nil
	a.invalidateAutoAccount(at.Cfg.Account)
	a.pollAutoTrade()
	if len(f.places) != 1 || f.places[0].Side != "sell" {
		t.Fatalf("entry not released after observed close: %q", f.sent)
	}
}

func TestAutoReversalWaitsForOldProtectionCleanup(t *testing.T) {
	a, res, f := liveAuto(t)
	f.positions = []trading.Position{{Symbol: "BTCUSDT", Side: "long", Amount: "0.002", MarkPrice: "80000", MarginMode: "cross", PositionSide: "net"}}
	f.orders = []trading.Order{{ID: "old-stop", Symbol: "BTCUSDT", Side: "sell", Type: "stop", Algo: true, StopLoss: "70000"}}
	at := a.autoState()
	st := a.autoAccountStateFor(at.Cfg.Account)
	st.Positions, st.Orders, st.Updated = f.positions, f.orders, time.Now()
	last := closeLastBar(a)
	at.LastBarT = a.bars[len(a.bars)-2].T
	res.Signals = []pine.StrategySignal{
		{Time: last.T, Kind: "exit", ID: "reverse", Side: 1},
		{Time: last.T, Kind: "entry", ID: "reverse", Side: -1, SL: math.NaN(), TP: math.NaN()},
	}
	injectAutoResult(t, a, res)
	for range 3 {
		a.pollAutoTrade()
	}
	if len(f.places) != 0 || !strings.Contains(at.Error, "保护单") {
		t.Fatalf("entry did not wait for old protection cleanup: orders=%d error=%q", len(f.places), at.Error)
	}
	f.orders = nil
	a.invalidateAutoAccount(at.Cfg.Account)
	a.pollAutoTrade()
	if len(f.places) != 1 {
		t.Fatalf("entry not released after cleanup: %q", f.sent)
	}
}

func TestAutoCloseEstimateUsesContractFaceValue(t *testing.T) {
	for _, tc := range []struct {
		chart, native string
		known         bool
	}{
		{"BTCUSDT.P", "BTC-USDT-SWAP", true},
		{"UNKNOWNCOINUSDT.P", "UNKNOWNCOIN-USDT-SWAP", false},
	} {
		t.Run(tc.chart, func(t *testing.T) {
			a, _, f := liveAuto(t)
			at := a.autoState()
			cfg := at.Cfg.Account
			cfg.Exchange, cfg.Passphrase = trading.OKX, "test-passphrase"
			a.trading.Profiles[0], at.Cfg.Account = cfg, cfg
			at.Symbol = tc.chart
			f.positions = []trading.Position{{Symbol: tc.native, Side: "long", Amount: "2", EntryPrice: "80000", MarkPrice: "81000", MarginMode: "cross"}}
			st := a.autoAccountStateFor(cfg)
			st.Positions, st.Updated = f.positions, time.Now()
			a.autoExit(at, pine.StrategySignal{Kind: "exit", ID: "L", Side: 1})
			if len(a.autoOrders) != 1 {
				t.Fatalf("close record missing: %s", at.Error)
			}
			log := a.autoOrders[0]
			if log.HasPnL != tc.known || tc.known && math.Abs(log.PnL-20) > 1e-9 {
				t.Fatalf("contract estimate incorrect: %+v", log)
			}
		})
	}
}

// reconcilingAutoAPI answers order lookups differently by phase, so a test
// can model a venue that is briefly unreachable and then comes back.
type reconcilingAutoAPI struct {
	autoFakeAPI
	fail bool
}

func (f *reconcilingAutoAPI) Orders(ctx context.Context, symbol string, history bool) ([]trading.Order, error) {
	if f.fail {
		return nil, errors.New("network is down")
	}
	return f.orders, nil
}

func TestAutoUnknownOutcomeResumesWhenExchangeIsReachable(t *testing.T) {
	a, _, _ := liveAuto(t)
	f := &reconcilingAutoAPI{fail: true}
	f.balances = a.realTrade.Balances
	f.orders = []trading.Order{{ID: "entry-1", ClientID: "uncertain-entry", Symbol: "BTCUSDT"}}
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return f, nil }
	at := a.autoState()
	a.autoResultError(at, &trading.UnknownOutcome{ClientID: "uncertain-entry"}, "uncertain")
	if !at.Halted || at.HaltClientID != "uncertain-entry" {
		t.Fatalf("uncertain write not recorded for reconciliation: %+v", at)
	}
	// First poll cannot reach the venue: the run stays halted.
	a.autoReconcileHalted()
	if !at.Halted || !strings.Contains(at.Error, "保持暂停") {
		t.Fatalf("network failure resumed the run: halted=%v error=%q", at.Halted, at.Error)
	}
	// Network comes back; a retry is allowed once the throttle elapses.
	f.fail = false
	at.HaltChecked = time.Time{}
	a.autoReconcileHalted()
	if at.Halted || at.HaltClientID != "" || !at.resync {
		t.Fatalf("reachable exchange did not resume the run: %+v", at)
	}
	if !strings.Contains(at.LastMessage, "uncertain-entry") {
		t.Fatalf("resume did not name the reconciled order: %q", at.LastMessage)
	}
}

func TestAutoUnknownOutcomeStaysHaltedWhenOrderAbsentOnReachableExchange(t *testing.T) {
	a, _, _ := liveAuto(t)
	f := &reconcilingAutoAPI{}
	f.balances = a.realTrade.Balances
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return f, nil }
	at := a.autoState()
	a.autoResultError(at, &trading.UnknownOutcome{ClientID: "lost-write"}, "uncertain")
	a.autoReconcileHalted()
	if at.Halted {
		t.Fatalf("reachable venue with no such order kept the run halted: %+v", at)
	}
	if !strings.Contains(at.LastMessage, "未生效") {
		t.Fatalf("missing order result not explained: %q", at.LastMessage)
	}
}
