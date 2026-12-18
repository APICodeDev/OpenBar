// Ported from https://github.com/zadescoxp/order-flow-screener (Apache-2.0, commit d65197f): hooks/useLiquidationHistory.ts and lib/render/liquidationHeatmap.ts, rewritten in Go and changed.

package main

import (
	"context"
	"image"
	"image/color"
	"image/draw"
	"math"
	"slices"
	"sort"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/deriv"
	"candle/lang"
	"candle/market"
)

// 订单流 › 爆仓价位热力图: where the positions opened over a window would be
// liquidated, by the model of deriv.BuildMap, drawn faintly behind the
// candles. It reads its own bars and open interest, Binance's at the
// window's period, whatever the chart's bars are.

// liqMapWindows are the windows the model runs over: the period of its
// bars and how many.
var liqMapWindows = []liqMapWindow{{"12h", "5m", 300_000, 144}, {"24h", "5m", 300_000, 288}, {"3d", "15m", 900_000, 288}, {"7d", "1h", 3_600_000, 168}}

type liqMapWindow struct {
	name, period string
	periodMs     int64
	bars         int
}

// liqMapBins are the rows of prices the map has.
const liqMapBins = 240

// liqMapState is the chart's map, worked out again as each period closes.
// Only the main thread touches it.
type liqMapState struct {
	sym         string
	gen         int
	win         int
	stop        context.CancelFunc
	m           liqMapGrid
	err         string
	rev         int64
	bitmap      *ui.Bitmap
	bitmapRev   int64
	cols, edges []image.Point // snapped column extents and (boundary, boundary+1 DIP) for each price
	screen      []liqMapLayer
	bounds      image.Rectangle
}

// Historical columns only draw a 17-color ramp. Cluster summaries need the
// exact long and short notionals of the last column only.
type liqMapGrid struct {
	Times  []int64
	Bins   int
	Range  deriv.Range
	Scale  float64
	levels []byte
	latest deriv.Map
}

func compactLiqMap(m deriv.Map) liqMapGrid {
	grid := liqMapGrid{Times: m.Times, Bins: m.Bins, Range: m.Range, Scale: m.Scale}
	if len(m.Times) == 0 || m.Scale <= 0 {
		return grid
	}
	grid.levels = make([]byte, len(m.Long))
	for i := range grid.levels {
		grid.levels[i] = byte(min(1, float64(m.Long[i]+m.Short[i])/m.Scale) * 16)
	}
	end := len(m.Times) - 1
	m.Times = m.Times[end:]
	m.Long = slices.Clone(m.Long[end*m.Bins:])
	m.Short = slices.Clone(m.Short[end*m.Bins:])
	grid.latest = m
	return grid
}

type liqMapLayer struct {
	bmp  *ui.Bitmap
	rect image.Rectangle
}

// liqMapKind is 爆仓价位热力图（估算）. It has no plots: drawLiqMap draws it.
type liqMapKind struct{}

// liqMapWin is the window of the chart's first map, -1 for none.
func (a *application) liqMapWin() int {
	for _, ind := range a.indicators {
		if ind.Kind == "liqmap" && a.indShown(&ind) {
			if len(ind.Params) > 0 {
				return min(max(int(ind.Params[0]), 0), len(liqMapWindows)-1)
			}
			return 1
		}
	}
	return -1
}

func (liqMapKind) rev(a *application) int64 {
	win := a.liqMapWin()
	if win < 0 || !binancePerp(a.symbol) {
		return 0
	}
	if s := a.lmap; s != nil && s.sym == a.symbol && s.gen == a.gen && s.win == win {
		return s.rev
	}
	src, ok := a.derivsOf(a.symbol)
	if !ok {
		return 0
	}
	a.stopLiqMap()
	ctx, stop := context.WithCancel(context.Background())
	s := &liqMapState{sym: a.symbol, gen: a.gen, win: win, stop: stop}
	a.lmap = s
	c := a.cell
	a.spawn(func() {
		for {
			m, err := loadLiqMap(ctx, src, s.sym, liqMapWindows[win])
			if ctx.Err() != nil {
				return
			}
			grid := compactLiqMap(m)
			a.postStream("", c, func() {
				if c.lmap != s {
					return
				}
				if err != nil {
					s.err = errText(err)
				} else {
					s.m, s.err = grid, ""
				}
				s.rev++
			})
			// Again once the period after this one has closed, and Binance
			// has put out its open interest, some seconds after.
			p := liqMapWindows[win].periodMs
			now := time.Now().UnixMilli()
			wait := time.Duration(max((now/p+1)*p-now+20_000, 30_000)) * time.Millisecond
			if err != nil {
				wait = 30 * time.Second
			}
			if !sleep(ctx, wait) {
				return
			}
		}
	})
	return s.rev
}

func (liqMapKind) fill(*application, []market.Bar, []float64, [][]float64) {}

func (liqMapKind) status(a *application) (string, bool) { return perpStatus(a) }

func (a *application) stopLiqMap() {
	if a.lmap != nil {
		a.lmap.stop()
		a.lmap = nil
	}
}

