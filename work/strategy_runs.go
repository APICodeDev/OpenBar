package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"sort"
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

// A strategy auto-trade run is one armed strategy. Several can run at once,
// each bound to its selected API account; the shared
// Writing/Pending lock serializes their orders so one submission never overlaps
// another. A run is session-only (a restart never re-arms it), but its placed
// orders are journaled to disk so the manager can show them afterwards.

// autoRunKey identifies a chart binding: one strategy on one chart market and
// interval. The account is appended by autoRunKeyForAccount so the same chart
// strategy can run independently on several API accounts.
func autoRunKey(indID int64, symbol, interval string) string {
	return strconv.FormatInt(indID, 10) + "|" + symbol + "|" + interval
}

// autoRunKeyForAccount adds the account id to a chart binding. Runs on
// different accounts never share a key, so starting one cannot replace or
// stop another account's position on the same market.
func autoRunKeyForAccount(indID int64, symbol, interval, accountID string) string {
	return autoRunKey(indID, symbol, interval) + "|" + strings.TrimSpace(accountID)
}

// autoRunBaseKey strips the account suffix. Records saved before account
// isolation carry only the chart binding, and are still matched by it.
func autoRunBaseKey(key string) string {
	parts := strings.SplitN(key, "|", 4)
	if len(parts) >= 4 {
		return strings.Join(parts[:3], "|")
	}
	return key
}

// autoIdentityFor maps a run's chart market onto the account it was armed
// with: the run's own frozen credentials, not the toolbar's current account.
// A run whose config was never captured (a candidate shown in the manager)
// falls back to the connected account for display only.
func (a *application) autoIdentityFor(run *autoTradeRuntime) (realIdentity, error) {
	cfg := run.Cfg.Account
	if cfg.ID == "" {
		cfg = a.realTrade.Config
	}
	if cfg.Market != trading.Perpetual {
		return realIdentity{}, errors.New(lang.T("策略自动交易仅支持永续合约账户：现货无法按平仓信号卖出"))
	}
	native, err := realChartSymbol(cfg, run.Symbol)
	if err != nil {
		return realIdentity{}, err
	}
	return realIdentity{Config: cfg, Symbol: native, Chart: run.Symbol}, nil
}

// autoRunsConflict also catches different chart feeds routed to the same
// native position. Positions are scoped to an API account: the same market is
// allowed to run on two accounts, but never twice on one account's position.
func (a *application) autoRunsConflict(left, right *autoTradeRuntime) bool {
	if left == nil || right == nil || left == right {
		return false
	}
	l, le := a.autoIdentityFor(left)
	r, re := a.autoIdentityFor(right)
	if !sameTradingAccount(l.Config, r.Config) {
		return false
	}
	if le == nil && re == nil {
		return l.Symbol == r.Symbol
	}
	// An account cannot be resolved (removed profile or unsupported market):
	// fall back to the chart symbol, still scoped to the selected account.
	return left.Symbol == right.Symbol && a.autoRunAccountID(left) == a.autoRunAccountID(right)
}

// conflictingAutoRun finds an armed run that would fight candidate over the
// same account position. self excludes the run being (re)armed by identity,
// not by key: a new candidate may carry an existing run's key.
func (a *application) conflictingAutoRun(candidate, self *autoTradeRuntime) *autoTradeRuntime {
	for _, other := range a.allAutoRuns() {
		if other == self || !other.On || !a.autoRunsConflict(other, candidate) {
			continue
		}
		return other
	}
	return nil
}

// autoRunAccountID returns the account selected for a run. A run saved before
// account selection was added is pinned to the default API account.
func (a *application) autoRunAccountID(run *autoTradeRuntime) string {
	if run == nil {
		return a.apiDefaultAccountID()
	}
	for _, id := range []string{run.AccountID, run.EditDraft.AccountID} {
		if strings.TrimSpace(id) != "" {
			return strings.TrimSpace(id)
		}
	}
	if run.Edit != nil && strings.TrimSpace(run.Edit.AccountID) != "" {
		return strings.TrimSpace(run.Edit.AccountID)
	}
	if strings.TrimSpace(run.Cfg.Account.ID) != "" {
		return strings.TrimSpace(run.Cfg.Account.ID)
	}
	return a.apiDefaultAccountID()
}

// apiDefaultAccountID is the account runs without an explicit selection use.
// It is the API account marked default (or the only saved account); the trading
// toolbar never decides which account a strategy trades.
func (a *application) apiDefaultAccountID() string {
	if cfg, ok := a.defaultTradingProfile(); ok {
		return trading.ProfileID(cfg)
	}
	return ""
}

// autoAccountLabelForID renders a selected account for status messages.
// autoAccountShortLabelForID is the compact account label for run rows. The
// full exchange/market/environment label stays available in the hover hint.
func (a *application) autoAccountShortLabelForID(id string) string {
	if strings.TrimSpace(id) == "" {
		return lang.T("默认")
	}
	if cfg, err := a.autoAccountByID(id); err == nil {
		return shortText(tradingAccountName(cfg), 12)
	}
	return lang.T("账户已移除")
}

func (a *application) autoAccountLabelForID(id string) string {
	if strings.TrimSpace(id) == "" {
		return lang.T("API 默认账户")
	}
	if cfg, err := a.autoAccountByID(id); err == nil {
		return tradingProfileLabel(cfg)
	}
	return lang.F("账户已移除（%s）", id)
}

// snapshotAutoRunCfg freezes the current auto-trade settings and the connected
// account into a run. Normalizing here means a run always has a usable config,
// and later edits to the dialog cannot reach it.
func (a *application) autoSettingsFromGlobal() autoRunSettings {
	src := &a.set.AutoTrade
	notify := &a.set.TradeNotify
	accountID := strings.TrimSpace(src.AccountID)
	if accountID == "" {
		accountID = a.apiDefaultAccountID()
	}
	return autoRunSettings{
		SizeMode: src.SizeMode, SizePct: src.SizePct, Amount: src.Amount,
		SL: src.SL, TP: src.TP, AllowShort: src.AllowShort,
		MaxOrders: src.MaxOrders, AccountID: accountID,
		NotifyOn: notify.On, NotifyWebhook: strings.TrimSpace(notify.Webhook),
		SignalHook: src.SignalHook, SignalWebhook: strings.TrimSpace(src.SignalWebhook),
		SignalMessage: src.SignalMessage,
	}
}

// autoSettingsFor returns the parameters a run will use the next time it is
// armed. An explicitly edited run keeps its own settings; a run that was only
// armed earlier keeps the parameters and account it was armed with, so a
// later global edit cannot retarget it on restart.
func (a *application) autoSettingsFor(run *autoTradeRuntime) autoRunSettings {
	if run == nil {
		return a.autoSettingsFromGlobal()
	}
	var src autoRunSettings
	switch {
	case run.Edit != nil:
		src = *run.Edit
	case run.Cfg.Account.ID != "":
		// Trading parameters stay frozen with the run. Notification and
		// alert settings follow the global dialog unless this run saved its
		// own copy, so older runs keep their previous behaviour.
		src = a.autoSettingsFromGlobal()
		src.SizeMode, src.SizePct, src.Amount = run.Cfg.SizeMode, run.Cfg.SizePct, run.Cfg.Amount
		src.SL, src.TP, src.AllowShort = run.Cfg.SL, run.Cfg.TP, run.Cfg.AllowShort
		src.MaxOrders, src.AccountID = run.Cfg.MaxOrders, run.Cfg.Account.ID
		if run.Cfg.NotifyCustom {
			src.NotifyOn, src.NotifyWebhook = run.Cfg.NotifyOn, run.Cfg.NotifyWebhook
		}
		if run.Cfg.AlertCustom {
			src.SignalHook, src.SignalWebhook, src.SignalMessage = run.Cfg.SignalHook, run.Cfg.SignalWebhook, run.Cfg.SignalMessage
		}
	default:
		src = a.autoSettingsFromGlobal()
	}
	if id := strings.TrimSpace(run.AccountID); id != "" {
		src.AccountID = id
	}
	if strings.TrimSpace(src.AccountID) == "" {
		src.AccountID = a.apiDefaultAccountID()
	}
	return src
}

func normalizeAutoSettings(src autoRunSettings, account trading.Config, custom bool) autoRunCfg {
	cfg := autoRunCfg{
		SizeMode: src.SizeMode, SizePct: src.SizePct, Amount: src.Amount,
		SL: src.SL, TP: src.TP, AllowShort: src.AllowShort,
		MaxOrders: src.MaxOrders, Account: account,
		NotifyCustom: custom, NotifyOn: src.NotifyOn, NotifyWebhook: strings.TrimSpace(src.NotifyWebhook),
		AlertCustom: custom, SignalHook: src.SignalHook, SignalWebhook: strings.TrimSpace(src.SignalWebhook),
		SignalMessage: src.SignalMessage,
	}
	if cfg.SizeMode != "fixed" {
		cfg.SizeMode = "percent"
	}
	if cfg.SizePct <= 0 || cfg.SizePct > 1 {
		cfg.SizePct = 0.5
	}
	if cfg.MaxOrders < 0 {
		cfg.MaxOrders = 0
	}
	return cfg
}

// runCfg freezes a run's settings and resolves its account at arm time. A
// missing saved account is an error: never quietly move the run to another
// profile after the user edited it.
func (a *application) runCfg(run *autoTradeRuntime) (autoRunCfg, error) {
	custom := run != nil && run.Edit != nil
	src := a.autoSettingsFor(run)
	account, err := a.autoAccountByID(src.AccountID)
	if err != nil {
		return autoRunCfg{}, err
	}
	return normalizeAutoSettings(src, account, custom), nil
}

func (a *application) snapshotAutoRunCfg() autoRunCfg {
	cfg, _ := a.runCfg(nil)
	return cfg
}

// autoAccountStillValid refuses an order if the account the run was armed
// with had its credentials or exchange changed while the run was live. The
// toolbar's selected account is irrelevant: several runs may use different
// accounts, and switching the toolbar must not retarget any of them.
func (a *application) autoAccountStillValid(cfg trading.Config) bool {
	for _, p := range a.trading.Profiles {
		if p.ID != cfg.ID {
			continue
		}
		return p.Exchange == cfg.Exchange && p.Market == cfg.Market && p.AccountMode == cfg.AccountMode &&
			p.APIKey == cfg.APIKey && p.Secret == cfg.Secret &&
			p.Passphrase == cfg.Passphrase && p.Demo == cfg.Demo
	}
	return false
}

// autoPosition finds the run's position in the account's position list. One
// account holds positions for every market it trades, so a background run
// closes its own market rather than whichever chart is active.
func autoPosition(positions []trading.Position, id realIdentity, side int) *trading.Position {
	for i := range positions {
		p := &positions[i]
		if p.Symbol != id.Symbol {
			continue
		}
		if side == 0 || side > 0 && p.Side == "long" || side < 0 && p.Side == "short" {
			return p
		}
	}
	return nil
}

// autoAccountState is the account data used only by strategy runs. It is kept
// apart from the toolbar's realTradingState: switching the toolbar to another
// API account must never change the balance, leverage, position mode or
// positions a run uses to size and close its orders.
type autoAccountState struct {
	Config           trading.Config
	Balances         []trading.Balance
	Positions        []trading.Position
	Orders           []trading.Order
	AccountLeverages []trading.LeverageSetting
	PositionMode     string
	MarginMode       string
	BalanceErr       string
	PositionErr      string
	OrderErr         string
	Updated          time.Time
	Querying         bool
	gen              int
	queryStop        context.CancelFunc
}

// autoAccountConfig resolves the API account picked in the strategy settings.
// A blank selection keeps the old behaviour for a first arm: it freezes the
// toolbar account at that instant, and later toolbar switches do not change
// the run.
func (a *application) autoAccountConfig() (trading.Config, error) {
	return a.autoAccountByID(a.set.AutoTrade.AccountID)
}

// autoAccountByID resolves a saved account ID without ever taking credentials
// from settings. An empty ID follows the toolbar only at arm time; a missing
// saved account is an error so no run silently trades a different profile.
func (a *application) autoAccountByID(id string) (trading.Config, error) {
	if strings.TrimSpace(id) == "" {
		cfg := a.realTrade.Config
		if err := cfg.Validate(); err != nil {
			return trading.Config{}, err
		}
		return cfg, nil
	}
	for _, p := range a.realAccountProfiles() {
		if trading.ProfileID(p) != id {
			continue
		}
		if err := p.Validate(); err != nil {
			return trading.Config{}, err
		}
		return p, nil
	}
	return trading.Config{}, errors.New(lang.T("自动交易的 API 账户已移除，请在策略自动交易设置中重新选择"))
}

func (a *application) autoAccountLabel() string {
	id := strings.TrimSpace(a.set.AutoTrade.AccountID)
	if id == "" {
		return lang.T("跟随交易工具栏（启动时冻结）")
	}
	for _, p := range a.realAccountProfiles() {
		if trading.ProfileID(p) == id {
			return tradingProfileLabel(p)
		}
	}
	return lang.F("账户已移除（%s）", id)
}

func (a *application) autoAccountStateFor(cfg trading.Config) *autoAccountState {
	if a.autoAccounts == nil {
		a.autoAccounts = map[string]*autoAccountState{}
	}
	key := trading.ProfileID(cfg)
	st := a.autoAccounts[key]
	if st == nil {
		st = &autoAccountState{}
		// First use may reuse an already-ready toolbar snapshot for the same
		// account. From then on this map owns the data; switching the toolbar
		// writes to a different key and cannot change a run's decisions.
		if a.realTrade.On && trading.ProfileID(a.realTrade.Config) == key && !a.realTrade.Updated.IsZero() {
			st.Balances = append([]trading.Balance(nil), a.realTrade.Balances...)
			st.Positions = append([]trading.Position(nil), a.realTrade.Positions...)
			st.Orders = append([]trading.Order(nil), a.realTrade.Orders...)
			st.AccountLeverages = append([]trading.LeverageSetting(nil), a.realTrade.AccountLeverages...)
			st.PositionMode = a.realTrade.PositionMode
			st.MarginMode = a.realTrade.MarginMode
			st.BalanceErr, st.PositionErr, st.OrderErr = a.realTrade.BalanceErr, a.realTrade.PositionErr, a.realTrade.OrderErr
			st.Updated = a.realTrade.Updated
		}
		a.autoAccounts[key] = st
	}
	st.Config = cfg
	if st.MarginMode == "" {
		switch strings.ToLower(cfg.AccountMode) {
		case "cross", "isolated":
			st.MarginMode = cfg.AccountMode
		default:
			st.MarginMode = "cross"
		}
	}
	return st
}

