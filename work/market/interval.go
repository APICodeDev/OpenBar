package market

import (
	"context"
	"fmt"
	"strconv"
	"time"
)

// An Interval is a bar size as TradingView takes it: N of a unit, seconds
// (s), minutes (m), hours (h), days (d), weeks (w) or months (M). Its key is
// how OpenBar names it: "5s", "6m", "3h", "2d", "1w", "3M".
type Interval struct {
	N    int
	Unit byte
}

// intervalUnits are the units, the most of each TradingView takes, and
// their length; a month's is 30 days, as long as the chart counts it.
var intervalUnits = []struct {
	unit byte
	most int
	ms   int64
}{
	{'s', 59, 1000}, {'m', 1440, 60_000}, {'h', 24, 3_600_000}, {'d', 365, 86_400_000}, {'w', 52, 7 * 86_400_000}, {'M', 12, 30 * 86_400_000},
}

// ParseInterval reads a key, written one way only: "1h", not "60m"; "6m",
// not "06m".
func ParseInterval(key string) (Interval, bool) {
	if len(key) < 2 {
		return Interval{}, false
	}
	num, unit := key[:len(key)-1], key[len(key)-1]
	n, err := strconv.Atoi(num)
	if err != nil || n <= 0 || strconv.Itoa(n) != num || unit == 'm' && n%60 == 0 {
		return Interval{}, false
	}
	for _, u := range intervalUnits {
		if u.unit == unit && n <= u.most {
			return Interval{n, unit}, true
		}
	}
	return Interval{}, false
}

func (iv Interval) Key() string { return strconv.Itoa(iv.N) + string(iv.Unit) }

// Ms is how long a bar of iv is, a month counted as 30 days.
func (iv Interval) Ms() int64 {
	for _, u := range intervalUnits {
		if u.unit == iv.Unit {
			return int64(iv.N) * u.ms
		}
	}
	return 0
}

// Intraday is whether iv is seconds, minutes or hours.
func (iv Interval) Intraday() bool { return iv.Unit == 's' || iv.Unit == 'm' || iv.Unit == 'h' }

// of is how many bars of base make one of iv: minutes and hours of minutes
// or hours, days of days, weeks of weeks, months of months; false where
// base does not divide it.
func (iv Interval) of(base Interval) (int, bool) {
	if iv.Intraday() != base.Intraday() || !iv.Intraday() && iv.Unit != base.Unit {
		return 0, false
	}
	a, b := iv.Ms(), base.Ms()
	if b == 0 || a%b != 0 {
		return 0, false
	}
	return int(a / b), true
}

// bucket is when the bar of iv holding t (Unix ms) opens on loc's clock:
// minutes and hours from midnight, the day's last shorter where they do not
// divide a day, as TradingView's; days from 1 January 1970, or with
// weekdays, Monday to Friday counted only, as a market closed at the
// weekend trades; weeks from a Monday, months from January.
func (iv Interval) bucket(t int64, loc *time.Location, weekdays bool) int64 {
	d := time.UnixMilli(t).In(loc)
	day := time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, loc)
	// Days since 1 January 1970 by the calendar, whatever the clocks did.
	days := int(time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.UTC).Unix() / 86_400)
	switch iv.Unit {
	case 'd':
		if weekdays { // the weekday's index, from the Monday before 1 January 1970
			wd := (days+3)/7*5 + min((days+3)%7, 4)
			wd = wd / iv.N * iv.N
			days = wd/5*7 + wd%5 - 3
		} else {
			days = days / iv.N * iv.N
		}
		return time.Date(1970, 1, 1+days, 0, 0, 0, 0, loc).UnixMilli()
	case 'w': // 1 January 1970 was a Thursday, three days after a Monday
		weeks := (days + 3) / 7 / iv.N * iv.N
		return time.Date(1970, 1, 1+weeks*7-3, 0, 0, 0, 0, loc).UnixMilli()
	case 'M':
		m := (d.Year()*12 + int(d.Month()) - 1) / iv.N * iv.N
		return time.Date(m/12, time.Month(m%12+1), 1, 0, 0, 0, 0, loc).UnixMilli()
	}
	size := iv.Ms()
	return day.UnixMilli() + (t-day.UnixMilli())/size*size
}

