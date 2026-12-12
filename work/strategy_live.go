package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
	"candle/pine"
	"candle/trading"
)

// Strategy → live trading bridge. A strategy's signals are backtest events on
// closed bars; this file mirrors only newly closed bars' signals onto the
// connected live account, through the same review/confirm path the toolbar
// uses. Nothing here persists an armed session: a restart always needs the
// user to arm it again. Orders use the shared submission boundary.

// autoRunCfg is the configuration captured when a run is armed. Every run
// trades with its own size, protection and account snapshot: changing the
// settings dialog or the toolbar's selected account never retargets a run
// that is already live.
type autoRunCfg struct {
	SizeMode   string
	SizePct    float64
	Amount     string
	SL, TP     string
	AllowShort bool
	MaxOrders  int
	Account    trading.Config // credentials live in memory only, never in settings

	// Notification and signal-alert settings are frozen per run too, so
	// editing another run or the global dialog cannot change where this
	// run's alerts go after it is armed.
	NotifyCustom  bool // the run has saved its own notification settings
	NotifyOn      bool
	NotifyWebhook string
	AlertCustom   bool // the run has saved its own signal-alert settings
	SignalHook    bool
	SignalWebhook string
	SignalMessage string
}

// autoRunSettings is one strategy run's editable parameters. Only the
// account ID is stored, never credentials; a run armed with it freezes the
// resolved account in its own autoRunCfg at arm time.
type autoRunSettings struct {
	SizeMode   string  `json:",omitempty"`
	SizePct    float64 `json:",omitempty"`
	Amount     string  `json:",omitempty"`
	SL, TP     string  `json:",omitempty"`
	AllowShort bool    `json:",omitempty"`
	MaxOrders  int     `json:",omitempty"`
	AccountID  string  `json:",omitempty"`

	NotifyOn      bool   `json:",omitempty"`
	NotifyWebhook string `json:",omitempty"`
	SignalHook    bool   `json:",omitempty"`
	SignalWebhook string `json:",omitempty"`
	SignalMessage string `json:",omitempty"`
}

type autoTradeRuntime struct {
	RunID         string           // stable identity of the binding; survives key changes from editing the account
	Key           string           // unique id: indID|symbol|interval|accountID
	Session       string           // distinguishes a restarted run from an older in-flight request
	AccountID     string           // API account selected for this run; blank migrates to the default account
	IndID         int64            // strategy indicator id this run follows
	Native        string           // exchange-native symbol of Symbol, for orders
	Identity      realIdentity     // account identity used when this run trades
	Cfg           autoRunCfg       // frozen parameters and account for this run
	Edit          *autoRunSettings // per-run settings for the next arm; nil uses the global settings
	EditOpen      bool             // inline editor shown in the manager
	EditDraft     autoRunSettings  // editor's working copy; cancelled edits never touch Edit
	EditMax       string           // max-orders text input in the inline editor
	Halted        bool             // ambiguous exchange write; auto-reconciled when the exchange is reachable
	HaltClientID  string           // client id of the write awaiting reconciliation
	HaltConfig    trading.Config   // account the uncertain write was sent to
	HaltSymbol    string           // exchange-native symbol of that write
	HaltChecked   time.Time        // last automatic reconciliation attempt
	HaltChecking  bool             // reconciliation in flight
	On            bool             // armed for this session, never persisted
	Dialog        bool             // settings dialog open
	Symbol        string           // chart symbol the armed strategy runs on
	Interval      string           // chart interval it runs on
	Strategy      string           // display name
	LastBarT      int64            // newest closed bar already checked
	Seen          map[string]bool  // signal keys mirrored, deduped across frames
	Queue         []pine.StrategySignal
	ClosingSide   int       // accepted close must disappear from refreshed positions before another order
	ClosingAt     time.Time // when the close was accepted; the guard expires after autoCloseGuardTimeout
	ClosingOrders []trading.Order
	OpeningSide   int
	OpeningAmount float64   // observed position must include the accepted entry before another order
	QueueUntil    time.Time // the queue is dropped unsent after this
	PolledAt      time.Time // last poll; a longer gap means bars closed unwatched
	resync        bool      // skip to the newest closed bar without trading
	Orders        int       // exchange-accepted requests this session, entries and exits
	Entries       int       // exchange-accepted entries; MaxOrders caps only these
	Error         string    // last reason a signal was not mirrored
	Wait          string    // why a queued signal is waiting for the account, shown in the manager
	LastAt        time.Time // last mirrored signal
	LastMessage   string    // short status for the toolbar
	SizeMenu      bool      // size menu open
	AccountMenu   bool      // API account menu open
	NotifyMenu    bool      // notification menu open
	StrategyMenu  bool      // strategy picker open
	// The signal webhook is independent of arming: it follows the strategy
	// on the chart even when no live orders are mirrored.
	SignalT    int64
	SignalKey  string
	SignalSeen map[string]bool
	SignalMsg  string
	// SimKind picks the signal to test ("entry" or "exit"), SimPreview is
	// the editable message shown before sending, SimStatus reports what the
	// test did. None of this places an order or depends on arming.
	SimKind    string
	SimPreview string
	SimStatus  string
}

func (a *application) autoState() *autoTradeRuntime {
	at := &a.autoTrade
	if at.Seen == nil {
		at.Seen = map[string]bool{}
	}
	return at
}

// autoStrategy finds the strategy the user armed, on the active chart.
func (a *application) autoStrategy() (strategyEntry, bool) {
	cfg := &a.set.AutoTrade
	if cfg.IndID <= 0 {
		return strategyEntry{}, false
	}
	for _, e := range a.strategyEntries() {
		if e.ind.ID == cfg.IndID && e.kind != nil && e.kind.script != nil {
			return e, true
		}
	}
	return strategyEntry{}, false
}

// armAutoTrade turns the bridge on for the current chart. It refuses unless
// live trading is already on and the strategy is on this very chart, so a
// signal can never be sent for another market's account.
func (a *application) armAutoTrade() {
	defer a.publishUI()
	at := a.autoState()
	global := &a.set.AutoTrade
	e, ok := a.autoStrategy()
	if !ok || !a.realTrade.On {
		at.Error = lang.T("请先选择策略，并打开真实交易工具栏")
		return
	}
	runCfg, err := a.runCfg(at)
	if err != nil {
		at.Error = err.Error()
		return
	}
	account := runCfg.Account
	// A spot account has no position to close on an exit signal, so the
	// bridge would only ever buy.
	if account.Market != trading.Perpetual {
		at.Error = lang.T("策略自动交易仅支持永续合约账户：现货无法按平仓信号卖出")
		return
	}
	// The auto account must be able to trade the armed chart. Its exchange
	// symbol is spelled differently (BTCUSDT.P on the chart, BTC-USDT-SWAP
	// at OKX). The toolbar may be bound to a different market: it no longer
	// decides which account this run trades.
	if _, err := realChartSymbol(account, a.symbol); err != nil {
		at.Error = err.Error()
		return
	}
	// Only this current-chart entry consumes the settings dialog's input
	// buffer, and only when the run has no edited copy of its own. Restarting
	// a saved run goes through armRun and keeps its own MaxOrders, so a stale
	// global value cannot overwrite it.
	if at.Edit == nil {
		if s := strings.TrimSpace(atMaxOrders); s != "" {
			if n, err := strconv.Atoi(s); err == nil && n >= 0 {
				runCfg.MaxOrders = n
				global.MaxOrders = n
			}
		}
	}
	newKey := autoRunKeyForAccount(global.IndID, a.symbol, a.interval, account.ID)
	candidate := &autoTradeRuntime{Symbol: a.symbol, AccountID: account.ID, Cfg: autoRunCfg{Account: account}}
	// Only a second run on the same account would share this position. A
	// different API account may run the very same chart strategy independently.
	if clash := a.conflictingAutoRun(candidate, at); clash != nil {
		at.Error = lang.F("账户 %s 的品种 %s 已有运行中的策略，请先停止后再启动", tradingProfileLabel(account), a.symbol)
		return
	}
	// Starting a different strategy must not stop the one already running on
	// another account or market: park the old primary as an extra run so both
	// keep mirroring. Only a fight over the same account position stops it.
	if at.On && at.Key != "" && at.Key != newKey {
		old := *at
		if a.autoRunsConflict(candidate, &old) {
			old.On = false
			old.Queue = nil
			old.Wait = ""
			old.LastMessage = lang.T("已停止（同一账户同一品种只允许一个运行）")
		}
		found := false
		for i := range a.autoRuns {
			if a.autoRuns[i].Key == old.Key {
				a.autoRuns[i] = old
				found = true
			}
		}
		if !found {
			a.autoRuns = append(a.autoRuns, old)
		}
	}
	// Freeze the parameters and account now. Later dialog or toolbar changes
	// cannot retarget a run that is already live.
	if at.RunID == "" {
		at.RunID = realClientID()
	}
	at.Cfg = runCfg
	at.On, at.Error, at.Wait, at.Orders, at.Entries = true, "", "", 0, 0
	at.Session, at.Halted = realClientID(), false
	at.HaltClientID, at.HaltChecking, at.HaltChecked = "", false, time.Time{}
	at.HaltConfig, at.HaltSymbol = trading.Config{}, ""
	at.LastMessage = lang.T("已启动")
	at.Seen = map[string]bool{}
	at.Queue = nil
	at.ClosingSide, at.ClosingAt = 0, time.Time{}
	at.ClosingOrders = nil
	at.OpeningSide, at.OpeningAmount = 0, 0
	// Start from the last CLOSED bar as it is now. Signals are recorded at
	// their fill bar's open; the newest fill on a forming bar is still ahead
	// of us, so the cursor sits one bar back and catches it when it closes.
	at.Symbol, at.Interval = a.symbol, a.interval
	at.Strategy = lang.T(e.kind.name)
	at.IndID, at.Key, at.AccountID = global.IndID, newKey, account.ID
	closed, _, baselineOK := a.runBarTimes(at)
	at.LastBarT = closed
	at.PolledAt, at.resync = time.Now(), !baselineOK
	if id, err := a.autoIdentityFor(at); err == nil {
		at.Native, at.Identity = id.Symbol, id
		st := a.autoAccountStateFor(id.Config)
		st.Updated = time.Time{} // fetch this account's own balances before the first signal
		a.refreshAutoAccounts()
	}
	a.registerRun(at)
	a.save()
	a.notify(lang.T("策略自动交易已启动：只对新收盘的信号下单"), "")
}

func (a *application) disarmAutoTrade() {
	defer a.publishUI()
	at := a.autoState()
	at.On = false
	at.Dialog = false
	at.Queue = nil
	at.Wait = ""
	at.LastMessage = lang.T("已停止")
	// The settings page's stop button is the single "stop trading" switch a
	// user expects: leaving extra runs armed here would keep placing orders
	// after the dialog says everything is stopped.
	for i := range a.autoRuns {
		a.autoRuns[i].On = false
		a.autoRuns[i].Queue = nil
		a.autoRuns[i].Wait = ""
		a.autoRuns[i].LastMessage = lang.T("已停止")
	}
	a.invalidateIdleAutoAccounts()
	a.notify(lang.T("策略自动交易已全部停止"), "")
	a.save()
}

