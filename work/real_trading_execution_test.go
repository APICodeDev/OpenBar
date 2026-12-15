package main

import (
	"testing"
	"time"

	"candle/trading"
)

func TestManualTradeInvalidatesStrategyAccount(t *testing.T) {
	a, _, _ := liveAuto(t)
	s := &a.realTrade
	st := a.autoAccountStateFor(s.Config)
	st.Updated = time.Now()
	var workers []func()
	a.spawn = func(fn func()) { workers = append(workers, fn) }
	s.Pending = &realAction{Kind: "close", Identity: s.identity,
		Position: trading.Position{Symbol: s.Symbol, Side: "long", Amount: "0.002"}}
	a.confirmRealTrade()
	if !s.Writing || len(workers) != 1 {
		t.Fatal("manual close was not submitted")
	}
	if !st.Updated.IsZero() {
		t.Fatal("strategy account still usable with pre-manual-trade positions")
	}
	if a.autoAccountReady(s.Config) {
		t.Fatal("strategy account ready during manual trade")
	}
}

func TestToolbarDiscardsAccountReplyFromBeforeTrade(t *testing.T) {
	a, _, f := liveAuto(t)
	s := &a.realTrade
	var replies []func()
	a.post = func(fn func()) { replies = append(replies, fn) }
	a.refreshRealTrading(false)
	if len(replies) != 1 {
		t.Fatalf("account replies = %d, want 1", len(replies))
	}
	oldReply := replies[0]
	a.post = func(fn func()) { fn() }
	f.balances = []trading.Balance{{Asset: "USDT", Free: "500"}}
	s.Pending = &realAction{Kind: "close", Identity: s.identity,
		Position: trading.Position{Symbol: s.Symbol, Side: "long", Amount: "0.002"}}
	a.confirmRealTrade()
	oldReply()
	if len(s.Balances) != 1 || s.Balances[0].Free != "500" {
		t.Fatalf("pre-trade reply replaced current balance: %+v", s.Balances)
	}
	if s.Querying {
		t.Fatal("account query stuck after discarded reply")
	}
}

func TestManualTradeDiscardsStrategyQueryStartedDuringWrite(t *testing.T) {
	a, _, _ := liveAuto(t)
	s := &a.realTrade
	cfg := s.Config
	st := a.autoAccountStateFor(cfg)
	var workers []func()
	a.spawn = func(fn func()) { workers = append(workers, fn) }
	s.Pending = &realAction{Kind: "close", Identity: s.identity,
		Position: trading.Position{Symbol: s.Symbol, Side: "long", Amount: "0.002"}}
	a.confirmRealTrade()
	a.refreshAutoAccount(st, []realIdentity{s.identity})
	if len(workers) != 2 {
		t.Fatalf("workers=%d, want trade and account query", len(workers))
	}
	trade, preFillQuery := workers[0], workers[1]
	trade()
	preFillQuery()
	if !st.Updated.IsZero() {
		t.Fatal("query from before manual trade completion made strategy account fresh")
	}
}

func TestManualAliasTradeInvalidatesStrategyAccount(t *testing.T) {
	a, _, _ := liveAuto(t)
	cfg := a.realTrade.Config
	st := a.autoAccountStateFor(cfg)
	alias := cfg
	alias.ID, alias.Name = "alias", "alias"
	a.trading.Profiles[0].Default = false
	alias.Default = true
	a.trading.Profiles = append(a.trading.Profiles, alias)
	id := realIdentity{Config: alias, Symbol: a.realTrade.Symbol, Chart: a.realTrade.Chart}
	a.bindRealIdentity(id)
	a.realTrade.Updated = time.Now()
	var workers []func()
	a.spawn = func(fn func()) { workers = append(workers, fn) }
	a.realTrade.Pending = &realAction{Kind: "close", Identity: id,
		Position: trading.Position{Symbol: id.Symbol, Side: "long", Amount: "0.002"}}
	a.confirmRealTrade()
	if len(workers) != 1 {
		t.Fatal("alias manual order not dispatched")
	}
	if !st.Updated.IsZero() {
		t.Fatal("alias profile left strategy account snapshot fresh")
	}
}

func TestAutoAliasTradeDiscardsToolbarQuery(t *testing.T) {
	a, _, f := liveAuto(t)
	cfg := a.realTrade.Config
	alias := cfg
	alias.ID, alias.Name = "alias", "alias"
	a.trading.Profiles[0].Default = false
	alias.Default = true
	a.trading.Profiles = append(a.trading.Profiles, alias)
	id := realIdentity{Config: alias, Symbol: a.realTrade.Symbol, Chart: a.realTrade.Chart}
	a.bindRealIdentity(id)
	s := &a.realTrade
	s.Updated = time.Now()
	var replies []func()
	a.post = func(fn func()) { replies = append(replies, fn) }
	a.refreshRealTrading(false)
	if len(replies) != 1 {
		t.Fatalf("query replies=%d", len(replies))
	}
	old := replies[0]
	a.post = func(fn func()) { fn() }
	f.balances = []trading.Balance{{Asset: "USDT", Free: "500"}}
	s.Pending = &realAction{Kind: "close", Auto: true,
		Identity: realIdentity{Config: cfg, Symbol: id.Symbol, Chart: id.Chart},
		Position: trading.Position{Symbol: id.Symbol, Side: "long", Amount: "0.002"}}
	a.confirmRealTrade()
	old()
	if len(s.Balances) != 1 || s.Balances[0].Free != "500" {
		t.Fatalf("alias trade accepted stale toolbar query: %+v", s.Balances)
	}
}

func TestAliasInvalidationLeavesOtherAccountsFresh(t *testing.T) {
	a, _, _ := liveAuto(t)
	cfg := a.realTrade.Config
	cases := []struct {
		name string
		cfg  trading.Config
	}{
		{name: "other key", cfg: cfg},
		{name: "demo", cfg: cfg},
		{name: "market", cfg: cfg},
		{name: "account mode", cfg: cfg},
		{name: "exchange", cfg: cfg},
	}
	cases[0].cfg.APIKey = "other-key"
	cases[1].cfg.Demo = true
	cases[2].cfg.Market = trading.Spot
	cases[3].cfg.AccountMode = "unified"
	cases[4].cfg.Exchange = trading.OKX
	for i, tc := range cases {
		tc.cfg.ID = tc.name
		st := a.autoAccountStateFor(tc.cfg)
		st.Updated = time.Now()
		a.invalidateAutoAccount(cfg)
		if st.Updated.IsZero() {
			t.Fatalf("unrelated account %d (%s) invalidated", i, tc.name)
		}
	}
}

// A manual confirmation arriving while a strategy order is in flight must
// survive: the review dialog used to be cleared with no order and no message.
func TestManualConfirmationSurvivesBusyAccount(t *testing.T) {
	a := testApp()
	cfg := trading.Config{Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{cfg}
	a.symbol = "BTCUSDT"
	s := &a.realTrade
	s.Config = cfg
	s.identity = realIdentity{Config: cfg, Symbol: "BTCUSDT", Chart: "BTCUSDT"}
	s.On = true
	s.Updated = time.Now()
	s.Writing = true // a strategy order owns the write slot
	s.Pending = &realAction{Kind: "close", Identity: s.identity,
		Position: trading.Position{Symbol: "BTCUSDT", Side: "long", Amount: "0.01"}}
	a.confirmRealTrade()
	if s.Pending == nil {
		t.Fatal("busy account silently discarded the manual confirmation")
	}
	if s.Message == "" {
		t.Fatal("busy account left no reason for the discarded confirmation")
	}
}
