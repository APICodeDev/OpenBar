package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
	"candle/trading"
)

type fakeTradingAPI struct {
	balances                          []trading.Balance
	orders                            []trading.Order
	positions                         []trading.Position
	leverages                         []trading.LeverageSetting
	positionMode, positionSymbol      string
	orderSymbol                       string
	orderHistory                      bool
	places, cancels, closes, protects int
	request                           trading.OrderRequest
	placeResult                       *trading.Order
	err                               error
}

func (f *fakeTradingAPI) Balances(context.Context) ([]trading.Balance, error) {
	return f.balances, f.err
}
func (f *fakeTradingAPI) Orders(_ context.Context, symbol string, history bool) ([]trading.Order, error) {
	f.orderSymbol = symbol
	f.orderHistory = history
	return f.orders, f.err
}
func (f *fakeTradingAPI) Positions(_ context.Context, symbol string) ([]trading.Position, error) {
	f.positionSymbol = symbol
	if symbol == "bad-symbol" {
		return f.positions, errors.New("invalid symbol")
	}
	return f.positions, f.err
}
func (f *fakeTradingAPI) AccountLeverages(context.Context, string) ([]trading.LeverageSetting, error) {
	return f.leverages, f.err
}
func (f *fakeTradingAPI) PositionMode(context.Context) (string, error) {
	return f.positionMode, f.err
}
func (f *fakeTradingAPI) Place(_ context.Context, r trading.OrderRequest) (trading.Order, error) {
	f.places++
	f.request = r
	if f.placeResult != nil {
		return *f.placeResult, f.err
	}
	return trading.Order{ID: "placed-1"}, f.err
}
func (f *fakeTradingAPI) Cancel(context.Context, trading.Order) error { f.cancels++; return f.err }
func (f *fakeTradingAPI) Close(context.Context, trading.Position) (trading.Order, error) {
	f.closes++
	return trading.Order{ID: "close-1"}, f.err
}
func (f *fakeTradingAPI) Protect(context.Context, trading.Position, string, string) ([]trading.Order, error) {
	f.protects++
	return []trading.Order{{ID: "protect-1"}}, f.err
}

func tradingTestApp() (*application, *fakeTradingAPI) {
	a := testApp()
	f := &fakeTradingAPI{}
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return f, nil }
	a.spawn = func(fn func()) { fn() }
	a.openTrading()
	a.trading.Config.APIKey = "key"
	a.trading.Config.Secret = "secret"
	a.syncTradingIdentity()
	return a, f
}

// Opening a query page must fetch the selected (default on open) account's
// data without a manual refresh, and must not re-query on every frame.
func TestTradeQueryTabsAutoRefresh(t *testing.T) {
	a, f := tradingTestApp()
	f.balances = []trading.Balance{{Asset: "USDT", Free: "900", Total: "1000"}}
	f.orders = []trading.Order{{ID: "order-1", Symbol: "BTCUSDT"}}
	f.positions = []trading.Position{{Symbol: "BTCUSDT.P", Amount: "0.01"}}

	for _, tab := range []string{"balances", "orders", "positions"} {
		a.trading.Tab = tab
		tt := newTester(a, true)
		tt.Frame()
		switch tab {
		case "balances":
			if !a.trading.BalanceDone || len(a.trading.Balances) != 1 {
				t.Fatalf("balances page did not auto-query: done=%v data=%+v", a.trading.BalanceDone, a.trading.Balances)
			}
		case "orders":
			if !a.trading.OrderDone || len(a.trading.Orders) != 1 {
				t.Fatalf("orders page did not auto-query: done=%v data=%+v", a.trading.OrderDone, a.trading.Orders)
			}
		case "positions":
			if !a.trading.PositionDone || len(a.trading.Positions) != 1 {
				t.Fatalf("positions page did not auto-query: done=%v data=%+v", a.trading.PositionDone, a.trading.Positions)
			}
			if f.positionSymbol != "" {
				t.Fatalf("positions page should query every symbol by default, asked for %q", f.positionSymbol)
			}
		}
		// A second frame with the same account must reuse the snapshot.
		a.trading.Balances, a.trading.Orders, a.trading.Positions = nil, nil, nil
		tt.Frame()
		switch tab {
		case "balances":
			if len(a.trading.Balances) != 0 {
				t.Fatal("balances page re-queried on the next frame")
			}
		case "orders":
			if len(a.trading.Orders) != 0 {
				t.Fatal("orders page re-queried on the next frame")
			}
		case "positions":
			if len(a.trading.Positions) != 0 {
				t.Fatal("positions page re-queried on the next frame")
			}
		}
	}
}

// A saved account whose credentials cannot build a client must not spin the
// main loop. The client error used to clear the auto flag while leaving the
// page's done flag false, so publishUI re-posted refreshTrading forever,
// flooding win.Update / CFRunLoopWakeUp until the UI hung (seen after
// switching between several accounts).
func TestTradeQueryClientErrorDoesNotRepost(t *testing.T) {
	a := testApp()
	a.trading.Open, a.trading.Tab = true, "balances"
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) {
		return nil, errors.New("invalid API key")
	}
	posts := 0
	a.post = func(fn func()) {
		posts++
		if posts > 16 { // stop the recursion so the test reports, not crashes
			return
		}
		fn()
		a.publishUI()
	}
	a.publishUI()
	if posts > 3 {
		t.Fatalf("client error re-posted the query %d times; the main loop would never drain", posts)
	}
	if !a.trading.BalanceDone || a.trading.BalanceErr == "" {
		t.Fatalf("client error was not shown on the page: done=%v err=%q", a.trading.BalanceDone, a.trading.BalanceErr)
	}
}

