package main

import (
	"fmt"
	"math"
	"testing"
	"time"

	"candle/pine"
	"candle/trading"
)

func TestAutoPrimarySignalsStayBoundWhenAnotherChartReusesIndicatorID(t *testing.T) {
	a, _ := multiAuto(t)
	a.armAutoTrade()
	run := a.autoState()
	want := a.runSignals(run)
	if len(want) == 0 {
		t.Fatal("bound BTC strategy produced no signals")
	}

	// Indicator IDs are local to a chart; two charts commonly both use ID 1.
	a.cells[1].indicators[0].ID = run.IndID
	a.setActive(1)
	got := a.runResultSignals(run)
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatal("BTC run consumed another chart's signals after switching to ETH")
	}
}

func TestAutoPrimarySignalsStayBoundWhenTimeframeReusesIndicatorID(t *testing.T) {
	a, _ := multiAuto(t)
	a.armAutoTrade()
	run := a.autoState()
	want := a.runSignals(run)
	a.cells[1].symbol = run.Symbol
	a.cells[1].indicators[0].ID = run.IndID
	a.setActive(1)
	if got := a.runResultSignals(run); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatal("1h run consumed the active 4h chart's signals")
	}
}

func TestAutoRunSyntheticSignalsDoNotChangeWhenChartLosesFocus(t *testing.T) {
	for _, chartType := range []string{"heikin", "renko"} {
		t.Run(chartType, func(t *testing.T) {
			a, _ := multiAuto(t)
			a.set.Chart.Type = chartType
			a.armAutoTrade()
			run := a.autoState()
			want := a.runResultSignals(run)
			if len(want) == 0 {
				t.Fatal("active chart produced no signals")
			}
			a.setActive(1)
			if got := a.runResultSignals(run); fmt.Sprint(got) != fmt.Sprint(want) {
				t.Fatal("strategy signals changed when its chart lost focus")
			}
		})
	}
}

func TestAutoRunKeepsLiveSignalsAndBarTimesDuringChartReplay(t *testing.T) {
	a, _ := multiAuto(t)
	a.armAutoTrade()
	run := a.autoState()
	want := fmt.Sprint(a.runResultSignals(run))
	wantClosed, wantPrev, ok := a.runBarTimes(run)
	if !ok {
		t.Fatal("no closed live bar")
	}
	a.replay.active, a.replay.full = true, a.bars
	a.bars = a.bars[:150]
	if got := fmt.Sprint(a.runResultSignals(run)); got != want {
		t.Error("live strategy consumed historical replay signals")
	}
	if closed, prev, ok := a.runBarTimes(run); !ok || closed != wantClosed || prev != wantPrev {
		t.Errorf("live cursor followed replay: closed=%d prev=%d ok=%v, want %d %d", closed, prev, ok, wantClosed, wantPrev)
	}
}

func TestAutoRunAmbiguousChartBindingPausesInsteadOfChoosingFirst(t *testing.T) {
	a, _ := multiAuto(t)
	a.armAutoTrade()
	run := a.autoState()
	dup := newCell(a.cells[0].saved(), a.set.Chart)
	dup.bars = a.cells[0].bars
	dup.indicators[0].Params = []float64{15, 55}
	a.cells = append([]*cell{dup}, a.cells...)
	if cl := a.autoRunCell(run); cl != nil {
		t.Fatal("ambiguous strategy binding selected an arbitrary chart")
	}
	if got := a.runResultSignals(run); len(got) != 0 {
		t.Fatal("ambiguous strategy binding produced tradable signals")
	}
	a.pollOneAuto(run)
	if run.Error == "" {
		t.Fatal("ambiguous strategy binding was not surfaced as paused")
	}
	a.autoState().Dialog, a.autoTab = true, 1
	tt := newTester(a, true)
	tt.Frame()
	if !tt.HasText(run.Error) {
		t.Fatal("manager did not show the ambiguous binding as paused")
	}
}

func TestAutoRunMissingIndicatorDoesNotUseSameMarketChart(t *testing.T) {
	a, _ := multiAuto(t)
	a.armAutoTrade()
	run := a.autoState()
	a.cells[0].indicators = nil
	if cl := a.autoRunCell(run); cl != nil {
		t.Fatal("deleted strategy still resolved to an apparently healthy chart")
	}
}

