package main

import (
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
)

// countPixels is how many pixels of r f takes.
func countPixels(img *image.RGBA, r ui.Rect, f func(color.RGBA) bool) (n int) {
	for y := int(r.Y); y < int(r.Y+r.H); y++ {
		for x := int(r.X); x < int(r.X+r.W); x++ {
			if f(img.RGBAAt(x, y)) {
				n++
			}
		}
	}
	return n
}

func iabs(v int) int { return max(v, -v) }

// green and red are pixels of the bars' own colors, at any alpha on white;
// not the lines' blues and oranges.
func green(c color.RGBA) bool {
	r, g, b := int(c.R), int(c.G), int(c.B)
	return g-r > 25 && b-r > 20 && iabs(g-b) < 40
}

func red(c color.RGBA) bool {
	r, g, b := int(c.R), int(c.G), int(c.B)
	return r-g > 25 && r-b > 25 && iabs(g-b) < 30
}

func near8(c color.RGBA, want mygostyle.Color, tol int) bool {
	return iabs(int(c.R)-int(want.R))+iabs(int(c.G)-int(want.G))+iabs(int(c.B)-int(want.B)) < tol
}

// White rising candles and black falling ones on white, as one may set
// them: MACD's and VOL's bars keep colors of their own, and the volume under
// the candles gives way where the candles' color would be lost.
func TestBarsShowWhateverTheCandles(t *testing.T) {
	a := withIndicators("macd", "vol")
	st := &a.set.Chart
	st.Up, st.Down, st.BorderUp, st.Background = hexColor(mygostyle.Hex("#ffffff")), hexColor(mygostyle.Hex("#000000")), hexColor(mygostyle.Hex("#000000")), hexColor(mygostyle.Hex("#ffffff"))
	tt := newTester(a, false)
	img := tt.Image()
	_, panes := a.layout(a.boxH - timeH)
	for i, pn := range panes {
		r := ui.Rect{X: chartLeft(a), Y: chartTop(a) + pn.y + 24, W: a.plotW, H: pn.h - 26}
		if g, rd := countPixels(img, r, green), countPixels(img, r, red); g < 100 || rd < 100 {
			t.Errorf("%s: %d green pixels, %d red", a.indicators[pn.idx].Kind, g, rd)
		}
		_ = i
	}
	vol := ui.Rect{X: chartLeft(a), Y: chartTop(a) + a.plotH*0.84, W: a.plotW, H: a.plotH * 0.15}
	if g := countPixels(img, vol, green); g < 100 {
		t.Errorf("the rising volume under the candles shows %d green pixels", g)
	}
}

// MACD's bars go behind its lines: DIF runs on through every column.
func TestPaneLinesOverTheirBars(t *testing.T) {
	a := withIndicators("macd")
	macd := &a.indicators[0]
	macd.Colors[1] = hexColor{R: 1} // DEA unseen, so as not to cross DIF
	macd.Widths[0] = 2
	tt := newTester(a, true)
	img := tt.Image()
	_, panes := a.layout(a.boxH - timeH)
	top, bottom := int(chartTop(a)+panes[0].y)+1, int(chartTop(a)+panes[0].y+panes[0].h)-1
	n := len(a.bars)
	right := int(chartLeft(a) + a.view.x(n-1, a.plotW, n))
	dif := mygostyle.Hex("#2962ff")
	var missing []int
	for x := int(chartLeft(a)) + 300; x < right; x++ { // right of the legend, which is DIF's color too
		found := false
		for y := top; y < bottom && !found; y++ {
			found = near8(img.RGBAAt(x, y), dif, 60)
		}
		if !found {
			missing = append(missing, x)
		}
	}
	if len(missing) > 0 {
		t.Fatalf("DIF is cut in %d columns, as at x=%v", len(missing), missing[:min(len(missing), 8)])
	}
}

