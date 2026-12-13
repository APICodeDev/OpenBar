package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/trading"
)

type tradingAPI interface {
	Balances(context.Context) ([]trading.Balance, error)
	Orders(context.Context, string, bool) ([]trading.Order, error)
	Positions(context.Context, string) ([]trading.Position, error)
	AccountLeverages(context.Context, string) ([]trading.LeverageSetting, error)
	PositionMode(context.Context) (string, error)
	Place(context.Context, trading.OrderRequest) (trading.Order, error)
	Cancel(context.Context, trading.Order) error
	Close(context.Context, trading.Position) (trading.Order, error)
	Protect(context.Context, trading.Position, string, string) ([]trading.Order, error)
}

type tradingIdentity struct {
	Config         trading.Config
	Symbol         string
	OrderSymbol    string
	PositionSymbol string
	History        bool
}

type tradeAction struct {
	Kind                       string
	Identity                   tradingIdentity
	Request                    trading.OrderRequest
	Order                      trading.Order
	Position                   trading.Position
	SL, TP                     string
	DisplayAmount, DisplayUnit string
}

// tradeRegion remounts its controls when their model projection changes.
func tradeRegion[K comparable](a *application, key func() K, build func()) {
	ui.DynamicOn(modelValue(a, key).Get, func(K) { build() })
}

// Each chart's floating controls follow their own cell across focus changes.
func tradeCellRegion[K comparable](a *application, key func() K, build func()) {
	owner := a.cell
	tradeRegion(a, func() (value K) { a.on(owner, func() { value = key() }); return }, func() { a.on(owner, build) })
}

// tradingModal routes Escape and backdrop clicks through the same dismissal guard
// as the close button. MyGo keeps the layer mounted when the guard refuses.
func (a *application) tradingModal(key string, dismiss func(), stillOpen func() bool, build func(ui.Element, ui.Element)) {
	open := ui.NewSignal(true)
	ui.Watch(open.Get, func(v, _ bool) {
		if !v {
			dismiss()
			open.Set(stillOpen())
			a.publishUI()
		}
	})
	size := ui.Current().Size()
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		panel.Key(key)
		offset := ui.NewSignal(ui.Point{})
		panel.Style(ui.LivePose(func() mygostyle.Transform { p := offset.Get(); return mygostyle.Transform{X: p.X, Y: p.Y} }))
		previous := movingPanel
		movingPanel = &struct {
			panel  ui.Element
			offset *ui.Signal[ui.Point]
			size   ui.Reader[ui.Size]
		}{panel, offset, size}
		defer func() { movingPanel = previous }()
		build(backdrop, panel)
	})
}

type tradingState struct {
	Open, Enabled, Busy                                               bool
	Config                                                            trading.Config
	Profiles                                                          []trading.Config
	Symbol, OrderSymbol, PositionSymbol, Tab                          string
	History                                                           bool
	Side, Kind, Amount, Price, MarginMode, PositionSide, QuantityUnit string
	SL, TP                                                            string
	Balances                                                          []trading.Balance
	Orders                                                            []trading.Order
	OpenOrders                                                        []trading.Order
	Positions                                                         []trading.Position
	BalanceDone, OrderDone, OpenOrderDone, PositionDone               bool
	AutoBalance, AutoOrders, AutoOpenOrders, AutoPositions            bool
	BalanceErr, OrderErr, OpenOrderErr, PositionErr, Message          string
	Pending                                                           *tradeAction
	identity                                                          tradingIdentity
	resultIdentity                                                    tradingIdentity
	gen                                                               int
	operation                                                         string
	stop                                                              context.CancelFunc
	makeClient                                                        func(trading.Config, *http.Client) (tradingAPI, error)
}

func (s *tradingState) currentIdentity() tradingIdentity {
	return tradingIdentity{
		Config:         s.Config,
		Symbol:         strings.TrimSpace(s.Symbol),
		OrderSymbol:    strings.TrimSpace(s.OrderSymbol),
		PositionSymbol: strings.TrimSpace(s.PositionSymbol),
		History:        s.History,
	}
}

// friendlyTradeError turns a venue's raw rejection into an action the user can
// take in this panel. Bitget 40084 means the API key belongs to a classic
// account while the profile is set to unified (or vice versa).
func friendlyTradeError(e error) string {
	var api *trading.APIError
	if errors.As(e, &api) && api.Exchange == trading.Bitget && api.Code == "40084" {
		return lang.F("Bitget 账户模式不匹配：这组 API 属于经典账户，请把此账户的账户模式改为 Classic（经典）后重试。原始返回：%s", api.Message)
	}
	return e.Error()
}

func tradingAccountMode(cfg trading.Config) string {
	if cfg.Exchange != trading.Bitget {
		return ""
	}
	if cfg.AccountMode == "unified" {
		return "unified"
	}
	return "classic"
}

func sameTradingProfile(a, b trading.Config) bool {
	return a.Exchange == b.Exchange && a.Market == b.Market && a.Demo == b.Demo && tradingAccountMode(a) == tradingAccountMode(b)
}

// tradingProfileGroup is the set of saved venues represented by one top tab.
// Kraken spot and Kraken Futures, and Coinbase spot and Coinbase
// International, share a tab but keep separate credentials on the wire.
func tradingProfileGroup(ex trading.Exchange) []trading.Exchange {
	switch {
	case isKrakenGroup(ex):
		return []trading.Exchange{trading.Kraken, trading.KrakenFutures}
	case isCoinbaseGroup(ex):
		return []trading.Exchange{trading.Coinbase, trading.CoinbaseInt}
	default:
		return []trading.Exchange{ex}
	}
}

// preferredTradingProfile picks a saved account when the user taps a top
// exchange tab. An exact venue/market/environment match wins; another saved
// account on the same tab still wins over starting from empty credentials,
// so switching back and forth never silently loses the user's accounts.
func preferredTradingProfile(profiles []trading.Config, exchange trading.Exchange, market trading.Market, demo bool, accountMode string) (trading.Config, bool) {
	group := tradingProfileGroup(exchange)
	wantedMode := tradingAccountMode(trading.Config{Exchange: exchange, AccountMode: accountMode})
	best, found := trading.Config{}, false
	bestRank := -1
	for _, p := range profiles {
		inGroup := false
		for _, ex := range group {
			if p.Exchange == ex {
				inGroup = true
				break
			}
		}
		if !inGroup {
			continue
		}
		rank := 0
		if p.Exchange == exchange && p.Market == market && p.Demo == demo && tradingAccountMode(p) == wantedMode {
			rank = 5
		} else if p.Market == market && p.Demo == demo && tradingAccountMode(p) == wantedMode {
			rank = 4
		} else if p.Exchange == exchange && p.Demo == demo {
			rank = 3
		} else if p.Demo == demo {
			rank = 2
		} else if p.Exchange == exchange {
			rank = 1
		}
		if rank > bestRank {
			best, bestRank, found = p, rank, true
		}
	}
	return best, found
}

func (a *application) stopTrading() {
	s := &a.trading
	if s.stop != nil {
		s.stop()
		s.stop = nil
	}
	s.gen++
	s.Busy = false
	s.operation = ""
}

func (a *application) clearTradingResults() {
	s := &a.trading
	a.stopTrading()
	s.Balances, s.Orders, s.OpenOrders, s.Positions = nil, nil, nil, nil
	s.BalanceDone, s.OrderDone, s.OpenOrderDone, s.PositionDone = false, false, false, false
	s.AutoBalance, s.AutoOrders, s.AutoOpenOrders, s.AutoPositions = false, false, false, false
	s.BalanceErr, s.OrderErr, s.OpenOrderErr, s.PositionErr, s.Message = "", "", "", "", ""
	s.Pending = nil
	s.resultIdentity = tradingIdentity{}
}

func (a *application) syncTradingIdentity() {
	s := &a.trading
	id := s.currentIdentity()
	if id != s.identity {
		a.clearTradingResults()
		s.Enabled = false
		s.identity = id
	}
}

func (a *application) tradingPath() string {
	if a.file == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(a.file), "trading", "accounts.json")
}

func (a *application) openTrading() {
	defer a.publishUI()
	if a.modalOpen() {
		return
	}
	s := &a.trading
	if s.Config.Exchange == "" {
		s.Config = trading.Config{Exchange: trading.Binance, Market: trading.Spot, Demo: true}
		s.Symbol, s.Side, s.Kind = "BTCUSDT", "buy", "market"
		s.PositionSymbol = "" // the positions page starts unfiltered and shows every market
		s.MarginMode, s.PositionSide, s.QuantityUnit = "cross", "net", "base"
	}
	s.Open, s.Enabled, s.Tab = true, false, "config"
	a.clearTradingResults()
	if path := a.tradingPath(); path != "" {
		profiles, err := trading.LoadConfigs(path)
		if err != nil {
			s.Message = lang.F("账户配置读取失败：%s", err)
		} else {
			s.Profiles = profiles
			if selected, ok := trading.DefaultConfig(profiles); s.Config.ID == "" && ok {
				a.selectTradingProfile(selected)
			} else {
				for _, p := range profiles {
					if trading.ProfileID(p) == trading.ProfileID(s.Config) {
						s.Config = p
						break
					}
				}
			}
		}
	}
	s.identity = s.currentIdentity()
}

func (a *application) closeTrading() {
	defer a.publishUI()
	if a.trading.Busy && a.trading.operation == "write" {
		a.trading.Open = true
		a.trading.Message = lang.T("正在等待交易结果，请勿重复提交")
		return
	}
	a.stopTrading()
	a.trading.Open, a.trading.Enabled = false, false
	a.trading.Pending = nil
}

// Kraken spot and Kraken Futures perpetual are two separate venues in the
// trading layer (different hosts, credentials and signatures), but they share
// one tab in the UI to save header space. The market choice decides which
// concrete exchange enum is active; each keeps its own saved credentials.
func isKrakenGroup(ex trading.Exchange) bool {
	return ex == trading.Kraken || ex == trading.KrakenFutures
}