// autoPollGap is how long the 2s poll may go quiet before the bridge stops
// trusting its cursor: live trading was off, or the machine slept.
const autoPollGap = 10 * time.Second

// autoSignalLife is how long after its bar closed a signal may still be
// sent, while the account refreshes between the orders of one bar.
const autoSignalLife = time.Minute

// autoCloseGuardTimeout bounds the "wait for the position to disappear"
// guard. A failing position query must not leave a run silently idle forever.
const autoCloseGuardTimeout = 90 * time.Second

// closedBarTimes is the open time of the chart's newest closed bar and of
// the bar before it. The last bar is still forming unless its whole
// interval has elapsed.
func (a *application) closedBarTimes() (closed, prev int64, ok bool) {
	bars, _ := a.displayBars()
	n := len(bars)
	if n == 0 {
		return 0, 0, false
	}
	if time.Now().UnixMilli()+a.clock < bars[n-1].T+a.intervalMs() {
		n--
	}
	if n == 0 {
		return 0, 0, false
	}
	if n > 1 {
		prev = bars[n-2].T
	}
	return bars[n-1].T, prev, true
}

// newBarSignals are the strategy's signals on the bar that closed at closed,
// after the cursor. Older ones are never sent late: they belong to bars that
// closed while nobody was watching.
func newBarSignals(signals []pine.StrategySignal, cursor, closed, prev int64) []pine.StrategySignal {
	from := max(cursor, prev)
	var out []pine.StrategySignal
	for _, sig := range signals {
		if sig.Time > from && sig.Time <= closed {
			out = append(out, sig)
		}
	}
	return out
}

// pollAutoTrade is called from the live account's 2s timer. Every armed run
// is polled; the account's Writing/Pending lock serializes their orders so a
// signal from one strategy never overlaps another's.
func (a *application) pollAutoTrade() {
	a.loadAutoOrders()
	a.refreshAutoAccounts()
	a.autoReconcileHalted()
	primary := &a.autoTrade
	if primary.On {
		a.pollOneAuto(primary)
	}
	for i := range a.autoRuns {
		run := &a.autoRuns[i]
		if run.On {
			a.pollOneAuto(run)
		}
	}
}

// autoWriteBusy is true only while an exchange write is in flight or a
// strategy order of its own is queued for submission. A manual order waiting
// for the user's confirmation lives in realTrade.Pending and must never block
// any strategy run: the two paths use separate slots.
func (a *application) autoWriteBusy() bool {
	return a.realTrade.Writing || a.realTrade.AutoPending != nil
}

// pollOneAuto checks the newest CLOSED bar only, so a forming candle can never
// fire an order early, and sends that bar's signals one at a time, in the
// strategy's order: a reversal closes the old position before the new one.
func (a *application) pollOneAuto(at *autoTradeRuntime) {
	if !at.On {
		return
	}
	// A halted run cannot send while an uncertain write is being reconciled,
	// but it still walks the bars below so every new signal is journaled.
	now := time.Now()
	if now.Sub(at.PolledAt) > autoPollGap {
		at.resync = true
	}
	at.PolledAt = now
	if !a.realTrade.On {
		reason := lang.T("真实交易已关闭，自动交易暂停")
		a.expireAutoQueue(at, reason)
		at.Error, at.resync = reason, true
		return
	}
	if !a.autoRunStrategyStillUsable(at) {
		reason := lang.T("策略指标已被删除或改为非策略，运行已暂停；请重新选择策略")
		a.expireAutoQueue(at, reason)
		at.On, at.Error, at.Wait = false, reason, ""
		at.LastMessage, at.resync = reason, true
		return
	}
	id, err := a.autoIdentityFor(at)
	if err != nil {
		at.Error = err.Error()
		return
	}
	// Each run reads its bound chart, including charts on hidden tabs.
	closedT, prevT, ok := a.runBarTimes(at)
	if !ok {
		// The run stays armed, but without a matching chart cell there are no
		// bars to signal on. Surface that in the manager instead of claiming
		// the strategy is still running.
		reason := lang.T("绑定图表周期不可用，已暂停下单")
		a.expireAutoQueue(at, reason)
		at.Error, at.resync = reason, true
		return
	}
	if at.Error == lang.T("绑定图表周期不可用，已暂停下单") {
		at.Error = ""
	}
	if at.resync {
		a.expireAutoQueue(at, lang.T("策略数据已重新同步，等待中的信号未下单"))
		at.LastBarT, at.resync = max(at.LastBarT, closedT), false
		return
	}
	if closedT > at.LastBarT {
		fresh := newBarSignals(a.runResultSignals(at), at.LastBarT, closedT, prevT)
		at.LastBarT = closedT
		iv, _ := market.ParseInterval(at.Interval)
		queued := autoQueue(fresh, at.Seen)
		at.Queue, at.QueueUntil = queued, time.UnixMilli(closedT+iv.Ms()-a.clock).Add(autoSignalLife)
		a.journalAutoSignals(at, queued, id.Symbol)
		a.journalSkippedAutoSignals(at, fresh, queued, id.Symbol)
	}
	// The cap limits new risk only. Once it is reached, queued exits still
	// run so an open position can always be flattened; the run stays armed.
	if max := at.Cfg.MaxOrders; max > 0 && at.Entries >= max {
		reason := lang.F("已达到本次会话的开仓上限 %d 笔，仅处理平仓信号", max)
		var dropped []pine.StrategySignal
		kept := at.Queue[:0]
		for _, queued := range at.Queue {
			if queued.Kind == "entry" {
				dropped = append(dropped, queued)
				continue
			}
			kept = append(kept, queued)
		}
		at.Queue = kept
		a.expireAutoSignals(at, dropped, reason)
		at.Error = reason
	}
	if len(at.Queue) == 0 {
		at.Wait = "" // nothing waiting on the account any more
		return
	}
	// An uncertain write keeps the run halted until the venue answers, but a
	// signal on a bar that closed meanwhile still gets an audit row.
	if at.Halted {
		reason := at.Error
		if reason == "" {
			reason = lang.T("自动交易已暂停，信号未提交")
		}
		a.expireAutoQueue(at, reason)
		at.Wait = reason
		return
	}
	busy := a.autoWriteBusy()
	if now.After(at.QueueUntil) {
		// A busy order slot is temporary; keep the signal alive rather than
		// expiring it while the previous order finishes.
		if busy && len(at.Queue) > 0 {
			at.QueueUntil = now.Add(autoSignalLife)
		} else {
			msg := lang.F("%d 个信号等待账户就绪超时，已放弃", len(at.Queue))
			if at.Wait != "" {
				msg += " · " + at.Wait
			}
			a.expireAutoQueue(at, msg)
			at.Error, at.Wait = msg, ""
			return
		}
	}
	// Serialization defers a signal by one poll. It never fails or drops it.
	if busy {
		at.Wait = lang.T("上一笔订单处理中，等待结果")
		return
	}
	head := at.Queue[0]
	// Only a new position needs a fresh balance. An exit closes exposure that
	// already exists and must still work while balance queries are failing.
	if head.Kind == "entry" && !a.autoAccountReady(id.Config) {
		if reason := a.autoAccountWaitReason(id.Config); reason != "" {
			at.Wait = reason
		}
		return
	}
	at.Wait = ""
	st := a.autoAccountStateFor(id.Config)
	// A stale order list may hide old protection orders. Warn and proceed:
	// sending the signal and journaling it outrank a read-only failure.
	if at.ClosingSide != 0 && st.OrderErr != "" {
		at.Error = lang.F("订单列表刷新失败，已按最新持仓继续下单，请核对旧保护单：%s", st.OrderErr)
		at.ClosingSide, at.ClosingOrders, at.ClosingAt = 0, nil, time.Time{}
	}
	if at.OpeningSide != 0 {
		p := autoPosition(st.Positions, id, at.OpeningSide)
		if p == nil || math.Abs(realValue(p.Amount))+max(1e-12, at.OpeningAmount*1e-9) < at.OpeningAmount {
			at.Error = lang.T("开仓已提交，等待交易所持仓确认后继续处理信号")
			return
		}
		at.OpeningSide, at.OpeningAmount = 0, 0
		at.Error = ""
	}
	if at.ClosingSide != 0 {
		if autoPosition(st.Positions, id, at.ClosingSide) != nil {
			if !at.ClosingAt.IsZero() && time.Since(at.ClosingAt) > autoCloseGuardTimeout {
				reason := lang.T("平仓后持仓无法确认，已解除等待；请人工核对，后续信号按新收盘价处理")
				a.expireAutoQueue(at, reason)
				at.Error, at.Wait, at.resync = reason, "", true
				at.ClosingSide, at.ClosingOrders, at.ClosingAt = 0, nil, time.Time{}
			}
			return
		}
		for _, old := range at.ClosingOrders {
			for _, current := range st.Orders {
				if current.Symbol != old.Symbol {
					continue
				}
				if old.ID != "" && current.ID == old.ID || old.ClientID != "" && current.ClientID == old.ClientID {
					at.Error = lang.T("旧持仓保护单仍在，后续下单已暂停；请核对并撤销残留保护单")
					return
				}
			}
		}
		at.ClosingSide, at.ClosingOrders, at.ClosingAt = 0, nil, time.Time{}
		at.Error = ""
	}
	sig := at.Queue[0]
	at.Queue = at.Queue[1:]
	at.Seen[autoSignalKey(sig)] = true
	switch sig.Kind {
	case "entry":
		a.autoEntry(at, sig)
	case "exit", "close":
		a.autoExit(at, sig)
	}
}

// autoQueue orders one closed bar's signals for sending: exits as they came,
// and only the bar's last entry, so a script that queues several entries on
// one candle does not multiply the live position.
func autoQueue(fresh []pine.StrategySignal, seen map[string]bool) []pine.StrategySignal {
	lastEntry := -1
	for i, sig := range fresh {
		if sig.Kind == "entry" {
			lastEntry = i
		}
	}
	var out []pine.StrategySignal
	for i, sig := range fresh {
		if sig.Kind == "entry" && i != lastEntry || seen[autoSignalKey(sig)] {
			continue
		}
		out = append(out, sig)
	}
	return out
}

func autoSignalKey(s pine.StrategySignal) string {
	return fmt.Sprintf("%d|%s|%s|%d", s.Time, s.Kind, s.ID, s.Side)
}

// autoOrderSignalKey is the journal's unique key for one signal of one run.
// It matches the signal webhook's id so an alert and its order outcome can be
// stored as one row instead of two, or zero.
func autoOrderSignalKey(key string, s pine.StrategySignal) string {
	return key + "|" + autoSignalKey(s)
}

// Pending records are real audit rows, but they are not confirmed orders. The
// prefix lets the records tab and run activity distinguish them from failures.
const autoPendingPrefix = "待确认："

func autoPendingStatus(msg string) string { return lang.T(autoPendingPrefix) + msg }

func isAutoPendingStatus(status string) bool {
	return strings.HasPrefix(status, lang.T(autoPendingPrefix))
}

func signalAction(s pine.StrategySignal) string {
	if s.Kind == "entry" {
		return autoEntryAction(s.Side)
	}
	return lang.T("平仓")
}

