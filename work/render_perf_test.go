package main

import (
	"crypto/sha256"
	"fmt"
	"image"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/pine"
)

func renderFixture() *application {
	a := testApp()
	a.bars = fakeBars(3000, 3600000)
	a.set.Drawings = make(map[string][]drawing)
	for i, name := range []string{"ma", "rsi", "vpvr"} {
		k, _ := kindOf(name)
		a.indicators = append(a.indicators, newIndicator(k, int64(i+1), a.indicators))
	}
	for i, sym := range []string{"ETHUSDT", "SOLUSDT"} {
		bars := fakeBars(3000, 3600000)
		for j := range bars {
			bars[j].C *= 0.2 + float64(i)
		}
		a.compares = append(a.compares, &compareSeries{Symbol: sym, Bars: bars})
		a.set.Drawings[a.symbol] = append(a.set.Drawings[a.symbol], drawing{Kind: "avwap", ID: int64(100 + i), Pts: []point{{T: a.bars[200*i].T}}, BandMult: 2})
	}
	a.set.OrderBook = true
	a.ob.Symbol, a.ob.Book = a.symbol, sampleOrderBook(a.symbol)
	return a
}

// samePixels says whether the retained base draws the very pixels the chart
// drawn directly does. On Windows its cached text loses ClearType
// (egoist/mygo#3693) and paths get text gamma (egoist/mygo#3692).
const samePixels = runtime.GOOS != "windows"

// keyChange names the fields of the base's key that differ: none when the
// base painted again without being asked to.
func keyChange(a, b chartBaseKey) []string {
	va, vb := reflect.ValueOf(a), reflect.ValueOf(b)
	var out []string
	for i := range va.NumField() {
		if fmt.Sprintf("%+v", va.Field(i)) != fmt.Sprintf("%+v", vb.Field(i)) {
			out = append(out, va.Type().Field(i).Name)
		}
	}
	return out
}

func TestChartCanvasCrosshair(t *testing.T) {
	for _, scale := range []float32{1, 2} {
		t.Run(fmt.Sprintf("%gx", scale), func(t *testing.T) {
			render := func(cache bool) [][32]byte {
				testChartCanvas = cache
				defer func() { testChartCanvas = false }()
				a := renderFixture()
				tt := newTester(a, false)
				defer tt.Close()
				tt.SetScale(scale)
				tt.Frame()
				r := a.chartEl.Bounds()
				x, y := r.X+r.W/2, r.Y+r.H/3
				move := func(i int) { tt.MoveTo(ui.Point{X: x + float32(i)*3, Y: y + float32(i)}); tt.Frame() }
				move(0)
				tt.Frame()
				state := a.renderState()
				// The crosshair's labels first show their glyphs: on CI's
				// Windows that once makes MyGo paint the cached base again,
				// with its key, the countdown and the pane scales unchanged.
				for i := 1; i <= 4; i++ {
					move(i)
				}
				move(0)
				initial, key := state.paints, state.key
				if cache && (!state.active || initial == 0) {
					t.Fatal("static layer never painted")
				}
				var frames [][32]byte
				capture := func() { frames = append(frames, sha256.Sum256(tt.Image().Pix)) }
				for i := 1; i <= 4; i++ {
					move(i)
					capture()
				}
				if cache && initial != state.paints {
					t.Fatalf("%d static redraws during pointer moves; key fields changed: %v", state.paints-initial, keyChange(key, state.key))
				}
				for _, change := range []func(){
					func() { a.bars[len(a.bars)-1].C *= 1.001; a.cell.repaintData() },
					func() { a.view.offset -= 6; a.chartEl.Repaint() },
					func() { a.compares[0].Hidden = true; a.publishUI(); a.chartEl.Repaint() },
					func() { tt.Scroll(ui.Point{X: r.X + a.plotW + 12, Y: r.Y + a.plotH + 15}, 0, notch) },
				} {
					before := state.paints
					change()
					tt.Frame()
					capture()
					if cache && state.paints <= before {
						t.Fatal("static base stayed stale after chart change")
					}
				}
				return frames
			}
			direct, cached := render(false), render(true)
			for i := range direct {
				if samePixels && direct[i] != cached[i] {
					t.Fatalf("frame %d differs between direct and retained rendering", i)
				}
			}
			if direct[0] == direct[3] {
				t.Fatal("crosshair stayed still")
			}
		})
	}
}

