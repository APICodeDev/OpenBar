// Ported from https://github.com/zadescoxp/order-flow-screener (Apache-2.0, commit d65197f): lib/managers/marketDataManager.ts and lib/engine/alerts.ts, rewritten in Go and changed.

package main

import (
	"context"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/deriv"
	"candle/lang"
	"candle/market"
)

// A Binance perpetual's liquidations, as its stream tells them while
// something reads them: a chart's 爆仓 pane, or an alert watching for a
// large one. Binance tells at most one a second for a market, the newest,
// so this is a sample of them, not every one; and it has no history of
// them, so they are known from when the stream began only.

// liqMaxAge is how late a liquidation may come and still be one: a stream
// reconnecting can tell one again long after.
const liqMaxAge = 60 * time.Second

// liqKeep is how many are kept for a market, the newest.
const liqKeep = 20_000

// liqSource is where a perpetual's liquidations come from: Binance's
// stream (market.Perp), a fake in the tests.
type liqSource interface {
	StreamForceOrders(ctx context.Context, symbol string, fn func(market.ForceOrder)) error
}

// liqFeed is a market's liquidations since its stream began, by time.
// Only the main thread touches it.
type liqFeed struct {
	sym   string
	stop  context.CancelFunc
	since int64 // when the stream began, Unix ms
	list  []deriv.Liquidation
	seen  map[string]bool
	rev   int64
}

// liqReader marks the kinds reading the liquidations.
type liqReader interface{ readsLiqs() }

// liqsWanted are the markets something reads the liquidations of: the
// charts' with a 爆仓 pane, the tabs not shown's too, and the
// large-liquidation alerts'.
func (a *application) liqsWanted() []string {
	var out []string
	add := func(sym string) {
		if binancePerp(sym) && !slices.Contains(out, sym) {
			out = append(out, sym)
		}
	}
	for _, c := range a.allCells() {
		for _, ind := range c.indicators {
			if k, ok := kindOf(ind.Kind); ok {
				if _, reads := k.live.(liqReader); reads {
					add(c.symbol)
				}
			}
		}
	}
	for _, al := range a.set.Alerts {
		if al.Active && al.Cond == "liq" {
			add(al.Symbol)
		}
	}
	return out
}

// syncLiqs follows the markets liqsWanted, and lets go of the others, with
// what came of them.
func (a *application) syncLiqs() {
	want := a.liqsWanted()
	for sym, f := range a.liqs {
		if !slices.Contains(want, sym) {
			f.stop()
			delete(a.liqs, sym)
		}
	}
	for _, sym := range want {
		if a.liqs[sym] != nil {
			continue
		}
		src, ok := a.liqsOf(sym)
		if !ok {
			continue
		}
		ctx, stop := context.WithCancel(context.Background())
		f := &liqFeed{sym: sym, stop: stop, since: time.Now().UnixMilli(), seen: map[string]bool{}}
		a.liqs[sym] = f
		a.spawn(func() {
			for pause := time.Second; ; pause = min(pause*2, time.Minute) {
				began := time.Now()
				src.StreamForceOrders(ctx, sym, func(o market.ForceOrder) {
					at := time.Now()
					a.postStream(sym, nil, func() {
						if a.liqs[sym] == f {
							a.addLiq(f, o, at)
						}
					})
				})
				if time.Since(began) > time.Minute {
					pause = time.Second
				}
				if !sleep(ctx, pause) {
					return
				}
			}
		})
	}
}

// addLiq keeps o, heard at, unless it came too late or was heard before,
// and fires the alerts it is large enough for.
func (a *application) addLiq(f *liqFeed, o market.ForceOrder, at time.Time) {
	id := fmt.Sprintf("%s-%d-%v", o.Symbol, o.T, o.Sell)
	if at.UnixMilli()-o.T > liqMaxAge.Milliseconds() || f.seen[id] {
		return
	}
	if len(f.seen) > 2*liqKeep {
		clear(f.seen)
	}
	f.seen[id] = true
	l := deriv.Liquidation{ID: id, T: o.T, Long: o.Sell, Price: o.Price, Qty: o.Qty, Notional: o.Price * o.Qty}
	i := sort.Search(len(f.list), func(i int) bool { return f.list[i].T > l.T })
	f.list = slices.Insert(f.list, i, l)
	if len(f.list) > liqKeep {
		f.list = slices.Delete(f.list, 0, len(f.list)-liqKeep)
	}
	f.rev++
	a.liqAlerts(f.sym, l, at)
}

// liqCooldown is how long an alert firing every time keeps quiet after it
// fired: a cascade's liquidations come a second apart.
const liqCooldown = 5 * time.Second

// liqAlerts fires the large-liquidation alerts on sym that l is as large as.
func (a *application) liqAlerts(sym string, l deriv.Liquidation, now time.Time) {
	fired := false
	for i := range a.set.Alerts {
		al := &a.set.Alerts[i]
		if !al.Active || al.Cond != "liq" || al.Symbol != sym || l.Notional < al.Price {
			continue
		}
		if al.expired(now) {
			al.Active, fired = false, true
			continue
		}
		if !al.Once && al.TriggeredAt > 0 && now.Sub(time.UnixMilli(al.TriggeredAt)) < liqCooldown {
			continue
		}
		al.TriggeredAt = now.UnixMilli()
		if al.Once {
			al.Active = false
		}
		fired = true
		a.fireAlert(*al, l.Price, 0, a.liqText(sym, l), now)
	}
	if fired {
		a.save()
	}
}

