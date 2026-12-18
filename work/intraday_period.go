package main

import (
	"context"
	"sort"
	"time"

	"github.com/egoist/mygo/ui"

	"candle/market"
)

// 分时 is a bar size of the menu's own: a session's minutes as they trade,
// drawn as one line with the 均价 over it — what the session's turnover has
// paid so far. No exchange knows the name, so the chart asks its feed for
// minutes under it (intradayFeedOf), and drawChart asks drawIntraday before
// it draws the bars as the settings say.
//
// Everything here is a file of its own: the chart engine knows of 分时 only
// at the few lines that call into it.

const intradayKey = "分时"

// intradayBar is the bar size the feed is asked for.
const intradayBar = "1m"

// intradayFeedOf is f asking for minutes in place of 分时, and f itself for
// every other bar size: what the chart reads from a feed besides bars, a
// perpetual's funding, is still the feed's own.
func intradayFeedOf(f market.Feed, iv string) market.Feed {
	if iv != intradayKey {
		return f
	}
	return intradayFeed{f}
}

// intradayFeed is a feed asked for minutes under 分时.
type intradayFeed struct{ market.Feed }

func (f intradayFeed) Klines(ctx context.Context, sym, iv string, end int64, limit int) ([]market.Bar, error) {
	return f.Feed.Klines(ctx, sym, intradayOf(iv), end, limit)
}

func (f intradayFeed) Stream(ctx context.Context, sym, iv string, fn func(market.Bar, bool, int64)) error {
	return f.Feed.Stream(ctx, sym, intradayOf(iv), fn)
}

func intradayOf(iv string) string {
	if iv == intradayKey {
		return intradayBar
	}
	return iv
}

// intradayAvgs is each bar's 均价: what its session has paid so far, the
// bars' typical prices weighted by what they traded, from the session's
// first bar. A bar that traded nothing holds the one before it; a session
// trading nothing at all — a currency pair's — is the plain average of its
// prices.
func intradayAvgs(bars []market.Bar, day func(int64) int64) []float64 {
	out := make([]float64, len(bars))
	var session int64
	var sumPV, sumV, sumP, n float64
	for i, b := range bars {
		if i == 0 || day(b.T) != session {
			session, sumPV, sumV, sumP, n = day(b.T), 0, 0, 0, 0
		}
		tp := (b.H + b.L + b.C) / 3
		if b.V > 0 {
			sumPV, sumV = sumPV+tp*b.V, sumV+b.V
		}
		sumP, n = sumP+tp, n+1
		if sumV > 0 {
			out[i] = sumPV / sumV
		} else {
			out[i] = sumP / n
		}
	}
	return out
}

// intradayDayOf is when the day holding a time began, as the day its candle
// is made of began: the instrument's session, and for a market trading round
// the clock the midnight its daily bars are made of — UTC. The chart's day
// lines may begin a day elsewhere, where the settings say; the minutes of a
// day are the ones the day's candle holds, and the dialog reads them so.
func (a *application) intradayDayOf() func(int64) int64 {
	if in, ok := daySession(a.symbol); ok {
		return in.SessionStart
	}
	return midnights(time.UTC)
}

// drawIntraday draws the bars as 分时 has them — a line through the closes,
// the session's 均价 over it — in place of the candles, and reports whether
// it drew at all: the chart is of another bar size, its bars to be drawn as
// the settings say.
func (a *application) drawIntraday(p *ui.Painter, plot ui.Rect, bars []market.Bar, v view, from, to int, y func(float64) float32, k palette) bool {
	if a.interval != intradayKey {
		return false
	}
	n := len(bars)
	if n == 0 {
		return true
	}
	a.intradayFit(plot.W, bars)
	i0, i1 := max(from-1, 0), min(to+1, n-1)
	x := func(i int) float32 { return plot.X + v.x(i, plot.W, n) }
	if a.ivRef > 0 { // the close before the session: what the prices are spread around
		dash(p, plot.X, y(a.ivRef), plot.X+plot.W, y(a.ivRef), 1/p.Scale(), k.muted.Alpha(0.8), "")
	}

	price := liner{p: p, w: 1.5, c: a.set.Chart.Line.or(k.accent)}
	for i := i0; i <= i1; i++ {
		price.lineTo(x(i), y(bars[i].C))
	}
	price.flush()

	day, avg, s0 := a.intradaySessionAvg(bars, i0, i1)
	mean := liner{p: p, w: 1.2, c: k.amber}
	for i := i0; i < s0+len(avg); i++ { // the average's own end: it cannot run off
		if i > i0 && day(bars[i].T) != day(bars[i-1].T) { // a session ends: the next starts its own
			mean.lift()
		}
		mean.lineTo(x(i), y(avg[i-s0]))
	}
	mean.flush()
	return true
}

