package market

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func chartBody(gran string, ts []int64, close []float64, vol []float64, extra string) []byte {
	b, _ := json.Marshal(map[string]any{"chart": map[string]any{"result": []any{map[string]any{
		"meta":       json.RawMessage(`{"exchangeTimezoneName":"America/New_York","dataGranularity":"` + gran + `"` + extra + `}`),
		"timestamp":  ts,
		"indicators": map[string]any{"quote": []any{map[string]any{"open": close, "high": close, "low": close, "close": close, "volume": vol}}},
	}}, "error": nil}})
	return b
}

// While a market trades, Yahoo ends the list with the latest quote at its own
// time: it goes into the bar it falls in, never stands as a bar of its own.
func TestParseChartFoldsTheQuote(t *testing.T) {
	// Minutes, the quote 58 seconds into the last one, higher.
	c, err := parseChart(chartBody("1m", []int64{600, 660, 718}, []float64{1, 2, 3}, []float64{4, 5, 0}, ""), "1m")
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Bars) != 2 || c.Bars[1] != (Bar{T: 660_000, O: 2, H: 3, L: 2, C: 3, V: 5}) {
		t.Fatalf("minutes: %+v", c.Bars)
	}
	// Ten minutes late, the quote can be the only row: no bar opens there.
	if c, _ := parseChart(chartBody("1m", []int64{718}, []float64{3}, []float64{0}, ""), "1m"); len(c.Bars) != 0 {
		t.Fatalf("a lone quote made a bar: %+v", c.Bars)
	}
	// Weeks begin on Monday at midnight New York time; Thursday's quote folds in,
	// its volume (the day's) left out.
	mon := time.Date(2026, 10, 26, 0, 0, 0, 0, newYork).Unix()
	thu := time.Date(2026, 10, 29, 1, 23, 19, 0, newYork).Unix()
	c, _ = parseChart(chartBody("1wk", []int64{mon - 7*86400, mon, thu}, []float64{10, 11, 9}, []float64{100, 200, 50}, ""), "1wk")
	if len(c.Bars) != 2 || c.Bars[1].C != 9 || c.Bars[1].L != 9 || c.Bars[1].V != 200 {
		t.Fatalf("weeks: %+v", c.Bars)
	}
	// The week the clocks go forward opens an hour less than a week after the
	// last: a new bar, not a quote.
	mar2 := time.Date(2026, 3, 2, 0, 0, 0, 0, newYork).Unix()
	mar9 := time.Date(2026, 3, 9, 0, 0, 0, 0, newYork).Unix()
	c, _ = parseChart(chartBody("1wk", []int64{mar2 - 7*86400, mar2, mar9}, []float64{1, 2, 3}, []float64{1, 1, 1}, ""), "1wk")
	if len(c.Bars) != 3 {
		t.Fatalf("weeks across the change: %+v", c.Bars)
	}
	// A quote past the last day Yahoo lists opens the day it trades for, at
	// the days' time of day, a future's from 18:00 New York time the
	// evening before: every tick lands on the same bar, the one Yahoo
	// lists from midnight on.
	ny := func(mo time.Month, d, h, m, s int) int64 { return time.Date(2026, mo, d, h, m, s, 0, newYork).Unix() }
	fut := `,"instrumentType":"FUTURE"`
	for _, c := range []struct {
		name     string
		gran     string
		ts       []int64
		extra    string
		bars     int
		lastOpen int64
	}{
		{"Sunday evening", "1d", []int64{ny(12, 3, 0, 0, 0), ny(12, 4, 0, 0, 0), ny(12, 6, 22, 57, 34)}, fut, 3, ny(12, 7, 0, 0, 0)},
		{"Sunday evening, later", "1d", []int64{ny(12, 3, 0, 0, 0), ny(12, 4, 0, 0, 0), ny(12, 6, 22, 57, 39)}, fut, 3, ny(12, 7, 0, 0, 0)},
		{"past midnight, still a quote", "1d", []int64{ny(12, 3, 0, 0, 0), ny(12, 4, 0, 0, 0), ny(12, 7, 0, 5, 2)}, fut, 3, ny(12, 7, 0, 0, 0)},
		{"past midnight, listed", "1d", []int64{ny(12, 3, 0, 0, 0), ny(12, 4, 0, 0, 0), ny(12, 7, 0, 0, 0)}, fut, 3, ny(12, 7, 0, 0, 0)},
		{"Monday's own", "1d", []int64{ny(12, 4, 0, 0, 0), ny(12, 7, 0, 0, 0), ny(12, 7, 11, 39, 27)}, fut, 2, ny(12, 7, 0, 0, 0)},
		{"Monday evening trades Tuesday", "1d", []int64{ny(12, 4, 0, 0, 0), ny(12, 7, 0, 0, 0), ny(12, 7, 18, 30, 0)}, fut, 3, ny(12, 8, 0, 0, 0)},
		{"Friday after the close", "1d", []int64{ny(12, 3, 0, 0, 0), ny(12, 4, 0, 0, 0), ny(12, 4, 16, 59, 0)}, fut, 2, ny(12, 4, 0, 0, 0)},
		{"clocks back", "1d", []int64{ny(10, 29, 0, 0, 0), ny(10, 30, 0, 0, 0), ny(11, 1, 19, 0, 0)}, fut, 3, ny(11, 2, 0, 0, 0)},
		{"clocks forward", "1d", []int64{ny(3, 5, 0, 0, 0), ny(3, 6, 0, 0, 0), ny(3, 8, 19, 0, 0)}, fut, 3, ny(3, 9, 0, 0, 0)},
		{"a stock's Monday", "1d", []int64{ny(12, 3, 9, 30, 0), ny(12, 4, 9, 30, 0), ny(12, 7, 10, 15, 0)}, "", 3, ny(12, 7, 9, 30, 0)},
		{"a future's week", "1wk", []int64{ny(11, 23, 0, 0, 0), ny(11, 30, 0, 0, 0), ny(12, 6, 22, 57, 34)}, fut, 3, ny(12, 7, 0, 0, 0)},
		{"a future's month", "1mo", []int64{ny(4, 1, 0, 0, 0), ny(5, 1, 0, 0, 0), ny(5, 31, 19, 0, 0)}, fut, 3, ny(6, 1, 0, 0, 0)},
		{"a stock's month", "1mo", []int64{ny(11, 1, 0, 0, 0), ny(12, 1, 0, 0, 0), ny(12, 7, 11, 50, 37)}, "", 2, ny(12, 1, 0, 0, 0)},
	} {
		got, err := parseChart(chartBody(c.gran, c.ts, []float64{1, 2, 3}, []float64{10, 20, 5}, c.extra), c.gran)
		if err != nil {
			t.Fatal(c.name, err)
		}
		if b := got.Bars[len(got.Bars)-1]; len(got.Bars) != c.bars || b.T != c.lastOpen*1000 || b.C != 3 {
			t.Errorf("%s: %d bars, the last %s %+v", c.name, len(got.Bars), time.UnixMilli(b.T).In(newYork), b)
		}
	}
	tokyo, _ := time.LoadLocation("Asia/Tokyo")
	jp := func(d, h, m int) int64 { return time.Date(2026, 12, d, h, m, 0, 0, tokyo).Unix() }
	c, _ = parseChart(chartBody("1d", []int64{jp(3, 9, 0), jp(4, 9, 0), jp(7, 15, 45)}, []float64{1, 2, 3}, []float64{1, 1, 0}, `,"exchangeTimezoneName":"Asia/Tokyo"`), "1d")
	if len(c.Bars) != 3 || c.Bars[2].T != jp(7, 9, 0)*1000 {
		t.Fatalf("Tokyo's Monday: %+v", c.Bars)
	}
	// Hours asked as 1h come back as 60m.
	if _, err := parseChart(chartBody("60m", []int64{3600}, []float64{1}, []float64{1}, ""), "1h"); err != nil {
		t.Fatal(err)
	}
	// Nothing traded in the range: no bars, no error.
	if c, err := parseChart([]byte(`{"chart":{"result":[{"meta":{"dataGranularity":"1d"},"indicators":{"quote":[{}]}}],"error":null}}`), "1h"); err != nil || len(c.Bars) != 0 {
		t.Fatalf("empty: %+v, %v", c, err)
	}
}