func sameTradingAccount(left, right trading.Config) bool {
	return trading.ProfileID(left) == trading.ProfileID(right) ||
		left.APIKey != "" && left.APIKey == right.APIKey &&
			left.Exchange == right.Exchange && left.Market == right.Market &&
			left.AccountMode == right.AccountMode && left.Demo == right.Demo
}

// invalidateAutoAccount drops an account snapshot after a live order. The
// generation bump is what makes an already in-flight query stale: without it
// a slow balances/positions reply taken before the order can land after the
// callback and overwrite the post-trade state, making the next signal size or
// close against the wrong position. The query is cancelled too, so the next
// poll starts a fresh read instead of waiting on the old one.
func (a *application) invalidateAutoAccount(cfg trading.Config) {
	for _, st := range a.autoAccounts {
		if !sameTradingAccount(st.Config, cfg) {
			continue
		}
		st.gen++
		st.Updated = time.Time{}
		if st.queryStop != nil {
			st.queryStop()
			st.queryStop = nil
		}
		st.Querying = false
	}
}

// invalidateIdleAutoAccounts clears account snapshots that no armed run uses
// any more. Stopping one run must not disturb a sibling still trading on the
// same account, so only unused caches are reset here.
func (a *application) invalidateIdleAutoAccounts() {
	used := map[string]bool{}
	for _, run := range a.runningAutoRuns() {
		if id, err := a.autoIdentityFor(run); err == nil {
			used[trading.ProfileID(id.Config)] = true
		}
	}
	for key, st := range a.autoAccounts {
		if used[key] {
			continue
		}
		st.gen++
		st.Updated = time.Time{}
		if st.queryStop != nil {
			st.queryStop()
			st.queryStop = nil
		}
		st.Querying = false
	}
}

// autoAccountMaxAge is the single freshness limit for every strategy-account
// decision: whether the account is ready to trade, whether the manager calls a
// snapshot 已过期, and whether a percent-sized order may use the cached balance.
// The account poll refreshes every 2s, so 12s tolerates several missed polls
// without letting an order trade on a figure older than the window shown to
// the user.
const autoAccountMaxAge = 12 * time.Second

// autoAccountReady is the only prerequisite for placing a new entry: real
// trading is on and the selected account's own balance snapshot is fresh. It
// never reads the toolbar's balance or mapping. Position, pending-order,
// leverage and protective-order failures are advisory: they are shown in the
// run manager but do not stop an order. The Writing/Pending lock only delays a
// signal by one poll (see pollOneAuto), it never drops the signal.
func (a *application) autoAccountReady(cfg trading.Config) bool {
	st := a.autoAccounts[trading.ProfileID(cfg)]
	return a.realTrade.On && a.autoBalanceFresh(st)
}

// autoAccountWaitReason explains why an entry is still waiting on the account.
// Only a missing or stale balance can hold it; other query failures stay
// visible in the run's error text without blocking risk.
func (a *application) autoAccountWaitReason(cfg trading.Config) string {
	if !a.realTrade.On {
		return lang.T("真实交易已关闭，自动交易暂停")
	}
	st := a.autoAccounts[trading.ProfileID(cfg)]
	if st == nil || st.Updated.IsZero() {
		return lang.T("账户数据未就绪，等待刷新")
	}
	if st.BalanceErr != "" {
		return lang.F("余额刷新失败，等待重试：%s", st.BalanceErr)
	}
	if time.Since(st.Updated) > autoAccountMaxAge {
		return lang.T("账户数据已过期，等待刷新")
	}
	return ""
}

// autoBalanceFresh reports whether the account's balance snapshot is recent
// enough to size an order from. Percent sizing calls this; a stale snapshot
// defers the signal until the next poll refreshes it instead of trading on an
// outdated balance.
func (a *application) autoBalanceFresh(st *autoAccountState) bool {
	return st != nil && st.BalanceErr == "" && !st.Updated.IsZero() &&
		time.Since(st.Updated) <= autoAccountMaxAge
}

// refreshAutoAccounts refreshes one cache per account used by running runs.
// Positions are read across the whole perpetual account so a background run
// can see its own market while the toolbar shows another one.
func (a *application) refreshAutoAccounts() {
	if len(a.runningAutoRuns()) == 0 {
		return
	}
	byAccount := map[string][]realIdentity{}
	for _, run := range a.runningAutoRuns() {
		id, err := a.autoIdentityFor(run)
		if err != nil {
			continue
		}
		key := trading.ProfileID(id.Config)
		byAccount[key] = append(byAccount[key], id)
	}
	for _, ids := range byAccount {
		st := a.autoAccountStateFor(ids[0].Config)
		if st.Querying || (!st.Updated.IsZero() && time.Since(st.Updated) < 2*time.Second &&
			st.BalanceErr == "" && st.PositionErr == "" && st.OrderErr == "") {
			continue
		}
		a.refreshAutoAccount(st, ids)
	}
}

func (a *application) refreshAutoAccount(st *autoAccountState, ids []realIdentity) {
	client, err := a.tradingClient(st.Config)
	if err != nil {
		st.BalanceErr, st.PositionErr, st.OrderErr = err.Error(), err.Error(), err.Error()
		st.Updated = time.Time{}
		return
	}
	var symbols []string
	seen := map[string]bool{}
	for _, id := range ids {
		if id.Symbol == "" || seen[id.Symbol] {
			continue
		}
		seen[id.Symbol] = true
		symbols = append(symbols, id.Symbol)
	}
	gen, cfg := st.gen, st.Config
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	orderCtx, orderCancel := context.WithTimeout(context.Background(), 30*time.Second)
	stop := func() { cancel(); orderCancel() }
	st.Querying, st.queryStop = true, stop
	a.spawn(func() {
		defer stop()
		balances, be := client.Balances(ctx)
		positions, pe := client.Positions(ctx, "")
		var orders []trading.Order
		var oe error
		for _, sym := range symbols {
			more, e := client.Orders(orderCtx, sym, false)
			if e != nil {
				if oe == nil {
					oe = e
				}
				continue
			}
			orders = append(orders, more...)
		}
		var leverages []trading.LeverageSetting
		var le error
		for _, sym := range symbols {
			more, e := client.AccountLeverages(ctx, sym)
			if e != nil {
				if le == nil {
					le = e
				}
				continue
			}
			leverages = append(leverages, more...)
		}
		mode, me := "", error(nil)
		if len(symbols) > 0 {
			mode, me = client.PositionMode(ctx)
		}
		a.post(func() {
			if gen != st.gen || trading.ProfileID(st.Config) != trading.ProfileID(cfg) {
				return
			}
			st.Querying, st.queryStop = false, nil
			st.BalanceErr, st.PositionErr, st.OrderErr = realError(be), realError(pe), realError(oe)
			if be == nil {
				st.Balances = balances
			}
			if pe == nil {
				st.Positions = positions
			}
			if oe == nil {
				st.Orders = orders
			}
			// Leverage failures are informational, as on the manual toolbar.
			if le == nil {
				st.AccountLeverages = leverages
			}
			if me == nil && mode != "" {
				st.PositionMode = mode
			}
			// A fresh balance is the only hard prerequisite for an order. A
			// failed position or pending-order query keeps its last good list
			// and error text, but must never age the account out: the run
			// places its signal from the fresh balance instead of freezing.
			if be == nil {
				st.Updated = time.Now()
			}
		})
	})
}

// balanceForMode returns the balance a contract in the given margin mode can
// actually use to open, plus whether the venue reported that figure. Bitget
// classic reports the wallet-style "available" separately from
// crossedMaxAvailable / isolatedMaxAvailable; only the latter matches the
// exchange's account page and can fund a position. A missing figure for the
// selected mode falls back to the wallet amount — never to the other mode's
// figure, because cross margin may include offset from existing positions and
// would overstate isolated buying power.
func balanceForMode(b trading.Balance, mode string) (string, bool) {
	// No contract margin context (spot account): the per-mode figures do not
	// apply even if a venue echoes them on a spot row.
	if mode == "" || (b.CrossOpen == "" && b.IsoOpen == "") {
		return b.Free, false
	}
	if strings.Contains(strings.ToLower(mode), "isolat") || strings.EqualFold(mode, "iso") {
		if b.IsoOpen != "" {
			return b.IsoOpen, true
		}
		return b.Free, false
	}
	if b.CrossOpen != "" {
		return b.CrossOpen, true
	}
	return b.Free, false
}

// balanceOpenMarginText renders both margin-mode figures for account pages,
// which have no single symbol from which to pick a mode. Rows from spot venues
// (or exchanges without the separate figures) keep showing the wallet amount.
func balanceOpenMarginText(b trading.Balance) string {
	if b.CrossOpen == "" && b.IsoOpen == "" {
		return b.Free
	}
	var parts []string
	if b.CrossOpen != "" {
		parts = append(parts, lang.T("全仓")+" "+b.CrossOpen)
	}
	if b.IsoOpen != "" {
		parts = append(parts, lang.T("逐仓")+" "+b.IsoOpen)
	}
	return strings.Join(parts, " · ")
}

// balanceModeLabel names the figure used for sizing so the order note cannot
// confuse the wallet balance with the exchange's available-to-open margin.
func balanceModeLabel(balances []trading.Balance, asset, mode string) string {
	for _, b := range balances {
		if strings.EqualFold(b.Asset, asset) {
			if _, reported := balanceForMode(b, mode); reported {
				return lang.T("可开仓保证金")
			}
		}
	}
	return lang.T("可用余额")
}

// autoBalance returns (total, free, pnl) for the quote asset. "free" is the
// amount usable to OPEN a symbol's positions: on venues that report it
// separately we use the figure matching that symbol's margin mode, not the
// wallet-style "available", so percent sizing matches the account page.
func (a *application) autoBalance(st *autoAccountState, symbol string) (float64, float64, float64) {
	var total, free, pnl float64
	mode := ""
	if st.Config.Market == trading.Perpetual {
		mode = autoMarginMode(st, symbol)
	}
	for _, b := range st.Balances {
		if strings.EqualFold(b.Asset, "USDT") {
			total += realValue(b.Total)
			usable, _ := balanceForMode(b, mode)
			free += realValue(usable)
		}
	}
	for _, p := range st.Positions {
		pnl += realValue(p.UnrealizedPnL)
	}
	return total, free, pnl
}

// autoLeverage returns the leverage to use for a percent-sized auto order and
// whether it came from the exchange. A guessed leverage must never inflate an
// order: on a 1x account, assuming 10x makes the margin equal the whole
// available balance, which the venue rejects (Bitget 40762). When the exchange
// did not report a leverage, fall back to 1x — the venue's own default — so
// sizing stays conservative and the note tells the user the value is a guess.
func (a *application) autoLeverage(st *autoAccountState, symbol string) (float64, bool) {
	for _, p := range st.Positions {
		if p.Symbol != symbol {
			continue
		}
		if v := realValue(p.Leverage); v > 0 {
			return v, true
		}
	}
	mode := autoMarginMode(st, symbol)
	for _, l := range st.AccountLeverages {
		if !strings.EqualFold(l.Symbol, symbol) {
			continue
		}
		if mode != "" && l.MarginMode != "" && !strings.EqualFold(mode, l.MarginMode) {
			continue
		}
		if l.Value > 0 {
			return l.Value, true
		}
	}
	if st.Config.Market == trading.Perpetual {
		return 1, false
	}
	return 0, false
}

func autoMarginMode(st *autoAccountState, symbol string) string {
	for _, p := range st.Positions {
		if p.Symbol == symbol && p.MarginMode != "" {
			return p.MarginMode
		}
	}
	if st.MarginMode != "" {
		return st.MarginMode
	}
	return "cross"
}

// autoEntryPositionSide follows the selected account's own position mode.
func autoEntryPositionSide(st *autoAccountState, side string, reduceOnly bool) string {
	if st.PositionMode != "hedge" {
		return "net"
	}
	if reduceOnly {
		if side == "buy" {
			return "short"
		}
		return "long"
	}
	if side == "buy" {
		return "long"
	}
	return "short"
}

// autoRunStrategyStillUsable checks that a run's frozen indicator still points
// at a usable strategy script. Changing an indicator to a non-strategy (or
// deleting it) must stop the run visibly instead of leaving it "running"
// while silently producing no signals.
func (a *application) autoRunStrategyStillUsable(run *autoTradeRuntime) bool {
	if run == nil || run.IndID <= 0 {
		return true // legacy runs follow the chart's current strategy
	}
	cl := a.autoRunCell(run)
	if cl == nil {
		return true // missing chart is reported by runBarTimes
	}
	for i := range cl.indicators {
		ind := &cl.indicators[i]
		if ind.ID != run.IndID {
			continue
		}
		k, ok := kindOf(ind.Kind)
		return ok && strategyKindUsable(k) && k.script != nil
	}
	return false
}

// runResultSignals reuses the primary chart VM only while it displays this
// run's live data. Other runs recompute from their own bound chart.
func (a *application) runResultSignals(run *autoTradeRuntime) []pine.StrategySignal {
	// The active chart's VM is only the primary's source while it still
	// carries the strategy this run was armed with. A later "apply to live"
	// or picker change must not silently retarget an armed run to a different
	// script: fall back to recomputing by the run's frozen indicator id.
	if run == &a.autoTrade && a.symbol == run.Symbol && a.interval == run.Interval &&
		!a.replay.active && a.autoRunCell(run) == a.cell && (run.IndID <= 0 || a.set.AutoTrade.IndID == run.IndID) {
		if e, ok := a.autoStrategy(); ok && e.res != nil {
			return e.res.Signals
		}
	}
	return a.runSignals(run)
}

// qtyOf / priceOf turn an order request's string field into a number for the
// order log; blank or malformed values become 0.
func qtyOf(s string) float64 {
	v, _ := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return v
}

func priceOf(s string) float64 {
	return qtyOf(s)
}

