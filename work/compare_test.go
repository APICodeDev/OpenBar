package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"math"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

func TestProjectCompare(t *testing.T) {
	// 1. Aligned timestamps: exact % return and projected prices.
	base := []market.Bar{
		{T: 1000, C: 100},
		{T: 2000, C: 105},
		{T: 3000, C: 110},
		{T: 4000, C: 90},
		{T: 5000, C: 120},
	}
	comp := []market.Bar{
		{T: 1000, C: 50},
		{T: 2000, C: 55}, // anchor at from=1 -> refComp=55, refBase=105
		{T: 3000, C: 66}, // +20% -> proj = 105 * 1.2 = 126
		{T: 4000, C: 44}, // -20% -> proj = 105 * 0.8 = 84
		{T: 5000, C: 82.5},
	}
	proj, pct, refIdx, ok := projectCompare(base, comp, 1, 3, false)
	if !ok || refIdx != 1 {
		t.Fatalf("aligned: ok=%v refIdx=%d, want true, 1", ok, refIdx)
	}
	if len(proj) != len(base) || len(pct) != len(base) {
		t.Fatalf("lengths: proj=%d pct=%d, want %d", len(proj), len(pct), len(base))
	}
	wantPct := []float64{(50.0/55.0 - 1) * 100, 0, 20, -20, 50}
	wantProj := []float64{105 * (50.0 / 55.0), 105, 126, 84, 157.5}
	for i := range base {
		if math.Abs(pct[i]-wantPct[i]) > 1e-9 || math.Abs(proj[i]-wantProj[i]) > 1e-9 {
			t.Errorf("aligned bar %d: got pct=%.6f proj=%.6f, want pct=%.6f proj=%.6f", i, pct[i], proj[i], wantPct[i], wantProj[i])
		}
	}

	// 2. Offset timestamps (cross-asset cadence with carry-forward).
	offsetBase := []market.Bar{
		{T: 1000, C: 200},
		{T: 2000, C: 210},
		{T: 3000, C: 220},
		{T: 4000, C: 215},
	}
	offsetComp := []market.Bar{
		{T: 500, C: 10},  // matches T=1000 and T=2000 (carry-forward)
		{T: 2500, C: 12}, // matches T=3000 (+20%)
		{T: 3999, C: 9},  // matches T=4000 (-10%)
	}
	proj, pct, refIdx, ok = projectCompare(offsetBase, offsetComp, 0, 3, false)
	if !ok || refIdx != 0 {
		t.Fatalf("offset: ok=%v refIdx=%d, want true, 0", ok, refIdx)
	}
	wantOffsetPct := []float64{0, 0, 20, -10}
	wantOffsetProj := []float64{200, 200, 240, 180}
	for i := range offsetBase {
		if math.Abs(pct[i]-wantOffsetPct[i]) > 1e-9 || math.Abs(proj[i]-wantOffsetProj[i]) > 1e-9 {
			t.Errorf("offset bar %d: got pct=%.6f proj=%.6f, want pct=%.6f proj=%.6f", i, pct[i], proj[i], wantOffsetPct[i], wantOffsetProj[i])
		}
	}

	// 3. Mid-view listing start: leading bars before comp[0].T must be NaN,
	// anchor refIdx must be the first visible overlapping bar.
	// On linear/log scale (pctScale=false), projected values anchor at base[refIdx].C.
	lateComp := []market.Bar{
		{T: 3000, C: 40},
		{T: 4000, C: 50}, // +25%
		{T: 5000, C: 30}, // -25%
	}
	proj, pct, refIdx, ok = projectCompare(base, lateComp, 0, 4, false)
	if !ok || refIdx != 2 {
		t.Fatalf("late start linear: ok=%v refIdx=%d, want true, 2", ok, refIdx)
	}
	for _, i := range []int{0, 1} {
		if !math.IsNaN(proj[i]) || !math.IsNaN(pct[i]) {
			t.Errorf("late start bar %d: want NaN, got proj=%v pct=%v", i, proj[i], pct[i])
		}
	}
	if math.Abs(pct[2]-0) > 1e-9 || math.Abs(proj[2]-110) > 1e-9 {
		t.Errorf("late start anchor bar 2: got pct=%v proj=%v, want 0, 110", pct[2], proj[2])
	}
	if math.Abs(pct[3]-25) > 1e-9 || math.Abs(proj[3]-137.5) > 1e-9 {
		t.Errorf("late start bar 3: got pct=%v proj=%v, want 25, 137.5", pct[3], proj[3])
	}
	if math.Abs(pct[4]-(-25)) > 1e-9 || math.Abs(proj[4]-82.5) > 1e-9 {
		t.Errorf("late start bar 4: got pct=%v proj=%v, want -25, 82.5", pct[4], proj[4])
	}

	// 3b. Mid-view listing start on percent scale (pctScale=true): projected values
	// anchor at base[from].C so (projected[i]/base[from].C - 1)*100 equals pctVals[i]
	// to 1e-9, keeping the line and right-edge % tag aligned to the exact Y-axis gridline.
	projPct, pctVals, refIdx, ok := projectCompare(base, lateComp, 0, 4, true)
	if !ok || refIdx != 2 {
		t.Fatalf("late start percent: ok=%v refIdx=%d, want true, 2", ok, refIdx)
	}
	for _, i := range []int{0, 1} {
		if !math.IsNaN(projPct[i]) || !math.IsNaN(pctVals[i]) {
			t.Errorf("late start percent bar %d: want NaN, got proj=%v pct=%v", i, projPct[i], pctVals[i])
		}
	}
	for _, i := range []int{2, 3, 4} {
		axisPct := (projPct[i]/base[0].C - 1) * 100
		if math.Abs(axisPct-pctVals[i]) > 1e-9 {
			t.Errorf("late start percent bar %d: axis pct=%.12f != pctVals=%.12f (proj=%.6f base[from]=%.6f)",
				i, axisPct, pctVals[i], projPct[i], base[0].C)
		}
	}
	if math.Abs(projPct[2]-100) > 1e-9 || math.Abs(projPct[3]-125) > 1e-9 || math.Abs(projPct[4]-75) > 1e-9 {
		t.Errorf("late start percent projected = [%.4f, %.4f, %.4f], want [100, 125, 75]", projPct[2], projPct[3], projPct[4])
	}

	// 4. Empty / zero / out-of-range edge cases.
	if p, q, idx, ok := projectCompare(nil, comp, 0, 0, false); ok || idx != -1 || p != nil || q != nil {
		t.Fatalf("empty base: got ok=%v idx=%d", ok, idx)
	}
	if p, q, idx, ok := projectCompare(base, nil, 0, 4, false); ok || idx != -1 || len(p) != len(base) || !math.IsNaN(p[0]) || !math.IsNaN(q[0]) {
		t.Fatalf("empty comp: got ok=%v idx=%d len=%d", ok, idx, len(p))
	}
	if _, _, idx, ok := projectCompare(base, []market.Bar{{T: 9000, C: 10}}, 0, 4, false); ok || idx != -1 {
		t.Fatalf("future-only comp: got ok=%v idx=%d, want false, -1", ok, idx)
	}
	if _, _, idx, ok := projectCompare([]market.Bar{{T: 1000, C: 0}, {T: 2000, C: 0}}, comp, 0, 1, false); ok || idx != -1 {
		t.Fatalf("zero base closes: got ok=%v idx=%d, want false, -1", ok, idx)
	}
	if _, _, idx, ok := projectCompare(base, []market.Bar{{T: 1000, C: 0}}, 0, 4, false); ok || idx != -1 {
		t.Fatalf("zero comp closes: got ok=%v idx=%d, want false, -1", ok, idx)
	}

	// 5. compareRange widens range to cover projected highs/lows and skips hidden series.
	a := testApp()
	a.compares = []*compareSeries{
		{Symbol: "ETHUSDT", Color: hexColor(mygostyle.Hex(compareColors[0])), Bars: comp},
		{Symbol: "SOLUSDT", Color: hexColor(mygostyle.Hex(compareColors[1])), Hidden: true, Bars: []market.Bar{{T: 1000, C: 1}, {T: 3000, C: 100}}},
	}
	cmps := a.projectCompares(base, 1, 3, false)
	lo, hi := compareRange(cmps, 1, 3, 90, 110, false)
	if math.Abs(lo-84) > 1e-9 || math.Abs(hi-126) > 1e-9 {
		t.Fatalf("compareRange: got [%.2f, %.2f], want [84, 126]", lo, hi)
	}
	loLog, hiLog := compareRange(cmps, 1, 3, 90, 110, true)
	if math.Abs(loLog-84) > 1e-9 || math.Abs(hiLog-126) > 1e-9 {
		t.Fatalf("compareRange log: got [%.2f, %.2f], want [84, 126]", loLog, hiLog)
	}

	// 6. compareTags on percent scale places mid-view compare tag at the exact
	// Y pixel corresponding to its percentage return on the right Y-axis.
	a.compares = []*compareSeries{
		{Symbol: "NEWUSDT", Color: hexColor(mygostyle.Hex(compareColors[0])), Bars: lateComp},
	}
	pctCmps := a.projectCompares(base, 0, 4, true)
	loPct, hiPct := compareRange(pctCmps, 0, 4, 90, 120, false)
	if math.Abs(loPct-75) > 1e-9 || math.Abs(hiPct-125) > 1e-9 {
		t.Fatalf("compareRange percent mid-view: got [%.2f, %.2f], want [75, 125]", loPct, hiPct)
	}
	ax := axis{h: 400, top: 0.1, bottom: 0.1}
	sc := prices{lo: loPct, hi: hiPct}
	yFn := func(p float64) float32 { return sc.y(p, ax) }
	tags := compareTags(pctCmps, 0, 4, yFn, func(p float64) string { return pctText((p/base[0].C-1)*100, 2) }, true, 0, 400)
	if len(tags) != 1 || tags[0].text != "-25.00%" {
		t.Fatalf("compareTags mid-view percent: got %+v, want single tag -25.00%%", tags)
	}
	wantY := yFn(base[0].C * (1 + (-25.0)/100))
	if math.Abs(float64(tags[0].y-wantY)) > 1e-5 {
		t.Fatalf("compareTags y=%.6f != exact -25%% gridline y=%.6f", tags[0].y, wantY)
	}
}