// A stock's sessions begin at 9:30 New York time, a future's at 18:00 the
// evening before, a currency pair's at midnight in London (Yahoo's days),
// summer and winter.
func TestSessionStart(t *testing.T) {
	nq, _ := InstrumentOf("CME:NQ")
	aapl, _ := InstrumentOf("US:AAPL")
	eur, _ := InstrumentOf("FX:EURUSD")
	utc := func(m time.Month, d, h, min int) int64 {
		return time.Date(2026, m, d, h, min, 0, 0, time.UTC).UnixMilli()
	}
	ny := func(y int, m time.Month, d, h, min int) int64 {
		return time.Date(y, m, d, h, min, 0, 0, newYork).UnixMilli()
	}
	for _, c := range []struct {
		in       Instrument
		at, want int64
	}{
		{nq, ny(2026, 10, 29, 1, 30), ny(2026, 10, 28, 18, 0)},
		{nq, ny(2026, 10, 28, 18, 0), ny(2026, 10, 28, 18, 0)},
		{nq, ny(2026, 10, 28, 16, 59), ny(2026, 10, 27, 18, 0)},
		{nq, ny(2026, 1, 15, 3, 0), ny(2026, 1, 14, 18, 0)},
		{aapl, ny(2026, 10, 28, 15, 55), ny(2026, 10, 28, 9, 30)},
		{aapl, ny(2026, 1, 15, 10, 30), ny(2026, 1, 15, 9, 30)},
		{eur, utc(11, 27, 21, 0), utc(11, 27, 0, 0)},
		{eur, utc(7, 2, 23, 30), utc(7, 2, 23, 0)}, // 0:30 on the 3rd in London
		{eur, utc(7, 2, 22, 30), utc(7, 1, 23, 0)},
	} {
		if got := c.in.SessionStart(c.at); got != c.want {
			t.Errorf("%s at %s: session from %s, want %s", c.in.Code, time.UnixMilli(c.at).In(newYork), time.UnixMilli(got).In(newYork), time.UnixMilli(c.want).In(newYork))
		}
	}
}