func (a *application) autoSignalLogBase(key, strategy, symbol, interval string, cfg *autoRunCfg, s pine.StrategySignal) autoOrderLog {
	log := autoOrderLog{
		Key: key, Sig: autoOrderSignalKey(key, s), Strategy: strategy, Signal: s.ID,
		Action: signalAction(s), Symbol: symbol, Interval: interval,
	}
	if cfg != nil {
		log.Account = tradingProfileLabel(cfg.Account)
		log.Params = a.autoParamsText(cfg)
	}
	return log
}

// journalAutoSignals records a closed bar's signals as soon as they enter the
// queue. Later submission and result paths update the same signal_key, so a
// signal is never missing because the account was busy, the run was halted or
// the app stopped before the order finished.
func (a *application) journalAutoSignals(at *autoTradeRuntime, signals []pine.StrategySignal, symbol string) {
	if len(signals) == 0 {
		return
	}
	hookOn, hookState := a.signalHookState(at.Key)
	for _, sig := range signals {
		log := a.autoSignalLogBase(at.Key, at.Strategy, symbol, at.Interval, &at.Cfg, sig)
		log.Status = lang.T("信号已接收，等待下单")
		log.HookOn, log.HookState = hookOn, hookState
		a.appendAutoOrder(log)
	}
}

// journalSkippedAutoSignals records the signals that deduplication kept out of
// the queue, so every strategy signal has a row. A row that already carries a
// later outcome is left alone: that result is authoritative.
func (a *application) journalSkippedAutoSignals(at *autoTradeRuntime, fresh, queued []pine.StrategySignal, symbol string) {
	if len(fresh) == 0 {
		return
	}
	keep := make(map[string]bool, len(queued))
	for _, s := range queued {
		keep[autoSignalKey(s)] = true
	}
	lastEntry := -1
	for i, s := range fresh {
		if s.Kind == "entry" {
			lastEntry = i
		}
	}
	hookOn, hookState := a.signalHookState(at.Key)
	for i, s := range fresh {
		if keep[autoSignalKey(s)] {
			continue
		}
		sig := autoOrderSignalKey(at.Key, s)
		known := false
		for _, row := range a.autoOrders {
			if row.Sig == sig && row.Key == at.Key {
				known = true
				break
			}
		}
		if known {
			continue
		}
		reason := lang.T("重复信号，已忽略")
		if s.Kind == "entry" && i != lastEntry {
			reason = lang.T("同一根 K 线多次入场，仅最后一笔下单")
		}
		log := a.autoSignalLogBase(at.Key, at.Strategy, symbol, at.Interval, &at.Cfg, s)
		log.Status, log.HookOn, log.HookState = reason, hookOn, hookState
		a.appendAutoOrder(log)
	}
}

// expireAutoSignals journals every signal that will not become an order. The
// signal alert is independent of execution, so a pushed webhook must never be
// the only record that a signal existed.
func (a *application) expireAutoSignals(at *autoTradeRuntime, signals []pine.StrategySignal, reason string) {
	reason = strings.TrimSpace(reason)
	if reason == "" || len(signals) == 0 {
		return
	}
	hookOn, hookState := a.signalHookState(at.Key)
	for _, sig := range signals {
		log := a.autoSignalLogBase(at.Key, at.Strategy, at.Symbol, at.Interval, &at.Cfg, sig)
		log.Status, log.HookOn, log.HookState = reason, hookOn, hookState
		hookID := autoOrderSignalKey(at.Key, sig)
		if a.findAutoHook(hookID) != nil {
			log.HookID = hookID
		}
		a.appendAutoOrder(log)
	}
}

func (a *application) expireAutoQueue(at *autoTradeRuntime, reason string) {
	a.expireAutoSignals(at, at.Queue, reason)
	at.Queue = nil
}

// autoPositionForExit normally honours the strategy's side. A run armed
// mid-history can diverge from the script's simulated position, and a reversal
// signal then names a side the account never held. With a single live position
// on this symbol the only safe close is that actual position; with several,
// refuse instead of guessing which exposure to flatten.
func autoPositionForExit(positions []trading.Position, id realIdentity, side int) *trading.Position {
	if p := autoPosition(positions, id, side); p != nil {
		return p
	}
	var held []*trading.Position
	for i := range positions {
		p := &positions[i]
		if p.Symbol == id.Symbol && math.Abs(realValue(p.Amount)) > 0 {
			held = append(held, p)
		}
	}
	if len(held) == 1 {
		return held[0]
	}
	return nil
}

// autoEntryAction labels a failed signal the same way a submitted order is
// labelled, so the records tab reads consistently.
func autoEntryAction(side int) string {
	if side < 0 {
		return lang.T("卖出")
	}
	return lang.T("买入")
}

// autoSignalFailure journals a strategy signal that never became an order.
// It keeps the full reason, the run's frozen parameters and the alert state,
// and still pushes the configured signal webhook: an alert follows the
// signal, not the order's outcome.
func (a *application) autoSignalFailure(at *autoTradeRuntime, sig pine.StrategySignal, action, symbol, reason string) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return
	}
	at.Error = reason
	hookOn, hookState := a.signalHookState(at.Key)
	// A rejected entry never reached the exchange: a copy bot must not open
	// the position the user disallowed (e.g. a short with AllowShort off).
	var hookID string
	if sig.Kind == "entry" {
		hookID = a.postSignalAlert(at.Key, at.Symbol, at.Interval, a.autoRunEntry(at), sig, sig.Time, 0)
	} else {
		hookID = a.postSignalAlert(at.Key, at.Symbol, at.Interval, a.autoRunEntry(at), sig, sig.Time)
	}
	// A broken journal must keep blocking entries. appendAutoOrder's write
	// clears the error on success, so restore a pre-existing failure here.
	journalErr := a.autoOrdersErr
	log := a.autoSignalLogBase(at.Key, at.Strategy, symbol, at.Interval, &at.Cfg, sig)
	log.Action, log.Status = action, reason
	log.HookOn, log.HookState, log.HookID = hookOn, hookState, hookID
	a.appendAutoOrder(log)
	a.autoOrdersErr = journalErr
}

// requeueAutoSignal puts a signal back at the head of its run's queue instead
// of treating a busy order slot as a failed signal. Its placeholder row stays
// "等待下单" until this signal is really sent, succeeds or expires.
func (a *application) requeueAutoSignal(at *autoTradeRuntime, sig pine.StrategySignal, reason string) {
	at.Queue = append([]pine.StrategySignal{sig}, at.Queue...)
	delete(at.Seen, autoSignalKey(sig))
	if reason != "" {
		at.Wait = reason
	}
}

// autoEntry mirrors a strategy's entry. Protection prices come from the
// script's strategy.exit when available, else from the configured overrides.
func (a *application) autoEntry(at *autoTradeRuntime, sig pine.StrategySignal) {
	s, cfg := &a.realTrade, &at.Cfg
	a.loadAutoOrders()
	action := autoEntryAction(sig.Side)
	if at.Halted {
		reason := at.Error
		if reason == "" {
			reason = lang.T("自动交易已暂停，信号未提交")
		}
		a.autoSignalFailure(at, sig, action, at.Symbol, reason)
		return
	}
	if a.autoOrdersErr != "" {
		a.autoSignalFailure(at, sig, action, at.Symbol, a.autoOrdersErr)
		return
	}
	if sig.Side < 0 && !cfg.AllowShort {
		a.autoSignalFailure(at, sig, action, at.Symbol, lang.T("策略出现空头信号，但允许做空未开启"))
		return
	}
	id, err := a.autoIdentityFor(at)
	if err != nil {
		a.autoSignalFailure(at, sig, action, at.Symbol, err.Error())
		return
	}
	if a.autoWriteBusy() {
		a.requeueAutoSignal(at, sig, lang.T("上一笔订单处理中，等待结果"))
		return
	}
	// Balance is the only hard prerequisite for sizing a new position. It is
	// checked here as well as in the poll so a direct entry call cannot trade
	// on a stale figure; other account queries are advisory.
	if !a.autoAccountReady(id.Config) {
		reason := a.autoAccountWaitReason(id.Config)
		if reason == "" {
			reason = lang.T("账户余额未刷新到最新，跳过本次下单并等待刷新")
		}
		a.autoSignalFailure(at, sig, action, id.Symbol, reason)
		return
	}
	st := a.autoAccountStateFor(id.Config)
	side := "buy"
	if sig.Side < 0 {
		side = "sell"
	}
	sl, tp := strings.TrimSpace(cfg.SL), strings.TrimSpace(cfg.TP)
	if sl == "" && validPrice(sig.SL) {
		sl = strconv.FormatFloat(sig.SL, 'f', -1, 64)
	}
	if tp == "" && validPrice(sig.TP) {
		tp = strconv.FormatFloat(sig.TP, 'f', -1, 64)
	}
	a.reviewAutoEntry(at, id, st, side, sl, tp)
	if s.AutoPending == nil {
		a.autoSignalFailure(at, sig, action, id.Symbol, lang.F("信号 %s 未生成订单：%s", sig.ID, s.Message))
		return
	}
	logAmt := qtyOf(s.AutoPending.Request.Amount)
	openingAmount := logAmt
	if p := autoPosition(st.Positions, id, sig.Side); p != nil {
		openingAmount += math.Abs(realValue(p.Amount))
	}
	// Market orders carry no limit price in the request. Record the run's
	// quoted price (the same one used to size the order) instead of zero.
	logPrice := priceOf(s.AutoPending.Request.Price)
	if logPrice <= 0 {
		logPrice = a.autoPrice(at)
	}
	if logPrice <= 0 {
		logPrice = sig.Price
	}
	at.Error = ""
	hookOn, hookState := a.signalHookState(at.Key)
	hookID := a.postSignalAlert(at.Key, at.Symbol, at.Interval, a.autoRunEntry(at), sig, sig.Time, logAmt)
	log := a.autoSignalLogBase(at.Key, at.Strategy, id.Symbol, at.Interval, cfg, sig)
	log.Action, log.Amount, log.Price = action, logAmt, logPrice
	log.SizeBasis = s.AutoPending.SizeNote
	log.HookOn, log.HookState, log.HookID = hookOn, hookState, hookID
	// Journal the submission before dispatch: even a crash before the
	// exchange answer must leave an auditable row for this signal.
	log.Status = lang.T("订单已提交，等待交易所确认")
	a.appendAutoOrder(log)
	if at.Session == "" {
		at.Session = realClientID()
	}
	runID, key, session := at.RunID, at.Key, at.Session
	s.AutoPending.AutoDone = func(err error, message string) {
		run := a.autoResultRun(runID, key, session, at)
		if err != nil {
			a.pauseUncertainAutoExposure(id, err, message)
			log.Status = message
			a.appendAutoOrder(log)
			if run != nil {
				a.autoResultError(run, err, message)
			}
			return
		}
		a.invalidateAutoAccount(id.Config)
		log.Status = ""
		if run == nil {
			a.appendAutoOrder(log)
			return
		}
		run.Error = ""
		run.Orders++
		run.Entries++
		run.OpeningSide, run.OpeningAmount = sig.Side, openingAmount
		run.LastAt = time.Now()
		run.LastMessage = lang.F("已提交 %s 信号%s请求 %s", sig.ID, action, id.Symbol)
		a.appendAutoOrder(log)
	}
	a.confirmAutoTrade()
}

