package main

import (
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/market"
	"candle/pine"
)

func barsOfCloses(cs ...float64) []market.Bar {
	out := make([]market.Bar, len(cs))
	for i, c := range cs {
		out[i] = market.Bar{T: int64(i) * 60_000, O: c, H: c, L: c, C: c, V: 1}
	}
	return out
}

// values works kind out over all of b with params p.
func values(t *testing.T, key string, b []market.Bar, p ...float64) [][]float64 {
	t.Helper()
	k, ok := kindOf(key)
	if !ok {
		t.Fatalf("no kind %q", key)
	}
	var s series
	s.update(k, p, "", b, 1, pine.Env{}, "", nil)
	return s.out
}

// same checks got against want to within tol, NaN only where want is NaN.
func same(t *testing.T, what string, got, want []float64, tol float64) {
	t.Helper()
	if len(got) < len(want) {
		t.Fatalf("%s: %d values, want %d", what, len(got), len(want))
	}
	for i, w := range want {
		g := got[i]
		if math.IsNaN(w) != math.IsNaN(g) || !math.IsNaN(w) && math.Abs(g-w) > tol {
			t.Fatalf("%s[%d] = %v, want %v", what, i, g, w)
		}
	}
}

func nans(n int, then ...float64) []float64 {
	out := make([]float64, n, n+len(then))
	for i := range out {
		out[i] = math.NaN()
	}
	return append(out, then...)
}

// Wilder's RSI on StockCharts' worked example, which TradingView's ta.rsi
// gives to the cent.
func TestRSIMatchesStockCharts(t *testing.T) {
	b := barsOfCloses(44.3389, 44.0902, 44.1497, 43.6124, 44.2778, 44.8264, 45.0955, 45.4245, 45.8433, 46.0826, 45.8931,
		46.0328, 45.6140, 46.2820, 46.2820, 46.0028, 46.0328, 46.4116, 46.2222, 45.6439, 46.2122, 46.2521, 45.7137,
		46.4515, 45.7835, 45.3548, 44.0288, 44.1783, 44.2181, 44.5672, 43.4205, 42.6628, 43.1314)
	want := nans(14, 70.53, 66.32, 66.55, 69.41, 66.36, 57.97, 62.93, 63.26, 56.06, 62.38, 54.71, 50.42, 39.99,
		41.46, 41.87, 45.46, 37.30, 33.08, 37.77)
	same(t, "RSI14", values(t, "rsi", b, 14)[0], want, 0.005)
}

// The EMA starts as the SMA: StockCharts' 10-day example.
func TestEMAMatchesStockCharts(t *testing.T) {
	b := barsOfCloses(22.27, 22.19, 22.08, 22.17, 22.18, 22.13, 22.23, 22.43, 22.24, 22.29, 22.15, 22.39, 22.38, 22.61,
		23.36, 24.05, 23.75, 23.83, 23.95, 23.63, 23.82, 23.87, 23.65, 23.19, 23.10, 23.33, 22.68, 23.10, 22.40, 22.17)
	want := nans(9, 22.22, 22.21, 22.24, 22.27, 22.33, 22.52, 22.80, 22.97, 23.13, 23.28, 23.34, 23.43, 23.51, 23.53,
		23.47, 23.40, 23.39, 23.26, 23.23, 23.08, 22.92)
	same(t, "EMA10", values(t, "ema", b, 10)[0], want, 0.005)
}