// Four hours are four hourly bars from the session's beginning: 18:00, 22:00,
// 2:00… for a future, 9:30 and 13:30 for a stock. A group missing its first
// bars is left out. A currency pair's day is its hours from midnight in
// London, 25 of them the day the clocks go back.
func TestGroupBars(t *testing.T) {
	nq, _ := InstrumentOf("CME:NQ")
	aapl, _ := InstrumentOf("US:AAPL")
	hourly := func(from time.Time, n int, skip func(time.Time) bool) (out []Bar) {
		for i := range n {
			at := from.Add(time.Duration(i) * time.Hour)
			if !skip(at) {
				out = append(out, Bar{T: at.UnixMilli(), O: float64(i), H: float64(i) + 0.5, L: float64(i) - 0.5, C: float64(i), V: 1})
			}
		}
		return out
	}
	// A future from 20:00 on Tuesday (in its first group) to 17:00 on Wednesday, no 17:00 hour.
	bars := hourly(time.Date(2026, 10, 27, 20, 0, 0, 0, newYork), 21, func(t time.Time) bool { return t.Hour() == 17 })
	got := groupBars(bars, 4, 3_600_000, nq.SessionStart, bars[0].T)
	var opens []string
	for _, b := range got {
		opens = append(opens, time.UnixMilli(b.T).In(newYork).Format("15:04"))
	}
	if want := []string{"22:00", "02:00", "06:00", "10:00", "14:00"}; !slices.Equal(opens, want) {
		t.Fatalf("future: groups open at %v, want %v", opens, want)
	}
	if g := got[1]; g.O != 6 || g.C != 9 || g.H != 9.5 || g.L != 5.5 || g.V != 4 {
		t.Fatalf("02:00 group: %+v", g)
	}
	if last := got[len(got)-1]; last.V != 3 { // 14:00, 15:00, 16:00
		t.Fatalf("14:00 group has %v bars", last.V)
	}
	// A stock's hourly bars open at :30; the day's last is half an hour.
	day := hourly(time.Date(2026, 10, 28, 9, 30, 0, 0, newYork), 7, func(time.Time) bool { return false })
	got = groupBars(day, 4, 3_600_000, aapl.SessionStart, day[0].T)
	if len(got) != 2 || time.UnixMilli(got[1].T).In(newYork).Format("15:04") != "13:30" || got[0].V != 4 || got[1].V != 3 {
		t.Fatalf("stock: %+v", got)
	}
	eur, _ := InstrumentOf("FX:EURUSD")
	if p, _ := (Yahoo{}).plan(eur, "1d"); p.src.name != "1h" || p.group != 24 {
		t.Fatalf("EUR/USD's days from %s, %d to a bar", p.src.name, p.group)
	}
	// From 0:00 on Saturday 24 October to 0:00 on Tuesday 27th, London time.
	days := hourly(time.Date(2026, 10, 24, 0, 0, 0, 0, london), 74, func(time.Time) bool { return false })
	got = groupBars(days, 24, 3_600_000, eur.SessionStart, days[0].T)
	opens = nil
	for _, b := range got {
		opens = append(opens, time.UnixMilli(b.T).In(london).Format("02 15:04"))
	}
	if want := []string{"24 00:00", "25 00:00", "26 00:00", "27 00:00"}; !slices.Equal(opens, want) || got[1].V != 25 || got[1].C != 48 {
		t.Fatalf("forex: days open at %v, want %v; the 25th %+v", opens, want, got[1])
	}
}

// fakeYahoo serves hourly, minute and daily bars of every market, as Yahoo
// does: from first on, not in the hour before 18:00 New York time, and only
// as far back as Yahoo keeps them. It records what it was asked.
type fakeYahoo struct {
	first time.Time
	mu    sync.Mutex
	asked []string
}

func (f *fakeYahoo) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	p1, _ := strconv.ParseInt(q.Get("period1"), 10, 64)
	p2, _ := strconv.ParseInt(q.Get("period2"), 10, 64)
	iv := q.Get("interval")
	f.mu.Lock()
	f.asked = append(f.asked, fmt.Sprintf("%s %d %d", iv, p1, p2))
	f.mu.Unlock()
	size := granularity(iv)
	limits := map[string]time.Duration{"1m": 30 * day, "5m": 60 * day, "15m": 60 * day, "30m": 60 * day, "1h": 730 * day}
	if lim, ok := limits[iv]; ok && time.Unix(p1, 0).Before(time.Now().Add(-lim)) {
		w.WriteHeader(422)
		fmt.Fprintf(w, `{"chart":{"result":null,"error":{"code":"Unprocessable Entity","description":"%s data not available"}}}`, iv)
		return
	}
	if iv == "1m" && p2-p1 > int64(8*day/time.Second) {
		w.WriteHeader(422)
		fmt.Fprint(w, `{"chart":{"result":null,"error":{"code":"Unprocessable Entity","description":"Only 8 days worth of 1m granularity data are allowed to be fetched per request."}}}`)
		return
	}
	if p2 <= f.first.Unix() {
		w.WriteHeader(400)
		fmt.Fprintf(w, `{"chart":{"result":null,"error":{"code":"Bad Request","description":"Data doesn't exist for startDate = %d, endDate = %d"}}}`, p1, p2)
		return
	}
	var ts []int64
	var cl, vol []float64
	if size >= 86400 { // Yahoo stretches daily ranges to whole days
		p1, p2 = p1/86400*86400, (p2/86400+1)*86400
	}
	start := max(p1, f.first.Unix())
	stock := !strings.HasSuffix(r.URL.Path, "%3DF") && !strings.HasSuffix(r.URL.Path, "=F")
	open, closes := 570, 16*60 // a stock trades 9:30 to 16:00, with includePrePost 4:00 to 20:00
	if q.Get("includePrePost") == "true" {
		open, closes = 4*60, 20*60
	}
	for t := start / size * size; t < p2 && t <= time.Now().Unix(); t += size {
		ny := time.Unix(t, 0).In(newYork)
		if size < 86400 && ny.Hour() == 17 {
			continue
		}
		if stock && size < 86400 && (ny.Weekday() == time.Saturday || ny.Weekday() == time.Sunday || ny.Hour()*60+ny.Minute() < open || ny.Hour()*60 >= closes) {
			continue
		}
		ts = append(ts, t)
		cl = append(cl, float64(t/size%1000)/4)
		vol = append(vol, 1)
		if t <= p1 && p1 < t+size { // Yahoo gives the bar holding period1 no volume
			vol[len(vol)-1] = 0
		}
	}
	w.Write(chartBody(map[string]string{"1h": "1h"}[iv]+map[bool]string{true: iv}[iv != "1h"], ts, cl, vol, ""))
}

