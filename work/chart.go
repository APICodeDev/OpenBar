package main

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/mozillazg/go-pinyin"

	"candle/lang"
	"candle/market"
)

// interval is a bar size, as Binance names it, in the group the menu of
// them lists it under: one of intervals, or one of the user's own, typed
// over the chart. A month is 30 days to the chart: its bars' places, not
// their closes (barClose).
type interval struct {
	key, label, group string
	ms                int64
}

var intervals = []interval{
	{"5s", "5秒", "秒", 5000}, {"15s", "15秒", "秒", 15_000}, {"30s", "30秒", "秒", 30_000},
	{"分时", "分时", "分钟", 60_000},
	{"1m", "1分", "分钟", 60_000}, {"3m", "3分", "分钟", 180_000}, {"5m", "5分", "分钟", 300_000},
	{"15m", "15分", "分钟", 900_000}, {"30m", "30分", "分钟", 1_800_000},
	{"1h", "1小时", "小时", 3_600_000}, {"2h", "2小时", "小时", 7_200_000},
	{"4h", "4小时", "小时", 14_400_000}, {"12h", "12小时", "小时", 43_200_000},
	{"1d", "日线", "天 · 周 · 月", 86_400_000}, {"1w", "周线", "天 · 周 · 月", 604_800_000},
	{"1M", "月线", "天 · 周 · 月", 30 * 86_400_000},
}

// defaultFavIntervals are the bar sizes the top bar shows until the stars
// say otherwise.
var defaultFavIntervals = []string{"1m", "5m", "15m", "1h", "4h", "1d", "1w"}

// intervalGroups are the menu's groups of bar sizes, in order.
var intervalGroups = []string{"秒", "分钟", "小时", "天 · 周 · 月"}

// intervalOf is the bar size key names: one of intervals, or any other
// TradingView takes, "6m", "3h", "2d", "2w", "3M".
func intervalOf(key string) (interval, bool) {
	if i := slices.IndexFunc(intervals, func(iv interval) bool { return iv.key == key }); i >= 0 {
		return intervals[i], true
	}
	m, ok := market.ParseInterval(key)
	if !ok {
		return interval{}, false
	}
	iv := interval{key: key, group: intervalGroups[3], ms: m.Ms()}
	switch m.Unit {
	case 's':
		iv.label, iv.group = fmt.Sprintf("%d秒", m.N), intervalGroups[0]
	case 'm':
		iv.label, iv.group = fmt.Sprintf("%d分", m.N), intervalGroups[1]
	case 'h':
		iv.label, iv.group = fmt.Sprintf("%d小时", m.N), intervalGroups[2]
	case 'd':
		iv.label = fmt.Sprintf("%d日线", m.N)
	case 'w':
		iv.label = fmt.Sprintf("%d周", m.N)
	case 'M':
		iv.label = fmt.Sprintf("%d个月", m.N)
	}
	return iv, true
}

// custom is whether iv is one of the user's own, not one of intervals.
func (iv interval) custom() bool {
	return !slices.ContainsFunc(intervals, func(p interval) bool { return p.key == iv.key })
}

// name is iv's label in the user's language.
func (iv interval) name() string {
	m, _ := market.ParseInterval(iv.key)
	if !iv.custom() {
		return lang.T(iv.label)
	}
	switch m.Unit {
	case 's':
		return lang.F("%d秒", m.N)
	case 'm':
		return lang.F("%d分", m.N)
	case 'h':
		return lang.F("%d小时", m.N)
	case 'd':
		return lang.F("%d日线", m.N)
	case 'w':
		return lang.F("%d周", m.N)
	}
	return lang.F("%d个月", m.N)
}

// intervalsWith are intervals and those of custom that are bar sizes, by
// group, then by length.
func intervalsWith(custom []string) []interval {
	out := slices.Clone(intervals)
	for _, k := range custom {
		if iv, ok := intervalOf(k); ok && iv.custom() && !slices.ContainsFunc(out, func(o interval) bool { return o.key == k }) {
			out = append(out, iv)
		}
	}
	slices.SortStableFunc(out, func(x, y interval) int {
		return cmp.Or(cmp.Compare(slices.Index(intervalGroups, x.group), slices.Index(intervalGroups, y.group)), cmp.Compare(x.ms, y.ms))
	})
	return out
}

// typedUnits are the units parseInterval reads after the number, as keys'.
// A lowercase m is minutes, an uppercase M months.
var typedUnits = map[string]byte{
	"s": 's', "S": 's', "秒": 's',
	"": 'm', "m": 'm', "分": 'm', "分钟": 'm',
	"h": 'h', "H": 'h', "时": 'h', "小时": 'h',
	"d": 'd', "D": 'd', "日": 'd', "天": 'd',
	"w": 'w', "W": 'w', "周": 'w',
	"M": 'M', "月": 'M', "个月": 'M',
}

