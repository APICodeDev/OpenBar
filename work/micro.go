// Ported from https://github.com/zadescoxp/order-flow-screener (Apache-2.0, commit d65197f): lib/engine/microstructure.ts, lib/managers/marketDataManager.ts, rewritten in Go and changed.

package main

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// Absorption: heavy aggressive volume at one price that fails to move the
// price through it. Iceberg: a level on the book that keeps refilling after
// more than it showed has traded against it. Both are heuristics, worked
// out from the trades and the book as they stream, from when they began.
const (
	absKeep   = 30   // the windows the average window is over
	iceWarmup = 50   // the trades the average trade needs first
	microKeep = 2000 // the events kept
)

// absOptions tune the absorption detector.
type absOptions struct {
	windowMs int64   // the windows the trades are summed in
	minRatio float64 // a row's volume at least this many average windows' total
	minShare float64 // and this share of the window's volume on its side
	slack    int64   // the price may trade this many rows through it
	warmup   int     // the windows the average needs before any
}

// iceOptions tune the iceberg detector.
type iceOptions struct {
	minTraded float64 // traded at least this many times what the level first showed
	minRefill float64 // still showing this share of what it first did
	idleMs    int64   // confirmed once the level has not traded for this long
	maxAgeMs  int64   // or has been watched this long
	minPrint  float64 // traded at least this many average trades
	minShown  float64 // and first showed at least this many
}

// The detectors' settings: Order Flow Screener's, but for minShown, which
// it does not have (0). A level showing dust that the price runs through is
// refilled by the next orders at the best price, as any is: two twenty
// minutes of BTC's perpetual found 9 and 7 such "icebergs", each first
// showing 0.002 to 0.009 BTC, and none else; replayed, the 7 held a minute
// as often as the price did at the same moments (2 and 3 of 7). Loosened,
// absorption held no more often either (6 of 11 and 6): its thresholds
// stay, finding none in either recording.
var (
	absDefault = absOptions{windowMs: 10_000, minRatio: 1, minShare: 0.5, slack: 1, warmup: 6}
	iceDefault = iceOptions{minTraded: 1.5, minRefill: 0.5, idleMs: 3_000, maxAgeMs: 30_000, minPrint: 10, minShown: 1}
)

// microEvent is an absorption or an iceberg found: the side that held
// (bid: buyers absorbed the selling), at price, from start to time (Unix
// ms), the volume traded into it, and its ratio: to the average window's
// for an absorption, to what the level showed for an iceberg.
type microEvent struct {
	iceberg      bool
	bid          bool
	price        float64
	start, time  int64
	volume       float64
	ratio, shown float64 // shown: what an iceberg's level first showed
}

type absWindow struct {
	start               int64
	buy, sell           map[int64]float64 // by row
	buyTotal, sellTotal float64
	high, low, closeRow int64
}

// absorption finds absorptions in the trades as they come, rows tick high.
type absorption struct {
	o      absOptions
	w      *absWindow
	totals []float64
}

func (d *absorption) onTrade(t market.Trade, tick float64) []microEvent {
	start := t.T - t.T%d.o.windowMs
	var out []microEvent
	if d.w != nil && start > d.w.start {
		out = d.close(tick)
		d.w = nil
	}
	if d.w == nil {
		d.w = &absWindow{start: start, buy: map[int64]float64{}, sell: map[int64]float64{}, high: math.MinInt64, low: math.MaxInt64}
	}
	w := d.w
	row := int64(math.Round(t.Price / tick))
	if t.Buy {
		w.buy[row] += t.Qty
		w.buyTotal += t.Qty
	} else {
		w.sell[row] += t.Qty
		w.sellTotal += t.Qty
	}
	w.high, w.low, w.closeRow = max(w.high, row), min(w.low, row), row
	return out
}

func (d *absorption) close(tick float64) []microEvent {
	w := d.w
	ready := len(d.totals) >= d.o.warmup
	avg := 0.0
	for _, v := range d.totals {
		avg += v
	}
	if ready {
		avg /= float64(len(d.totals))
	}
	d.totals = append(d.totals, w.buyTotal+w.sellTotal)
	if len(d.totals) > absKeep {
		d.totals = d.totals[1:]
	}
	if !ready || avg <= 0 {
		return nil
	}
	var out []microEvent
	o := d.o
	end := w.start + o.windowMs
	for row, v := range w.sell { // sellers hitting one bid while the price holds at or above it
		if v < avg*o.minRatio || v < w.sellTotal*o.minShare || w.low < row-o.slack || w.closeRow < row {
			continue
		}
		out = append(out, microEvent{bid: true, price: float64(row) * tick, start: w.start, time: end, volume: v, ratio: v / avg})
	}
	for row, v := range w.buy { // buyers lifting one offer while it holds at or below it
		if v < avg*o.minRatio || v < w.buyTotal*o.minShare || w.high > row+o.slack || w.closeRow > row {
			continue
		}
		out = append(out, microEvent{price: float64(row) * tick, start: w.start, time: end, volume: v, ratio: v / avg})
	}
	return out
}