// Klines pages back as Binance's do: limit bars ending at end, fewer only
// where the history begins, never asking Yahoo for more than it keeps.
func TestYahooKlinesPages(t *testing.T) {
	f := &fakeYahoo{first: time.Now().Add(-400 * day)}
	srv := httptest.NewServer(f)
	defer srv.Close()
	y := Yahoo{HTTP: srv.Client(), Base: srv.URL}
	ctx := context.Background()
	for _, iv := range []string{"1h", "4h", "1m"} {
		first, err := y.Klines(ctx, "CME:MNQ", iv, 0, 1000)
		if err != nil {
			t.Fatal(iv, err)
		}
		if len(first) != 1000 {
			t.Fatalf("%s: %d bars on the first page", iv, len(first))
		}
		older, err := y.Klines(ctx, "CME:MNQ", iv, first[0].T-1, 1000)
		if err != nil {
			t.Fatal(iv, err)
		}
		if len(older) != 1000 || older[len(older)-1].T >= first[0].T {
			t.Fatalf("%s: older page of %d ends at %d, the first begins at %d", iv, len(older), older[len(older)-1].T, first[0].T)
		}
		all := append(older, first...)
		for i := 1; i < len(all); i++ {
			if all[i].T <= all[i-1].T {
				t.Fatalf("%s: bar %d opens at %d after %d", iv, i, all[i].T, all[i-1].T)
			}
		}
		for _, b := range all {
			if b.V == 0 {
				t.Fatalf("%s: the bar at %s lost its volume", iv, time.UnixMilli(b.T))
			}
		}
		if iv == "4h" {
			nq, _ := InstrumentOf("CME:MNQ")
			for _, b := range all {
				// Four hours are counted from 18:00, so a session the clocks
				// change in has its groups an hour off after the change.
				at, from := time.UnixMilli(b.T).In(newYork), time.UnixMilli(nq.SessionStart(b.T)).In(newYork)
				_, o1 := at.Zone()
				_, o2 := from.Zone()
				if h := at.Hour(); (h+6)%4 != 0 && o1 == o2 {
					t.Fatalf("a 4-hour bar opens at %s New York time", at)
				}
			}
			// The group just before the first page's is whole: four hours.
			if g := older[len(older)-1]; g.V != 4 && time.UnixMilli(g.T).In(newYork).Hour() != 14 {
				t.Fatalf("the older page's last group has %v hours", g.V)
			}
		}
	}
	// Daily bars: 400 of them in all, so the second page is short and says so.
	days, err := y.Klines(ctx, "CME:MNQ", "1d", 0, 300)
	if err != nil || len(days) != 300 {
		t.Fatalf("days: %d, %v", len(days), err)
	}
	f.asked = nil
	rest, err := y.Klines(ctx, "CME:MNQ", "1d", days[0].T-1, 300)
	// A page short of 300 asks for the rest at once, not in widening steps.
	if len(f.asked) != 2 {
		t.Fatalf("the rest of the days in %d requests: %v", len(f.asked), f.asked)
	}
	if err != nil || len(rest) == 0 || len(rest) >= 300 || rest[len(rest)-1].T >= days[0].T {
		t.Fatalf("the rest of the days: %d, %v", len(rest), err)
	}
	// Minutes of a stock, sparse: a week to a request at most, never past
	// the 30 days kept.
	f.asked = nil
	var mins []Bar
	end := int64(0)
	for {
		page, err := y.Klines(ctx, "US:AAPL", "1m", end, 1000)
		if err != nil {
			t.Fatal(err)
		}
		mins = append(page, mins...)
		if len(page) < 1000 {
			break
		}
		end = page[0].T - 1
	}
	if span := time.Since(time.UnixMilli(mins[0].T)); span < 26*day || span > 30*day {
		t.Fatalf("minutes reach back %v", span)
	}
	// Three thousand minutes of a stock take more than a week of days.
	if many, err := y.Klines(ctx, "US:AAPL", "1m", 0, 3000); err != nil || len(many) != 3000 {
		t.Fatalf("3000 minutes: %d, %v", len(many), err)
	}
	for _, a := range f.asked {
		var iv string
		var p1, p2 int64
		fmt.Sscan(a, &iv, &p1, &p2)
		if p2-p1 > int64(7*day/time.Second)+60 {
			t.Fatalf("asked for %s", a)
		}
	}
	if _, err := y.Klines(ctx, "CME:XX", "1h", 0, 10); err == nil {
		t.Fatal("an unknown market's bars")
	}
}