func TestAutoRunInvalidatesChangedBitgetAccountMode(t *testing.T) {
	a, _ := multiAuto(t)
	cfg := a.trading.Profiles[0]
	cfg.Exchange, cfg.AccountMode = trading.Bitget, "classic"
	a.trading.Profiles[0] = cfg
	a.trading.Profiles[0].Name = "renamed"
	if !a.autoAccountStillValid(cfg) {
		t.Fatal("display-name change invalidated the account")
	}
	a.trading.Profiles[0].AccountMode = "unified"
	if a.autoAccountStillValid(cfg) {
		t.Fatal("classic-account run stayed valid after profile changed to UTA")
	}
}

func TestAutoRunRejectsDifferentFeedForSameAccountPosition(t *testing.T) {
	a, _ := multiAuto(t)
	a.armAutoTrade()
	run := a.newAutoRunOn(2, "Other feed", "BYBIT:BTCUSDT.P", "4h")
	if a.armRun(run) {
		t.Fatal("two feeds armed strategies against the same account position")
	}
}

func TestAutoRunDifferentFeedOnDistinctAccountDoesNotConflict(t *testing.T) {
	a, _ := multiAuto(t)
	a.armAutoTrade()
	run := a.newAutoRunOn(2, "Other account", "BYBIT:BTCUSDT.P", "4h")
	run.Cfg = a.autoTrade.Cfg
	run.Cfg.Account.ID = "other-account"
	run.Cfg.Account.APIKey = "other-api-key"
	if a.autoRunsConflict(a.autoState(), run) {
		t.Fatal("distinct API accounts were treated as the same position")
	}
	// The same market on a different API account is an independent exposure.
	run.Symbol = a.autoTrade.Symbol
	if a.autoRunsConflict(a.autoState(), run) {
		t.Fatal("different accounts must run the same market independently")
	}
	// Two runs on one account still fight over the same native position.
	run.Cfg.Account = a.autoTrade.Cfg.Account
	if !a.autoRunsConflict(a.autoState(), run) {
		t.Fatal("same account and native position must conflict")
	}
}

func TestAutoRunUnavailableFeedPausesAndResyncsWithoutBackfill(t *testing.T) {
	for _, state := range []string{"loading", "connecting", "reconnecting"} {
		t.Run(state, func(t *testing.T) {
			a, res, f := liveAuto(t)
			run := a.autoState()
			last := closeLastBar(a)
			cursor := a.bars[len(a.bars)-2].T
			run.LastBarT = cursor
			res.Signals = []pine.StrategySignal{{Time: last.T, Kind: "entry", ID: "during-outage", Side: 1, SL: math.NaN(), TP: math.NaN()}}
			injectAutoResult(t, a, res)
			switch state {
			case "loading":
				a.loading = true
			case "connecting":
				a.stream = connecting
			case "reconnecting":
				a.stream = reconnecting
			}
			a.pollOneAuto(run)
			if run.LastBarT != cursor || len(f.places) != 0 {
				t.Fatal("unavailable feed advanced the signal cursor or submitted an order")
			}
			if run.Error == "" {
				t.Fatal("unavailable feed did not show a paused reason")
			}
			if state == "loading" {
				a.autoState().Dialog, a.autoTab = true, 1
				tt := newTester(a, true)
				tt.Frame()
				if !tt.HasText(run.Error) {
					t.Fatal("manager did not show unavailable-feed pause")
				}
			}

			a.loading, a.stream = false, live
			a.pollOneAuto(run)
			a.pollOneAuto(run)
			if run.LastBarT != last.T || len(f.places) != 0 || len(run.Queue) != 0 {
				t.Fatal("feed recovery backfilled outage signals instead of resynchronizing")
			}
			if run.Error != "" {
				t.Fatalf("feed recovery retained paused reason: %s", run.Error)
			}
			next := last
			next.T += time.Hour.Milliseconds()
			a.bars = append(a.bars, next)
			a.clock += time.Hour.Milliseconds()
			res.Signals = []pine.StrategySignal{{Time: next.T, Kind: "entry", ID: "after-recovery", Side: 1, SL: math.NaN(), TP: math.NaN()}}
			injectAutoResult(t, a, res)
			a.pollOneAuto(run)
			if len(f.places) != 1 {
				t.Fatalf("fresh post-recovery signal did not resume: orders=%d error=%s", len(f.places), run.Error)
			}
		})
	}
}