// autoRunCell finds the chart a run is bound to. A run keeps trading while
// its chart is on a hidden tab, so the search spans every tab, not just the
// one on screen. When several charts share a market and interval, the run's
// own indicator id decides which one it follows: a same-market chart with a
// different strategy must not shadow the one that carries its script.
func (a *application) autoRunCell(run *autoTradeRuntime) *cell {
	if run == nil {
		return nil
	}
	// Legacy runs without an indicator id use their market's first chart.
	// Known ids must identify one chart; collisions pause instead of trading
	// a different strategy that happens to reuse the same chart-local id.
	var match *cell
	for _, cl := range a.allCells() {
		if cl.symbol != run.Symbol || cl.interval != run.Interval {
			continue
		}
		if run.IndID <= 0 {
			return cl
		}
		for i := range cl.indicators {
			if cl.indicators[i].ID == run.IndID {
				if match != nil && match != cl {
					return nil
				}
				match = cl
				break
			}
		}
	}
	return match
}

// autoRunBars uses live data even while a chart replays historical bars. Its
// transformation matches the chart VM, so changing focus cannot change a
// strategy from synthetic candles to raw candles.
func (a *application) autoRunBars(cl *cell) []market.Bar {
	bars := cl.live()
	switch a.set.Chart.Type {
	case "heikin":
		return heikinAshiBars(bars)
	case "renko":
		bricks, _ := renkoBars(bars, a.set.Chart.RenkoBox)
		return bricks
	default:
		return bars
	}
}