// autoResultRun resolves a request's original session after UI changes or
// slice growth have moved the run. Historical results are still journaled.
func (a *application) autoResultRun(runID, key, session string, fallback *autoTradeRuntime) *autoTradeRuntime {
	var run *autoTradeRuntime
	if runID != "" {
		// The run key changes when the user edits the account before the
		// exchange answers. The binding id does not, so the result still
		// reaches the same run instead of being silently discarded.
		for _, r := range a.allAutoRuns() {
			if r.RunID == runID {
				run = r
				break
			}
		}
		if run == nil {
			run = fallback
		}
	} else {
		run = a.findAutoRun(key)
	}
	if run == nil {
		run = fallback
	}
	if key == "" && runID == "" {
		run = fallback
	}
	if run == nil || run.Session != session {
		return nil
	}
	return run
}

func (a *application) autoResultError(run *autoTradeRuntime, err error, message string) {
	run.Error = message
	var unknown *trading.UnknownOutcome
	if errors.As(err, &unknown) {
		run.Halted, run.Queue = true, nil
		// Keep enough context to reconcile automatically: the client id
		// identifies the write at the exchange, and the frozen account and
		// native symbol say where to look. A network outage leaves it halted
		// and retries on the next poll; a successful query clears it without
		// asking the user to restart.
		run.HaltClientID, run.HaltConfig, run.HaltSymbol = unknown.ClientID, run.Cfg.Account, run.Native
		run.HaltChecked, run.HaltChecking = time.Time{}, false
		run.Error = lang.F("订单结果不确定，等待自动核对交易所订单与持仓：%s", message)
	}
}

// autoReconcileHalted resolves an uncertain write as soon as the exchange can
// be queried. It never guesses: with no answer from the venue the run stays
// halted, because retrying a write that may already have filled would double
// the position. A successful query that finds the order (working or filled)
// means the exposure is known, so the run resumes from the newest closed bar
// without replaying the old signal. A successful query that finds no order
// means the write did not take effect; the run also resumes, and its next
// signal sizes from a freshly refreshed account.
func (a *application) autoReconcileHalted() {
	for _, run := range a.allAutoRuns() {
		if !run.On || !run.Halted || run.HaltChecking || run.HaltClientID == "" {
			continue
		}
		if !run.HaltChecked.IsZero() && time.Since(run.HaltChecked) < 8*time.Second {
			continue
		}
		cfg := run.HaltConfig
		client, err := a.tradingClient(cfg)
		if err != nil {
			run.Error = lang.F("自动核对失败，保持暂停，稍后重试：%s", err)
			run.HaltChecked = time.Now()
			continue
		}
		run.HaltChecking, run.HaltChecked = true, time.Now()
		symbol := run.HaltSymbol
		clientID := run.HaltClientID
		runID, key, session := run.RunID, run.Key, run.Session
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		a.spawn(func() {
			defer cancel()
			open, oe := client.Orders(ctx, symbol, false)
			done, de := client.Orders(ctx, symbol, true)
			a.post(func() {
				// Fall back to the run we started from: a candidate may have no
				// key yet, while a live run is matched by key and session.
				target := a.autoResultRun(runID, key, session, run)
				if target == nil {
					return
				}
				target.HaltChecking = false
				if !target.Halted || target.HaltClientID != clientID {
					return
				}
				if oe != nil || de != nil {
					reason := oe
					if reason == nil {
						reason = de
					}
					target.Error = lang.F("交易所暂时无法核对，保持暂停，网络恢复后自动重试：%s", reason)
					return
				}
				found := false
				for _, o := range append(open, done...) {
					if o.ClientID == clientID {
						found = true
						break
					}
				}
				if found {
					target.LastMessage = lang.F("已自动核对不确定订单 %s，恢复运行", clientID)
				} else {
					target.LastMessage = lang.F("已自动核对：订单 %s 未生效，恢复运行", clientID)
				}
				target.Halted, target.HaltClientID = false, ""
				target.Error, target.Wait, target.Queue = "", "", nil
				target.resync = true // do not replay the stale signal on resume
				a.invalidateAutoAccount(cfg)
			})
		})
	}
}

// An uncertain exchange write belongs to an exposure, even when the UI has
// replaced the session that sent it. Success counters remain session-local.
func (a *application) pauseUncertainAutoExposure(id realIdentity, err error, message string) {
	var unknown *trading.UnknownOutcome
	if !errors.As(err, &unknown) {
		return
	}
	a.invalidateAutoAccount(id.Config)
	for _, run := range a.runningAutoRuns() {
		current, e := a.autoIdentityFor(run)
		if e != nil || current.Symbol != id.Symbol || current.Config.Exchange != id.Config.Exchange ||
			current.Config.Market != id.Config.Market || current.Config.Demo != id.Config.Demo {
			continue
		}
		sameAccount := trading.ProfileID(current.Config) == trading.ProfileID(id.Config) ||
			id.Config.APIKey != "" && current.Config.APIKey == id.Config.APIKey
		if sameAccount {
			a.autoResultError(run, err, message)
		}
	}
}

// autoOrderAmount sizes an order from the selected auto account's own cache.
// It mirrors the toolbar's percent sizing but never reads that account's
// balance, leverage, margin mode or positions.
func (a *application) autoOrderAmount(cfg *autoRunCfg, st *autoAccountState, symbol, price string) (string, string) {
	if cfg.SizeMode != "percent" {
		return strings.TrimSpace(cfg.Amount), ""
	}
	pct := cfg.SizePct
	if pct <= 0 || pct > 1 {
		pct = 1
	}
	// A percentage order must be sized from the latest available balance. A
	// stale snapshot (just after a fill, deposit or released margin) would
	// size the order from an outdated figure; defer the signal instead.
	if !a.autoBalanceFresh(st) {
		return "", lang.T("账户余额未刷新到最新，跳过本次下单并等待刷新")
	}
	_, free, _ := a.autoBalance(st, symbol)
	if free <= 0 {
		return "", lang.T("可用计价币余额不足，无法按百分比下单")
	}
	money := func(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) + " USDT" }
	// Label the balance by its real meaning: on perpetual accounts "free" is
	// the exchange's max available-to-open margin for the symbol's mode, not
	// the wallet balance. Venues that do not report that figure use the wallet
	// amount and must be labelled as such.
	freeLabel := lang.T("可用余额")
	if st.Config.Market == trading.Perpetual {
		freeLabel = balanceModeLabel(st.Balances, "USDT", autoMarginMode(st, symbol))
	}
	lev, levKnown := 1.0, false
	levText := "1"
	if st.Config.Market == trading.Perpetual {
		lev, levKnown = a.autoLeverage(st, symbol)
		if lev <= 0 {
			lev, levKnown = 1, false
		}
		if !levKnown {
			levText = lang.T("未知（按 1x 保守估算）")
		} else {
			levText = leverageText(lev)
		}
	}
	px := realValue(price)
	if px <= 0 {
		for _, p := range st.Positions {
			if p.Symbol == symbol {
				px = realValue(p.MarkPrice)
				break
			}
		}
	}
	if px <= 0 {
		return "", lang.T("无法取得价格，无法按百分比下单")
	}
	if st.Config.Market == trading.Perpetual {
		amount, unitKey, notional, err := trading.PercentAmount(st.Config.Exchange, symbol, px, free, pct, lev)
		unit := lang.T(map[string]string{"base": "基础币", "contracts": "张"}[unitKey])
		sp, _ := trading.OrderSpec(st.Config.Exchange, symbol)
		switch err {
		case trading.ErrNoSpec:
			return "", lang.T("此品种的下单规格未知，请切换到固定数量手动输入")
		case trading.ErrBelowMinQty:
			return "", lang.F("按百分比估算的数量 %s %s 低于交易所最小下单数量 %s %s，请提高百分比或改用固定数量", amount, unit, trading.FormatQty(sp.MinQty, sp.Step), unit)
		case trading.ErrBelowNotional:
			return "", lang.F("按百分比估算的名义金额 %s 低于交易所最低 %s，请提高百分比或改用固定数量", money(notional), money(sp.MinValue(px)))
		}
		return amount, lang.F("%s%s %s × %s × 杠杆 %s ÷ 市价估算为 %s %s（约 %s）", lang.T("按"), freeLabel, money(free), sizeText(pct), levText, amount, unit, money(notional))
	}
	amount := floorText(free * pct * lev / px)
	return amount, lang.F("%s%s %s × %s × 杠杆 %s ÷ 市价估算为 %s %s", lang.T("按"), freeLabel, money(free), sizeText(pct), levText, amount, lang.T("基础币"))
}

// reviewAutoEntry builds an entry pending action for the run's own market,
// using only the run's frozen config and that account's cached state.
func (a *application) reviewAutoEntry(at *autoTradeRuntime, id realIdentity, st *autoAccountState, side, sl, tp string) {
	s := &a.realTrade
	px := a.autoPrice(at)
	priceText := ""
	if px > 0 {
		priceText = strconv.FormatFloat(px, 'f', -1, 64)
	}
	amount, note := a.autoOrderAmount(&at.Cfg, st, id.Symbol, priceText)
	if amount == "" || realValue(amount) <= 0 {
		s.Message = note
		if s.Message == "" {
			s.Message = lang.T("下单数量必须为正数")
		}
		return
	}
	r := trading.OrderRequest{Symbol: id.Symbol, Side: side, Type: "market", Amount: amount}
	if st.Config.Market == trading.Perpetual {
		r.PositionSide = autoEntryPositionSide(st, side, false)
		r.MarginMode = autoMarginMode(st, id.Symbol)
	}
	s.AutoPending = &realAction{Kind: "entry", Identity: id, Request: r, SL: sl, TP: tp, SizeNote: note,
		Auto: true, RunID: at.RunID, RunKey: at.Key, Strategy: at.Strategy, Interval: at.Interval,
		Notify: notifySettings{On: at.Cfg.NotifyOn, Webhook: at.Cfg.NotifyWebhook}, NotifyCustom: at.Cfg.NotifyCustom}
}

// autoPrice is the run's market price: its live quote first, then the newest
// close of that run's chart, then zero (which falls back to the signal price).
func (a *application) autoPrice(at *autoTradeRuntime) float64 {
	if q, ok := a.quotes[at.Symbol]; ok && validPrice(q.Last) {
		return q.Last
	}
	for _, cl := range a.allCells() {
		if cl.symbol != at.Symbol || cl.interval != at.Interval {
			continue
		}
		bars := cl.live()
		if len(bars) > 0 && validPrice(bars[len(bars)-1].C) {
			return bars[len(bars)-1].C
		}
	}
	return 0
}

// positionSideInt converts an exchange position's direction back to the sign
// used by strategy signals. Net positions keep the signal's sign because the
// bridge only needs it for the post-close refresh guard.
func positionSideInt(p trading.Position, fallback int) int {
	side := strings.ToLower(p.Side)
	if strings.Contains(side, "short") {
		return -1
	}
	if strings.Contains(side, "long") {
		return 1
	}
	return fallback
}