// Stream asks for a few days first, then from the bar before the newest, and
// hands on the last two.
func TestYahooStream(t *testing.T) {
	f := &fakeYahoo{first: time.Now().Add(-10 * day)}
	srv := httptest.NewServer(f)
	defer srv.Close()
	y := Yahoo{HTTP: srv.Client(), Base: srv.URL, Every: time.Millisecond}
	ctx, cancel := context.WithCancel(context.Background())
	var got []Bar
	y.Stream(ctx, "US:AAPL", "1h", func(b Bar, _ bool, _ int64) {
		got = append(got, b)
		if len(got) == 4 {
			cancel()
		}
	})
	if len(got) != 4 {
		t.Fatalf("streamed %+v", got)
	}
	// The next poll asks from an hour before the newest bar: the one before
	// it comes again only when an hour older, not in a session's first hour.
	again := got[0].T
	if got[1].T-got[0].T > 3_600_000 {
		again = got[1].T
	}
	if got[1].T != got[3].T || got[2].T != again || got[1].T-got[0].T < 3_600_000 || got[2].V == 0 {
		t.Fatalf("streamed %+v", got)
	}
	var p1 [2]int64
	for i, a := range f.asked[:2] {
		var iv string
		var p2 int64
		fmt.Sscan(a, &iv, &p1[i], &p2)
	}
	if time.Since(time.Unix(p1[0], 0)) < 3*day || p1[1]*1000 != got[1].T-3_600_000-1000 {
		t.Fatalf("asked from %v, then from %v", time.Unix(p1[0], 0), time.Unix(p1[1], 0))
	}
}

// A future's days, streamed while one trades that Yahoo has yet to list:
// it ends the days before with the latest quote at its own second, and
// asked only from after the last of them, answers that quote alone. Every
// poll lands on one bar, at midnight New York time, never a bar a tick.
func TestYahooStreamDayQuote(t *testing.T) {
	now := time.Now().In(newYork)
	trades := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, newYork)
	if now.Hour() >= 18 {
		trades = trades.AddDate(0, 0, 1)
	}
	var listed []int64
	for d := trades.AddDate(0, 0, -40); d.Before(trades); d = d.AddDate(0, 0, 1) {
		if d.Weekday() != time.Saturday && d.Weekday() != time.Sunday {
			listed = append(listed, d.Unix())
		}
	}
	var mu sync.Mutex
	tick := int64(0)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p1, _ := strconv.ParseInt(r.URL.Query().Get("period1"), 10, 64)
		mu.Lock()
		tick++
		quote := time.Now().Unix() + tick
		mu.Unlock()
		var ts []int64
		for _, d := range listed {
			if d >= p1 {
				ts = append(ts, d)
			}
		}
		ts = append(ts, quote)
		cl := make([]float64, len(ts))
		for i := range cl {
			cl[i] = 2000 + float64(i)
		}
		w.Write(chartBody("1d", ts, cl, cl, `,"instrumentType":"FUTURE"`))
	}))
	defer srv.Close()
	y := Yahoo{HTTP: srv.Client(), Base: srv.URL, Every: time.Millisecond}
	ctx, cancel := context.WithCancel(context.Background())
	opens := map[int64]bool{}
	n := 0
	y.Stream(ctx, "CME:GC", "1d", func(b Bar, _ bool, _ int64) {
		opens[b.T] = true
		if n++; n == 8 {
			cancel()
		}
	})
	if len(opens) != 2 || !opens[trades.UnixMilli()] || !opens[listed[len(listed)-1]*1000] {
		t.Fatalf("streamed bars opening at %v, want %s and the day before", opens, trades)
	}
}

// One request of the quotes failing (a pair's, a score of stocks') leaves
// out only its markets; with none to show, the error comes back.
func TestYahooQuotesPartly(t *testing.T) {
	down := map[string]bool{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		syms := strings.Split(r.URL.Query().Get("symbols"), ",")
		if strings.HasSuffix(r.URL.Path, "/spark") && !down["spark "+syms[0]] {
			out := map[string]any{}
			for _, s := range syms {
				out[s] = map[string]any{"close": []float64{2}, "chartPreviousClose": 1}
			}
			json.NewEncoder(w).Encode(out)
			return
		}
		if !strings.HasSuffix(r.URL.Path, "/spark") && !down[r.URL.Path] {
			now := time.Now().Unix() / 3600 * 3600
			w.Write(chartBody("1h", []int64{now - 3600, now}, []float64{1.1, 1.2}, []float64{1, 1}, ""))
			return
		}
		w.WriteHeader(500)
	}))
	defer srv.Close()
	y := Yahoo{HTTP: srv.Client(), Base: srv.URL}
	ids := []string{"FX:EURUSD", "FX:GBPUSD"}
	for i := range 25 {
		ids = append(ids, fmt.Sprintf("US:S%02d", i))
	}
	down["/v8/finance/chart/EURUSD=X"], down["spark S20"] = true, true
	got, err := y.Quotes(context.Background(), ids)
	if err != nil || len(got) != 21 || got[0].Symbol != "FX:GBPUSD" || got[1].Symbol != "US:S00" || got[20].Symbol != "US:S19" {
		t.Fatalf("with a pair and a score down: %d quotes, %v", len(got), err)
	}
	down["/v8/finance/chart/GBPUSD=X"], down["spark S00"] = true, true
	if got, err := y.Quotes(context.Background(), ids); err == nil || len(got) != 0 {
		t.Fatalf("all down: %d quotes, %v", len(got), err)
	}
}

