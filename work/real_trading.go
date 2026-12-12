package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"time"

	"candle/lang"
	"candle/market"
	"candle/trading"
)

type realIdentity struct {
	Config        trading.Config
	Symbol, Chart string
}

type realAction struct {
	Kind             string
	Identity         realIdentity
	Request          trading.OrderRequest
	Position         trading.Position
	Order            trading.Order
	Old              []trading.Order
	SL, TP, SizeNote string
	Covered          map[string]string
	Auto             bool   // mirrored from a strategy signal, for the alert text
	RunID            string // stable run identity, for callbacks after an account edit
	RunKey           string
	Strategy         string
	Interval         string
	// Notify is the frozen notification settings of the run that mirrored
	// this order. Manual orders, and runs that never saved their own copy,
	// use the global settings instead.
	Notify       notifySettings
	NotifyCustom bool
	// AutoDone reports the exchange result to the run that mirrored this
	// order. It runs on the UI thread; a run only counts an order that was
	// actually submitted, and records the reason when it was not.
	AutoDone func(err error, message string)
}

type realProtectionIntent struct {
	Profile, Symbol, ClientID, OrderID, Side, PositionSide, MarginMode, Amount string
	Observed, TargetObserved                                                   string
	SL, TP, Protected, Target, SLID, TPID, State, Error                        string
	Created                                                                    time.Time
}

type realOperation struct {
	At                                  time.Time
	Profile, Symbol, Kind, IDs, Message string
}

type realJournal struct {
	Intents    []realProtectionIntent
	Operations []realOperation
}

// realStopPreset is the toolbar's entry stop/target pair for one symbol.
// It is saved in settings so returning to a chart restores what the user
// configured there instead of inheriting another market's price levels.
type realStopPreset struct {
	SL, TP string
}

// realSizePreset is the toolbar's order-size setting (mode, typed fixed
// amount and percent) for one symbol. Like the stop preset, it keeps one
// market's quantity from leaking into another chart.
type realSizePreset struct {
	SizeMode string
	Amount   string
	SizePct  float64
}

// realStopScope keys toolbar presets by venue and native symbol. It is shared
// by stop and size presets: two accounts on the same exchange and market
// share a symbol's settings, while another contract or exchange never
// borrows them.
func realStopScope(id realIdentity) string {
	if id.Symbol == "" {
		return ""
	}
	return string(id.Config.Exchange) + "|" + string(id.Config.Market) + "|" + id.Symbol
}

// rememberRealStops saves the values currently shown on the toolbar under the
// bound symbol. current() calls it before serialising settings, so a chart
// switch (which saves first) cannot strand the old symbol's levels.
func (a *application) rememberRealStops() {
	s := &a.realTrade
	key := realStopScope(s.identity)
	if key == "" {
		return
	}
	if a.set.RealStopPresets == nil {
		a.set.RealStopPresets = make(map[string]realStopPreset)
	}
	a.set.RealStopPresets[key] = realStopPreset{strings.TrimSpace(s.SL), strings.TrimSpace(s.TP)}
}

// loadRealStops parks the outgoing symbol's values, then puts the incoming
// symbol's own values on the toolbar. A symbol never configured starts blank.
func (a *application) loadRealStops(id realIdentity) {
	a.rememberRealStops()
	preset := a.set.RealStopPresets[realStopScope(id)]
	a.realTrade.SL, a.realTrade.TP = preset.SL, preset.TP
}

// rememberRealSize puts the toolbar's current size setting under the bound
// venue and symbol. current() calls it before serialising settings, so a
// chart switch (which saves first) cannot strand the old symbol's quantity.
func (a *application) rememberRealSize() {
	s := &a.realTrade
	key := realStopScope(s.identity)
	if key == "" {
		return
	}
	if a.set.RealSizePresets == nil {
		a.set.RealSizePresets = make(map[string]realSizePreset)
	}
	a.set.RealSizePresets[key] = realSizePreset{
		SizeMode: s.SizeMode,
		Amount:   strings.TrimSpace(s.Amount),
		SizePct:  s.SizePct,
	}
}

// loadRealSize parks the outgoing symbol's size setting, then restores the
// incoming symbol's own one. A symbol never configured starts at the global
// default (percent 50) with an empty fixed amount.
func (a *application) loadRealSize(id realIdentity) {
	a.rememberRealSize()
	preset := a.set.RealSizePresets[realStopScope(id)]
	s := &a.realTrade
	if preset.SizeMode == "" {
		s.SizeMode, s.Amount, s.SizePct = defaultRealSizeMode, "", defaultRealSizePct
		return
	}
	s.SizeMode = preset.SizeMode
	s.Amount = preset.Amount
	if preset.SizeMode == "percent" {
		if preset.SizePct > 0 {
			s.SizePct = preset.SizePct
		} else {
			s.SizePct = defaultRealSizePct
		}
	}
}