// autoExit closes the live position on the side the strategy closed: a
// hedge account may hold both. When the script's simulated side and the real
// account have diverged, a single actual position on this symbol is closed
// instead of claiming there is no exposure.
func (a *application) autoExit(at *autoTradeRuntime, sig pine.StrategySignal) {
	s := &a.realTrade
	id, err := a.autoIdentityFor(at)
	if err != nil {
		a.autoSignalFailure(at, sig, lang.T("平仓"), at.Symbol, err.Error())
		return
	}
	if a.autoWriteBusy() {
		a.requeueAutoSignal(at, sig, lang.T("上一笔订单处理中，等待结果"))
		return
	}
	// A close uses the position's own size, not the account balance, so a
	// balance outage must never stop an exit.
	st := a.autoAccountStateFor(id.Config)
	pos := autoPositionForExit(st.Positions, id, sig.Side)
	if pos == nil {
		a.autoSignalFailure(at, sig, lang.T("平仓"), id.Symbol, lang.F("策略出现平仓信号，但实盘 %s 没有持仓", id.Symbol))
		return
	}
	closeSide := positionSideInt(*pos, sig.Side)
	// Old protection orders belong to the run's market and to this account.
	old := []trading.Order{}
	for _, o := range st.Orders {
		if realProtectiveOrder(o, *pos) {
			old = append(old, o)
		}
	}
	// reviewRealPosition fills Pending from the toolbar identity; build the
	// close action directly for the run's identity instead.
	s.AutoPending = &realAction{Kind: "close", Identity: id, Position: *pos, Old: old,
		Auto: true, RunID: at.RunID, RunKey: at.Key, Strategy: at.Strategy, Interval: at.Interval,
		Notify: notifySettings{On: at.Cfg.NotifyOn, Webhook: at.Cfg.NotifyWebhook}, NotifyCustom: at.Cfg.NotifyCustom}
	logAmt, logPrice := qtyOf(s.AutoPending.Position.Amount), priceOf(s.AutoPending.Position.MarkPrice)
	entry, side := priceOf(pos.EntryPrice), pos.Side
	pnlQty, pnlKnown := logAmt, true
	if id.Config.Exchange == trading.OKX {
		sp, ok := trading.OrderSpec(id.Config.Exchange, id.Symbol)
		pnlKnown = ok && sp.Face > 0
		pnlQty *= sp.Face
	}
	pnl, hasPnL := autoOrderPnL(entry, logPrice, pnlQty, side)
	hasPnL = hasPnL && pnlKnown
	fee := 0.0
	if hasPnL {
		fee = autoOrderFee(entry, logPrice, pnlQty)
	}
	hookOn, hookState := a.signalHookState(at.Key)
	hookID := a.postSignalAlert(at.Key, at.Symbol, at.Interval, a.autoRunEntry(at), sig, sig.Time, math.Abs(logAmt))
	log := a.autoSignalLogBase(at.Key, at.Strategy, pos.Symbol, at.Interval, &at.Cfg, sig)
	log.Action, log.Amount, log.Price = lang.T("平仓"), logAmt, logPrice
	log.Entry, log.Side, log.PnL, log.HasPnL = entry, side, pnl, hasPnL
	log.Fee = fee
	log.HookOn, log.HookState, log.HookID = hookOn, hookState, hookID
	log.Status = autoPendingStatus(lang.T("订单已提交，等待交易所确认"))
	// Journal before dispatch so a timeout or crash still leaves a row.
	a.appendAutoOrder(log)
	if at.Session == "" {
		at.Session = realClientID()
	}
	runID, key, session := at.RunID, at.Key, at.Session
	s.AutoPending.AutoDone = func(err error, message string) {
		run := a.autoResultRun(runID, key, session, at)
		if err != nil {
			a.pauseUncertainAutoExposure(id, err, message)
			// A reversal entry depends on this close succeeding.
			if run != nil {
				run.Queue = nil
			}
			log.Status = message
			a.appendAutoOrder(log)
			if run != nil {
				a.autoResultError(run, err, message)
			}
			return
		}
		a.invalidateAutoAccount(id.Config)
		log.Status = ""
		if run == nil {
			a.appendAutoOrder(log)
			return
		}
		run.Error = ""
		run.Orders++
		run.ClosingSide, run.ClosingAt = closeSide, time.Now()
		run.ClosingOrders = old
		run.LastAt = time.Now()
		run.LastMessage = lang.F("已提交 %s 信号平仓请求 %s", sig.ID, pos.Symbol)
		a.appendAutoOrder(log)
	}
	a.confirmAutoTrade()
}

// notifyRealTrade reports a live order's result, for manual orders and
// strategy-mirrored ones alike. It never blocks or fails the trade it reports.
func (a *application) notifyRealTrade(action realAction, message string, err error) {
	cfg := &a.set.TradeNotify
	if action.Auto && action.NotifyCustom {
		cfg = &action.Notify
	}
	if !cfg.On && strings.TrimSpace(cfg.Webhook) == "" {
		return
	}
	kind := map[string]string{
		"entry": lang.T("买入下单"), "close": lang.T("平仓"), "protect": lang.T("止盈止损"),
		"cancel": lang.T("撤单"), "cancel-protection": lang.T("撤销保护"),
	}[action.Kind]
	if kind == "" {
		kind = action.Kind
	}
	status := lang.T("已提交")
	if err != nil {
		status = lang.T("失败")
	}
	symbol := action.Request.Symbol
	if symbol == "" {
		symbol = action.Position.Symbol
	}
	if symbol == "" {
		symbol = action.Identity.Symbol
	}
	title := lang.F("真实交易 %s %s", kind, status)
	body := lang.F("%s · %s · %s", symbol, status, message)
	if cfg.On {
		a.notify(body, "")
		a.notifyDesktop(title, body)
	}
	hook := strings.TrimSpace(cfg.Webhook)
	if hook == "" {
		return
	}
	msg := struct {
		Event, Title, Message, Kind, Symbol, Side, Status, Account, Time string
		Auto                                                             bool
	}{
		Event: "live_order", Title: title, Message: body, Kind: action.Kind,
		Symbol: symbol, Side: action.Request.Side, Status: status,
		Account: tradingProfileLabel(action.Identity.Config),
		Time:    time.Now().UTC().Format(time.RFC3339), Auto: action.Auto,
	}
	data, e := json.Marshal(msg)
	if e != nil {
		return
	}
	client, payload := a.webhookHTTP, string(data)
	a.spawn(func() {
		err := postWebhook(client, hook, payload)
		if !action.Auto {
			return
		}
		a.post(func() {
			status := ""
			if err != nil {
				status = err.Error()
			}
			a.appendAutoHook(autoHookLog{
				ID:  "order|" + action.RunKey + "|" + strconv.FormatInt(time.Now().UnixNano(), 10),
				Key: action.RunKey, Kind: "order", Event: kind + " " + status, Done: true,
				Strategy: action.Strategy, Symbol: symbol, Interval: action.Interval,
				Payload: payload, URL: hook, Status: status,
			})
		})
	})
}

