package main

// Regression tests for defects found while auditing the manual and
// strategy-driven live trading flows: a rejected review that stalls every
// later order, market entries logged with a zero price, and background runs
// unable to see their own protective orders.

import (
	"context"
	"errors"
	"math"
	"net/http"
	"testing"
	"time"

	"candle/pine"
	"candle/trading"
)

// A rejected client construction must not leave Pending set, otherwise every
// later manual order and all strategy runs stall behind it.
func TestAuditPendingClearedOnClientFailure(t *testing.T) {
	a, _ := armedAuto(t)
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) {
		return nil, errors.New("client unavailable")
	}
	a.spawn = func(fn func()) { fn() }
	a.realTrade.schedule = func(context.Context, func()) {}

	s := &a.realTrade
	s.Updated = time.Now()
	s.Pending = &realAction{Kind: "entry", Identity: s.identity,
		Request: trading.OrderRequest{Symbol: "BTCUSDT", Side: "buy", Type: "market", Amount: "0.001"}}

	a.confirmRealTrade()
	if s.Pending != nil {
		t.Fatal("Pending still set after client failure; blocks every later order")
	}
}

// A market entry has no limit price in its request. The log must record the
// run's quoted price so the manager shows a meaningful fill reference.
func TestAuditMarketEntryLogPrice(t *testing.T) {
	a, _, _ := liveAuto(t)
	at := a.autoState()
	bars := a.cells[0].live()
	sig := pine.StrategySignal{Time: bars[len(bars)-1].T, Kind: "entry", ID: "L", Side: 1, Price: 100, SL: math.NaN(), TP: math.NaN()}
	a.autoEntry(at, sig)
	if len(a.autoOrders) == 0 {
		t.Fatal("no auto order recorded")
	}
	if got := a.autoOrders[0].Price; got <= 0 {
		t.Fatalf("market entry logged price=%v, want the run's quote", got)
	}
}

// Background runs trade markets other than the active chart. Their protective
// orders must be refreshed into s.Orders so autoExit can cancel them on close;
// the UI still filters by the active symbol for display.
func TestAuditBackgroundProtectionOrdersVisible(t *testing.T) {
	a, f := multiAuto(t)
	// A run on ETH while the active chart/account symbol is BTC.
	ethCand := a.newAutoRunOn(a.cells[1].indicators[0].ID, "ETH MA", "ETHUSDT.P", "4h")
	a.addCandidate(*ethCand)

	ethOrder := trading.Order{ID: "eth-sl", Symbol: "ETHUSDT", Side: "sell", Type: "stop_market", Algo: true, ReduceOnly: true, PositionSide: "long", TriggerPrice: "180", Status: "new"}
	// The fake API returns all orders regardless of symbol; emulate the
	// exchange by letting the test record what symbols were queried.
	f.orders = []trading.Order{
		{ID: "btc-order", Symbol: "BTCUSDT", Type: "limit", Status: "new"},
		ethOrder,
	}
	// Arming so runningAutoRuns includes the ETH run.
	ethRun := a.findAutoRun(ethCand.Key)
	if ethRun == nil {
		t.Fatal("ETH run not registered")
	}
	ethRun.On = true
	a.refreshRealTrading(true)

	found := false
	for _, o := range a.realTrade.Orders {
		if o.Symbol == "ETHUSDT" {
			found = true
		}
	}
	if !found {
		t.Fatal("background ETH protective order not loaded into s.Orders")
	}
}