// runBarTimes uses the same live bars as signal calculation, including when
// the bound chart lives on a hidden tab or is displaying a historical replay.
func (a *application) runBarTimes(run *autoTradeRuntime) (closed, prev int64, ok bool) {
	cl := a.autoRunCell(run)
	if cl == nil || cl.loading || cl.stream != live {
		return 0, 0, false
	}
	bars := a.autoRunBars(cl)
	n := len(bars)
	if n == 0 {
		return 0, 0, false
	}
	iv, _ := market.ParseInterval(run.Interval)
	if time.Now().UnixMilli()+a.clock < bars[n-1].T+iv.Ms() {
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

// runPineEnv builds the script environment for a run's own market and
// interval. Scripts that read syminfo.ticker, timeframe.period or session
// times must see their own chart's values even while another chart is active.
func (a *application) runPineEnv(run *autoTradeRuntime, bars []market.Bar) pine.Env {
	iv, _ := market.ParseInterval(run.Interval)
	ms := iv.Ms()
	env := pine.Env{Tick: a.tick(run.Symbol), Ticker: run.Symbol, IntervalMs: ms,
		Period: tvPeriod(ms), Loc: time.UTC, DayOf: midnights(time.UTC)}
	// syminfo.mincontract is the frozen account's exchange lot rule, so a
	// strategy sizing by it rounds to a quantity that venue accepts.
	if sp, ok := trading.OrderSpec(run.Cfg.Account.Exchange, run.Native); ok && sp.MinQty > 0 {
		env.MinContract = sp.MinQty
	}
	if in, ok := market.InstrumentOf(run.Symbol); ok {
		env.DayOf, env.Loc = in.SessionStart, newYork
		switch {
		case in.Loc != nil:
			env.Loc = in.Loc
		case in.Future:
			env.Loc = chicago
		}
	}
	if n := len(bars); n > 0 && ms > 0 {
		env.LastClosed = time.Now().UnixMilli()+a.clock >= bars[n-1].T+ms
	}
	return env
}

// runSignals computes the newest signals for a run. A strategy lives on the
// chart cell of its market and interval, so the bars and Pine result come
// from that cell, not from whichever chart is active. Signals are the full
// backtest's; the run's cursor picks only the newly closed ones.
func (a *application) runSignals(run *autoTradeRuntime) []pine.StrategySignal {
	cl := a.autoRunCell(run)
	if cl == nil {
		return nil
	}
	bars := a.autoRunBars(cl)
	if len(bars) == 0 {
		return nil
	}
	var script *pine.Script
	var params []float64
	for i := range cl.indicators {
		ind := &cl.indicators[i]
		if ind.ID != run.IndID {
			continue
		}
		if k, ok := kindOf(ind.Kind); ok && k.script != nil {
			script, params = k.script, ind.Params
		}
	}
	if script == nil {
		return nil
	}
	env := a.runPineEnv(run, cl.live())
	res := script.Run(nil, bars, params, 0, env).Strategy
	if res == nil {
		return nil
	}
	return res.Signals
}

// autoOrderLog is one order a strategy mirrored onto the live account.
// Records persist to disk so the manager shows them across restarts.
type autoOrderLog struct {
	Time      string  `json:"time"`          // RFC3339, when the signal was mirrored
	Key       string  `json:"key,omitempty"` // run key that mirrored it, when known
	Sig       string  `json:"sig,omitempty"` // unique signal key: run|bar|kind|id|side, for upsert
	Strategy  string  `json:"strategy"`      // strategy display name
	Signal    string  `json:"signal"`        // entry / exit / close id
	Action    string  `json:"action"`        // buy / sell / close
	Symbol    string  `json:"symbol"`
	Interval  string  `json:"interval"`
	Amount    float64 `json:"amount"`
	Price     float64 `json:"price"`
	Account   string  `json:"account,omitempty"`
	Status    string  `json:"status,omitempty"` // failure reason, empty on success
	Entry     float64 `json:"entry,omitempty"`  // position's average entry price, on close records
	Side      string  `json:"side,omitempty"`   // long / short of the closed position
	PnL       float64 `json:"pnl,omitempty"`    // pre-submit price estimate, excluding fees and slippage
	HasPnL    bool    `json:"has_pnl,omitempty"`
	Fee       float64 `json:"fee,omitempty"`        // round-trip fee estimate on a close (both sides)
	Params    string  `json:"params,omitempty"`     // settings snapshot used for this order
	SizeBasis string  `json:"size_basis,omitempty"` // how the order amount was sized from the account
	HookOn    bool    `json:"hook_on,omitempty"`    // signal webhook enabled when mirrored
	HookState string  `json:"hook_state,omitempty"` // suppression reason when hook_on is false
	HookID    string  `json:"hook_id,omitempty"`    // the signal push recorded for this order
}

// autoOrderPnL estimates a close from the pre-submit price and base quantity.
// It excludes fees and slippage and does not represent confirmed fills.
func autoOrderPnL(entry, close, qty float64, side string) (float64, bool) {
	if entry <= 0 || close <= 0 || qty <= 0 {
		return 0, false
	}
	pnl := (close - entry) * qty
	if strings.Contains(strings.ToLower(side), "short") {
		pnl = -pnl
	}
	return pnl, true
}

// autoTradeFeeRate is the per-side fee: 0.05% (万分之五) of the traded
// notional, charged on both the entry and the exit of a round trip.
const autoTradeFeeRate = 0.0005

// autoOrderFee estimates the round-trip fee of a close from the entry and exit
// prices and the base quantity: each side costs rate × price × quantity.
func autoOrderFee(entry, close, qty float64) float64 {
	if entry <= 0 || close <= 0 || qty <= 0 {
		return 0
	}
	return (entry + close) * qty * autoTradeFeeRate
}

// signedAmountNoUnit formats a signed monetary amount to two decimals without
// a currency suffix, for the compact P&L columns of the trade log.
func signedAmountNoUnit(v float64) string {
	abs := v
	if abs < 0 {
		abs = -abs
	}
	if abs < 0.005 {
		return "0.00"
	}
	sign := "+"
	if v < 0 {
		sign = "-"
	}
	return sign + strconv.FormatFloat(abs, 'f', 2, 64)
}

// autoOrderCumulativePnL returns, for each row, the running total of the net
// P&L (estimate minus the round-trip fee) up to and including that row in
// trading order. Rows are stored newest-first, so it walks from the oldest
// (tail) forward; the newest row carries the total, and rows without an
// estimate add zero. The returned slice is indexed to match rows.
func autoOrderCumulativePnL(rows []autoOrderLog) []float64 {
	out := make([]float64, len(rows))
	running := 0.0
	for i := len(rows) - 1; i >= 0; i-- {
		if rows[i].HasPnL {
			running += rows[i].PnL - rows[i].Fee
		}
		out[i] = running
	}
	return out
}

func (a *application) autoOrdersPath() string {
	if a.file == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(a.file), "trading", "auto-orders.json")
}

func (a *application) loadAutoOrders() {
	if a.autoOrdersLoaded {
		return
	}
	a.autoOrdersLoaded = true
	path := a.autoOrdersPath()
	if path == "" {
		return
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	var logs []autoOrderLog
	if err != nil || len(b) > 2*1024*1024 || json.Unmarshal(b, &logs) != nil {
		a.autoOrdersReadErr = true
		a.autoOrdersErr = lang.T("自动交易记录读取失败，已暂停开仓，请核对记录文件")
		a.realTrade.Message = a.autoOrdersErr
		return
	}
	a.autoOrders = logs
	a.sortAutoOrders()
}

// sortAutoOrders puts the newest order first.
func (a *application) sortAutoOrders() {
	sort.SliceStable(a.autoOrders, func(i, j int) bool {
		return a.autoOrders[i].Time > a.autoOrders[j].Time
	})
}

// appendAutoOrder stores one signal outcome. A record carrying Sig replaces
// the earlier placeholder for the same signal, so an alert pushed by the
// chart frame and the later order result stay a single auditable row.
func (a *application) appendAutoOrder(log autoOrderLog) {
	a.loadAutoOrders()
	matched := -1
	if log.Sig != "" {
		for i := range a.autoOrders {
			if a.autoOrders[i].Sig == log.Sig && a.autoOrders[i].Key == log.Key {
				matched = i
				break
			}
		}
	}
	if log.Time == "" {
		if matched >= 0 {
			log.Time = a.autoOrders[matched].Time
		} else {
			log.Time = time.Now().UTC().Format(time.RFC3339)
		}
	}
	if matched >= 0 {
		a.autoOrders[matched] = log
	} else {
		a.autoOrders = append([]autoOrderLog{log}, a.autoOrders...)
	}
	if len(a.autoOrders) > autoOrdersArchiveLimit {
		if _, err := a.archiveOldAutoOrders(); err != nil {
			// Keep every row in the active journal when archiving fails. This
			// is a visibility problem, not a reason to block trading.
			a.autoArchiveErr = lang.F("自动交易记录归档失败：%s；旧记录仍保留在主记录中", err)
		} else {
			a.autoArchiveErr = ""
		}
	}
	a.sortAutoOrders()
	a.saveAutoOrders()
	a.save() // keep run orders/last-seen state in settings for restarts
}

func (a *application) saveAutoOrders() {
	if a.autoOrdersReadErr {
		return
	}
	if err := writeAutoJournal(a.autoOrdersPath(), a.autoOrders); err != nil {
		a.autoOrdersErr = lang.F("自动交易记录保存失败，已暂停开仓：%s", err)
		a.realTrade.Message = a.autoOrdersErr
		return
	}
	a.autoOrdersErr = ""
}

// autoHookLog is one webhook POST caused by a strategy run: either the signal
// alert or the live-order notification. Status is empty when the POST worked.
type autoHookLog struct {
	ID       string `json:"id"`
	Time     string `json:"time"` // RFC3339
	Key      string `json:"key,omitempty"`
	Kind     string `json:"kind"` // "signal" or "order"
	Done     bool   `json:"done"` // the POST has finished
	Event    string `json:"event,omitempty"`
	Strategy string `json:"strategy,omitempty"`
	Symbol   string `json:"symbol,omitempty"`
	Interval string `json:"interval,omitempty"`
	Payload  string `json:"payload"`
	URL      string `json:"url,omitempty"`
	Status   string `json:"status,omitempty"`
}

func (a *application) autoHooksPath() string {
	if a.file == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(a.file), "trading", "auto-webhooks.json")
}

func (a *application) loadAutoHooks() {
	if a.autoHooksLoaded {
		return
	}
	a.autoHooksLoaded = true
	path := a.autoHooksPath()
	if path == "" {
		return
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	var logs []autoHookLog
	if err != nil || len(b) > 2*1024*1024 || json.Unmarshal(b, &logs) != nil {
		a.autoHooksReadErr = true
		a.autoHooksErr = lang.T("Webhook 记录读取失败，已暂停信号推送，请核对记录文件")
		a.realTrade.Message = a.autoHooksErr
		return
	}
	a.autoHooks = logs
	sort.SliceStable(a.autoHooks, func(i, j int) bool {
		return a.autoHooks[i].Time > a.autoHooks[j].Time
	})
}

func (a *application) appendAutoHook(log autoHookLog) bool {
	a.loadAutoHooks()
	if log.Time == "" {
		log.Time = time.Now().UTC().Format(time.RFC3339)
	}
	if log.ID == "" {
		log.ID = strconv.FormatInt(time.Now().UnixNano(), 10) + "|" + log.Key
	}
	a.autoHooks = append([]autoHookLog{log}, a.autoHooks...)
	if len(a.autoHooks) > 200 {
		a.autoHooks = a.autoHooks[:200]
	}
	return a.saveAutoHooks()
}

func (a *application) saveAutoHooks() bool {
	if a.autoHooksReadErr {
		return false
	}
	if err := writeAutoJournal(a.autoHooksPath(), a.autoHooks); err != nil {
		a.autoHooksErr = lang.F("Webhook 记录保存失败：%s", err)
		a.realTrade.Message = a.autoHooksErr
		return false
	}
	a.autoHooksErr = ""
	return true
}

// findAutoHook looks up a recorded push by its signal id.
func (a *application) findAutoHook(id string) *autoHookLog {
	a.loadAutoHooks()
	for i := range a.autoHooks {
		if a.autoHooks[i].ID == id {
			return &a.autoHooks[i]
		}
	}
	return nil
}

// autoOrderForSignal finds the audit row a webhook placeholder created for a
// signal. Order outcomes replace it; a final outcome is never overwritten by
// a late webhook result.
func (a *application) autoOrderForSignal(sig string) *autoOrderLog {
	if sig == "" {
		return nil
	}
	a.loadAutoOrders()
	for i := range a.autoOrders {
		if a.autoOrders[i].Sig == sig {
			return &a.autoOrders[i]
		}
	}
	return nil
}

// finishAutoHook stores the POST result back into the log, so each order can
// show whether its signal actually reached the webhook.
func (a *application) finishAutoHook(id string, err error) {
	h := a.findAutoHook(id)
	if h == nil {
		return
	}
	h.Done = true
	h.Status = ""
	if err != nil {
		h.Status = err.Error()
	}
	if h.Kind == "signal" {
		if run := a.findAutoRun(h.Key); run != nil {
			if err != nil {
				run.SignalMsg = lang.F("信号 Webhook 发送失败：%s", err)
			} else {
				run.SignalMsg = lang.F("信号 Webhook 已推送：%s", h.Event)
			}
		}
		if o := a.autoOrderForSignal(id); o != nil && isAutoPendingStatus(o.Status) {
			if err != nil {
				o.Status = lang.F("信号 Webhook 推送失败：%s", err)
			} else {
				o.Status = autoPendingStatus(lang.T("信号 Webhook 已推送，未确认自动订单"))
			}
			a.saveAutoOrders()
		}
	}
	a.saveAutoHooks()
}

// lastAutoHook returns the newest recorded push for a run, for the log page.
func (a *application) lastAutoHook(key string) *autoHookLog {
	a.loadAutoHooks()
	for i := range a.autoHooks {
		if a.autoHooks[i].Key == key {
			return &a.autoHooks[i]
		}
	}
	return nil
}

// captureAutoRuns stores the manager's bindings into settings for the next
// start. The armed flag, credentials and per-run parameters are never stored:
// a restart must not place real orders on its own, and the user re-arms each
// run with the account and settings they want at that time.
func (a *application) captureAutoRuns() {
	runs := make([]autoRunState, 0, len(a.autoRuns)+1)
	if a.autoTrade.Key != "" || a.autoTrade.Strategy != "" || a.autoTrade.On {
		at := a.autoTrade
		runs = append(runs, autoRunState{
			RunID: at.RunID, Key: at.Key, IndID: at.IndID, Symbol: at.Symbol, Interval: at.Interval,
			Strategy: at.Strategy, Native: at.Native, Orders: at.Orders,
			LastAt: at.LastAt, LastMessage: at.LastMessage, Primary: true,
			AccountID: a.autoRunAccountID(&at), Edit: at.Edit,
		})
	}
	for _, r := range a.autoRuns {
		runs = append(runs, autoRunState{
			RunID: r.RunID, Key: r.Key, IndID: r.IndID, Symbol: r.Symbol, Interval: r.Interval,
			Strategy: r.Strategy, Native: r.Native,
			Orders: r.Orders, LastAt: r.LastAt, LastMessage: r.LastMessage,
			AccountID: a.autoRunAccountID(&r), Edit: r.Edit,
		})
	}
	a.set.AutoTrade.Runs = runs
}

// restoreAutoRuns rebuilds the manager's bindings from settings. Every run
// comes back stopped, with no account or parameters: startRun arms it again
// using the current settings, and only then can it mirror an order.
func (a *application) restoreAutoRuns() {
	a.autoTrade = autoTradeRuntime{}
	a.autoRuns = nil
	for _, st := range a.set.AutoTrade.Runs {
		accountID := strings.TrimSpace(st.AccountID)
		if accountID == "" && st.Edit != nil {
			accountID = strings.TrimSpace(st.Edit.AccountID)
		}
		if accountID == "" {
			// Runs saved before account selection existed are pinned to the
			// default API account instead of following the trading toolbar.
			accountID = a.apiDefaultAccountID()
		}
		runID := strings.TrimSpace(st.RunID)
		if runID == "" {
			runID = realClientID()
		}
		run := autoTradeRuntime{
			RunID:     runID,
			Key:       autoRunKeyForAccount(st.IndID, st.Symbol, st.Interval, accountID),
			AccountID: accountID, IndID: st.IndID, Symbol: st.Symbol, Interval: st.Interval,
			Strategy: st.Strategy, Native: st.Native, Orders: st.Orders,
			LastAt: st.LastAt, LastMessage: lang.T("已停止"),
			Edit: st.Edit, Seen: map[string]bool{}, resync: true,
		}
		if st.Primary {
			a.autoTrade = run
		} else {
			a.autoRuns = append(a.autoRuns, run)
		}
	}
}

// autoLogBelongsToRun reports whether an order record was mirrored by run.
// Records carry the run key from 0.16.5 on; older ones are matched by what
// they do carry so their history is not lost.
func (a *application) autoLogBelongsToRun(o autoOrderLog, run *autoTradeRuntime) bool {
	if run == nil {
		return false
	}
	if o.Key != "" && run.Key != "" {
		if o.Key == run.Key {
			return true
		}
		// A three-part key predates account isolation. Attribute that history
		// only to the run migrated to the default API account, so a second
		// account on the same market does not double-count old orders.
		if strings.Count(o.Key, "|") == 2 && run.AccountID == a.apiDefaultAccountID() {
			return o.Key == autoRunBaseKey(run.Key)
		}
		return false
	}
	return o.Strategy == run.Strategy && o.Interval == run.Interval &&
		(o.Symbol == run.Native || o.Symbol == run.Symbol)
}

// autoRunActivity derives a run's displayed order count, last order time and
// last order message from the persisted order log — the same source the
// 自动交易记录 tab reads. The run's own counters are session-only and are
// zeroed on arm/restart, so showing them here makes the two tabs disagree.
func (a *application) autoRunActivity(run *autoTradeRuntime) (orders int, lastAt time.Time, message string) {
	a.loadAutoOrders()
	for _, o := range a.autoOrders {
		if !a.autoLogBelongsToRun(o, run) {
			continue
		}
		// A rejected order stays in the records tab for audit, but it was
		// never filled. Counting it here would present "已按 X 信号买入"
		// for an order the exchange refused.
		if o.Status != "" {
			continue
		}
		orders++
		t, err := time.Parse(time.RFC3339, o.Time)
		if err == nil && t.After(lastAt) {
			lastAt, message = t, lang.F("已提交 %s 信号%s请求 %s", o.Signal, o.Action, o.Symbol)
		}
	}
	return
}

// autoParamsText renders the parameters a run was armed with. Each run keeps
// its own snapshot, so this is what the order actually traded with even after
// the settings dialog has been changed.
func (a *application) autoParamsText(cfg *autoRunCfg) string {
	size := lang.F("数量 %s", cfg.Amount)
	if cfg.SizeMode == "percent" {
		size = lang.F("仓位 %s", sizeText(cfg.SizePct))
	}
	sl, tp := cfg.SL, cfg.TP
	if sl == "" {
		sl = lang.T("自动")
	}
	if tp == "" {
		tp = lang.T("自动")
	}
	short := lang.T("关")
	if cfg.AllowShort {
		short = lang.T("开")
	}
	max := lang.T("不限")
	if cfg.MaxOrders > 0 {
		max = strconv.Itoa(cfg.MaxOrders)
	}
	return lang.F("%s · 止损 %s · 止盈 %s · 跟随空头 %s · 开仓上限 %s", size, sl, tp, short, max)
}

// autoRunStatus is a short human label for a run's state, for the manager.
func (a *application) autoRunStatus(run *autoTradeRuntime) string {
	if !run.On {
		return lang.T("已停止")
	}
	if run.Error != "" {
		return run.Error
	}
	if run.Wait != "" {
		return run.Wait
	}
	if len(run.Queue) > 0 {
		return lang.T("信号待处理")
	}
	if run.LastMessage != "" {
		return run.LastMessage
	}
	return lang.T("运行中")
}

// findAutoRun returns the run with key k. The primary run (a.autoTrade) is
// also searchable so the manager can address every run uniformly.
func (a *application) findAutoRun(k string) *autoTradeRuntime {
	if a.autoTrade.Key == k && a.autoTrade.Key != "" {
		return &a.autoTrade
	}
	for i := range a.autoRuns {
		if a.autoRuns[i].Key == k {
			return &a.autoRuns[i]
		}
	}
	return nil
}

// registerRun keeps a run in the registry. The primary is a.autoTrade itself
// and is not duplicated; extra runs live in a.autoRuns.
func (a *application) registerRun(run *autoTradeRuntime) {
	if run == &a.autoTrade {
		return
	}
	if a.findAutoRun(run.Key) != nil {
		return
	}
	a.autoRuns = append(a.autoRuns, *run)
}

// runningAutoRuns lists the armed runs (the primary a.autoTrade first).
func (a *application) runningAutoRuns() []*autoTradeRuntime {
	var out []*autoTradeRuntime
	if a.autoTrade.On {
		out = append(out, &a.autoTrade)
	}
	for i := range a.autoRuns {
		run := &a.autoRuns[i]
		if run.On && run.Key != a.autoTrade.Key {
			out = append(out, run)
		}
	}
	return out
}

// newAutoRunOn builds a run bound to a strategy on any chart cell. This lets
// one account run several strategies at once, each on its own market and
// interval, without switching the active chart.
func (a *application) newAutoRunOn(indID int64, name, symbol, interval string, accountID ...string) *autoTradeRuntime {
	id := a.apiDefaultAccountID()
	if len(accountID) > 0 && strings.TrimSpace(accountID[0]) != "" {
		id = strings.TrimSpace(accountID[0])
	}
	return &autoTradeRuntime{
		RunID: realClientID(),
		Key:   autoRunKeyForAccount(indID, symbol, interval, id), AccountID: id,
		IndID: indID, Symbol: symbol, Interval: interval,
		Strategy: name, Seen: map[string]bool{},
	}
}

// autoCandidateAccounts lists the API accounts a new run can be bound to. A
// run with no explicit selection is pinned to the default API account, never
// to whichever account the trading toolbar happens to show.
func (a *application) autoCandidateAccounts() []string {
	profiles := a.realAccountProfiles()
	if len(profiles) == 0 {
		return []string{""}
	}
	ids := make([]string, 0, len(profiles))
	for _, p := range profiles {
		ids = append(ids, trading.ProfileID(p))
	}
	return ids
}

// findAutoRunsForChart returns every run bound to a chart strategy, across all
// API accounts. A signal belongs to each of them, not just the first match.
func (a *application) findAutoRunsForChart(indID int64, symbol, interval string) []*autoTradeRuntime {
	var out []*autoTradeRuntime
	for _, run := range a.allAutoRuns() {
		if run.IndID == indID && run.Symbol == symbol && run.Interval == interval {
			out = append(out, run)
		}
	}
	return out
}

// findAutoRunForChart returns one run bound to a chart strategy, used only for
// display defaults. Live signals use findAutoRunsForChart to reach every run.
func (a *application) findAutoRunForChart(indID int64, symbol, interval string) *autoTradeRuntime {
	runs := a.findAutoRunsForChart(indID, symbol, interval)
	if len(runs) == 0 {
		return nil
	}
	return runs[0]
}

// autoCandidates lists every usable strategy on every chart, including the
// charts hidden by the layout, for the manager's "add a strategy" section.
func (a *application) autoCandidates() []autoTradeRuntime {
	var out []autoTradeRuntime
	seen := map[string]bool{}
	accounts := a.autoCandidateAccounts()
	for _, cl := range a.allCells() {
		for i := range cl.indicators {
			ind := &cl.indicators[i]
			k, ok := kindOf(ind.Kind)
			if !ok || !strategyKindUsable(k) {
				continue
			}
			for _, accountID := range accounts {
				key := autoRunKeyForAccount(ind.ID, cl.symbol, cl.interval, accountID)
				if seen[key] || a.findAutoRun(key) != nil {
					continue
				}
				seen[key] = true
				out = append(out, *a.newAutoRunOn(ind.ID, lang.T(k.name), cl.symbol, cl.interval, accountID))
			}
		}
	}
	return out
}

// armRun arms a run from the newest closed bar. Every run trades its own chart
// market on the one connected account: the chart need not be the toolbar's
// active one, as long as it maps to a native symbol on this exchange.
func (a *application) armRun(run *autoTradeRuntime) bool {
	if !a.realTrade.On {
		run.Error = lang.T("真实交易工具栏未打开，无法启动")
		return false
	}
	// runCfg validates the account frozen into this very run. A global account
	// that was deleted must not reject a run that has its own valid selection.
	// One run per market: two strategies on the same symbol would fight over
	// a single position, and either close would flatten the other's portion.
	cfg, err := a.runCfg(run)
	if err != nil {
		run.Error = err.Error()
		return false
	}
	candidate := *run
	candidate.Cfg = cfg
	if clash := a.conflictingAutoRun(&candidate, run); clash != nil {
		run.Error = lang.F("账户 %s 的品种 %s 已有运行中的策略，请先停止后再启动", tradingProfileLabel(cfg.Account), run.Symbol)
		return false
	}
	// The account is part of a run's identity: a key saved before account
	// isolation is upgraded so two accounts can hold the same chart binding.
	run.AccountID = cfg.Account.ID
	run.Key = autoRunKeyForAccount(run.IndID, run.Symbol, run.Interval, run.AccountID)
	// Existing runs use only their own frozen/edited cap. The settings dialog's
	// input buffer belongs to a new current-chart run (armAutoTrade); applying
	// it here would overwrite a saved per-run limit with a stale global value.
	if run.RunID == "" {
		run.RunID = realClientID()
	}
	run.Cfg = cfg
	id, err := a.autoIdentityFor(run)
	if err != nil {
		run.Error = err.Error()
		return false
	}
	run.Native, run.Identity = id.Symbol, id
	// Entries are the cap counter. Leaving a previous session's value behind
	// would make a freshly started run refuse every new position forever.
	run.On, run.Error, run.Wait, run.Orders, run.Entries = true, "", "", 0, 0
	run.Session, run.ClosingSide, run.ClosingAt = realClientID(), 0, time.Time{}
	run.Halted = false
	run.HaltClientID, run.HaltChecking, run.HaltChecked = "", false, time.Time{}
	run.HaltConfig, run.HaltSymbol = trading.Config{}, ""
	run.ClosingOrders = nil
	run.LastMessage = lang.T("已启动")
	run.Seen = map[string]bool{}
	run.Queue = nil
	closed, _, ok := a.runBarTimes(run)
	if !ok {
		closed = 0
	}
	run.LastBarT = closed
	run.PolledAt, run.resync = time.Now(), !ok
	// Force the run's own account cache to refresh before the first signal;
	// a stale toolbar snapshot is never allowed to size or close its orders.
	st := a.autoAccountStateFor(id.Config)
	st.Updated = time.Time{}
	a.registerRun(run)
	a.refreshAutoAccounts()
	return true
}

// runTimeText renders a run's last order time, or a dash.
func runTimeText(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	return t.Local().Format("01-02 15:04")
}

// nonEmpty joins the account label pieces, ignoring blanks.
func nonEmpty(parts ...string) string {
	var out []string
	for _, p := range parts {
		if strings.TrimSpace(p) != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, " ")
}

// autoManagerView is the "运行管理" tab: the strategies armed this session
// with start/stop controls, and the persisted strategy order records.
// autoRunEditor is the manager's inline settings editor. It edits a draft only;
// Save promotes the draft to run.Edit, which is read at the next arm. The run
// is already stopped when the editor opens, so no live order can pick up the
// new numbers halfway through a signal.
func (a *application) autoRunEditor(t *ui.Theme, k palette, run *autoTradeRuntime) {
	field := func(label string, controls func()) {
		ui.Row().Style(mygostyle.Width(mygostyle.Fill)).Style(mygostyle.MinHeight(34)).Style(mygostyle.Gap(10)).Style(mygostyle.Align(mygostyle.Center)).Children(func() {
			ui.Text(lang.T(label)).Style(mygostyle.FontSize(12.5)).Style(mygostyle.TextColor(t.TextMuted)).Style(mygostyle.Width(76)).Style(mygostyle.Shrink(0)).Style(mygostyle.SingleLine(true))
			ui.Row().Style(mygostyle.Grow(1)).Style(mygostyle.MinWidth(0)).Style(mygostyle.Gap(8)).Style(mygostyle.Align(mygostyle.Center)).Children(controls)
		})
	}
	modeValue := modelValue(a, func() string {
		if run.EditDraft.SizeMode == "fixed" {
			return "fixed"
		}
		return "percent"
	})
	ui.Column().Style(mygostyle.Width(mygostyle.Fill)).Style(mygostyle.Padding(10, 12, 12, 12)).Style(mygostyle.Gap(6)).Style(mygostyle.Margin(10, 0, 4, 0)).Style(mygostyle.Background(k.field)).Style(mygostyle.Radius(8)).Children(func() {
		ui.Text(lang.T("修改后需重新启动该策略才会生效；编辑时已停止运行。")).Style(mygostyle.FontSize(11.5)).Style(mygostyle.TextColor(t.TextMuted))
		ui.Text(lang.T("不同账户可运行相同品种；同一账户同一品种只能有一个运行。")).Style(mygostyle.FontSize(11)).Style(mygostyle.TextColor(t.TextMuted))
		field("API 账户", func() {
			a.paperMenuButton(t, k, "run-account-"+run.Key,
				modelValue(a, func() string { return a.autoAccountLabelForID(run.EditDraft.AccountID) }),
				lang.T("选择自动交易 API 账户"), &run.AccountMenu, nil, func() {
					ui.Column().Style(mygostyle.Width(320)).Style(mygostyle.Padding(6)).Style(mygostyle.Gap(2)).Children(func() {
						if id := a.apiDefaultAccountID(); id != "" {
							paperChoice(t, k, "run-account-default-"+run.Key, lang.F("API 默认账户（%s）", a.autoAccountLabelForID(id)), strings.TrimSpace(run.EditDraft.AccountID) == id, false).OnClick(func() {
								run.EditDraft.AccountID, run.AccountMenu = id, false
								a.publishUI()
							})
						}
						for _, p := range a.realAccountProfiles() {
							id := trading.ProfileID(p)
							paperChoice(t, k, "run-account-"+run.Key+"-"+id, tradingProfileLabel(p), run.EditDraft.AccountID == id, false).OnClick(func() {
								run.EditDraft.AccountID, run.AccountMenu = id, false
								a.publishUI()
							})
						}
					})
				})
		})
		field("方式", func() {
			modes := []tradeOption{{"percent", lang.T("百分比")}, {"fixed", lang.T("固定数量")}}
			ui.Dynamic(func() {
				tradeSegments(t, k, "run-size-"+run.Key, modes, modeValue.Get(), false, func(m string) {
					run.EditDraft.SizeMode = m
					a.publishUI()
				})
			})
		})
		ui.Dynamic(func() {
			if modeValue.Get() == "fixed" {
				field("数量", func() {
					sig_run_EditDraft_Amount := ui.NewSignal(run.EditDraft.Amount)
					ui.TextInput(sig_run_EditDraft_Amount).OnChange(func() { run.EditDraft.Amount = sig_run_EditDraft_Amount.Peek() }).Style(mygostyle.Grow(1)).Style(mygostyle.MinWidth(0)).Style(mygostyle.Height(32)).Style(mygostyle.FontSize(13)).Style(mygostyle.Background(k.field)).Key("run-amount-" + run.Key).Label(lang.T("数量"))
				})
				return
			}
			field("仓位", func() {
				var opts []tradeOption
				for _, p := range realSizes {
					id := sizeText(p)
					opts = append(opts, tradeOption{id, id})
				}
				pctValue := modelValue(a, func() string {
					for _, p := range realSizes {
						if autoAbs(run.EditDraft.SizePct-p) < 1e-9 {
							return sizeText(p)
						}
					}
					return ""
				})
				ui.Dynamic(func() {
					tradeSegments(t, k, "run-pct-"+run.Key, opts, pctValue.Get(), false, func(picked string) {
						for _, p := range realSizes {
							if sizeText(p) == picked {
								run.EditDraft.SizePct = p
							}
						}
						a.publishUI()
					})
				})
			})
		})
		field("止损", func() {
			sig_run_EditDraft_SL := ui.NewSignal(run.EditDraft.SL)
			ui.TextInput(sig_run_EditDraft_SL).OnChange(func() { run.EditDraft.SL = sig_run_EditDraft_SL.Peek() }).Style(mygostyle.Grow(1)).Style(mygostyle.MinWidth(0)).Style(mygostyle.Height(32)).Style(mygostyle.FontSize(13)).Style(mygostyle.Background(k.field)).Key("run-sl-" + run.Key).Label(lang.T("止损"))
		})
		field("止盈", func() {
			sig_run_EditDraft_TP := ui.NewSignal(run.EditDraft.TP)
			ui.TextInput(sig_run_EditDraft_TP).OnChange(func() { run.EditDraft.TP = sig_run_EditDraft_TP.Peek() }).Style(mygostyle.Grow(1)).Style(mygostyle.MinWidth(0)).Style(mygostyle.Height(32)).Style(mygostyle.FontSize(13)).Style(mygostyle.Background(k.field)).Key("run-tp-" + run.Key).Label(lang.T("止盈"))
		})
		field("开仓上限", func() {
			sig_run_EditMax := ui.NewSignal(run.EditMax)
			ui.TextInput(sig_run_EditMax).OnChange(func() { run.EditMax = sig_run_EditMax.Peek() }).Style(mygostyle.Width(96)).Style(mygostyle.Height(32)).Style(mygostyle.FontSize(13)).Style(mygostyle.FontFeatures("tnum")).Style(mygostyle.Background(k.field)).Key("run-max-" + run.Key).Label(lang.T("开仓上限（平仓不计）"))
		})
		rule := func() {
			ui.Box().Style(mygostyle.Width(mygostyle.Fill)).Style(mygostyle.Height(1)).Style(mygostyle.Margin(4, 0)).Style(mygostyle.Background(k.line))
		}
		rule()
		ui.Text(lang.T("通知与信号警报（重新启动后生效）")).Style(mygostyle.FontSize(12)).Style(mygostyle.FontWeight(600)).Style(mygostyle.TextColor(t.Text))
		ui.Text(lang.T("独立设置本策略的成交通知与信号警报；信号警报开启时始终推送，不受策略运行状态影响。")).Style(mygostyle.FontSize(10.5)).Style(mygostyle.TextColor(t.TextMuted))
		field("成交通知", func() {
			sig_run_EditDraft_NotifyOn := ui.NewSignal(run.EditDraft.NotifyOn)
			ui.Checkbox(sig_run_EditDraft_NotifyOn, lang.T("桌面通知")).OnChange(func() { run.EditDraft.NotifyOn = sig_run_EditDraft_NotifyOn.Peek() }).Key("run-notify-" + run.Key).Style(mygostyle.Shrink(0))
			sig_run_EditDraft_NotifyWebhook := ui.NewSignal(run.EditDraft.NotifyWebhook)
			ui.TextInput(sig_run_EditDraft_NotifyWebhook).Placeholder("https://").OnChange(func() { run.EditDraft.NotifyWebhook = sig_run_EditDraft_NotifyWebhook.Peek() }).Style(mygostyle.Grow(1)).Style(mygostyle.MinWidth(0)).Style(mygostyle.Height(32)).Style(mygostyle.FontSize(12)).Style(mygostyle.Background(k.field)).Key("run-notify-webhook-" + run.Key).Label(lang.T("通知 Webhook"))
		})
		field("信号警报", func() {
			sig_run_EditDraft_SignalHook := ui.NewSignal(run.EditDraft.SignalHook)
			ui.Checkbox(sig_run_EditDraft_SignalHook, lang.T("启用")).OnChange(func() { run.EditDraft.SignalHook = sig_run_EditDraft_SignalHook.Peek() }).Key("run-signal-hook-" + run.Key).Style(mygostyle.Shrink(0))
			sig_run_EditDraft_SignalWebhook := ui.NewSignal(run.EditDraft.SignalWebhook)
			ui.TextInput(sig_run_EditDraft_SignalWebhook).Placeholder("https://").OnChange(func() { run.EditDraft.SignalWebhook = sig_run_EditDraft_SignalWebhook.Peek() }).Style(mygostyle.Grow(1)).Style(mygostyle.MinWidth(0)).Style(mygostyle.Height(32)).Style(mygostyle.FontSize(12)).Style(mygostyle.Background(k.field)).Key("run-signal-webhook-" + run.Key).Label(lang.T("警报地址"))
		})
		field("警报内容", func() {
			sig_run_EditDraft_SignalMessage := ui.NewSignal(run.EditDraft.SignalMessage)
			ui.TextArea(sig_run_EditDraft_SignalMessage).Placeholder(defaultSignalMessage).OnChange(func() { run.EditDraft.SignalMessage = sig_run_EditDraft_SignalMessage.Peek() }).Style(mygostyle.Grow(1)).Style(mygostyle.MinWidth(0)).Style(mygostyle.Height(72)).Style(mygostyle.FontSize(11)).Style(mygostyle.Background(k.field)).Key("run-signal-message-" + run.Key).Label(lang.T("信号消息模板"))
		})
		ui.Row().Style(mygostyle.Width(mygostyle.Fill)).Style(mygostyle.Gap(8)).Style(mygostyle.Align(mygostyle.Center)).Children(func() {
			sig_run_EditDraft_AllowShort := ui.NewSignal(run.EditDraft.AllowShort)
			ui.Checkbox(sig_run_EditDraft_AllowShort, lang.T("允许做空")).OnChange(func() { run.EditDraft.AllowShort = sig_run_EditDraft_AllowShort.Peek() }).Key("run-short-" + run.Key).Style(mygostyle.Shrink(0))
			ui.PrimaryButton(lang.T("保存")).Key("run-save-" + run.Key).OnClick(func() {
				if n, err := strconv.Atoi(strings.TrimSpace(run.EditMax)); err == nil && n >= 0 {
					run.EditDraft.MaxOrders = n
				} else {
					run.EditDraft.MaxOrders = 0
				}
				saved := run.EditDraft
				saved.AccountID = strings.TrimSpace(saved.AccountID)
				if saved.AccountID == "" {
					saved.AccountID = a.apiDefaultAccountID()
				}
				probe := *run
				probe.AccountID, probe.Edit = saved.AccountID, &saved
				if cfg, err := a.runCfg(&probe); err != nil {
					run.LastMessage = err.Error()
					a.publishUI()
				} else {
					probe.Cfg = cfg // compare the new account, not the frozen old one
					if clash := a.conflictingAutoRun(&probe, run); clash != nil {
						// The account is now part of a run's identity: refuse a
						// switch that would put two live runs on one position.
						run.LastMessage = lang.F("账户 %s 的品种 %s 已有运行中的策略，请选择其他账户或先停止", tradingProfileLabel(cfg.Account), run.Symbol)
						a.publishUI()
					} else {
						run.AccountID = saved.AccountID
						run.Key = autoRunKeyForAccount(run.IndID, run.Symbol, run.Interval, saved.AccountID)
						run.Edit, run.EditOpen, run.AccountMenu = &saved, false, false
						a.publishUI()
						a.post(func() {
							a.save()
							a.notify(lang.T("策略设置已保存，重新启动后生效"), "")
						})
					}
				}
			})
			ui.Button(lang.T("取消")).Key("run-cancel-" + run.Key).OnClick(func() {
				run.EditOpen, run.AccountMenu = false, false
				a.publishUI()
			})
		})
	})
}

// autoJournalWarning surfaces an order-journal write failure in the manager
// and records tab. Rows stay in memory and are written on the next append,
// but the user must be told that persistence is currently broken.
func (a *application) autoJournalWarning(t *ui.Theme, k palette) {
	a.loadAutoOrders()
	if a.autoArchiveErr != "" {
		ui.Row().Key("auto-archive-warning").Style(mygostyle.Width(mygostyle.Fill)).Style(mygostyle.Padding(7, 9)).Style(mygostyle.Margin(0, 0, 6, 0)).
			Style(mygostyle.Background(k.down.Alpha(0.12))).Style(mygostyle.Radius(6)).Children(func() {
			ui.Text(a.autoArchiveErr).Style(mygostyle.FontSize(11)).Style(mygostyle.TextColor(k.downInk))
		})
	}
	if a.autoOrdersErr == "" {
		return
	}
	ui.Row().Key("auto-journal-warning").Style(mygostyle.Width(mygostyle.Fill)).Style(mygostyle.Padding(7, 9)).Style(mygostyle.Margin(0, 0, 6, 0)).Style(mygostyle.Background(k.down.Alpha(0.12))).Style(mygostyle.Radius(6)).Children(func() {
		ui.Text(lang.F("交易记录写入失败：%s；本次信号已暂存内存，写入恢复后会自动补齐。", a.autoOrdersErr)).Style(mygostyle.FontSize(11)).Style(mygostyle.TextColor(k.downInk))
	})
}

func (a *application) autoManagerView(t *ui.Theme, k palette) {
	a.loadAutoOrders()
	// Same page rhythm as the Settings tab: a thin rule above each heading,
	// a section title, then a note under it.
	rule := func() {
		ui.Box().Style(mygostyle.Width(mygostyle.Fill)).Style(mygostyle.Height(1)).Style(mygostyle.Margin(4, 0)).Style(mygostyle.Background(k.line))
	}
	heading := func(title, count string, extra func()) {
		rule()
		ui.Row().Style(mygostyle.Width(mygostyle.Fill)).Style(mygostyle.Align(mygostyle.Center)).Style(mygostyle.Gap(8)).Style(mygostyle.Padding(0, 0, 6, 0)).Children(func() {
			ui.Text(lang.T(title)).Style(mygostyle.FontSize(13)).Style(mygostyle.FontWeight(600)).Style(mygostyle.TextColor(t.Text)).Style(mygostyle.Grow(1))
			ui.Text(count).Style(mygostyle.FontSize(11.5)).Style(mygostyle.TextColor(t.TextMuted))
			if extra != nil {
				extra()
			}
		})
	}
	ui.Column().Style(mygostyle.Width(mygostyle.Fill)).Style(mygostyle.Padding(0, 28, 24, 16)).Children(func() {
		// --- Running strategies ---
		// Retained mode only rebuilds a subtree when a signal it read changes.
		// The stamp covers the rows and the fields they show, so a new run,
		// a saved account switch, or a start/stop all repaint the list.
		runsValue := modelValue(a, func() string { return a.autoRunsViewStamp() })
		heading("运行中的策略", "", func() {
			ui.Text(modelValue(a, func() string { return lang.F("%d 个", len(a.runningAutoRuns())) })).Style(mygostyle.FontSize(11.5)).Style(mygostyle.TextColor(t.TextMuted))
		})
		sectionNote(t, "每个策略独立启停，使用各自启动时的仓位、止盈止损与账户；不同账户可运行相同品种，同一账户同一品种只能有一个运行。")
		a.autoJournalWarning(t, k)

		ui.Dynamic(func() {
			runsValue.Get()
			rows := a.allAutoRuns()
			if len(rows) == 0 {
				ui.Text(lang.T("暂无运行记录。在「设置」页选择策略并启动后，会显示在这里。")).Style(mygostyle.FontSize(12)).Style(mygostyle.TextColor(t.TextMuted)).Style(mygostyle.Padding(8, 0, 4, 0))
			}
			for _, run := range rows {
				run := run
				// Read counts and last activity from the persisted order log, the
				// same source as the records tab. Session counters on the run are
				// reset on arm/restart and would otherwise show stale 0 笔 here.
				logOrders, logAt, logMsg := a.autoRunActivity(run)
				ui.Column().Style(mygostyle.Width(mygostyle.Fill)).Style(mygostyle.Gap(0)).Children(func() {
					ui.Row().Key("auto-run-" + run.Key).Style(mygostyle.Width(mygostyle.Fill)).Style(mygostyle.MinHeight(44)).Style(mygostyle.Padding(6, 8)).Style(mygostyle.Gap(8)).Style(mygostyle.Align(mygostyle.Center)).Style(mygostyle.Background(k.field)).Style(mygostyle.Radius(6)).Children(func() {
						ui.Column().Style(mygostyle.Grow(1)).Style(mygostyle.MinWidth(0)).Style(mygostyle.Gap(2)).Children(func() {
							ui.Text(nonEmpty(run.Strategy, run.Symbol, run.Interval)).Style(mygostyle.FontSize(12.5)).Style(mygostyle.SingleLine(true))
							ink := t.TextMuted
							if run.On {
								ink = k.up
							}
							status := a.autoRunStatus(run)
							if run.On && run.Error == "" && run.Wait == "" && logMsg != "" {
								status = logMsg
							}
							shownOrders, shownAt := run.Orders, run.LastAt
							if logOrders > 0 {
								shownOrders, shownAt = logOrders, logAt
							}
							shortStatus := lang.F("%s · %s · %s · %s", status, a.autoAccountShortLabelForID(run.AccountID),
								lang.F("%d 笔", shownOrders), runTimeText(shownAt))
							fullStatus := lang.F("%s · %s · %s · %s", status, a.autoAccountLabelForID(run.AccountID),
								lang.F("%d 笔", shownOrders), runTimeText(shownAt))
							ui.Text(shortStatus).Style(mygostyle.FontSize(10.5)).Style(mygostyle.TextColor(ink)).Style(mygostyle.SingleLine(true)).Tooltip(fullStatus)
						})
						ui.Button(lang.T("编辑")).Key("auto-run-edit-" + run.Key).OnClick(func() {
							a.post(func() {
								if run.On {
									a.stopRun(run)
								}
								run.EditDraft = a.autoSettingsFor(run)
								run.EditMax = strconv.Itoa(run.EditDraft.MaxOrders)
								run.EditOpen, run.AccountMenu = true, false
							})
						})
						ui.Show(modelValue(a, func() bool { return run.On }), func() {
							ui.Button(lang.T("停止")).Key("auto-run-stop-" + run.Key).OnClick(func() {
								a.post(func() { a.stopRun(run) })
							})
						})
						ui.Show(modelValue(a, func() bool { return !run.On }), func() {
							ui.PrimaryButton(lang.T("启动")).Key("auto-run-start-" + run.Key).OnClick(func() {
								a.post(func() { a.startRun(run) })
							})
							ui.Button(lang.T("删除")).Key("auto-run-delete-" + run.Key).OnClick(func() {
								a.post(func() { a.deleteAutoRun(run) })
							})
						})
					})
					editValue := modelValue(a, func() bool { return run.EditOpen })
					ui.Dynamic(func() {
						if editValue.Get() {
							a.autoRunEditor(t, k, run)
						}
					})
				})
			}
		})

		// --- Add a strategy from any chart: accounts on the left, their
		// strategies on the right, mirroring the exchange API account layout.
		heading("添加策略", "", nil)
		sectionNote(t, "左侧选择 API 账户，右侧为该账户可添加的策略；不同账户可添加相同品种，同一账户同一品种只会有一个运行。")
		accountValue := modelValue(a, func() string { return a.autoAddAccountID })
		ivValue := modelValue(a, func() string { return a.autoAddInterval })
		ui.Dynamic(func() {
			accountValue.Get()
			ivValue.Get()
			// A newly added run removes its candidate from this list; the same
			// stamp that rebuilds the run rows must rebuild this pane too.
			runsValue.Get()
			candidates := a.autoCandidates()
			accounts := a.autoCandidateAccounts()
			selected := strings.TrimSpace(a.autoAddAccountID)
			valid := false
			for _, id := range accounts {
				if id == selected {
					valid = true
					break
				}
			}
			if !valid {
				selected = a.apiDefaultAccountID()
				for _, id := range accounts {
					if id == selected {
						valid = true
						break
					}
				}
				if !valid && len(accounts) > 0 {
					selected = accounts[0]
				}
				a.autoAddAccountID = selected
			}
			// Period chips follow the bars this account actually has, in chart
			// time order. A filter left over from another account resets.
			accountIntervals := []string{}
			seenInterval := map[string]bool{}
			for _, cand := range candidates {
				if cand.AccountID != selected || strings.TrimSpace(cand.Interval) == "" || seenInterval[cand.Interval] {
					continue
				}
				seenInterval[cand.Interval] = true
				accountIntervals = append(accountIntervals, cand.Interval)
			}
			ivOrder := func(key string) int64 {
				if iv, ok := intervalOf(key); ok {
					return iv.ms
				}
				return math.MaxInt64
			}
			sort.Slice(accountIntervals, func(i, j int) bool {
				li, lj := ivOrder(accountIntervals[i]), ivOrder(accountIntervals[j])
				if li != lj {
					return li < lj
				}
				return accountIntervals[i] < accountIntervals[j]
			})
			if a.autoAddInterval != "" && !seenInterval[a.autoAddInterval] {
				a.autoAddInterval = ""
			}
			matchCount := 0
			for _, cand := range candidates {
				if cand.AccountID == selected && (a.autoAddInterval == "" || cand.Interval == a.autoAddInterval) {
					matchCount++
				}
			}
			ui.Row().Key("auto-add-layout").Style(mygostyle.Width(mygostyle.Fill)).Style(mygostyle.Gap(20)).Style(mygostyle.Align(mygostyle.Start)).Style(mygostyle.Padding(4, 0, 0, 0)).Children(func() {
				ui.Column().Style(mygostyle.Width(236)).Style(mygostyle.Shrink(0)).Style(mygostyle.Gap(6)).Children(func() {
					ui.Text(lang.T("选择 API 账户")).Style(mygostyle.FontSize(12)).Style(mygostyle.FontWeight(600)).Style(mygostyle.TextColor(t.Text))
					if len(accounts) == 0 {
						ui.Text(lang.T("还没有 API 账户。先在交易所 API 页面添加。")).Style(mygostyle.FontSize(11.5)).Style(mygostyle.TextColor(t.TextMuted)).Style(mygostyle.Padding(8))
					}
					for _, id := range accounts {
						id := id
						profile, err := a.autoAccountByID(id)
						if err != nil {
							continue
						}
						full := tradingProfileLabel(profile)
						// Same card rhythm as the exchange API account list: a
						// bordered row, the account name, and what it trades.
						row := ui.ButtonBase().Key("auto-add-account-"+id).Style(mygostyle.Direction(mygostyle.Vertical), mygostyle.Width(mygostyle.Fill), mygostyle.Padding(8, 10), mygostyle.Gap(2), mygostyle.Radius(6), mygostyle.Cursor(mygostyle.CursorPointer)).Label(full)
						switch {
						case id == selected:
							row.Style(mygostyle.Background(k.chosen), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.accent.Alpha(0.5)))
						default:
							row.Style(mygostyle.Hover(mygostyle.Background(k.hover)), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line))
						}
						row.OnClick(func() {
							a.autoAddAccountID = id
							a.publishUI()
						})
						row.Children(func() {
							ui.Row().Style(mygostyle.Width(mygostyle.Fill)).Style(mygostyle.Gap(6)).Style(mygostyle.Align(mygostyle.Center)).Children(func() {
								ink := t.Text
								if id == selected {
									ink = k.accent
								}
								ui.Text(tradingAccountName(profile)).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600), mygostyle.TextColor(ink), mygostyle.SingleLine(true), mygostyle.Grow(1), mygostyle.MinWidth(0))
								if id == a.apiDefaultAccountID() {
									ui.Text(lang.T("默认")).Style(mygostyle.FontSize(10), mygostyle.FontWeight(600), mygostyle.TextColor(k.accent), mygostyle.Background(k.accent.Alpha(0.12)), mygostyle.Padding(2, 6), mygostyle.Radius(4), mygostyle.NoShrink(true))
								}
							})
							ui.Text(brokerName(profile.Exchange)+" · "+tradingAccountKind(profile)).Style(mygostyle.AlignSelf(mygostyle.Start), mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
						})
					}
				})
				ui.Box().Style(mygostyle.Width(1)).Style(mygostyle.AlignSelf(mygostyle.Stretch)).Style(mygostyle.Background(k.line)).Style(mygostyle.Shrink(0))
				if a.autoAddInterval != "" && !seenInterval[a.autoAddInterval] {
					a.autoAddInterval = ""
				}
				count := 0
				for _, cand := range candidates {
					if cand.AccountID == selected && (a.autoAddInterval == "" || cand.Interval == a.autoAddInterval) {
						count++
					}
				}
				ui.Column().Style(mygostyle.Grow(1)).Style(mygostyle.MinWidth(0)).Style(mygostyle.Gap(6)).Children(func() {
					ui.Text(lang.F("%s · 可添加策略（%d）", a.autoAccountLabelForID(selected), count)).Style(mygostyle.FontSize(12)).Style(mygostyle.FontWeight(600)).Style(mygostyle.TextColor(t.Text)).Style(mygostyle.SingleLine(true)).Style(mygostyle.MinWidth(0))
					ui.Row().Key("auto-add-interval-filter").Style(mygostyle.Width(mygostyle.Fill)).Style(mygostyle.Gap(4)).Style(mygostyle.Align(mygostyle.Center)).Style(mygostyle.Padding(0, 0, 2, 0)).Children(func() {
						ui.Text(lang.T("周期筛选")).Style(mygostyle.FontSize(11)).Style(mygostyle.TextColor(t.TextMuted)).Style(mygostyle.Shrink(0))
						keys := append([]string{""}, accountIntervals...)
						for _, key := range keys {
							key := key
							label := lang.T("全部")
							if key != "" {
								label = key
								if iv, ok := intervalOf(key); ok {
									label = iv.name()
								}
							}
							chosen := strings.TrimSpace(a.autoAddInterval) == key
							chip := ui.ButtonBase().Key("auto-add-iv-"+key).Style(mygostyle.Height(24), mygostyle.PaddingX(7), mygostyle.Radius(4), mygostyle.Cursor(mygostyle.CursorPointer)).Label(lang.F("周期筛选 %s", label))
							ink := t.Text
							switch {
							case chosen:
								chip.Style(mygostyle.Background(k.chosen))
								ink = k.accent
							default:
								chip.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
							}
							chip.Children(func() {
								ui.Text(label).Style(mygostyle.FontSize(11)).Style(mygostyle.TextColor(ink)).Style(mygostyle.SingleLine(true))
							})
							chip.OnClick(func() { a.autoAddInterval = key; a.publishUI() })
						}
					})
					shown := 0
					for _, cand := range candidates {
						if cand.AccountID != selected || (a.autoAddInterval != "" && cand.Interval != a.autoAddInterval) {
							continue
						}
						shown++
						cand := cand
						ui.Row().Key("auto-cand-" + cand.Key).Style(mygostyle.Width(mygostyle.Fill)).Style(mygostyle.MinHeight(44)).Style(mygostyle.Padding(6, 8)).Style(mygostyle.Gap(8)).Style(mygostyle.Align(mygostyle.Center)).Style(mygostyle.Background(k.field)).Style(mygostyle.Radius(6)).Children(func() {
							ui.Column().Style(mygostyle.Grow(1)).Style(mygostyle.MinWidth(0)).Style(mygostyle.Gap(1)).Children(func() {
								ui.Text(nonEmpty(cand.Strategy, cand.Symbol, cand.Interval)).Style(mygostyle.FontSize(12)).Style(mygostyle.SingleLine(true))
								native := ""
								if id, err := a.autoIdentityFor(&cand); err == nil {
									native = id.Symbol
								}
								line := lang.F("%s · %s · %s", native, cand.Symbol, cand.Interval)
								ui.Text(line).Style(mygostyle.FontSize(10.5)).Style(mygostyle.TextColor(t.TextMuted)).Style(mygostyle.SingleLine(true)).Tooltip(line)
							})
							ui.PrimaryButton(lang.T("添加")).Key("auto-cand-add-" + cand.Key).OnClick(func() {
								a.post(func() {
									a.addCandidate(cand)
									// The new run is listed at the top of the manager; jump the
									// dialog body back up so it is visible right away.
									a.autoScrollTop = true
								})
							})
						})
					}
					if shown == 0 {
						if a.autoAddInterval != "" {
							ui.Text(lang.T("该周期暂无可添加策略，点「全部」查看其他周期。")).Style(mygostyle.FontSize(11.5)).Style(mygostyle.TextColor(t.TextMuted)).Style(mygostyle.Padding(8))
						} else {
							ui.Text(lang.T("该账户在当前图表中没有可添加的策略。")).Style(mygostyle.FontSize(11.5)).Style(mygostyle.TextColor(t.TextMuted)).Style(mygostyle.Padding(8))
						}
					}
				})
			})
		})
	})
}