// syncLiqMap stops the chart's map once it has none or shows another market.
func (a *application) syncLiqMap() {
	if s := a.lmap; s != nil && (s.sym != a.symbol || s.gen != a.gen || s.win != a.liqMapWin()) {
		a.stopLiqMap()
	}
}

// loadLiqMap reads a window's bars, with one more so that the first has a
// change of open interest, and its open interest, and runs the model.
func loadLiqMap(ctx context.Context, src derivSource, sym string, w liqMapWindow) (deriv.Map, error) {
	kl, err := src.Klines(ctx, sym, w.period, 0, w.bars+1)
	if err != nil {
		return deriv.Map{}, err
	}
	hist, err := src.OpenInterestHist(ctx, sym, w.period, 0, min(500, w.bars+1))
	if err != nil {
		return deriv.Map{}, err
	}
	bars := make([]deriv.LevelBar, 0, len(kl))
	for _, b := range kl {
		if b.H > 0 && b.L > 0 && b.C > 0 {
			bars = append(bars, deriv.LevelBar{T: b.T, H: b.H, L: b.L, C: b.C, V: b.V, Buy: b.Buy})
		}
	}
	samples := make([]deriv.OISample, len(hist))
	for i, h := range hist {
		samples[i] = deriv.OISample{T: h.T, OI: h.OI}
	}
	deriv.AttachOI(bars, samples, w.periodMs)
	r, ok := deriv.PriceRange(bars)
	if !ok || len(bars) < 2 {
		return deriv.Map{}, nil
	}
	return deriv.BuildMap(bars, r, liqMapBins), nil
}

// clusters are the strongest bands of the chart's map about price.
func (s *liqMapState) clusters(price float64) deriv.Clusters {
	return deriv.SummarizeClusters(s.m.latest, price, 2)
}

// legend says it is a model's, and its strongest bands either side.
func (l liqMapKind) legend(a *application, k palette) []ui.Span {
	if !binancePerp(a.symbol) {
		return nil
	}
	s := a.lmap
	out := []ui.Span{span(lang.T("估算模型"), 12, k.amber, 0)}
	switch {
	case s == nil || s.rev == 0:
		return append(out, span("  "+lang.T("计算中…"), 12, k.muted, 0))
	case s.err != "":
		return append(out, span("  "+lang.F("未取得：%s", shorten(s.err, 60)), 12, k.down, 0))
	}
	bars := a.live()
	if len(bars) == 0 {
		return out
	}
	c := s.clusters(bars[len(bars)-1].C)
	if c.Above != nil {
		out = append(out, span("  "+lang.T("上方空头"), 12, k.muted, 0),
			span(" $"+formatVolume(c.Above.Notional)+" ≈ "+a.commaPrice(a.symbol, c.Above.Price), 12, k.upInk, 0))
	}
	if c.Below != nil {
		out = append(out, span("  "+lang.T("下方多头"), 12, k.muted, 0),
			span(" $"+formatVolume(c.Below.Notional)+" ≈ "+a.commaPrice(a.symbol, c.Below.Price), 12, k.downInk, 0))
	}
	return out
}

// The heatmap's colors, faint to strong: violet to amber.
var (
	liqMapLow  = mygostyle.Hex("#5e35b1")
	liqMapHigh = mygostyle.Hex("#ffca28")
)

var liqMapRamp = func() (ramp [17]*image.Uniform) {
	for i := range ramp {
		t := float32(i) / 16
		c := liqMapLow.Mix(liqMapHigh, t).Alpha(0.05 + 0.25*t)
		ramp[i] = image.NewUniform(color.RGBA{R: mul(c.R, c.A), G: mul(c.G, c.A), B: mul(c.B, c.A), A: c.A})
	}
	return
}()

func (s *liqMapState) rebuildTexture() {
	m := s.m

	img := image.NewRGBA(image.Rect(0, 0, len(m.Times), m.Bins))
	for c := range m.Times {
		for b := range m.Bins {
			i := c*m.Bins + b
			lv := m.levels[i]
			if lv > 0 {
				img.SetRGBA(c, m.Bins-1-b, liqMapRamp[lv].C.(color.RGBA))
			}
		}
	}
	s.bitmap, s.bitmapRev = ui.NewBitmap(img).Pixelated(), s.rev
	s.screen = nil
	s.cols = make([]image.Point, len(m.Times))
	s.edges = make([]image.Point, m.Bins+1)
}