func TestParseSpark(t *testing.T) {
	body := []byte(`{"NQ=F":{"timestamp":[1],"symbol":"NQ=F","close":[29739.5,null],"chartPreviousClose":29979.5},"AAPL":{"close":[343.83],"chartPreviousClose":347.1},"ZZZ":{"close":[null]}}`)
	got, err := parseSpark(body, map[string]string{"NQ=F": "CME:NQ", "AAPL": "US:AAPL", "ZZZ": "US:ZZZ"})
	if err != nil {
		t.Fatal(err)
	}
	want := []Ticker{{Symbol: "CME:NQ", Open: 29979.5, Last: 29739.5}, {Symbol: "US:AAPL", Open: 347.1, Last: 343.83}}
	if !slices.Equal(got, want) {
		t.Fatalf("got %+v", got)
	}
}

// The search keeps stocks and ETFs listed in New York, not the same company
// elsewhere, its futures or tokens.
func TestParseSearch(t *testing.T) {
	body := []byte(`{"quotes":[
		{"symbol":"AAPL","quoteType":"EQUITY","exchange":"NMS","shortname":"Apple Inc.","longname":"Apple Inc."},
		{"symbol":"SAAPL=F","quoteType":"FUTURE","exchange":"CME","shortname":"Apple Inc Stock Futures"},
		{"symbol":"AAPL.TO","quoteType":"EQUITY","exchange":"TOR","shortname":"APPLE CDR"},
		{"symbol":"BRK-B","quoteType":"EQUITY","exchange":"NYQ","shortname":"Berkshire Hathaway Inc. New"},
		{"symbol":"QQQ","quoteType":"ETF","exchange":"NGM","shortname":"Invesco QQQ Trust, Series 1"},
		{"symbol":"APC","quoteType":"EQUITY","exchange":"GER","shortname":"Apple Inc. R"},
		{"symbol":"BRKB-USD","quoteType":"CRYPTOCURRENCY","exchange":"CCC"}]}`)
	got, err := parseSearch(body)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, in := range got {
		ids = append(ids, in.ID)
	}
	if want := []string{"US:AAPL", "US:BRK-B", "US:QQQ"}; !slices.Equal(ids, want) || got[0].Name != "Apple Inc." || got[1].Ticker != "BRK-B" {
		t.Fatalf("got %+v", got)
	}
}

func TestInstrumentOf(t *testing.T) {
	for id, want := range map[string]string{"CME:NQ": "NQ=F", "CME:MNQ": "MNQ=F", "US:AAPL": "AAPL", "US:BRK-B": "BRK-B"} {
		if in, ok := InstrumentOf(id); !ok || in.Ticker != want || !IsYahoo(id) {
			t.Errorf("%s: %+v %v", id, in, ok)
		}
	}
	for _, id := range []string{"BTCUSDT", "CME:XX", "US:", "NASDAQ:AAPL"} {
		if _, ok := InstrumentOf(id); ok {
			t.Errorf("%s is a market", id)
		}
	}
	for _, f := range Futures {
		if f.Tick <= 0 || f.Delay != 10*time.Minute || !strings.HasSuffix(f.Ticker, "=F") {
			t.Errorf("%+v", f)
		}
		if math.Mod(1, f.Tick) > 1e-9 && math.Abs(math.Mod(1, f.Tick)-f.Tick) > 1e-9 {
			t.Errorf("%s ticks of %v don't make a point", f.Code, f.Tick)
		}
	}
}

// A future's regular hours are made of Yahoo's bars that open from 9:30 on:
// minutes as they are, an hour of two half hours, 4 hours of eight; days
// are the same as without.
func TestPlan(t *testing.T) {
	nq, _ := InstrumentOf("CME:NQ")
	aapl, _ := InstrumentOf("US:AAPL")
	for _, c := range []struct {
		in       Instrument
		rth      bool
		iv, src  string
		group    int
		filtered bool
	}{
		{nq, false, "1h", "1h", 1, false},
		{nq, false, "4h", "1h", 4, false},
		{nq, true, "1m", "1m", 1, true},
		{nq, true, "5m", "5m", 1, true},
		{nq, true, "15m", "15m", 1, true},
		{nq, true, "1h", "30m", 2, true},
		{nq, true, "4h", "30m", 8, true},
		{nq, true, "1d", "1d", 1, false},
		{nq, true, "1w", "1wk", 1, false},
		{aapl, true, "4h", "1h", 4, false}, // a stock's hours are its own
	} {
		p, ok := Yahoo{RTH: c.rth}.plan(c.in, c.iv)
		if !ok || p.src.name != c.src || p.group != c.group || (p.keep != nil) != c.filtered {
			t.Errorf("%s %s rth %v: from %s × %d, filtered %v", c.in.Code, c.iv, c.rth, p.src.name, p.group, p.keep != nil)
		}
	}
	if p, ok := (Yahoo{}).plan(nq, "7m"); !ok || p.src.name != "1m" || p.group != 7 {
		t.Errorf("7 minutes from %s × %d", p.src.name, p.group)
	}
	ny := func(h, m int) int64 { return time.Date(2026, 10, 28, h, m, 0, 0, newYork).UnixMilli() }
	for at, want := range map[int64]bool{ny(9, 29): false, ny(9, 30): true, ny(16, 14): true, ny(16, 15): false, ny(18, 0): false, ny(3, 0): false} {
		if InRTH(at) != want {
			t.Errorf("%s in the regular hours: %v", time.UnixMilli(at).In(newYork).Format("15:04"), !want)
		}
	}
}