// Zoomed out on a high-DPI screen under many lines, a pane's lines still
// show: drawn whole, each line's mask took a shelf of MyGo's atlas, and the
// lines drawn last, StochRSI's, were left out (issue #3).
func TestLinesShowInACrowdedChart(t *testing.T) {
	var keys []string
	for range 10 {
		keys = append(keys, "ma")
	}
	a := withIndicators(append(keys, "stochrsi")...)
	for i := range 10 {
		a.indicators[i].Params[0] = float64(3 + 7*i)
	}
	a.bars = fakeBars(3000, 3_600_000)
	tt := newTester(a, false)
	const sc = 2
	tt.SetScale(sc)
	a.view.spacing, a.view.offset = 2, 0
	tt.Frame()
	tt.Frame()
	img := tt.Image()
	_, panes := a.layout(a.boxH - timeH)
	pn := panes[len(panes)-1]
	top, bottom := int((chartTop(a)+pn.y)*sc)+2, int((chartTop(a)+pn.y+pn.h)*sc)-2
	for j, c := range []string{"#2962ff", "#ff6d00"} { // K and D
		var missing int
		for x := int((chartLeft(a) + 320) * sc); x < int((chartLeft(a)+a.plotW-10)*sc); x++ {
			found := false
			for y := top; y < bottom && !found; y++ {
				found = near8(img.RGBAAt(x, y), mygostyle.Hex(c), 60)
			}
			if !found {
				missing++
			}
		}
		if missing > 120 { // K hides behind D here and there
			t.Errorf("plot %d of StochRSI is missing from %d columns", j, missing)
		}
	}
}

// A fill drawn in pieces shows no seam where they meet: in an opaque one,
// every pixel inside is its color.
func TestFillPiecesShowNoSeam(t *testing.T) {
	c := mygostyle.Hex("#2962ff")
	tt := ui.NewTester(func() {
		ui.Box().Style(mygostyle.Width(600), mygostyle.Height(200)).Draw(func(p *ui.Painter, r ui.Rect) {
			x := func(i int) float32 { return r.X + 10.3 + float32(i)*2.7 }
			fillPieces(p, x, func(i int) float32 { return r.Y + 20 + float32(i%7) }, func(int) float32 { return r.Y + 180 }, 0, 200, c)
		})
	}, 600, 200)
	tt.SetScale(1.5)
	tt.Frame()
	img := tt.Image()
	y := int(100 * 1.5)
	for x := int(20 * 1.5); x < int(500*1.5); x++ {
		if got := img.RGBAAt(x, y); !near8(got, c, 3) {
			t.Fatalf("a seam at x=%d: %v", x, got)
		}
	}
}

// A pane's price axis scales its prices, and only them, as the candles'
// axis does theirs: the wheel and a drag on it, then the pane dragging them
// up and down too, until a double click on it, or on the pane.
func TestPaneAxisScalesItsPane(t *testing.T) {
	a := withIndicators("macd", "rsi")
	tt := newTester(a, true)
	rel := func(got, want float64) bool { return math.Abs(got-want) <= math.Abs(want)*1e-6 }
	_, panes := a.layout(a.boxH - timeH)
	macd, rsi := a.indicators[0].ID, a.indicators[1].ID
	ax, y := chartLeft(a)+a.plotW+30, chartTop(a)+panes[0].y+panes[0].h/2
	tt.MoveTo(testPoint(ax, y))
	tt.Frame()
	if tt.Cursor() != mygostyle.CursorResizeNS {
		t.Fatalf("on MACD's axis the cursor is %v", tt.Cursor())
	}
	shown, spacing := a.paneViews[macd].shown, a.view.spacing
	at := shown.at(y-chartTop(a)-panes[0].y, a.paneViews[macd].ax)
	tt.Scroll(testPoint(ax, y), 0, notch)
	tt.Frame()
	pv := a.paneViews[macd]
	if !pv.scale.manual || !rel(pv.scale.hi-pv.scale.lo, (shown.hi-shown.lo)*zoomPerNotch) {
		t.Fatalf("a notch down on MACD's axis: %+v, from %+v", pv.scale, shown)
	}
	if got := pv.scale.at(y-chartTop(a)-panes[0].y, pv.ax); !rel(got, at) {
		t.Fatalf("the value under the pointer moved from %v to %v", at, got)
	}
	if pv.shown.lo != pv.scale.lo || pv.shown.hi != pv.scale.hi {
		t.Fatalf("the pane shows %+v, scaled to %+v", pv.shown, pv.scale)
	}
	if a.scale.manual || a.view.spacing != spacing || a.paneViews[rsi].scale.manual {
		t.Fatal("the wheel on MACD's axis scaled more than MACD")
	}

	span := pv.scale.hi - pv.scale.lo
	tt.Advance(time.Second)
	tt.Press(testPoint(ax, y), 0)
	tt.MoveTo(testPoint(ax, y+30))
	tt.MoveTo(testPoint(ax, y+60))
	tt.Release(testPoint(ax, y+60))
	tt.Frame()
	if got := pv.scale.hi - pv.scale.lo; !rel(got, span*math.Exp(60.0/axisDrag)) || a.drag != dragNone {
		t.Fatalf("dragging MACD's axis 60 down: span %v, want %v", got, span*math.Exp(60.0/axisDrag))
	}

	lo, off := pv.scale.lo, a.view.offset
	x := chartLeft(a) + 400
	tt.Advance(time.Second)
	tt.Press(testPoint(x, y), 0)
	tt.MoveTo(testPoint(x, y+20))
	tt.MoveTo(testPoint(x, y+40))
	tt.Release(testPoint(x, y+40))
	tt.Frame()
	if pv.scale.lo <= lo || a.scale.manual || a.view.offset != off {
		t.Fatalf("dragging the pane 40 down: lo %v (was %v), candles by hand %v", pv.scale.lo, lo, a.scale.manual)
	}

	tt.Advance(time.Second)
	tt.ClickAt(testPoint(ax, y))
	tt.ClickCount(testPoint(ax, y), 2)
	tt.Frame()
	if pv.scale.manual {
		t.Fatal("a double click on MACD's axis left its prices by hand")
	}
	tt.Advance(time.Second)
	tt.Scroll(testPoint(ax, y), 0, notch)
	tt.Frame()
	tt.Advance(time.Second)
	tt.ClickAt(testPoint(x, y))
	tt.ClickCount(testPoint(x, y), 2)
	tt.Frame()
	if a.paneViews[macd].scale.manual {
		t.Fatal("a double click in the pane left its prices by hand")
	}
}