// autoDialog is the strategy → live setup, opened from the backtest report.
func (a *application) autoDialog(t *ui.Theme, k palette) {
	c := ui.Current()
	at, cfg := a.autoState(), &a.set.AutoTrade
	if !at.Dialog {
		return
	}
	size := c.Size()
	a.tradingModal("auto-dialog", func() { at.Dialog = false }, func() bool { return at.Dialog }, func(backdrop, panel ui.Element) {
		backdrop.Style(mygostyle.Background(mygostyle.RGBA(0, 0, 0, 0.45)))

		panel.Style(mygostyle.Width(func() float32 { return min(620, size.Get().Width-32) })).Style(mygostyle.Height(func() float32 { return min(620, size.Get().Height-48) })).Style(mygostyle.Radius(10), mygostyle.Background(k.bg), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line), mygostyle.Shadow(mygostyle.BoxShadow{Y: 12, Blur: 40, Color: mygostyle.RGBA(0, 0, 0, 0.35)})).Label(lang.T("策略自动交易"))
		ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill)).Children(func() {
			dialogHeader(t, k, "策略自动交易", "关闭", func() { at.Dialog, at.StrategyMenu = false, false; a.publishUI(); a.save() })
			ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(38), mygostyle.NoShrink(true), mygostyle.Padding(0, 22, 6, 22)).Children(func() {
				tabValue := ui.NewSignal(a.autoTab)
				ui.Tabs(tabValue, lang.T("设置"), lang.T("运行管理"), lang.T("自动交易记录")).OnChange(func() {
					a.autoTab = tabValue.Peek()
					a.publishUI()
				}).Key("auto-tabs")
			})
			ui.Show(modelValue(a, func() bool { return a.autoTab == 0 }), func() {
				ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(44), mygostyle.NoShrink(true), mygostyle.Padding(0, 22), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center), mygostyle.BorderColor(k.line), mygostyle.BorderWidth(0, 0, 1, 0)).Children(func() {
					tradeRegion(a, func() int64 { return cfg.IndID }, func() {
						a.strategyPicker(t, k, "auto-strategy", lang.T("选择自动交易策略"), &at.StrategyMenu, cfg.IndID, true)
					})
					ui.Box().Style(mygostyle.Grow(1))
					ui.Show(modelValue(a, func() bool { return at.On }), func() {
						ui.Text(modelValue(a, func() string { return lang.F("运行中 · 已处理 %d 笔 · %s", at.Orders, at.LastMessage) })).Style(mygostyle.FontSize(12), mygostyle.TextColor(k.up), mygostyle.SingleLine(true))
					})
				})
			})
			field := func(label string, controls func()) {
				ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(34), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center)).Children(func() {
					ui.Text(lang.T(label)).Style(mygostyle.FontSize(12.5), mygostyle.TextColor(t.TextMuted), mygostyle.Width(72), mygostyle.NoShrink(true), mygostyle.SingleLine(true))
					ui.Row().Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(controls)
				})
			}
			rule := func() {
				ui.Box().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(1), mygostyle.Margin(4, 0), mygostyle.Background(k.line))
			}
			autoBody := ui.ScrollView().Key("auto-body").Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(0))
			autoBody.Children(func() {
				// Adding a strategy sets autoScrollTop; consume it on the next
				// build so the manager is back at the top with the new run. The
				// dialog body is a ScrollView rebuilt as its signals change, so
				// this Dynamic runs whenever the flag flips.
				scrollTopValue := modelValue(a, func() bool { return a.autoScrollTop })
				ui.Dynamic(func() {
					if scrollTopValue.Get() {
						autoBody.ScrollTo(0, 0)
						a.autoScrollTop = false
					}
				})
				ui.Show(modelValue(a, func() bool { return a.autoTab == 1 }), func() { a.autoManagerView(t, k) })
				ui.Show(modelValue(a, func() bool { return a.autoTab == 2 }), func() { a.autoOrdersView(t, k) })
				ui.Show(modelValue(a, func() bool { return a.autoTab == 0 }), func() {
					ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(14, 22, 18, 22), mygostyle.Gap(10)).Children(func() {
						ui.Text(lang.T("只对新收盘 K 线的信号下单。每次启动都需要重新点击「启动自动交易」，重启程序不会自动下单。")).
							Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))
						ui.Show(modelValue(a, func() bool { return !a.realTrade.On }), func() {
							ui.Text(lang.T("真实交易工具栏未打开，无法启动。")).Style(mygostyle.FontSize(12), mygostyle.TextColor(k.down))
						})
						ui.Show(modelValue(a, func() bool { return at.Error != "" }), func() {
							ui.Text(modelValue(a, func() string { return at.Error })).Style(mygostyle.FontSize(12), mygostyle.TextColor(k.down))
						})

						rule()
						ui.Text(lang.T("下单数量")).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600))
						tradeRegion(a, func() autoSizeState { return autoSizeState{cfg.SizeMode, cfg.SizePct} }, func() {
							field("方式", func() {
								modes := []tradeOption{{"percent", lang.T("百分比")}, {"fixed", lang.T("固定数量")}}
								cur := "percent"
								if cfg.SizeMode == "fixed" {
									cur = "fixed"
								}
								tradeSegments(t, k, "auto-size", modes, cur, false, func(m string) {
									cfg.SizeMode = m
									a.publishUI()
								})
							})
							if cfg.SizeMode == "percent" {
								field("仓位", func() {
									var opts []tradeOption
									cur := ""
									for _, p := range realSizes {
										id := sizeText(p)
										opts = append(opts, tradeOption{id, id})
										if autoAbs(cfg.SizePct-p) < 1e-9 {
											cur = id
										}
									}
									tradeSegments(t, k, "auto-pct", opts, cur, false, func(picked string) {
										for _, p := range realSizes {
											if sizeText(p) == picked {
												cfg.SizePct = p
												a.publishUI()
											}
										}
									})
								})
							} else {
								field("数量", func() {
									amountValue := ui.NewSignal(cfg.Amount)
									ui.TextInput(amountValue).OnChange(func() { cfg.Amount = amountValue.Peek() }).Key("auto-amount").Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Height(32), mygostyle.FontSize(13), mygostyle.Background(k.field)).Label(lang.T("数量"))
								})
							}
						})
						ui.Text(lang.T("只限制新增开仓；达到上限后仍会处理平仓信号，不会停止策略。")).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted))
						if atMaxOrders == "" && cfg.MaxOrders > 0 {
							atMaxOrders = strconv.Itoa(cfg.MaxOrders)
						}
						field("下单上限", func() {
							atMaxOrdersValue := ui.NewSignal(atMaxOrders)
							ui.TextInput(atMaxOrdersValue).OnChange(func() { atMaxOrders = atMaxOrdersValue.Peek() }).Key("auto-max").Style(mygostyle.Width(96), mygostyle.Height(32), mygostyle.FontSize(13), mygostyle.FontFeatures("tnum"), mygostyle.Background(k.field)).Label(lang.T("下单上限"))
						})

						allowShortValue := ui.NewSignal(cfg.AllowShort)
						ui.Checkbox(allowShortValue, lang.T("跟随空头信号")).OnChange(func() { cfg.AllowShort = allowShortValue.Peek() }).Key("auto-short").Style(mygostyle.NoShrink(true))

						rule()
						ui.Text(lang.T("止盈止损")).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600))
						ui.Text(lang.T("留空则使用策略脚本 strategy.exit 的价格；脚本没给就不设。")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))
						ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center)).Children(func() {
							ui.Text(lang.T("止损价")).Style(mygostyle.FontSize(12.5), mygostyle.TextColor(t.TextMuted), mygostyle.Width(72), mygostyle.NoShrink(true), mygostyle.SingleLine(true))

							sLValue := ui.NewSignal(cfg.SL)
							ui.TextInput(sLValue).OnChange(func() { cfg.SL = sLValue.Peek() }).Placeholder(lang.T("自动")).Key("auto-sl").Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Height(32), mygostyle.FontSize(13), mygostyle.FontFeatures("tnum"), mygostyle.Background(k.field)).Label(lang.T("止损价"))
							ui.Text(lang.T("止盈价")).Style(mygostyle.FontSize(12.5), mygostyle.TextColor(t.TextMuted), mygostyle.Width(56), mygostyle.NoShrink(true), mygostyle.SingleLine(true))

							tPValue := ui.NewSignal(cfg.TP)
							ui.TextInput(tPValue).OnChange(func() { cfg.TP = tPValue.Peek() }).Placeholder(lang.T("自动")).Key("auto-tp").Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Height(32), mygostyle.FontSize(13), mygostyle.FontFeatures("tnum"), mygostyle.Background(k.field)).Label(lang.T("止盈价"))
						})

						rule()
						ui.Text(lang.T("通知")).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600))
						ui.Text(lang.T("所有实盘下单和平仓（手动与自动）完成后通知。")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))

						onValue := ui.NewSignal(a.set.TradeNotify.On)
						ui.Checkbox(onValue, lang.T("桌面通知")).OnChange(func() { a.set.TradeNotify.On = onValue.Peek() }).Key("auto-notify").Style(mygostyle.NoShrink(true))
						field("Webhook", func() {
							webhookValue := ui.NewSignal(a.set.TradeNotify.Webhook)
							ui.TextInput(webhookValue).OnChange(func() { a.set.TradeNotify.Webhook = webhookValue.Peek() }).Placeholder("https://").Key("auto-webhook").Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Height(32), mygostyle.FontSize(13), mygostyle.Background(k.field)).Label("Webhook")
						})

						rule()
						ui.Text(lang.T("策略信号警报")).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600))
						ui.Text(lang.T("只发策略信号，不发实盘成交；可自定义消息模板，发送时自动替换 {{参数}}。")).
							Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))
						ui.Text(lang.T("只要开启，信号出现时即按设置推送 Webhook，运行中的策略也不会暂停；接收端若同时直接下单，请自行核对是否重复成交。")).
							Style(mygostyle.FontSize(11.5), mygostyle.TextColor(k.down))

						signalHookValue := ui.NewSignal(cfg.SignalHook)
						ui.Checkbox(signalHookValue, lang.T("信号出现时发送 Webhook")).OnChange(func() { cfg.SignalHook = signalHookValue.Peek() }).Key("auto-signal-hook").Style(mygostyle.NoShrink(true))
						field("信号地址", func() {
							signalWebhookValue := ui.NewSignal(cfg.SignalWebhook)
							ui.TextInput(signalWebhookValue).OnChange(func() { cfg.SignalWebhook = signalWebhookValue.Peek() }).Placeholder("https://").Key("auto-signal-webhook").Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Height(32), mygostyle.FontSize(13), mygostyle.Background(k.field)).Label(lang.T("信号地址"))
						})
						field("信号内容", func() {
							ui.Column().Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Gap(4)).Children(func() {
								messageValue := ui.NewSignal(cfg.SignalMessage)
								ui.TextArea(messageValue).OnChange(func() { cfg.SignalMessage = messageValue.Peek() }).Placeholder(defaultSignalMessage).Key("auto-signal-message").
									Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Height(78), mygostyle.FontSize(12), mygostyle.Background(k.field)).Label(lang.T("信号内容"))
								ui.Text(lang.F("可用参数：%s", signalPlaceholders)).Style(mygostyle.FontSize(10.5), mygostyle.TextColor(t.TextMuted), mygostyle.MinWidth(0))
								ui.Text(lang.T("{{live_amount}}/{{live_position_size}} 按真实账户可开仓保证金与杠杆计算，余额未刷新时输出 0；{{strategy.order.contracts}} 是策略脚本回测数量，跟单请用前者。")).Style(mygostyle.FontSize(10.5), mygostyle.TextColor(t.TextMuted), mygostyle.MinWidth(0))
							})
						})
						ui.Show(modelValue(a, func() bool { return at.SignalMsg != "" }), func() {
							ui.Text(modelValue(a, func() string { return at.SignalMsg })).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))
						})

						rule()
						ui.Text(lang.T("模拟发送测试")).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600))
						ui.Text(lang.T("仅发送测试消息；接收端可能执行真实交易，请勿使用交易回调地址测试")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))
						field("模拟信号", func() {
							// The segment's selected option and the preview box both
							// read the live model. Publishing alone does not rebuild a
							// retained-mode snapshot; a modelValue signal does.
							simKind := modelValue(a, func() string {
								if at.SimKind == "exit" {
									return "exit"
								}
								return "entry"
							})
							ui.Dynamic(func() {
								tradeSegments(t, k, "auto-sim-kind", []tradeOption{{"entry", lang.T("开仓")}, {"exit", lang.T("平仓")}}, simKind.Get(), false, func(picked string) {
									at.SimKind, at.SimPreview = picked, ""
									a.publishUI()
								})
							})
							ui.Box().Style(mygostyle.Grow(1))
							ui.Button(lang.T("生成预览")).Key("auto-sim-preview").Label(lang.T("生成模拟消息预览")).OnClick(func() { a.post(func() { a.buildSimSignalPreview() }) })
							ui.PrimaryButton(lang.T("模拟发送")).Key("auto-sim-send").Label(lang.T("把预览消息发送到信号地址")).OnClick(func() { a.post(func() { a.sendSimSignal() }) })
						})
						field("预览内容", func() {
							simPreviewSig := modelValue(a, func() string { return at.SimPreview })
							ui.TextArea(simPreviewSig).OnChange(func() { at.SimPreview = simPreviewSig.Peek() }).
								Placeholder(lang.T("点击「生成预览」按当前策略生成模拟消息，也可直接修改后发送")).Key("auto-sim-message").
								Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Height(78), mygostyle.FontSize(12), mygostyle.Background(k.field)).Label(lang.T("预览内容"))
						})
						ui.Text(modelValue(a, func() string { return at.SimStatus })).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.Padding(0, 0, 0, 82))
					})
				})
			})
			ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(56), mygostyle.NoShrink(true), mygostyle.Padding(0, 22), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center), mygostyle.BorderColor(k.line), mygostyle.BorderWidth(1, 0, 0, 0)).Children(func() {
				ui.Button(lang.T("取消")).Key("auto-cancel").OnClick(func() {
					at.Dialog = false
					a.publishUI()
					a.save()
				})
				ui.Box().Style(mygostyle.Grow(1))
				tradeRegion(a, func() bool { return at.On }, func() {
					if at.On {
						ui.Button(lang.T("停止自动交易")).Key("auto-stop").OnClick(func() {
							a.disarmAutoTrade()
						})
					} else {
						ui.PrimaryButton(lang.T("启动自动交易")).Key("auto-start").OnClick(func() {
							a.armAutoTrade()
							if at.On {
								at.Dialog = false
								a.publishUI()
							}
						})
					}

				})
			})
		})
	})
}

type autoSizeState struct {
	mode string
	pct  float64
}

// atMaxOrders is the dialog's input buffer for the session's order cap.
var atMaxOrders string

func autoAbs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

// webhookStrategyEntry picks the strategy the user armed if any, else the
// first strategy added to the chart. The signal alert follows the chart, so
// enabling it does not require arming live trading.
func (a *application) webhookStrategyEntry() (strategyEntry, bool) {
	if e, ok := a.autoStrategy(); ok {
		return e, true
	}
	for _, e := range a.strategyEntries() {
		if e.kind != nil && e.kind.script != nil && e.kind.script.IsStrategy {
			return e, true
		}
	}
	return strategyEntry{}, false
}