func krakenGroupExchange(market trading.Market) trading.Exchange {
	if market == trading.Perpetual {
		return trading.KrakenFutures
	}
	return trading.Kraken
}

// Coinbase Advanced Trade spot and Coinbase International perpetuals are
// separate venues with separate credentials, but share one Coinbase tab.
func isCoinbaseGroup(ex trading.Exchange) bool {
	return ex == trading.Coinbase || ex == trading.CoinbaseInt
}

func coinbaseGroupExchange(market trading.Market) trading.Exchange {
	if market == trading.Perpetual {
		return trading.CoinbaseInt
	}
	return trading.Coinbase
}

// apiApplyLink returns the official API-key management page for an exchange.
// Kraken spot and Futures use the same Kraken key page.
func apiApplyLink(ex trading.Exchange) (string, string) {
	switch ex {
	case trading.Binance:
		return "Binance API 管理", "https://www.binance.com/en/my/settings/api-management"
	case trading.OKX:
		return "OKX API 管理", "https://www.okx.com/en-sg/okx-api"
	case trading.Bitget:
		return "Bitget API 管理", "https://www.bitget.com/promotion/bitget-api"
	case trading.Bybit:
		return "Bybit API 管理", "https://bybit.com/my/account/api"
	case trading.Gate:
		return "Gate API 管理", "https://www.gate.io/myaccount/apiv3"
	case trading.Hyperliquid:
		return "Hyperliquid API Wallet", "https://app.hyperliquid.xyz/"
	case trading.Coinbase:
		return "Coinbase API 管理", "https://www.coinbase.com/settings/api"
	case trading.Kraken, trading.KrakenFutures:
		return "Kraken API 管理", "https://pro.kraken.com/app/settings/api"
	case trading.CoinbaseInt:
		return "Coinbase International", "https://international.coinbase.com/"
	}
	return "", ""
}

// chooseTradingProfile switches the concrete venue and market while keeping
// the current credentials. Market/environment segments use this path: only
// the top exchange tab prefers an already saved account for that venue.
func (a *application) chooseTradingProfile(exchange trading.Exchange, market trading.Market, demo bool) {
	s := &a.trading
	cfg := trading.Config{Exchange: exchange, Market: trading.DefaultMarket(exchange, market), Demo: demo}
	if exchange == trading.Bitget && s.Config.Exchange == trading.Bitget {
		cfg.AccountMode = s.Config.AccountMode
	}
	a.selectTradingProfile(cfg)
}

func (a *application) chooseTradingProfileByTab(exchange trading.Exchange, market trading.Market, demo bool) {
	s := &a.trading
	accountMode := ""
	if exchange == trading.Bitget && s.Config.Exchange == trading.Bitget {
		accountMode = s.Config.AccountMode
	}
	// Search with the tab's raw market: a Kraken/Coinbase tab covers two
	// venues, so DefaultMarket would collapse a perpetual tab to spot before
	// we had a chance to restore its Futures/International account.
	if saved, ok := preferredTradingProfile(s.Profiles, exchange, market, demo, accountMode); ok {
		a.selectTradingProfile(saved)
		return
	}
	cfg := trading.Config{Exchange: exchange, Market: trading.DefaultMarket(exchange, market), Demo: demo, AccountMode: accountMode}
	a.selectTradingProfile(cfg)
}

func (a *application) chooseTradingAccountMode(mode string) {
	s := &a.trading
	a.selectTradingProfile(trading.Config{Exchange: trading.Bitget, Market: s.Config.Market, Demo: s.Config.Demo, AccountMode: mode})
}

func (a *application) selectTradingProfile(cfg trading.Config) {
	defer a.publishUI()
	s := &a.trading
	for _, p := range s.Profiles {
		if cfg.ID != "" && trading.ProfileID(p) == cfg.ID || cfg.ID == "" && sameTradingProfile(p, cfg) {
			cfg = p
			break
		}
	}
	// A profile saved before a market restriction was added must not keep an
	// impossible combination such as Hyperliquid spot or Kraken perpetual.
	cfg.Market = trading.DefaultMarket(cfg.Exchange, cfg.Market)
	s.Config = cfg
	if cfg.Exchange == trading.OKX {
		s.Symbol = "BTC-USDT"
		if cfg.Market == trading.Perpetual {
			s.Symbol = "BTC-USDT-SWAP"
		}
	} else if cfg.Exchange == trading.Gate {
		s.Symbol = "BTC_USDT"
	} else if cfg.Exchange == trading.Coinbase {
		s.Symbol = "BTC-USDC"
	} else if cfg.Exchange == trading.Kraken {
		s.Symbol = "XBTUSD"
	} else if cfg.Exchange == trading.CoinbaseInt {
		s.Symbol = "BTC_USDC-PERPETUAL"
	} else if cfg.Exchange == trading.KrakenFutures {
		s.Symbol = "PF_XBTUSD"
	} else if cfg.Exchange == trading.Hyperliquid && cfg.Market == trading.Spot {
		// Hyperliquid's tradable spot book is USDC-quoted (PURR/USDC).
		s.Symbol = "PURRUSDC"
	} else {
		s.Symbol = "BTCUSDT"
	}
	s.PositionSymbol = ""
	s.PositionSide, s.QuantityUnit = "net", "base"
	a.syncTradingIdentity()
}

func (a *application) tradingClient(cfg trading.Config) (tradingAPI, error) {
	if f := a.trading.makeClient; f != nil {
		return f(cfg, a.bin.HTTP)
	}
	return trading.NewClient(cfg, a.bin.HTTP)
}

func (a *application) saveTradingProfile() {
	defer a.publishUI()
	s := &a.trading
	if _, err := a.tradingClient(s.Config); err != nil {
		s.Message = err.Error()
		return
	}
	cfg := s.Config
	previousID := trading.ProfileID(cfg)
	if cfg.ID == "" {
		for _, saved := range s.Profiles {
			if trading.ProfileID(saved) == previousID {
				cfg.ID = previousID
				break
			}
		}
		if cfg.ID == "" {
			id, err := trading.NewProfileID()
			if err != nil {
				s.Message = err.Error()
				return
			}
			cfg.ID = id
		}
	}
	profiles := append([]trading.Config(nil), s.Profiles...)
	found := false
	for i, p := range profiles {
		if trading.ProfileID(p) == previousID {
			profiles[i], found = cfg, true
		}
	}
	if !found {
		profiles = append(profiles, cfg)
	}
	if path := a.tradingPath(); path != "" {
		if err := trading.SaveConfigs(path, profiles); err != nil {
			s.Message = lang.F("账户配置保存失败：%s", err)
			return
		}
	}
	s.Config, s.Profiles = cfg, profiles
	a.syncTradingIdentity()
	a.realProfilesChanged()
	s.Message = lang.T("账户配置已保存到本机")
}

func (a *application) defaultTradingProfile() (trading.Config, bool) {
	s := &a.trading
	if s.Profiles == nil && a.tradingPath() != "" {
		profiles, err := trading.LoadConfigs(a.tradingPath())
		if err != nil {
			s.Message = lang.F("账户配置读取失败：%s", err)
			return trading.Config{}, false
		}
		s.Profiles = profiles
	}
	cfg, ok := trading.DefaultConfig(s.Profiles)
	if !ok || cfg.Validate() != nil {
		return trading.Config{}, false
	}
	return cfg, true
}

func (a *application) newTradingProfile() {
	defer a.publishUI()
	s := &a.trading
	if s.Busy {
		return
	}
	id, err := trading.NewProfileID()
	if err != nil {
		s.Message = err.Error()
		return
	}
	a.selectTradingProfile(trading.Config{ID: id, Exchange: s.Config.Exchange, Market: s.Config.Market, AccountMode: s.Config.AccountMode, Demo: s.Config.Demo})
}

func (a *application) setDefaultTradingProfile() {
	defer a.publishUI()
	s := &a.trading
	if s.Busy {
		return
	}
	id := trading.ProfileID(s.Config)
	profiles := append([]trading.Config(nil), s.Profiles...)
	found := false
	for i := range profiles {
		profiles[i].Default = trading.ProfileID(profiles[i]) == id
		found = found || profiles[i].Default
	}
	if !found {
		s.Message = lang.T("先保存账户，再设为默认交易账户")
		return
	}
	if path := a.tradingPath(); path != "" {
		if err := trading.SaveConfigs(path, profiles); err != nil {
			s.Message = lang.F("账户配置保存失败：%s", err)
			return
		}
	}
	s.Profiles = profiles
	for _, p := range profiles {
		if trading.ProfileID(p) == id {
			s.Config = p
			break
		}
	}
	a.syncTradingIdentity()
	a.realProfilesChanged()
	s.Message = lang.T("默认交易账户已保存，图表真实交易将使用此账户")
}

// brokerName is how a trading exchange writes its own name, not the key it is kept by.
func brokerName(e trading.Exchange) string {
	switch e {
	case trading.Binance:
		return "Binance"
	case trading.OKX:
		return "OKX"
	case trading.Bitget:
		return "Bitget"
	case trading.Bybit:
		return "Bybit"
	case trading.Gate:
		return "Gate"
	case trading.Hyperliquid:
		return "Hyperliquid"
	case trading.Coinbase:
		return "Coinbase"
	case trading.Kraken:
		return "Kraken"
	case trading.CoinbaseInt:
		return "Coinbase Int"
	case trading.KrakenFutures:
		return "Kraken Futures"
	}
	return string(e)
}

func marketName(m trading.Market) string {
	if m == trading.Perpetual {
		return lang.T("USDT 永续")
	}
	return lang.T("现货")
}

// tradingAccountName is the account's own name, or its exchange's and the
// end of its ID for one not named.
func tradingAccountName(c trading.Config) string {
	if name := strings.TrimSpace(c.Name); name != "" {
		return name
	}
	name := brokerName(c.Exchange)
	if id := c.ID; id != "" {
		name += " " + id[max(len(id)-6, 0):]
	}
	return name
}

