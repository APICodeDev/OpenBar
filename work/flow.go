// Ported from https://github.com/zadescoxp/order-flow-screener (Apache-2.0, commit d65197f): lib/engine/analytics.ts, lib/engine/alerts.ts, lib/managers/marketDataManager.ts, rewritten in Go and changed.

package main

import (
	"math"
	"sync/atomic"

	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// The order flow kinds, worked out from the chart's every trade, which the
// footprint brings in (footprint.go): summed into its bars as they come,
// so a bar's flow is its trades' however they came, streamed, paged back,
// from a day's archive or from the cache.
const (
	bigTradeRatio  = 5   // a trade this many times the session's average one is big
	bigTradeWarmup = 50  // and only once the session has had this many trades
	divTicks       = 2   // a divergence's price moves at least this many ticks
	divShare       = 0.1 // and its CVD at least this share of the window's volume
	// flowReach is how far back before the newest bar the trades are
	// brought for the order flow kinds, at most: a day's trades are a
	// download of their own, today's paged back a thousand at a time.
	flowReach = 2 * dayMs
)

// tradeRevs numbers the changes to any chart's trades, so that a revision
// is never one another footprint had.
var tradeRevs atomic.Int64

// tradeFlowKind is an order flow kind: calc works its values out from the
// bars' trades, fl[i] bar i's, nil where they are not all in.
type tradeFlowKind struct {
	session bool // its values run from the start of each UTC day: the trades reach back to it
	calc    func(a *application, bars []market.Bar, fl []*fpBar, p []float64, out [][]float64)
}

func (k tradeFlowKind) wants() liveWant {
	return liveWant{trades: true, history: true, session: k.session}
}

func (k tradeFlowKind) rev(a *application) int64 {
	if a.fp == nil {
		return 0
	}
	return a.fp.rev
}

func (k tradeFlowKind) fill(a *application, bars []market.Bar, p []float64, out [][]float64) {
	fp := a.fp
	if fp == nil {
		return
	}
	iv := a.intervalMs()
	fl := make([]*fpBar, len(bars))
	for i, b := range bars {
		if fp.complete(b.T, iv) {
			if fl[i] = fp.bars[b.T]; fl[i] == nil {
				fl[i] = &fpBar{} // no trade in it
			}
		}
	}
	k.calc(a, bars, fl, p, out)
}

// status is what the legend says of the kind: why the market cannot have
// it (ok false), or that its trades are coming.
func (k tradeFlowKind) status(a *application) (hint string, ok bool) {
	if _, ok := a.tradesOf(a.symbol); !ok {
		return lang.T("需要逐笔成交：只支持币安现货和永续"), false
	}
	if fp := a.fp; fp == nil || !fp.complete(fp.need.Load(), a.intervalMs()) {
		return lang.T("载入成交中…"), true
	}
	return "", true
}

// A liveStatus is a liveKind that tells what keeps it from drawing: the
// legend shows hint, and the list of indicators greys it out where ok is
// false.
type liveStatus interface {
	status(a *application) (hint string, ok bool)
}

// liveHint is what keeps kind from drawing, "" for nothing, and whether the
// market can have it at all.
func (a *application) liveHint(kind *indKind) (string, bool) {
	if ls, ok := kind.live.(liveStatus); ok {
		return ls.status(a)
	}
	return "", true
}

// liveWant is what a live kind needs streaming for its chart's market.
type liveWant struct {
	trades  bool // its trades, from now on
	history bool // and back to the leftmost bar in sight
	session bool // and the start of that bar's UTC day
	book    bool // its whole order book
	depth   bool // and its columns, for the heatmap
	paired  bool // the trades of the market it is paired with, spot or perpetual
}

// A wanter is a live kind that says what it needs streaming.
type wanter interface{ wants() liveWant }

// wanted is what the shown live kinds of the chart's market need, all of
// them.
func (c *cell) wanted() (w liveWant) {
	for _, ind := range c.indicators {
		k, _ := kindOf(ind.Kind)
		if kw, ok := k.live.(wanter); ok && ind.showsOn(c.interval) {
			x := kw.wants()
			w = liveWant{trades: w.trades || x.trades, history: w.history || x.history, session: w.session || x.session,
				book: w.book || x.book, depth: w.depth || x.depth, paired: w.paired || x.paired}
		}
	}
	return w
}

// flowNeed is how far back the kinds shown need trades: from the newest
// bar, or to the leftmost bar in sight for those with history, to the
// start of its UTC day for those of a session, no further than flowReach
// before the newest bar. math.MaxInt64 while none is shown.
func (a *application) flowNeed() int64 {
	w := a.wanted()
	bars := a.live()
	n := len(bars)
	if !w.trades || n == 0 {
		return math.MaxInt64
	}
	from := n - 1
	if w.history && a.plotW > 0 && !a.replay.active {
		v := a.view
		a.clampView(&v, a.plotW, n)
		from, _ = v.span(a.plotW, n)
	}
	need := max(bars[min(max(from, 0), n-1)].T, bars[n-1].T-flowReach)
	if w.session {
		need -= need % dayMs
	}
	return need
}

// tradesNeed is how far back the chart's trades are brought: for the
// footprint chart, the order flow kinds, or both.
func (a *application) tradesNeed() int64 {
	need := a.flowNeed()
	if a.set.Chart.Type == "footprint" {
		need = min(need, a.fpNeed())
	}
	return need
}

// calcCVD is the cumulative delta, bought less sold, from the first bar
// whose trades are in, starting over after one whose are not; and where
// price and CVD set off opposite ways over p[0] bars, both by enough, its
// value marked bullish (out[1]: price down, CVD up) or bearish (out[2]), on
// the bar the divergence begins.
func calcCVD(a *application, bars []market.Bar, fl []*fpBar, p []float64, out [][]float64) {
	cum, run := 0.0, 0 // run: bars in a row with their trades in
	w := int(p[0])
	tick := a.tick(a.symbol)
	last := 0
	for i, b := range fl {
		if b == nil {
			run, last = 0, 0
			continue
		}
		if run == 0 {
			cum = 0
		}
		run++
		cum += b.Buy - b.Sell
		out[0][i] = cum
		if w <= 0 || run <= w {
			continue
		}
		j := i - w
		vol := 0.0
		for _, x := range fl[j+1 : i+1] {
			vol += x.Buy + x.Sell
		}
		d := divergence(bars[i].C-bars[j].C, out[0][i]-out[0][j], vol, tick)
		if d != 0 && d != last {
			mark := 1
			if d < 0 {
				mark = 2
			}
			out[mark][i] = cum
		}
		last = d
	}
}

// divergence is 1 where price fell by at least divTicks while the CVD rose
// by at least divShare of the volume traded meanwhile, -1 for the other way
// round, else 0.
func divergence(priceMove, cvdMove, volume, tick float64) int {
	if math.Abs(priceMove) < tick*divTicks || volume <= 0 || math.Abs(cvdMove) < volume*divShare {
		return 0
	}
	switch {
	case priceMove < 0 && cvdMove > 0:
		return 1
	case priceMove > 0 && cvdMove < 0:
		return -1
	}
	return 0
}

// sessionOf is the open time of the session bar t is in: its UTC day's, or,
// for bars a day long or longer, its own.
func sessionOf(t, ivMs int64) int64 {
	if ivMs >= dayMs {
		return t
	}
	return t - t%dayMs
}

// calcSessionVWAP is the VWAP of each UTC day's trades so far, Σpq/Σq, and
// it ±1σ and ±2σ, σ = √(Σp²q/Σq − VWAP²): only for a day whose trades are in
// from its start.
func calcSessionVWAP(a *application, bars []market.Bar, fl []*fpBar, _ []float64, out [][]float64) {
	iv := a.intervalMs()
	var q, pq, p2q float64
	day, ok := int64(math.MinInt64), false
	for i, b := range fl {
		if d := sessionOf(bars[i].T, iv); d != day {
			day, ok = d, bars[i].T == d
			q, pq, p2q = 0, 0, 0
		}
		if ok = ok && b != nil; !ok {
			continue
		}
		q, pq, p2q = q+b.Buy+b.Sell, pq+b.PQ, p2q+b.P2Q
		if q <= 0 {
			continue
		}
		vwap := pq / q
		sd := math.Sqrt(max(0, p2q/q-vwap*vwap))
		out[0][i], out[1][i], out[2][i], out[3][i], out[4][i] = vwap, vwap+sd, vwap-sd, vwap+2*sd, vwap-2*sd
	}
}

// calcBigTrades is each bar's largest trade bought (out[0], its price;
// out[2], what it was worth) and sold (out[1], out[3]) where it is at least
// p[0] times the session's average trade so far, once the session has had
// bigTradeWarmup trades. The session is the UTC day, from the first bar of
// it whose trades are in.
func calcBigTrades(a *application, bars []market.Bar, fl []*fpBar, p []float64, out [][]float64) {
	iv := a.intervalMs()
	ratio := p[0]
	var q float64
	var n int
	day := int64(math.MinInt64)
	for i, b := range fl {
		if d := sessionOf(bars[i].T, iv); d != day || b == nil {
			day, q, n = d, 0, 0
		}
		if b == nil {
			continue
		}
		q, n = q+b.Buy+b.Sell, n+b.N
		if n < bigTradeWarmup {
			continue
		}
		avg := q / float64(n)
		for side, t := range [2]market.Trade{b.bigBuy, b.bigSell} {
			if t.Qty > 0 && t.Qty >= ratio*avg {
				out[side][i], out[side+2][i] = t.Price, t.Price*t.Qty
			}
		}
	}
}

// paintBigTrades draws the big trades in sight as bubbles at their prices,
// the largest in sight 12 DIPs across in radius, the others by the square
// root of what they were worth.
func paintBigTrades(a *application, cv canvas, ind *indicator, k *indKind, s *series) {
	from, to := max(cv.from, 0), min(cv.to, len(s.out[0])-1)
	most := 0.0
	for i := from; i <= to; i++ {
		most = max(most, nanZero(s.out[2][i]), nanZero(s.out[3][i]))
	}
	if most <= 0 {
		return
	}
	for side := range 2 {
		if ind.plotHidden(k, side) {
			continue
		}
		c := ind.color(k, side)
		for i := from; i <= to; i++ {
			price, worth := s.out[side][i], s.out[side+2][i]
			if math.IsNaN(price) {
				continue
			}
			r := 3 + 9*float32(math.Sqrt(worth/most))
			x, y := cv.x(i), cv.y(price)
			cv.p.Fill(ui.Rect{X: x - r, Y: y - r, W: 2 * r, H: 2 * r}, c.Alpha(0.35), r)
			cv.p.Border(ui.Rect{X: x - r, Y: y - r, W: 2 * r, H: 2 * r}, c, cv.px, r)
		}
	}
}

// band is a line the price scale leaves out of its range.
func band(name, color string) plotDef {
	return plotDef{name: name, color: color, style: plotLine, free: true}
}

func nanZero(v float64) float64 {
	if math.IsNaN(v) {
		return 0
	}
	return v
}

// calcVolZ is each bar's volume as a z-score against the p[0] bars before
// it, their sample standard deviation, once there are min(p[0], 10) of
// them; out[1] has it too where it reaches p[1].
func calcVolZ(b []market.Bar, _ func(int) float64, p []float64, out [][]float64, from int) {
	w := int(p[0])
	least := max(2, min(w, 10))
	for i := from; i < len(b); i++ {
		out[0][i], out[1][i] = math.NaN(), math.NaN()
		n := min(i, w)
		if n < least {
			continue
		}
		sum, sq := 0.0, 0.0
		for _, x := range b[i-n : i] {
			sum, sq = sum+x.V, sq+x.V*x.V
		}
		mean := sum / float64(n)
		sd := math.Sqrt(max(0, (sq-float64(n)*mean*mean)/float64(n-1)))
		z := 0.0
		if sd > 0 {
			z = (b[i].V - mean) / sd
		}
		out[0][i] = z
		if z >= p[1] {
			out[1][i] = z
		}
	}
}

func init() {
	indKinds = append(indKinds,
		indKind{key: "cvd", short: "CVD", name: "累计成交量差", alias: "订单流 Cumulative Volume Delta 买卖差 背离 divergence",
			pane: true, decimals: -2, category: "订单流",
			params: []paramDef{pnum("背离窗口", 60, 0, 1000, 1)},
			plots: []plotDef{line("CVD", "#2962ff"), {name: "看涨背离", color: barUp, style: plotMark},
				{name: "看跌背离", color: barDown, style: plotMark}},
			live: tradeFlowKind{calc: calcCVD}},
		indKind{key: "volz", short: "VolZ", name: "成交量异常", alias: "订单流 Volume z-score Z 分数 放量",
			pane: true, decimals: 2, category: "订单流",
			params: []paramDef{pnum("周期", 20, 2, 500, 1), plevel("阈值", 3, 0, 20, 0.5)},
			plots: []plotDef{{name: "Z 分数", color: "#787b86", down: "#787b86", style: plotHist},
				{name: "异常", color: "#ff9800", down: "#ff9800", style: plotHist}},
			calc: calcVolZ},
		indKind{key: "svwap", short: "SVWAP", name: "会话成交量加权均价", alias: "订单流 Session VWAP 标准差 σ",
			decimals: -1, category: "订单流",
			plots: []plotDef{{name: "VWAP", color: "#ff9800", style: plotLine},
				band("+1σ", "#2962ff"), band("-1σ", "#2962ff"), band("+2σ", "#7e57c2"), band("-2σ", "#7e57c2")},
			fill: []int{1, 2}, live: tradeFlowKind{session: true, calc: calcSessionVWAP}},
		indKind{key: "bigtrades", short: "BigTrades", name: "大单成交", alias: "订单流 Big trades 大单 气泡 巨鲸 whale",
			decimals: -1, category: "订单流",
			params: []paramDef{pnum("倍数", bigTradeRatio, 1, 100, 0.5)},
			plots: []plotDef{line("买入", "#2962ff"), line("卖出", barDown),
				{name: "买入金额", hidden: true}, {name: "卖出金额", hidden: true}},
			live: tradeFlowKind{session: true, calc: calcBigTrades}, paint: paintBigTrades},
		indKind{key: "obi", short: "OBI", name: "盘口不平衡", alias: "订单流 Order book imbalance 买卖盘 挂单",
			pane: true, decimals: 3, category: "订单流", levels: []float64{0},
			plots: []plotDef{{name: "OBI", color: barUp, down: barDown, style: plotHist}},
			live:  bookKind{calc: calcOBI}},
		indKind{key: "micro", short: "Absorb", name: "吸收与冰山（实验）", alias: "订单流 Absorption iceberg 冰山单 吸收 微观结构 实验",
			category: "订单流", params: []paramDef{{name: "警报", def: 0, kind: paramBool}},
			live: microKind{}, paint: paintMicro},
		indKind{key: "spcvd", short: "SpotPerp", name: "现货 vs 永续 CVD", alias: "订单流 Spot perp CVD 现货 永续 合约 领先",
			pane: true, decimals: -2, category: "订单流",
			plots: []plotDef{line("现货", "#f0b90b"), line("永续", "#2962ff")}, live: spotPerpKind{}},
		indKind{key: "heatmap", short: "Heatmap", name: "挂单热力图", alias: "订单流 Liquidity heatmap Bookmap 挂单 深度",
			category: "订单流", live: bookKind{depth: true, calc: func(*application, []market.Bar, *bookFeed, []float64, [][]float64) {}},
			paint: paintHeatmap, under: true},
	)
}