// liqText reads a liquidation out: 多头爆仓 $312.5K · 6.25 @ 50,000.0.
func (a *application) liqText(sym string, l deriv.Liquidation) string {
	side := "空头爆仓"
	if l.Long {
		side = "多头爆仓"
	}
	return lang.T(side) + " $" + formatVolume(l.Notional) + " · " + strconv.FormatFloat(l.Qty, 'f', -1, 64) + " @ " + a.commaPrice(sym, l.Price)
}

// The 爆仓 kind's parameter: the notional (USDT) a liquidation is drawn as
// a bubble over the candles from, 0 for none.
const liqBubble = 0

// liqKind is 爆仓: the liquidations' notional in each bar, the shorts'
// above zero, the longs' below, and the large ones as bubbles over the
// candles.
type liqKind struct{}

func (liqKind) readsLiqs() {}

func (liqKind) rev(a *application) int64 {
	if f := a.liqs[a.symbol]; f != nil {
		return f.rev
	}
	return 0
}

func (liqKind) fill(a *application, bars []market.Bar, _ []float64, out [][]float64) {
	f := a.liqs[a.symbol]
	if f == nil || len(bars) == 0 {
		return
	}
	ivMs := a.intervalMs()
	for i, b := range bars {
		if b.T+ivMs > f.since { // from the bar the stream began in on
			out[0][i], out[1][i] = 0, 0
		}
	}
	for _, l := range f.list {
		i := sort.Search(len(bars), func(i int) bool { return bars[i].T > l.T }) - 1
		if i < 0 || l.T >= bars[i].T+ivMs {
			continue
		}
		if l.Long {
			out[1][i] -= l.Notional
		} else {
			out[0][i] += l.Notional
		}
	}
}

func (liqKind) status(a *application) (string, bool) { return perpStatus(a) }

// liqWindows are the buckets the legend reads the pace in, 20 of each.
var liqWindows = []struct {
	name string
	ms   int64
}{{"15s", 15_000}, {"1m", 60_000}, {"5m", 300_000}}

var paceNames = []string{"安静", "活跃", "连环"}

// liqPace is how busy sym's liquidations are now in buckets ms long.
func liqPace(f *liqFeed, ms int64, now int64) deriv.Pace {
	return deriv.PaceOf(deriv.Buckets(f.list, ms, 20, now), deriv.CascadeFloor(ms))
}

// legend is the pace in each window, and since when they are known.
func (l liqKind) legend(a *application, k palette) []ui.Span {
	f := a.liqs[a.symbol]
	if f == nil {
		return nil
	}
	now := time.Now().UnixMilli()
	var out []ui.Span
	for _, w := range liqWindows {
		p := liqPace(f, w.ms, now)
		col := map[deriv.Pace]s.Color{deriv.Quiet: k.muted, deriv.Active: k.text, deriv.Cascade: k.amber}[p]
		out = append(out, span("  "+w.name+" ", 12, k.muted, 0), span(lang.T(paceNames[p]), 12, col, 0))
	}
	since := time.UnixMilli(f.since).In(a.set.Chart.loc()).Format("15:04")
	return append(out, span("  "+lang.F("自 %s 起 · 币安每秒至多推一笔，非全量", since), 12, k.muted, 0))
}

// drawLiqBubbles draws, over the candles, the liquidations of the 爆仓
// panes on the chart as large as their parameter or larger: a circle at
// the price and bar each was filled in, its area as its notional, red for
// a long's, green for a short's.
func (a *application) drawLiqBubbles(p *ui.Painter, plot ui.Rect, bars []market.Bar, from, to int, x func(int) float32, y func(float64) float32, k palette) {
	f := a.liqs[a.symbol]
	if f == nil || len(bars) == 0 {
		return
	}
	floor := math.Inf(1)
	for _, ind := range a.indicators {
		if kind, ok := kindOf(ind.Kind); ok && a.indShown(&ind) && len(ind.Params) > liqBubble && ind.Params[liqBubble] > 0 {
			if _, reads := kind.live.(liqReader); reads {
				floor = min(floor, ind.Params[liqBubble])
			}
		}
	}
	if math.IsInf(floor, 1) {
		return
	}
	ivMs := a.intervalMs()
	lo, hi := bars[from].T, bars[to].T+ivMs
	for _, l := range f.list {
		if l.Notional < floor || l.T < lo || l.T >= hi {
			continue
		}
		i := sort.Search(len(bars), func(i int) bool { return bars[i].T > l.T }) - 1
		r := float32(4 * math.Sqrt(l.Notional/floor))
		r = min(r, 28)
		col := k.up
		if l.Long {
			col = k.down
		}
		cx, cy := x(i), y(l.Price)
		box := ui.Rect{X: cx - r, Y: cy - r, W: 2 * r, H: 2 * r}
		if box.Y+box.H < plot.Y || box.Y > plot.Y+plot.H {
			continue
		}
		p.Fill(box, col.Alpha(0.35), r)
		p.Border(box, col.Alpha(0.9), 1, r)
	}
}