// tradingAccountKind is what the account trades and where: the market, demo
// or live, and Bitget's account type.
func tradingAccountKind(c trading.Config) string {
	env := lang.T("实盘")
	if c.Demo {
		env = lang.T("模拟盘")
	}
	kind := marketName(c.Market) + " · " + env
	if c.Exchange == trading.Bitget {
		mode := lang.T("经典账户（v2）")
		if tradingAccountMode(c) == "unified" {
			mode = lang.T("UTA 统一账户（v3）")
		}
		kind += " · " + mode
	}
	return kind
}

func tradingProfileLabel(c trading.Config) string {
	return tradingAccountName(c) + " · " + tradingAccountKind(c)
}

func tradeQueryKind(tab string) bool {
	return tab == "balances" || tab == "orders" || tab == "openorders" || tab == "positions"
}

func (a *application) markTradeAutoQueried(kind string, on bool) {
	s := &a.trading
	switch kind {
	case "balances":
		s.AutoBalance = on
	case "orders":
		s.AutoOrders = on
	case "openorders":
		s.AutoOpenOrders = on
	case "positions":
		s.AutoPositions = on
	}
}

// autoRefreshTradeTab queries a balance/order/position page once when it is
// first opened for the current account. Manual refresh and an account switch
// still work; a failed automatic query is retried the next time the page opens.
func (a *application) autoRefreshTradeTab(kind string) {
	if !tradeQueryKind(kind) {
		return
	}
	s := &a.trading
	if s.Busy || s.Pending != nil {
		return
	}
	var done, auto bool
	switch kind {
	case "balances":
		done, auto = s.BalanceDone, s.AutoBalance
	case "orders":
		done, auto = s.OrderDone, s.AutoOrders
	case "openorders":
		done, auto = s.OpenOrderDone, s.AutoOpenOrders
	case "positions":
		done, auto = s.PositionDone, s.AutoPositions
	}
	if done || auto {
		return
	}
	a.markTradeAutoQueried(kind, true)
	a.post(func() { a.refreshTrading(kind) })
}

func (a *application) refreshTrading(kind string) {
	defer a.publishUI()
	a.syncTradingIdentity()
	s := &a.trading
	if s.Busy {
		return
	}
	id := s.currentIdentity()
	client, err := a.tradingClient(id.Config)
	if err != nil {
		// A client the credentials cannot build is a finished answer, not a
		// failed auto-query to retry on the next frame. Leaving auto clear
		// here re-posts refreshTrading from publishUI forever, which spins
		// the main thread on win.Update until the app hangs. Mark the page
		// done with the error so it shows once and stays put; closing and
		// reopening the dialog, or an account switch, clears the flags and
		// allows a retry.
		a.markTradeAutoQueried(kind, true)
		s.Message = err.Error()
		switch kind {
		case "balances":
			s.Balances, s.BalanceErr, s.BalanceDone = nil, err.Error(), true
		case "orders":
			s.Orders, s.OrderErr, s.OrderDone = nil, err.Error(), true
		case "openorders":
			s.OpenOrders, s.OpenOrderErr, s.OpenOrderDone = nil, err.Error(), true
		case "positions":
			s.Positions, s.PositionErr, s.PositionDone = nil, err.Error(), true
		}
		return
	}
	a.stopTrading()
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	s.stop, s.Busy = cancel, true
	s.operation = kind
	a.markTradeAutoQueried(kind, true)
	gen := s.gen
	switch kind {
	case "balances":
		s.Balances, s.BalanceErr, s.BalanceDone = nil, "", false
	case "orders":
		s.Orders, s.OrderErr, s.OrderDone = nil, "", false
	case "openorders":
		s.OpenOrders, s.OpenOrderErr, s.OpenOrderDone = nil, "", false
	case "positions":
		s.Positions, s.PositionErr, s.PositionDone = nil, "", false
	}
	a.spawn(func() {
		defer cancel()
		var balances []trading.Balance
		var orders []trading.Order
		var positions []trading.Position
		var e error
		switch kind {
		case "balances":
			balances, e = client.Balances(ctx)
		case "orders":
			orders, e = client.Orders(ctx, id.OrderSymbol, id.History)
		case "openorders":
			// The open-orders page always shows every working order on this
			// account: blank symbol (all instruments), history=false (only
			// live orders). It deliberately ignores the order page's symbol
			// filter and history checkbox.
			orders, e = client.Orders(ctx, "", false)
		case "positions":
			positions, e = client.Positions(ctx, id.PositionSymbol)
		}
		a.post(func() {
			defer a.publishUI()
			if gen != s.gen || !s.Open || s.currentIdentity() != id {
				return
			}
			s.Busy, s.stop = false, nil
			message := ""
			if e != nil {
				message = friendlyTradeError(e)
				a.markTradeAutoQueried(kind, false)
			}
			switch kind {
			case "balances":
				s.Balances, s.BalanceErr, s.BalanceDone = balances, message, true
			case "orders":
				s.Orders, s.OrderErr, s.OrderDone = orders, message, true
			case "openorders":
				s.OpenOrders, s.OpenOrderErr, s.OpenOrderDone = orders, message, true
			case "positions":
				s.Positions, s.PositionErr, s.PositionDone = positions, message, true
			}
			s.resultIdentity = id
		})
	})
}

func (a *application) reviewTrade(action tradeAction) {
	defer a.publishUI()
	a.syncTradingIdentity()
	s := &a.trading
	if s.Busy || !s.Enabled {
		return
	}
	if action.Kind != "place" && s.resultIdentity != s.currentIdentity() {
		return
	}
	action.Identity = s.currentIdentity()
	s.Pending, s.Message = &action, ""
}

// tradeReviewUI applies the 下单确认 settings to the exchange-API panel's
// actions, submitting at once when that action's confirmation is off.
func (a *application) tradeReviewUI(action tradeAction) {
	a.reviewTrade(action)
	kind, side := action.Kind, ""
	if action.Kind == "place" {
		side = action.Request.Side
	}
	if a.trading.Pending != nil && !a.realConfirmNeeded(kind, side) {
		a.confirmTrade()
	}
}

func (a *application) confirmTrade() {
	defer a.publishUI()
	s := &a.trading
	p := s.Pending
	if p == nil || s.Busy || !s.Enabled || p.Identity != s.currentIdentity() {
		return
	}
	client, err := a.tradingClient(p.Identity.Config)
	if err != nil {
		s.Message, s.Pending = err.Error(), nil
		return
	}
	action := *p
	a.stopTrading()
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	s.stop, s.Busy, s.Pending, s.Message = cancel, true, nil, ""
	s.operation = "write"
	gen := s.gen
	a.spawn(func() {
		defer cancel()
		var result []trading.Order
		var e error
		switch action.Kind {
		case "place":
			var o trading.Order
			o, e = client.Place(ctx, action.Request)
			if o.ID != "" || o.ClientID != "" {
				result = append(result, o)
			}
		case "cancel":
			e = client.Cancel(ctx, action.Order)
		case "close":
			var o trading.Order
			o, e = client.Close(ctx, action.Position)
			if o.ID != "" || o.ClientID != "" {
				result = append(result, o)
			}
		case "protect":
			result, e = client.Protect(ctx, action.Position, action.SL, action.TP)
		}
		a.post(func() {
			defer a.publishUI()
			if gen != s.gen || s.currentIdentity() != action.Identity {
				return
			}
			s.Busy, s.stop = false, nil
			ids := make([]string, 0, len(result))
			for _, o := range result {
				reference := o.ID
				if o.ClientID != "" {
					reference += " Client ID: " + o.ClientID
				}
				if reference != "" {
					ids = append(ids, strings.TrimSpace(reference))
				}
			}
			if e != nil {
				s.Message = lang.F("操作返回：%s", e)
				if len(ids) > 0 {
					s.Message += " · " + lang.F("已提交订单：%s", strings.Join(ids, ", "))
				}
			} else {
				s.Message = lang.T("操作已提交，请刷新查询最新状态")
				if len(ids) > 0 {
					s.Message += " · " + strings.Join(ids, ", ")
				}
			}
			// A confirmed action invalidates position/order snapshots even when its outcome is unknown.
			// Keep the auto-query flags set so the already-open page does not race the write
			// with a fresh query; the user can still press 刷新查询.
			s.Orders, s.OpenOrders, s.Positions = nil, nil, nil
			s.OrderDone, s.OpenOrderDone, s.PositionDone = false, false, false
			a.markTradeAutoQueried("orders", true)
			a.markTradeAutoQueried("openorders", true)
			a.markTradeAutoQueried("positions", true)
			s.resultIdentity = tradingIdentity{}
		})
	})
}