func TestPositionsFilterQueriesOnlySelectedSymbol(t *testing.T) {
	a, f := tradingTestApp()
	a.trading.Tab = "positions"
	a.trading.PositionSymbol = "ETHUSDT"
	tt := newTester(a, true)
	tt.Frame()
	if f.positionSymbol != "ETHUSDT" {
		t.Fatalf("positions filter not used: asked for %q", f.positionSymbol)
	}
	if !tt.HasText("持仓品种筛选") || !tt.HasText("留空显示所有持仓") {
		t.Fatalf("positions filter hint missing: %v", tt.Texts())
	}
}

func TestOrderFilterStartsBlankAndIsIndependentOfPlaceSymbol(t *testing.T) {
	a, f := tradingTestApp()
	a.trading.Tab = "orders"
	if a.trading.Symbol == "" {
		t.Fatal("place-order symbol should keep its own default")
	}
	tt := newTester(a, true)
	tt.Frame()
	if f.orderSymbol != "" {
		t.Fatalf("orders page should query every symbol by default, asked for %q", f.orderSymbol)
	}
	if !tt.HasText("订单品种筛选") || !tt.HasText("留空查询所有订单") {
		t.Fatalf("order filter hint missing: %v", tt.Texts())
	}
	a.trading.OrderSymbol = "BTC_USDT"
	a.trading.identity = tradingIdentity{}
	a.publishUI()
	tt.Frame()
	if f.orderSymbol != "BTC_USDT" {
		t.Fatalf("order filter not used: asked for %q", f.orderSymbol)
	}
}

func TestFriendlyTradeErrorForBitgetModeMismatch(t *testing.T) {
	got := friendlyTradeError(&trading.APIError{Exchange: trading.Bitget, Code: "40084", Message: "You are in Classic Account mode"})
	if !strings.Contains(got, "账户模式不匹配") || !strings.Contains(got, "Classic") {
		t.Fatalf("unhelpful Bitget mode error: %q", got)
	}
}

func TestExchangeTradingOpensFromToolsShowsAPIKeyAndMasksSecret(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	click(t, tt, "工具")
	click(t, tt, "交易所 API")
	if !a.trading.Open || !a.modalOpen() {
		t.Fatal("exchange modal did not own keyboard focus")
	}
	a.trading.Config.APIKey = "public-key-should-show"
	a.trading.Config.Secret = "private-secret-do-not-show"
	a.publishUI()
	tt.Frame()
	tt.Frame()
	text := strings.Join(tt.Texts(), "\n")
	if strings.Contains(text, "private-secret-do-not-show") {
		t.Fatalf("API Secret leaked into rendered text: %s", text)
	}
	if _, ok := tt.Find("API Secret"); !ok {
		t.Fatal("missing password control")
	}
	focusField := func(name string) {
		r, ok := tt.Find(name)
		if !ok {
			t.Fatalf("missing field %q", name)
		}
		tt.ClickAt(testPoint(r.X+120, r.Y+r.H/2))
		if !tt.TextInputState().Active {
			t.Fatalf("field %q did not take focus", name)
		}
	}
	focusField("API Key")
	tt.SetClipboard("")
	tt.Command("selectAll")
	if !tt.Command("copy") || !strings.Contains(tt.Clipboard(), "public-key-should-show") {
		t.Fatalf("API Key must be selectable and copyable in plaintext, clipboard=%q", tt.Clipboard())
	}
	focusField("API Secret")
	tt.SetClipboard("")
	tt.Command("selectAll")
	if tt.Command("copy") || strings.Contains(tt.Clipboard(), "private-secret-do-not-show") {
		t.Fatalf("API Secret must stay masked and uncopyable, clipboard=%q", tt.Clipboard())
	}
	if a.trading.Enabled {
		t.Fatal("trading enabled on open")
	}
	shot(t, tt, "exchange-trading-credentials")
}

func TestExchangeTradingProfileIsolation(t *testing.T) {
	a, _ := tradingTestApp()
	a.saveTradingProfile()
	a.trading.Enabled = true
	a.trading.Balances = []trading.Balance{{Asset: "BTC", Total: "1"}}
	a.chooseTradingProfile(trading.OKX, trading.Perpetual, false)
	if a.trading.Config.APIKey != "" || a.trading.Enabled || len(a.trading.Balances) > 0 || a.trading.Symbol != "BTC-USDT-SWAP" {
		t.Fatalf("profile change retained another account's state: %+v", a.trading)
	}
	a.chooseTradingProfile(trading.Binance, trading.Spot, true)
	if a.trading.Config.APIKey != "key" || a.trading.Config.Secret != "secret" {
		t.Fatal("saved profile not restored")
	}
	a.trading.Symbol = "ETHUSDT"
	a.syncTradingIdentity()
	if a.trading.Enabled || a.trading.Pending != nil {
		t.Fatal("symbol edit retained write state")
	}
}