// autoOrderSymbolMinWidth is a modest floor for the symbol/strategy column so
// it keeps enough room for a clipped name even in a narrow window. The 620px
// dialog gives the grow column more than this; hiding the fee column is what
// widened it, so the floor stays small enough not to overflow the dialog.
const autoOrderSymbolMinWidth = 120

// autoOrdersView is the "自动交易记录" tab: every mirrored strategy order in a
// table with a CSV export, independent of the run manager. The archive picker
// swaps the table's rows, so the page needs a signal to rebuild its snapshot.
func (a *application) autoOrdersView(t *ui.Theme, k palette) {
	archiveValue := modelValue(a, func() string {
		rows := a.autoOrders
		if a.autoArchiveDate != "" {
			rows = a.autoArchiveOrders
		}
		if len(rows) == 0 {
			return a.autoArchiveDate + "|0"
		}
		return a.autoArchiveDate + "|" + strconv.Itoa(len(rows)) + "|" + rows[0].Key + "|" + rows[0].Time
	})
	ui.Dynamic(func() {
		archiveValue.Get()
		a.buildAutoOrdersView(t, k)
	})
}

func (a *application) buildAutoOrdersView(t *ui.Theme, k palette) {
	a.loadAutoOrders()
	rows := a.autoOrders
	if a.autoArchiveDate != "" {
		if a.autoArchiveOrders == nil {
			loaded, err := a.loadAutoArchive(a.autoArchiveDate)
			if err != nil {
				a.autoArchiveErr = lang.F("历史存档读取失败：%s", err)
			} else {
				a.autoArchiveOrders, a.autoArchiveErr = loaded, ""
			}
		}
		rows = a.autoArchiveOrders
	}
	cumulative := autoOrderCumulativePnL(rows)
	rule := func() {
		ui.Box().Style(mygostyle.Width(mygostyle.Fill)).Style(mygostyle.Height(1)).Style(mygostyle.Margin(4, 0)).Style(mygostyle.Background(k.line))
	}
	heading := func(title, count string, extra func()) {
		rule()
		ui.Row().Style(mygostyle.Width(mygostyle.Fill)).Style(mygostyle.Align(mygostyle.Center)).Style(mygostyle.Gap(8)).Style(mygostyle.Padding(0, 0, 6, 0)).Children(func() {
			ui.Text(lang.T(title)).Style(mygostyle.FontSize(13)).Style(mygostyle.FontWeight(600)).Style(mygostyle.TextColor(t.Text)).Style(mygostyle.Grow(1))
			ui.Text(count).Style(mygostyle.FontSize(11.5)).Style(mygostyle.TextColor(t.TextMuted))
			if extra != nil {
				extra()
			}
		})
	}
	ui.Column().Style(mygostyle.Width(mygostyle.Fill)).Style(mygostyle.Padding(0, 28, 24, 16)).Children(func() {
		// --- Order records ---
		title := "策略自动交易订单记录"
		if a.autoArchiveDate != "" {
			title = lang.F("%s 存档", a.autoArchiveDate)
		}
		heading(title, lang.F("%d 条", len(rows)), func() {
			ui.Button(lang.T("导出 CSV")).Key("auto-order-export").Style(mygostyle.FontSize(11)).Label(lang.T("把当前显示的订单记录导出为 CSV 文件")).OnClick(func() {
				a.post(func() { a.exportAutoOrdersCSV(rows) })
			})
		})
		if dates := a.autoArchiveDates(); len(dates) > 0 {
			ui.Row().Key("auto-archive-picker").Style(mygostyle.Width(mygostyle.Fill)).Style(mygostyle.Gap(6)).Style(mygostyle.Align(mygostyle.Center)).Style(mygostyle.Padding(0, 0, 6, 0)).Children(func() {
				ui.Text(lang.T("历史存档")).Style(mygostyle.FontSize(11)).Style(mygostyle.TextColor(t.TextMuted)).Style(mygostyle.Shrink(0))
				ui.Button(lang.T("最近记录")).Key("auto-archive-current").Style(mygostyle.FontSize(11)).OnClick(func() {
					a.autoArchiveDate, a.autoArchiveOrders = "", nil
					a.publishUI()
				})
				for i, d := range dates {
					if i >= 8 {
						break
					}
					d := d
					label := d
					if len(label) >= 5 {
						label = label[5:]
					}
					ui.Button(label).Key("auto-archive-" + d).Style(mygostyle.FontSize(11)).Label(d).OnClick(func() {
						a.autoArchiveDate, a.autoArchiveOrders = d, nil
						a.publishUI()
					})
				}
			})
		}
		sectionNote(t, lang.F("仅记录策略自动镜像的订单，按时间倒序；重启程序后仍保留。超过 %d 条时，较早的整日记录自动存入历史存档。", autoOrdersArchiveLimit))
		a.autoJournalWarning(t, k)
		if len(rows) == 0 {
			ui.Text(lang.T("暂无自动交易订单。")).Style(mygostyle.FontSize(12)).Style(mygostyle.TextColor(t.TextMuted)).Style(mygostyle.Padding(6, 0, 4, 0))
		} else {
			// Table header, aligned with the data rows below.
			ui.Row().Style(mygostyle.Width(mygostyle.Fill)).Style(mygostyle.Height(26)).Style(mygostyle.Gap(6)).Style(mygostyle.Align(mygostyle.Center)).Style(mygostyle.BorderWidth(0, 0, 1, 0)).Style(mygostyle.BorderColor(k.line)).Children(func() {
				ui.Text(lang.T("时间")).Style(mygostyle.FontSize(11)).Style(mygostyle.TextColor(t.TextMuted)).Style(mygostyle.Width(92)).Style(mygostyle.Shrink(0)).Style(mygostyle.SingleLine(true))
				ui.Text(lang.T("标的 / 策略")).Style(mygostyle.FontSize(11)).Style(mygostyle.TextColor(t.TextMuted)).Style(mygostyle.Grow(1)).Style(mygostyle.MinWidth(autoOrderSymbolMinWidth)).Style(mygostyle.SingleLine(true))
				ui.Text(lang.T("方向")).Style(mygostyle.FontSize(11)).Style(mygostyle.TextColor(t.TextMuted)).Style(mygostyle.Width(46)).Style(mygostyle.Shrink(0)).Style(mygostyle.SingleLine(true))
				ui.Text(lang.T("数量")).Style(mygostyle.FontSize(11)).Style(mygostyle.TextColor(t.TextMuted)).Style(mygostyle.Width(62)).Style(mygostyle.Shrink(0)).Style(mygostyle.TextAlign(mygostyle.End)).Style(mygostyle.SingleLine(true))
				ui.Text(lang.T("价格")).Style(mygostyle.FontSize(11)).Style(mygostyle.TextColor(t.TextMuted)).Style(mygostyle.Width(66)).Style(mygostyle.Shrink(0)).Style(mygostyle.TextAlign(mygostyle.End)).Style(mygostyle.SingleLine(true))
				ui.Text(lang.T("估算盈亏")).Style(mygostyle.FontSize(11)).Style(mygostyle.TextColor(t.TextMuted)).Style(mygostyle.Width(72)).Style(mygostyle.Shrink(0)).Style(mygostyle.TextAlign(mygostyle.End)).Style(mygostyle.SingleLine(true))
				ui.Text(lang.T("累计盈亏")).Style(mygostyle.FontSize(11)).Style(mygostyle.TextColor(t.TextMuted)).Style(mygostyle.Width(78)).Style(mygostyle.Shrink(0)).Style(mygostyle.TextAlign(mygostyle.End)).Style(mygostyle.SingleLine(true))
			})
			ui.Column().Style(mygostyle.Width(mygostyle.Fill)).Style(mygostyle.Padding(2, 0, 6, 0)).Children(func() {
				for i, o := range rows {
					if i >= 100 {
						break
					}
					o := o
					sideText, sideTint, sideInk := o.Action, k.field, t.Text
					if strings.Contains(o.Action, lang.T("买入")) {
						sideTint, sideInk = k.up.Alpha(0.16), k.upInk
					} else if strings.Contains(o.Action, lang.T("平仓")) || strings.Contains(o.Action, lang.T("卖出")) {
						sideTint, sideInk = k.down.Alpha(0.16), k.downInk
					}
					ui.Row().Key("auto-order-" + strconv.Itoa(i)).Style(mygostyle.Width(mygostyle.Fill)).Style(mygostyle.MinHeight(64)).Style(mygostyle.Gap(6)).Style(mygostyle.Align(mygostyle.Center)).Style(mygostyle.BorderWidth(0, 0, 1, 0)).Style(mygostyle.BorderColor(k.line.Alpha(0.5))).Children(func() {
						ui.Text(autoOrderTime(o.Time)).Style(mygostyle.FontSize(10.5)).Style(mygostyle.FontFeatures("tnum")).Style(mygostyle.TextColor(t.TextMuted)).Style(mygostyle.Width(92)).Style(mygostyle.Shrink(0)).Style(mygostyle.SingleLine(true))
						// Every line in this column is single-line and can be clipped,
						// so build their full text once and hover to show it all.
						tipLines := []string{o.Symbol + " · " + o.Interval}
						sub := o.Strategy
						if o.Signal != "" {
							sub += " · " + o.Signal
						}
						if o.Account != "" {
							sub += " · " + o.Account
						}
						tipLines = append(tipLines, sub)
						var statusText, statusLabel string
						var statusInk mygostyle.Color
						if o.Status != "" {
							statusLabel, statusInk = lang.T("失败原因：%s"), k.down
							if isAutoPendingStatus(o.Status) {
								statusLabel, statusInk = lang.T("状态：%s"), t.TextMuted
							}
							statusText = lang.F(statusLabel, o.Status)
							tipLines = append(tipLines, statusText)
						}
						var paramsText, basisText string
						if o.Params != "" {
							paramsText = lang.F("参数：%s", o.Params)
							tipLines = append(tipLines, paramsText)
						}
						if o.SizeBasis != "" {
							basisText = lang.F("数量依据：%s", o.SizeBasis)
							tipLines = append(tipLines, basisText)
						}
						var hookText, hookPayload string
						var hookInk mygostyle.Color
						h := a.findAutoHook(o.HookID)
						if !o.HookOn {
							hookText = o.HookState
							if hookText == "" {
								hookText = lang.T("Webhook 未启用")
							}
							hookInk = t.TextMuted
							tipLines = append(tipLines, hookText)
						} else if h == nil {
							hookText, hookInk = lang.T("Webhook 未推送"), t.TextMuted
							tipLines = append(tipLines, hookText)
						} else {
							hookText, hookInk = lang.T("Webhook 已推送"), k.up
							if !h.Done {
								hookText, hookInk = lang.T("Webhook 推送中"), t.TextMuted
							} else if h.Status != "" {
								hookText, hookInk = lang.F("Webhook 推送失败：%s", h.Status), k.down
							}
							tipLines = append(tipLines, hookText)
							hookPayload = lang.F("推送内容：%s", shortText(h.Payload, 200))
							tipLines = append(tipLines, hookPayload)
						}
						ui.Column().Style(mygostyle.Grow(1)).Style(mygostyle.MinWidth(autoOrderSymbolMinWidth)).Style(mygostyle.Gap(1)).Tooltip(strings.Join(tipLines, "\n")).Children(func() {
							ui.Text(o.Symbol + " · " + o.Interval).Style(mygostyle.FontSize(11)).Style(mygostyle.FontFeatures("tnum")).Style(mygostyle.SingleLine(true))
							ui.Text(sub).Style(mygostyle.FontSize(9.5)).Style(mygostyle.TextColor(t.TextMuted)).Style(mygostyle.SingleLine(true))
							if statusText != "" {
								ui.Text(statusText).Style(mygostyle.FontSize(9.5)).Style(mygostyle.TextColor(statusInk)).Style(mygostyle.MinWidth(0))
							}
							if paramsText != "" {
								ui.Text(paramsText).Style(mygostyle.FontSize(9.5)).Style(mygostyle.TextColor(t.TextMuted)).Style(mygostyle.SingleLine(true))
							}
							if basisText != "" {
								ui.Text(basisText).Style(mygostyle.FontSize(9.5)).Style(mygostyle.TextColor(t.TextMuted)).Style(mygostyle.SingleLine(true))
							}
							if hookText != "" {
								ui.Text(hookText).Style(mygostyle.FontSize(9.5)).Style(mygostyle.TextColor(hookInk)).Style(mygostyle.SingleLine(true))
							}
							if hookPayload != "" {
								ui.Text(hookPayload).Style(mygostyle.FontSize(9.5)).Style(mygostyle.TextColor(t.TextMuted)).Style(mygostyle.SingleLine(true))
							}
						})
						ui.Row().Style(mygostyle.Width(46)).Style(mygostyle.Shrink(0)).Style(mygostyle.Align(mygostyle.Center)).Children(func() {
							ui.Box().Style(mygostyle.Padding(2, 4)).Style(mygostyle.Radius(4)).Style(mygostyle.Background(sideTint)).Children(func() {
								ui.Text(sideText).Style(mygostyle.FontSize(10)).Style(mygostyle.FontWeight(600)).Style(mygostyle.TextColor(sideInk)).Style(mygostyle.SingleLine(true))
							})
						})
						ui.Text(fmtFloat(o.Amount)).Style(mygostyle.FontSize(10.5)).Style(mygostyle.FontFeatures("tnum")).Style(mygostyle.Width(62)).Style(mygostyle.Shrink(0)).Style(mygostyle.TextAlign(mygostyle.End)).Style(mygostyle.SingleLine(true))
						ui.Text(fmtFloat(o.Price)).Style(mygostyle.FontSize(10.5)).Style(mygostyle.FontFeatures("tnum")).Style(mygostyle.Width(66)).Style(mygostyle.Shrink(0)).Style(mygostyle.TextAlign(mygostyle.End)).Style(mygostyle.SingleLine(true))
						if o.HasPnL {
							ui.Text(signedAmountNoUnit(o.PnL)).Style(mygostyle.FontSize(10.5)).Style(mygostyle.FontFeatures("tnum")).Style(mygostyle.FontWeight(600)).Style(mygostyle.TextColor(k.move(o.PnL))).Style(mygostyle.Width(72)).Style(mygostyle.Shrink(0)).Style(mygostyle.TextAlign(mygostyle.End)).Style(mygostyle.SingleLine(true))
						} else {
							ui.Text("").Style(mygostyle.Width(72)).Style(mygostyle.Shrink(0))
						}
						cum := cumulative[i]
						ui.Text(signedAmountNoUnit(cum)).Style(mygostyle.FontSize(10.5)).Style(mygostyle.FontFeatures("tnum")).Style(mygostyle.FontWeight(600)).Style(mygostyle.TextColor(k.move(cum))).Style(mygostyle.Width(78)).Style(mygostyle.Shrink(0)).Style(mygostyle.TextAlign(mygostyle.End)).Style(mygostyle.SingleLine(true))
					})
				}
			})
		}

		// --- Effective settings and webhook pushes, per running strategy ---
		notify := &a.set.TradeNotify
		a.loadAutoHooks()
		runs := a.allAutoRuns()
		heading("运行参数与推送状态", lang.F("%d 个运行", len(runs)), nil)
		sectionNote(t, "参数为各运行启动时的快照，互不影响；推送记录显示各策略最近一次信号警报或成交通知的实际内容与结果。")
		if len(runs) == 0 {
			ui.Text(lang.T("暂无运行中的策略。")).Style(mygostyle.FontSize(12)).Style(mygostyle.TextColor(t.TextMuted)).Style(mygostyle.Padding(6, 0, 4, 0))
		}
		for _, run := range runs {
			run := run
			ui.Column().Key("auto-info-" + run.Key).Style(mygostyle.Width(mygostyle.Fill)).Style(mygostyle.Padding(8, 10)).Style(mygostyle.Gap(3)).Style(mygostyle.Background(k.field)).Style(mygostyle.Radius(6)).Children(func() {
				ui.Text(nonEmpty(run.Strategy, run.Symbol, run.Interval)).Style(mygostyle.FontSize(12)).Style(mygostyle.FontWeight(600))
				ui.Text(lang.F("状态：%s · 运行标识：%s", a.autoRunStatus(run), run.Key)).Style(mygostyle.FontSize(10.5)).Style(mygostyle.TextColor(t.TextMuted)).Style(mygostyle.SingleLine(true))
				ui.Text(lang.F("设置参数：%s", a.autoParamsText(&run.Cfg))).Style(mygostyle.FontSize(10.5)).Style(mygostyle.TextColor(t.TextMuted)).Style(mygostyle.SingleLine(true))
				hookOn, hookURL, messageTpl := a.signalAlertSettings(run.Key, a.autoRunEntry(run), run.Symbol, run.Interval)
				hook := lang.T("未启用")
				if hookOn {
					if strings.TrimSpace(hookURL) != "" {
						hook = lang.F("已启用 · %s", strings.TrimSpace(hookURL))
					} else {
						hook = lang.T("Webhook 地址未配置")
					}
				}
				ui.Text(lang.F("信号 Webhook：%s", hook)).Style(mygostyle.FontSize(10.5)).Style(mygostyle.TextColor(t.TextMuted)).Style(mygostyle.SingleLine(true))
				message := strings.TrimSpace(messageTpl)
				if message == "" {
					message = defaultSignalMessage
				}
				ui.Text(lang.F("信号内容：%s", shortText(message, 400))).Style(mygostyle.FontSize(10)).Style(mygostyle.TextColor(t.TextMuted)).Style(mygostyle.MinWidth(0))
				desktop := lang.T("关")
				if notify.On {
					desktop = lang.T("开")
				}
				webhook := strings.TrimSpace(notify.Webhook)
				if webhook == "" {
					webhook = lang.T("未填写")
				}
				ui.Text(lang.F("成交通知：桌面 %s · Webhook %s", desktop, webhook)).Style(mygostyle.FontSize(10.5)).Style(mygostyle.TextColor(t.TextMuted)).Style(mygostyle.SingleLine(true))
				if h := a.lastAutoHook(run.Key); h != nil {
					result, ink := lang.T("已推送"), k.up
					if !h.Done {
						result, ink = lang.T("推送中"), t.TextMuted
					} else if h.Status != "" {
						result, ink = lang.F("推送失败：%s", h.Status), k.down
					}
					ui.Text(lang.F("最近推送（%s · %s）：%s", hookKindText(h.Kind), autoOrderTime(h.Time), result)).Style(mygostyle.FontSize(10.5)).Style(mygostyle.TextColor(ink)).Style(mygostyle.SingleLine(true))
					ui.Text(lang.F("推送内容：%s", shortText(h.Payload, 400))).Style(mygostyle.FontSize(10)).Style(mygostyle.TextColor(t.TextMuted)).Style(mygostyle.MinWidth(0))
				} else {
					ui.Text(lang.T("最近推送：暂无记录（未启用或还没有信号/成交）")).Style(mygostyle.FontSize(10.5)).Style(mygostyle.TextColor(t.TextMuted)).Style(mygostyle.SingleLine(true))
				}
			})
		}
	})
}