func TestRollingWindowsRecoverFromNaN(t *testing.T) {
	const n = 17
	bars := fakeBars(400, 60_000)
	for i := range bars {
		bars[i].C = 1e9 + float64(i%13)/1024
	}
	bars[51].C, bars[117].H, bars[201].L = nan, nan, nan
	src := source(bars, "close")
	ma, bands, kdj := values(t, "ma", bars, n)[0], values(t, "boll", bars, n, 2), values(t, "kdj", bars, n, 1, 1)[0]
	for i := n - 1; i < len(bars); i++ {
		mid := sma(src, i, n)
		var ss float64
		hh, ll := bars[i].H, bars[i].L
		for j := i - n + 1; j <= i; j++ {
			d := bars[j].C - mid
			ss += d * d
			hh, ll = max(hh, bars[j].H), min(ll, bars[j].L)
		}
		rsv := 50.0
		if hh > ll {
			rsv = 100 * (bars[i].C - ll) / (hh - ll)
		}
		dev := math.Sqrt(ss / n)
		same(t, "rolling window", []float64{ma[i], bands[1][i], bands[2][i], kdj[i]}, []float64{mid, mid + 2*dev, mid - 2*dev, rsv}, 1e-7)
	}
}

func TestOBIUpdatesDirtySeconds(t *testing.T) {
	a := testApp()
	bars := a.bars
	n := len(bars)
	f := &bookFeed{}
	a.books[a.symbol] = f
	k, _ := kindOf("obi")
	var s series
	update := func() { f.rev++; s.update(k, nil, "", bars, 1, pine.Env{}, "", a) }
	f.add([]obiPoint{{t: bars[n-3].T, v: 1}, {t: bars[n-2].T, v: 2}})
	update()
	f.add([]obiPoint{{t: bars[n-2].T, v: 3}, {t: bars[n-1].T, v: 4}})
	update()
	if s.from != n-2 {
		t.Fatalf("tail update started at %d", s.from)
	}
	same(t, "tail", s.out[0][n-3:], []float64{1, 3, 4}, 0)
	f.trimOBI(1)
	update()
	if s.from != 0 {
		t.Fatalf("trimmed update started at %d, want 0", s.from)
	}
	same(t, "trimmed book", s.out[0][n-3:], []float64{nan, 3, 4}, 0)
}

// Small enough to work out by hand.
func TestSmallCases(t *testing.T) {
	b := barsOfCloses(10, 11, 12, 11, 13, 14)
	same(t, "MA3", values(t, "ma", b, 3)[0], nans(2, 11, 34.0/3, 12, 38.0/3), 1e-12)
	same(t, "EMA3", values(t, "ema", b, 3)[0], nans(2, 11, 11, 12, 13), 1e-12)
	same(t, "RSI3", values(t, "rsi", b, 3)[0], nans(3, 200.0/3, 250.0/3, 100-100/8.25), 1e-9)

	// The population deviation of 10, 11, 12 is √(2/3); a sample's would be 1.
	boll := values(t, "boll", b, 3, 2)
	sd := math.Sqrt(2.0 / 3)
	same(t, "BOLL mid", boll[0], nans(2, 11, 34.0/3), 1e-12)
	same(t, "BOLL up", boll[1], nans(2, 11+2*sd, 12.276142374915397), 1e-9)
	same(t, "BOLL down", boll[2], nans(2, 11-2*sd, 10.390524291751271), 1e-9)

	// MACD 2/3/2: fast EMA 10.5, 11.5, 11.17…; slow 11, 11, 12, 13.
	macd := values(t, "macd", b, 2, 3, 2)
	same(t, "DIF", macd[0], nans(2, 0.5, 1.0/6, 7.0/18, 25.0/54), 1e-9)
	same(t, "DEA", macd[1], nans(3, 1.0/3, 10.0/27, 35.0/81), 1e-9)
	same(t, "MACD hist", macd[2], nans(3, 1.0/6-1.0/3, 7.0/18-10.0/27, 25.0/54-35.0/81), 1e-9)

	// KDJ 3/3/3: RSV 75, 33.3, 100; K and D start from 0.
	kb := []market.Bar{{H: 10, L: 8, C: 9}, {H: 11, L: 9, C: 10}, {H: 12, L: 9, C: 11}, {H: 12, L: 10, C: 10}, {H: 13, L: 11, C: 13}}
	kdj := values(t, "kdj", kb, 3, 3, 3)
	same(t, "K", kdj[0], nans(2, 25, 250.0/9, 1400.0/27), 1e-9)
	same(t, "D", kdj[1], nans(2, 25.0/3, 400.0/27, 2200.0/81), 1e-9)
	same(t, "J", kdj[2], nans(2, 175.0/3, 1450.0/27, 8200.0/81), 1e-9)

	vol := values(t, "vol", []market.Bar{{V: 1}, {V: 2}, {V: 6}}, 2)
	same(t, "VOL", vol[0], []float64{1, 2, 6}, 0)
	same(t, "VOL MA", vol[1], nans(1, 1.5, 4), 1e-12)
	same(t, "VOL without MA", values(t, "vol", []market.Bar{{V: 1}}, 0)[1], nans(1), 0)
	// 成交额 (#74): the volume at the bar's typical price, (H+L+C)/3.
	amo := values(t, "amo", []market.Bar{{H: 3, L: 1, C: 2, V: 1}, {H: 6, L: 3, C: 3, V: 2}, {H: 2, L: 1, C: 0, V: 6}}, 2)
	same(t, "AMO", amo[0], []float64{2, 8, 6}, 1e-12)
	same(t, "AMO MA", amo[1], nans(1, 5, 7), 1e-12)
}