// The newest value of every indicator is labelled on its axis in its color,
// unless the settings say not to.
func TestValueTags(t *testing.T) {
	a := withIndicators("ma", "rsi")
	ma, rsi := &a.indicators[0], &a.indicators[1]
	ma.Params[0] = 60
	tt := newTester(a, true)
	n := len(a.bars)
	maY := chartTop(a) + a.shown.y(a.seriesFor(ma).at(0, n-1), a.axis)
	if lastY := chartTop(a) + a.shown.y(a.bars[n-1].C, a.axis); math.Abs(float64(maY-lastY)) < 40 {
		t.Fatalf("MA60's label would sit under the last price's: %v, %v", maY, lastY)
	}
	_, panes := a.layout(a.boxH - timeH)
	pv := a.paneViews[rsi.ID]
	rsiY := chartTop(a) + panes[0].y + pv.shown.y(a.seriesFor(rsi).at(0, n-1), pv.ax)
	x := int(chartLeft(a) + a.plotW + 3)
	check := func(on bool) {
		t.Helper()
		img := tt.Image()
		if got := near8(img.RGBAAt(x, int(maY)), ma.color(&indKinds[0], 0), 30); got != on {
			t.Errorf("labels %v: MA's on the axis %v", on, got)
		}
		k, _ := kindOf("rsi")
		if got := near8(img.RGBAAt(x, int(rsiY)), rsi.color(k, 0), 30); got != on {
			t.Errorf("labels %v: RSI's on its axis %v", on, got)
		}
	}
	check(true)
	a.set.Chart.IndValues = false
	a.publishUI()
	tt.Frame()
	tt.Frame()
	check(false)
}

// An offset draws MA that many bars to the right: the legend reads, at a
// bar, the value from that many bars before, and the prices fit where it is
// drawn.
func TestOffset(t *testing.T) {
	a := withIndicators("ma")
	ma := &a.indicators[0]
	ma.Offset = 3
	tt := newTester(a, true)
	n := len(a.bars)
	s := a.seriesFor(ma)
	k, _ := kindOf("ma")
	if !tt.HasText(a.valueText(k, s.at(0, n-4))) || tt.HasText(a.valueText(k, s.at(0, n-1))) {
		t.Fatal("the legend does not read the value from three bars before")
	}
	if _, ok := tt.Find("MA 5 偏移 3"); !ok {
		t.Fatal("the legend does not name the offset")
	}
	from, to := a.view.span(a.plotW, n)
	ma.Offset = 40 // far enough for what is drawn to differ from the bars in sight
	lo, hi := a.overlayRange(from, to, math.Inf(1), math.Inf(-1), false)
	wlo, whi := math.Inf(1), math.Inf(-1)
	for i := from - 40; i <= to-40; i++ {
		wlo, whi = min(wlo, s.at(0, i)), max(whi, s.at(0, i))
	}
	ulo, uhi := math.Inf(1), math.Inf(-1)
	for i := from; i <= to; i++ {
		ulo, uhi = min(ulo, s.at(0, i)), max(uhi, s.at(0, i))
	}
	if ulo == wlo && uhi == whi {
		t.Fatal("the test cannot tell an offset from none")
	}
	if lo != wlo || hi != whi {
		t.Fatalf("the prices fit %v–%v, want %v–%v", lo, hi, wlo, whi)
	}
}