// exportAutoOrdersCSV writes every persisted strategy order to a CSV file.
// It mirrors the columns shown in the manager table and never opens a trade.
func (a *application) exportAutoOrdersCSV(rows []autoOrderLog) {
	a.loadAutoOrders()
	a.loadAutoHooks()
	if len(rows) == 0 {
		rows = a.autoOrders
	}
	if len(rows) == 0 {
		a.notify(lang.T("暂无自动交易订单。"), "")
		return
	}
	quote := a.realQuote()
	cumulative := autoOrderCumulativePnL(rows)
	var buf bytes.Buffer
	buf.WriteString("time,symbol,interval,strategy,signal,signal_key,action,side,amount,price,entry,pnl,pnl_currency,fee,cumulative_pnl,account,status,params,size_basis,hook_on,hook_state,hook_status,hook_payload\n")
	for i, o := range rows {
		pnl, currency, fee := "", "", ""
		if o.HasPnL {
			pnl = strconv.FormatFloat(o.PnL, 'f', 8, 64)
			currency = quote
			fee = strconv.FormatFloat(o.Fee, 'f', 8, 64)
		}
		hookOn, hookStatus, hookPayload := "false", "", ""
		if o.HookOn {
			hookOn, hookStatus = "true", "missing"
			if h := a.findAutoHook(o.HookID); h != nil {
				hookPayload = h.Payload
				switch {
				case !h.Done:
					hookStatus = "pending"
				case h.Status != "":
					hookStatus = h.Status
				default:
					hookStatus = "sent"
				}
			}
		}
		cumulativePnL := strconv.FormatFloat(cumulative[i], 'f', 8, 64)
		row := []string{
			o.Time, o.Symbol, o.Interval, o.Strategy, o.Signal, o.Sig, o.Action, o.Side,
			fmtFloat(o.Amount), fmtFloat(o.Price), fmtFloat(o.Entry), pnl, currency, fee, cumulativePnL, o.Account, o.Status, o.Params, o.SizeBasis,
			hookOn, o.HookState, hookStatus, hookPayload,
		}
		buf.WriteString(strings.Join(quoteCSVFields(row), ","))
		buf.WriteByte('\n')
	}
	name := "auto-orders-" + time.Now().Format("20060102-150405") + ".csv"
	switch path, err := a.saveCSV(name, buf.Bytes()); {
	case err != nil:
		a.notify(lang.F("CSV 没导出上：%s", err), "")
	case path != "":
		a.notify(lang.F("已导出 CSV：%s", path), "")
	}
}