// parseInterval reads a bar size typed as TradingView takes it: minutes as
// a number (5, 60, 240), or a number and a unit, the number 1 left out:
// 15s, 4h, 1d or d, 2D, 5日, 1w or w, 1M or M.
func parseInterval(s string) (interval, bool) {
	s = strings.TrimSpace(s)
	if s == intradayKey { // 分时 is typed as its name
		return intervalOf(s)
	}
	num := strings.TrimRightFunc(s, func(r rune) bool { return r < '0' || r > '9' })
	unit, ok := typedUnits[strings.TrimSpace(s[len(num):])]
	if !ok || unit == 'm' && num == "" {
		return interval{}, false
	}
	n := 1
	if num != "" {
		v, err := strconv.Atoi(num)
		if err != nil || v <= 0 {
			return interval{}, false
		}
		n = v
	}
	if unit == 's' && n%60 == 0 {
		n, unit = n/60, 'm'
	}
	if unit == 'm' && n%60 == 0 {
		n, unit = n/60, 'h'
	}
	return intervalOf(strconv.Itoa(n) + string(unit))
}

// barClose is when a bar of iv opening at t (Unix ms) closes: a month's on
// the 1st of the next, in UTC as the exchanges count them.
func barClose(t int64, iv interval) int64 {
	if m, ok := market.ParseInterval(iv.key); ok && m.Unit == 'M' {
		return time.UnixMilli(t).UTC().AddDate(0, m.N, 0).UnixMilli()
	}
	return t + iv.ms
}

const (
	axisW      = 80 // the price axis on the right
	timeH      = 28 // the time axis at the bottom
	minSpacing = 0.25
	maxSpacing = 48
	keepBars   = 4 // bars that stay in sight however far it is scrolled
)

// view is where the chart looks: how many DIPs a bar takes and how far, in
// bars, the newest bar sits from the right edge. Counting from the newest bar
// keeps the view still as older pages arrive in front.
type view struct {
	spacing float32
	offset  float32
}

func defaultView() view { return view{spacing: 8, offset: 6} }

// right is the index of the bar at the right edge, fractional.
func (v view) right(n int) float32 { return float32(n-1) + v.offset }

// x is the center of bar i in a plot w wide.
func (v view) x(i int, w float32, n int) float32 { return v.xf(float32(i), w, n) }

// xf is x for a fractional bar.
func (v view) xf(i, w float32, n int) float32 {
	return w - (v.right(n)-i)*v.spacing - v.spacing/2
}

// index is the bar at x, fractional: the inverse of x.
func (v view) index(x, w float32, n int) float32 {
	return v.right(n) - (w-v.spacing/2-x)/v.spacing
}

// span is the first and last bar in sight, inclusive; to < from when none is.
func (v view) span(w float32, n int) (from, to int) {
	from = max(int(math.Floor(float64(v.index(0, w, n)))), 0)
	to = min(int(math.Ceil(float64(v.index(w, w, n)))), n-1)
	return from, to
}

// pan moves the bars dx DIPs to the right, toward older ones.
func (v *view) pan(dx float32) { v.offset -= dx / v.spacing }

// zoom widens the bars by f, to at most widest DIPs each, keeping the bar
// under x where it is, without growing empty future margin on the right
// when zooming out.
func (v *view) zoom(f, x, w float32, n int, widest float32) {
	rightMargin := (v.offset + 0.5) * v.spacing
	at := v.index(x, w, n)
	v.spacing = min(max(v.spacing*f, minSpacing), widest)
	v.offset = at + (w-v.spacing/2-x)/v.spacing - float32(n-1)
	if f < 1 && rightMargin >= 0 {
		v.offset = min(v.offset, max(rightMargin, w*0.18)/v.spacing-0.5)
	}
}

// clamp keeps a few bars in sight, however far it is scrolled either way,
// and each bar at most widest DIPs wide.
func (v *view) clamp(w float32, n int, widest float32) {
	v.spacing = min(max(v.spacing, minSpacing), widest)
	lo, hi := float32(keepBars-n), w/v.spacing-keepBars
	v.offset = min(max(v.offset, lo), max(hi, lo))
}