type realTradingState struct {
	On, ReportOpen, Writing, Querying                                                  bool
	Config                                                                             trading.Config
	Symbol, Chart, Kind, Amount, Price, SL, TP, PositionSide, MarginMode, QuantityUnit string
	PositionMode                                                                       string // net / hedge, read from the exchange
	Kinds, Stops, OrdersMenu, EntryStopsMenu                                           bool
	SizeMode, SizePctText                                                              string // SizeMode: "fixed" or "percent"
	SizeMenu, LeverageMenu                                                             bool
	SizePct                                                                            float64
	Balances                                                                           []trading.Balance
	Positions                                                                          []trading.Position
	AccountLeverages                                                                   []trading.LeverageSetting
	Orders, History                                                                    []trading.Order
	BalanceErr, PositionErr, OrderErr, HistoryErr, Message, MappingErr                 string
	Updated, HistoryAt, LeverageAt                                                     time.Time
	Pending                                                                            *realAction // manual order awaiting confirmation
	AutoPending                                                                        *realAction // strategy order awaiting submission; never shares the manual dialog
	Editing                                                                            *trading.Position
	identity                                                                           realIdentity
	gen                                                                                int
	pollStop, queryStop                                                                context.CancelFunc
	guardStop                                                                          context.CancelFunc
	GuardBusy                                                                          bool
	guardNext                                                                          int
	guardCtx                                                                           context.Context
	JournalErr                                                                         string
	Journal                                                                            realJournal
	journalLoaded                                                                      bool
	Rebind                                                                             bool
	// Tests replace the timer loop; request execution still uses spawn/post.
	schedule func(context.Context, func())
	Levels   []realLevel
	Revision int
}

type entryTradingAPI interface {
	PlaceEntry(context.Context, trading.OrderRequest, string, string) (trading.EntryResult, error)
	ReplaceProtection(context.Context, trading.Position, []trading.Order, string, string) ([]trading.Order, error)
	ProtectWithClientIDs(context.Context, trading.Position, string, string, string, string) ([]trading.Order, error)
}

func realChartSymbol(cfg trading.Config, chart string) (string, error) {
	if market.IsListed(chart) || market.IsCnFuture(chart) {
		return "", errors.New(lang.T("真实交易仅支持加密货币图表"))
	}
	ex, ok := market.ExchangeOf(chart)
	if !ok {
		return "", errors.New(lang.T("真实交易仅支持加密货币图表"))
	}
	perp := market.IsPerp(chart)
	if perp != (cfg.Market == trading.Perpetual) {
		return "", errors.New(lang.T("图表与默认账户的现货或永续类型不一致"))
	}
	native := strings.TrimSuffix(strings.TrimPrefix(chart, ex.Prefix), ".P")
	quote := ""
	for _, q := range []string{"USDT", "USDC", "FDUSD", "BTC", "ETH", "BNB", "EUR", "TRY"} {
		if strings.HasSuffix(native, q) && len(native) > len(q) {
			quote = q
			break
		}
	}
	base := strings.TrimSuffix(native, quote)
	if quote == "" || strings.ContainsAny(native, ":/- ") || strings.ToUpper(native) != native || perp && quote != "USDT" {
		return "", errors.New(lang.T("无法将当前图表转换为交易所交易对"))
	}
	if cfg.Exchange == trading.OKX {
		native = base + "-" + quote
		if perp {
			native += "-SWAP"
		}
	}
	return native, nil
}

func (a *application) realIdentity() (realIdentity, error) {
	cfg, ok := a.defaultTradingProfile()
	if !ok {
		return realIdentity{}, errors.New(lang.T("请先配置并选择默认交易账户"))
	}
	if a.replay.active || a.replay.picking {
		return realIdentity{}, errors.New(lang.T("回放期间不能进行真实交易"))
	}
	symbol, err := realChartSymbol(cfg, a.symbol)
	return realIdentity{cfg, symbol, a.symbol}, err
}

func realTimer(ctx context.Context, tick func()) {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			tick()
		}
	}
}

func (a *application) startRealPoll() {
	s := &a.realTrade
	if s.pollStop != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.pollStop = cancel
	schedule := s.schedule
	if schedule == nil {
		schedule = realTimer
	}
	a.spawn(func() {
		schedule(ctx, func() {
			a.post(func() {
				if ctx.Err() == nil && s.On {
					a.syncRealIdentity()
					a.refreshRealTrading(false)
					a.pollAutoTrade()
				}
			})
		})
	})
}

func (a *application) toggleRealTrading() {
	s := &a.realTrade
	if s.On {
		a.stopRealTrading()
		return
	}
	id, err := a.realIdentity()
	if err != nil {
		s.Message = err.Error()
		a.notify(err.Error(), "")
		if _, ok := a.defaultTradingProfile(); !ok {
			a.openTrading()
		}
		return
	}
	s.On = true
	s.Kind = "market"
	s.PositionSide = "net"
	s.MarginMode = "cross"
	s.QuantityUnit = "base"
	// SizeMode/SizePct are restored by loadRealSize from the bound symbol's
	// own preset (or the default when that symbol has none).
	if cfg := id.Config; cfg.Exchange == trading.Bitget && cfg.Market == trading.Spot {
		s.QuantityUnit = "quote"
	}
	a.loadRealJournal()
	a.bindRealIdentity(id)
	a.startRealPoll()
	a.refreshRealTrading(true)
	a.startRealGuardian()
}

// showRealTradingToolbar is the chart button's action: reveal the live
// trading bar, never hide it. Clicking twice should not close an account
// panel someone is using.
func (a *application) showRealTradingToolbar() {
	if a.realTrade.On {
		a.refreshRealTrading(true)
		return
	}
	a.toggleRealTrading()
}

// switchRealTradingAccount makes cfg the default API account and rebinds the
// live bar to it. setDefaultTradingProfile persists the choice and calls
// realProfilesChanged, which rebinds the identity and refreshes balances,
// positions, orders, history and leverages on the new account.
func (a *application) switchRealTradingAccount(cfg trading.Config) {
	s := &a.realTrade
	if s.Writing {
		s.Message = lang.T("提交中不能切换账户")
		return
	}
	if err := cfg.Validate(); err != nil {
		s.Message = err.Error()
		return
	}
	id := trading.ProfileID(cfg)
	a.trading.Config = cfg
	a.setDefaultTradingProfile()
	if trading.ProfileID(a.trading.Config) != id {
		a.realTrade.Message = a.trading.Message
		return
	}
	s.Message = lang.F("已切换到账户 %s", tradingProfileLabel(a.trading.Config))
}