// compareTransport serves synthetic Binance klines JSON for comparison symbols
// and fails fast on any other request so tests stay completely offline.
type compareTransport struct {
	bars map[string][]market.Bar
}

func (ct compareTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	u := r.URL
	if strings.Contains(u.Path, "/api/v3/klines") && u.Query().Get("interval") == "1h" {
		sym := u.Query().Get("symbol")
		bs, ok := ct.bars[sym]
		if !ok {
			return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader("not found")), Header: http.Header{}, Request: r}, nil
		}
		rows := make([][]any, len(bs))
		for i, b := range bs {
			rows[i] = []any{
				b.T,
				strconv.FormatFloat(b.O, 'f', 4, 64),
				strconv.FormatFloat(b.H, 'f', 4, 64),
				strconv.FormatFloat(b.L, 'f', 4, 64),
				strconv.FormatFloat(b.C, 'f', 4, 64),
				strconv.FormatFloat(b.V, 'f', 2, 64),
			}
		}
		data, _ := json.Marshal(rows)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(data))), Header: http.Header{}, Request: r}, nil
	}
	return nil, fmt.Errorf("offline test blocked request %s", u.String())
}

// synthCompareBars generates deterministic bars aligned with base timestamps
// with a controlled drift and wave so compare lines clearly diverge on screen.
func synthCompareBars(base []market.Bar, startPrice, driftPerBar, amp, freq float64) []market.Bar {
	out := make([]market.Bar, len(base))
	for i, b := range base {
		rel := float64(i - max(len(base)-120, 0))
		mult := math.Max(0.2, 1+rel*driftPerBar+amp*math.Sin(rel*freq))
		c := startPrice * mult
		out[i] = market.Bar{T: b.T, O: c * 0.998, H: c * 1.005, L: c * 0.995, C: c, V: 500}
	}
	return out
}