type iceKey struct {
	bid   bool
	price float64
}

type iceCand struct {
	shown0, shown, traded float64
	refills               int
	first, last           int64
}

// icebergs watches the levels the trades hit on the book.
type icebergs struct {
	o iceOptions
	c map[iceKey]*iceCand
}

func sizeAt(levels []market.DepthLevel, price float64) float64 {
	for _, l := range levels {
		if l.Price == price {
			return l.Qty
		}
	}
	return 0
}

// onTrade counts a trade into the level it hit, watched from when it first
// shows on top, the book as it was last.
func (ic *icebergs) onTrade(t market.Trade, top market.OrderBook) {
	if ic.c == nil {
		ic.c = map[iceKey]*iceCand{}
	}
	k := iceKey{bid: !t.Buy, price: t.Price}
	c := ic.c[k]
	if c == nil {
		side := top.Asks
		if k.bid {
			side = top.Bids
		}
		shown := sizeAt(side, t.Price)
		if shown <= 0 {
			return
		}
		c = &iceCand{shown0: shown, shown: shown, first: t.T}
		ic.c[k] = c
	}
	c.traded += t.Qty
	c.last = t.T
}

// onBook follows what the levels watched show.
func (ic *icebergs) onBook(top market.OrderBook) {
	for k, c := range ic.c {
		side := top.Asks
		if k.bid {
			side = top.Bids
		}
		size := sizeAt(side, k.price)
		if size > c.shown {
			c.refills++
		}
		c.shown = size
	}
}

// evaluate confirms or drops the levels done with: idle a while, or
// watched long enough. avg is the average trade.
func (ic *icebergs) evaluate(now int64, avg float64) []microEvent {
	var out []microEvent
	o := ic.o
	for k, c := range ic.c {
		if now-c.last < o.idleMs && now-c.first < o.maxAgeMs {
			continue
		}
		delete(ic.c, k)
		if c.traded < o.minPrint*avg || c.shown0 < o.minShown*avg || c.traded < c.shown0*o.minTraded ||
			c.shown < c.shown0*o.minRefill || c.refills == 0 {
			continue
		}
		out = append(out, microEvent{iceberg: true, bid: k.bid, price: k.price, start: c.first, time: c.last,
			volume: c.traded, ratio: c.traded / c.shown0, shown: c.shown0})
	}
	return out
}

// micro is a chart's detectors and what they found, from the trades
// streamed: the main thread's.
type micro struct {
	abs    absorption
	ice    icebergs
	q      float64 // the trades streamed, for the average trade
	n      int
	events []microEvent
}

// microTrades runs the trades streamed to the chart through its detectors.
func (a *application) microTrades(fp *footprint, trades []market.Trade) {
	m := &fp.micro
	if m.ice.c == nil {
		m.abs.o, m.ice.o = absDefault, iceDefault
	}
	f := a.books[a.symbol]
	var found []microEvent
	for _, t := range trades {
		m.q, m.n = m.q+t.Qty, m.n+1
		found = append(found, m.abs.onTrade(t, fp.step)...)
		if f != nil && f.rev != 0 {
			m.ice.onTrade(t, f.top)
		}
	}
	a.microFound(fp, found)
}

// microBook follows the book of sym on the charts of it with trades
// streaming, the tabs not shown's too, and confirms their icebergs.
func (a *application) microBook(sym string, f *bookFeed) {
	for _, c := range a.allCells() {
		if c.fp == nil || c.symbol != sym {
			continue
		}
		a.on(c, func() {
			m := &c.fp.micro
			if m.ice.c == nil {
				return
			}
			m.ice.onBook(f.top)
			if m.n >= iceWarmup {
				a.microFound(c.fp, m.ice.evaluate(c.fp.newest, m.q/float64(m.n)))
			}
		})
	}
}

// microFound keeps what the detectors found, and alerts of it where the
// chart's kind asks to.
func (a *application) microFound(fp *footprint, found []microEvent) {
	if len(found) == 0 {
		return
	}
	m := &fp.micro
	m.events = append(m.events, found...)
	if over := len(m.events) - microKeep; over > 0 {
		m.events = m.events[over:]
	}
	for _, ind := range a.indicators {
		if ind.Kind == "micro" && a.indShown(&ind) && len(ind.Params) > 0 && ind.Params[0] == 1 {
			for _, ev := range found {
				a.microAlert(a.symbol, a.microText(a.symbol, ev))
			}
			return
		}
	}
}