// The settings pick the source and the offset.
func TestIndicatorSourceAndOffsetSettings(t *testing.T) {
	a := withIndicators("ma")
	tt := newTester(a, true)
	ma := &a.indicators[0]
	hoverRow(t, tt, "MA 5")
	click(t, tt, "指标设置")
	click(t, tt, "MA 源")
	click(t, tt, "最高价")
	r, _ := tt.Find("MA 偏移")
	tt.ClickAt(testPoint(r.X+30, r.Y+r.H/2))
	tt.Frame()
	press(tt, ui.Cmd, ui.KeyA)
	tt.Type("3")
	tt.Frame()
	tt.Frame()
	click(t, tt, "确认")
	if ma.Source != "high" || ma.Offset != 3 {
		t.Fatalf("after 确认: %+v", *ma)
	}
	if _, ok := tt.Find("MA 5 最高价 偏移 3"); !ok {
		t.Fatal("the legend does not read MA 5 最高价 偏移 3")
	}
	k, _ := kindOf("ma")
	if got, want := a.seriesFor(ma).at(0, 9), sma(source(a.bars, "high"), 9, 5); got != want {
		t.Fatalf("MA of the highs: %v, want %v", got, want)
	}
	_ = k
}

func TestPaneShots(t *testing.T) {
	if os.Getenv("CANDLE_SHOTS") == "" {
		t.Skip("CANDLE_SHOTS names no folder")
	}
	// Light, white rising and black falling candles, EMA26 and MACD.
	a := withIndicators("ema", "ema", "macd")
	a.indicators = a.indicators[1:]
	st := &a.set.Chart
	st.Up, st.Down, st.BorderUp, st.Background, st.Volume = hexColor(mygostyle.Hex("#ffffff")), hexColor(mygostyle.Hex("#000000")), hexColor(mygostyle.Hex("#000000")), hexColor(mygostyle.Hex("#ffffff")), false
	tt := newTester(a, false)
	shot(t, tt, "white-candles-light")

	a = withIndicators("ma", "boll", "macd", "rsi")
	a.indicators[1].Offset = 10
	tt = newTester(a, true)
	_, panes := a.layout(a.boxH - timeH)
	ax, y := chartLeft(a)+a.plotW+30, chartTop(a)+panes[0].y+panes[0].h/2
	tt.Scroll(testPoint(ax, y), 0, -2*notch)
	tt.Frame()
	tt.MoveTo(testPoint(chartLeft(a)+500, y))
	tt.Frame()
	tt.Frame()
	shot(t, tt, "pane-scaled-dark")
	hoverRow(t, tt, "MA 5")
	click(t, tt, "指标设置")
	shot(t, tt, "ma-settings-dark")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	hoverRow(t, tt, "MACD 12 26 9")
	click(t, tt, "指标设置")
	shot(t, tt, "macd-settings-dark")
}

// Labels that would cover one another move apart, in order, and stay on
// the axis.
func TestSpreadTags(t *testing.T) {
	got := spreadTags([]axisTag{{y: 105, text: "b"}, {y: 100, text: "a"}, {y: 300, text: "c"}, {y: 108, text: "x"}}, 10, 400)
	want := []float32{100, 120, 140, 300}
	for i, tg := range got {
		if tg.y != want[i] {
			t.Fatalf("spread to %+v", got)
		}
	}
	got = spreadTags([]axisTag{{y: 395}, {y: 398}, {y: 400}}, 10, 400)
	if got[0].y != 360 || got[1].y != 380 || got[2].y != 400 {
		t.Fatalf("at the bottom, spread to %+v", got)
	}
}