func (a *application) tradingDialog(t *ui.Theme, k palette) {
	c := ui.Current()
	s := &a.trading
	if !s.Open {
		return
	}
	a.syncTradingIdentity()
	a.autoRefreshTradeTab(s.Tab)
	size := c.Size()
	a.tradingModal("trade-dialog", a.closeTrading, func() bool { return s.Open }, func(backdrop, panel ui.Element) {
		backdrop.Style(mygostyle.Background(mygostyle.RGBA(0, 0, 0, 0.45)))

		panel.Style(mygostyle.Width(func() float32 { return min(900, size.Get().Width-32) })).Style(mygostyle.Height(func() float32 { return min(720, size.Get().Height-48) })).Style(mygostyle.Radius(10), mygostyle.Background(k.bg), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line)).Label(lang.T("交易所 API"))
		ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill)).Children(func() {
			dialogHeader(t, k, "交易所 API", "关闭交易面板", a.closeTrading)
			tradeRegion(a, func() tradeHeaderState {
				return tradeHeaderState{s.Tab, tradingAccountName(s.Config), s.Config.Exchange, s.Config.Market, s.Config.Demo, s.Busy}
			}, func() {
				// The exchange, the account it is on, and the pages.
				ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Padding(0, 24, 0, 24), mygostyle.Gap(12), mygostyle.BorderColor(k.line), mygostyle.BorderWidth(0, 0, 1, 0)).Children(func() {
					ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(12), mygostyle.Align(mygostyle.Center)).Children(func() {
						exchanges := []tradeOption{
							{string(trading.Binance), brokerName(trading.Binance)}, {string(trading.OKX), brokerName(trading.OKX)},
							{string(trading.Bitget), brokerName(trading.Bitget)}, {string(trading.Bybit), brokerName(trading.Bybit)},
							{string(trading.Gate), brokerName(trading.Gate)}, {string(trading.Hyperliquid), brokerName(trading.Hyperliquid)},
							{string(trading.Coinbase), brokerName(trading.Coinbase)}, {string(trading.Kraken), brokerName(trading.Kraken)},
						}
						activeExchange := string(s.Config.Exchange)
						if isKrakenGroup(s.Config.Exchange) {
							activeExchange = string(trading.Kraken)
						} else if isCoinbaseGroup(s.Config.Exchange) {
							activeExchange = string(trading.Coinbase)
						}
						tradeSegments(t, k, "trade-exchange", exchanges, activeExchange, s.Busy, func(ex string) {
							a.chooseTradingProfileByTab(trading.Exchange(ex), s.Config.Market, s.Config.Demo)
						})
						ui.Box().Style(mygostyle.Grow(1))
						ui.Text(tradingAccountName(s.Config)).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600), mygostyle.TextColor(t.Text), mygostyle.SingleLine(true), mygostyle.MinWidth(0))
						ui.Text(marketName(s.Config.Market)).Style(mygostyle.FontSize(12.5), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true), mygostyle.NoShrink(true))
						tradeEnvBadge(k, s.Config.Demo)
					})
					ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(22)).Children(func() {
						for _, tab := range []tradeOption{{"config", "账户配置"}, {"balances", "余额"}, {"orders", "订单"}, {"openorders", "当前挂单"}, {"positions", "持仓"}, {"place", "下单"}} {
							tab := tab
							tradeTab(t, k, "trade-tab-"+tab.id, lang.T(tab.label), s.Tab == tab.id, s.Busy && tab.id != s.Tab).OnClick(func() {
								s.Tab = tab.id
								s.Pending = nil
								a.publishUI()
								a.autoRefreshTradeTab(tab.id)
							})
						}
					})
				})
			})
			ui.ScrollView().Key("trade-body").Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(0)).Children(func() {
				ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(18, 24, 20, 24), mygostyle.Gap(12)).Children(func() {
					tradeRegion(a, func() tradePageState {
						return tradePageState{s.Tab, s.Config.ID, s.Config.Exchange, s.Config.Market, s.Config.Demo, s.Config.AccountMode, s.Side, s.Kind, s.MarginMode, s.PositionSide, s.QuantityUnit, s.History, s.Busy, s.Pending, firstTradeRow(s.Profiles)}
					}, func() {
						if s.Pending != nil {
							a.tradeConfirmation(t, k)
							return
						}
						switch s.Tab {
						case "config":
							a.tradeConfigView(t, k)
						case "place":
							a.tradeOrderView(t, k)
						default:
							a.tradeQueryView(t, k)
						}
					})
				})
			})
			ui.Column().Key("trade-footer").Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Padding(10, 24), mygostyle.Gap(6), mygostyle.Background(k.field), mygostyle.BorderColor(k.line), mygostyle.BorderWidth(1, 0, 0, 0)).Children(func() {
				tradeRegion(a, func() tradeFooterState { return tradeFooterState{s.Busy, s.Enabled, s.Message} }, func() {
					if s.Busy {
						ui.Text(lang.T("正在请求交易所…")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))
					}
					if s.Message != "" {
						ui.Text(s.Message).Style(mygostyle.FontSize(12), mygostyle.MaxWidth(820))
					}
					ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(12), mygostyle.Align(mygostyle.Center)).Children(func() {
						enabledValue := ui.NewSignal(s.Enabled)
						ui.Checkbox(enabledValue, lang.T("本次会话启用交易")).OnChange(func() { s.Enabled = enabledValue.Peek(); a.publishUI() }).Key("trade-enable").Disabled(s.Busy)
						if !s.Enabled {
							ui.Text(lang.T("不勾选时只能查询，不能下单、撤单或平仓")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.Grow(1), mygostyle.MinWidth(0))
						}
					})
				})
			})
		})
	})
}

type tradeHeaderState struct {
	tab, name  string
	exchange   trading.Exchange
	market     trading.Market
	demo, busy bool
}
type tradeFooterState struct {
	busy, enabled bool
	message       string
}
type tradePageState struct {
	tab, id                                         string
	exchange                                        trading.Exchange
	market                                          trading.Market
	demo                                            bool
	accountMode, side, kind, margin, position, unit string
	history, busy                                   bool
	pending                                         *tradeAction
	profiles                                        *trading.Config
}

func firstTradeRow[T any](rows []T) *T {
	if len(rows) == 0 {
		return nil
	}
	return &rows[0]
}

// tradeOption is one choice of a segmented control: what it is kept as, and
// what it shows.
type tradeOption struct{ id, label string }

// tradeSegments is a segmented control: the choices side by side in one
// field, the chosen one raised on it. It calls choose when a different choice is clicked.
// Callers translate the labels.
func tradeSegments(t *ui.Theme, k palette, key string, opts []tradeOption, cur string, off bool, choose func(string)) {
	ui.Row().Style(mygostyle.NoShrink(true), mygostyle.Padding(2), mygostyle.Gap(2), mygostyle.Radius(7), mygostyle.Background(k.field)).Children(func() {
		for _, o := range opts {
			b := ui.ButtonBase().Key(key+"-"+o.id).Style(mygostyle.Height(28), mygostyle.Padding(0, 14, 0, 14), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(5)).Label(o.label)
			ink, weight := t.TextMuted, 500
			switch {
			case off:
				b.Disabled(true)
				ink = t.TextMuted.Alpha(0.5)
			case o.id == cur:
				b.Style(mygostyle.Background(k.bg), mygostyle.Shadow(mygostyle.BoxShadow{Y: 1, Blur: 2, Color: mygostyle.RGBA(0, 0, 0, 0.12)}))
				ink, weight = t.Text, 600
			}
			if !off {
				b.Style(mygostyle.Cursor(mygostyle.CursorPointer))
			}
			tradeChoiceLabel(b, o.label, 12.5, weight, ink, t.Text, !off && o.id != cur)
			if !off && o.id != cur {
				b.OnClick(func() { choose(o.id) })
			}
		}
	})
}

// tradeChoiceLabel follows the button's hover even over the padding around its text.
func tradeChoiceLabel(button ui.Element, label string, size float32, weight int, ink, hoverInk mygostyle.Color, interactive bool) ui.Element {
	color := ui.NewSignal(ink)
	if interactive {
		button.OnHover(func(over bool) {
			if over {
				color.Set(hoverInk)
			} else {
				color.Set(ink)
			}
		})
	}
	var text ui.Element
	button.Children(func() {
		text = ui.Text(label).Style(mygostyle.FontSize(size), mygostyle.FontWeight(mygostyle.Weight(weight)), mygostyle.TextColor(color), mygostyle.SingleLine(true), mygostyle.NoShrink(true))
	})
	return text
}

// tradeTab is one of the dialog's pages, underlined when shown.
func tradeTab(t *ui.Theme, k palette, key, label string, chosen, off bool) ui.Element {
	b := ui.ButtonBase().Key(key).Style(mygostyle.Height(38), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center)).Label(label)
	ink, weight := t.TextMuted, 500
	switch {
	case off:
		b.Disabled(true)
		ink = t.TextMuted.Alpha(0.5)
	case chosen:
		ink, weight = k.accent, 600
	}
	if !off {
		b.Style(mygostyle.Cursor(mygostyle.CursorPointer))
	}
	tradeChoiceLabel(b, label, 13.5, weight, ink, t.Text, !off && !chosen)
	return b.Disabled(off || chosen).Children(func() {
		if chosen {
			ui.Box().Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Left(0), mygostyle.Right(0), mygostyle.Bottom(0), mygostyle.Height(2), mygostyle.Radius(1), mygostyle.Background(k.accent))
		}
	})
}

// tradeEnvBadge says whether the account trades on the demo or for real.
func tradeEnvBadge(k palette, demo bool) {
	text, ink := lang.T("实盘"), k.down
	if demo {
		text, ink = lang.T("模拟盘"), k.amber
	}
	ui.Text(text).Style(mygostyle.FontSize(11.5), mygostyle.FontWeight(600), mygostyle.TextColor(ink), mygostyle.Background(ink.Alpha(0.12)), mygostyle.Padding(3, 8), mygostyle.Radius(4), mygostyle.NoShrink(true))
}

// tradeHeading titles a part of a page, with what it is for under it.
func tradeHeading(t *ui.Theme, title, hint string) {
	ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(3)).Children(func() {
		ui.Text(lang.T(title)).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600), mygostyle.TextColor(t.Text))
		if hint != "" {
			ui.Text(lang.T(hint)).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))
		}
	})
}

// tradeField is a form's row: its name in the column of names, and the
// controls beside it.
func tradeField(t *ui.Theme, name string, controls func()) {
	ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(36), mygostyle.Gap(12), mygostyle.Align(mygostyle.Center)).Children(func() {
		ui.Text(lang.T(name)).Style(mygostyle.FontSize(12.5), mygostyle.TextColor(t.TextMuted), mygostyle.Width(96), mygostyle.NoShrink(true), mygostyle.SingleLine(true))
		ui.Row().Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center)).Children(controls)
	})
}

// tradeTextInput is a form's text box, a password's hidden.
func (a *application) tradeTextInput(k palette, key, label string, value *string, password, readOnly bool) *ui.TextInputElement {
	text := modelValue(a, func() string { return *value })
	in := ui.TextInput(text).OnChange(func() {
		*value = text.Peek()
		if a.trading.Open {
			a.syncTradingIdentity()
		}
		a.publishUI()
	})
	in.Password(password).Key(key).Style(mygostyle.Height(32), mygostyle.FontSize(13), mygostyle.Background(k.field)).Label(lang.T(label)).ReadOnly(readOnly)
	return in
}