func (a *application) bindRealIdentity(id realIdentity) {
	s := &a.realTrade
	if s.queryStop != nil {
		s.queryStop()
		s.queryStop = nil
	}
	s.gen++
	s.Querying = false
	s.Levels = nil
	s.Pending = nil
	s.Editing = nil
	a.loadRealStops(id)
	a.loadRealSize(id)
	s.identity = id
	s.Config = id.Config
	s.Symbol = id.Symbol
	s.Chart = id.Chart
	s.Balances = nil
	s.Positions = nil
	s.AccountLeverages = nil
	s.LeverageAt = time.Time{}
	s.PositionMode = ""
	s.Orders = nil
	s.History = nil
	s.Updated = time.Time{}
	s.HistoryAt = time.Time{}
	s.BalanceErr = ""
	s.PositionErr = ""
	s.OrderErr = ""
	s.HistoryErr = ""
	s.MappingErr = ""
}

func (a *application) syncRealIdentity() {
	s := &a.realTrade
	if !s.On {
		return
	}
	id, err := a.realIdentity()
	if err != nil {
		s.MappingErr = err.Error()
		s.Pending = nil
		s.Levels = nil
		return
	}
	s.MappingErr = ""
	if id != s.identity {
		if s.Writing {
			s.Rebind = true
			s.Pending = nil
			return
		}
		a.bindRealIdentity(id)
	}
}

func (a *application) realProfilesChanged() {
	s := &a.realTrade
	if !s.On {
		return
	}
	a.syncRealIdentity()
	if !s.Writing {
		a.refreshRealTrading(true)
	}
}

func (a *application) stopRealTrading() {
	s := &a.realTrade
	a.rememberRealStops()
	a.rememberRealSize()
	s.On = false
	s.Levels = nil
	s.Pending = nil
	s.AutoPending = nil
	s.Editing = nil
	s.ReportOpen = false
	if s.pollStop != nil {
		s.pollStop()
		s.pollStop = nil
	}
	if s.queryStop != nil {
		s.queryStop()
		s.queryStop = nil
	}
	s.gen++
	s.Querying = false
	// An already submitted write must finish and save its outcome.
}

func (a *application) shutdownRealTrading() {
	a.stopRealTrading()
	if a.realTrade.guardStop != nil {
		a.realTrade.guardStop()
		a.realTrade.guardStop = nil
	}
}