// The indicators' labels make way for the labels that stay put: into the
// room on the side their value is, apart from one another there.
func TestPlaceTags(t *testing.T) {
	last := fixedLabel{top: 190, bottom: 224, at: 200} // with the countdown under the price
	ys := func(tags []axisTag) (out []float32) {
		for _, tg := range tags {
			out = append(out, tg.y)
		}
		return out
	}
	for _, c := range []struct {
		name  string
		tags  []float32
		fixed []fixedLabel
		want  []float32
	}{
		{"clear of it", []float32{100, 300}, []fixedLabel{last}, []float32{100, 300}},
		{"under the price", []float32{210}, []fixedLabel{last}, []float32{234}},
		{"over the price", []float32{195}, []fixedLabel{last}, []float32{180}},
		{"two under", []float32{205, 201}, []fixedLabel{last}, []float32{234, 254}},
		{"one each side", []float32{198, 202}, []fixedLabel{last}, []float32{180, 234}},
		{"touching from above", []float32{175}, []fixedLabel{last}, []float32{175}},
		// No room below: above it instead, pushing the one there up.
		{"at the bottom", []float32{365, 395}, []fixedLabel{{top: 380, bottom: 400, at: 390}}, []float32{350, 370}},
		// Between the last price and the highest, too little room for one: past them.
		{"squeezed", []float32{232}, []fixedLabel{last, {top: 236, bottom: 256, at: 246}}, []float32{180}},
		{"none fixed", []float32{105, 100}, nil, []float32{100, 120}},
	} {
		var tags []axisTag
		for _, y := range c.tags {
			tags = append(tags, axisTag{y: y})
		}
		got := ys(placeTags(tags, c.fixed, 10, 390))
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: placed at %v, want %v", c.name, got, c.want)
		}
	}
}

// On the chart: an MA of one bar is the last price, and its label shows
// whole under the last price's label, not under it.
func TestIndicatorLabelClearsTheLastPrice(t *testing.T) {
	a := testApp()
	k, _ := kindOf("ma")
	a.addIndicator(k)
	ind := &a.indicators[len(a.indicators)-1]
	ind.Params = []float64{1}
	ind.Colors = []hexColor{hexColor(mygostyle.Hex("#ff00ff"))}
	tt := newTester(a, true)
	axisX := int(chartLeft(a) + a.plotW)
	img := tt.Image()
	n := count(img, image.Rect(axisX+1, topChrome, axisX+axisW, topChrome+int(a.plotH)), color.RGBA{255, 0, 255, 255})
	if want := 20 * (axisW - 2) * 6 / 10; n < want { // the label, less its text
		t.Fatalf("%d of the MA label's pixels show, want %d", n, want)
	}
	shot(t, tt, "labels-clear")
}

func TestWheelZoomOutShowsThousandsOfBarsAndBackfills(t *testing.T) {
	a := testApp()
	a.bars = fakeBars(4000, 3_600_000)
	a.atStart = false
	tt := newTester(a, true)
	cx, cy := chartLeft(a)+a.plotW/2, chartTop(a)+120
	for range 40 {
		tt.Scroll(testPoint(cx, cy), 0, notch)
	}
	tt.Frame()
	from, to := a.view.span(a.plotW, len(a.bars))
	if shown := to - from + 1; shown < 2200 {
		t.Fatalf("zoomed out fully shows %d bars (spacing=%.2f), want >= 2200", shown, a.view.spacing)
	}
	a.bars = fakeBars(1000, 3_600_000)
	a.older = false
	a.historyChanged()
	tt.Frame()
	if !a.older {
		t.Fatal("zoomed-out chart with 1000 bars did not trigger loadOlder backfill")
	}
}

func TestCrossingFillAndZoomedOutGradientShowNoGaps(t *testing.T) {
	c := mygostyle.Hex("#00e676")
	tt := ui.NewTester(func() {
		ui.Box().Style(mygostyle.Width(200), mygostyle.Height(120)).Draw(func(p *ui.Painter, r ui.Rect) {
			p.Fill(r, mygostyle.Hex("#000000"), 0)
			x := func(i int) float32 { return r.X + 20 + float32(i)*160 }
			top := func(i int) float32 {
				if i == 0 {
					return r.Y + 20
				}
				return r.Y + 100
			}
			bot := func(i int) float32 {
				if i == 0 {
					return r.Y + 100
				}
				return r.Y + 20
			}
			fillPieces(p, x, top, bot, 0, 1, c)
		})
	}, 200, 120)
	tt.Frame()
	img := tt.Image()
	if got := img.RGBAAt(40, 60); got.G < 200 {
		t.Fatalf("left half of crossing fill uncolored: %v", got)
	}
	if got := img.RGBAAt(160, 60); got.G < 200 {
		t.Fatalf("right half of crossing fill uncolored: %v", got)
	}
}