// defaultSignalMessage is the starting message template. contracts and
// positionSize use the account-sized amount: a copy bot reading the alert must
// order what the available balance can fund, not the strategy script's
// backtest quantity. {{strategy.order.contracts}} stays available for users
// who explicitly want the script's simulated size.
const defaultSignalMessage = `{"action":"{{strategy.order.action}}","symbol":"{{ticker}}","time":"{{timenow}}","price":"{{close}}","positionSize":"{{live_position_size}}","prevMarketPosition":"{{strategy.prev_market_position}}","contracts":"{{live_amount}}","marketPosition":"{{strategy.market_position}}"}`

// signalPlaceholders are the template variables shown under the message box.
const signalPlaceholders = "{{strategy.order.action}} {{ticker}} {{exchange}} {{interval}} {{close}} {{price}} {{time}} {{timenow}} {{timestamp}} {{strategy}} {{signal}} {{id}} {{strategy.order.id}} {{live_amount}} {{live_position_size}} {{strategy.order.contracts}} {{strategy.position_size}} {{strategy.market_position}} {{strategy.market_position_size}} {{strategy.prev_market_position}} {{strategy.prev_market_position_size}} {{sl}} {{tp}}"

// signalLiveAmount sizes a webhook's live_* placeholders from the strategy
// account. The third return tells the caller whether an account was actually
// configured: when it was, a sizing failure must never fall back to the
// script's backtest quantity — a copy bot would act on a number the account
// cannot fund (the 40762 incident). Alert-only users without an account keep
// the legacy script quantity.
func (a *application) signalLiveAmount(sig pine.StrategySignal, e strategyEntry, symbol, interval string) (float64, bool, bool) {
	return a.signalLiveAmountFor("", sig, e, symbol, interval)
}

// signalLiveAmountFor sizes live_* placeholders from one specific run. A key
// is required when several API accounts share a chart: taking the first match
// would advertise another account's balance or holding to a copy bot.
func (a *application) signalLiveAmountFor(key string, sig pine.StrategySignal, e strategyEntry, symbol, interval string) (float64, bool, bool) {
	var cfg autoRunCfg
	found := false
	if run := a.findAutoRun(key); run != nil {
		cfg, found = run.Cfg, true
	}
	if !found && e.ind != nil {
		if run := a.findAutoRunForChart(e.ind.ID, symbol, interval); run != nil {
			cfg, found = run.Cfg, true
		}
	}
	if !found {
		account, err := a.autoAccountConfig()
		if err != nil {
			return 0, false, false
		}
		cfg = a.snapshotAutoRunCfg()
		cfg.Account = account
	}
	if cfg.Account.Market != trading.Perpetual {
		return 0, false, false
	}
	id, err := realChartSymbol(cfg.Account, symbol)
	if err != nil {
		return 0, false, true
	}
	st := a.autoAccountStateFor(cfg.Account)
	// An exit closes an existing position, not a new order of the run's
	// configured size. Use the actual holding from this run's account; with
	// none to read, advertise 0 so a copy bot cannot leave a partial close.
	if sig.Kind != "entry" {
		if st == nil {
			return 0, false, true
		}
		identity := realIdentity{Config: cfg.Account, Symbol: id, Chart: symbol}
		pos := autoPositionForExit(st.Positions, identity, sig.Side)
		if pos == nil {
			return 0, false, true
		}
		amount := math.Abs(realValue(pos.Amount))
		return amount, amount > 0, true
	}
	priceText := ""
	if validPrice(sig.Price) {
		priceText = strconv.FormatFloat(sig.Price, 'f', -1, 64)
	}
	amount, _ := a.autoOrderAmount(&cfg, st, id, priceText)
	qty := realValue(amount)
	return qty, qty > 0, true
}

// signalAlertMessage fills a user's message template for sig. TradingView's
// placeholders are mixed with the strategy's own position state; numbers are
// rendered as plain strings so a template can quote them (JSON) or not (text).
func (a *application) signalAlertMessage(sig pine.StrategySignal, e strategyEntry, closedT int64) string {
	return a.signalAlertMessageOn(sig, e, closedT, a.symbol, a.interval)
}

// signalAlertMessageOn renders a run's own market into the template, so a
// background strategy pushes its symbol and interval, not the active chart's.
func (a *application) signalAlertMessageOn(sig pine.StrategySignal, e strategyEntry, closedT int64, symbol, interval string, liveAmount ...float64) string {
	return a.signalAlertMessageOnKey("", sig, e, closedT, symbol, interval, liveAmount...)
}

// signalAlertMessageOnKey renders one run's frozen template and account. With
// several accounts on one chart, a chart-wide lookup would send another
// strategy's template and size, so the run key must be honoured end to end.
func (a *application) signalAlertMessageOnKey(key string, sig pine.StrategySignal, e strategyEntry, closedT int64, symbol, interval string, liveAmount ...float64) string {
	_, _, template := a.signalAlertSettings(key, e, symbol, interval)
	msg := template
	if strings.TrimSpace(msg) == "" {
		msg = defaultSignalMessage
	}
	if !strings.Contains(msg, "{{") {
		return msg
	}
	action := "buy"
	if sig.Side < 0 {
		action = "sell"
	}
	if sig.Kind != "entry" { // an exit trades the other way
		if action == "buy" {
			action = "sell"
		} else {
			action = "buy"
		}
	}
	exchange := strings.ToUpper(string(a.realTrade.Config.Exchange))
	if run := a.findAutoRun(key); run != nil && run.Cfg.Account.Exchange != "" {
		exchange = strings.ToUpper(string(run.Cfg.Account.Exchange))
	} else if e.ind != nil {
		if run := a.findAutoRunForChart(e.ind.ID, symbol, interval); run != nil && run.Cfg.Account.Exchange != "" {
			exchange = strings.ToUpper(string(run.Cfg.Account.Exchange))
		}
	}
	if exchange == "" {
		if p, ok := a.defaultTradingProfile(); ok {
			exchange = strings.ToUpper(string(p.Exchange))
		}
	}
	name := ""
	if e.kind != nil {
		name = lang.T(e.kind.name)
	}
	qty, sl, tp := 0.0, 0.0, 0.0
	if !math.IsNaN(sig.Qty) && sig.Qty > 0 {
		qty = sig.Qty
	}
	if validPrice(sig.SL) {
		sl = sig.SL
	}
	if validPrice(sig.TP) {
		tp = sig.TP
	}
	// The script's quantity is backtest equity; a copy bot must instead act on
	// the amount the account can fund. The {{strategy.*}} placeholders keep
	// their original script values so existing templates do not change; the
	// {{live_*}} placeholders carry the account-sized amount for copy bots.
	liveQty := 0.0
	// An explicit amount from the order path wins even when it is zero: a
	// locally rejected entry must not advertise a size the user disabled.
	if len(liveAmount) > 0 {
		liveQty = liveAmount[0]
	} else if sized, ok, configured := a.signalLiveAmountFor(key, sig, e, symbol, interval); ok {
		liveQty = sized
	} else if !configured {
		// No live account at all: this is an alert-only setup, where the
		// script quantity is the only meaningful size. With an account set,
		// a failed/stale balance leaves live_* at 0 instead of silently
		// advertising an unaffordable backtest size to a copy bot.
		liveQty = qty
	}
	// Position state after the signal, TradingView-style. An entry opens a
	// long/short position; an exit or close flattens it, so the position before
	// the signal is the exited side.
	positionSize, marketPosition, prevMarketPosition := 0.0, "flat", "flat"
	marketPositionSize, prevMarketPositionSize := 0.0, 0.0
	if sig.Kind == "entry" {
		positionSize = float64(sig.Side) * qty
		if sig.Side > 0 {
			marketPosition = "long"
		} else if sig.Side < 0 {
			marketPosition = "short"
		}
		// After the entry the new position is held; before it the account was flat.
		marketPositionSize = math.Abs(positionSize)
	} else {
		if sig.Side > 0 {
			prevMarketPosition = "long"
		} else if sig.Side < 0 {
			prevMarketPosition = "short"
		}
		// The exit closes the old position: its size existed before, not after.
		prevMarketPositionSize = qty
	}
	livePositionSize := 0.0
	if sig.Kind == "entry" {
		livePositionSize = float64(sig.Side) * liveQty
	}
	num := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	return strings.NewReplacer(
		"{{strategy.order.action}}", action,
		"{{action}}", action,
		"{{ticker}}", symbol,
		"{{exchange}}", exchange,
		"{{interval}}", interval,
		"{{close}}", num(sig.Price),
		"{{price}}", num(sig.Price),
		"{{time}}", time.UnixMilli(closedT).UTC().Format(time.RFC3339),
		"{{timenow}}", time.Now().UTC().Format(time.RFC3339),
		"{{timestamp}}", strconv.FormatInt(closedT, 10),
		"{{strategy}}", name,
		"{{signal}}", sig.Kind,
		"{{id}}", sig.ID,
		"{{strategy.order.id}}", sig.ID,
		"{{live_amount}}", num(liveQty),
		"{{live_position_size}}", num(livePositionSize),
		"{{strategy.order.contracts}}", num(qty),
		"{{strategy.position_size}}", num(positionSize),
		"{{strategy.market_position}}", marketPosition,
		"{{strategy.market_position_size}}", num(marketPositionSize),
		"{{strategy.prev_market_position}}", prevMarketPosition,
		"{{strategy.prev_market_position_size}}", num(prevMarketPositionSize),
		"{{sl}}", num(sl),
		"{{tp}}", num(tp),
	).Replace(msg)
}

// buildSimSignalPreview renders the message a live signal would POST, for
// the dialog's test section. It uses the chart's strategy, market and price,
// and the auto-trade size settings, but never places or cancels an order.
func (a *application) buildSimSignalPreview() {
	at := a.autoState()
	if at.SimKind != "exit" {
		at.SimKind = "entry"
	}
	e, ok := a.webhookStrategyEntry()
	if !ok {
		at.SimPreview, at.SimStatus = "", lang.T("未找到策略：请先添加一个 strategy() 策略")
		return
	}
	sig := a.simSignal(at.SimKind, e)
	at.SimPreview = a.signalAlertMessage(sig, e, time.Now().UnixMilli())
	kind := lang.T("开仓")
	if at.SimKind == "exit" {
		kind = lang.T("平仓")
	}
	name := ""
	if e.kind != nil {
		name = lang.T(e.kind.name)
	}
	at.SimStatus = lang.F("已生成%s测试消息：%s · %s · 数量 %s；接收端可能执行真实交易。", kind, name, a.symbol, strconv.FormatFloat(sig.Qty, 'f', -1, 64))
}