// microText says what an event was.
func (a *application) microText(sym string, ev microEvent) string {
	price, vol := a.priceText(sym, ev.price), fpQty(ev.volume)
	switch {
	case ev.iceberg && ev.bid:
		return lang.F("冰山买单 %s：成交 %s，是挂出 %s 的 %.1f 倍，仍在补单", price, vol, fpQty(ev.shown), ev.ratio)
	case ev.iceberg:
		return lang.F("冰山卖单 %s：成交 %s，是挂出 %s 的 %.1f 倍，仍在补单", price, vol, fpQty(ev.shown), ev.ratio)
	case ev.bid:
		return lang.F("吸收：%s 处卖出 %s（平均 10 秒成交量的 %.1f 倍），价格守住", price, vol, ev.ratio)
	}
	return lang.F("吸收：%s 处买入 %s（平均 10 秒成交量的 %.1f 倍），价格守住", price, vol, ev.ratio)
}

// microKind marks what the detectors found over the candles.
type microKind struct{}

func (microKind) wants() liveWant { return liveWant{trades: true, book: true} }

func (microKind) rev(a *application) int64 {
	if a.fp == nil {
		return 0
	}
	return a.fp.rev
}

func (microKind) fill(*application, []market.Bar, []float64, [][]float64) {}

func (microKind) status(a *application) (string, bool) {
	_, trades := a.tradesOf(a.symbol)
	_, books := a.booksOf(a.symbol)
	if !trades || !books {
		return lang.T("需要逐笔成交和实时盘口：只支持币安现货和永续"), false
	}
	if a.fp == nil || a.fp.streamedFrom == 0 {
		return lang.T("载入成交中…"), true
	}
	return lang.F("实验 · 自 %s 起 %d 个", time.UnixMilli(a.fp.streamedFrom).Format("15:04"), len(a.fp.micro.events)), true
}

// paintMicro draws each event in sight where and when it happened: an
// absorption a diamond, an iceberg a square, green where the bid held, red
// the offer; the one under the pointer says what it was.
func paintMicro(a *application, cv canvas, _ *indicator, _ *indKind, _ *series) {
	fp := a.fp
	bars, _ := a.displayBars()
	if fp == nil || len(fp.micro.events) == 0 || len(bars) == 0 {
		return
	}
	x := timeX(cv, bars, a.intervalMs())
	t0, t1 := bars[max(cv.from, 0)].T, bars[min(cv.to, len(bars)-1)].T+a.intervalMs()
	var hovered *microEvent
	for i := range fp.micro.events {
		ev := &fp.micro.events[i]
		mid := (ev.start + ev.time) / 2
		if mid < t0 || mid >= t1 {
			continue
		}
		px, py := x(mid), cv.y(ev.price)
		c := cv.k.down
		if ev.bid {
			c = cv.k.up
		}
		r := float32(4)
		if ev.iceberg {
			cv.p.Border(ui.Rect{X: px - r, Y: py - r, W: 2 * r, H: 2 * r}, c, 1.5, 1)
		} else {
			cv.p.Transform(ui.Rotation(45).Around(px, py), func() {
				cv.p.Fill(ui.Rect{X: px - r, Y: py - r, W: 2 * r, H: 2 * r}, c.Alpha(0.9), 0)
			})
		}
		if cv.over && math.Abs(float64(cv.hx-px)) <= 6 && math.Abs(float64(cv.hy-py)) <= 6 {
			hovered = ev
		}
	}
	if hovered != nil {
		text := a.microText(a.symbol, *hovered)
		w, h := paintTextSize(cv.p, 0, ui.Span{Text: text, Style: s.FontSize(11.5)})
		bx, by := min(cv.hx+12, cv.r.X+cv.r.W-w-12), cv.hy+12
		box := ui.Rect{X: bx, Y: by, W: w + 12, H: h + 8}
		cv.p.Fill(box, cv.k.bg, 4)
		cv.p.Border(box, cv.k.line, 1, 4)
		cv.p.RichText(bx+6, by+4, w+1, ui.Span{Text: text, Style: s.Of(s.FontSize(11.5), s.TextColor(cv.k.text))})
	}
}

// timeX is where time t is across the chart: in the bar it falls in, as
// much of its width as of its time; before or after them, as far from the
// first or newest bar.
func timeX(cv canvas, bars []market.Bar, iv int64) func(int64) float32 {
	n := len(bars)
	return func(t int64) float32 {
		i := max(0, min(n-1, sortSearchBars(bars, t)))
		return cv.x(i) - cv.sp/2 + float32(t-bars[i].T)/float32(iv)*cv.sp
	}
}