// MACD 12/26/9 has its first DIF on the 26th bar and its first DEA, the SMA
// of nine DIFs, on the 34th; RSI says 100 with no falls and 0 with no rises;
// KDJ reads a period without range as halfway.
func TestEdges(t *testing.T) {
	b := fakeBars(60, 60_000)
	macd := values(t, "macd", b, 12, 26, 9)
	if !math.IsNaN(macd[0][24]) || math.IsNaN(macd[0][25]) || !math.IsNaN(macd[1][32]) || math.IsNaN(macd[1][33]) {
		t.Fatalf("DIF %v %v, DEA %v %v", macd[0][24], macd[0][25], macd[1][32], macd[1][33])
	}
	var sum float64
	for i := 25; i <= 33; i++ {
		sum += macd[0][i]
	}
	if math.Abs(macd[1][33]-sum/9) > 1e-9 {
		t.Fatalf("the first DEA is %v, want the mean of nine DIFs %v", macd[1][33], sum/9)
	}
	if r := values(t, "rsi", barsOfCloses(1, 2, 3, 4), 2)[0]; r[3] != 100 {
		t.Fatalf("rising only: RSI %v", r[3])
	}
	if r := values(t, "rsi", barsOfCloses(4, 3, 2, 1), 2)[0]; r[3] != 0 {
		t.Fatalf("falling only: RSI %v", r[3])
	}
	if k := values(t, "kdj", barsOfCloses(5, 5, 5), 3, 3, 3)[0]; k[2] != 50.0/3 {
		t.Fatalf("flat: K %v, want 50/3", k[2])
	}
}

func allIndicators() []indicator {
	list := []indicator{}
	for i := range indKinds {
		list = append(list, newIndicator(&indKinds[i], int64(i+1), list))
	}
	return list
}