func TestExchangeTradingMarketRestrictions(t *testing.T) {
	a, _ := tradingTestApp()
	a.chooseTradingProfile(trading.Bybit, trading.Perpetual, false)
	if a.trading.Config.Market != trading.Perpetual {
		t.Fatalf("Bybit market = %q, want perpetual", a.trading.Config.Market)
	}
	// The two Coinbase/Kraken derivatives venues are separate from their spot
	// counterparts and must normalize a carried-over spot choice.
	for _, ex := range []trading.Exchange{trading.CoinbaseInt, trading.KrakenFutures} {
		a.chooseTradingProfile(ex, trading.Spot, false)
		if a.trading.Config.Market != trading.Perpetual {
			t.Fatalf("%s market = %q, want perpetual", ex, a.trading.Config.Market)
		}
	}
	if got := trading.DefaultMarket(trading.Hyperliquid, trading.Spot); got != trading.Spot {
		t.Fatalf("Hyperliquid default market = %q, want spot", got)
	}
	// Switching to a spot-only venue must not carry over the perpetual choice.
	a.chooseTradingProfile(trading.Coinbase, trading.Perpetual, false)
	if a.trading.Config.Market != trading.Spot {
		t.Fatalf("Coinbase market = %q, want spot", a.trading.Config.Market)
	}
	tt := newTester(a, true)
	tt.Frame()
	if !tt.HasText("现货") {
		t.Fatal("spot-only account does not show its market")
	}
	// Coinbase spot now shares a tab with Coinbase International, so the
	// perpetual market is offered even while the active profile is spot.
	if !tt.HasText("USDT 永续") {
		t.Fatal("Coinbase group must offer perpetual market")
	}
}

func TestExchangeTradingBitgetAccountModesKeepSeparateKeys(t *testing.T) {
	a, _ := tradingTestApp()
	a.chooseTradingProfile(trading.Bitget, trading.Perpetual, false)
	a.trading.Config.APIKey, a.trading.Config.Secret, a.trading.Config.Passphrase = "classic-key", "classic-secret", "classic-pass"
	a.saveTradingProfile()
	a.trading.Enabled = true
	a.chooseTradingAccountMode("unified")
	if a.trading.Config.APIKey != "" || a.trading.Enabled || tradingAccountMode(a.trading.Config) != "unified" {
		t.Fatal("UTA reused Classic credentials or enabled trading")
	}
	a.trading.Config.APIKey, a.trading.Config.Secret, a.trading.Config.Passphrase = "uta-key", "uta-secret", "uta-pass"
	a.saveTradingProfile()
	a.chooseTradingAccountMode("classic")
	if a.trading.Config.APIKey != "classic-key" || tradingAccountMode(a.trading.Config) != "classic" {
		t.Fatal("Classic profile was not restored")
	}
	a.saveTradingProfile()
	if len(a.trading.Profiles) != 2 {
		t.Fatalf("empty and classic account modes were not normalized: %d profiles", len(a.trading.Profiles))
	}
	a.chooseTradingAccountMode("unified")
	if a.trading.Config.APIKey != "uta-key" {
		t.Fatal("UTA profile was not restored")
	}
	tt := newTester(a, true)
	if !tt.HasText("经典账户（v2）") || !tt.HasText("UTA 统一账户（v3）") {
		t.Fatal("Bitget account mode selectors missing")
	}
	for _, text := range tt.Texts() {
		if strings.Contains(text, "uta-key") || strings.Contains(text, "uta-secret") || strings.Contains(text, "uta-pass") {
			t.Fatal("UTA credential rendered without masking")
		}
	}
	shot(t, tt, "exchange-trading-bitget-uta-zh")
}

func TestExchangeTradingKrakenGroupSharesTabButKeepsBothMarkets(t *testing.T) {
	a, _ := tradingTestApp()
	// Kraken spot and Futures are one tab (KrakenFutures is not a separate
	// segment) but both markets stay reachable and keep separate credentials.
	if krakenGroupExchange(trading.Spot) != trading.Kraken || krakenGroupExchange(trading.Perpetual) != trading.KrakenFutures {
		t.Fatal("Kraken group market mapping is wrong")
	}
	a.chooseTradingProfile(trading.Kraken, trading.Spot, false)
	a.trading.Config.APIKey, a.trading.Config.Secret = "kraken-spot-key", "kraken-spot-secret"
	a.saveTradingProfile()
	a.chooseTradingProfile(trading.KrakenFutures, trading.Perpetual, false)
	if a.trading.Config.APIKey != "" {
		t.Fatal("Kraken Futures reused spot credentials")
	}
	a.trading.Config.APIKey, a.trading.Config.Secret = "kraken-fut-key", "kraken-fut-secret"
	a.saveTradingProfile()
	a.chooseTradingProfile(trading.Kraken, trading.Spot, false)
	if a.trading.Config.APIKey != "kraken-spot-key" {
		t.Fatal("Kraken spot credentials were not restored")
	}
	a.chooseTradingProfile(trading.KrakenFutures, trading.Perpetual, false)
	if a.trading.Config.APIKey != "kraken-fut-key" {
		t.Fatal("Kraken Futures credentials were not restored")
	}
	// Both markets are offered while the Futures venue is selected.
	tt := newTester(a, true)
	if !tt.HasText("现货") || !tt.HasText("USDT 永续") {
		t.Fatal("Kraken group must offer both spot and perpetual markets")
	}
	// API application links point at the official key pages.
	for ex, want := range map[trading.Exchange]string{
		trading.OKX:           "https://www.okx.com/en-sg/okx-api",
		trading.Bitget:        "https://www.bitget.com/promotion/bitget-api",
		trading.Kraken:        "https://pro.kraken.com/app/settings/api",
		trading.KrakenFutures: "https://pro.kraken.com/app/settings/api",
	} {
		label, url := apiApplyLink(ex)
		if label == "" || url != want {
			t.Fatalf("API link for %s: got %q %q, want %q", ex, label, url, want)
		}
	}
}