// lock keeps the bars within the plot's edges: the newest no further left
// than right bars from the right edge and, start (the market's first bar
// loaded), nothing left empty on the left, the bars no narrower than fill
// the plot. Too few bars to fill it at the default width, as a market just
// listed has, the oldest stays at the left edge and the room is on the right.
func (v *view) lock(w float32, n int, right float32, start bool) {
	if !start {
		v.offset = min(v.offset, right)
		return
	}
	v.spacing = max(v.spacing, min(w/(float32(n)+right), defaultView().spacing))
	v.offset = max(min(v.offset, right), w/v.spacing-float32(n))
}

// A glide eases a mouse wheel's notches in: the zoom still to come, as its
// logarithm, around x, and the DIPs still to pan, each frame taking
// 1-e^(-dt/glideTau) of them, the rest at once when too little is left to
// see. last is the view the glide left: moved since by anything else, a
// drag, a reset or another chart synced, the glide ends.
type glide struct {
	zoom float64
	x    float32
	pan  float32
	at   time.Time
	last view
}

const glideTau = 45 * time.Millisecond

func (g glide) moving() bool { return g.zoom != 0 || g.pan != 0 }

// axis is how a plot lays prices out: its height, the band the candles take
// as fractions of it from the top, and whether the scale is logarithmic.
type axis struct {
	h, top, bottom float32
	log            bool
}

func (m axis) band() float32 { return m.h * (m.bottom - m.top) }

// t is where price p sits along the scale: p, or its logarithm.
func (m axis) t(p float64) float64 {
	if m.log {
		return math.Log10(max(p, 1e-12))
	}
	return p
}

// price is the inverse of t.
func (m axis) price(t float64) float64 {
	if m.log {
		return math.Pow(10, t)
	}
	return t
}

// prices is the range the candle band spans. Left automatic it fits the bars
// in sight; scaled or moved by hand (manual) it stays where it is put.
type prices struct {
	manual bool
	lo, hi float64
}

// y is the height of price p in the plot.
func (s prices) y(p float64, m axis) float32 {
	lo, hi := m.t(s.lo), m.t(s.hi)
	return m.h*m.top + float32((hi-m.t(p))/(hi-lo))*m.band()
}

// at is the price at height y in the plot: the inverse of y.
func (s prices) at(y float32, m axis) float64 {
	lo, hi := m.t(s.lo), m.t(s.hi)
	return m.price(hi - float64((y-m.h*m.top)/m.band())*(hi-lo))
}

// zoom widens the range by f along the scale, keeping price p where it is:
// at least a hundred-thousandth of the prices, at most twenty times them, or
// eight decades on a log scale.
func (s *prices) zoom(f, p float64, m axis) {
	lo, hi, tp := m.t(s.lo), m.t(s.hi), m.t(p)
	ref := max(math.Abs(s.lo), math.Abs(s.hi))
	least, most := ref*1e-5, ref*20
	if m.log {
		least, most = 1e-5/math.Ln10, 8
	}
	f = min(max((hi-lo)*f, least), most) / (hi - lo)
	s.lo, s.hi = m.price(tp-(tp-lo)*f), m.price(tp+(hi-tp)*f)
}

// pan moves the prices dy DIPs down the plot, following the pointer.
func (s *prices) pan(dy float32, m axis) {
	lo, hi := m.t(s.lo), m.t(s.hi)
	d := float64(dy/m.band()) * (hi - lo)
	s.lo, s.hi = m.price(lo+d), m.price(hi+d)
}

// priceTicks are round prices from lo to hi, about n of them: evenly apart,
// or on a log scale 1, 2 and 5 of a decade, thinner or denser as they fit.
// A log scale spanning little is near enough even to take even steps.
func priceTicks(lo, hi float64, n int, log bool) []float64 {
	var buf [16]float64
	return appendPriceTicks(buf[:0], lo, hi, n, log)
}