// A grouping is how a feed with no bars of iv makes them: n of its base
// bars each, by iv's buckets on loc's clock, each bar's open moved on by
// shift first, days counted on weekdays only where weekdays says.
type grouping struct {
	iv       Interval
	base     string
	n        int
	loc      *time.Location
	shift    int64
	weekdays bool
	// session, when set, is when a bar's day began (a metal's at 18:00 in
	// New York): bars group by it, and each group opens there.
	session func(int64) int64
}

func (g grouping) key(t int64) int64 {
	if g.session != nil {
		return g.session(t)
	}
	return g.iv.bucket(t+g.shift, g.loc, g.weekdays)
}

// groupingOf is how a feed with bars of natives makes bars of key: n of the
// longest of them that divides it. False for one of natives.
func groupingOf(key string, natives []string, loc *time.Location) (grouping, bool, error) {
	iv, ok := ParseInterval(key)
	if !ok {
		return grouping{}, false, fmt.Errorf("no bars of %q", key)
	}
	g := grouping{iv: iv, loc: loc}
	for _, k := range natives {
		if b, ok := ParseInterval(k); ok {
			if n, ok := iv.of(b); ok && (g.n == 0 || n < g.n) {
				g.base, g.n = k, n
			}
		}
	}
	if g.n == 0 {
		return grouping{}, false, fmt.Errorf("no bars of %q", key)
	}
	return g, g.n > 1, nil
}

// calendarGrouping is how a stock's or a future's feed makes days, weeks or
// months more than one: of its days, weeks or months, by the day each is
// on in its market, its days by weekdays: 2 days are two sessions, not a
// Friday alone for the weekend after it. Their opens are at midnight, at
// the open, or for a future at 18:00 the evening before: twelve hours on,
// each is on its day.
func calendarGrouping(key string, loc *time.Location) (grouping, bool) {
	iv, ok := ParseInterval(key)
	if !ok || iv.Intraday() || iv.N == 1 {
		return grouping{}, false
	}
	return grouping{iv: iv, base: "1" + string(iv.Unit), n: iv.N, loc: loc, shift: 12 * 3_600_000, weekdays: true}, true
}

// group merges bars into iv's buckets. A minute's or an hour's opens at
// its bucket, a longer one at its first bar, as the market's own days open.
func (g grouping) group(bars []Bar) []Bar {
	var out []Bar
	var key int64
	for _, b := range bars {
		k := g.key(b.T)
		if len(out) > 0 && k == key {
			out[len(out)-1] = joinBar(out[len(out)-1], b)
			continue
		}
		key = k
		if g.iv.Intraday() || g.session != nil {
			b.T = k
		}
		out = append(out, b)
	}
	return out
}

// klines are f's Klines of g.iv made of its base bars, asked page at most at
// a time from the newest: enough for limit of them and the one before, the
// oldest left out where it may be missing its first bars.
func (g grouping) klines(ctx context.Context, f Feed, symbol string, end int64, limit, page int) ([]Bar, error) {
	want := (limit + 1) * g.n
	var src []Bar
	more := true
	for len(src) < want {
		k := min(page, want-len(src))
		got, err := f.Klines(ctx, symbol, g.base, end, k)
		if err != nil {
			return nil, err
		}
		src = append(got, src...)
		if len(got) < k {
			more = false
			break
		}
		end = got[0].T - 1
	}
	bars := g.group(src)
	if len(bars) > 0 && (more || (g.iv.Intraday() || g.session != nil) && bars[0].T < src[0].T) {
		bars = bars[1:]
	}
	return bars[max(len(bars)-limit, 0):], nil
}

// stream follows f's bars of g.iv made of its base ones: the newest group's
// bars so far first, then each update of them. closed is always false.
func (g grouping) stream(ctx context.Context, f Feed, symbol string, fn func(bar Bar, closed bool, at int64)) error {
	seed, err := f.Klines(ctx, symbol, g.base, 0, g.n)
	if err != nil {
		return err
	}
	gr := grouper{g: g}
	for _, b := range seed {
		gr.add(b)
	}
	return f.Stream(ctx, symbol, g.base, func(b Bar, _ bool, at int64) { fn(gr.add(b), false, at) })
}