// drawLiqMap draws the chart's map behind the candles: each of its columns
// over the time it stands for, the newest on to the right edge, each band
// of prices as strong as what waits there against the map's scale.
func (a *application) drawLiqMap(p *ui.Painter, plot ui.Rect, bars []market.Bar, x func(int) float32, sp float32, y func(float64) float32) {
	s := a.lmap
	if s == nil || s.m.Scale <= 0 || len(bars) == 0 || a.liqMapWin() < 0 {
		return
	}
	m := s.m
	ivMs := max(a.intervalMs(), 1)
	period := liqMapWindows[s.win].periodMs
	at := func(t int64) float32 { // where time t is on the chart
		i := sort.Search(len(bars), func(i int) bool { return bars[i].T > t }) - 1
		if i < 0 {
			return float32(math.Inf(-1))
		}
		return x(i) + (float32(t-bars[i].T)/float32(ivMs)-0.5)*sp
	}
	if len(m.Times) == 0 || m.Bins <= 0 {
		return
	}
	if s.bitmap == nil || s.bitmapRev != s.rev {
		s.rebuildTexture()
	}
	sc := p.Scale()
	pixel := func(v float32) int { return int(math.Floor(float64(v*sc) + 0.5)) }
	bounds := image.Rect(pixel(plot.X), pixel(plot.Y), pixel(plot.X+plot.W), pixel(plot.Y+plot.H))
	if bounds.Empty() {
		return
	}
	changed := bounds != s.bounds
	regular := true
	var width, height int
	for c, t := range m.Times {
		x0, x1 := at(t), at(t+period)
		if c == len(m.Times)-1 {
			x1 = plot.X + plot.W
		}
		var column image.Point
		if x1 >= plot.X && x0 <= plot.X+plot.W && !math.IsInf(float64(x0), -1) {
			column = image.Pt(pixel(x0), pixel(x0+max(x1-x0, 1)))
		}
		if c == 0 {
			width = column.Y - column.X
		}
		regular = regular && width > 0 && column.Y-column.X == width && (c == 0 || s.cols[c-1].Y == column.X)
		changed = changed || s.cols[c] != column
		s.cols[c] = column
	}
	step := (m.Range.Max - m.Range.Min) / float64(m.Bins)
	for i := range s.edges {
		v := y(m.Range.Min + float64(i)*step)
		edge := image.Pt(pixel(v), pixel(v+1))
		if i > 0 {
			h := s.edges[i-1].X - edge.X
			if i == 1 {
				height = h
			}
			regular = regular && height > 0 && h == height && edge.Y <= s.edges[i-1].X
		}
		changed = changed || s.edges[i] != edge
		s.edges[i] = edge
	}
	dest := func(r image.Rectangle) ui.Rect {
		return ui.Rect{X: float32(r.Min.X) / sc, Y: float32(r.Min.Y) / sc, W: float32(r.Dx()) / sc, H: float32(r.Dy()) / sc}
	}
	if regular {
		s.screen = nil
		r := image.Rect(s.cols[0].X, s.edges[m.Bins].X, s.cols[len(s.cols)-1].Y, s.edges[0].X)
		p.ImageRegion(s.bitmap, ui.Rect{}, dest(r))
		return
	}
	// A log axis, an extended last column or a sub-DIP band cannot be drawn
	// by uniformly stretching the source grid. Project the snapped cells once
	// per change in geometry, preserving the original one-DIP minimum.
	if changed || s.screen == nil {
		s.project(bounds)
	}
	for _, layer := range s.screen {
		p.ImageRegion(layer.bmp, ui.Rect{}, dest(layer.rect))
	}
}

// Keep overlapped bands on separate transparent layers. Rounding each blend
// into the underlying chart differs from flattening several bands first.
func (s *liqMapState) project(bounds image.Rectangle) {
	type band struct {
		r     image.Rectangle
		level byte
	}
	type layer struct {
		rect  image.Rectangle
		bands []band
		top   int
	}
	var layers []layer
	for c, col := range s.cols {
		if col.X >= col.Y || col.Y <= bounds.Min.X || col.X >= bounds.Max.X {
			continue
		}
		base := 0
		for i := range layers {
			if layers[i].rect.Max.X > col.X {
				base = i + 1
			}
			layers[i].top = bounds.Max.Y
		}
		bins := s.m.Bins
		levels := s.m.levels[c*bins : (c+1)*bins]
		for b := 0; b < bins; {
			e := b + 1
			for e < bins && levels[e] == levels[b] {
				e++
			}
			r := image.Rect(col.X, s.edges[e].X, col.Y, max(s.edges[b].X, s.edges[e].Y)).Intersect(bounds)
			if lv := levels[b]; lv != 0 && !r.Empty() {
				i := len(layers) - 1
				for i >= base && layers[i].top >= r.Max.Y {
					i--
				}
				i = max(i+1, base)
				if i == len(layers) {
					layers = append(layers, layer{})
				}
				l := &layers[i]
				l.top = r.Min.Y
				l.rect = l.rect.Union(r)
				l.bands = append(l.bands, band{r, lv})
			}
			b = e
		}
	}
	s.screen = make([]liqMapLayer, 0, len(layers))
	s.bounds = bounds
	for _, l := range layers {
		img := image.NewRGBA(image.Rect(0, 0, l.rect.Dx(), l.rect.Dy()))
		for _, b := range l.bands {
			draw.Draw(img, b.r.Sub(l.rect.Min), liqMapRamp[b.level], image.Point{}, draw.Src)
		}
		s.screen = append(s.screen, liqMapLayer{ui.NewBitmap(img), l.rect})
	}
}