// quoteCSVFields wraps a field in quotes when it has a comma, quote or newline.
func quoteCSVFields(fields []string) []string {
	out := make([]string, len(fields))
	for i, v := range fields {
		if strings.ContainsAny(v, ",\"\n\r") {
			out[i] = "\"" + strings.ReplaceAll(v, "\"", "\"\"") + "\""
		} else {
			out[i] = v
		}
	}
	return out
}

// allAutoRuns returns every run known this session, primary first, then the
// additional ones. The primary may share a key with a stored extra run; the
// extra is skipped then.
// autoRunsViewStamp moves whenever the manager's rows, or the identity shown
// in them, change. Retained-mode widgets keep their first render until a
// signal they read changes, so adding a run or saving a new account has to
// move this value to rebuild the list and the candidate pane.
func (a *application) autoRunsViewStamp() string {
	var b strings.Builder
	for _, run := range a.allAutoRuns() {
		b.WriteString(run.Key)
		b.WriteByte(0)
		b.WriteString(run.Strategy)
		b.WriteByte(0)
		b.WriteString(run.Symbol)
		b.WriteByte(0)
		b.WriteString(run.Interval)
		b.WriteByte(0)
		b.WriteString(run.AccountID)
		b.WriteByte(0)
		if run.On {
			b.WriteByte(1)
		} else {
			b.WriteByte(0)
		}
		if run.EditOpen {
			b.WriteByte(1)
		} else {
			b.WriteByte(0)
		}
		b.WriteByte(0)
		b.WriteString(run.LastMessage)
		b.WriteByte(0)
		b.WriteString(run.Error)
		b.WriteByte(0)
		b.WriteString(run.Wait)
		b.WriteByte(0)
		b.WriteString(strconv.Itoa(run.Orders))
		b.WriteByte(0)
		b.WriteString(runTimeText(run.LastAt))
		b.WriteByte(1)
	}
	return b.String()
}