func (a *application) refreshRealTrading(history bool) {
	s := &a.realTrade
	if !s.On || s.Querying || s.Writing {
		return
	}
	a.syncRealIdentity()
	if s.MappingErr != "" {
		return
	}
	id := s.identity
	gen := s.gen
	client, err := a.tradingClient(id.Config)
	if err != nil {
		s.Message = err.Error()
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	// Order pages are the slowest Bitget calls (current orders, history and
	// two plan types). Give them their own longer budget so a slow history
	// query cannot exhaust the balance/position context and blank both
	// tables. Writes keep their own short, separate timeouts.
	orderCtx, orderCancel := context.WithTimeout(context.Background(), 30*time.Second)
	cancels := []context.CancelFunc{cancel, orderCancel}
	s.Querying = true
	s.queryStop = func() {
		for _, stop := range cancels {
			stop()
		}
	}
	needHistory := history || s.ReportOpen && time.Since(s.HistoryAt) > 15*time.Second
	// Leverage settings change only when the user edits them at the
	// exchange. Refresh them on an explicit refresh or once a minute so
	// the 2s account poll does not waste rate limit.
	loadLeverage := id.Config.Market == trading.Perpetual && (history || s.LeverageAt.IsZero() || time.Since(s.LeverageAt) > time.Minute)
	// Resolve UI-owned run state before dispatching the network worker.
	orderSymbols := []string{id.Symbol}
	if id.Config.Market == trading.Perpetual {
		seen := map[string]bool{id.Symbol: true}
		for _, run := range a.runningAutoRuns() {
			runID, e := a.autoIdentityFor(run)
			if e != nil || !sameTradingAccount(runID.Config, id.Config) || runID.Symbol == "" || seen[runID.Symbol] {
				continue
			}
			seen[runID.Symbol] = true
			orderSymbols = append(orderSymbols, runID.Symbol)
		}
	}
	a.spawn(func() {
		defer orderCancel()
		defer cancel()
		balances, be := client.Balances(ctx)
		// Perpetual positions are read across the whole account: strategy runs
		// on other charts must see their own market's position to close it on
		// an exit signal. The views filter by the active symbol already.
		querySymbol := id.Symbol
		if id.Config.Market == trading.Perpetual {
			querySymbol = ""
		}
		positions, pe := client.Positions(ctx, querySymbol)
		orders, oe := client.Orders(orderCtx, id.Symbol, false)
		if oe == nil {
			for _, symbol := range orderSymbols[1:] {
				more, e := client.Orders(orderCtx, symbol, false)
				if e == nil {
					orders = append(orders, more...)
				}
			}
		}
		var leverages []trading.LeverageSetting
		var le error
		var positionMode string
		var me error
		if loadLeverage {
			leverages, le = client.AccountLeverages(ctx, id.Symbol)
			positionMode, me = client.PositionMode(ctx)
		}
		var hist []trading.Order
		var he error
		if needHistory {
			hist, he = client.Orders(orderCtx, id.Symbol, true)
		}
		a.post(func() {
			if gen != s.gen || !s.On || s.identity != id {
				return
			}
			s.Querying = false
			s.queryStop = nil
			s.BalanceErr = realError(be)
			s.PositionErr = realError(pe)
			s.OrderErr = realError(oe)
			if be == nil {
				s.Balances = balances
			}
			if pe == nil {
				s.Positions = positions
				s.Levels = nil
				s.Revision++
			}
			// Account leverage is a read-only convenience. A permission or
			// connectivity failure must not block trading or the account clock.
			if loadLeverage && le == nil {
				s.AccountLeverages = leverages
				s.LeverageAt = time.Now()
			}
			if loadLeverage && me == nil {
				s.PositionMode = positionMode
			}
			if oe == nil {
				s.Orders = orders
				s.Levels = nil
				s.Revision++
			}
			if be == nil && pe == nil && oe == nil {
				s.Updated = time.Now()
			}
			if needHistory {
				s.HistoryErr = realError(he)
				if he == nil {
					s.History = hist
					s.HistoryAt = time.Now()
				}
			}
		})
	})
}

func realError(err error) string {
	if err != nil {
		return err.Error()
	}
	return ""
}

func (a *application) realCanWrite() bool {
	s := &a.realTrade
	if !a.realAccountReady() || s.MappingErr != "" {
		return false
	}
	id, err := a.realIdentity()
	return err == nil && id == s.identity
}

// realAccountReady reports whether the connected account itself can accept
// orders, independent of which chart is active. Background strategy runs use
// it: they trade their own market on the one connected account while the
// toolbar's manual orders keep realCanWrite's chart check. The account's
// Writing/Pending lock still serializes every order, auto or manual.
func (a *application) realAccountReady() bool {
	s := &a.realTrade
	return s.On && !s.Writing && !s.GuardBusy && s.JournalErr == "" && s.BalanceErr == "" && s.PositionErr == "" && s.OrderErr == "" && !s.Updated.IsZero() && time.Since(s.Updated) <= 12*time.Second
}

// realEntryPositionSide returns the positionSide the exchange accepts for a
// trade direction. One-way accounts use net; hedge accounts use long/short,
// with a reduce-only close on the opposing side of the holding.
func (a *application) realEntryPositionSide(side string, reduceOnly bool) string {
	s := &a.realTrade
	if s.PositionMode != "hedge" {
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

func (a *application) reviewRealEntry(side string) {
	s := &a.realTrade
	if !a.realCanWrite() {
		s.Message = lang.T("账户数据尚未更新，请刷新后下单")
		return
	}
	price := ""
	if s.Kind == "limit" {
		price = strings.TrimSpace(s.Price)
	}
	amount, note := a.realOrderAmount(side, price)
	if amount == "" || realValue(amount) <= 0 {
		s.Message = note
		if s.Message == "" {
			s.Message = lang.T("下单数量必须为正数")
		}
		return
	}
	r := trading.OrderRequest{Symbol: s.Symbol, Side: side, Type: s.Kind, Amount: amount}
	if r.Type == "limit" {
		r.Price = price
	}
	if s.Config.Market == trading.Perpetual {
		r.PositionSide = a.realEntryPositionSide(side, false)
		r.MarginMode = s.MarginMode
	} else if r.Type == "market" && side == "buy" {
		r.QuantityUnit = s.QuantityUnit
	}
	s.Pending = &realAction{Kind: "entry", Identity: s.identity, Request: r, SL: strings.TrimSpace(s.SL), TP: strings.TrimSpace(s.TP), SizeNote: note}
}

func realProtectiveOrder(o trading.Order, p trading.Position) bool {
	if !o.Algo || o.Symbol != p.Symbol {
		return false
	}
	if o.Side != "" && o.Side != map[bool]string{true: "buy", false: "sell"}[p.Side == "short"] {
		return false
	}
	if o.PositionSide != "" && o.PositionSide != "net" && o.PositionSide != p.PositionSide {
		return false
	}
	if o.Type == "trigger" || o.Type == "normal_plan" {
		return o.ReduceOnly
	}
	return o.StopLoss != "" || o.TakeProfit != "" || strings.Contains(o.Type, "stop") || strings.Contains(o.Type, "profit") || strings.Contains(o.Type, "loss") || o.Type == "conditional" || o.Type == "tpsl"
}

func (a *application) reviewRealPosition(kind string, p trading.Position) {
	s := &a.realTrade
	if !a.realCanWrite() {
		return
	}
	old := []trading.Order{}
	for _, o := range s.Orders {
		if realProtectiveOrder(o, p) {
			old = append(old, o)
		}
	}
	s.Pending = &realAction{Kind: kind, Identity: s.identity, Position: p, Old: old, SL: strings.TrimSpace(s.SL), TP: strings.TrimSpace(s.TP), Covered: a.realCoveredEntries(p)}
	s.Editing = nil
}

func (a *application) reviewRealCancel(o trading.Order) {
	if a.realCanWrite() {
		a.realTrade.Pending = &realAction{Kind: "cancel", Identity: a.realTrade.identity, Order: o}
	}
}

// realConfirmNeeded checks the user's 下单确认 settings for one action.
// The zero value of every flag keeps the dialog, as before the setting.
func (a *application) realConfirmNeeded(kind, side string) bool {
	c := a.set.OrderConfirm
	if c.SkipAll {
		return false
	}
	switch kind {
	case "entry":
		if side == "sell" {
			return !c.SkipSell
		}
		return !c.SkipBuy
	case "close":
		return !c.SkipClose
	case "protect", "cancel-protection":
		return !c.SkipStop
	case "cancel":
		return !c.SkipCancel
	}
	return true
}

// The review*UI wrappers are what the toolbar buttons call. When the action's
// confirmation is switched off they submit the reviewed action at once, with
// the same risk checks and journal the dialog's 确认提交真实交易 uses.
func (a *application) reviewRealEntryUI(side string) {
	a.reviewRealEntry(side)
	if a.realTrade.Pending != nil && !a.realConfirmNeeded("entry", side) {
		a.confirmRealTrade()
	}
}

func (a *application) reviewRealPositionUI(kind string, p trading.Position) {
	a.reviewRealPosition(kind, p)
	if a.realTrade.Pending != nil && !a.realConfirmNeeded(kind, p.Side) {
		a.confirmRealTrade()
	}
}

func (a *application) reviewRealCancelUI(o trading.Order) {
	a.reviewRealCancel(o)
	if a.realTrade.Pending != nil && !a.realConfirmNeeded("cancel", o.Side) {
		a.confirmRealTrade()
	}
}

func realClientID() string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return ""
	}
	return "ob" + hex.EncodeToString(b)
}

// confirmRealTrade submits the manual order waiting in the review dialog.
func (a *application) confirmRealTrade() {
	s := &a.realTrade
	if s.Pending == nil {
		return
	}
	action := *s.Pending
	// A strategy write in flight makes realCanWrite false. Keep the dialog's
	// pending action so the user's confirmation is not silently discarded,
	// and say why the order was not sent.
	if !action.Auto && (!a.realCanWrite() || action.Identity != s.identity) {
		s.Message = lang.T("账户数据未就绪或已切换账户，确认未提交；请重新核对后再确认")
		return
	}
	s.Pending = nil
	a.submitRealAction(action)
}

// confirmAutoTrade submits a strategy order from its own slot. An unconfirmed
// manual dialog lives in Pending and must never hold up any strategy run.
func (a *application) confirmAutoTrade() {
	s := &a.realTrade
	if s.AutoPending == nil {
		return
	}
	action := *s.AutoPending
	s.AutoPending = nil
	a.submitRealAction(action)
}

// submitRealAction sends an already-reviewed action. Every failure path calls
// fail, so one rejected order cannot stall later orders or strategy runs.
func (a *application) submitRealAction(action realAction) {
	s := &a.realTrade
	// A mirrored order is reported back to its run on every failure path, so
	// a signal that never reached the exchange is never counted as an order.
	fail := func(msg string) {
		s.Message = msg
		if action.Auto && action.AutoDone != nil {
			action.AutoDone(errors.New(msg), msg)
		}
	}
	// Manual orders must match the active chart's identity. Strategy orders
	// carry the run's own frozen account; switching the toolbar account must
	// not retarget them. Require the account itself ready and still valid.
	if action.Auto {
		// A close is sized from the position itself: a failed balance query
		// must not stop a risk-reducing exit. Entries still require the fresh
		// balance they were sized from, and every auto order needs the frozen
		// account to still be the one on file.
		if !a.realTrade.On || !a.autoAccountStillValid(action.Identity.Config) ||
			action.Kind != "close" && !a.autoAccountReady(action.Identity.Config) {
			fail(lang.T("自动交易账户未就绪或启动时的账户已变更，订单未提交"))
			return
		}
	} else {
		if !a.realCanWrite() || action.Identity != s.identity {
			fail(lang.T("账户数据未就绪或已切换账户，订单未提交"))
			return
		}
	}
	client, err := a.tradingClient(action.Identity.Config)
	if err != nil {
		fail(err.Error())
		return
	}
	ext, ok := client.(entryTradingAPI)
	if (action.Kind == "entry" || action.Kind == "protect") && !ok {
		fail(lang.T("交易客户端不支持此操作"))
		return
	}
	intentID := ""
	if action.Kind == "entry" {
		action.Request.ClientID = realClientID()
		if action.Request.ClientID == "" {
			fail(lang.T("无法生成订单编号"))
			return
		}
		if action.Identity.Config.Exchange == trading.Binance && (action.SL != "" || action.TP != "") {
			intentID = action.Request.ClientID
			s.Journal.Intents = append(s.Journal.Intents, realProtectionIntent{Profile: trading.ProfileID(action.Identity.Config), Symbol: action.Request.Symbol, ClientID: intentID, Side: action.Request.Side, PositionSide: action.Request.PositionSide, MarginMode: action.Request.MarginMode, Amount: action.Request.Amount, SL: action.SL, TP: action.TP, Protected: "0", State: "submitting", Created: time.Now()})
			if err := a.saveRealJournal(); err != nil {
				s.Journal.Intents = s.Journal.Intents[:len(s.Journal.Intents)-1]
				fail(err.Error())
				return
			}
		}
	}
	if action.Kind == "cancel-protection" {
		for i := range s.Journal.Intents {
			in := &s.Journal.Intents[i]
			if in.Profile == trading.ProfileID(action.Identity.Config) && in.Symbol == action.Position.Symbol && realIntentSide(*in) == action.Position.Side {
				in.State = "disabled"
				in.Error = lang.T("用户已停用此委托的自动保护")
			}
		}
		if err := a.saveRealJournal(); err != nil {
			fail(err.Error())
			return
		}
	}
	// Every order, including a manual one, changes the data strategy runs
	// consume. Invalidate before dispatch so pre-write replies cannot become
	// a fresh snapshot while the exchange is processing the order.
	a.invalidateAutoAccount(action.Identity.Config)
	if sameTradingAccount(s.Config, action.Identity.Config) {
		s.gen++
		s.Updated = time.Time{}
		if s.queryStop != nil {
			s.queryStop()
			s.queryStop = nil
		}
		s.Querying = false
	}
	s.Writing = true
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	a.spawn(func() {
		defer cancel()
		var result trading.EntryResult
		var orders []trading.Order
		var e error
		switch action.Kind {
		case "entry":
			result, e = ext.PlaceEntry(ctx, action.Request, action.SL, action.TP)
			orders = append(orders, result.Order)
			orders = append(orders, result.Protection...)
		case "close":
			var o trading.Order
			o, e = client.Close(ctx, action.Position)
			orders = append(orders, o)
		case "protect":
			orders, e = ext.ReplaceProtection(ctx, action.Position, action.Old, action.SL, action.TP)
		case "cancel":
			e = client.Cancel(ctx, action.Order)
		case "cancel-protection":
			for _, o := range action.Old {
				if e = client.Cancel(ctx, o); e != nil {
					break
				}
				orders = append(orders, o)
			}
		}
		a.post(func() {
			s.Writing = false
			s.Updated = time.Time{}
			a.invalidateAutoAccount(action.Identity.Config)
			s.Levels = nil
			ids := []string{}
			for _, o := range orders {
				if o.ID != "" {
					ids = append(ids, o.ID)
				} else if o.ClientID != "" {
					ids = append(ids, o.ClientID)
				}
			}
			message := lang.T("真实交易已提交，请核对交易所返回状态")
			if e != nil {
				message = lang.F("真实交易返回：%s", e)
			}
			if len(ids) > 0 {
				message += " · " + strings.Join(ids, ", ")
			}
			s.Message = message
			if action.Auto && action.AutoDone != nil {
				action.AutoDone(e, message)
			}
			if intentID != "" {
				for i := range s.Journal.Intents {
					in := &s.Journal.Intents[i]
					if in.ClientID != intentID {
						continue
					}
					if e != nil {
						var unknown *trading.UnknownOutcome
						if errors.As(e, &unknown) {
							in.State = "unknown_entry"
							in.Error = e.Error()
						} else {
							in.State = "rejected"
							in.Error = e.Error()
						}
					} else if result.Pending {
						in.State = "waiting"
						in.OrderID = result.Order.ID
					} else {
						in.State = "complete"
					}
				}
			}
			if action.Kind == "protect" && e == nil {
				for i := range s.Journal.Intents {
					in := &s.Journal.Intents[i]
					if in.Profile == trading.ProfileID(action.Identity.Config) && in.Symbol == action.Position.Symbol && realIntentSide(*in) == action.Position.Side {
						if covered, ok := action.Covered[in.ClientID]; ok {
							observed := realDecimal(in.Observed)
							if in.Observed == "" {
								observed = realDecimal(in.Protected)
							}
							if target := realDecimal(covered); target.Cmp(observed) > 0 {
								in.Protected = realDecimalText(new(big.Rat).Add(realDecimal(in.Protected), new(big.Rat).Sub(target, observed)))
								in.Observed = covered
							}
						}
						in.SL, in.TP = action.SL, action.TP
						if in.State != "complete" && in.State != "rejected" {
							in.State = "waiting"
							in.Error = ""
						}
					}
				}
			}
			s.Journal.Operations = append(s.Journal.Operations, realOperation{time.Now(), trading.ProfileID(action.Identity.Config), action.Identity.Symbol, action.Kind, strings.Join(ids, ", "), message})
			if len(s.Journal.Operations) > 100 {
				s.Journal.Operations = s.Journal.Operations[len(s.Journal.Operations)-100:]
			}
			// Every live order — manual or mirrored from a strategy — reports
			// its result by desktop notification and, when set, a webhook.
			a.notifyRealTrade(action, message, e)
			if je := a.saveRealJournal(); je != nil {
				s.Message += " · " + je.Error()
			}
			if s.Rebind {
				s.Rebind = false
				a.syncRealIdentity()
			}
			a.refreshRealTrading(true)
			a.startRealGuardian()
		})
	})
}

func (a *application) realJournalPath() string {
	if a.file == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(a.tradingPath()), "real-orders.json")
}