// simSignal is the alert test's stand-in for a strategy's signal. When the
// chart's strategy has produced one on the requested side, its id and side
// are reused so the test matches what the alert would really send; the price
// and quantity are the current market's, sized by the live trade settings.
func (a *application) simSignal(kind string, e strategyEntry) pine.StrategySignal {
	px := 0.0
	if q, ok := a.quotes[a.symbol]; ok && validPrice(q.Last) {
		px = q.Last
	} else if p, ok := a.livePrice(); ok {
		px = p
	}
	sig := pine.StrategySignal{
		Kind:  kind,
		ID:    "Long",
		Side:  1,
		Price: px,
		Qty:   a.simSignalQty(px, e),
		Time:  time.Now().UnixMilli(),
		SL:    math.NaN(),
		TP:    math.NaN(),
	}
	if e.res != nil {
		for i := len(e.res.Signals) - 1; i >= 0; i-- {
			s := e.res.Signals[i]
			if (s.Kind == "entry") != (kind == "entry") {
				continue
			}
			sig.ID, sig.SL, sig.TP = s.ID, s.SL, s.TP
			if s.Side != 0 {
				sig.Side = s.Side
			}
			break
		}
	}
	return sig
}

// simSignalQty mirrors the auto-trade order sizing against the chart's price.
// Percent sizing uses the live account's free balance when one is connected
// and the strategy's equity otherwise, so the test also works before the
// exchange API is set up. Fixed sizing uses the configured amount as-is.
func (a *application) simSignalQty(px float64, e strategyEntry) float64 {
	cfg := &a.set.AutoTrade
	if cfg.SizeMode == "fixed" {
		return realValue(cfg.Amount)
	}
	pct := cfg.SizePct
	if pct <= 0 || pct > 1 {
		pct = 1
	}
	ex := a.realTrade.Config.Exchange
	if ex == "" {
		if p, ok := a.defaultTradingProfile(); ok {
			ex = p.Exchange
		}
	}
	_, free, _ := a.realBalance()
	if free <= 0 {
		switch {
		case e.res != nil && e.res.Equity > 0:
			free = e.res.Equity
		case e.res != nil && e.res.InitialCapital > 0:
			free = e.res.InitialCapital
		default:
			free = 10000
		}
	}
	lev := 1.0
	if a.realTrade.Config.Market == trading.Perpetual || market.IsPerp(a.symbol) {
		if v := a.realLeverage(); v > 0 {
			lev = v
		} else {
			lev = defaultRealLeverage
		}
	}
	if !validPrice(px) || px <= 0 {
		return 0
	}
	if ex == "" {
		return trading.FloorToStep(free*pct*lev/px, 1e-8)
	}
	amount, _, _, err := trading.PercentAmount(ex, a.symbol, px, free, pct, lev)
	if err == trading.ErrNoSpec {
		return trading.FloorToStep(free*pct*lev/px, 1e-8)
	}
	qty, _ := strconv.ParseFloat(amount, 64)
	return qty
}

// sendSimSignal POSTs the previewed message to the signal webhook. It does
// not check SignalHook and does not touch the live account: a user can test
// the same URL and template before enabling the real alert.
func (a *application) sendSimSignal() {
	at := a.autoState()
	if strings.TrimSpace(at.SimPreview) == "" {
		a.buildSimSignalPreview()
	}
	payload := at.SimPreview
	if strings.TrimSpace(payload) == "" {
		return
	}
	hook := strings.TrimSpace(a.set.AutoTrade.SignalWebhook)
	if hook == "" {
		at.SimStatus = lang.T("请先填写信号地址")
		return
	}
	client := a.webhookHTTP
	at.SimStatus = lang.T("正在发送模拟信号…")
	a.spawn(func() {
		err := postWebhook(client, hook, payload)
		a.post(func() {
			if err != nil {
				at.SimStatus = lang.F("模拟发送失败：%s", err)
				a.notify(lang.F("模拟信号发送失败：%s", err), "")
				return
			}
			at.SimStatus = lang.T("模拟信号已发送到信号地址，请到接收端核对")
			a.notify(lang.T("模拟信号已发送"), "")
		})
	})
}

// autoRunEntry finds the run's strategy on its own chart cell, so a signal
// pushed for a background run carries that run's name, market and interval.
func (a *application) autoRunEntry(at *autoTradeRuntime) strategyEntry {
	for _, cl := range a.allCells() {
		if cl.symbol != at.Symbol || cl.interval != at.Interval {
			continue
		}
		for i := range cl.indicators {
			if cl.indicators[i].ID != at.IndID {
				continue
			}
			if k, ok := kindOf(cl.indicators[i].Kind); ok {
				return strategyEntry{ind: &cl.indicators[i], kind: k}
			}
		}
	}
	return strategyEntry{}
}

// signalHookState explains why a signal webhook is or is not sent. A run that
// is executing directly through the API does NOT suppress alerts: whenever a
// strategy signal appears, the configured webhook must be pushed. Only an
// explicit off switch or a missing URL stops the push, and the reason is
// recorded with each order so the records tab stays unambiguous.
// signalAlertSettings returns the frozen alert configuration of the run that
// owns this signal key. Chart-only signals, and runs armed before per-run
// settings existed, fall back to the global settings dialog.
func (a *application) signalAlertSettings(key string, e strategyEntry, symbol, interval string) (bool, string, string) {
	if run := a.findAutoRun(key); run != nil && run.Cfg.AlertCustom {
		return run.Cfg.SignalHook, run.Cfg.SignalWebhook, run.Cfg.SignalMessage
	}
	if e.ind != nil {
		for _, run := range a.findAutoRunsForChart(e.ind.ID, symbol, interval) {
			if run.Cfg.AlertCustom {
				return run.Cfg.SignalHook, run.Cfg.SignalWebhook, run.Cfg.SignalMessage
			}
		}
	}
	cfg := &a.set.AutoTrade
	return cfg.SignalHook, cfg.SignalWebhook, cfg.SignalMessage
}

func (a *application) signalHookState(key string) (bool, string) {
	enabled, hook, _ := a.signalAlertSettings(key, strategyEntry{}, "", "")
	if !enabled {
		return false, lang.T("Webhook 未启用")
	}
	if strings.TrimSpace(hook) == "" {
		return false, lang.T("Webhook 地址未配置")
	}
	return true, ""
}

// signalHookEnabledFor reports whether an enabled alert has a destination.
// Direct API execution is not a reason to hold a signal back.
func (a *application) signalHookEnabledFor(key string) bool {
	enabled, _ := a.signalHookState(key)
	return enabled
}

// postSignalAlert posts one signal when the signal webhook is enabled, once
// per signal key. An armed run posts only from the order path with the real
// submitted amount; chart-only signals still post from the frame. Either way
// the result is logged for the table.
func (a *application) postSignalAlert(key, symbol, interval string, e strategyEntry, sig pine.StrategySignal, closedT int64, liveAmount ...float64) string {
	_, hookURL, _ := a.signalAlertSettings(key, e, symbol, interval)
	hook := strings.TrimSpace(hookURL)
	if !a.signalHookEnabledFor(key) {
		return ""
	}
	id := key + "|" + autoSignalKey(sig)
	if a.autoHookSeen == nil {
		a.autoHookSeen = map[string]bool{}
	}
	if a.autoHookSeen[id] {
		return id
	}
	payload := a.signalAlertMessageOnKey(key, sig, e, closedT, symbol, interval, liveAmount...)
	name := ""
	if e.kind != nil {
		name = lang.T(e.kind.name)
	}
	if !a.appendAutoHook(autoHookLog{
		ID: id, Key: key, Kind: "signal", Event: sig.ID + " " + sig.Kind,
		Strategy: name, Symbol: symbol, Interval: interval, Payload: payload, URL: hook,
	}) {
		run := a.findAutoRun(key)
		if run == nil {
			run = a.autoState()
		}
		run.SignalMsg = a.autoHooksErr
		return ""
	}
	a.autoHookSeen[id] = true
	// The alert runs on the chart frame and may be the only trace of a signal
	// when no order is ever sent. Keep a pending row in the same journal the
	// order outcome updates, instead of leaving a webhook with no trade record.
	run := a.findAutoRun(key)
	if name == "" && run != nil {
		name = run.Strategy
	}
	var cfg *autoRunCfg
	if run != nil {
		cfg = &run.Cfg
	}
	if existing := a.autoOrderForSignal(id); existing == nil || isAutoPendingStatus(existing.Status) {
		log := a.autoSignalLogBase(key, name, symbol, interval, cfg, sig)
		log.Status = autoPendingStatus(lang.T("信号 Webhook 已推送，未确认自动订单"))
		log.HookOn, log.HookState, log.HookID = true, "", id
		a.appendAutoOrder(log)
	}
	client := a.webhookHTTP
	a.spawn(func() {
		err := postWebhook(client, hook, payload)
		a.post(func() { a.finishAutoHook(id, err) })
	})
	return id
}

// strategySignalHook posts one alert per newly closed bar's newest signal.
// It is called from the chart frame, never from a trading timer, so the
// webhook works even with live trading closed. The cursor starts at the
// latest closed bar when enabled, so history is never replayed as alerts.
func (a *application) strategySignalHook() {
	at := a.autoState()
	if a.replay.active || a.replay.picking {
		at.SignalT = 0
		return
	}
	e, ok := a.webhookStrategyEntry()
	if !ok || e.res == nil || len(e.res.Signals) == 0 {
		return
	}
	var runs []*autoTradeRuntime
	runKey := ""
	if e.ind != nil {
		// The signal cursor follows the chart binding, not a particular
		// account: switching charts must reset it even with no run armed.
		runKey = autoRunKey(e.ind.ID, a.symbol, a.interval)
		runs = a.findAutoRunsForChart(e.ind.ID, a.symbol, a.interval)
	}
	// Every run on this chart owns its own alert. Armed runs post from the
	// order path with the real submitted amount; stopped runs post here with
	// their own frozen template and account, so another account being armed
	// can never silence them or supply a wrong quantity.
	targets := make([]string, 0, len(runs)+1)
	for _, run := range runs {
		if !run.On {
			targets = append(targets, run.Key)
		}
	}
	if len(runs) == 0 {
		targets = append(targets, runKey)
	}
	alertOn := len(targets) == 0 // every run is armed: their order paths own alerts
	for _, key := range targets {
		enabled, hookURL, _ := a.signalAlertSettings(key, e, a.symbol, a.interval)
		if enabled && strings.TrimSpace(hookURL) != "" {
			alertOn = true
			break
		}
	}
	if !alertOn {
		at.SignalT = 0 // re-enabling starts from the bar closed then
		return
	}
	closedT, prevT, ok := a.closedBarTimes()
	if !ok {
		return
	}
	// The cursor follows the chart binding, never one account's run key:
	// mixing the two resets it on every frame once a run is armed.
	if at.SignalKey != "" && at.SignalKey != runKey {
		at.SignalT, at.SignalSeen = 0, nil
	}
	at.SignalKey = runKey
	if at.SignalSeen == nil {
		at.SignalSeen = map[string]bool{}
	}
	if at.SignalT == 0 {
		at.SignalT = closedT
		return
	}
	if closedT <= at.SignalT {
		return
	}
	fresh := newBarSignals(e.res.Signals, at.SignalT, closedT, prevT)
	at.SignalT = closedT
	if len(fresh) == 0 {
		return
	}
	sig := fresh[len(fresh)-1]
	sk := autoSignalKey(sig)
	if at.SignalSeen[sk] {
		return
	}
	at.SignalSeen[sk] = true
	for _, key := range targets {
		a.postSignalAlert(key, a.symbol, a.interval, e, sig, closedT)
	}
}