func (a *application) tradeInput(k palette, key, label string, value *string, password, readOnly bool) {
	ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(12), mygostyle.Align(mygostyle.Center)).Children(func() {
		ui.Text(lang.T(label)).Style(mygostyle.Width(140), mygostyle.NoShrink(true), mygostyle.FontSize(12))
		a.tradeTextInput(k, key, label, value, password, readOnly).Style(mygostyle.Grow(1), mygostyle.MinWidth(0))
	})
}

// tradeConfigView is the saved accounts on the left, and the one chosen's
// form on the right.
func (a *application) tradeConfigView(t *ui.Theme, k palette) {
	s := &a.trading
	ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(24), mygostyle.Align(mygostyle.Start)).Children(func() {
		ui.Column().Style(mygostyle.Width(236), mygostyle.NoShrink(true), mygostyle.Gap(8)).Children(func() {
			tradeHeading(t, "已保存的交易账户", "选择一个账户进行编辑；图表真实交易使用默认账户。")
			chosen, hasDefault := trading.DefaultConfig(s.Profiles)
			if len(s.Profiles) == 0 {
				ui.Text(lang.T("还没有账户，点下面的「新增 API 账户」开始。")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.Padding(12), mygostyle.Radius(6), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line), mygostyle.Width(mygostyle.Fill))
			}
			for _, p := range s.Profiles {
				isDefault := hasDefault && trading.ProfileID(p) == trading.ProfileID(chosen)
				a.tradeAccountRow(t, k, p, trading.ProfileID(p) == trading.ProfileID(s.Config), isDefault).OnClick(func() {
					a.selectTradingProfile(p)
				})
			}
			if len(s.Profiles) > 1 && !hasDefault {
				ui.Text(lang.T("已配置多个账户，请选择一个默认账户用于图表真实交易")).Style(mygostyle.FontSize(12), mygostyle.TextColor(k.amber))
			}
			ui.Button(lang.T("新增 API 账户")).Key("trade-new-profile").Disabled(s.Busy).OnClick(func() {
				a.newTradingProfile()
			})
		})
		ui.Box().Style(mygostyle.Width(1), mygostyle.AlignSelf(mygostyle.Stretch), mygostyle.Background(k.line), mygostyle.NoShrink(true))
		ui.Column().Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Gap(10)).Children(func() {
			tradeHeading(t, "账户参数", "市场与环境须与交易所实际账户一致。")
			tradeField(t, "账户名称", func() {
				a.tradeTextInput(k, "trade-profile-name", "账户名称", &s.Config.Name, false, s.Busy).Style(mygostyle.Grow(1), mygostyle.MinWidth(0))
			})
			tradeField(t, "市场", func() {
				markets := []tradeOption{{string(trading.Spot), lang.T("现货")}, {string(trading.Perpetual), lang.T("USDT 永续")}}
				tradeSegments(t, k, "trade-market", markets, string(s.Config.Market), s.Busy, func(m string) {
					a.chooseTradingProfile(s.Config.Exchange, trading.Market(m), s.Config.Demo)
				})
			})
			tradeField(t, "环境", func() {
				envs := []tradeOption{{"demo", lang.T("模拟盘")}, {"live", lang.T("实盘")}}
				cur := "live"
				if s.Config.Demo {
					cur = "demo"
				}
				tradeSegments(t, k, "trade-env", envs, cur, s.Busy, func(env string) {
					a.chooseTradingProfile(s.Config.Exchange, s.Config.Market, env == "demo")
				})
			})
			if s.Config.Exchange == trading.Bitget {
				tradeField(t, "账户类型", func() {
					modes := []tradeOption{{"classic", lang.T("经典账户（v2）")}, {"unified", lang.T("UTA 统一账户（v3）")}}
					tradeSegments(t, k, "trade-account-mode", modes, tradingAccountMode(s.Config), s.Busy, func(mode string) {
						a.chooseTradingAccountMode(mode)
					})
				})
				ui.Text(lang.T("选择与 Bitget API Key 所属账户一致的账户类型，两类账户的密钥分别保存。")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.Padding(0, 0, 0, 108))
			}

			ui.Box().Style(mygostyle.Height(8))
			tradeHeading(t, "API 密钥", "密钥仅保存在本机独立账户文件，不随图表配置导出或同步。")
			tradeField(t, "API Key", func() {
				a.tradeTextInput(k, "trade-api-key", "API Key", &s.Config.APIKey, false, s.Busy).Style(mygostyle.Grow(1), mygostyle.MinWidth(0))
			})
			tradeField(t, "API Secret", func() {
				a.tradeTextInput(k, "trade-secret", "API Secret", &s.Config.Secret, true, s.Busy).Style(mygostyle.Grow(1), mygostyle.MinWidth(0))
			})
			if s.Config.Exchange != trading.Binance {
				tradeField(t, "API Passphrase", func() {
					a.tradeTextInput(k, "trade-passphrase", "API Passphrase", &s.Config.Passphrase, true, s.Busy).Style(mygostyle.Grow(1), mygostyle.MinWidth(0))
				})
			}
			if label, url := apiApplyLink(s.Config.Exchange); url != "" {
				ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(5), mygostyle.Align(mygostyle.Center), mygostyle.Padding(4, 0, 0, 108)).Children(func() {
					ui.Text(lang.T("还没有 API Key？")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))
					ui.Link(lang.T("申请 API")+" · "+lang.T(label), url)
				})
			}
			ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(10), mygostyle.Padding(8, 0, 0, 0)).Children(func() {
				ui.Box().Style(mygostyle.Grow(1))
				ui.Button(lang.T("设为默认交易账户")).Key("trade-default-profile").Disabled(s.Busy).OnClick(func() {
					a.setDefaultTradingProfile()
				})
				ui.PrimaryButton(lang.T("保存账户配置")).Key("trade-save").Disabled(s.Busy).OnClick(func() {
					a.saveTradingProfile()
				})
			})
		})
	})
}

// tradeAccountRow is a saved account in the list: its name, what it trades
// and the default's badge. It answers a click.
func (a *application) tradeAccountRow(t *ui.Theme, k palette, p trading.Config, chosen, isDefault bool) ui.Element {
	row := ui.ButtonBase().Key("trade-profile-"+trading.ProfileID(p)).Style(mygostyle.Direction(mygostyle.Vertical), mygostyle.Width(mygostyle.Fill), mygostyle.Padding(8, 10), mygostyle.Gap(2), mygostyle.Radius(6)).
		Label(tradingProfileLabel(p))
	switch {
	case chosen:
		row.Style(mygostyle.Background(k.chosen), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.accent.Alpha(0.5)))
	default:
		row.Style(mygostyle.Hover(mygostyle.Background(k.hover)))

		row.Style(mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line))
	}
	if !a.trading.Busy {
		row.Style(mygostyle.Cursor(mygostyle.CursorPointer))
	}
	row.Children(func() {
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(6), mygostyle.Align(mygostyle.Center)).Children(func() {
			ui.Text(tradingAccountName(p)).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600), mygostyle.TextColor(t.Text), mygostyle.SingleLine(true), mygostyle.Grow(1), mygostyle.MinWidth(0))
			if isDefault {
				ui.Text(lang.T("默认")).Style(mygostyle.FontSize(11), mygostyle.FontWeight(600), mygostyle.TextColor(k.accent), mygostyle.Background(k.accent.Alpha(0.12)), mygostyle.Padding(2, 6), mygostyle.Radius(4), mygostyle.NoShrink(true))
			}
		})
		ui.Text(brokerName(p.Exchange)+" · "+tradingAccountKind(p)).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
	})
	return row.Disabled(a.trading.Busy || chosen)
}

func tradeSymbolExample(cfg trading.Config) string {
	example := "BTCUSDT"
	switch cfg.Exchange {
	case trading.OKX:
		example = "BTC-USDT"
		if cfg.Market == trading.Perpetual {
			example = "BTC-USDT-SWAP"
		}
	case trading.Gate:
		example = "BTC_USDT"
	case trading.Coinbase:
		example = "BTC-USDC"
	case trading.Kraken:
		example = "XBTUSD"
	case trading.CoinbaseInt:
		example = "BTC_USDC-PERPETUAL"
	case trading.KrakenFutures:
		example = "PF_XBTUSD"
	}
	return example
}

// tradeSymbolInput is the exchange's own code of the market asked about, with
// an example of how the exchange writes it.
func (a *application) tradeSymbolInput(t *ui.Theme, k palette) {
	s := &a.trading
	example := "BTCUSDT"
	if s.Config.Exchange == trading.OKX {
		example = "BTC-USDT"
		if s.Config.Market == trading.Perpetual {
			example = "BTC-USDT-SWAP"
		}
	}
	a.tradeTextInput(k, "trade-symbol", "交易所原生品种代码", &s.Symbol, false, s.Busy).Placeholder(example).Style(mygostyle.Width(200))
	ui.Text(lang.F("代码示例：%s", example)).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
}

// tradeOrderSymbolInput filters the order page. It starts empty: a blank
// field means every instrument the venue is willing to return.
func (a *application) tradeOrderSymbolInput(t *ui.Theme, k palette) {
	s := &a.trading
	example := tradeSymbolExample(s.Config)
	orderSymbolSig := ui.NewSignal(s.OrderSymbol)
	ui.TextInput(orderSymbolSig).OnChange(func() { s.OrderSymbol = orderSymbolSig.Peek() }).Placeholder(lang.T("留空查询所有订单")).Key("trade-order-symbol").
		Style(mygostyle.Width(200), mygostyle.Height(30), mygostyle.FontSize(12), mygostyle.Background(k.field)).Label(lang.T("订单品种筛选"))
	ui.Text(lang.F("留空查询所有订单；填写交易所原生品种代码则只显示该标的，如 %s", example)).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
}