// 成交额 (#74) is found among the indicators and added as a pane of its own,
// its bars the volume at each bar's typical price.
func TestAddTurnover(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	click(t, tt, "指标")
	if err := tt.Focus(lang.T("搜索指标")); err != nil {
		t.Fatal(err)
	}
	tt.Type("成交额")
	click(t, tt, "添加 AMO")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if len(a.indicators) != 1 || a.indicators[0].Kind != "amo" {
		t.Fatalf("indicators %+v", a.indicators)
	}
	if _, ok := tt.Find("AMO 20"); !ok {
		t.Fatal("no AMO legend")
	}
	n := len(a.bars) - 10
	tt.MoveTo(testPoint(barX(a, n), chartTop(a)+100))
	tt.Frame()
	k, _ := kindOf("amo")
	b := a.bars[n]
	if want := "成交额 " + a.valueText(k, b.V*(b.H+b.L+b.C)/3); !tt.HasText(want) {
		t.Fatalf("the legend does not read %q", want)
	}
}

// A full-height H should fit above its price even when the pane shrinks.
func TestPaneTextAnchors(t *testing.T) {
	a, dir := customApp(t)
	files, _ := readScripts(dir, nil)
	write(t, filepath.Join(dir, "Pane Letters.pine"), `//@version=6
indicator("Pane Letters", overlay = false)
plot(40)
plot(60)
if barstate.islast
    label.new(bar_index - 8, 85, "H", style = label.style_none, textcolor = #FF00FF, size = size.huge)
    label.new(bar_index - 16, 50, "H", style = label.style_none, textcolor = #FF00FF, size = size.huge)
    label.new(bar_index - 24, 15, "H", style = label.style_none, textcolor = #FF00FF, size = size.huge)
`)
	files, _ = readScripts(dir, files)
	a.takeScripts(files, false)
	ind := findInd(a, "pine:Pane Letters")
	if ind == nil {
		t.Fatal("missing pane script")
	}
	tt := newTester(a, true)
	pv := a.paneView(ind.ID)
	for _, tc := range []struct {
		height float64
		scale  float32
	}{{0.45, 1}, {0.09, 2}} {
		ind.Height = tc.height
		tt.SetScale(tc.scale)
		a.cell.repaintData()
		tt.Frame()
		tt.Frame()
		if pv.shown.lo != 15 || pv.shown.hi < 85 {
			t.Errorf("pane range %+v excludes outer labels", pv.shown)
		}
		_, panes := a.layout(a.boxH - timeH)
		pn := panes[len(panes)-1]
		top := chartTop(a) + pn.y
		img := tt.Image()
		for i, price := range []float64{85, 50, 15} {
			x := barX(a, len(a.bars)-1-8*(i+1))
			anchor := int((top + pv.shown.y(price, pv.ax)) * tc.scale)
			first, last := int((top+pn.h)*tc.scale), -1
			for y := int(top * tc.scale); y < int((top+pn.h)*tc.scale); y++ {
				if findColor(img, int((x-10)*tc.scale), y, int((x+10)*tc.scale), y+1, color.RGBA{255, 0, 255, 255}) >= 0 {
					first, last = min(first, y), y
				}
			}
			if last-first < int(10*tc.scale) || last > anchor || anchor-last > int(9*tc.scale) {
				t.Errorf("pane height %.1f at %gx: H at %g spans rows %d..%d, expected above anchor %d", pn.h, tc.scale, price, first, last, anchor)
			}
		}
	}
	ind.setItemHidden("labels", true)
	a.cell.repaintData()
	tt.Frame()
	if pv.shown.lo != 40 || pv.shown.hi != 60 {
		t.Errorf("hidden labels changed range: %+v", pv.shown)
	}
	ind.setItemHidden("labels", false)
	pv.scale = prices{lo: 30, hi: 70, manual: true}
	a.cell.repaintData()
	tt.Frame()
	if pv.shown != pv.scale {
		t.Errorf("manual range changed: %+v", pv.shown)
	}
}