// A new or changed newest bar is worked out from the bar before it on, and
// comes out as working out all of them does; a change further back, older
// bars in front, another market or other parameters work out everything.
func TestSeriesUpdatesOnlyTheTail(t *testing.T) {
	all := fakeBars(3001, 60_000)
	bars := append([]market.Bar(nil), all[1000:2999]...)
	for _, ind := range allIndicators() {
		k, _ := kindOf(ind.Kind)
		if k.live != nil { // worked out whole as its data comes: TestLiveKindFollowsItsData
			continue
		}
		var s series
		check := func(what string, from int) {
			t.Helper()
			s.update(k, ind.Params, "", bars, 1, pine.Env{}, "", nil)
			if s.from != from {
				t.Fatalf("%s %s: began at %d, want %d", ind.Kind, what, s.from, from)
			}
			var fresh series
			fresh.update(k, ind.Params, "", bars, 1, pine.Env{}, "", nil)
			for j := range k.plots {
				same(t, ind.Kind+" "+what, s.out[j], fresh.out[j], 0)
			}
		}
		check("first", 0)
		n := len(bars)
		bars[n-1].C *= 1.01
		bars[n-1].H = max(bars[n-1].H, bars[n-1].C)
		check("newest bar changed", n-1)
		s.update(k, ind.Params, "", bars, 1, pine.Env{}, "", nil)
		if s.from != n-1 {
			t.Fatal("unchanged bars were worked out again")
		}
		bars = append(bars, all[2999:3001]...)
		check("two new bars", n-1)
		// A refetch after a reconnect can correct the bar that just closed.
		bars[len(bars)-2].C *= 0.99
		bars[len(bars)-2].L = min(bars[len(bars)-2].L, bars[len(bars)-2].C)
		check("the bar before the newest corrected", 0)
		bars = append(append([]market.Bar(nil), all[:1000]...), bars...)
		check("older bars in front", 0)
		s.update(k, ind.Params, "", bars, 2, pine.Env{}, "", nil)
		if s.from != 0 {
			t.Fatalf("%s: another market began at %d", ind.Kind, s.from)
		}
		p := append([]float64(nil), ind.Params...)
		p[0]++
		s.update(k, p, "", bars, 2, pine.Env{}, "", nil)
		if s.from != 0 {
			t.Fatalf("%s: other parameters began at %d", ind.Kind, s.from)
		}
		bars = bars[:len(bars)-2] // as at the start of the next kind
		bars = bars[1000:]
	}
}

// Working out every kind on 3000 bars takes a few milliseconds; a tick of
// the newest bar a few microseconds. Each is the fastest of three rounds:
// CI's shared machines, busy with the other packages' tests, can stall one
// round several times over.
func TestIndicatorsAreQuick(t *testing.T) {
	bars := fakeBars(3000, 60_000)
	list := allIndicators()
	const ticks = 200
	full, tick := time.Duration(math.MaxInt64), time.Duration(math.MaxInt64)
	for range 3 {
		ss := make([]series, len(list))
		t0 := time.Now()
		for i, ind := range list {
			k, _ := kindOf(ind.Kind)
			ss[i].update(k, ind.Params, "", bars, 1, pine.Env{}, "", nil)
		}
		full = min(full, time.Since(t0))
		t0 = time.Now()
		for range ticks {
			bars[len(bars)-1].C += 0.5
			for i, ind := range list {
				k, _ := kindOf(ind.Kind)
				ss[i].update(k, ind.Params, "", bars, 1, pine.Env{}, "", nil)
			}
		}
		tick = min(tick, time.Since(t0)/ticks)
	}
	t.Logf("3000 bars, %d indicators: all %v, a tick %v", len(list), full, tick)
	if full > slowdown*100*time.Millisecond || tick > slowdown*2*time.Millisecond {
		t.Fatalf("all %v, a tick %v", full, tick)
	}
}

func TestFixIndicators(t *testing.T) {
	list := fixIndicators([]indicator{
		{ID: 3, Kind: "ma", Params: []float64{-4}},
		{ID: 3, Kind: "macd", Params: []float64{5}, Colors: []hexColor{{R: 1, A: 255}}, Widths: []float64{9, 2}, Height: 7},
		{ID: 1, Kind: "nonsense"},
		{Kind: "boll", Params: []float64{20, math.NaN()}},
	})
	if len(list) != 3 {
		t.Fatalf("kept %+v", list)
	}
	ma, macd, boll := list[0], list[1], list[2]
	if ma.Params[0] != 1 || len(ma.Colors) != 1 || ma.Widths[0] != 1 || ma.Height != 0 {
		t.Fatalf("MA %+v", ma)
	}
	if macd.ID == ma.ID || boll.ID == ma.ID || boll.ID == macd.ID || boll.ID == 0 {
		t.Fatalf("IDs %d %d %d", ma.ID, macd.ID, boll.ID)
	}
	if len(macd.Params) != 3 || macd.Params[0] != 5 || macd.Params[1] != 26 || len(macd.Colors) != 3 || !macd.Colors[0].set() ||
		macd.Widths[0] != 1 || macd.Widths[1] != 2 || macd.Height != defaultPaneHeight {
		t.Fatalf("MACD %+v", macd)
	}
	if boll.Params[1] != 2 {
		t.Fatalf("BOLL %+v", boll)
	}
}