func TestExchangeTradingCoinbaseGroupSharesTabButKeepsBothMarkets(t *testing.T) {
	a, _ := tradingTestApp()
	if coinbaseGroupExchange(trading.Spot) != trading.Coinbase || coinbaseGroupExchange(trading.Perpetual) != trading.CoinbaseInt {
		t.Fatal("Coinbase group market mapping is wrong")
	}
	a.chooseTradingProfile(trading.Coinbase, trading.Spot, false)
	a.trading.Config.APIKey, a.trading.Config.Secret = "coinbase-spot-key", "coinbase-spot-secret"
	a.saveTradingProfile()
	a.chooseTradingProfile(trading.CoinbaseInt, trading.Perpetual, false)
	if a.trading.Config.APIKey != "" {
		t.Fatal("Coinbase International reused spot credentials")
	}
	a.trading.Config.APIKey, a.trading.Config.Secret = "coinbase-perp-key", "coinbase-perp-secret"
	a.saveTradingProfile()
	a.chooseTradingProfile(trading.Coinbase, trading.Spot, false)
	if a.trading.Config.APIKey != "coinbase-spot-key" {
		t.Fatal("Coinbase spot credentials were not restored")
	}
	a.chooseTradingProfile(trading.CoinbaseInt, trading.Perpetual, false)
	if a.trading.Config.APIKey != "coinbase-perp-key" {
		t.Fatal("Coinbase International credentials were not restored")
	}
	tt := newTester(a, true)
	if !tt.HasText("现货") || !tt.HasText("USDT 永续") {
		t.Fatal("Coinbase group must offer both spot and perpetual markets")
	}
}

func TestExchangeTradingPlaceRequiresReviewAndFrozenConfirmation(t *testing.T) {
	a, f := tradingTestApp()
	a.trading.Tab = "place"
	a.trading.Amount = "0.01"
	tt := newTester(a, true)
	click(t, tt, "核对委托")
	if a.trading.Pending != nil || f.places != 0 {
		t.Fatal("read-only mode permitted a trade")
	}
	click(t, tt, "本次会话启用交易")
	click(t, tt, "核对委托")
	if a.trading.Pending == nil || f.places != 0 {
		t.Fatal("review must not send a trade")
	}
	if !tt.HasText("核对交易操作") {
		t.Fatal("missing review screen")
	}
	if a.trading.Pending.Request.MarginMode != "" || a.trading.Pending.Request.PositionSide != "" {
		t.Fatal("spot order has derivative parameters")
	}
	a.trading.Amount = "7"
	click(t, tt, "确认提交交易")
	if f.places != 1 || f.request.Amount != "0.01" {
		t.Fatalf("confirmation did not send reviewed immutable order: %+v", f.request)
	}
	if !strings.Contains(a.trading.Message, "placed-1") {
		t.Fatal("accepted order ID not shown")
	}
	if a.trading.Pending != nil {
		t.Fatal("confirmation left a duplicate submission ready")
	}
	a.confirmTrade()
	if f.places != 1 {
		t.Fatal("duplicate confirmation sent another order")
	}
	f.err = errors.New("balance refresh unavailable")
	a.refreshTrading("balances")
	if !strings.Contains(a.trading.Message, "placed-1") || !strings.Contains(a.trading.BalanceErr, "balance refresh unavailable") {
		t.Fatal("query failure replaced the accepted trade outcome")
	}
	shot(t, tt, "exchange-trading-order-result")
}

func TestExchangeTradingAcceptedWriteWithoutOrderIDShowsClientID(t *testing.T) {
	a, f := tradingTestApp()
	f.placeResult = &trading.Order{ClientID: "ob-accepted-close"}
	a.trading.Enabled = true
	a.reviewTrade(tradeAction{Kind: "place", Request: trading.OrderRequest{Symbol: "BTCUSDT", Side: "buy", Type: "market", Amount: "0.01"}})
	a.confirmTrade()
	if f.places != 1 || !strings.Contains(a.trading.Message, "Client ID: ob-accepted-close") {
		t.Fatal("accepted write lost its client order identifier")
	}
}

func TestExchangeTradingOrdersShowClientIDAndCancelAfterReview(t *testing.T) {
	a, f := tradingTestApp()
	f.orders = []trading.Order{{ID: "order-123", ClientID: "ob-client-456", Symbol: "BTCUSDT", Side: "buy", Type: "limit", Amount: "0.01", Price: "60000", Status: "open"}}
	f.err = errors.New("conditional query unavailable")
	a.trading.Tab = "orders"
	tt := newTester(a, true)
	click(t, tt, "刷新查询")
	if !tt.HasText("Client ID: ob-client-456") || !a.trading.OrderDone {
		t.Fatal("order query hid the reconciliation ID")
	}
	if !tt.HasText("查询不完整：conditional query unavailable") {
		t.Fatal("partial query warning missing")
	}
	f.err = nil
	click(t, tt, "本次会话启用交易")
	click(t, tt, "撤单")
	if f.cancels != 0 || a.trading.Pending == nil {
		t.Fatal("cancel bypassed review")
	}
	click(t, tt, "确认提交交易")
	if f.cancels != 1 || a.trading.OrderDone {
		t.Fatal("cancel did not submit once and invalidate order snapshot")
	}
}

type tradingViewTransport func(*http.Request) (*http.Response, error)