// countPlotColor counts pixels matching want on the chart plot while excluding
// the top-left legend overlay (whose BTC icon and legend dots are colored too).
func countPlotColor(img *image.RGBA, a *application, want mygostyle.Color) int {
	x0 := int(chartLeft(a)) + 2
	x1 := int(chartLeft(a)+a.plotW) - 2
	y0 := int(chartTop(a)) + 2
	y1 := int(chartTop(a)+a.plotH) - 2
	legRight := int(chartLeft(a)+a.legendBox.X+a.legendBox.W) + 6
	legBot := int(chartTop(a)+a.legendBox.Y+a.legendBox.H) + 6
	n := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if x <= legRight && y <= legBot {
				continue
			}
			if near8(img.RGBAAt(x, y), want, 55) {
				n++
			}
		}
	}
	return n
}

func TestCompareOverlayUI(t *testing.T) {
	a := savedApp(t)
	a.set.DrawTools = false
	a.all = append(slices.Clone(a.all),
		market.Ticker{Symbol: "ETHUSDT", Open: 3200, Last: 3420, QuoteVolume: 9e8},
		market.Ticker{Symbol: "SOLUSDT", Open: 180, Last: 168, QuoteVolume: 4e8},
	)
	a.searchGen++
	// Keep non-compare background tasks completely offline and instant.
	a.us.list = []market.Instrument{}
	a.icons.urls = map[string]string{}
	a.icons.asked = true
	a.quotes["ETHUSDT"] = market.Ticker{Symbol: "ETHUSDT", Open: 3200, Last: 3420, QuoteVolume: 9e8}
	a.quotes["SOLUSDT"] = market.Ticker{Symbol: "SOLUSDT", Open: 180, Last: 168, QuoteVolume: 4e8}

	ethBars := synthCompareBars(a.bars, 3200, 0.0014, 0.032, 0.14)
	solBars := synthCompareBars(a.bars, 180, -0.0009, 0.045, 0.19)
	pepeBars := synthCompareBars(a.bars, 0.00001, 0.0004, 0.02, 0.1)
	client := &http.Client{Transport: compareTransport{bars: map[string][]market.Bar{
		"ETHUSDT":  ethBars,
		"SOLUSDT":  solBars,
		"PEPEUSDT": pepeBars,
	}}}
	a.bin.HTTP, a.yahoo.HTTP, a.east.HTTP = client, client, client
	posts := make(chan func(), 64)
	a.post = func(fn func()) {
		select {
		case posts <- fn:
		default:
		}
	}
	var wg sync.WaitGroup
	a.spawn = func(f func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			f()
		}()
	}
	t.Cleanup(func() {
		a.shutdown()
		wg.Wait()
	})
	waitCompare := func(sym string) {
		t.Helper()
		deadline := time.After(2 * time.Second)
		for {
			if i := slices.IndexFunc(a.compares, func(cs *compareSeries) bool { return cs.Symbol == sym }); i >= 0 && !a.compares[i].Loading {
				return
			}
			select {
			case fn := <-posts:
				fn()
			case <-deadline:
				t.Fatalf("timed out waiting for compare %s to load", sym)
			}
		}
	}

	tt := newTester(a, true)

	// 1. Click top-bar "对比" button -> Compare dialog opens.
	click(t, tt, "对比")
	if !a.symSearch || !a.symSearchCompare || !tt.HasText("对比品种") {
		t.Fatalf("after clicking 对比: symSearch=%v compare=%v texts=%v", a.symSearch, a.symSearchCompare, tt.Texts())
	}

	// 2. Search "ETH" and pick ETHUSDT (Enter picks first result in Compare mode).
	tt.Type("ETH")
	tt.Frame()
	tt.Frame()
	if !tt.HasText("ETH/USDT") {
		t.Fatalf("compare search for ETH lacks ETH/USDT: %v", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	waitCompare("ETHUSDT")
	tt.Frame()
	tt.Frame()

	if a.symSearch || a.symSearchCompare {
		t.Fatalf("compare dialog stayed open after picking ETH: symSearch=%v compare=%v", a.symSearch, a.symSearchCompare)
	}
	if a.symbol != "BTCUSDT" {
		t.Fatalf("picking compare changed main symbol to %q, want BTCUSDT", a.symbol)
	}
	if a.set.Chart.Scale != "percent" {
		t.Fatalf("scale = %q after first compare, want percent", a.set.Chart.Scale)
	}
	if len(a.compares) != 1 || a.compares[0].Symbol != "ETHUSDT" || len(a.compares[0].Bars) != len(ethBars) {
		t.Fatalf("compares after adding ETH: %+v", a.compares)
	}

	// 3. Verify orange #ff9800 line renders on canvas and legend shows ETH/USDT with exact signed % return.
	orange := mygostyle.Hex("#ff9800")
	orangePx := countPlotColor(tt.Image(), a, orange)
	if orangePx < 100 {
		t.Fatalf("expected orange ETH compare line on plot, found only %d pixels", orangePx)
	}
	from, to, ok := a.visibleSpan()
	if !ok {
		t.Fatal("visibleSpan failed")
	}
	_, ethPct, _, ok := projectCompare(a.bars, ethBars, from, to, true)
	if !ok {
		t.Fatal("projectCompare ETH failed")
	}
	wantEthPct := pctText(ethPct[to], 2)
	if !tt.HasText("ETH/USDT") || !tt.HasText(wantEthPct) {
		t.Fatalf("legend lacks ETH/USDT or %q; texts=%v", wantEthPct, tt.Texts())
	}
	if _, ok := tt.Find("对比 ETH/USDT"); !ok {
		t.Fatal("missing compare legend row 对比 ETH/USDT")
	}

	// 4. Add SOLUSDT via chart right-click context menu "对比品种…",
	// and also verify clicking a search result row (PEPE/USDT) directly.
	tt.RightClickAt(testPoint(chartLeft(a)+320, chartTop(a)+260))
	if !slices.Contains(tt.Menu(), "对比品种…") {
		t.Fatalf("chart context menu lacks 对比品种…: %v", tt.Menu())
	}
	if err := tt.ChooseMenuItem("对比品种…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if !a.symSearch || !a.symSearchCompare {
		t.Fatalf("context menu 对比品种… did not open compare dialog")
	}
	if _, ok := tt.Find("移除对比 ETH/USDT"); !ok {
		t.Fatal("compare dialog lacks active pill remove button for ETH/USDT")
	}
	tt.Type("SOL")
	tt.Frame()
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	waitCompare("SOLUSDT")
	tt.Frame()
	tt.Frame()

	if len(a.compares) != 2 || a.compares[1].Symbol != "SOLUSDT" {
		t.Fatalf("compares after adding SOL: %+v", a.compares)
	}
	purple := mygostyle.Hex("#ab47bc")
	if purplePx := countPlotColor(tt.Image(), a, purple); purplePx < 100 {
		t.Fatalf("expected purple SOL compare line on plot, found only %d pixels", purplePx)
	}

	// Move pointer off chart and capture clean dark-mode BTC vs ETH + SOL screenshot.
	tt.MoveTo(testPoint(1319, 819))
	tt.Frame()
	tt.Frame()
	shot(t, tt, "compare-btc-eth-sol-dark")

	// Also verify clicking a result row directly in Compare search adds it, then remove via pill ×.
	click(t, tt, "对比")
	shot(t, tt, "compare-dialog-dark")
	tt.Type("PEPE")
	tt.Frame()
	tt.Frame()
	click(t, tt, "PEPE/USDT")
	waitCompare("PEPEUSDT")
	tt.Frame()
	if a.symbol != "BTCUSDT" || len(a.compares) != 3 || a.compares[2].Symbol != "PEPEUSDT" {
		t.Fatalf("clicking PEPE/USDT in compare search: main=%s compares=%+v", a.symbol, a.compares)
	}
	click(t, tt, "对比")
	click(t, tt, "移除对比 PEPE/USDT")
	if len(a.compares) != 2 {
		t.Fatalf("removing PEPE via pill × left %d compares", len(a.compares))
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()

	// 5. Verify settings.json persistence and reload into a new application.
	saved := loadSettings(a.file)
	if len(saved.Charts) == 0 || len(saved.Charts[0].Compares) != 2 {
		t.Fatalf("persisted compares = %+v, want 2 entries", saved.Charts)
	}
	if saved.Charts[0].Compares[0].Symbol != "ETHUSDT" || saved.Charts[0].Compares[1].Symbol != "SOLUSDT" {
		t.Fatalf("persisted symbols = %+v", saved.Charts[0].Compares)
	}
	reloaded := newApplication(saved, a.file, a.bin, func(f func()) { f() })
	if len(reloaded.compares) != 2 || reloaded.compares[0].Symbol != "ETHUSDT" || reloaded.compares[1].Symbol != "SOLUSDT" {
		t.Fatalf("reloaded compares = %+v", reloaded.compares)
	}

	// 6. Hover ETH compare legend row, toggle eye to hide -> orange pixels disappear.
	hoverRow(t, tt, "对比 ETH/USDT")
	click(t, tt, "隐藏对比")
	if !a.compares[0].Hidden {
		t.Fatal("eye toggle did not hide ETH compare")
	}
	tt.MoveTo(testPoint(1319, 819))
	tt.Frame()
	tt.Frame()
	if hiddenPx := countPlotColor(tt.Image(), a, orange); hiddenPx != 0 {
		t.Fatalf("hidden ETH compare still drew %d orange pixels on plot", hiddenPx)
	}
	if !loadSettings(a.file).Charts[0].Compares[0].Hidden {
		t.Fatal("hidden compare state did not persist to settings.json")
	}

	// Show again via "显示对比".
	click(t, tt, "显示对比")
	if a.compares[0].Hidden {
		t.Fatal("显示对比 did not unhide ETH compare")
	}
	if restoredPx := countPlotColor(tt.Image(), a, orange); restoredPx < 100 {
		t.Fatalf("restored ETH compare drew only %d orange pixels", restoredPx)
	}

	// 7. English mode: chart, compare legend, context menu, and compare dialog have zero Chinese.
	lang.Set("en")
	a.publishUI()
	t.Cleanup(func() { lang.Set("") })
	tt.Frame()
	tt.Frame()
	checkEnglish := func(where string, texts []string) {
		t.Helper()
		for _, s := range texts {
			if han(s) {
				t.Errorf("%s contains Chinese in English mode: %q", where, s)
			}
		}
	}
	checkEnglish("compare chart", tt.Texts())
	tt.RightClickAt(testPoint(chartLeft(a)+320, chartTop(a)+260))
	checkEnglish("compare chart menu", tt.Menu())
	tt.CloseMenu()
	click(t, tt, "Compare")
	if !tt.HasText("Compare symbol") {
		t.Fatalf("English compare dialog lacks 'Compare symbol': %v", tt.Texts())
	}
	checkEnglish("compare dialog", tt.Texts())
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	lang.Set("")
	a.publishUI()
	tt.Frame()
	tt.Frame()

	// 8. Remove ETH via hover trash button on legend row -> deleted & persisted.
	hoverRow(t, tt, "对比 ETH/USDT")
	click(t, tt, "移除对比")
	if len(a.compares) != 1 || a.compares[0].Symbol != "SOLUSDT" {
		t.Fatalf("after removing ETH: compares = %+v", a.compares)
	}
	if got := loadSettings(a.file).Charts[0].Compares; len(got) != 1 || got[0].Symbol != "SOLUSDT" {
		t.Fatalf("persisted compares after remove = %+v", got)
	}
}

// The percent scale a comparison switched on goes back to prices when the
// last comparison is taken off after a restart too.
func TestCompareAutoScaleAcrossRestart(t *testing.T) {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	a.addCompare("ETHUSDT")
	if a.set.Chart.Scale != "percent" {
		t.Fatalf("a comparison left the scale %q", a.set.Chart.Scale)
	}
	b := testAppFrom(loadSettings(a.file))
	b.removeCompare("ETHUSDT")
	if b.set.Chart.Scale != "" {
		t.Fatalf("after a restart, taking the comparison off left the scale %q", b.set.Chart.Scale)
	}
}

func TestCompareAutoRestoreScale(t *testing.T) {
	// 1. Auto-switch "" -> "percent" on addCompare and restore "" when the last compare is removed.
	a := testApp()
	a.set.Chart.Scale = ""
	a.scale = prices{manual: true, lo: 10, hi: 20}

	a.addCompare("ETHUSDT")
	if a.set.Chart.Scale != "percent" || !a.compareAutoPct {
		t.Fatalf("after first addCompare: scale=%q autoPct=%v, want percent, true", a.set.Chart.Scale, a.compareAutoPct)
	}
	a.addCompare("SOLUSDT")
	if a.set.Chart.Scale != "percent" || !a.compareAutoPct {
		t.Fatalf("after second addCompare: scale=%q autoPct=%v, want percent, true", a.set.Chart.Scale, a.compareAutoPct)
	}

	a.removeCompare("ETHUSDT")
	if a.set.Chart.Scale != "percent" || !a.compareAutoPct {
		t.Fatalf("removing one of two compares should keep percent scale: scale=%q autoPct=%v", a.set.Chart.Scale, a.compareAutoPct)
	}
	a.scale = prices{manual: true, lo: 100, hi: 200}
	a.removeCompare("SOLUSDT")
	if a.set.Chart.Scale != "" || a.compareAutoPct || a.scale.manual {
		t.Fatalf("removing last compare should restore linear scale and reset manual scale: scale=%q autoPct=%v manual=%v",
			a.set.Chart.Scale, a.compareAutoPct, a.scale.manual)
	}

	// 2. Do NOT restore if scale was already "percent" before addCompare.
	b := testApp()
	b.set.Chart.Scale = "percent"
	b.addCompare("ETHUSDT")
	if b.compareAutoPct {
		t.Fatal("compareAutoPct should remain false when scale was already percent")
	}
	b.removeCompare("ETHUSDT")
	if b.set.Chart.Scale != "percent" {
		t.Fatalf("scale = %q after removeCompare, want percent preserved", b.set.Chart.Scale)
	}

	// 3. Do NOT restore if scale was "log" before addCompare.
	c := testApp()
	c.set.Chart.Scale = "log"
	c.addCompare("ETHUSDT")
	if c.set.Chart.Scale != "log" || c.compareAutoPct {
		t.Fatalf("log scale should stay log on addCompare: scale=%q autoPct=%v", c.set.Chart.Scale, c.compareAutoPct)
	}
	c.removeCompare("ETHUSDT")
	if c.set.Chart.Scale != "log" {
		t.Fatalf("log scale = %q after removeCompare, want log", c.set.Chart.Scale)
	}

	// 4. Do NOT restore if user manually toggles scale via UI button or context menu.
	d := savedApp(t)
	d.set.Chart.Scale = ""
	d.set.Chart.Buttons = "always"
	tt := newTester(d, true)
	d.addCompare("ETHUSDT")
	tt.Frame()
	if d.set.Chart.Scale != "percent" || !d.compareAutoPct {
		t.Fatalf("setup: scale=%q autoPct=%v", d.set.Chart.Scale, d.compareAutoPct)
	}
	// Click "对数" scale button -> clears compareAutoPct.
	click(t, tt, "对数")
	if d.set.Chart.Scale != "log" || d.compareAutoPct {
		t.Fatalf("after clicking 对数: scale=%q autoPct=%v, want log, false", d.set.Chart.Scale, d.compareAutoPct)
	}
	// Switch manually back to percent via right-click menu -> compareAutoPct stays false.
	tt.RightClickAt(testPoint(chartLeft(d)+200, chartTop(d)+200))
	if err := tt.ChooseMenuItem("百分比坐标"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if d.set.Chart.Scale != "percent" || d.compareAutoPct {
		t.Fatalf("after manual percent choice: scale=%q autoPct=%v", d.set.Chart.Scale, d.compareAutoPct)
	}
	d.removeCompare("ETHUSDT")
	if d.set.Chart.Scale != "percent" {
		t.Fatalf("manual percent scale was unexpectedly reverted to %q on removeCompare", d.set.Chart.Scale)
	}

	// 5. Settings dialog cancel preserves compareAutoPct; confirming a scale change clears it.
	e := savedApp(t)
	e.set.Chart.Scale = ""
	e.addCompare("ETHUSDT")
	e.openSettings()
	e.set.Chart.Scale = "log"
	e.closeSettings(false)
	if e.set.Chart.Scale != "percent" || !e.compareAutoPct {
		t.Fatalf("canceling settings should preserve scale & compareAutoPct: scale=%q autoPct=%v", e.set.Chart.Scale, e.compareAutoPct)
	}
	e.openSettings()
	e.set.Chart.Scale = "log"
	e.closeSettings(true)
	if e.set.Chart.Scale != "log" || e.compareAutoPct {
		t.Fatalf("confirming settings scale change should clear compareAutoPct: scale=%q autoPct=%v", e.set.Chart.Scale, e.compareAutoPct)
	}
}

type mockCompareFeed struct {
	market.Feed
	mu           sync.Mutex
	klinesFn     func(ctx context.Context, sym, iv string, end int64, limit int) ([]market.Bar, error)
	streamCh     chan market.Bar
	streamStart  chan struct{}
	streamExited chan struct{}
	klinesEnds   []int64
}

func (m *mockCompareFeed) Klines(ctx context.Context, sym, iv string, end int64, limit int) ([]market.Bar, error) {
	m.mu.Lock()
	m.klinesEnds = append(m.klinesEnds, end)
	fn := m.klinesFn
	m.mu.Unlock()
	return fn(ctx, sym, iv, end, limit)
}

func (m *mockCompareFeed) Stream(ctx context.Context, _, _ string, fn func(market.Bar, bool, int64)) error {
	if m.streamStart != nil {
		select {
		case m.streamStart <- struct{}{}:
		default:
		}
	}
	defer func() {
		if m.streamExited != nil {
			select {
			case m.streamExited <- struct{}{}:
			default:
			}
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case bar, ok := <-m.streamCh:
			if !ok {
				return errors.New("stream closed")
			}
			fn(bar, false, bar.T)
		}
	}
}

func TestCompareLiveStreamAndBackfill(t *testing.T) {
	const ivMs = int64(3_600_000)
	baseT := int64(1_700_000_000_000)
	makeSeries := func(startIdx, count int, price float64) []market.Bar {
		out := make([]market.Bar, count)
		for i := range count {
			c := price + float64(startIdx+i)
			out[i] = market.Bar{T: baseT + int64(startIdx+i)*ivMs, O: c, H: c + 1, L: c - 1, C: c, V: 100}
		}
		return out
	}

	// Primary chart already has 1200 bars [0..1199]; compare initial fetch returns
	// 1000 bars [200..1199] (so AtStart=false and a.bars[0].T < cs.Bars[0].T).
	primaryBars := makeSeries(0, 1200, 50000)
	initialComp := makeSeries(200, 1000, 3000)
	olderComp := makeSeries(0, 200, 3000) // < 1000 bars -> sets AtStart=true

	feed := &mockCompareFeed{
		streamCh:     make(chan market.Bar, 8),
		streamStart:  make(chan struct{}, 4),
		streamExited: make(chan struct{}, 4),
	}
	failOlderOnce := true
	feed.klinesFn = func(_ context.Context, _ string, _ string, end int64, _ int) ([]market.Bar, error) {
		if end == 0 {
			return slices.Clone(initialComp), nil
		}
		feed.mu.Lock()
		fail := failOlderOnce
		failOlderOnce = false
		feed.mu.Unlock()
		if fail {
			return nil, errors.New("temporary backfill error")
		}
		return slices.Clone(olderComp), nil
	}

	posts := make(chan func(), 64)
	a := testApp()
	a.bars = primaryBars
	a.infos["ETHUSDT"] = market.Symbol{Name: "ETHUSDT", Base: "ETH", Quote: "USDT", Tick: 0.01}
	a.compareFeed = func(string) market.Feed { return feed }
	a.post = func(fn func()) { posts <- fn }

	var wg sync.WaitGroup
	a.spawn = func(fn func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fn()
		}()
	}
	drainUntil := func(cond func() bool, desc string) {
		t.Helper()
		deadline := time.After(2 * time.Second)
		for !cond() {
			select {
			case fn := <-posts:
				fn()
			case <-deadline:
				t.Fatalf("timed out waiting for %s", desc)
			}
		}
	}

	// 1. Add compare -> initial Klines populates 1000 bars (AtStart=false) and starts Stream.
	a.addCompare("ETHUSDT")
	cs := a.compares[0]
	drainUntil(func() bool { return !cs.Loading && len(cs.Bars) == 1000 }, "initial compare load")
	if cs.AtStart {
		t.Fatal("cs.AtStart = true after 1000-bar page, want false")
	}
	select {
	case <-feed.streamStart:
	case <-time.After(2 * time.Second):
		t.Fatal("compare live stream did not start")
	}

	// 2. Live stream updates existing bar in place and appends new bar via merge.
	lastBar := initialComp[len(initialComp)-1]
	updated := lastBar
	updated.C = 4321.5
	feed.streamCh <- updated
	drainUntil(func() bool { return cs.Bars[len(cs.Bars)-1].C == 4321.5 }, "in-place live tick")
	if len(cs.Bars) != 1000 {
		t.Fatalf("in-place tick changed bar count to %d, want 1000", len(cs.Bars))
	}

	nextBar := market.Bar{T: lastBar.T + ivMs, O: 4321.5, H: 4400, L: 4300, C: 4399.25, V: 250}
	feed.streamCh <- nextBar
	drainUntil(func() bool { return len(cs.Bars) == 1001 && cs.Bars[1000].C == 4399.25 }, "appended live bar")

	// 3. loadOlder() triggers loadOlderCompares() when a.bars[0].T < cs.Bars[0].T.
	// First backfill returns error -> sets OlderFailed and suppresses immediate retry.
	a.loadOlder()
	if !cs.Older {
		t.Fatal("loadOlder did not start compare backfill")
	}
	drainUntil(func() bool { return !cs.Older && !cs.OlderFailed.IsZero() }, "backfill error backoff")
	a.loadOlder()
	if cs.Older {
		t.Fatal("loadOlder retried compare backfill before 15s OlderFailed cooldown")
	}

	// Expire cooldown -> second backfill succeeds, prepends [0..199], preserves live bar 1200, and sets AtStart=true.
	cs.OlderFailed = time.Now().Add(-16 * time.Second)
	a.loadOlder()
	drainUntil(func() bool { return !cs.Older && len(cs.Bars) == 1201 }, "backfill prepend")
	if !cs.AtStart {
		t.Fatal("cs.AtStart = false after <1000-bar backfill page, want true")
	}
	if cs.Bars[0].T != olderComp[0].T || cs.Bars[1200].C != 4399.25 {
		t.Fatalf("backfilled range mismatch: firstT=%d (want %d), lastC=%v (want 4399.25)",
			cs.Bars[0].T, olderComp[0].T, cs.Bars[1200].C)
	}
	// Further loadOlder() calls should not trigger another backfill once AtStart=true.
	feed.mu.Lock()
	callsBefore := len(feed.klinesEnds)
	feed.mu.Unlock()
	a.loadOlder()
	if cs.Older {
		t.Fatal("loadOlder started backfill after AtStart=true")
	}
	feed.mu.Lock()
	if len(feed.klinesEnds) != callsBefore || feed.klinesEnds[1] != initialComp[0].T-1 {
		t.Fatalf("unexpected klines end times: %v", feed.klinesEnds)
	}
	feed.mu.Unlock()

	// 4. Stale tick queued before removeCompare must be safely dropped, and stream goroutine must exit cleanly.
	staleBar := market.Bar{T: nextBar.T + ivMs, C: 9999}
	feed.streamCh <- staleBar
	// Wait until the stale post closure is queued before removing compare.
	var stalePost func()
	select {
	case stalePost = <-posts:
	case <-time.After(2 * time.Second):
		t.Fatal("did not receive queued stream post")
	}
	a.removeCompare("ETHUSDT")
	// Running the stale closure after removeCompare must not mutate cs.Bars.
	stalePost()
	if len(cs.Bars) != 1201 {
		t.Fatalf("stale tick mutated removed compareSeries: len=%d, want 1201", len(cs.Bars))
	}
	select {
	case <-feed.streamExited:
	case <-time.After(2 * time.Second):
		t.Fatal("removeCompare did not stop compare stream goroutine")
	}

	// 5. stopCompares / shutdown cancels active streams cleanly.
	a.addCompare("ETHUSDT")
	cs2 := a.compares[0]
	drainUntil(func() bool { return !cs2.Loading && len(cs2.Bars) == 1000 }, "second compare load")
	select {
	case <-feed.streamStart:
	case <-time.After(2 * time.Second):
		t.Fatal("second compare stream did not start")
	}
	a.shutdown()
	select {
	case <-feed.streamExited:
	case <-time.After(2 * time.Second):
		t.Fatal("shutdown did not stop compare stream goroutine")
	}
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("compare background goroutines leaked after shutdown")
	}
}

func TestCompareMultiPaneAutoPercentHandoff(t *testing.T) {
	a := testApp()
	a.set.Layout = "2v"
	c1 := newCell(a.cells[0].saved(), a.set.Chart)
	c1.symbol = "BTCUSDT"
	c1.bars = a.bars
	a.cells = append(a.cells, c1)
	a.set.Chart.Scale = ""
	a.spawn = func(func()) {}

	// Pane 0 adds a compare -> switches global scale "" -> "percent".
	a.setActive(0)
	a.addCompare("ETHUSDT")
	if a.set.Chart.Scale != "percent" || !a.cells[0].compareAutoPct {
		t.Fatalf("pane 0 add: scale=%q autoPct=%v", a.set.Chart.Scale, a.cells[0].compareAutoPct)
	}

	// Pane 1 also adds a compare while global scale is already "percent".
	a.setActive(1)
	a.addCompare("SOLUSDT")

	// Removing pane 0's compare must keep percent scale because pane 1 still has SOLUSDT.
	a.setActive(0)
	a.removeCompare("ETHUSDT")
	if a.set.Chart.Scale != "percent" {
		t.Fatalf("scale reverted to %q while pane 1 still has a compare", a.set.Chart.Scale)
	}
	if !a.cells[1].compareAutoPct {
		t.Fatal("autoPct ownership was not handed off to pane 1")
	}

	// Removing pane 1's last compare restores linear scale.
	a.setActive(1)
	a.removeCompare("SOLUSDT")
	if a.set.Chart.Scale != "" {
		t.Fatalf("scale = %q after removing last compare across all panes, want linear \"\"", a.set.Chart.Scale)
	}
}