// tradePositionSymbolInput filters only the positions page. An empty field
// queries every open position instead of one native symbol.
func (a *application) tradePositionSymbolInput(t *ui.Theme, k palette) {
	s := &a.trading
	posSymbolSig := ui.NewSignal(s.PositionSymbol)
	ui.TextInput(posSymbolSig).OnChange(func() { s.PositionSymbol = posSymbolSig.Peek() }).Placeholder(lang.T("留空查询全部持仓")).Key("trade-position-symbol").
		Style(mygostyle.Width(200), mygostyle.Height(30), mygostyle.FontSize(12), mygostyle.Background(k.field)).Label(lang.T("持仓品种筛选"))
	ui.Text(lang.T("留空显示所有持仓；填写交易所原生品种代码则只显示该标的")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
}

// tradeWords are the exchanges' words for sides, order types and margin, as
// the dialog shows them.
var tradeWords = map[string]string{
	"buy": "买入", "sell": "卖出", "long": "多", "short": "空", "net": "单向", "both": "单向",
	"market": "市价", "limit": "限价", "cross": "全仓", "crossed": "全仓", "isolated": "逐仓",
	"stop_market": "止损市价", "take_market": "止盈市价", "stop_limit": "止损限价", "take_limit": "止盈限价", "tpsl": "止盈止损",
}

func tradeWord(s string) string {
	if w, ok := tradeWords[strings.ToLower(s)]; ok {
		return lang.T(w)
	}
	return s
}

// tradeSideInk is the colour of a side: buying and long up, selling and short down.
func tradeSideInk(t *ui.Theme, k palette, side string) mygostyle.Color {
	switch strings.ToLower(side) {
	case "buy", "long":
		return k.up
	case "sell", "short":
		return k.down
	}
	return t.Text
}

// tradeCol is a column of a table: its title and width, 0 to take what is
// left, and numbers set to its right edge.
type tradeCol struct {
	title string
	w     float32
	num   bool
}

// tradeTable lays out the columns' titles, then each row as row builds its cells
// with cell, in the columns' order.
func tradeTable(t *ui.Theme, k palette, key string, cols []tradeCol, rows int, row func(i int, cell func(col int, body func()))) {
	place := func(col int, body func()) {
		box := ui.Row().Style(mygostyle.MinWidth(0), mygostyle.Align(mygostyle.Center))
		if w := cols[col].w; w > 0 {
			box.Style(mygostyle.Width(w), mygostyle.Shrink(0))
		} else {
			// The leading elastic column carries the symbol/asset/account
			// name. Give it a small floor so a narrow window (or one extra
			// fixed column such as leverage) cannot collapse it to a sliver
			// that ClipX renders empty.
			box.Style(mygostyle.Grow(1), mygostyle.MinWidth(72))
		}
		if cols[col].num {
			box.Style(mygostyle.Justify(mygostyle.End))
		}
		box.Children(body)
	}
	ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Radius(8), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line), mygostyle.Overflow(mygostyle.ClipX)).Children(func() {
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(34), mygostyle.Padding(0, 14), mygostyle.Gap(12), mygostyle.Align(mygostyle.Center), mygostyle.Background(k.field)).Children(func() {
			for i, col := range cols {
				place(i, func() {
					ui.Text(lang.T(col.title)).Style(mygostyle.FontSize(11.5), mygostyle.FontWeight(600), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
				})
			}
		})
		for i := range rows {
			ui.Row().Key(fmt.Sprintf("%s-%d", key, i)).Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(44), mygostyle.Padding(6, 14), mygostyle.Gap(12), mygostyle.Align(mygostyle.Center), mygostyle.BorderColor(k.line), mygostyle.BorderWidth(1, 0, 0, 0)).Children(func() { row(i, place) })
		}
	})
}

// tradeCellText is a table cell's text, numbers in even figures.
func tradeCellText(text string, ink mygostyle.Color) {
	ui.Text(text).Style(mygostyle.FontSize(12.5), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(ink), mygostyle.SingleLine(true))
}

// tradeLeverageText renders the exchange-reported leverage on a position row.
// Spot positions and venues that omit the field show a dash rather than a
// misleading 0x or 1x.
func tradeLeverageText(s string) string {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || v <= 0 {
		return "—"
	}
	return leverageText(v)
}

// tradeEmpty is what a page shows with nothing to list.
func tradeEmpty(t *ui.Theme, k palette, text string) {
	ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(96), mygostyle.Justify(mygostyle.Center), mygostyle.Align(mygostyle.Center), mygostyle.Radius(8), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line)).Children(func() {
		ui.Text(text).Style(mygostyle.FontSize(12.5), mygostyle.TextColor(t.TextMuted))
	})
}