// RSI and KDJ keep 超买 / 超卖 as parameters; older files with only the
// length pick up the defaults, and the legend still lists the length alone.
func TestRSILevels(t *testing.T) {
	old := fixIndicators([]indicator{{ID: 1, Kind: "rsi", Params: []float64{14}}})
	if len(old) != 1 || old[0].Params[0] != 14 || old[0].Params[1] != 70 || old[0].Params[2] != 30 {
		t.Fatalf("old RSI: %+v", old[0].Params)
	}
	if got := old[0].levels(kindOfMust(t, "rsi")); len(got) != 2 || got[0] != 70 || got[1] != 30 {
		t.Fatalf("default levels %v", got)
	}
	ind := old[0]
	ind.Params[1], ind.Params[2] = 80, 20
	if got := ind.levels(kindOfMust(t, "rsi")); got[0] != 80 || got[1] != 20 {
		t.Fatalf("edited levels %v", got)
	}
	if ind.paramText() != "14" {
		t.Fatalf("legend %q", ind.paramText())
	}
	kdj := fixIndicators([]indicator{{ID: 2, Kind: "kdj", Params: []float64{9, 3, 3}}})[0]
	if kdj.Params[3] != 80 || kdj.Params[4] != 20 {
		t.Fatalf("old KDJ: %+v", kdj.Params)
	}
}

func kindOfMust(t *testing.T, key string) *indKind {
	t.Helper()
	k, ok := kindOf(key)
	if !ok {
		t.Fatalf("no kind %q", key)
	}
	return k
}

// Another MA comes as MA10 in another color, and so on.
func TestNewIndicatorTakesTheNextPreset(t *testing.T) {
	k, _ := kindOf("ma")
	var list []indicator
	for i := range 3 {
		list = append(list, newIndicator(k, int64(i+1), list))
	}
	if list[0].Params[0] != 5 || list[1].Params[0] != 10 || list[2].Params[0] != 20 || list[0].Colors[0] == list[1].Colors[0] {
		t.Fatalf("MAs %+v", list)
	}
	rsi, _ := kindOf("rsi")
	if r := newIndicator(rsi, 9, list); r.Params[0] != 14 || r.Height != defaultPaneHeight || r.Colors[0].set() {
		t.Fatalf("RSI %+v", r)
	}
}

// The list is kept in the settings file, for every market; a file from
// before it reads as it did.
func TestIndicatorsAreKept(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "old.json")
	os.WriteFile(old, []byte(`{"Symbol":"ETHUSDT","Interval":"4h","Drawings":{"ETHUSDT":[{"ID":4,"Kind":"hline","Pts":[{"T":1,"P":2}]}]}}`), 0o644)
	s := loadSettings(old)
	if len(s.Charts) != 1 || len(s.Charts[0].Indicators) != 0 || s.Charts[0].Symbol != "ETHUSDT" || len(s.Drawings["ETHUSDT"]) != 1 || s.Chart != defaultStyle() {
		t.Fatalf("old file: %+v", s)
	}
	s.Charts[0].Indicators = allIndicators()
	s.Charts[0].Indicators[1].Hidden = true
	file := filepath.Join(dir, "settings.json")
	if err := saveSettings(file, s); err != nil {
		t.Fatal(err)
	}
	back := loadSettings(file).Charts[0].Indicators
	if len(back) != len(indKinds) || !back[1].Hidden || back[0].Colors[0] != s.Charts[0].Indicators[0].Colors[0] {
		t.Fatalf("read back %+v", back)
	}
}