func TestChartCanvasSyncedCells(t *testing.T) {
	render := func(cache bool) [32]byte {
		testChartCanvas = cache
		defer func() { testChartCanvas = false }()
		a := layoutApp("4")
		a.set.Sync.Crosshair = true
		k, _ := kindOf("vpvr")
		for _, c := range a.cells {
			c.indicators = append(c.indicators, newIndicator(k, 1, nil))
		}
		tt := newTester(a, true)
		defer tt.Close()
		tt.SetScale(2)
		r := a.cells[0].chartEl.Bounds()
		at := ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
		tt.MoveTo(at)
		tt.Frame()
		tt.Frame()
		var initial [4]uint64
		for i, c := range a.cells {
			initial[i] = c.renderState().paints
		}
		at.X += 17
		tt.MoveTo(at)
		tt.Frame()
		if cache {
			for i, c := range a.cells {
				if initial[i] == 0 || c.renderState().paints != initial[i] {
					t.Fatalf("chart %d painted %d → %d times", i, initial[i], c.renderState().paints)
				}
			}
		}
		return sha256.Sum256(tt.Image().Pix)
	}
	if direct, cached := render(false), render(true); samePixels && direct != cached {
		t.Fatal("synchronized crosshairs differ across the four charts")
	}
}

func TestRenderDeriveCache(t *testing.T) {
	a := renderFixture()
	d := &a.set.Drawings[a.symbol][0]
	ind := &a.indicators[len(a.indicators)-1]
	cs := a.compares[0]
	last := len(a.bars) - 1
	script, err := pine.Compile("//@version=5\nindicator(\"test\")\nif barstate.islast\n    line.new(bar_index-1, close[1], bar_index, close)")
	if err != nil {
		t.Fatal(err)
	}
	var series series
	kind := &indKind{key: "test", script: script}
	update := func() { series.update(kind, nil, "", a.bars, a.gen, pine.Env{}, "", a) }
	update()
	read := func() {
		a.anchored(a.bars, d)
		a.project(cs, a.bars, 0, last, false)
		a.vpvrProfile(ind, 0, last)
		series.drawingObjects()
	}
	if allocs := testing.AllocsPerRun(100, read); allocs != 0 {
		t.Fatalf("warm chart derives allocated %g times per read", allocs)
	}
	objects := series.drawingObjects()
	if len(objects.lines) == 0 {
		t.Fatal("Pine script did not create its line")
	}
	a.bars[last].C *= 1.01
	a.bars[last].H = a.bars[last].C + 1
	a.bars[last].V += 10
	cs.Bars[last].C += 5
	d.Pts[0].T = a.bars[500].T
	ind.Params[0] = 32
	update()
	idx, points := a.anchored(a.bars, d)
	wantIdx, wantPoints := computeAnchoredVWAP(a.bars, d.Pts[0].T)
	if idx != wantIdx || !slices.Equal(points, wantPoints) {
		t.Fatal("stale anchored VWAP")
	}
	prices, changes, ok := a.project(cs, a.bars, 2, last, true)
	wantPrices, wantChanges, _, valid := projectCompare(a.bars, cs.Bars, 2, last, true)
	if !ok || !valid || !slices.Equal(prices[2:], wantPrices[2:]) || !slices.Equal(changes[2:], wantChanges[2:]) {
		t.Fatal("stale compare projection")
	}
	profile := a.vpvrProfile(ind, 2, last)
	rows, va, _, _ := vpvrParams(ind)
	if want := computeVPVR(a.bars[2:], rows, va); !slices.Equal(profile.Bins, want.Bins) {
		t.Fatal("stale volume profile")
	}
	if next := series.drawingObjects(); next == objects || !slices.Equal(next.lines, series.vm.Lines()) {
		t.Fatal("stale Pine drawings")
	}
}