func (a *application) tradeQueryView(t *ui.Theme, k palette) {
	s := &a.trading
	ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(12), mygostyle.Align(mygostyle.Center)).Children(func() {
		switch s.Tab {
		case "positions":
			a.tradePositionSymbolInput(t, k)
		case "orders":
			a.tradeOrderSymbolInput(t, k)
		case "place":
			a.tradeSymbolInput(t, k)
		}
		if s.Tab == "orders" {
			historyValue := ui.NewSignal(s.History)
			ui.Checkbox(historyValue, lang.T("查询近期历史订单")).OnChange(func() { s.History = historyValue.Peek(); a.syncTradingIdentity(); a.publishUI() }).Key("trade-history").Disabled(s.Busy)
		}
		if s.Tab == "openorders" {
			ui.Text(lang.T("显示全部品种的当前有效挂单")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true), mygostyle.MinWidth(0))
		}
		ui.Box().Style(mygostyle.Grow(1))
		if s.Tab == "orders" {
			ui.Button(lang.T("导出 Excel")).Key("trade-export-excel").Disabled(s.Busy || len(s.Orders) == 0).Label(lang.T("把当前查询到的订单导出为 Excel 文件")).OnClick(func() { a.post(func() { a.exportExchangeAPIOrdersExcel() }) })
		}
		ui.Button(lang.T("刷新查询")).Key("trade-refresh").Disabled(s.Busy).OnClick(func() {
			kind := s.Tab
			a.refreshTrading(kind)
		})
	})
	tradeRegion(a, func() tradeQueryState {
		return tradeQueryState{s.BalanceDone, s.OrderDone, s.OpenOrderDone, s.PositionDone, s.BalanceErr, s.OrderErr, s.OpenOrderErr, s.PositionErr, firstTradeRow(s.Balances), firstTradeRow(s.Orders), firstTradeRow(s.OpenOrders), firstTradeRow(s.Positions)}
	}, func() {
		queryErr := func(err string, none bool) bool {
			if err == "" {
				return false
			}
			ui.Text(lang.F("查询不完整：%s", err)).Style(mygostyle.FontSize(12.5), mygostyle.TextColor(k.down))
			return none
		}
		switch s.Tab {
		case "balances":
			if queryErr(s.BalanceErr, len(s.Balances) == 0) {
				return
			}
			switch {
			case !s.BalanceDone:
				tradeEmpty(t, k, lang.T("点击刷新查询账户数据"))
			case len(s.Balances) == 0:
				tradeEmpty(t, k, lang.T("没有非零余额"))
			default:
				cols := []tradeCol{{"资产", 0, false}, {"可用", 160, true}, {"冻结", 160, true}, {"总额", 160, true}}
				tradeTable(t, k, "trade-balance", cols, len(s.Balances), func(i int, cell func(int, func())) {
					b := s.Balances[i]
					cell(0, func() {
						ui.Text(b.Asset).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600), mygostyle.SingleLine(true))
					})
					cell(1, func() { tradeCellText(b.Free, t.Text) })
					cell(2, func() { tradeCellText(b.Locked, t.TextMuted) })
					cell(3, func() { tradeCellText(b.Total, t.Text) })
				})
			}
		case "orders":
			if queryErr(s.OrderErr, len(s.Orders) == 0) {
				return
			}
			switch {
			case !s.OrderDone:
				tradeEmpty(t, k, lang.T("点击刷新查询账户数据"))
			case len(s.Orders) == 0:
				tradeEmpty(t, k, lang.T("没有订单"))
			default:
				pnlByOrder := computeRealStats(s.Config.Exchange, s.Orders, 0, 0).PnLByOrder
				cols := []tradeCol{{"时间", 90, false}, {"品种", 132, false}, {"方向", 40, false}, {"类型", 46, false}, {"数量", 56, true}, {"已成交", 56, true},
					{"价格", 64, true}, {"触发价", 60, true}, {"状态", 50, false}, {"盈亏", 64, true}, {"", tradeButtonsW(t, "撤单"), true}}
				tradeTable(t, k, "trade-order", cols, len(s.Orders), func(i int, cell func(int, func())) {
					o := s.Orders[i]
					cell(0, func() {
						ui.Text(trading.OrderTimeCompact(o.Time)).Style(mygostyle.FontSize(11.5), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true)).Tooltip(trading.OrderTimeText(o.Time))
					})
					cell(1, func() {
						ui.Column().Style(mygostyle.MinWidth(0), mygostyle.Gap(2)).Children(func() {
							ui.Text(o.Symbol).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600), mygostyle.SingleLine(true))
							ui.Text(o.ID).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true)).Tooltip(o.ID)
							if o.ClientID != "" {
								id := "Client ID: " + o.ClientID
								ui.Text(id).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true)).Tooltip(id)
							}
						})
					})
					cell(2, func() { tradeCellText(tradeWord(o.Side), tradeSideInk(t, k, o.Side)) })
					kind := tradeWord(o.Type)
					if o.Algo {
						kind = lang.T("条件订单")
					}
					cell(3, func() { tradeCellText(kind, t.Text) })
					cell(4, func() {
						tradeCellText(trading.BaseAmount(s.Config.Exchange, s.Config.Market, o.Symbol, o.Amount), t.Text)
					})
					cell(5, func() {
						tradeCellText(trading.BaseAmount(s.Config.Exchange, s.Config.Market, o.Symbol, o.Filled), t.TextMuted)
					})
					cell(6, func() { tradeCellText(cmp.Or(trading.DisplayPrice(o), "—"), t.Text) })
					cell(7, func() { tradeCellText(cmp.Or(o.TriggerPrice, "—"), t.Text) })
					cell(8, func() { tradeCellText(o.Status, t.TextMuted) })
					cell(9, func() {
						if v, ok := pnlByOrder[o.ID]; ok && v != 0 {
							tradeCellText(fmt.Sprintf("%+.6g", v), k.move(v))
						} else {
							tradeCellText("—", t.TextMuted)
						}
					})
					cell(10, func() {
						if !s.History {
							ui.Button(lang.T("撤单")).Key("trade-cancel-" + strconv.Itoa(i)).Disabled(modelValue(a, func() bool { return !s.Enabled || s.Busy })).OnClick(func() {
								a.tradeReviewUI(tradeAction{Kind: "cancel", Order: o})
							})
						}
					})
				})
			}
		case "openorders":
			if queryErr(s.OpenOrderErr, len(s.OpenOrders) == 0) {
				return
			}
			switch {
			case !s.OpenOrderDone:
				tradeEmpty(t, k, lang.T("点击刷新查询账户数据"))
			case len(s.OpenOrders) == 0:
				tradeEmpty(t, k, lang.T("当前没有有效挂单"))
			default:
				cols := []tradeCol{{"时间", 90, false}, {"品种", 132, false}, {"方向", 40, false}, {"类型", 46, false}, {"数量", 56, true}, {"已成交", 56, true},
					{"价格", 64, true}, {"触发价", 60, true}, {"状态", 50, false}, {"", tradeButtonsW(t, "撤单"), true}}
				tradeTable(t, k, "trade-openorder", cols, len(s.OpenOrders), func(i int, cell func(int, func())) {
					o := s.OpenOrders[i]
					cell(0, func() {
						ui.Text(trading.OrderTimeCompact(o.Time)).Style(mygostyle.FontSize(11.5), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true)).Tooltip(trading.OrderTimeText(o.Time))
					})
					cell(1, func() {
						ui.Column().Style(mygostyle.MinWidth(0), mygostyle.Gap(2)).Children(func() {
							ui.Text(o.Symbol).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600), mygostyle.SingleLine(true))
							ui.Text(o.ID).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true)).Tooltip(o.ID)
							if o.ClientID != "" {
								id := "Client ID: " + o.ClientID
								ui.Text(id).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true)).Tooltip(id)
							}
						})
					})
					cell(2, func() { tradeCellText(tradeWord(o.Side), tradeSideInk(t, k, o.Side)) })
					kind := tradeWord(o.Type)
					if o.Algo {
						kind = lang.T("条件订单")
					}
					cell(3, func() { tradeCellText(kind, t.Text) })
					cell(4, func() {
						tradeCellText(trading.BaseAmount(s.Config.Exchange, s.Config.Market, o.Symbol, o.Amount), t.Text)
					})
					cell(5, func() {
						tradeCellText(trading.BaseAmount(s.Config.Exchange, s.Config.Market, o.Symbol, o.Filled), t.TextMuted)
					})
					cell(6, func() { tradeCellText(cmp.Or(trading.DisplayPrice(o), "—"), t.Text) })
					cell(7, func() { tradeCellText(cmp.Or(o.TriggerPrice, "—"), t.Text) })
					cell(8, func() { tradeCellText(o.Status, t.TextMuted) })
					cell(9, func() {
						ui.Button(lang.T("撤单")).Key("trade-open-cancel-" + strconv.Itoa(i)).Disabled(modelValue(a, func() bool { return !s.Enabled || s.Busy })).OnClick(func() {
							a.tradeReviewUI(tradeAction{Kind: "cancel", Order: o})
						})
					})
				})
			}
		default:
			if s.Config.Market == trading.Spot {
				tradeEmpty(t, k, lang.T("现货资产请在余额中查看"))
				return
			}
			if queryErr(s.PositionErr, len(s.Positions) == 0) {
				return
			}
			switch {
			case !s.PositionDone:
				tradeEmpty(t, k, lang.T("点击刷新查询账户数据"))
				return
			case len(s.Positions) == 0:
				tradeEmpty(t, k, lang.T("没有持仓"))
				return
			}
			cols := []tradeCol{{"品种", 0, false}, {"方向", 40, false}, {"数量", 62, true}, {"保证金", 46, false}, {"杠杆", 42, true}, {"开仓价", 68, true},
				{"标记价", 68, true}, {"强平价", 72, true}, {"未实现盈亏", 72, true}, {"", tradeButtonsW(t, "平仓", "设置止盈止损"), true}}
			tradeTable(t, k, "trade-position", cols, len(s.Positions), func(i int, cell func(int, func())) {
				p := s.Positions[i]
				cell(0, func() {
					ui.Text(p.Symbol).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600), mygostyle.SingleLine(true))
				})
				cell(1, func() { tradeCellText(tradeWord(p.Side), tradeSideInk(t, k, p.Side)) })
				cell(2, func() {
					tradeCellText(trading.BaseAmount(s.Config.Exchange, s.Config.Market, p.Symbol, p.Amount), t.Text)
				})
				cell(3, func() { tradeCellText(tradeWord(p.MarginMode), t.TextMuted) })
				cell(4, func() { tradeCellText(tradeLeverageText(p.Leverage), t.Text) })
				cell(5, func() { tradeCellText(p.EntryPrice, t.Text) })
				cell(6, func() { tradeCellText(p.MarkPrice, t.Text) })
				cell(7, func() { tradeCellText(cmp.Or(p.LiquidationPrice, "—"), t.TextMuted) })
				pnl := t.Text
				if v, err := strconv.ParseFloat(p.UnrealizedPnL, 64); err == nil && v != 0 {
					pnl = k.move(v)
				}
				cell(8, func() { tradeCellText(p.UnrealizedPnL, pnl) })
				cell(9, func() {
					ui.Row().Style(mygostyle.Gap(6)).Children(func() {
						ui.Button(lang.T("平仓")).Key("trade-close-" + strconv.Itoa(i)).Disabled(modelValue(a, func() bool { return !s.Enabled || s.Busy })).OnClick(func() {
							a.tradeReviewUI(tradeAction{Kind: "close", Position: p})
						})
						ui.Button(lang.T("设置止盈止损")).Key("trade-protect-" + strconv.Itoa(i)).Disabled(modelValue(a, func() bool {
							return !s.Enabled || s.Busy || (strings.TrimSpace(s.SL) == "" && strings.TrimSpace(s.TP) == "")
						})).OnClick(func() {
							a.tradeReviewUI(tradeAction{Kind: "protect", Position: p, SL: s.SL, TP: s.TP})
						})
					})
				})
			})
			// The levels 设置止盈止损 puts on a position.
			ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8), mygostyle.Padding(12, 14), mygostyle.Radius(8), mygostyle.Background(k.field)).Children(func() {
				ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(12), mygostyle.Align(mygostyle.Center)).Children(func() {
					ui.Text(lang.T("止损触发价")).Style(mygostyle.FontSize(12.5), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
					a.tradeTextInput(k, "trade-stop-loss", "止损触发价", &s.SL, false, s.Busy).Style(mygostyle.Width(150), mygostyle.Background(k.bg))
					ui.Text(lang.T("止盈触发价")).Style(mygostyle.FontSize(12.5), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
					a.tradeTextInput(k, "trade-take-profit", "止盈触发价", &s.TP, false, s.Busy).Style(mygostyle.Width(150), mygostyle.Background(k.bg))
				})
				ui.Text(lang.T("止盈止损独立提交，部分成功时请按返回的订单号核对。重复设置会新增条件单。")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))
			})
		}
	})
}

type tradeQueryState struct {
	balanceDone, orderDone, openOrderDone, positionDone bool
	balanceErr, orderErr, openOrderErr, positionErr     string
	balance                                             *trading.Balance
	order, openOrder                                    *trading.Order
	position                                            *trading.Position
}

// normalizeTradeQuoteKey maps venue spellings such as BTC-USDT-SWAP,
// BTC_USDT and PF_XBTUSD onto the chart symbols used by the quote cache.
func normalizeTradeQuoteKey(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	s = strings.TrimPrefix(s, "PF_")
	s = strings.TrimPrefix(s, "PI_")
	s = strings.NewReplacer("-", "", "_", "", ":", "").Replace(s)
	for _, suffix := range []string{"PERPETUAL", "SWAP", "PERP"} {
		s = strings.TrimSuffix(s, suffix)
	}
	return s
}

func (a *application) tradeMarketPrice(symbol string) (float64, bool) {
	if q, ok := a.quotes[strings.TrimSpace(symbol)]; ok && validPrice(q.Last) {
		return q.Last, true
	}
	want := normalizeTradeQuoteKey(symbol)
	for key, q := range a.quotes {
		if normalizeTradeQuoteKey(key) == want && validPrice(q.Last) {
			return q.Last, true
		}
	}
	return 0, false
}

func tradeQuoteCurrency(symbol string) string {
	s := normalizeTradeQuoteKey(symbol)
	for _, cur := range []string{"USDC", "USDT", "USD"} {
		if strings.HasSuffix(s, cur) {
			return cur
		}
	}
	return lang.T("计价币")
}

func trimDecimal(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '.'); i >= 0 {
		frac := strings.TrimRight(s[i+1:], "0")
		s = s[:i]
		if frac != "" {
			s += "." + frac
		}
	}
	if s == "" || s == "-" {
		return "0"
	}
	return s
}