func (f tradingViewTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestExchangeTradingSpotOrderReachesRealAdapter(t *testing.T) {
	a := testApp()
	a.spawn = func(fn func()) { fn() }
	a.openTrading()
	a.trading.Config.APIKey, a.trading.Config.Secret = "key", "secret"
	a.syncTradingIdentity()
	a.trading.Tab = "place"
	a.trading.Amount = "0.01"
	sends := 0
	a.bin.HTTP = &http.Client{Transport: tradingViewTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/api/v3/order" {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`[]`)), Header: make(http.Header)}, nil
		}
		sends++
		if r.Method != "POST" || r.URL.Path != "/api/v3/order" {
			t.Fatalf("wrong native request %s %s", r.Method, r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"orderId":42,"symbol":"BTCUSDT","side":"BUY","type":"MARKET","origQty":"0.01","status":"NEW"}`)), Header: make(http.Header)}, nil
	})}
	tt := newTester(a, true)
	click(t, tt, "本次会话启用交易")
	click(t, tt, "核对委托")
	click(t, tt, "确认提交交易")
	if sends != 1 || !strings.Contains(a.trading.Message, "42") {
		t.Fatalf("spot order failed validation or submission: sends=%d message=%s", sends, a.trading.Message)
	}
}

func TestExchangeTradingCloseAndProtectionRequirePositionSnapshot(t *testing.T) {
	a, f := tradingTestApp()
	a.chooseTradingProfile(trading.Binance, trading.Perpetual, true)
	f.positions = []trading.Position{{Symbol: "BTCUSDT", Side: "long", Amount: "0.01", MarginMode: "cross", PositionSide: "net"}}
	a.trading.Tab = "positions"
	a.refreshTrading("positions")
	a.trading.Enabled = true
	tt := newTester(a, true)
	click(t, tt, "平仓")
	if f.closes != 0 || a.trading.Pending == nil {
		t.Fatal("close did not await review")
	}
	click(t, tt, "确认提交交易")
	if f.closes != 1 || a.trading.PositionDone {
		t.Fatal("close did not invalidate position snapshot")
	}
	a.refreshTrading("positions")
	tt.Frame()
	click(t, tt, "止损触发价")
	tt.Type("65000")
	click(t, tt, "止盈触发价")
	tt.Type("90000")
	tt.Frame()
	tt.Frame()
	click(t, tt, "设置止盈止损")
	if f.protects != 0 || a.trading.Pending == nil {
		t.Fatal("protection did not await review")
	}
	f.err = errors.New("second protection failed")
	click(t, tt, "确认提交交易")
	if f.protects != 1 || !strings.Contains(a.trading.Message, "protect-1") || !strings.Contains(a.trading.Message, "second protection failed") {
		t.Fatal("partial protection result hidden")
	}
}

func TestExchangeTradingWriteCannotBeDismissedOrRetriedWhilePending(t *testing.T) {
	a, f := tradingTestApp()
	a.trading.Enabled = true
	a.reviewTrade(tradeAction{Kind: "place", Request: trading.OrderRequest{Symbol: "BTCUSDT", Side: "buy", Type: "market", Amount: "0.01"}})
	var run func()
	a.spawn = func(fn func()) { run = fn }
	a.confirmTrade()
	if !a.trading.Busy || run == nil {
		t.Fatal("write not started")
	}
	write := run
	a.spawn = func(func()) {}
	a.closeTrading()
	if !a.trading.Open || !a.trading.Busy {
		t.Fatal("closing discarded in-flight mutation")
	}
	tt := newTester(a, true)
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if !a.trading.Open || !a.trading.Busy {
		t.Fatal("Escape discarded in-flight mutation")
	}
	a.confirmTrade()
	write()
	if f.places != 1 || a.trading.Busy || !strings.Contains(a.trading.Message, "placed-1") {
		t.Fatal("write result lost or duplicated")
	}
}

func TestExchangeTradingRejectsStaleQuery(t *testing.T) {
	a, f := tradingTestApp()
	f.balances = []trading.Balance{{Asset: "BTC", Total: "1"}}
	var run func()
	a.spawn = func(fn func()) { run = fn }
	a.refreshTrading("balances")
	a.chooseTradingProfile(trading.OKX, trading.Spot, false)
	run()
	if a.trading.BalanceDone || len(a.trading.Balances) != 0 || a.trading.Busy {
		t.Fatal("old account response replaced current account")
	}
}

func TestExchangeTradingSmallWindowAndEnglish(t *testing.T) {
	defer lang.Set("")
	lang.Set("en")
	a, _ := tradingTestApp()
	tt := newTester(a, true)
	tt.Resize(960, 560)
	tt.Frame()
	tt.Frame()
	panel := findBounds(t, tt, "Exchange API")
	footer := findBounds(t, tt, "Enable trading for this session")
	if panel.H > 512 || !containsBounds(panel, footer) {
		t.Fatalf("footer escaped capped modal: panel=%v footer=%v", panel, footer)
	}
	for _, tab := range []string{"Account configuration", "Balances", "Orders", "Positions", "Place order"} {
		click(t, tt, tab)
		for _, text := range tt.Texts() {
			if han(text) {
				t.Fatalf("Chinese text in English trading UI: %q", text)
			}
		}
	}
	a.chooseTradingProfile(trading.Bitget, trading.Spot, false)
	tt.Frame()
	click(t, tt, "Account configuration")
	tt.Frame()
	tt.Frame()
	if !tt.HasText("UTA unified account (v3)") {
		t.Fatal("missing Bitget UTA selector")
	}
	for _, text := range tt.Texts() {
		if han(text) {
			t.Fatalf("Chinese text in English Bitget config: %q", text)
		}
	}
	click(t, tt, "UTA unified account (v3)")
	if tradingAccountMode(a.trading.Config) != "unified" {
		t.Fatal("UTA button did not select unified account")
	}
	shot(t, tt, "exchange-trading-small-english")
}

func TestNamedTradingAccountsKeepSeparateKeysAndDefault(t *testing.T) {
	a, _ := tradingTestApp()
	a.trading.Config.Name = "Personal"
	a.saveTradingProfile()
	first := a.trading.Config
	a.newTradingProfile()
	if a.trading.Config.APIKey != "" || a.trading.Config.Secret != "" || a.trading.Config.ID == first.ID {
		t.Fatal("new profile reused credentials or identity")
	}
	a.trading.Config.Name = "Company"
	a.trading.Config.APIKey, a.trading.Config.Secret = "company-key", "company-secret"
	a.saveTradingProfile()
	second := a.trading.Config
	if len(a.trading.Profiles) != 2 {
		t.Fatal("same exchange account overwritten")
	}
	if _, ok := a.defaultTradingProfile(); ok {
		t.Fatal("multiple accounts selected implicitly")
	}
	a.setDefaultTradingProfile()
	cfg, ok := a.defaultTradingProfile()
	if !ok || cfg.ID != second.ID || cfg.APIKey != "company-key" {
		t.Fatal("wrong default account")
	}
	a.selectTradingProfile(first)
	if a.trading.Config.APIKey != "key" {
		t.Fatal("selected named account reused another key")
	}
	a.trading.Config.APIKey = "unsaved-key"
	cfg, ok = a.defaultTradingProfile()
	if !ok || cfg.APIKey != "company-key" {
		t.Fatal("default account used unsaved draft")
	}
	a.selectTradingProfile(second)
	a.trading.Tab = "config"
	tt := newTester(a, true)
	if !tt.HasText("新增 API 账户") || !tt.HasText("设为默认交易账户") {
		t.Fatal("profile controls missing")
	}
	shot(t, tt, "named-default-trading-accounts")
}

func TestDefaultTradingAccountPersistsOutsideExport(t *testing.T) {
	a, _ := tradingTestApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	a.indDir = t.TempDir()
	a.trading.Config.Name = "Primary account"
	a.saveTradingProfile()
	a.setDefaultTradingProfile()
	data, _, err := a.bundle(time.Unix(123, 0))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"secret", "Primary account"} {
		if strings.Contains(string(data), secret) {
			t.Fatal("trading credential metadata leaked into chart export")
		}
	}
	other := testApp()
	other.file = a.file
	cfg, ok := other.defaultTradingProfile()
	if !ok || cfg.Secret != "secret" || !cfg.Default || cfg.Name != "Primary account" {
		t.Fatal("default account not loaded from separate store")
	}
}

func TestFailedTradingProfileSaveKeepsDraftIdentity(t *testing.T) {
	a, _ := tradingTestApp()
	dir := t.TempDir()
	a.file = filepath.Join(dir, "settings.json")
	if err := os.WriteFile(filepath.Join(dir, "trading"), []byte("blocked"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := a.trading.Config
	a.saveTradingProfile()
	if a.trading.Config.ID != before.ID || len(a.trading.Profiles) != 0 {
		t.Fatal("failed save created a phantom profile")
	}
	if !strings.Contains(a.trading.Message, "账户配置保存失败") {
		t.Fatal("failed credential save not visible")
	}
}

// The order form's choices are segments that show the one chosen, in words,
// and the tables write sides and types in words, not the exchanges' keys.
func TestExchangeTradingShowsChoicesInWords(t *testing.T) {
	a, f := tradingTestApp()
	a.trading.Tab = "place"
	tt := newTester(a, false)
	click(t, tt, "卖出")
	click(t, tt, "限价")
	if a.trading.Side != "sell" || a.trading.Kind != "limit" {
		t.Fatalf("picked 卖出 限价: %s %s", a.trading.Side, a.trading.Kind)
	}
	if _, ok := tt.Find("委托价格"); !ok {
		t.Fatal("a limit order asks no price")
	}
	for _, raw := range []string{"sell / limit", "binance", "spot"} {
		if tt.HasText(raw) {
			t.Errorf("the form shows the key %q", raw)
		}
	}
	f.orders = []trading.Order{{ID: "1", Symbol: "BTCUSDT", Side: "buy", Type: "limit", Amount: "0.01", Price: "60000", Status: "NEW"}}
	click(t, tt, "订单")
	click(t, tt, "刷新查询")
	for _, want := range []string{"买入", "限价", "—"} {
		if !tt.HasText(want) {
			t.Errorf("the order's row has no %q: %v", want, tt.Texts())
		}
	}
}

func TestCoinbaseProfilesDefaultToUSDCSymbols(t *testing.T) {
	a, _ := tradingTestApp()
	a.selectTradingProfile(trading.Config{Exchange: trading.Coinbase, Market: trading.Spot})
	if a.trading.Symbol != "BTC-USDC" {
		t.Errorf("Coinbase spot symbol = %q, want BTC-USDC", a.trading.Symbol)
	}
	a.selectTradingProfile(trading.Config{Exchange: trading.CoinbaseInt, Market: trading.Perpetual})
	if a.trading.Symbol != "BTC_USDC-PERPETUAL" {
		t.Errorf("Coinbase Int symbol = %q, want BTC_USDC-PERPETUAL", a.trading.Symbol)
	}
}

// The exchange API panel's order table leads with the exchange timestamp and
// closes with the realized PnL reconstructed from the account's fill history;
// perpetual positions show the venue's liquidation price.
func TestExchangeTradingOrdersShowTimeAndPnL(t *testing.T) {
	a, f := tradingTestApp()
	f.orders = []trading.Order{
		{ID: "entry-1234567890", Symbol: "BTC_USDT-PERP", Side: "buy", Type: "market", Amount: "0.01", Filled: "0.01", AvgPrice: "80000", Status: "filled", Time: "1765440000000"},
		{ID: "exit-9876543210", Symbol: "BTC_USDT-PERP", Side: "sell", Type: "market", Amount: "0.01", Filled: "0.01", AvgPrice: "81000", Status: "filled", Time: "1765440600000"},
	}
	a.trading.Tab = "orders"
	tt := newTester(a, true)
	click(t, tt, "刷新查询")
	shot(t, tt, "exchange-orders-time-pnl-columns")
	if !tt.HasText("时间") || !tt.HasText("盈亏") {
		t.Fatal("order table missing time or PnL column")
	}
	if want := trading.OrderTimeCompact("1765440000000"); !tt.HasText(want) {
		t.Fatalf("order table did not show order time %q", want)
	}
	// buy 0.01 @ 80000 then sell 0.01 @ 81000 = +10 realized on the exit order.
	if !tt.HasText("+10") {
		t.Fatal("order table did not show the +10 realized PnL on the closing order")
	}
}

func TestExchangeTradingPerpPositionShowsLiquidationPrice(t *testing.T) {
	a, f := tradingTestApp()
	a.trading.Config.Market = trading.Perpetual
	f.positions = []trading.Position{{Symbol: "BTCUSDT", Side: "long", Amount: "0.01", EntryPrice: "80000", MarkPrice: "80100", UnrealizedPnL: "1", LiquidationPrice: "61234.5", MarginMode: "cross"}}
	a.trading.Tab = "positions"
	tt := newTester(a, true)
	click(t, tt, "刷新查询")
	shot(t, tt, "exchange-positions-liq-columns")
	if !tt.HasText("强平价") {
		t.Fatal("perpetual position table missing liquidation price column")
	}
	if !tt.HasText("61234.5") {
		t.Fatal("perpetual position table did not show the liquidation price")
	}
}

// The open-orders tab is a dedicated view of every working order on the
// account. It must not inherit the order page's symbol filter or its history
// checkbox: those would hide live orders or mix in fills.
func TestOpenOrdersTabQueriesAllLiveOrders(t *testing.T) {
	a, f := tradingTestApp()
	f.orders = []trading.Order{{ID: "live-1", Symbol: "BTCUSDT", Side: "buy", Type: "limit", Amount: "0.01", Price: "80000", Status: "open"}}
	// Deliberately poison the order page's filters; the open-orders page must
	// ignore both.
	a.trading.OrderSymbol = "ETHUSDT"
	a.trading.History = true
	a.trading.Tab = "openorders"
	tt := newTester(a, true)
	tt.Frame()
	if !a.trading.OpenOrderDone || len(a.trading.OpenOrders) != 1 {
		t.Fatalf("open-orders page did not auto-query: done=%v data=%+v", a.trading.OpenOrderDone, a.trading.OpenOrders)
	}
	if f.orderSymbol != "" {
		t.Fatalf("open-orders page must query every symbol, asked for %q", f.orderSymbol)
	}
	if f.orderHistory {
		t.Fatal("open-orders page must query live orders only (history=false)")
	}
	// A second frame must reuse the snapshot rather than re-query.
	a.trading.OpenOrders = nil
	tt.Frame()
	if len(a.trading.OpenOrders) != 0 {
		t.Fatal("open-orders page re-queried on the next frame")
	}
}

// Cancelling from the open-orders page goes through the same review flow and
// invalidates the open-orders snapshot, so a stale working order is not shown
// after the cancel is submitted.
func TestOpenOrdersTabCancelUsesReviewFlow(t *testing.T) {
	a, f := tradingTestApp()
	a.trading.Enabled = true
	f.orders = []trading.Order{{ID: "live-cancel", Symbol: "BTCUSDT", Side: "sell", Type: "limit", Amount: "0.02", Price: "90000", Status: "open"}}
	a.trading.Tab = "openorders"
	tt := newTester(a, true)
	click(t, tt, "刷新查询")
	if !tt.HasText("当前挂单") && !tt.HasText("撤单") {
		t.Fatalf("open-orders page did not render its table: %v", tt.Texts())
	}
	shot(t, tt, "exchange-open-orders-cancel")
	click(t, tt, "撤单")
	if a.trading.Pending == nil || a.trading.Pending.Kind != "cancel" || a.trading.Pending.Order.ID != "live-cancel" {
		t.Fatalf("cancel did not open review for the working order: %+v", a.trading.Pending)
	}
	click(t, tt, "确认提交交易")
	if f.cancels != 1 {
		t.Fatalf("expected one cancel, got %d", f.cancels)
	}
	if a.trading.OpenOrderDone || len(a.trading.OpenOrders) != 0 {
		t.Fatalf("cancel must invalidate the open-orders snapshot: done=%v data=%+v", a.trading.OpenOrderDone, a.trading.OpenOrders)
	}
	if !a.trading.AutoOpenOrders {
		t.Fatal("cancel must keep the open-orders auto-query flag set")
	}
}

// The open-orders page has its own snapshot: toggling the order page's history
// filter must not wipe or overwrite it.
func TestOpenOrdersStateIsIsolatedFromOrderPage(t *testing.T) {
	a, f := tradingTestApp()
	f.orders = []trading.Order{{ID: "live-2", Symbol: "BTCUSDT"}}
	a.trading.Tab = "openorders"
	tt := newTester(a, true)
	tt.Frame()
	if len(a.trading.OpenOrders) != 1 {
		t.Fatal("open-orders snapshot missing")
	}
	a.trading.History = true
	tt.Frame()
	if len(a.trading.OpenOrders) != 1 {
		t.Fatal("toggling the order page's history filter wiped the open-orders snapshot")
	}
}

func TestTradeConfigViewShowsOfficialApplyLink(t *testing.T) {
	a, _ := tradingTestApp()
	a.trading.Tab = "config"
	a.trading.Config.Exchange = trading.Gate
	tt := newTester(a, true)
	text := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"还没有 API Key？", "申请 API", "Gate API 管理"} {
		if !strings.Contains(text, want) {
			t.Fatalf("config view lost API apply link %q: %s", want, text)
		}
	}
	a.trading.Config.Exchange = trading.OKX
	a.publishUI()
	tt.Frame()
	text = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(text, "OKX API 管理") || strings.Contains(text, "Gate API 管理") {
		t.Fatalf("apply link did not follow the selected exchange: %s", text)
	}
}

func TestTopExchangeTabPrefersSavedAccount(t *testing.T) {
	a, _ := tradingTestApp()
	a.trading.Profiles = []trading.Config{
		{ID: "binance-spot", Exchange: trading.Binance, Market: trading.Spot, Demo: false, APIKey: "binance-key", Secret: "s"},
		{ID: "gate-perp", Exchange: trading.Gate, Market: trading.Perpetual, Demo: false, APIKey: "gate-key", Secret: "s"},
		{ID: "coinbase-spot", Exchange: trading.Coinbase, Market: trading.Spot, Demo: false, APIKey: "cb-key", Secret: "s"},
		{ID: "coinbaseint-perp", Exchange: trading.CoinbaseInt, Market: trading.Perpetual, Demo: false, APIKey: "cbi-key", Secret: "s"},
		{ID: "krakenfut-perp", Exchange: trading.KrakenFutures, Market: trading.Perpetual, Demo: false, APIKey: "fut-key", Secret: "c2VjcmV0"},
	}
	a.trading.Config = a.trading.Profiles[0]

	a.chooseTradingProfileByTab(trading.Gate, trading.Spot, false)
	if a.trading.Config.ID != "gate-perp" || a.trading.Config.APIKey != "gate-key" {
		t.Fatalf("Gate tab did not restore its saved account: %+v", a.trading.Config)
	}

	a.trading.Config = a.trading.Profiles[3]
	a.chooseTradingProfileByTab(trading.Coinbase, trading.Perpetual, false)
	if a.trading.Config.ID != "coinbaseint-perp" {
		t.Fatalf("Coinbase tab did not keep its perpetual account: %+v", a.trading.Config)
	}

	a.trading.Config = a.trading.Profiles[0]
	a.chooseTradingProfileByTab(trading.Kraken, trading.Perpetual, false)
	if a.trading.Config.ID != "krakenfut-perp" {
		t.Fatalf("Kraken tab did not find the saved Futures account: %+v", a.trading.Config)
	}
}

func TestTradeOrderRequestUsesPanelUnits(t *testing.T) {
	a, _ := tradingTestApp()
	a.trading.Config = trading.Config{Exchange: trading.Gate, Market: trading.Perpetual, Demo: false, APIKey: "k", Secret: "s"}
	a.trading.Symbol, a.trading.Side, a.trading.Kind = "BTC_USDT", "buy", "limit"
	a.trading.Price, a.trading.Amount, a.trading.QuantityUnit = "60000", "0.15", "base"

	r, display, unit, err := a.tradeOrderRequest()
	if err != nil || r.Amount != "1500" || r.QuantityUnit != "base" || display != "0.15" || !strings.Contains(unit, "BTC") {
		t.Fatalf("base Gate order = %+v, %q, %q, %v", r, display, unit, err)
	}

	a.trading.Amount, a.trading.QuantityUnit = "9000", "quote"
	r, display, unit, err = a.tradeOrderRequest()
	if err != nil || r.Amount != "1500" || display != "9000" || !strings.Contains(unit, "USDT") {
		t.Fatalf("limit quote Gate order = %+v, %q, %q, %v", r, display, unit, err)
	}

	a.trading.Kind = "market"
	a.quotes["BTC_USDT"] = market.Ticker{Symbol: "BTC_USDT", Last: 60000}
	r, _, _, err = a.tradeOrderRequest()
	if err != nil || r.Amount != "1500" {
		t.Fatalf("market quote Gate order = %+v, %v", r, err)
	}

	a.trading.Config = trading.Config{Exchange: trading.Binance, Market: trading.Spot, Demo: false, APIKey: "k", Secret: "s"}
	a.trading.Symbol, a.trading.Kind, a.trading.Amount, a.trading.QuantityUnit = "BTCUSDT", "market", "100", "quote"
	r, _, _, err = a.tradeOrderRequest()
	if err != nil || r.Amount != "100" || r.QuantityUnit != "quote" {
		t.Fatalf("spot market quote order must stay in quote units: %+v, %v", r, err)
	}

	a.trading.Config = trading.Config{Exchange: trading.Bitget, Market: trading.Spot, Demo: false, APIKey: "k", Secret: "s"}
	a.trading.Amount, a.trading.QuantityUnit = "0.01", "base"
	a.quotes["BTCUSDT"] = market.Ticker{Symbol: "BTCUSDT", Last: 60000}
	r, _, _, err = a.tradeOrderRequest()
	if err != nil || r.Amount != "600" || r.QuantityUnit != "quote" {
		t.Fatalf("Bitget base market buy = %+v, %v", r, err)
	}
}

func TestTradeConfirmationShowsUserAmountForContractVenue(t *testing.T) {
	a, _ := tradingTestApp()
	a.trading.Enabled = true
	a.reviewTrade(tradeAction{
		Kind:          "place",
		Request:       trading.OrderRequest{Symbol: "BTC_USDT", Side: "buy", Type: "limit", Amount: "1500", Price: "60000", QuantityUnit: "base"},
		DisplayAmount: "0.15",
		DisplayUnit:   "按基础币数量 · BTC",
	})
	tt := newTester(a, true)
	text := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(text, "0.15 · 按基础币数量") || strings.Contains(text, "1500 ·") {
		t.Fatalf("confirmation showed wire contracts instead of the user amount: %s", text)
	}
}