// MA, EMA, BOLL, MACD and RSI work out from the close or another source, as
// TradingView's; another source works everything out again.
func TestSources(t *testing.T) {
	b := []market.Bar{{O: 1, H: 4, L: 2, C: 3}, {T: 1, O: 2, H: 6, L: 2, C: 5}, {T: 2, O: 3, H: 8, L: 4, C: 7}}
	k, _ := kindOf("ma")
	for src, want := range map[string]float64{"": 5, "open": 2, "high": 6, "low": 8.0 / 3, "hl2": 13.0 / 3,
		"hlc3": 41.0 / 9, "ohlc4": 11.75 / 3} {
		var s series
		s.update(k, []float64{3}, src, b, 1, pine.Env{}, "", nil)
		if got := s.at(0, 2); math.Abs(got-want) > 1e-12 {
			t.Errorf("MA3 of %q: %v, want %v", src, got, want)
		}
	}
	var s series
	s.update(k, []float64{3}, "", b, 1, pine.Env{}, "", nil)
	s.update(k, []float64{3}, "high", b, 1, pine.Env{}, "", nil)
	if s.from != 0 || s.at(0, 2) != 6 {
		t.Fatalf("another source began at %d: %v", s.from, s.at(0, 2))
	}
	opens := []float64{44, 45, 43, 46, 47, 45, 48}
	bars := barsOfCloses(opens...)
	for i := range bars {
		bars[i].C = opens[len(opens)-1-i] // closes unlike the opens
	}
	rk, _ := kindOf("rsi")
	var r series
	r.update(rk, []float64{3}, "open", bars, 1, pine.Env{}, "", nil)
	same(t, "RSI of the opens", r.out[0], values(t, "rsi", barsOfCloses(opens...), 3)[0], 1e-12)
}

func TestFixSourceAndOffset(t *testing.T) {
	list := fixIndicators([]indicator{
		{ID: 1, Kind: "ma", Source: "hl2", Offset: 2.6},
		{ID: 2, Kind: "ema", Source: "volume", Offset: 1e6},
		{ID: 3, Kind: "kdj", Source: "high", Offset: 4},
		{ID: 4, Kind: "macd", Source: "low", Offset: 4},
	})
	if list[0].Source != "hl2" || list[0].Offset != 3 || list[1].Source != "" || list[1].Offset != maxOffset ||
		list[2].Source != "" || list[2].Offset != 0 || list[3].Source != "low" || list[3].Offset != 0 {
		t.Fatalf("fixed %+v", list)
	}
	if len(list[3].Downs) != 3 || list[3].downColor(&indKinds[3], 2) != mygostyle.Hex(barDown) {
		t.Fatalf("MACD's bars: %+v", list[3].Downs)
	}
}

// fakeLive is a liveKind whose data is a value per bar's time and a
// revision the test moves.
type fakeLive struct {
	r    int64
	vals map[int64]float64
}

func (f *fakeLive) rev(*application) int64 { return f.r }
func (f *fakeLive) fill(_ *application, bars []market.Bar, _ []float64, out [][]float64) {
	for i, b := range bars {
		if v, ok := f.vals[b.T]; ok {
			out[0][i] = v
		}
	}
}