func appendPriceTicks(out []float64, lo, hi float64, n int, log bool) []float64 {
	if !log || lo <= 0 || float64(n)/math.Log10(hi/lo) > 12 {
		step := niceStep(hi-lo, n)
		for i := math.Ceil(lo / step); i*step <= hi; i++ {
			v := i * step
			if v == 0 { // not -0, which reads "-0"
				v = 0
			}
			out = append(out, v)
		}
		if len(out) == 0 {
			return nil
		}
		return out
	}
	per := float64(n) / math.Log10(hi/lo) // ticks a decade has room for
	marks, every := []float64{1}, 1
	switch {
	case per >= 7:
		marks = []float64{1, 1.5, 2, 3, 4, 5, 7}
	case per >= 4:
		marks = []float64{1, 2, 3, 5}
	case per >= 2.5:
		marks = []float64{1, 2, 5}
	case per >= 1.5:
		marks = []float64{1, 3}
	default:
		every = int(math.Ceil(1 / per))
	}
	for d := int(math.Floor(math.Log10(lo))); d <= int(math.Ceil(math.Log10(hi))); d++ {
		if d%every != 0 {
			continue
		}
		for _, m := range marks {
			if p := m * math.Pow(10, float64(d)); p >= lo && p <= hi {
				out = append(out, p)
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// stepDecimals is how many decimals show step whole.
func stepDecimals(step float64) int {
	for d := 0; d < 10; d++ {
		v := step * math.Pow(10, float64(d))
		if math.Abs(v-math.Round(v)) < 1e-6*max(v, 1) {
			return d
		}
	}
	return 10
}

// priceRange is the lowest low and the highest high, widened when flat.
func priceRange(bars []market.Bar) (lo, hi float64) {
	lo, hi = bars[0].L, bars[0].H
	for _, b := range bars {
		lo, hi = min(lo, b.L), max(hi, b.H)
	}
	if hi <= lo {
		d := max(math.Abs(hi)*0.01, 1e-8)
		lo, hi = lo-d, hi+d
	}
	return lo, hi
}

// niceStep is the round step (1, 2, 2.5 or 5 times a power of ten) that cuts
// span into at most n parts.
func niceStep(span float64, n int) float64 {
	raw := span / float64(max(n, 1))
	mag := math.Pow(10, math.Floor(math.Log10(raw)))
	for _, m := range []float64{1, 2, 2.5, 5} {
		if m*mag >= raw*(1-1e-9) {
			return m * mag
		}
	}
	return 10 * mag
}

// decimals is how many decimals prices with this smallest step show.
func decimals(tick float64) int {
	for d := range 10 { // 0.25 takes two, as 0.01 does
		v := tick * math.Pow(10, float64(d))
		if math.Abs(v-math.Round(v)) < 1e-9*max(1, v) {
			return d
		}
	}
	return 10
}

// autoDecimals guesses, from a price, the decimals of a market whose step is
// not known yet: about five significant digits, two to ten decimals.
func autoDecimals(p float64) int {
	if p <= 0 {
		return 2
	}
	return min(max(4-int(math.Floor(math.Log10(p))), 2), 10)
}

func formatPrice(p float64, d int) string { return strconv.FormatFloat(p, 'f', d, 64) }

func formatSigned(v float64, d int) string {
	if v < 0 {
		return "-" + formatPrice(-v, d)
	}
	return "+" + formatPrice(v, d)
}

// formatVolume is a volume in a few characters: 1.25M, 340. A delta's
// below zero keeps its sign.
func formatVolume(v float64) string {
	if v < 0 { // a change, or what lies below zero: the longs' liquidations
		return "-" + formatVolume(-v)
	}
	for _, u := range []struct {
		n      float64
		suffix string
	}{{1e9, "B"}, {1e6, "M"}, {1e3, "K"}} {
		if v >= u.n {
			return strconv.FormatFloat(v/u.n, 'f', 2, 64) + u.suffix
		}
	}
	if v >= 100 {
		return strconv.FormatFloat(v, 'f', 0, 64)
	}
	return strconv.FormatFloat(v, 'f', 2, 64)
}

// countdown is the time left until a bar closes.
func countdown(ms int64) string {
	s := max(ms, 0) / 1000
	d, h, m, sec := s/86400, s/3600%24, s/60%60, s%60
	switch {
	case d > 0:
		return lang.F("%d天%02d时", d, h)
	case h > 0:
		return fmt.Sprintf("%02d:%02d:%02d", h, m, sec)
	}
	return fmt.Sprintf("%02d:%02d", m, sec)
}

// monthText is a month as the time axis names it: 3月, Mar.
func monthText(m time.Month) string {
	if lang.English() {
		return m.String()[:3]
	}
	return fmt.Sprintf("%d月", m)
}

// A tick labels bar i on the time axis. Its level is what changed there:
// 1 the time of day, 2 the day, 3 the month, 4 the year.
type tick struct {
	i     int
	text  string
	level int
}

// A labelStep groups times into buckets; a label goes where the bucket changes.
type labelStep struct {
	approx int64 // seconds, roughly
	bucket func(t time.Time) int64
}

// seconds steps count wall-clock time in the bars' zone, so 6 hours falls on
// 00:00, 06:00, 12:00 and 18:00 there.
func seconds(d int64) labelStep {
	return labelStep{d, func(t time.Time) int64 {
		_, off := t.Zone()
		return (t.Unix() + int64(off)) / d
	}}
}

func months(k int64) labelStep {
	return labelStep{k * 30 * 86400, func(t time.Time) int64 { return (int64(t.Year())*12 + int64(t.Month()) - 1) / k }}
}

var labelSteps = []labelStep{
	seconds(10), seconds(15), seconds(30), seconds(60), seconds(300), seconds(900), seconds(1800), seconds(3600), seconds(7200),
	seconds(3 * 3600), seconds(6 * 3600), seconds(12 * 3600), seconds(86400), seconds(2 * 86400), seconds(3 * 86400),
	// the 1st and the 16th
	{15 * 86400, func(t time.Time) int64 { return (int64(t.Year())*12+int64(t.Month()))*2 + int64(min(t.Day(), 16)/16) }},
	months(1), months(3), months(6), months(12), months(24), months(60), months(120),
}

// minLabelGap is the least room, in DIPs, between two time labels.
const minLabelGap = 72

// timeTicks picks the labels for bars from..to, ivMs apart and spacing DIPs
// apart, telling time in loc: the finest round step that leaves room,
// labelled where it changes.
// Where two labels crowd, the one marking the bigger change stays.
func timeTicks(bars []market.Bar, from, to int, ivMs int64, spacing float32, loc *time.Location, clock12 bool) []tick {
	var buf [32]tick
	return appendTimeTicks(buf[:0], bars, from, to, ivMs, spacing, loc, clock12)
}

func appendTimeTicks(out []tick, bars []market.Bar, from, to int, ivMs int64, spacing float32, loc *time.Location, clock12 bool) []tick {
	iv := ivMs / 1000
	step := labelSteps[len(labelSteps)-1]
	for _, s := range labelSteps {
		if s.approx >= iv && float32(s.approx)/float32(iv)*spacing >= minLabelGap {
			step = s
			break
		}
	}
	for i := max(from, 1); i <= to; i++ {
		a, b := time.UnixMilli(bars[i-1].T).In(loc), time.UnixMilli(bars[i].T).In(loc)
		if step.bucket(a) == step.bucket(b) {
			continue
		}
		t := tick{i: i}
		switch {
		case a.Year() != b.Year():
			t.level, t.text = 4, strconv.Itoa(b.Year())
		case a.Month() != b.Month():
			t.level, t.text = 3, monthText(b.Month())
		case a.YearDay() != b.YearDay():
			t.level, t.text = 2, lang.F("%d日", b.Day())
		default:
			t.level = 1
			if step.approx < 60 {
				t.text = clockSecondsText(b, clock12)
			} else if clock12 {
				t.text = clockText(b, true)
			} else {
				i := 5 * (b.Hour()*60 + b.Minute())
				t.text = minuteLabels[i : i+5]
			}
		}
		if n := len(out); n > 0 && float32(i-out[n-1].i)*spacing < minLabelGap {
			if t.level > out[n-1].level {
				out[n-1] = t
			}
			continue
		}
		out = append(out, t)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// All 24-hour clock labels share one immutable string (7,200 bytes).
var minuteLabels = func() string {
	var labels strings.Builder
	labels.Grow(24 * 60 * 5)
	var buf [5]byte
	for minute := range 24 * 60 {
		labels.Write(time.Unix(int64(minute)*60, 0).UTC().AppendFormat(buf[:0], "15:04"))
	}
	return labels.String()
}()

// A dayBreak is where a day begins among the bars: in bar i, frac of the way
// from its open to its close.
type dayBreak struct {
	i    int
	frac float32
}

// dayBreaks are where days begin among bars from..to, ivMs long; dayOf is
// when the day holding a time (Unix ms) began: midnight somewhere, or a
// session's opening. A day beginning while a bar is open, as a 12-hour bar
// opening at 20:00 is, is marked inside it; one in a gap of the data, at the
// open of the bar after the gap.
func dayBreaks(bars []market.Bar, from, to int, ivMs int64, dayOf func(int64) int64) []dayBreak {
	var buf [16]dayBreak
	return appendDayBreaks(buf[:0], bars, from, to, ivMs, dayOf)
}

func appendDayBreaks(out []dayBreak, bars []market.Bar, from, to int, ivMs int64, dayOf func(int64) int64) []dayBreak {
	first, last := max(from, 1), min(to+1, len(bars)-1)
	if first > last {
		return nil
	}
	previous := dayOf(bars[first-1].T)
	for i := first; i <= last; i++ {
		m := dayOf(bars[i].T)
		if previous == m {
			continue
		}
		previous = m
		if prev := bars[i-1].T; m > prev && m < prev+ivMs {
			out = append(out, dayBreak{i - 1, float32(m-prev) / float32(ivMs)})
		} else {
			out = append(out, dayBreak{i, 0})
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// searchAll finds markets of every source by name: the exchanges' pairs and
// perpetuals (BTCUSDT.P, BYBIT:BTCUSDT, among pairs), the CME futures and the US stocks. The code itself (BTC for BTCUSDT) comes
// first, then codes starting with the query, then those holding it or a
// Chinese name holding it (纳指, 苹果) or its pinyin (nz, pingguo), then
// names starting with it (apple:
// Apple Inc.), then names with another word starting with it. On a par, pairs before
// futures before stocks; USDT pairs before others, busiest first, a pair on
// several exchanges together, Binance's first; the stocks
// looked up most first, then the shortest codes.
//
// found is what Eastmoney's search found for the query, best first: US
// stocks by the Chinese names it knows them by (闪迪 SNDK), which add to
// Nasdaq's list and are found as its own are; those it found by what their
// names do not show (比特币 for Bitwise Bitcoin ETF) come last, in its
// order. Pairs and perpetuals go by the Chinese names of their coins and
// of what TradFi perpetuals trade (market.ZhNames: 比特币, 海力士), or of the
// US stock they follow (英伟达 NVDAUSDT.P).
func searchAll(query string, pairs []market.Ticker, futures, stocks, found []market.Instrument, limit int) []market.Ticker {
	norm := strings.NewReplacer("/", "", "-", "", " ", "")
	q := strings.ToUpper(norm.Replace(query))
	if q == "" {
		return nil
	}
	words := strings.ToUpper(strings.Join(strings.Fields(query), " "))
	cjk := strings.ContainsFunc(q, func(r rune) bool { return r >= 0x2e80 })
	rankOf := func(code string) int {
		code = strings.ToUpper(norm.Replace(code))
		switch {
		case code == q:
			return 0
		case strings.HasPrefix(code, q):
			return 1
		case strings.Contains(code, q):
			return 2
		}
		return -1
	}
	// A future's or a stock's: by its code, its Chinese names, its name.
	marketRank := func(in market.Instrument, zh string) int {
		r := rankOf(in.Code)
		for _, a := range strings.Fields(zh) {
			a = strings.ToUpper(a)
			switch {
			case a == q:
				return 0
			// A Chinese query anywhere in the name (三倍做多纳指), a Latin one
			// only at its start, or "a" would find Meta.
			case (strings.HasPrefix(a, q) || cjk && strings.Contains(a, q)) && (r < 0 || r > 1):
				r = 1
			}
		}
		if (r < 0 || r > 1) && pinyinMatch(in.Pinyin, q) {
			r = 1
		}
		if r >= 0 || in.Future {
			return r
		}
		// A word of the name starting with it: the first word, then another.
		name := strings.ToUpper(in.Name)
		for at := 0; ; {
			i := strings.Index(name[at:], words)
			if i < 0 {
				return -1
			}
			if i += at; i == 0 {
				return 3
			}
			if !isAlnum(name[i-1]) {
				return 4
			}
			at = i + 1
		}
	}
	type hit struct {
		t                   market.Ticker
		rank, from, pop, at int
		usd                 float64 // a pair's day in dollars, its busiest exchange's
		pair                string  // a pair's name on every exchange: "BTCUSDT", "BTCUSDT.P"
		ex                  int     // a pair's exchange in market.Exchanges
	}
	var hits []hit
	usd := dollars(pairs)
	// A pair goes by its busiest exchange's day, the exchanges' together and
	// Binance's first.
	busiest := map[string]float64{}
	pairOf := func(id string) (string, int) {
		ex, _ := market.ExchangeOf(id)
		return strings.TrimPrefix(id, ex.Prefix), slices.IndexFunc(market.Exchanges, func(e market.Exchange) bool { return e.Prefix == ex.Prefix })
	}
	for _, t := range pairs {
		p, _ := pairOf(t.Symbol)
		busiest[p] = max(busiest[p], usd(t))
	}
	// The Chinese names of the US stocks Eastmoney found, for the perpetuals
	// following them; by code as Binance writes it (BRKB).
	foundZh := map[string]string{}
	for _, in := range found {
		if in.Alias != "" {
			foundZh[strings.ReplaceAll(in.Code, "-", "")] = in.Alias
		}
	}
	// zhRank is how well a pair's coin or a perpetual's underlying matches by
	// its Chinese names: the name itself, one holding it, or its pinyin from
	// its start (btb, bitebi: 比特币; te is not). Two letters of pinyin come
	// after the codes starting with them (bi: BIO, then BTC), and a
	// perpetual found by the names of the US stock it follows after the
	// stock (英伟: NVDA, then NVDAUSDT.P).
	zhRank := func(base string, perp bool) int {
		names, py, stock := zhNamesOf(base, perp, foundZh)
		r := -1
		for _, w := range strings.Fields(names) {
			switch w = strings.ToUpper(w); {
			case w == q:
				return 0
			case cjk && strings.Contains(w, q):
				r = 1
			}
		}
		if r < 0 && pinyinStarts(py, q) {
			r = 1
			if len(q) < 3 {
				r = 2
			}
		}
		if r > 0 && stock {
			r = 2
		}
		return r
	}
	for _, t := range pairs {
		code, from := market.Code(t.Symbol), 0
		perp := market.IsPerp(t.Symbol)
		if perp { // BTCUSDT.P reads as BTCUSDT, after the spot pair
			from = 1
		}
		r := rankOf(code)
		// The coin itself, in whatever money (BTCUSDT, BTCFDUSD, BTCTRY), and
		// 1000PEPEUSDT.P as PEPE.
		base, _ := splitPair(code)
		if base == q || iconCoin(base) == q {
			r = 0
		}
		if z := zhRank(iconCoin(base), perp); z >= 0 && (r < 0 || z < r) {
			r = z
		}
		if r < 0 {
			continue
		}
		if r > 0 && !strings.HasSuffix(code, "USDT") {
			r += 2
		}
		p, ex := pairOf(t.Symbol)
		hits = append(hits, hit{t: t, rank: r, from: from, usd: busiest[p], pair: p, ex: ex})
	}
	for i, in := range futures {
		if r := marketRank(in, in.Name+" "+in.Alias); r >= 0 {
			hits = append(hits, hit{t: market.Ticker{Symbol: in.ID}, rank: r, from: 2, at: i})
		}
	}
	// Eastmoney's finds by ID, their places in its order, until met in stocks.
	place := make(map[string]int, len(found))
	for i, in := range found {
		if _, ok := place[in.ID]; !ok {
			place[in.ID] = i
		}
	}
	stock := func(in market.Instrument, zh string, at int) {
		r := marketRank(in, zh)
		if r < 0 && at >= 0 {
			r = 5 // Eastmoney knows why
		}
		if r < 0 {
			return
		}
		pop := in.Rank
		switch {
		case pop > 0:
		case at >= 0:
			pop = len(market.Popular) + 1 + at
		default:
			pop = math.MaxInt
		}
		from := 3
		// NVDA itself before Binance's NVDA perpetual; 闪迪's SNDK too.
		if r == 0 && (in.Rank > 0 || cjk) {
			from = -1
		}
		hits = append(hits, hit{t: market.Ticker{Symbol: in.ID}, rank: r, from: from, pop: pop, at: len(in.Code)})
	}
	for _, in := range stocks {
		zh, at := in.Alias, -1
		if len(place) > 0 {
			if i, ok := place[in.ID]; ok {
				zh, at = strings.TrimSpace(zh+" "+found[i].Alias), i
				delete(place, in.ID)
			}
		}
		stock(in, zh, at)
	}
	for i, in := range found { // those the list lacks: new, or the list not in yet
		if at, ok := place[in.ID]; ok && at == i {
			stock(in, in.Alias, i)
		}
	}
	slices.SortStableFunc(hits, func(a, b hit) int {
		return cmp.Or(cmp.Compare(a.rank, b.rank), cmp.Compare(a.from, b.from), cmp.Compare(b.usd, a.usd),
			strings.Compare(a.pair, b.pair), cmp.Compare(a.ex, b.ex), cmp.Compare(a.pop, b.pop), cmp.Compare(a.at, b.at), strings.Compare(a.t.Symbol, b.t.Symbol))
	})
	out := make([]market.Ticker, 0, min(len(hits), limit))
	for _, h := range hits[:min(len(hits), limit)] {
		out = append(out, h.t)
	}
	return out
}

// pinyinMatch is whether q, two letters or more, is in the pinyin of a
// market's Chinese names ("ying wei da"): in their initials (ywd, wd), or
// spelled from a syllable on (yingweida, weida), as Chinese trading apps
// find stocks, the search box taking letters even with Pinyin on.
func pinyinMatch(py, q string) bool {
	if len(q) < 2 || py == "" || strings.ContainsFunc(q, func(r rune) bool { return r < 'A' || r > 'Z' }) {
		return false
	}
	q = strings.ToLower(q)
	syl := strings.Fields(py)
	var initials strings.Builder
	for _, s := range syl {
		initials.WriteByte(s[0])
	}
	if strings.Contains(initials.String(), q) {
		return true
	}
	for i := range syl {
		if strings.HasPrefix(strings.Join(syl[i:], ""), q) {
			return true
		}
	}
	return false
}

// pinyinStarts is whether q, two letters or more, starts the pinyin of a
// name, in its initials (btb) or spelled (bite): what a pair is found by,
// with its many quote assets, where a stock's pinyin is found anywhere.
func pinyinStarts(py, q string) bool {
	if len(q) < 2 || py == "" || strings.ContainsFunc(q, func(r rune) bool { return r < 'A' || r > 'Z' }) {
		return false
	}
	q = strings.ToLower(q)
	syl := strings.Fields(py)
	var initials strings.Builder
	for _, s := range syl {
		initials.WriteByte(s[0])
	}
	return strings.HasPrefix(initials.String(), q) || strings.HasPrefix(strings.Join(syl, ""), q)
}

// zhNamesOf is the Chinese names, and their pinyin, of a pair's coin or a
// perpetual's underlying: market.ZhNames', a coin's the exchange names in
// Chinese (牛来USDT), or a perpetual's following a US stock, the stock's: a
// popular one's, and those Eastmoney found (found, by code as Binance
// writes it).
func zhNamesOf(base string, perp bool, found map[string]string) (names, py string, stock bool) {
	if z, ok := market.ZhNames[base]; ok {
		return z.Zh, z.Py, false
	}
	if strings.ContainsFunc(base, func(r rune) bool { return unicode.Is(unicode.Han, r) }) {
		return base, strings.Join(pinyin.LazyPinyin(base, pinyin.NewArgs()), " "), false
	}
	if !perp {
		return "", "", false
	}
	if p, ok := popularByCode[base]; ok {
		names, py = p.Zh, p.Py
	}
	if f := found[base]; f != "" && !strings.Contains(names, f) {
		names = strings.TrimSpace(names + " " + f)
	}
	return names, py, names != ""
}

// popularByCode are market.Popular's by code as Binance writes it: BRKB.
var popularByCode = func() map[string]struct{ Zh, Py string } {
	m := map[string]struct{ Zh, Py string }{}
	for _, p := range market.Popular {
		m[strings.ReplaceAll(p.Code, "-", "")] = struct{ Zh, Py string }{p.Zh, p.Py}
	}
	return m
}()

// quoteAssets are the money Binance's pairs are priced in, the stablecoins
// first, for telling a pair's coin from its money by the name's end.
var quoteAssets = []string{"FDUSD", "USDT", "USDC", "TUSD", "USD1", "DAI", "BTC", "ETH", "BNB",
	"EUR", "TRY", "BRL", "JPY", "IDR", "ARS", "MXN", "PLN", "RON", "ZAR", "UAH", "COP", "CZK"}

// splitPair tells a pair's coin from its money: BTCIDR is BTC in IDR.
func splitPair(code string) (base, quote string) {
	for _, q := range quoteAssets {
		if b, ok := strings.CutSuffix(code, q); ok && b != "" {
			return b, q
		}
	}
	return code, ""
}

// dollars is a pair's day's trading in dollars, its money's priced against
// USDT by the pairs: BTCIDR's rupiah through USDTIDR. Money with no price
// counts nothing.
func dollars(pairs []market.Ticker) func(market.Ticker) float64 {
	price := make(map[string]float64, len(pairs))
	for _, t := range pairs {
		if !market.IsPerp(t.Symbol) {
			price[t.Symbol] = t.Last
		}
	}
	return func(t market.Ticker) float64 {
		_, quote := splitPair(market.Code(t.Symbol))
		switch quote {
		case "USDT", "USDC", "FDUSD", "TUSD", "USD1", "DAI":
			return t.QuoteVolume
		}
		if p := price[quote+"USDT"]; p > 0 {
			return t.QuoteVolume * p
		}
		if p := price["USDT"+quote]; p > 0 {
			return t.QuoteVolume / p
		}
		return 0
	}
}

func isAlnum(b byte) bool {
	return b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z'
}

// midnights is dayOf for days beginning at midnight in loc.
func midnights(loc *time.Location) func(int64) int64 {
	return func(ms int64) int64 {
		t := time.UnixMilli(ms).In(loc)
		return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc).UnixMilli()
	}
}

// merge puts got into have by open time, replacing bars it already has, and
// reports how many went past the end.
func merge(have, got []market.Bar) ([]market.Bar, int) {
	added := 0
	for _, b := range got {
		n := len(have)
		switch {
		case n == 0 || b.T > have[n-1].T:
			have = append(have, b)
			added++
		case b.T == have[n-1].T:
			have[n-1] = b
		default:
			i := sort.Search(n, func(i int) bool { return have[i].T >= b.T })
			if have[i].T == b.T {
				have[i] = b
			} else {
				have = slices.Insert(have, i, b)
			}
		}
	}
	return have, added
}