// tradeOrderRequest builds the request from the API panel's user-facing
// units. Users enter base coins or a quote-currency budget; only the wire
// amount is converted to contract counts for venues that trade in contracts.
// The display amount is kept separately so the confirmation never asks the
// user to approve an opaque contract count.
func (a *application) tradeOrderRequest() (trading.OrderRequest, string, string, error) {
	s := &a.trading
	cfg := s.Config
	symbol := strings.TrimSpace(s.Symbol)
	input := strings.TrimSpace(s.Amount)
	unit := strings.TrimSpace(s.QuantityUnit)
	if unit == "" {
		unit = "base"
	}
	quoteUnit := unit == "quote"
	r := trading.OrderRequest{Symbol: symbol, Side: s.Side, Type: s.Kind, Amount: input}
	if cfg.Market == trading.Perpetual {
		r.MarginMode, r.PositionSide = s.MarginMode, s.PositionSide
	}
	if s.Kind == "limit" {
		r.Price = strings.TrimSpace(s.Price)
	}
	amount := input
	displayUnit := lang.F("按基础币数量 · %s", trading.BaseSymbol(symbol))
	spotMarketBuy := cfg.Market == trading.Spot && s.Side == "buy" && s.Kind == "market"
	if quoteUnit && spotMarketBuy {
		r.QuantityUnit = "quote"
		r.Amount = input
		return r, input, lang.F("按计价币金额 · %s", tradeQuoteCurrency(symbol)), nil
	}
	if quoteUnit {
		px := r.Price
		if s.Kind == "market" {
			last, ok := a.tradeMarketPrice(symbol)
			if !ok {
				return trading.OrderRequest{}, "", "", errors.New(lang.F("无法获取 %s 的行情价，请改用限价或按基础币数量输入", symbol))
			}
			px = strconv.FormatFloat(last, 'f', -1, 64)
		}
		base, err := trading.QuoteToBaseAmount(cfg.Exchange, cfg.Market, symbol, input, px)
		if err != nil {
			return trading.OrderRequest{}, "", "", err
		}
		amount = base
		displayUnit = lang.F("按计价币金额 · %s", tradeQuoteCurrency(symbol))
	}
	wire, err := trading.WireAmount(cfg.Exchange, cfg.Market, symbol, amount)
	if err != nil {
		return trading.OrderRequest{}, "", "", err
	}
	r.Amount, r.QuantityUnit = wire, "base"
	// Bitget spot market buys are the one venue that rejects a base amount:
	// convert the user's base coins with the market price before submission.
	if cfg.Exchange == trading.Bitget && spotMarketBuy && !quoteUnit {
		last, ok := a.tradeMarketPrice(symbol)
		if !ok {
			return trading.OrderRequest{}, "", "", errors.New(lang.F("无法获取 %s 的行情价，无法换算 Bitget 市价买入金额", symbol))
		}
		base, err := strconv.ParseFloat(wire, 64)
		if err != nil || !validPrice(base) {
			return trading.OrderRequest{}, "", "", errors.New("Invalid Bitget spot base amount")
		}
		r.Amount = trimDecimal(strconv.FormatFloat(base*last, 'f', 8, 64))
		r.QuantityUnit = "quote"
	}
	return r, input, displayUnit, nil
}

func (a *application) tradeOrderView(t *ui.Theme, k palette) {
	s := &a.trading
	ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MaxWidth(620), mygostyle.Gap(10)).Children(func() {
		tradeField(t, "品种", func() { a.tradeSymbolInput(t, k) })
		tradeField(t, "方向", func() {
			tradeSegments(t, k, "trade-side", []tradeOption{{"buy", lang.T("买入")}, {"sell", lang.T("卖出")}}, s.Side, s.Busy, func(side string) {
				s.Side = side
				a.publishUI()
			})
		})
		tradeField(t, "类型", func() {
			tradeSegments(t, k, "trade-type", []tradeOption{{"market", lang.T("市价")}, {"limit", lang.T("限价")}}, s.Kind, s.Busy, func(kind string) {
				s.Kind = kind
				a.publishUI()
			})
		})
		tradeField(t, "数量单位", func() {
			units := []tradeOption{{"base", lang.T("按基础币数量")}, {"quote", lang.T("按计价币金额")}}
			tradeSegments(t, k, "trade-unit", units, s.QuantityUnit, s.Busy, func(unit string) {
				s.QuantityUnit = unit
				a.publishUI()
			})
		})
		tradeField(t, "委托数量", func() {
			a.tradeTextInput(k, "trade-amount", "委托数量", &s.Amount, false, s.Busy).Style(mygostyle.Width(200))
			ui.Text(lang.F("基础币 %s，计价币 %s；永续会按交易所规则自动换算，无需输入张数。", trading.BaseSymbol(s.Symbol), tradeQuoteCurrency(s.Symbol))).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.Grow(1), mygostyle.MinWidth(0))
		})
		if s.Kind == "limit" {
			tradeField(t, "委托价格", func() {
				a.tradeTextInput(k, "trade-price", "委托价格", &s.Price, false, s.Busy).Style(mygostyle.Width(200))
			})
		}
		if s.Config.Market == trading.Spot && s.Kind == "market" && s.Side == "buy" && s.Config.Exchange == trading.Bitget {
			ui.Text(lang.T("Bitget 现货市价买入按行情价自动换算为计价币金额提交。")).Style(mygostyle.FontSize(12), mygostyle.TextColor(k.amber), mygostyle.Padding(0, 0, 0, 108))
		}
		if s.Config.Market == trading.Perpetual {
			tradeField(t, "保证金模式", func() {
				modes := []tradeOption{{"cross", lang.T("全仓")}, {"isolated", lang.T("逐仓")}}
				tradeSegments(t, k, "trade-margin", modes, s.MarginMode, s.Busy, func(mode string) {
					s.MarginMode = mode
					a.publishUI()
				})
			})
			tradeField(t, "持仓方向", func() {
				sides := []tradeOption{{"net", lang.T("单向")}, {"long", lang.T("多")}, {"short", lang.T("空")}}
				tradeSegments(t, k, "trade-position-side", sides, s.PositionSide, s.Busy, func(side string) {
					s.PositionSide = side
					a.publishUI()
				})
			})
			ui.Text(lang.T("保证金及持仓模式须与交易所账户设置一致；此处不会修改账户模式。")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.Padding(0, 0, 0, 108))
		}
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(12), mygostyle.Padding(8, 0, 0, 108), mygostyle.Align(mygostyle.Center)).Children(func() {
			ui.PrimaryButton(lang.T("核对委托")).Key("trade-review").Disabled(modelValue(a, func() bool { return !s.Enabled || s.Busy })).OnClick(func() {
				r, displayAmount, displayUnit, err := a.tradeOrderRequest()
				if err != nil {
					s.Message = err.Error()
					a.publishUI()
					return
				}
				a.tradeReviewUI(tradeAction{Kind: "place", Request: r, DisplayAmount: displayAmount, DisplayUnit: displayUnit})
			})
			ui.Show(modelValue(a, func() bool { return !s.Enabled }), func() {
				ui.Text(lang.T("先勾选下方的「本次会话启用交易」")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))
			})
		})
	})
}

func (a *application) tradeConfirmation(t *ui.Theme, k palette) {
	s := &a.trading
	p := s.Pending
	cfg := p.Identity.Config
	ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MaxWidth(560), mygostyle.Gap(14)).Children(func() {
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center)).Children(func() {
			ui.Text(lang.T("核对交易操作")).Style(mygostyle.FontSize(17), mygostyle.FontWeight(600))
			tradeEnvBadge(k, cfg.Demo)
		})
		ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(6, 16), mygostyle.Radius(8), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line)).Children(func() {
			line := func(name, value string, ink mygostyle.Color) {
				ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(34), mygostyle.Gap(12), mygostyle.Align(mygostyle.Center)).Children(func() {
					ui.Text(lang.T(name)).Style(mygostyle.FontSize(12.5), mygostyle.TextColor(t.TextMuted), mygostyle.Width(96), mygostyle.NoShrink(true))
					ui.Text(value).Style(mygostyle.FontSize(13), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(ink), mygostyle.Grow(1), mygostyle.MinWidth(0))
				})
			}
			line("交易账户", tradingProfileLabel(cfg), t.Text)
			line("交易所", brokerName(cfg.Exchange), t.Text)
			switch p.Kind {
			case "place":
				r := p.Request
				amount, unit := r.Amount, lang.T("按基础币数量")
				if p.DisplayAmount != "" {
					amount, unit = p.DisplayAmount, p.DisplayUnit
				} else if r.QuantityUnit == "quote" {
					unit = lang.T("按计价币金额")
				}
				line("品种", r.Symbol, t.Text)
				line("方向", tradeWord(r.Side)+" · "+tradeWord(r.Type), tradeSideInk(t, k, r.Side))
				line("数量", amount+" · "+unit, t.Text)
				if r.Price != "" {
					line("价格", r.Price, t.Text)
				}
				if cfg.Market == trading.Perpetual {
					line("持仓", tradeWord(r.PositionSide)+" · "+tradeWord(r.MarginMode), t.Text)
				}
			case "cancel":
				line("撤单", lang.F("撤销订单 %s · %s", p.Order.ID, p.Order.Symbol), t.Text)
			case "close":
				amount := trading.BaseAmount(cfg.Exchange, cfg.Market, p.Position.Symbol, p.Position.Amount)
				line("平仓", lang.F("市价平仓 %s · %s · 数量 %s", p.Position.Symbol, tradeWord(p.Position.Side), amount), t.Text)
			case "protect":
				amount := trading.BaseAmount(cfg.Exchange, cfg.Market, p.Position.Symbol, p.Position.Amount)
				line("止盈止损", lang.F("保护持仓 %s · %s · 数量 %s", p.Position.Symbol, tradeWord(p.Position.Side), amount), t.Text)
				line("触发价", lang.F("止损 %s · 止盈 %s", p.SL, p.TP), t.Text)
			}
		})
		ui.Text(lang.T("提交后不会自动重试；网络超时后请先查询订单状态。")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))
		ui.Row().Style(mygostyle.Gap(10)).Children(func() {
			ui.PrimaryButton(lang.T("确认提交交易")).Key("trade-confirm").Disabled(modelValue(a, func() bool { return !s.Enabled || s.Busy })).OnClick(func() {
				if s.Pending == p {
					a.confirmTrade()
				}
			})
			ui.Button(lang.T("返回修改")).Key("trade-abandon").OnClick(func() {
				s.Pending = nil
				a.publishUI()
			})
		})
	})
}

// tradeButtonsW is how wide ui.Buttons with labels are side by side, 6 apart,
// for a table's column of them: the theme's padding and border round each
// label as the language shown writes it.
func tradeButtonsW(t *ui.Theme, labels ...string) float32 {
	w := float32(6 * (len(labels) - 1))
	for _, l := range labels {
		tw := ui.Current().ShapeText(lang.T(l), mygostyle.FontSize(t.FontSize), 0).Width
		w += tw + 2*t.Space(3.5) + 2
	}
	return float32(math.Ceil(float64(w)))
}