func (a *application) allAutoRuns() []*autoTradeRuntime {
	out := []*autoTradeRuntime{}
	if a.autoTrade.Key != "" || a.autoTrade.Strategy != "" || a.autoTrade.On {
		out = append(out, &a.autoTrade)
	}
	for i := range a.autoRuns {
		r := &a.autoRuns[i]
		if r.Key == a.autoTrade.Key && a.autoTrade.Key != "" {
			continue
		}
		out = append(out, r)
	}
	return out
}

// startRun arms an existing binding without changing it. The manager lists
// saved runs, so it must never call the current-chart entry: that would retarget
// a stopped BTC run to whichever chart is active now. New instances from the
// active chart are created only by armAutoTrade / addCandidate.
func (a *application) startRun(run *autoTradeRuntime) {
	if a.armRun(run) {
		a.notify(lang.F("策略自动交易已启动：%s", nonEmpty(run.Strategy, run.Symbol)), "")
		a.save()
	}
}

// addCandidate creates a new run from a chart cell and arms it. This is a
// creation entry, so the settings dialog's uncommitted order cap is frozen into
// the new run here; restarting an existing run never reads it.
func (a *application) addCandidate(cand autoTradeRuntime) {
	if s := strings.TrimSpace(atMaxOrders); s != "" {
		if n, err := strconv.Atoi(s); err == nil && n >= 0 {
			settings := a.autoSettingsFromGlobal()
			settings.MaxOrders = n
			cand.Edit = &settings
			a.set.AutoTrade.MaxOrders = n
		}
	}
	a.registerRun(&cand)
	stored := a.findAutoRun(cand.Key)
	if stored == nil {
		return
	}
	a.startRun(stored)
}

func (a *application) stopRun(run *autoTradeRuntime) {
	if run == &a.autoTrade || (run.Key == a.autoTrade.Key && a.autoTrade.Key != "") {
		a.autoTrade.On = false
		a.autoTrade.Queue = nil
		a.autoTrade.Wait = ""
		a.autoTrade.LastMessage = lang.T("已停止")
	} else {
		run.On = false
		run.Queue = nil
		run.Wait = ""
		run.LastMessage = lang.T("已停止")
	}
	// No other armed run may use this account's snapshot any more: cancel a
	// query left in flight and drop the stale cache without touching a
	// sibling run still trading on the same account.
	a.invalidateIdleAutoAccounts()
	a.notify(lang.T("策略自动交易已停止"), "")
	a.save()
}

// deleteAutoRun removes a stopped strategy binding from the manager and from
// the saved settings. Running runs are never removable here: stop first, so a
// deletion cannot orphan an order source that is still placing trades. The
// order history is left untouched and remains visible in 自动交易记录.
func (a *application) deleteAutoRun(run *autoTradeRuntime) {
	if run == nil || run.On {
		return
	}
	if run == &a.autoTrade || (run.Key == a.autoTrade.Key && a.autoTrade.Key != "") {
		a.autoTrade = autoTradeRuntime{}
	} else {
		for i := range a.autoRuns {
			if &a.autoRuns[i] == run || (run.Key != "" && a.autoRuns[i].Key == run.Key) {
				a.autoRuns = append(a.autoRuns[:i], a.autoRuns[i+1:]...)
				break
			}
		}
	}
	a.invalidateIdleAutoAccounts()
	a.save()
	a.notify(lang.T("已删除停止的策略运行记录"), "")
}

// fmtFloat renders a log number compactly for display.
func fmtFloat(v float64) string {
	if v == 0 {
		return "0"
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// hookKindText names the two webhook sources in the log footer.
func hookKindText(kind string) string {
	if kind == "signal" {
		return lang.T("信号警报")
	}
	return lang.T("成交通知")
}

// shortText keeps a long webhook payload readable in the log footer.
func shortText(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// autoOrderTime is the compact local time shown in the order table.
func autoOrderTime(raw string) string {
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.Local().Format("01-02 15:04:05")
	}
	return raw
}