// A live kind's values follow what has come, worked out again as its
// revision moves though the bars stay the same; with no app, NaN.
func TestLiveKindFollowsItsData(t *testing.T) {
	f := &fakeLive{r: 1, vals: map[int64]float64{}}
	k := &indKind{key: "live-test", plots: []plotDef{{}}, live: f}
	a := testApp()
	bars := fakeBars(5, 60_000)
	var s series
	s.update(k, nil, "", bars, 1, pine.Env{}, "", a)
	if !math.IsNaN(s.at(0, 4)) {
		t.Fatalf("nothing come yet, but %v", s.at(0, 4))
	}
	f.vals[bars[4].T] = 7
	s.update(k, nil, "", bars, 1, pine.Env{}, "", a)
	if !math.IsNaN(s.at(0, 4)) {
		t.Fatalf("the same revision worked out again: %v", s.at(0, 4))
	}
	f.r = 2
	s.update(k, nil, "", bars, 1, pine.Env{}, "", a)
	if s.at(0, 4) != 7 || !math.IsNaN(s.at(0, 3)) {
		t.Fatalf("after the revision: %v, %v", s.at(0, 4), s.at(0, 3))
	}
	var alert series
	alert.update(k, nil, "", bars, 1, pine.Env{}, "", nil)
	if !math.IsNaN(alert.at(0, 4)) {
		t.Fatalf("no app: %v", alert.at(0, 4))
	}
}

// TestDragPanesToReorder (#58): an indicator's pane, dragged by its legend
// row onto another pane, takes that pane's place, going down below it and
// up above it; the overlays keep their order and the file keeps the new one.
func TestDragPanesToReorder(t *testing.T) {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	for _, key := range []string{"ma", "rsi", "ema", "macd", "cci"} {
		k, _ := kindOf(key)
		a.addIndicator(k)
	}
	tt := newTester(a, true)
	tt.Frame()
	tt.Frame()
	order := func(pane bool) []string {
		var out []string
		for _, ind := range a.indicators {
			if k, _ := kindOf(ind.Kind); k.pane == pane {
				out = append(out, ind.Kind)
			}
		}
		return out
	}
	row := func(key string) ui.Rect {
		t.Helper()
		for _, ind := range a.indicators {
			if ind.Kind == key {
				k, _ := kindOf(key)
				if r, ok := tt.Find(strings.TrimSpace(k.short + " " + ind.paramText())); ok {
					return r
				}
			}
		}
		t.Fatalf("no legend row for %s", key)
		return ui.Rect{}
	}
	pane := func(key string) ui.Rect {
		_, panes := a.layout(a.boxH - timeH)
		for _, pn := range panes {
			if a.indicators[pn.idx].Kind == key {
				return ui.Rect{X: chartLeft(a), Y: chartTop(a) + pn.y, W: a.plotW, H: pn.h}
			}
		}
		t.Fatalf("no pane for %s", key)
		return ui.Rect{}
	}
	drag := func(from, onto string) {
		t.Helper()
		f, o := row(from), pane(onto)
		x0, y0 := f.X+10, f.Y+f.H/2
		x1, y1 := o.X+o.W/2, o.Y+o.H/2
		tt.MoveTo(testPoint(x0, y0))
		tt.Frame()
		tt.Press(testPoint(x0, y0), 0)
		for s := float32(0); s <= 1; s += 0.25 {
			tt.MoveTo(testPoint(x0+(x1-x0)*s, y0+(y1-y0)*s))
			tt.Frame()
		}
		shot(t, tt, "pane-drag-over")
		tt.Release(testPoint(x1, y1))
		tt.Frame()
		tt.Frame()
	}
	drag("rsi", "cci")
	if want := []string{"macd", "cci", "rsi"}; !slices.Equal(order(true), want) {
		t.Fatalf("RSI dragged down onto CCI: %v, want %v", order(true), want)
	}
	drag("rsi", "macd")
	if want := []string{"rsi", "macd", "cci"}; !slices.Equal(order(true), want) {
		t.Fatalf("RSI dragged up onto MACD: %v, want %v", order(true), want)
	}
	if want := []string{"ma", "ema"}; !slices.Equal(order(false), want) {
		t.Fatalf("the overlays moved: %v", order(false))
	}
	var kinds []string
	for _, ind := range loadSettings(a.file).Charts[0].Indicators {
		if k, _ := kindOf(ind.Kind); k.pane {
			kinds = append(kinds, ind.Kind)
		}
	}
	if !slices.Equal(kinds, order(true)) {
		t.Fatalf("saved %v, shown %v", kinds, order(true))
	}
}