// intradaySessionAvg is the 均价 of the bars i0 to i1 from the first bar of
// the session they are in, and that first bar's index: what the day has
// paid, not what the year has.
func (a *application) intradaySessionAvg(bars []market.Bar, i0, i1 int) (day func(int64) int64, avg []float64, first int) {
	n := len(bars)
	i0, i1 = min(max(i0, 0), n-1), min(max(i1, 0), n-1)
	if i1 < i0 {
		i0, i1 = i1, i0
	}
	day = a.intradayDayOf()
	s := day(bars[i0].T)
	for first = i0; first > 0 && day(bars[first-1].T) == s; first-- {
	}
	return day, intradayAvgs(bars[first:i1+1], day), first
}

// intradayFit fits the session the chart is in, once for each time its bars
// are opened on one: 分时 is read as the day it is in, not as the last few
// hours. The session is laid over the plot as the minutes it trades, as the
// dialog's is, so that a day still on fills only the part of the plot it has
// traded: seven minutes of a new day at the whole plot's width would read as
// a day that has traded nothing else.
func (a *application) intradayFit(w float32, bars []market.Bar) {
	n := len(bars)
	if w <= 0 || n == 0 || a.ivFit == a.gen {
		return
	}
	s := a.intradayDayOf()(bars[n-1].T)
	i0 := sort.Search(n, func(i int) bool { return bars[i].T >= s })
	traded := n - i0
	if traded < 2 {
		return // a session just begun: not yet a day to fit
	}
	a.ivFit = a.gen
	slots := max(intradaySlots(a.symbol, bars[i0].T), traded)
	a.view.spacing = min(max(w/float32(slots), minSpacing), a.widest())
	a.view.offset = w/a.view.spacing - float32(traded) // the session's first bar at the left edge
	a.scale = prices{}
	a.syncTime()
	a.post(func() {}) // this frame was laid out already, for the view before the fit
}

// intradaySlots is the minutes the session of sym that begins at its first bar
// at trades, as the dialog counts them: the instrument's own, and a day's for
// a market whose session is unknown — a pair trades round the clock.
func intradaySlots(sym string, at int64) int {
	if in, ok := daySession(sym); ok {
		if m := dayMinutesOf(in, at); m > 0 {
			return m
		}
	}
	return 24 * 60
}

// dayMinutesOf is how many minutes the day of a bar at at trades: the
// instrument's own, less its night's where no bar of the night's hours is a
// night at all — a day beginning at its open, the evening before having held
// none, as after a holiday. The bars are the only place that is written
// down: the exchange's calendar would have to be, and is not.
func dayMinutesOf(in market.Instrument, at int64) int {
	if in.Night <= 21*time.Hour { // no night session: nothing to leave out
		return in.Minutes()
	}
	loc := in.Loc
	if loc == nil {
		loc = time.UTC
	}
	d := time.UnixMilli(at).In(loc)
	if m := d.Hour()*60 + d.Minute(); m >= 21*60 || m < int(in.Opens/time.Minute) {
		return in.Minutes() // the evening's, or the small hours of the night's
	}
	return in.Minutes() - int((in.Night-21*time.Hour)/time.Minute)
}

// intradayScale spreads 分时's prices as far above the close before the
// session as below, so that a gap reads as one, as the day's own chart has
// it; several sessions in sight are read as their bars are. A bar of the
// session before at the plot's edge is part of the day's own chart too, and
// stays.
func (a *application) intradayScale(bars []market.Bar, from, to int, lo, hi float64) (float64, float64) {
	a.ivRef = 0
	if a.interval != intradayKey || from > to || to >= len(bars) {
		return lo, hi
	}
	day := a.intradayDayOf()
	s := day(bars[to].T)
	i0 := from
	for i0 <= to && day(bars[i0].T) != s {
		i0++
	}
	if i0 > from+1 || i0 > to {
		return lo, hi
	}
	ref := 0.0
	if i0 > 0 && day(bars[i0-1].T) != s {
		ref = bars[i0-1].C
	}
	if ref <= 0 {
		return lo, hi
	}
	far := max(hi-ref, ref-lo)
	if far <= 0 {
		far = ref * 0.01
	}
	a.ivRef = ref
	return ref - far, ref + far
}