func TestRenderGradientQuads(t *testing.T) {
	if !samePixels {
		t.Skip("Windows draws the path's edge with text gamma (egoist/mygo#3692)")
	}
	for _, base := range []float32{3, 60} {
		points := [][2]float32{{2, 10}, {12, 50}, {31, 14}, {59, 20}}
		g := ui.LinearGradient{From: s.RGBA(30, 100, 220, .28), To: s.RGBA(30, 100, 220, .04), Angle: 180}
		render := func(quads bool) *image.RGBA {
			tt := ui.NewTester(func() {
				ui.Box().Style(s.Width(64), s.Height(64)).Draw(func(p *ui.Painter, r ui.Rect) {
					p.Fill(r, s.RGB(255, 255, 255), 0)
					if quads {
						drawGradientQuads(p, points, base, g)
					} else {
						fillCurveGradient(p, points, base, g)
					}
				})
			}, 64, 64)
			defer tt.Close()
			tt.SetScale(2)
			tt.Frame()
			return tt.Image()
		}
		a, b := render(false), render(true)
		for i, v := range a.Pix {
			if d := int(v) - int(b.Pix[i]); d < -1 || d > 1 {
				t.Fatalf("base %g, pixel (%d,%d) channel %d differs by %d", base, (i%a.Stride)/4, i/a.Stride, i%4, d)
			}
		}
	}
}

func BenchmarkRenderHeavyCrosshair(b *testing.B) {
	testChartCanvas = true
	defer func() { testChartCanvas = false }()
	a := renderFixture()
	tt := newTester(a, false)
	defer tt.Close()
	tt.SetScale(2)
	tt.Frame()
	r := a.chartEl.Bounds()
	x, y := r.X+r.W/2, r.Y+r.H/3
	if a.plotW <= 0 || a.shown.hi <= a.shown.lo {
		b.Fatal("chart never painted")
	}
	tt.MoveTo(ui.Point{X: x, Y: y})
	tt.Frame()
	tt.Frame()
	state := a.renderState()
	initial := state.paints
	i := 0
	for b.Loop() {
		tt.MoveTo(ui.Point{X: x + float32(i%24), Y: y + float32(i%7)})
		tt.Frame()
		i++
	}
	b.ReportMetric(float64(state.paints-initial)/float64(b.N), "base-paints/op")
	if !state.active || initial == 0 || state.paints-initial >= uint64(b.N) {
		b.Fatalf("static base active=%v, initial paints=%d, final paints=%d", state.active, initial, state.paints)
	}
	if a.hoveredBar.Peek() < 0 {
		b.Fatal("pointer missed chart")
	}
}

// Frame records the MyGo scene. Image readback and software rasterization are outside the timing.
func BenchmarkRenderLayer(b *testing.B) {
	for _, name := range []string{"area", "baseline", "depth", "area/quads", "baseline/quads"} {
		b.Run(name, func(b *testing.B) {
			typ, _, quads := strings.Cut(name, "/")
			testChartCanvas = quads
			defer func() { testChartCanvas = false }()
			a := testApp()
			a.set.Chart.Type = typ
			ob := sampleOrderBook(a.symbol)
			metrics := computeBookMetrics(ob)
			k := paletteFor(false)
			w, h := float32(1320), float32(820)
			if typ == "depth" {
				w, h = 280, 140
			}
			var box ui.Element
			frames := 0
			tt := ui.NewTester(func() {
				box = ui.Box().Style(s.Width(w), s.Height(h)).Draw(func(p *ui.Painter, r ui.Rect) {
					frames++
					if typ == "depth" {
						drawDepthCurve(p, r, ob, metrics, k)
						return
					}
					a.drawChart(p, r, k, 0, 0, false, nil)
				})
			}, w, h)
			defer tt.Close()
			tt.SetScale(2)
			tt.Frame()
			start := frames
			for b.Loop() {
				box.Repaint()
				tt.Frame()
			}
			if frames-start != b.N {
				b.Fatalf("painted %d of %d frames", frames-start, b.N)
			}
		})
	}
}