// In the regular hours an hour opens at 9:30, 10:30 … 15:30, the last one
// three quarters long, made of whole half hours; minutes keep to 9:30–16:15;
// the stream too.
func TestYahooRTH(t *testing.T) {
	f := &fakeYahoo{first: time.Now().Add(-400 * day)}
	srv := httptest.NewServer(f)
	defer srv.Close()
	y := Yahoo{HTTP: srv.Client(), Base: srv.URL, RTH: true}
	ctx := context.Background()
	hours, err := y.Klines(ctx, "CME:NQ", "1h", 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	// Half hours go back 60 days: about 40 days of 7 hours.
	if len(hours) < 200 || len(hours) >= 1000 || time.Since(time.UnixMilli(hours[0].T)) > 60*day {
		t.Fatalf("%d hours from %s", len(hours), time.UnixMilli(hours[0].T))
	}
	for _, b := range hours {
		at := time.UnixMilli(b.T).In(newYork)
		m := at.Hour()*60 + at.Minute()
		// Two half hours each, 15:30 too (15:30 and 16:00); the newest may be under way.
		if m < 9*60+30 || m > 15*60+30 || m%60 != 30 || b.V != 2 && b.T != hours[len(hours)-1].T {
			t.Fatalf("an hour at %s of %v half hours", at.Format("Mon 15:04"), b.V)
		}
	}
	quarters, err := y.Klines(ctx, "CME:NQ", "15m", 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range quarters {
		if !InRTH(b.T) {
			t.Fatalf("a quarter at %s", time.UnixMilli(b.T).In(newYork).Format("Mon 15:04"))
		}
	}
	// A thousand of the sparser regular quarters reach further back.
	if eth, _ := (Yahoo{HTTP: srv.Client(), Base: srv.URL}).Klines(ctx, "CME:NQ", "15m", 0, 1000); len(quarters) != 1000 || eth[0].T <= quarters[0].T {
		t.Fatalf("%d regular quarters from %s, the whole session's from %s", len(quarters), time.UnixMilli(quarters[0].T), time.UnixMilli(eth[0].T))
	}
	y.Every = time.Millisecond
	sctx, cancel := context.WithCancel(ctx)
	n := 0
	y.Stream(sctx, "CME:NQ", "1h", func(b Bar, _ bool, _ int64) {
		if !InRTH(b.T) || sinceMidnight(b.T)%3_600_000 != 1_800_000 {
			t.Errorf("streamed an hour at %s", time.UnixMilli(b.T).In(newYork).Format("Mon 15:04"))
		}
		if n++; n == 4 {
			cancel()
		}
	})
}

// With ETH a stock's hours run 4:00 to 20:00, made of half hours from 4:00
// (Yahoo's own hours then open at 9:00, 9:30, 10:30); without it, 9:30 to
// 16:00 as before; a future's bars are the same either way.
func TestYahooETH(t *testing.T) {
	f := &fakeYahoo{first: time.Now().Add(-400 * day)}
	srv := httptest.NewServer(f)
	defer srv.Close()
	ctx := context.Background()
	y := Yahoo{HTTP: srv.Client(), Base: srv.URL, ETH: true}
	hours, err := y.Klines(ctx, "US:AAPL", "1h", 0, 300)
	if err != nil {
		t.Fatal(err)
	}
	sessions := map[Session]int{}
	for _, b := range hours {
		at := time.UnixMilli(b.T).In(newYork)
		if at.Minute() != 0 || at.Hour() < 4 || at.Hour() >= 20 || b.V != 2 && b.T != hours[len(hours)-1].T {
			t.Fatalf("an hour at %s of %v half hours", at.Format("Mon 15:04"), b.V)
		}
		sessions[USSession(b.T)]++
	}
	if sessions[SessionPre] == 0 || sessions[SessionPost] == 0 || sessions[SessionRegular] == 0 {
		t.Fatalf("sessions %v", sessions)
	}
	for _, q := range f.asked {
		if !strings.HasPrefix(q, "30m ") {
			t.Fatalf("asked %q, not half hours", q)
		}
	}
	rth, _ := Yahoo{HTTP: srv.Client(), Base: srv.URL}.Klines(ctx, "US:AAPL", "15m", 0, 200)
	for _, b := range rth {
		if USSession(b.T) != SessionRegular {
			t.Fatalf("a regular-hours quarter at %s", time.UnixMilli(b.T).In(newYork).Format("Mon 15:04"))
		}
	}
	eth, _ := y.Klines(ctx, "CME:NQ", "15m", 0, 50)
	plain, _ := Yahoo{HTTP: srv.Client(), Base: srv.URL}.Klines(ctx, "CME:NQ", "15m", 0, 50)
	if !slices.Equal(eth, plain) {
		t.Fatal("ETH changed a future's bars")
	}
}

// Yahoo's answer for NVDA's 5-minute bars of 2026-12-04 with includePrePost,
// as it came: tradingPeriods is {pre, regular, post}, the bars run 4:00 to
// 19:55 New York time with the closing quote at 19:59:59.
func TestParseChartPrePost(t *testing.T) {
	body, err := os.ReadFile("testdata/yahoo_nvda_5m_prepost.json")
	if err != nil {
		t.Fatal(err)
	}
	c, err := parseChart(body, "5m")
	if err != nil {
		t.Fatal(err)
	}
	var r chartResponse
	json.Unmarshal(body, &r)
	if p := tradingPeriods(r.Chart.Result[0].Meta.Sessions); len(p) != 3 || p[0].session != SessionPre || p[2].session != SessionPost || p[1].start != p[0].end {
		t.Fatalf("periods %+v", p)
	}
	count := map[Session]int{}
	for _, b := range c.Bars {
		count[USSession(b.T)]++
	}
	if len(c.Bars) != 192 || count[SessionPre] != 66 || count[SessionRegular] != 78 || count[SessionPost] != 48 {
		t.Fatalf("%d bars, by session %v", len(c.Bars), count)
	}
	if last := c.Bars[len(c.Bars)-1]; time.UnixMilli(last.T).In(newYork).Format("15:04") != "19:55" || last.C != 133.63 {
		t.Fatalf("last bar %+v", last)
	}
	// The regular hours' answer lists its sessions a day to a list.
	if p := tradingPeriods(json.RawMessage(`[[{"start":10,"end":20}],[{"start":30,"end":40}]]`)); len(p) != 2 || p[1] != (tradingPeriod{30, 40, SessionRegular}) {
		t.Fatalf("periods %+v", p)
	}
}

// The after-hours price is the newest minute's, moving from the regular
// close; during the regular hours there is none.
func TestParseExtended(t *testing.T) {
	body, err := os.ReadFile("testdata/yahoo_nvda_5m_prepost.json")
	if err != nil {
		t.Fatal(err)
	}
	q, ok, err := parseExtended(body)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if q.Session != SessionPost || q.Price != 133.63 || q.Base != 138.81 || time.UnixMilli(q.At).In(newYork).Format("15:04") != "19:59" {
		t.Fatalf("%+v", q)
	}
	if math.Abs(q.Change()-(133.63/138.81-1)) > 1e-12 {
		t.Fatal(q.Change())
	}
	// Cut at 15:00: the regular session's.
	var r map[string]any
	json.Unmarshal(body, &r)
	res := r["chart"].(map[string]any)["result"].([]any)[0].(map[string]any)
	cut := 0
	for i, ts := range res["timestamp"].([]any) {
		if time.Unix(int64(ts.(float64)), 0).In(newYork).Hour() < 15 {
			cut = i + 1
		}
	}
	res["timestamp"] = res["timestamp"].([]any)[:cut]
	quote := res["indicators"].(map[string]any)["quote"].([]any)[0].(map[string]any)
	quote["close"] = quote["close"].([]any)[:cut]
	regular, _ := json.Marshal(r)
	if q, ok, err := parseExtended(regular); ok || err != nil {
		t.Fatalf("during the regular hours: %+v %v", q, err)
	}
	// Before 9:30: the pre-market's, from the day before's close.
	res["timestamp"] = res["timestamp"].([]any)[:10]
	quote["close"] = quote["close"].([]any)[:10]
	pre, _ := json.Marshal(r)
	if q, ok, _ := parseExtended(pre); !ok || q.Session != SessionPre {
		t.Fatalf("pre-market: %+v", q)
	}
}

// B3's latest rows on Yahoo carry the close alone, open, high and low 0
// (PETR4.SA on 2026-12-16): the close is all that is known of them, so the
// day stands at it and the week's quote leaves the week's low where it was,
// not at 0 (#119).
func TestParseChartCloseOnlyRows(t *testing.T) {
	body := func(gran string, ts []int64, o, h, l, c, v []float64) []byte {
		b, _ := json.Marshal(map[string]any{"chart": map[string]any{"result": []any{map[string]any{
			"meta":       json.RawMessage(`{"exchangeTimezoneName":"America/Sao_Paulo","dataGranularity":"` + gran + `"}`),
			"timestamp":  ts,
			"indicators": map[string]any{"quote": []any{map[string]any{"open": o, "high": h, "low": l, "close": c, "volume": v}}},
		}}, "error": nil}})
		return b
	}
	days, err := parseChart(body("1d", []int64{1797339600, 1797426000},
		[]float64{39.37, 0}, []float64{39.6, 0}, []float64{38.86, 0}, []float64{39.04, 38.91}, []float64{63693800, 0}), "1d")
	if err != nil {
		t.Fatal(err)
	}
	if n := len(days.Bars); n != 2 || days.Bars[1] != (Bar{T: 1797426000_000, O: 38.91, H: 38.91, L: 38.91, C: 38.91}) {
		t.Fatalf("days: %+v", days.Bars)
	}
	weeks, err := parseChart(body("1wk", []int64{1797217200, 1797455130},
		[]float64{39.99, 0}, []float64{40.24, 0}, []float64{38.86, 0}, []float64{39.04, 38.91}, []float64{114457700, 0}), "1wk")
	if err != nil {
		t.Fatal(err)
	}
	if n := len(weeks.Bars); n != 1 || weeks.Bars[0].L != 38.86 || weeks.Bars[0].C != 38.91 {
		t.Fatalf("weeks: %+v", weeks.Bars)
	}
}
