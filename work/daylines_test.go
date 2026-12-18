package main

import (
	"image"
	"math"
	"slices"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"

	"candle/market"
)

func barsFrom(start time.Time, n int, iv time.Duration) []market.Bar {
	out := make([]market.Bar, n)
	for i := range out {
		out[i] = market.Bar{T: start.Add(time.Duration(i) * iv).UnixMilli(), O: 1, H: 1, L: 1, C: 1}
	}
	return out
}

func TestDayBreaks(t *testing.T) {
	sh, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	hour := barsFrom(time.Date(2026, 10, 27, 20, 0, 0, 0, time.UTC), 30, time.Hour) // 20:00 UTC to 01:00 two days on
	for _, c := range []struct {
		name     string
		bars     []market.Bar
		from, to int
		iv       time.Duration
		loc      *time.Location
		want     []dayBreak
	}{
		{"hourly, UTC", hour, 0, 29, time.Hour, time.UTC, []dayBreak{{4, 0}, {28, 0}}},
		// Midnight in Shanghai is 16:00 UTC, which these bars reach on the second day.
		{"hourly, Shanghai", hour, 0, 29, time.Hour, sh, []dayBreak{{20, 0}}},
		// 12-hour bars open at 08:00 and 20:00 in Shanghai: midnight is 4 hours into the 20:00 one.
		{"12 hours, Shanghai", barsFrom(time.Date(2026, 10, 27, 0, 0, 0, 0, time.UTC), 5, 12*time.Hour), 0, 4, 12 * time.Hour, sh,
			[]dayBreak{{1, 1. / 3}, {3, 1. / 3}}},
		// Only the bars in sight, and the one right of them: a day beginning in the last bar shows.
		{"in sight", hour, 5, 27, time.Hour, time.UTC, []dayBreak{{28, 0}}},
		{"the last bar in sight", hour, 0, 3, time.Hour, time.UTC, []dayBreak{{4, 0}}},
		// A gap in the data over midnight: the line goes at the bar after it.
		{"gap", append(barsFrom(time.Date(2026, 10, 27, 20, 0, 0, 0, time.UTC), 2, time.Hour),
			barsFrom(time.Date(2026, 10, 28, 3, 0, 0, 0, time.UTC), 2, time.Hour)...), 0, 3, time.Hour, time.UTC, []dayBreak{{2, 0}}},
	} {
		got := dayBreaks(c.bars, c.from, c.to, int64(c.iv/time.Millisecond), midnights(c.loc))
		if !slices.EqualFunc(got, c.want, func(a, b dayBreak) bool { return a.i == b.i && math.Abs(float64(a.frac-b.frac)) < 1e-4 }) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

// lineColumns are the x of the columns of the plot at least half of whose
// height is c.
func lineColumns(img *image.RGBA, a *application, c s.Color) (xs []int) {
	left, top := int(chartLeft(a)), topChrome
	for x := left; x < left+int(a.plotW); x++ {
		n := 0
		for y := top; y < top+int(a.plotH); y++ {
			if p := img.RGBAAt(x, y); p.R == c.R && p.G == c.G && p.B == c.B && p.A == 255 {
				n++
			}
		}
		if n > int(a.plotH)/2 {
			xs = append(xs, x)
		}
	}
	return xs
}

// The day lines go on the left edge of the first bar of each day, in the
// chart's zone or UTC's, and only on bars under a day, when turned on.
func TestDayLines(t *testing.T) {
	a := testApp()
	st := &a.set.Chart
	col := s.Hex("#ff00ff")
	st.BreakStyle, st.BreakColor, st.Zone = "solid", hexColor(col), "Asia/Shanghai"
	tt := newTester(a, true)
	if xs := lineColumns(tt.Image(), a, col); len(xs) != 0 {
		t.Fatalf("lines at %v while turned off", xs)
	}
	st.Breaks = true
	// where is where the days begin, at offset hours past midnight UTC.
	where := func(offset int64) (xs []int) {
		v := a.view
		n := len(a.bars)
		v.clamp(a.plotW, n, maxSpacing)
		from, to := v.span(a.plotW, n)
		for i := from; i <= to; i++ {
			if (a.bars[i].T/3_600_000+offset)%24 == 0 {
				x := chartLeft(a) + v.x(i, a.plotW, n) - v.spacing/2
				if x >= chartLeft(a) && x <= chartLeft(a)+a.plotW-1 {
					xs = append(xs, int(math.Floor(float64(x))))
				}
			}
		}
		return xs
	}
	for _, c := range []struct {
		zone   string
		offset int64
	}{{"", 8}, {"utc", 0}} {
		st.BreakZone = c.zone
		a.publishUI()
		tt.Frame()
		got, want := lineColumns(tt.Image(), a, col), where(c.offset)
		if len(want) < 2 || !slices.Equal(got, want) {
			t.Fatalf("day beginning %q: lines at %v, want %v", c.zone, got, want)
		}
	}
	shot(t, tt, "day-lines")
	a.open("BTCUSDT", "1d")
	a.loading, a.bars, a.atStart, a.stream = false, fakeBars(300, 86_400_000), true, live
	a.cell.repaintData()
	a.publishUI()
	tt.Frame()
	tt.Frame()
	if xs := lineColumns(tt.Image(), a, col); len(xs) != 0 {
		t.Fatalf("lines at %v on daily bars", xs)
	}
}

// Gold and silver quoted by OANDA or biquote keep the CME's hours: their day
// begins at 18:00 in New York, 7 in the morning in Shanghai in winter, where
// their hourly bars break for an hour — not at midnight UTC, 8 there.
func TestMetalDayLines(t *testing.T) {
	sh, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	for _, sym := range []string{"Biquote:XAUUSD", "BQ:XAUUSD", "Oanda:XAUUSD", "Oanda:XAGUSD", "Biquote:XAGUSD"} {
		a := testApp()
		a.symbol = sym
		a.set.Chart.Zone, a.set.Chart.BreakZone = "UTC", "utc"
		// Three days of hourly bars, the 17:00 hour in New York left out as
		// the feed leaves it.
		var bars []market.Bar
		for h := time.Date(2026, 12, 14, 0, 0, 0, 0, ny); h.Before(time.Date(2026, 12, 17, 0, 0, 0, 0, ny)); h = h.Add(time.Hour) {
			if h.Hour() != 17 {
				bars = append(bars, market.Bar{T: h.UnixMilli()})
			}
		}
		got := dayBreaks(bars, 0, len(bars)-1, 3_600_000, a.dayOf())
		if len(got) != 3 {
			t.Fatalf("%s: day breaks %v", sym, got)
		}
		for k, b := range got {
			at := time.UnixMilli(bars[b.i].T).In(sh)
			if b.frac != 0 || at.Hour() != 7 || at.Minute() != 0 || at.Day() != 15+k {
				t.Errorf("%s: day break %d at %s, want 07:00 in Shanghai on the %d", sym, k, at, 15+k)
			}
		}
	}
}

// The settings: the lines on with their color, style and width, and when
// a day begins, as the dialog sets them: beside the time zone, lines or
// none, since the watchlist's moves count from it too.
func TestDayLineSettings(t *testing.T) {
	a := testApp()
	a.set.Chart.Zone = "Asia/Shanghai"
	tt := newTester(a, true)
	openSettings(t, tt, "图表")
	click(t, tt, "交易日分隔线")
	click(t, tt, "1 像素")
	click(t, tt, "3 像素")
	click(t, tt, "坐标")
	click(t, tt, "图表时区 0 点")
	click(t, tt, "UTC 0 点（图表时间 08:00，币安日线开盘）")
	click(t, tt, "确认")
	if st := a.set.Chart; !st.Breaks || st.BreakWidth != 3 || st.BreakZone != "utc" {
		t.Fatalf("after 确认: on %v, width %d, day from %q", st.Breaks, st.BreakWidth, st.BreakZone)
	}
}

// The index CFDs OANDA and biquote quote keep the metals' CME hours, their
// days cut at 18:00 in New York, and the currency pairs trade round the
// clock, their day at the midnight their feed's daily bars open at: London
// for OANDA's, UTC for biquote's, DXY with them.
func TestSpotDayLines(t *testing.T) {
	sh, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	for _, sym := range []string{"Biquote:US30", "Biquote:USTEC", "Biquote:USTEC_X100", "Biquote:DE30", "Biquote:JP225", "Oanda:SPX500USD", "Oanda:DE30EUR", "Oanda:NAS100USD",
		"Biquote:USOIL", "Biquote:XNGUSD", "Oanda:WTICOUSD", "Oanda:NATGASUSD", "Oanda:XCUUSD"} {
		a := testApp()
		a.symbol = sym
		a.set.Chart.Zone, a.set.Chart.BreakZone = "UTC", "utc"
		var bars []market.Bar
		for h := time.Date(2026, 12, 14, 0, 0, 0, 0, ny); h.Before(time.Date(2026, 12, 17, 0, 0, 0, 0, ny)); h = h.Add(time.Hour) {
			if h.Hour() != 17 {
				bars = append(bars, market.Bar{T: h.UnixMilli()})
			}
		}
		got := dayBreaks(bars, 0, len(bars)-1, 3_600_000, a.dayOf())
		if len(got) != 3 {
			t.Fatalf("%s: day breaks %v", sym, got)
		}
		for k, b := range got {
			at := time.UnixMilli(bars[b.i].T).In(sh)
			if b.frac != 0 || at.Hour() != 7 || at.Minute() != 0 || at.Day() != 15+k {
				t.Errorf("%s: day break %d at %s, want 07:00 in Shanghai on the %d", sym, k, at, 15+k)
			}
		}
	}

	// Brent trades 01:00 to 22:00 in London, the LME's metals 01:00 to 19:00:
	// their days open at 01:00 in London, 09:00 in Shanghai in winter.
	for _, c := range []struct {
		syms  []string
		hours int
	}{
		{[]string{"Biquote:UKOIL", "Oanda:BCOUSD"}, 21},
		{[]string{"Biquote:XCUUSD", "Biquote:XALUSD", "Biquote:XZNUSD", "Biquote:XPBUSD", "Biquote:XNIUSD"}, 18},
	} {
		for _, sym := range c.syms {
			a := testApp()
			a.symbol = sym
			a.set.Chart.Zone, a.set.Chart.BreakZone = "UTC", "utc"
			var bars []market.Bar
			for d := 14; d <= 16; d++ {
				for h := range c.hours {
					bars = append(bars, market.Bar{T: time.Date(2026, 12, d, 1+h, 0, 0, 0, time.UTC).UnixMilli()})
				}
			}
			got := dayBreaks(bars, 0, len(bars)-1, 3_600_000, a.dayOf())
			if len(got) != 2 {
				t.Fatalf("%s: day breaks %v", sym, got)
			}
			for k, b := range got {
				at := time.UnixMilli(bars[b.i].T).In(sh)
				if b.frac != 0 || at.Hour() != 9 || at.Minute() != 0 || at.Day() != 15+k {
					t.Errorf("%s: day break %d at %s, want 09:00 in Shanghai on the %d", sym, k, at, 15+k)
				}
			}
		}
	}

	london, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC).UnixMilli()
	for _, c := range []struct {
		sym string
		loc *time.Location
	}{
		{"Oanda:EURUSD", london},
		{"Oanda:GBPJPY", london},
		{"Biquote:EURUSD", time.UTC},
		{"Biquote:DXY", time.UTC},
	} {
		a := testApp()
		a.symbol = c.sym
		want := time.Date(2026, 12, 15, 0, 0, 0, 0, c.loc).UnixMilli()
		if got := a.dayOf()(at); got != want {
			t.Errorf("%s: day opens at %s, want %s", c.sym, time.UnixMilli(got).UTC(), time.UnixMilli(want).UTC())
		}
		if got := a.intradayDayOf()(at); got != want {
			t.Errorf("%s: 分时 day opens at %s, want %s", c.sym, time.UnixMilli(got).UTC(), time.UnixMilli(want).UTC())
		}
		from, open, to, minutes := dayWindow(c.sym, at)
		if open != want || from != open || to != open+86_400_000 || minutes != 1440 {
			t.Errorf("%s: 分时 window %d %d %d, %d minutes", c.sym, from, open, to, minutes)
		}
		if got := intradaySlots(c.sym, at); got != 1440 {
			t.Errorf("%s: %d 分时 slots, want 1440", c.sym, got)
		}
	}

	open := time.Date(2026, 12, 14, 18, 0, 0, 0, ny).UnixMilli()
	for _, sym := range []string{"Biquote:XAUUSD", "Biquote:US30", "Oanda:XAUUSD", "Oanda:SPX500USD"} {
		a := testApp()
		a.symbol = sym
		if got := a.dayOf()(at); got != open {
			t.Errorf("%s: day opens at %s, want %s", sym, time.UnixMilli(got).UTC(), time.UnixMilli(open).UTC())
		}
		if got := a.intradayDayOf()(at); got != open {
			t.Errorf("%s: 分时 day opens at %s, want %s", sym, time.UnixMilli(got).UTC(), time.UnixMilli(open).UTC())
		}
		from, o, to, minutes := dayWindow(sym, at)
		if o != open || from != open || to != open+86_400_000 || minutes != 1380 {
			t.Errorf("%s: 分时 window %d %d %d, %d minutes", sym, from, o, to, minutes)
		}
		if got := intradaySlots(sym, at); got != 1380 {
			t.Errorf("%s: %d 分时 slots, want 1380", sym, got)
		}
	}

	// Brent's and the LME's days open at 01:00 in London, 01:00 UTC in
	// winter, and run 21 and 18 hours.
	londonOpen := time.Date(2026, 12, 15, 1, 0, 0, 0, time.UTC).UnixMilli()
	for _, c := range []struct {
		sym     string
		minutes int
	}{
		{"Biquote:UKOIL", 1260}, {"Oanda:BCOUSD", 1260},
		{"Biquote:XCUUSD", 1080}, {"Biquote:XALUSD", 1080}, {"Biquote:XZNUSD", 1080},
		{"Biquote:XPBUSD", 1080}, {"Biquote:XNIUSD", 1080},
	} {
		a := testApp()
		a.symbol = c.sym
		if got := a.dayOf()(at); got != londonOpen {
			t.Errorf("%s: day opens at %s, want %s", c.sym, time.UnixMilli(got).UTC(), time.UnixMilli(londonOpen).UTC())
		}
		if got := a.intradayDayOf()(at); got != londonOpen {
			t.Errorf("%s: 分时 day opens at %s, want %s", c.sym, time.UnixMilli(got).UTC(), time.UnixMilli(londonOpen).UTC())
		}
		from, o, to, minutes := dayWindow(c.sym, at)
		if o != londonOpen || from != londonOpen || to != londonOpen+86_400_000 || minutes != c.minutes {
			t.Errorf("%s: 分时 window %d %d %d, %d minutes", c.sym, from, o, to, minutes)
		}
		if got := intradaySlots(c.sym, at); got != c.minutes {
			t.Errorf("%s: %d 分时 slots, want %d", c.sym, got, c.minutes)
		}
	}
}