func (a *application) loadRealJournal() {
	s := &a.realTrade
	if s.journalLoaded {
		return
	}
	s.journalLoaded = true
	path := a.realJournalPath()
	if path == "" {
		return
	}
	info, err := os.Lstat(path)
	if err == nil && !info.Mode().IsRegular() {
		s.JournalErr = lang.T("真实交易保护记录读取失败，请核对交易所订单")
		s.Message = s.JournalErr
		return
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	var journal realJournal
	if err != nil || len(b) > 4*1024*1024 || json.Unmarshal(b, &journal) != nil || !validRealJournal(journal) {
		s.JournalErr = lang.T("真实交易保护记录读取失败，请核对交易所订单")
		s.Message = s.JournalErr
		return
	}
	s.Journal = journal
	for i := range s.Journal.Intents {
		in := &s.Journal.Intents[i]
		if in.State == "submitting" {
			in.State = "unknown_entry"
		}
		if in.State == "protecting" {
			in.State = "unknown_protection"
		}
	}
}

func (a *application) saveRealJournal() error {
	if a.realTrade.JournalErr != "" {
		return errors.New(a.realTrade.JournalErr)
	}
	path := a.realJournalPath()
	if path == "" {
		return nil
	}
	b, err := json.MarshalIndent(a.realTrade.Journal, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return errors.New(lang.T("无法保存真实交易保护记录，操作已停止"))
	}
	if info, e := os.Lstat(dir); e != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New(lang.T("无法保存真实交易保护记录，操作已停止"))
	}
	if err = os.Chmod(dir, 0o700); err != nil {
		return errors.New(lang.T("无法保存真实交易保护记录，操作已停止"))
	}
	if info, e := os.Lstat(path); e == nil && !info.Mode().IsRegular() {
		return errors.New(lang.T("无法保存真实交易保护记录，操作已停止"))
	}
	f, err := os.CreateTemp(dir, ".real-orders-*")
	if err != nil {
		return errors.New(lang.T("无法保存真实交易保护记录，操作已停止"))
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	err = f.Chmod(0o600)
	if err == nil {
		_, err = f.Write(b)
	}
	if err == nil {
		err = f.Sync()
	}
	ce := f.Close()
	if err == nil {
		err = ce
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		return errors.New(lang.T("无法保存真实交易保护记录，操作已停止"))
	}
	return nil
}

func realIntentSide(in realProtectionIntent) string {
	if in.Side == "sell" {
		return "short"
	}
	return "long"
}
func realDecimal(s string) *big.Rat {
	n, ok := new(big.Rat).SetString(s)
	if !ok {
		return new(big.Rat)
	}
	return n
}
func realDecimalText(n *big.Rat) string {
	return strings.TrimRight(strings.TrimRight(n.FloatString(18), "0"), ".")
}

func (a *application) resumeRealTradingProtection() { a.loadRealJournal(); a.startRealGuardian() }

func (a *application) startRealGuardian() {
	s := &a.realTrade
	active := false
	for _, in := range s.Journal.Intents {
		if in.State != "complete" && in.State != "rejected" && in.State != "disabled" {
			active = true
			break
		}
	}
	if !active || s.guardStop != nil || s.JournalErr != "" {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.guardStop = cancel
	s.guardCtx = ctx
	schedule := s.schedule
	if schedule == nil {
		schedule = realTimer
	}
	a.spawn(func() {
		schedule(ctx, func() {
			a.post(func() {
				if ctx.Err() == nil {
					a.advanceRealProtection()
				}
			})
		})
	})
}

func (a *application) advanceRealProtection() {
	s := &a.realTrade
	if s.GuardBusy || s.Writing {
		return
	}
	index := -1
	for offset := 0; offset < len(s.Journal.Intents); offset++ {
		i := (s.guardNext + offset) % len(s.Journal.Intents)
		in := s.Journal.Intents[i]
		if in.State != "complete" && in.State != "rejected" && in.State != "disabled" && in.State != "blocked" {
			index = i
			s.guardNext = (i + 1) % len(s.Journal.Intents)
			break
		}
	}
	if index < 0 {
		return
	}
	in := s.Journal.Intents[index]
	var cfg trading.Config
	found := false
	for _, p := range a.trading.Profiles {
		if trading.ProfileID(p) == in.Profile {
			cfg = p
			found = true
			break
		}
	}
	if !found {
		_, _ = a.defaultTradingProfile()
		for _, p := range a.trading.Profiles {
			if trading.ProfileID(p) == in.Profile {
				cfg = p
				found = true
				break
			}
		}
	}
	if !found {
		s.Message = lang.T("保护订单所需账户已移除，请在交易所核对持仓")
		return
	}
	client, err := a.tradingClient(cfg)
	if err != nil {
		s.Message = err.Error()
		return
	}
	ext, ok := client.(entryTradingAPI)
	if !ok {
		return
	}
	s.GuardBusy = true
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	a.spawn(func() {
		defer cancel()
		orders, oe := client.Orders(ctx, in.Symbol, false)
		history, he := client.Orders(ctx, in.Symbol, true)
		positions, pe := client.Positions(ctx, in.Symbol)
		a.post(func() {
			s.GuardBusy = false
			if s.guardCtx != nil && s.guardCtx.Err() != nil {
				return
			}
			if s.Writing {
				return
			}
			if index >= len(s.Journal.Intents) || s.Journal.Intents[index].ClientID != in.ClientID {
				return
			}
			current := &s.Journal.Intents[index]
			if current.State != in.State {
				return
			}
			if oe != nil || he != nil || pe != nil {
				a.realIntentError(current, lang.T("保护状态查询失败，等待下次核对"))
				return
			}
			all := append(orders, history...)
			var entry trading.Order
			entryFound := false
			for _, o := range all {
				if o.ClientID == in.ClientID || in.OrderID != "" && o.ID == in.OrderID {
					entry = o
					entryFound = true
					break
				}
			}
			if !entryFound {
				a.realIntentError(current, lang.T("委托状态未知，未自动重新下单"))
				return
			}
			current.OrderID = entry.ID
			if in.State == "unknown_protection" || in.State == "protecting" {
				slOK, tpOK := in.SL == "", in.TP == ""
				for _, o := range all {
					if o.ClientID == in.SLID && realProtectionAccepted(o.Status) {
						slOK = true
					}
					if o.ClientID == in.TPID && realProtectionAccepted(o.Status) {
						tpOK = true
					}
				}
				if !slOK || !tpOK {
					current.State = "blocked"
					a.realIntentError(current, lang.T("保护提交状态不完整，请核对并手动修改止盈止损"))
					_ = a.saveRealJournal()
					return
				}
				current.Protected = in.Target
				current.Observed = in.TargetObserved
				if current.Observed == "" {
					current.Observed = in.Target
				}
				current.State = "waiting"
				current.Error = ""
				_ = a.saveRealJournal()
				return
			}
			filled := realDecimal(entry.Filled)
			approved := realDecimal(in.Amount)
			if filled.Cmp(approved) > 0 {
				filled = approved
			}
			protected := realDecimal(in.Protected)
			observed := realDecimal(in.Observed)
			if in.Observed == "" {
				observed.Set(protected)
			}
			delta := new(big.Rat).Sub(filled, observed)
			if delta.Sign() <= 0 {
				if strings.EqualFold(entry.Status, "filled") || strings.Contains(strings.ToLower(entry.Status), "cancel") || strings.EqualFold(entry.Status, "expired") {
					current.State = "complete"
					_ = a.saveRealJournal()
				}
				return
			}
			var position trading.Position
			positionFound := false
			for _, p := range positions {
				if p.Symbol == in.Symbol && p.Side == realIntentSide(in) && (in.PositionSide == "" || in.PositionSide == "net" && p.PositionSide == "net" || p.PositionSide == in.PositionSide) {
					position = p
					positionFound = true
					break
				}
			}
			if !positionFound {
				current.State = "blocked"
				a.realIntentError(current, lang.T("已成交但无法确认对应持仓，请核对交易所"))
				_ = a.saveRealJournal()
				return
			}
			if available := realDecimal(position.Amount); delta.Cmp(available) > 0 {
				delta = available
			}
			if delta.Sign() <= 0 {
				return
			}
			position.Amount = realDecimalText(delta)
			current.SLID = realClientID()
			current.TPID = realClientID()
			current.Target = realDecimalText(new(big.Rat).Add(protected, delta))
			current.TargetObserved = realDecimalText(filled)
			current.State = "protecting"
			current.Error = ""
			if current.SLID == "" || current.TPID == "" {
				current.State = "blocked"
				return
			}
			if err := a.saveRealJournal(); err != nil {
				current.State = "blocked"
				current.Error = err.Error()
				return
			}
			copyIntent := *current
			s.GuardBusy = true
			a.spawn(func() {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				accepted, e := ext.ProtectWithClientIDs(ctx, position, copyIntent.SL, copyIntent.TP, copyIntent.SLID, copyIntent.TPID)
				a.post(func() {
					s.GuardBusy = false
					if index >= len(s.Journal.Intents) || s.Journal.Intents[index].ClientID != copyIntent.ClientID {
						return
					}
					updated := &s.Journal.Intents[index]
					if updated.State != "protecting" || updated.SLID != copyIntent.SLID || updated.TPID != copyIntent.TPID {
						return
					}
					if e != nil {
						updated.State = "unknown_protection"
						a.realIntentError(updated, e.Error())
						s.Message = lang.F("真实交易保护需要核对：%s", e)
					} else {
						updated.Protected = copyIntent.Target
						updated.Observed = copyIntent.TargetObserved
						updated.State = "waiting"
						updated.Error = ""
						s.Message = lang.T("成交数量已提交交易所止盈止损保护")
					}
					ids := []string{}
					for _, o := range accepted {
						ids = append(ids, o.ID)
					}
					s.Journal.Operations = append(s.Journal.Operations, realOperation{time.Now(), copyIntent.Profile, copyIntent.Symbol, "protection", strings.Join(ids, ", "), realError(e)})
					if err := a.saveRealJournal(); err != nil {
						s.Message = err.Error()
					}
				})
			})
		})
	})
}

func realProfileLabel(cfg trading.Config) string {
	if cfg.Exchange == "" && strings.TrimSpace(cfg.Name) == "" {
		return ""
	}
	return tradingProfileLabel(cfg)
}

func realProtectionAccepted(status string) bool {
	switch strings.ToLower(status) {
	case "new", "live", "pending", "partially_filled", "filled", "executed", "effective", "triggered", "finished":
		return true
	}
	return false
}
func validRealJournal(j realJournal) bool {
	if len(j.Intents) > 1000 || len(j.Operations) > 1000 {
		return false
	}
	seen := map[string]bool{}
	for _, in := range j.Intents {
		if in.Profile == "" || in.ClientID == "" || in.Symbol == "" || seen[in.ClientID] || realDecimal(in.Amount).Sign() <= 0 || realDecimal(in.Protected).Sign() < 0 {
			return false
		}
		seen[in.ClientID] = true
		if in.Side != "buy" && in.Side != "sell" {
			return false
		}
		switch in.State {
		case "submitting", "waiting", "unknown_entry", "protecting", "unknown_protection", "blocked", "complete", "rejected", "disabled":
		default:
			return false
		}
		if in.SL == "" && in.TP == "" {
			return false
		}
		if in.SL != "" && realDecimal(in.SL).Sign() <= 0 {
			return false
		}
		if in.TP != "" && realDecimal(in.TP).Sign() <= 0 {
			return false
		}
	}
	return true
}

func (a *application) realCoveredEntries(p trading.Position) map[string]string {
	s := &a.realTrade
	covered := map[string]string{}
	budget := realDecimal(p.Amount)
	for _, in := range s.Journal.Intents {
		if in.Profile != trading.ProfileID(s.Config) || in.Symbol != p.Symbol || realIntentSide(in) != p.Side {
			continue
		}
		for _, o := range append(append([]trading.Order(nil), s.Orders...), s.History...) {
			if o.ClientID != in.ClientID && !(in.OrderID != "" && o.ID == in.OrderID) {
				continue
			}
			filled := realDecimal(o.Filled)
			if max := realDecimal(in.Amount); filled.Cmp(max) > 0 {
				filled = max
			}
			previous := realDecimal(in.Observed)
			if in.Observed == "" {
				previous = realDecimal(in.Protected)
			}
			extra := new(big.Rat).Sub(filled, previous)
			if extra.Sign() > 0 {
				if extra.Cmp(budget) > 0 {
					extra.Set(budget)
				}
				covered[in.ClientID] = realDecimalText(new(big.Rat).Add(previous, extra))
				budget.Sub(budget, extra)
			} else {
				covered[in.ClientID] = realDecimalText(previous)
			}
			break
		}
	}
	return covered
}

func (a *application) realIntentError(in *realProtectionIntent, message string) {
	if in.Error != message {
		in.Error = message
		a.notify(lang.T("真实交易保护提醒"), in.Symbol+" · "+message)
	}
	a.realTrade.Message = message
}
