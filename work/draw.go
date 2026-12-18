package main

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// palette is the window's colors, after TradingView's.
type palette struct {
	bg, line, grid, field, chip, hover, chosen mygostyle.Color
	sel                                        mygostyle.Color // the market shown, in the watchlist: a grey, not the accent
	strip                                      mygostyle.Color // the tabs' strip, the tab shown cut out of it in bg
	text, muted, accent                        mygostyle.Color
	up, down, amber                            mygostyle.Color
	upInk, downInk                             mygostyle.Color // up and down for text and lines, set by withInk
	cross, label, onLabel                      mygostyle.Color
}

func paletteFor(dark bool) palette {
	k := themePalette(dark)
	k.upInk, k.downInk = k.up, k.down
	return k
}

func themePalette(dark bool) palette {
	if dark {
		return palette{
			bg: mygostyle.Hex("#131722"), sel: mygostyle.Hex("#1e222d"), strip: mygostyle.Hex("#0b0e14"), line: mygostyle.Hex("#2a2e39"), grid: mygostyle.RGBA(255, 255, 255, 0.045),
			field: mygostyle.Hex("#1e222d"), chip: mygostyle.Hex("#2a2e39"), hover: mygostyle.RGBA(255, 255, 255, 0.05), chosen: mygostyle.RGBA(41, 98, 255, 0.2),
			text: mygostyle.Hex("#d1d4dc"), muted: mygostyle.Hex("#787b86"), accent: mygostyle.Hex("#2962ff"),
			up: mygostyle.Hex("#26a69a"), down: mygostyle.Hex("#ef5350"), amber: mygostyle.Hex("#f0b90b"),
			cross: mygostyle.Hex("#9598a1"), label: mygostyle.Hex("#363a45"), onLabel: mygostyle.Hex("#ffffff"),
		}
	}
	return palette{
		bg: mygostyle.Hex("#ffffff"), sel: mygostyle.Hex("#f0f1f4"), strip: mygostyle.Hex("#e9ecf2"), line: mygostyle.Hex("#e0e3eb"), grid: mygostyle.RGBA(0, 0, 0, 0.05),
		field: mygostyle.Hex("#f0f3fa"), chip: mygostyle.Hex("#f0f3fa"), hover: mygostyle.RGBA(0, 0, 0, 0.04), chosen: mygostyle.RGBA(41, 98, 255, 0.1),
		text: mygostyle.Hex("#131722"), muted: mygostyle.Hex("#787b86"), accent: mygostyle.Hex("#2962ff"),
		up: mygostyle.Hex("#089981"), down: mygostyle.Hex("#f23645"), amber: mygostyle.Hex("#d39e00"),
		cross: mygostyle.Hex("#9598a1"), label: mygostyle.Hex("#131722"), onLabel: mygostyle.Hex("#ffffff"),
	}
}

// apply hands the palette to MyGo's controls.
func (k palette) apply(t *ui.Theme) {
	t.Font = "MiSans, system-ui"
	t.Radius = 6
	t.Background, t.Surface, t.SurfaceHover, t.SurfacePressed = k.bg, k.field, k.hover, k.hover
	t.Border, t.Text, t.TextMuted = k.line, k.text, k.muted
	t.Accent, t.AccentText = k.accent, mygostyle.Hex("#ffffff")
	t.AccentHover, t.AccentPressed = k.accent.Mix(mygostyle.Hex("#ffffff"), 0.12), k.accent.Mix(mygostyle.Hex("#000000"), 0.12)
	t.Selection = k.accent.Alpha(0.3)
}

// breaks is the day lines' color unless the settings say otherwise.
func (k palette) breaks() mygostyle.Color { return k.accent.Alpha(0.55) }

// move is the color of text telling a move up or down.
func (k palette) move(v float64) mygostyle.Color {
	if v >= 0 {
		return k.upInk
	}
	return k.downInk
}

// withInk sets the colors labels, text and lines take for up and down, as
// st.Ink says. Automatic, they are up and down, unless one is lost on the
// background bg: then its border's, then the text's.
func (k palette) withInk(st *style, bg mygostyle.Color) palette {
	up, down := readable(k.up, st.BorderUp.or(k.up), bg, k.text), readable(k.down, st.BorderDown.or(k.down), bg, k.text)
	switch st.Ink {
	case "body":
		up, down = k.up, k.down
	case "custom":
		up, down = st.InkUp.or(up), st.InkDown.or(down)
	}
	k.upInk, k.downInk = up, down
	return k
}

func readable(c, border, bg, text mygostyle.Color) mygostyle.Color {
	near := func(c mygostyle.Color) bool { d := luma(c) - luma(bg); return d < 0.12 && d > -0.12 }
	switch {
	case !near(c):
		return c
	case !near(border):
		return border
	}
	return text
}

type align int

const (
	alignStart align = iota
	alignCenter
	alignEnd
)

func paintTextSize(p *ui.Painter, width float32, sp ui.Span) (float32, float32) {
	layout := p.ShapeText(sp.Text, sp.Style, width)
	return layout.Width, layout.Height
}

type chartTextStyle struct {
	size   float32
	color  mygostyle.Color
	weight int
}

var chartTextStyles = make(map[chartTextStyle]mygostyle.Attr)
var chartGlyphStyles = make(map[mygostyle.Attr]mygostyle.Attr)

func span(s string, size float32, c mygostyle.Color, weight int) ui.Span {
	key := chartTextStyle{size, c, weight}
	attr, ok := chartTextStyles[key]
	if !ok {
		if len(chartTextStyles) >= 256 {
			clear(chartTextStyles)
			clear(chartGlyphStyles)
		}
		attr = mygostyle.Of(mygostyle.FontSize(size), mygostyle.TextColor(c), mygostyle.FontWeight(mygostyle.Weight(weight)), mygostyle.FontFeatures("tnum"))
		chartTextStyles[key] = attr
		// RichText takes inline size and weight but reads font features from
		// the paragraph. Keep its glyphs and the separately measured tnum width.
		chartGlyphStyles[attr] = mygostyle.Of(mygostyle.FontSize(size), mygostyle.FontWeight(mygostyle.Weight(weight)))
	}
	return ui.Span{Text: s, Style: attr}
}

// label draws sp with its middle at y and x at its start, center or end.
func label(p *ui.Painter, x, y float32, sp ui.Span, a align) {
	w, h := paintTextSize(p, 0, sp)
	switch a {
	case alignCenter:
		x -= w / 2
	case alignEnd:
		x -= w
	}
	if glyph, ok := chartGlyphStyles[sp.Style]; ok && len(sp.Text) > 0 && sp.Text[0] >= '0' && sp.Text[0] <= '9' {
		p.TextSpans(p.ShapeText(sp.Text, glyph, 0), []ui.Span{sp}, x, y-h/2, mygostyle.Palette.Text)
		return
	}
	p.RichText(x, y-h/2, 0, sp)
}

// dash draws a horizontal or vertical line from x0, y0 to x1, y1, w wide, in a
// pattern: "" dashed, "dotted", "solid".
func dash(p *ui.Painter, x0, y0, x1, y1, w float32, c mygostyle.Color, pattern string) {
	on, off := float32(4), float32(3)
	switch pattern {
	case "dotted":
		on, off = w, 2*w
	case "solid":
		p.Line(x0, y0, x1, y1, w, c)
		return
	}
	if y0 == y1 {
		y := y0 - w/2
		for x := x0; x < x1; x += on + off {
			p.Fill(ui.Rect{X: x, Y: y, W: min(x+on, x1) - x, H: w}, c, 0)
		}
		return
	}
	x := x0 - w/2
	for y := y0; y < y1; y += on + off {
		p.Fill(ui.Rect{X: x, Y: y, W: w, H: min(y+on, y1) - y}, c, 0)
	}
}

// pieceMax is the most DIPs a piece of a long line or fill spans either way.
// MyGo rasterizes a path into a mask as big as its bounds, kept in an atlas
// at most 4096 pixels a side on shelves of like heights, and leaves out what
// no longer fits: a few lines across a big chart crowded the frame's other
// lines out, a pane's whole (issue #3). Smaller pieces pack tighter, and
// draw quicker too.
const pieceMax = 32

// liner strokes a line w wide in c in pieces at most pieceMax DIPs either
// way, each going on from where the one before ended; flush strokes the
// last. Pieces out of sight are not drawn. StrokePolyline draws an opaque
// line on a GPU without a mask at all. With on set, it is dashed: on DIPs
// drawn, off left out, the pattern running on over the line's bends.
type liner struct {
	p              *ui.Painter
	w              float32
	c              mygostyle.Color
	on, off        float32      // the dash and the gap after it; on 0, solid
	phase          float32      // how far into the pattern the line has come
	pts            [][2]float32 // the piece
	open           bool         // its last line's start is in pts
	at             bool         // there is a point to go on from: x, y
	x, y           float32
	x0, y0, x1, y1 float32 // the piece's bounds
}

// moveTo starts a line at x, y: in the same piece, as the dashes of a
// dashed line, broken off from the one before by a NaN, which StrokePolyline
// takes for a break.
func (l *liner) moveTo(x, y float32) {
	if l.open {
		nan := float32(math.NaN())
		l.pts = append(l.pts, [2]float32{nan, nan})
		l.open = false
	}
	l.x, l.y, l.at = x, y, true
}

// lift breaks the line: the next point starts it again.
func (l *liner) lift() {
	l.flush()
	l.at = false
}

func (l *liner) lineTo(x, y float32) {
	if !l.at {
		l.moveTo(x, y)
		return
	}
	if l.on <= 0 {
		l.solidTo(x, y)
		return
	}
	x0, y0 := l.x, l.y
	n := float32(math.Hypot(float64(x-x0), float64(y-y0)))
	if !(n < 1e5) { // off at infinity: no dashes to count
		l.moveTo(x, y)
		return
	}
	period := l.on + l.off
	for d := float32(0); d < n; {
		drawn, end := l.phase < l.on, period
		if drawn {
			end = l.on
		}
		step := min(end-l.phase, n-d)
		d += step
		if l.phase += step; l.phase >= period {
			l.phase -= period
		}
		px, py := x0+(x-x0)*d/n, y0+(y-y0)*d/n
		if drawn {
			l.solidTo(px, py)
		} else {
			l.moveTo(px, py)
		}
	}
}

func (l *liner) solidTo(x, y float32) {
	if abs32(x-l.x) < 0.5 && abs32(y-l.y) < 0.5 {
		return
	}
	// A segment longer than a piece goes in parts; one off at infinity, or
	// past 256 pieces, in one, as before.
	n := math.Ceil(float64(max(abs32(x-l.x), abs32(y-l.y))) / pieceMax)
	if !(n >= 1 && n <= 256) {
		n = 1
	}
	x0, y0 := l.x, l.y
	for j := 1.0; j <= n; j++ {
		f := float32(j / n)
		l.to(x0+(x-x0)*f, y0+(y-y0)*f)
	}
}

func (l *liner) to(x, y float32) {
	if len(l.pts) > 0 && (max(l.x1, x, l.x)-min(l.x0, x, l.x) > pieceMax || max(l.y1, y, l.y)-min(l.y0, y, l.y) > pieceMax) {
		l.flush()
	}
	if !l.open {
		if len(l.pts) == 0 {
			l.x0, l.y0, l.x1, l.y1 = l.x, l.y, l.x, l.y
		}
		l.pts = append(l.pts, [2]float32{l.x, l.y})
		l.x0, l.y0, l.x1, l.y1 = min(l.x0, l.x), min(l.y0, l.y), max(l.x1, l.x), max(l.y1, l.y)
		l.open = true
	}
	l.pts = append(l.pts, [2]float32{x, y})
	l.x0, l.y0, l.x1, l.y1 = min(l.x0, x), min(l.y0, y), max(l.x1, x), max(l.y1, y)
	l.x, l.y = x, y
}

// flush strokes the piece drawn so far, if it shows.
func (l *liner) flush() {
	if len(l.pts) == 0 {
		return
	}
	v, m := l.p.Visible(), l.w/2+1
	if l.x1+m >= v.X && l.x0-m <= v.X+v.W && l.y1+m >= v.Y && l.y0-m <= v.Y+v.H {
		l.p.StrokePolyline(l.pts, l.w, l.c)
	}
	l.pts, l.open = l.pts[:0], false
}

// fillPieces fills between top and bottom over bars i0 to i1, at x from
// left to right, in device-pixel-aligned vertical strips coalesced across
// flat runs: pure GPU rectangles with no path mask rasterization or seam.
func fillPieces(p *ui.Painter, x, top, bottom func(int) float32, i0, i1 int, c mygostyle.Color) {
	if i1 <= i0 || c.A == 0 {
		return
	}
	sc := p.Scale()
	stepPx := max(int(math.Round(float64(sc))), 1) // ~1 DIP in device pixels, exact on pixel edges
	vis := p.Visible()
	xStart := max(x(i0), vis.X)
	xEnd := min(x(i1), vis.X+vis.W)
	c0 := int(math.Ceil(float64(xStart*sc - 0.5)))
	c1 := int(math.Floor(float64(xEnd*sc - 0.5)))
	if c1 < c0 {
		return
	}
	cur := i0
	x0, t0, b0 := x(cur), top(cur), bottom(cur)
	x1, t1, b1 := x(cur+1), top(cur+1), bottom(cur+1)
	snap := func(v float32) float32 { return float32(math.Round(float64(v*sc))) / sc }
	startCol, endCol := -1, -1
	var ry0, ry1 float32
	flush := func() {
		if startCol >= 0 && ry1 > ry0 {
			rx := float32(startCol) / sc
			rw := float32(endCol+1)/sc - rx
			p.Fill(ui.Rect{X: rx, Y: ry0, W: rw, H: ry1 - ry0}, c, 0)
		}
		startCol = -1
	}
	for col := c0; col <= c1; col += stepPx {
		colEnd := min(col+stepPx-1, c1)
		xc := (float32(col+colEnd) + 1) * 0.5 / sc
		for cur+1 < i1 && x1 < xc {
			cur++
			x0, t0, b0 = x1, t1, b1
			x1, t1, b1 = x(cur+1), top(cur+1), bottom(cur+1)
		}
		if !finite(float64(t0)) || !finite(float64(b0)) || !finite(float64(t1)) || !finite(float64(b1)) {
			flush()
			continue
		}
		var yt, yb float32
		if x1 <= x0 {
			yt, yb = t1, b1
		} else {
			f := min(max((xc-x0)/(x1-x0), 0), 1)
			yt = t0 + (t1-t0)*f
			yb = b0 + (b1-b0)*f
		}
		y0, y1 := snap(min(yt, yb)), snap(max(yt, yb))
		if y1 <= y0 {
			flush()
			continue
		}
		if startCol >= 0 && y0 == ry0 && y1 == ry1 {
			endCol = colEnd
			continue
		}
		flush()
		startCol, endCol, ry0, ry1 = col, colEnd, y0, y1
	}
	flush()
}

// outline draws r's edges one device pixel (px) wide, inside it.
func outline(p *ui.Painter, r ui.Rect, px float32, c mygostyle.Color) {
	if r.W <= 2*px || r.H <= 2*px {
		p.Fill(r, c, 0)
		return
	}
	if c.A == 255 {
		p.Border(r, c, px, 0)
		return
	}
	// The two translucent edges at each corner overlap.
	p.Fill(ui.Rect{X: r.X, Y: r.Y, W: px, H: r.H}, c, 0)
	p.Fill(ui.Rect{X: r.X + r.W - px, Y: r.Y, W: px, H: r.H}, c, 0)
	p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: px}, c, 0)
	p.Fill(ui.Rect{X: r.X, Y: r.Y + r.H - px, W: r.W, H: px}, c, 0)
}

func pctText(v float64, d int) string {
	if math.Abs(v) < 0.5*math.Pow(10, -float64(d)) {
		return formatPrice(0, d) + "%"
	}
	return formatSigned(v, d) + "%"
}

// barRising is whether bars[i] counts as up: by its own move, or by the move
// from the last close (ignored for Heikin Ashi and Renko whose direction is
// defined by their own body).
func (a *application) barRising(bars []market.Bar, i int) bool {
	b := bars[i]
	if a.set.Chart.PrevClose && a.set.Chart.Type != "heikin" && a.set.Chart.Type != "renko" && i > 0 {
		return b.C >= bars[i-1].C
	}
	return b.C >= b.O
}

// rising is whether bar i counts as up: by its own move, or by the move from
// the last close.
func (a *application) rising(i int) bool {
	return a.barRising(a.bars, i)
}

// luma is a color's lightness, 0 black to 1 white.
func luma(c mygostyle.Color) float64 {
	return (0.2126*float64(c.R) + 0.7152*float64(c.G) + 0.0722*float64(c.B)) / 255
}

// onColor is text that reads on a label filled with c.
func onColor(c mygostyle.Color) mygostyle.Color {
	if luma(c) > 0.62 {
		return mygostyle.Hex("#131722")
	}
	return mygostyle.Hex("#ffffff")
}

// barInkColor is bars[i]'s color for what is drawn as a line or as text, which
// must show on the background: a body as light as a white background (or as
// dark as a black one) gives way to its border's color, then to the text's.
func (a *application) barInkColor(bars []market.Bar, i int, k palette) mygostyle.Color {
	k = k.withInk(&a.set.Chart, a.set.Chart.Background.or(k.bg))
	if a.barRising(bars, i) {
		return k.upInk
	}
	return k.downInk
}

// inkColor is bar i's color for what is drawn as a line or as text.
func (a *application) inkColor(i int, k palette) mygostyle.Color {
	return a.barInkColor(a.bars, i, k)
}

// scriptBarColors gives the color barcolor gives bar i, of the scripts
// shown, the last one's that colors it; nil when none colors a bar.
func (a *application) scriptBarColors() func(i int) (mygostyle.Color, bool) {
	type source struct {
		cols       []float64
		off, first int
		override   hexColor
	}
	var sources []source
	for n := range a.indicators {
		ind := &a.indicators[n]
		k, _ := kindOf(ind.Kind)
		if !a.indShown(ind) || k == nil || k.script == nil || len(k.script.Barcolors) == 0 {
			continue
		}
		s := a.seriesFor(ind)
		for j := range k.script.Barcolors {
			key := fmt.Sprintf("barcolor:%d", j)
			if s.vm == nil || j >= len(s.vm.BarColors) || ind.itemHidden(key) || s.off(key) {
				continue
			}
			override, _ := ind.drawColor(key)
			sources = append(sources, source{s.vm.BarColors[j], s.vm.BarColorOff[j], firstShown(s.vm, key), override})
		}
	}
	if len(sources) == 0 {
		return nil
	}
	return func(i int) (mygostyle.Color, bool) {
		for n := len(sources) - 1; n >= 0; n-- {
			src := sources[n]
			if j := i - src.off; j >= src.first && j < len(src.cols) {
				if c, ok := toColor(src.cols[j]); ok {
					if src.override.set() {
						c = mygostyle.Color(src.override)
					}
					return c, true
				}
			}
		}
		return mygostyle.Color{}, false
	}
}

func (a *application) barColor(i int, k palette) mygostyle.Color {
	if a.rising(i) {
		return k.up
	}
	return k.down
}

// midPixel is where the middle of the device pixel holding v is, at s device
// pixels a DIP: where a one-pixel line at v comes out sharp.
func midPixel(v, s float32) float32 { return (float32(math.Floor(float64(v*s))) + 0.5) / s }

// barStroke is how wide a wick and a bar's lines are drawn, as TradingView
// draws them: a point in whole device pixels, two on a Retina screen, where
// one device pixel read faint beside other charts (#76).
func barStroke(px float32) float32 { return max(px, float32(math.Floor(float64(1/px)))*px) }

// strokeCenter is where a stroke w wide is sharp about the pixel middle xc:
// there for an odd count of device pixels, on its left edge for an even one.
func strokeCenter(xc, w, px float32) float32 {
	if int(math.Round(float64(w/px)))%2 == 0 {
		return xc - px/2
	}
	return xc
}

// barCountdown holds the last price tag's geometry in chart coordinates.
// The axis label repaints on its own timer. Only bar expiry changes chart geometry.
type barCountdown struct {
	deadline int64
	y, size  float32
	ink      mygostyle.Color
	covered  bool
	coverY   float32
}

func (c barCountdown) paint(p *ui.Painter, axis ui.Rect, left int64) {
	paint := func() { label(p, axis.X+8, axis.Y+c.y, span(countdown(left), c.size, c.ink, 0), alignStart) }
	if !c.covered {
		paint()
		return
	}
	// The crosshair's price tag covers this part of the countdown.
	top := min(max(c.coverY-10, 0), axis.H)
	bottom := min(max(c.coverY+10, 0), axis.H)
	p.Clip(ui.Rect{X: axis.X, Y: axis.Y, W: axis.W, H: top}, 0, paint)
	p.Clip(ui.Rect{X: axis.X, Y: axis.Y + bottom, W: axis.W, H: axis.H - bottom}, 0, paint)
}

// Chart render state belongs to the UI thread. Bound retained histories and
// textures across closed windows and chart layouts.
type chartBaseKey struct {
	box                     ui.Rect
	style                   style
	palette                 palette
	view                    view
	scale                   prices
	bars                    barStamp
	model                   uint64
	dpi                     float32
	gen                     int
	sym, interval           string
	legend                  ui.Rect
	english, hidden, replay bool
	selection               int64
	active                  int
	ext                     extState
	gex                     time.Time
}

type chartOverlay struct {
	panes    []paneBox
	scales   []paneScale
	mapper   mapper
	ref      float64
	decimals int
}

func (o chartOverlay) paneScaleChanged() bool {
	for _, p := range o.scales {
		if scale := p.view.scale; scale.manual != p.sc.manual || scale.manual && scale != p.sc {
			return true
		}
	}
	return false
}

type chartRenderState struct {
	owner, layer ui.Element
	paintBase    func(*ui.Painter, ui.Rect)
	model        uint64
	hx, hy       float32
	over, active bool
	key          chartBaseKey
	overlay      chartOverlay
	timer        barCountdown
	paints       uint64
	anchors      map[int64]avwapMemo
	profiles     map[int64]vpvrMemo
	compares     []projectedCompare
}

var chartRenderStates = make(map[*cell]*chartRenderState)

func (c *cell) renderState() *chartRenderState {
	if state := chartRenderStates[c]; state != nil {
		return state
	}
	if len(chartRenderStates) >= 16 {
		for old, state := range chartRenderStates {
			if old.chartEl != state.owner || !state.owner.Valid() {
				delete(chartRenderStates, old)
			}
		}
	}
	state := &chartRenderState{}
	chartRenderStates[c] = state
	return state
}

var testChartCanvas bool

// The retained layer renders its canvas at the window's device scale and
// rebuilds after atlas growth. Canvas.Draw alone uses a scale-1 painter.
func (a *application) installChartLayer(c *cell, state *chartRenderState) {
	owner := c.chartEl
	state.owner, state.layer, state.active = owner, ui.Element{}, false
	a.chartContext.Post(func() {
		if !owner.Valid() || c.chartEl != owner {
			return
		}
		owner.Children(func() {
			state.paintBase = func(p *ui.Painter, r ui.Rect) {
				if !state.active {
					return
				}
				a.on(c, func() {
					state.timer = barCountdown{}
					state.overlay = a.drawChartBase(p, r, state.key.palette, 0, 0, false, &state.timer, true)
				})
				state.paints++
			}
			state.layer = ui.Box().Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Left(0), mygostyle.Right(0), mygostyle.Top(0), mygostyle.Bottom(0)).IgnoreInput(true).Draw(state.paintBase).Cache()
		})
		// Some previews and background feeds publish without bumping dataRevision.
		if a.uiReaders == nil {
			a.uiReaders = make(map[any]func())
		}
		a.uiReaders[state] = func() {
			if !owner.Valid() {
				delete(a.uiReaders, state)
				if chartRenderStates[c] == state {
					delete(chartRenderStates, c)
				}
				return
			}
			state.model++
		}
		owner.DrawOver(func(p *ui.Painter, r ui.Rect) {
			if !state.active || len(state.overlay.mapper.bars) == 0 {
				return
			}
			timer := state.timer
			a.on(c, func() {
				m, k := state.overlay.mapper, state.key.palette
				dot := false
				if a.creating != nil || len(a.set.Drawings[a.symbol]) > 0 {
					plot := ui.Rect{X: r.X, Y: r.Y, W: m.w, H: m.h}
					p.Clip(plot, 0, func() { dot = a.drawDrawingInteraction(p, plot, m, k, state.hx, state.hy, state.over) })
				}
				a.drawCrosshair(p, r, k, state.hx, state.hy, state.over, &timer, state.overlay)
				if dot {
					pointerDot(p, r.X+state.hx, r.Y+state.hy, k)
				}
			})
			if left := timer.deadline - p.Now().UnixMilli(); timer.deadline != 0 && left > 0 {
				timer.paint(p, ui.Rect{X: r.X + r.W - axisW, Y: r.Y, W: axisW, H: r.H}, left)
				p.RepaintAfter(time.Duration(left%1000+1) * time.Millisecond)
			}
		})
	})
}

func (a *application) drawChart(p *ui.Painter, r ui.Rect, k palette, hx, hy float32, over bool, timer *barCountdown) {
	if timer != nil && a.chartEl.Valid() && a.chartContext != nil {
		state := a.renderState()
		useLayer := testChartCanvas || p.Accelerated()
		if useLayer && state.owner != a.chartEl {
			a.installChartLayer(a.cell, state)
		}
		active := useLayer && state.layer.Valid() && a.canCacheChart(r, hy, over) && max(r.W, r.H)*p.Scale() < 8192
		if active {
			key := chartBaseKey{
				box: r, dpi: p.Scale(), model: state.model, style: a.set.Chart, palette: k,
				view: a.view, scale: a.scale, bars: a.barStamp(a.bars), gen: a.gen,
				sym: a.symbol, interval: a.interval, english: lang.English(),
				hidden: a.set.HideDrawings, replay: a.replay.active, selection: a.sel, active: a.active,
				ext: a.ext[a.symbol], gex: a.gex.report.at,
			}
			if key.style.HighLowMarks {
				key.legend = a.legendBox
			}
			state.hx, state.hy, state.over = hx, hy, over
			if !state.active || state.key != key || state.overlay.paneScaleChanged() || state.timer.deadline != 0 && p.Now().UnixMilli() >= state.timer.deadline {
				state.active, state.key = true, key
				state.layer.Draw(state.paintBase)
			}
			*timer = barCountdown{}
			return
		}
		if state.active {
			state.active = false
			state.layer.Draw(state.paintBase)
		}
	}
	overlay := a.drawChartBase(p, r, k, hx, hy, over, timer, false)
	if len(overlay.mapper.bars) > 0 {
		a.drawCrosshair(p, r, k, hx, hy, over, timer, overlay)
	}
}

func (a *application) canCacheChart(r ui.Rect, hy float32, over bool) bool {
	if r.W <= 0 || r.H <= 0 || (a.drag != dragNone && a.drag != dragMeasure && a.drag != dragCreate) || a.modalOpen() || a.realVisibleHere() {
		return false
	}
	if over && a.sepAt(hy) >= 0 {
		return false
	}
	// Paper orders and fills paint above the grips in the plot.
	if account, _ := a.paperShown(); account != nil && (a.creating != nil || len(a.set.Drawings[a.symbol]) > 0) {
		return false
	}
	for i := range a.indicators {
		if a.indShown(&a.indicators[i]) && a.indicators[i].Kind == "micro" {
			return false
		}
	}
	return true
}

func (a *application) drawChartBase(p *ui.Painter, r ui.Rect, k palette, hx, hy float32, over bool, timer *barCountdown, retained bool) chartOverlay {
	st := &a.set.Chart
	bottom := r.Y + r.H - timeH // the top of the time axis
	mainH, panes := a.layout(r.H - timeH)
	plot := ui.Rect{X: r.X, Y: r.Y, W: r.W - axisW, H: mainH}
	a.plotW, a.plotH, a.boxH = plot.W, plot.H, r.H
	s := p.Scale()
	a.dpi = s
	px := 1 / s
	// mid is the middle of the device pixel at v, where a one-pixel line is sharp.
	mid := func(v float32) float32 { return midPixel(v, s) }
	snap := func(v float32) float32 { return float32(math.Round(float64(v*s))) / s }
	p.Fill(r, st.Background.or(k.bg), 0)
	p.Line(mid(plot.X+plot.W), r.Y, mid(plot.X+plot.W), r.Y+r.H, px, k.line)
	p.Line(r.X, mid(bottom), r.X+r.W, mid(bottom), px, k.line)
	for i, pn := range panes {
		yy := mid(r.Y + pn.y)
		if a.drag == dragSep && a.sep == i || a.drag == dragNone && over && math.Abs(float64(hy-pn.y)) <= sepGrip {
			p.Fill(ui.Rect{X: r.X, Y: yy - 1.5, W: r.W, H: 3}, k.accent.Alpha(0.6), 0)
		} else {
			p.Line(r.X, yy, r.X+r.W, yy, px, k.line)
		}
	}
	bars, _ := a.displayBars()
	n := len(bars)
	if n == 0 || plot.W <= 0 || plot.H <= 0 {
		return chartOverlay{}
	}
	v := a.view
	a.clampView(&v, plot.W, n)
	from, to := v.span(plot.W, n)
	if to < from {
		return chartOverlay{}
	}
	// On a percent scale prices read as the move from the first bar in sight.
	ref := bars[from].C
	pct := st.Scale == "percent" && ref > 0
	cmps := a.projectCompares(bars, from, to, pct)
	bandTop, bandBottom := st.band()
	ax := axis{h: plot.H, top: bandTop, bottom: bandBottom, log: st.Scale == "log"}
	a.axis = ax
	sc := a.scale
	if !sc.manual || sc.hi <= sc.lo { // scaling itself, or held but not yet at any prices
		sc.lo, sc.hi = priceRange(bars[from : to+1])
		if !st.PriceOnly {
			sc.lo, sc.hi = a.overlayRange(from, to, sc.lo, sc.hi, ax.log)
		}
		sc.lo, sc.hi = compareRange(cmps, from, to, sc.lo, sc.hi, ax.log)
		sc.lo, sc.hi = a.intradayScale(bars, from, to, sc.lo, sc.hi)
		if sc.manual {
			a.scale = sc
		}
	}
	a.shown = sc
	dm := mapper{v: v, w: plot.W, h: plot.H, bars: bars, iv: a.intervalMs(), sc: sc, ax: ax}
	y := func(price float64) float32 { return plot.Y + sc.y(price, ax) }
	priceAt := func(py float32) float64 { return sc.at(py-plot.Y, ax) }
	last := bars[n-1]
	d := a.chartDecimals(last.C)
	ivMs := a.intervalMs()
	axisX := plot.X + plot.W + 8
	size, textCol := float32(st.TextSize), st.TextColor.or(k.muted)
	priceText := func(price float64) string {
		if pct {
			return pctText((price/ref-1)*100, 2)
		}
		return formatPrice(price, d)
	}

	// The labels on the price axis, which the round prices make way for: the
	// last price, taller with the time left until its bar closes by Binance's
	// clock, and the highest and lowest prices in sight.
	var taken [][2]float32
	showValue := st.LastPrice == "" || st.LastPrice == "value"
	showLine := st.LastPrice == "" || st.LastPrice == "line"
	ly := min(max(mid(y(last.C)), plot.Y+10), plot.Y+plot.H-24)
	now := p.Now().UnixMilli() + a.clock
	iv, _ := intervalOf(a.interval)
	closeAt := barClose(last.T, iv)
	// No countdown in a replay or Renko: bricks do not close on a fixed clock.
	running := showValue && st.Countdown && st.Type != "renko" && now >= last.T && now < closeAt && a.countsDown(ivMs) && !a.replay.active
	lh := float32(20)
	if running {
		lh = 34
	}
	basePrice := 0.0
	if st.Type == "baseline" {
		basePrice = baselineLevel(bars, from, to)
	}
	lastCol := a.barInkColor(bars, n-1, k)
	switch st.Type {
	case "line", "area":
		lastCol = st.Line.or(k.accent)
	case "baseline":
		ki := k.withInk(st, st.Background.or(k.bg))
		if last.C >= basePrice {
			lastCol = ki.upInk
		} else {
			lastCol = ki.downInk
		}
	}
	var fixed []fixedLabel // what the indicators' labels make way for
	if showValue {
		taken = append(taken, [2]float32{ly - 10, ly - 10 + lh})
		fixed = append(fixed, fixedLabel{ly - 10, ly - 10 + lh, ly})
	}
	hiI, loI := from, from
	for i := from; i <= to; i++ {
		if bars[i].H > bars[hiI].H {
			hiI = i
		}
		if bars[i].L < bars[loI].L {
			loI = i
		}
	}
	var extremes []float64
	if st.HighLow {
		for _, e := range []float64{bars[hiI].H, bars[loI].L} {
			if yy := mid(y(e)); yy >= plot.Y && yy <= plot.Y+plot.H {
				extremes = append(extremes, e)
				taken = append(taken, [2]float32{yy - 10, yy + 10})
				fixed = append(fixed, fixedLabel{yy - 10, yy + 10, yy})
			}
		}
	}
	// The alerts watching, their labels on the axis too.
	alerts := a.alertLevels(plot, func(v float64) float32 { return mid(y(v)) })
	for _, v := range alerts {
		yy := mid(y(v))
		taken = append(taken, [2]float32{yy - 10, yy + 10})
		fixed = append(fixed, fixedLabel{yy - 10, yy + 10, yy})
	}
	yMid := func(v float64) float32 { return mid(y(v)) }
	cmpTags := compareTags(cmps, from, to, yMid, priceText, pct, plot.Y, plot.Y+plot.H)
	tags := a.overlayTags(yMid, func(ind *indicator, k *indKind, v float64) string {
		if prec := ind.precision(k); prec >= 0 {
			return formatPrice(v, prec)
		}
		return priceText(v)
	}, plot.Y, plot.Y+plot.H, fixed, cmpTags...)
	taken = append(taken, tagSpans(tags)...)

	type mark struct {
		y    float32
		text string
	}
	var marks []mark
	count := max(int(plot.H/56), 2)
	pTop, pBottom := priceAt(plot.Y), priceAt(plot.Y+plot.H)
	if pct {
		ql, qh := (pBottom/ref-1)*100, (pTop/ref-1)*100
		qd := stepDecimals(niceStep(qh-ql, count))
		for _, q := range priceTicks(ql, qh, count, false) {
			marks = append(marks, mark{mid(y(ref * (1 + q/100))), pctText(q, qd)})
		}
	} else {
		for _, pr := range priceTicks(pBottom, pTop, count, ax.log) {
			marks = append(marks, mark{mid(y(pr)), formatPrice(pr, min(max(d, stepDecimals(pr)), 10))})
		}
	}
	hgrid, labelled := st.HorzColor.or(k.grid), float32(-1e9)
	for _, m := range marks {
		if m.y < plot.Y+8 || m.y > plot.Y+plot.H-8 {
			continue
		}
		if st.HorzGrid {
			p.Line(plot.X, m.y, plot.X+plot.W, m.y, px, hgrid)
		}
		if float32(math.Abs(float64(m.y-labelled))) < size+4 {
			continue
		}
		if st.NoOverlap && covered(m.y, taken) {
			continue
		}
		label(p, axisX, m.y, span(m.text, size, textCol, 0), alignStart)
		labelled = m.y
	}
	vgrid := st.VertColor.or(k.grid)
	for _, t := range timeTicks(bars, from, to, ivMs, v.spacing, st.loc(), st.Clock12) {
		xx := mid(plot.X + v.x(t.i, plot.W, n))
		if xx < plot.X+24 || xx > plot.X+plot.W-24 {
			continue
		}
		if st.VertGrid {
			p.Line(xx, plot.Y, xx, bottom, px, vgrid)
		}
		weight := 0
		if t.level >= 2 {
			weight = 600
		}
		label(p, xx, bottom+timeH/2, span(t.text, size, textCol, weight), alignCenter)
	}
	// Where each day begins: under a day's bars only, where a day has room to read.
	if st.Breaks && ivMs > 0 && ivMs < 86_400_000 && v.spacing*float32(86_400_000/ivMs) >= 24 {
		col, w, at := st.BreakColor.or(k.breaks()), float32(st.BreakWidth)*px, mid
		if st.BreakWidth%2 == 0 {
			at = snap // an even width is sharp on a pixel's edge
		}
		for _, b := range dayBreaks(bars, from, to, ivMs, a.dayOf()) {
			xx := at(plot.X + v.x(b.i, plot.W, n) + (b.frac-0.5)*v.spacing)
			if xx >= plot.X && xx <= plot.X+plot.W {
				dash(p, xx, plot.Y, xx, bottom, w, col, st.BreakStyle)
			}
		}
	}
	if st.Watermark {
		base, quote := a.names(a.symbol)
		iv, _ := intervalOf(a.interval)
		size := cmp.Or(st.WatermarkSize, watermarkSize)
		wm := ui.Span{Text: base + suffix(quote) + " · " + iv.name(), Style: mygostyle.Of(mygostyle.FontSize(float32(size)), mygostyle.FontWeight(700), mygostyle.TextColor(st.WatermarkColor.or(k.text.Alpha(0.07))))}

		w, h := paintTextSize(p, 0, wm)
		p.RichText(plot.X+(plot.W-w)/2, plot.Y+(plot.H-h)/2, 0, wm)
	}

	volCap := 0.0
	if st.Volume {
		volCap = volumeCap(bars[from : to+1])
	}
	bw := max(px, float32(math.Floor(float64(v.spacing*0.72*s)))/s)
	if w := int(math.Round(float64(bw * s))); w > 1 && w%2 == 0 {
		bw -= px // odd, so the wick runs down its middle
	}
	xAt := func(i int) float32 { return plot.X + v.x(i, plot.W, n) }
	// The volume takes the candles' colors, but one lost on the background
	// (white rising candles on white) gives way to the bars' own.
	bg := st.Background.or(k.bg)
	volUp, volDown := readable(k.up, mygostyle.Hex(barUp), bg, mygostyle.Hex(barUp)), readable(k.down, mygostyle.Hex(barDown), bg, mygostyle.Hex(barDown))
	p.Clip(plot, 0, func() {
		a.shadeSessions(p, plot, bars, from, to, func(i int) float32 { return mid(xAt(i)) }, v.spacing)
		for i := from; i <= to && volCap > 0; {
			xc := mid(plot.X + v.x(i, plot.W, n))
			vol, j := bars[i].V, i
			if v.spacing < px {
				for j+1 <= to && mid(plot.X+v.x(j+1, plot.W, n)) == xc {
					j++
					vol = max(vol, bars[j].V)
				}
			}
			h := float32(min(vol/volCap, 1)) * plot.H * 0.18
			c := volDown
			if a.barRising(bars, j) {
				c = volUp
			}
			r := ui.Rect{X: xc - bw/2, Y: plot.Y + plot.H - h, W: bw, H: h}
			if vol > volCap { // past the cap: stood at it, darker and topped in the full color
				p.Fill(r, c.Alpha(0.6), 0)
				p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: 2 * px}, c, 0)
			} else {
				p.Fill(r, c.Alpha(0.3), 0)
			}
			i = j + 1
		}
		a.drawVPVR(p, plot, bars, from, to, y, px, mid, snap)
		a.drawGEXBands(p, plot, y, k)
		a.drawUnderlays(canvas{p: p, r: plot, x: xAt, y: y, from: from, to: to, bw: bw, px: px, sp: v.spacing, mid: mid, k: k, main: true})
		a.drawLiqMap(p, plot, bars, xAt, v.spacing, y)
		a.drawBehind(p, plot, dm, k)
		if !a.drawIntraday(p, plot, bars, v, from, to, y, k) {
			a.drawBars(p, plot, k, bars, v, from, to, y, basePrice, bw, px, mid, snap)
		}
		a.drawOverlays(canvas{p: p, r: plot, x: xAt, y: y, from: from, to: to, bw: bw, px: px, sp: v.spacing, mid: mid, k: k, main: true,
			hx: r.X + hx, hy: r.Y + hy, over: over})
		a.drawLiqBubbles(p, plot, bars, from, to, xAt, y, k)
		drawCompares(p, cmps, xAt, y, from, to)
		a.drawGEXLevels(p, plot, y, mid, px, k)
		a.drawBookWalls(p, plot, y, k)
		if showLine {
			dash(p, plot.X, mid(y(last.C)), plot.X+plot.W, mid(y(last.C)), px, lastCol, "")
		}
		for _, e := range extremes {
			dash(p, plot.X, mid(y(e)), plot.X+plot.W, mid(y(e)), px, k.cross, "dotted")
		}
		for _, v := range alerts {
			dash(p, plot.X, mid(y(v)), plot.X+plot.W, mid(y(v)), px, k.amber, "")
		}
		if st.HighLowMarks {
			legend := a.legendBox // clear of it: TradingView's own lies on the legend
			legend.X, legend.Y = legend.X+r.X, legend.Y+r.Y
			for _, m := range []struct {
				i     int
				price float64
			}{{hiI, bars[hiI].H}, {loI, bars[loI].L}} {
				extremeMark(p, plot, mid(xAt(m.i)), snap(y(m.price)), span(priceText(m.price), size, k.text, 0), k.muted, px, legend)
			}
		}
		a.drawDrawings(p, plot, dm, k)
		if !retained {
			a.drawDrawingInteraction(p, plot, dm, k, hx, hy, over)
		}
		a.drawPaper(p, plot, bars, v, from, to, y, k, size, px, mid)
		a.drawRealTrading(p, plot, y, k)
	})

	drawTags(p, plot.X+plot.W, tags, size+0.5) // under the last price's label
	for _, e := range extremes {
		yy := mid(y(e))
		p.Fill(ui.Rect{X: plot.X + plot.W, Y: yy - 10, W: axisW, H: 20}, k.label, 2)
		label(p, axisX, yy, span(priceText(e), size+0.5, k.onLabel, 0), alignStart)
	}
	for _, v := range alerts {
		alertTag(p, plot.X+plot.W, mid(y(v)), span(priceText(v), size+0.5, alertInk, 0), k)
	}
	a.drawExtended(p, plot, axisX, y, mid, px, size, priceText)
	if showValue {
		p.Fill(ui.Rect{X: plot.X + plot.W, Y: ly - 10, W: axisW, H: lh}, lastCol, 2)
		label(p, axisX, ly, span(priceText(last.C), size+0.5, onColor(lastCol), 600), alignStart)
	}
	a.drawDrawingLabels(p, plot, dm, k, priceText, size, bottom)
	if running {
		if timer == nil { // static image export
			label(p, axisX, ly+14, span(countdown(closeAt-now), size, onColor(lastCol).Alpha(0.85), 0), alignStart)
		} else {
			*timer = barCountdown{deadline: closeAt - a.clock, y: ly + 14 - r.Y, size: size, ink: onColor(lastCol).Alpha(.85)}
		}
	}
	scales := make([]paneScale, len(panes))
	for i, pn := range panes {
		scales[i] = a.drawPane(p, ui.Rect{X: plot.X, Y: r.Y + pn.y, W: plot.W, H: pn.h}, &a.indicators[pn.idx], xAt, from, to, k, bw, px, mid)
	}

	return chartOverlay{panes, scales, dm, ref, d}
}

func (a *application) drawCrosshair(p *ui.Painter, r ui.Rect, k palette, hx, hy float32, over bool, timer *barCountdown, o chartOverlay) {
	st := &a.set.Chart
	m := o.mapper
	bars, v, n := m.bars, m.v, len(m.bars)
	plot := ui.Rect{X: r.X, Y: r.Y, W: m.w, H: m.h}
	if a.ruler.state != rulerOff {
		p.Clip(plot, 0, func() { a.drawMeasure(p, plot, m, k) })
	}
	bottom := r.Y + r.H - timeH
	axisX := plot.X + plot.W + 8
	size, px := float32(st.TextSize), 1/p.Scale()
	ivMs := m.iv
	panes, scales := o.panes, o.scales
	mid := func(y float32) float32 { return midPixel(y, p.Scale()) }
	y := func(pr float64) float32 { return plot.Y + m.y(pr) }
	priceAt := func(y float32) float64 { return m.sc.at(y-plot.Y, m.ax) }
	priceText := func(pr float64) string {
		if st.Scale == "percent" && o.ref > 0 {
			return pctText((pr/o.ref-1)*100, 2)
		}
		return formatPrice(pr, o.decimals)
	}
	coverTimer := func(y float32) {
		if timer != nil && timer.deadline != 0 && abs32(timer.y-(y-r.Y)) < 10+size {
			timer.covered, timer.coverY = true, y-r.Y
		}
	}

	// The crosshair runs down every pane; its line across, and the label on
	// the axis, are in the pane the pointer is in.
	if over && hx >= 0 && hx < plot.W && hy >= 0 && r.Y+hy < bottom {
		slot, t := a.hoverSlot(hx)
		cx, cy := mid(plot.X+v.x(slot, plot.W, n)), mid(r.Y+hy)
		cross := st.Cross.or(k.cross)
		dash(p, cx, plot.Y, cx, bottom, px, cross, st.CrossStyle)
		across := func(top, h float32, text string) {
			dash(p, plot.X, cy, plot.X+plot.W, cy, px, cross, st.CrossStyle)
			cly := min(max(cy, top+10), top+h-10) // the label stays on the axis
			coverTimer(cly)
			p.Fill(ui.Rect{X: plot.X + plot.W, Y: cly - 10, W: axisW, H: 20}, k.label, 2)
			label(p, axisX, cly, span(text, size+0.5, k.onLabel, 0), alignStart)
		}
		if cy < plot.Y+plot.H {
			across(plot.Y, plot.H, priceText(priceAt(cy)))
		}
		for i, pn := range panes {
			if top := r.Y + pn.y; cy >= top && cy < top+pn.h {
				ps := scales[i]
				across(top, pn.h, a.valueTextPrec(ps.k, ps.sc.at(cy-top, ps.ax), ps.prec))
			}
		}
		ts := span(st.crossTime(t, ivMs), size+0.5, k.onLabel, 0)
		w, _ := paintTextSize(p, 0, ts)
		bx := min(max(cx-w/2-8, plot.X), plot.X+plot.W-w-16)
		p.Fill(ui.Rect{X: bx, Y: bottom + 3, W: w + 16, H: timeH - 6}, k.label, 2)
		label(p, bx+8, bottom+timeH/2, ts, alignStart)
	}

	a.drawPicking(p, plot, bottom, v, k, size, hx, hy, over)

	// The crosshair on another chart of the layout: down this one at its
	// time, and across at its price on the same market.
	if i, ok := a.syncedSlot(); ok && !over {
		cx := mid(plot.X + v.x(i, plot.W, n))
		if cx < plot.X || cx > plot.X+plot.W {
			return
		}
		cross := st.Cross.or(k.cross)
		dash(p, cx, plot.Y, cx, bottom, px, cross, st.CrossStyle)
		if pr := a.cross.price; a.cross.from.symbol == a.symbol && !math.IsNaN(pr) {
			if cy := mid(y(pr)); cy >= plot.Y && cy <= plot.Y+plot.H {
				dash(p, plot.X, cy, plot.X+plot.W, cy, px, cross, st.CrossStyle)
				coverTimer(cy)
				p.Fill(ui.Rect{X: plot.X + plot.W, Y: cy - 10, W: axisW, H: 20}, k.label, 2)
				label(p, axisX, cy, span(priceText(pr), size+0.5, k.onLabel, 0), alignStart)
			}
		}
		ts := span(st.crossTime(timeAt(bars, float32(i), ivMs), ivMs), size+0.5, k.onLabel, 0)
		w, _ := paintTextSize(p, 0, ts)
		bx := min(max(cx-w/2-8, plot.X), plot.X+plot.W-w-16)
		p.Fill(ui.Rect{X: bx, Y: bottom + 3, W: w + 16, H: timeH - 6}, k.label, 2)
		label(p, bx+8, bottom+timeH/2, ts, alignStart)
	}
}

// extremeMark labels the wick's tip at x, y in plot with sp, on the right
// of it or, where the label would run off the plot, on the left, a short
// arrow pointing back at the tip. A label that would lie on the legend,
// avoid, goes to the other side or, there too, down below it. Off the plot,
// as on a scale held by hand, it is left out.
func extremeMark(p *ui.Painter, plot ui.Rect, x, y float32, sp ui.Span, line mygostyle.Color, px float32, avoid ui.Rect) {
	if y < plot.Y || y > plot.Y+plot.H {
		return
	}
	const gap, lead, pad = 3, 14, 4 // from the tip to the arrow, the arrow, the arrow to the text

	w, h := paintTextSize(p, 0, sp)
	reach := gap + lead + pad + w
	fits := func(dir float32) bool {
		if dir > 0 {
			return x+reach <= plot.X+plot.W-2
		}
		return x-reach >= plot.X+2
	}
	dir := float32(1)
	if !fits(1) && fits(-1) {
		dir = -1
	}
	ty := min(max(y, plot.Y+h/2+1), plot.Y+plot.H-h/2-1) // a tip by the edge keeps its text whole
	box := func(dir, ty float32) ui.Rect {
		x1 := x + dir*(gap+lead)
		if dir > 0 {
			return ui.Rect{X: min(x1+pad, plot.X+plot.W-2-w), Y: ty - h/2, W: w, H: h}
		}
		return ui.Rect{X: x1 - pad - w, Y: ty - h/2, W: w, H: h}
	}
	if meets(box(dir, ty), avoid) {
		switch below := avoid.Y + avoid.H + h/2 + 2; {
		case fits(-dir) && !meets(box(-dir, ty), avoid):
			dir = -dir
		case below <= plot.Y+plot.H-h/2-1:
			ty = below
		}
	}
	x0, x1 := x+dir*gap, x+dir*(gap+lead)
	var head ui.Path
	head.MoveTo(x0, y).LineTo(x0+dir*6, y-3.5).LineTo(x0+dir*6, y+3.5).Close()
	p.FillPath(&head, line)
	p.Line(x0+dir*5, y, x1, ty, px, line)
	if dir > 0 {
		label(p, min(x1+pad, plot.X+plot.W-2-w), ty, sp, alignStart)
	} else {
		label(p, x1-pad, ty, sp, alignEnd)
	}
}

func covered(y float32, taken [][2]float32) bool {
	for _, t := range taken {
		if y+8 > t[0] && y-8 < t[1] {
			return true
		}
	}
	return false
}

// drawBars draws bars from..to as the chart type has them, bw wide.
func (a *application) drawBars(p *ui.Painter, plot ui.Rect, k palette, bars []market.Bar, v view, from, to int, y func(float64) float32, basePrice float64, bw, px float32, mid, snap func(float32) float32) {
	st := &a.set.Chart
	n := len(bars)
	barCol := a.scriptBarColors()
	// bw is odd, centered on a pixel's middle; an even wick takes a body one
	// pixel narrower, so the wick still runs down its middle.
	stroke := min(barStroke(px), bw)
	bodyW := bw
	if int(math.Round(float64(stroke/px)))%2 == 0 {
		bodyW -= px
	}
	// candles draws bars from..to as candles, hollow or not.
	candles := func(from, to int) {
		for i := from; i <= to; {
			xc := mid(plot.X + v.x(i, plot.W, n))
			b, j := bars[i], i
			if v.spacing < px {
				for j+1 <= to && mid(plot.X+v.x(j+1, plot.W, n)) == xc {
					j++
					b.H, b.L, b.C = max(b.H, bars[j].H), min(b.L, bars[j].L), bars[j].C
				}
			}
			up := b.C >= b.O
			if a.set.Chart.PrevClose && st.Type != "heikin" && st.Type != "renko" && i > 0 {
				up = b.C >= bars[i-1].C
			}
			filled, edged := st.Body, st.Borders
			if st.Type == "hollow" { // colored by the last close, hollow when it closed higher than it opened
				up = i == 0 || b.C >= bars[i-1].C
				filled, edged = b.C < b.O, true
			}
			body, edge, wick := k.down, st.BorderDown.or(k.down), st.WickDown.or(k.down)
			if up {
				body, edge, wick = k.up, st.BorderUp.or(k.up), st.WickUp.or(k.up)
			}
			if barCol != nil {
				if c, ok := barCol(j); ok {
					body, edge, wick = c, c, c
				}
			}
			t, bt := snap(y(max(b.O, b.C))), snap(y(min(b.O, b.C)))
			cx := strokeCenter(xc, stroke, px)
			box := ui.Rect{X: cx - bodyW/2, Y: t, W: bodyW, H: max(bt-t, px)}
			if st.Wick {
				p.Line(cx, snap(y(b.H)), cx, box.Y, stroke, wick)
				p.Line(cx, box.Y+box.H, cx, snap(y(b.L)), stroke, wick)
			}
			if filled {
				p.Fill(box, body, 0)
			}
			if edged {
				outline(p, box, px, edge)
			}
			i = j + 1
		}
	}
	switch st.Type {
	case "line", "area":
		col := st.Line.or(k.accent)
		// One bar past each edge, so the line runs off the plot.
		i0, i1 := max(from-1, 0), min(to+1, n-1)
		x := func(i int) float32 { return plot.X + v.x(i, plot.W, n) }
		if st.Type == "area" && i0 <= i1 {
			points := make([][2]float32, i1-i0+1)
			for i := i0; i <= i1; i++ {
				points[i-i0] = [2]float32{x(i), y(bars[i].C)}
			}
			fillCurveGradient(p, points, plot.Y+plot.H, ui.LinearGradient{From: col.Alpha(0.28), To: col.Alpha(0.02), Angle: 180})
		}
		line := liner{p: p, w: 2, c: col}
		for i := i0; i <= i1; i++ {
			line.lineTo(x(i), y(bars[i].C))
		}
		line.flush()
	case "baseline":
		ki := k.withInk(st, st.Background.or(k.bg))
		drawBaseline(p, plot, bars, v, from, to, y, basePrice, ki.upInk, ki.downInk, k.muted.Alpha(0.6), px, mid)
	case "renko":
		for i := from; i <= to; i++ {
			b := bars[i]
			up := b.C >= b.O
			body, edge := k.down, st.BorderDown.or(k.down)
			if up {
				body, edge = k.up, st.BorderUp.or(k.up)
			}
			xc := plot.X + v.x(i, plot.W, n)
			left, right := snap(xc-v.spacing/2), snap(xc+v.spacing/2)
			t, bt := snap(y(max(b.O, b.C))), snap(y(min(b.O, b.C)))
			box := ui.Rect{X: left, Y: t, W: max(right-left, px), H: max(bt-t, px)}
			if st.Body {
				p.Fill(box, body, 0)
			}
			if st.Borders {
				outline(p, box, px, edge)
			}
		}
	case "bars":
		tick := max(px, float32(math.Floor(float64(v.spacing*0.36/px)))*px)
		for i := from; i <= to; {
			xc := mid(plot.X + v.x(i, plot.W, n))
			b, j := bars[i], i
			if v.spacing < px {
				for j+1 <= to && mid(plot.X+v.x(j+1, plot.W, n)) == xc {
					j++
					b.H, b.L, b.C = max(b.H, bars[j].H), min(b.L, bars[j].L), bars[j].C
				}
			}
			c := a.barInkColor(bars, j, k)
			if barCol != nil {
				if bc, ok := barCol(j); ok {
					c = bc
				}
			}
			cx := strokeCenter(xc, stroke, px)
			yo, yc := strokeCenter(mid(y(b.O)), stroke, px), strokeCenter(mid(y(b.C)), stroke, px)
			p.Line(cx, snap(y(b.H)), cx, snap(y(b.L)), stroke, c)
			p.Line(cx-tick, yo, cx, yo, stroke, c)
			p.Line(cx, yc, cx+tick, yc, stroke, c)
			i = j + 1
		}
	case "footprint":
		a.drawFootprint(p, plot, k, bars, v, from, to, y, px, snap, candles)
	default:
		candles(from, to)
	}
}

// legendSpans are the market's name and bar i read out, as the legend over
// the candles shows them: the bar under the crosshair, else the newest; the
// status line settings pick the parts.
func (a *application) legendSpans(k palette, i int) (title, spans []ui.Span) {
	st := &a.set.Chart
	bars, brickSize := a.displayBars()
	if len(bars) == 0 {
		return nil, nil
	}
	if i < 0 || i >= len(bars) {
		i = len(bars) - 1
	}
	b := bars[i]
	d := a.chartDecimals(bars[len(bars)-1].C)
	base, _ := a.names(a.symbol)
	if st.Title {
		iv, _ := intervalOf(a.interval)
		title = []ui.Span{
			{Text: base, Style: mygostyle.Of(mygostyle.FontSize(14), mygostyle.FontWeight(600), mygostyle.TextColor(k.text))},
			{Text: a.after(a.symbol), Style: mygostyle.Of(mygostyle.FontSize(12), mygostyle.TextColor(k.muted))},
			{Text: "  ·  " + iv.name() + "  ·  " + venue(a.symbol) + map[bool]string{true: " · RTH"}[a.rth()], Style: mygostyle.Of(mygostyle.FontSize(12), mygostyle.TextColor(k.muted))}}
		if !market.IsListed(a.symbol) { // a pair reads as one name: BTC/USDT
			title[1].Style = title[0].Style
		}
		if market.IsPerp(a.symbol) { // BTC/USDT, then 永续 and the funding
			_, quote := a.names(a.symbol)
			title[1].Text = suffix(quote)
			title = slices.Insert(title, 2, ui.Span{Text: " " + a.perpKind(a.symbol), Style: mygostyle.Of(mygostyle.FontSize(12), mygostyle.TextColor(k.muted))})
			if f := a.funding; a.fundingOf == a.symbol {
				left := max(f.Next-time.Now().UnixMilli(), 0) / 1000
				title = append(title, ui.Span{Text: lang.F("  ·  标记 %s  ·  资金费率 %+.4f%%  %02d:%02d:%02d",
					a.priceText(a.symbol, f.Mark), f.Rate*100, left/3600, left/60%60, left%60) + fundingText(f), Style: mygostyle.Of(mygostyle.FontSize(12), mygostyle.TextColor(k.muted))})
			}
		}
		if st.Type == "renko" && brickSize > 0 {
			title = append(title, ui.Span{Text: "  ·  " + lang.T("砖形图") + " " + formatPrice(brickSize, d), Style: mygostyle.Of(mygostyle.FontSize(12), mygostyle.TextColor(k.muted))})
		}
		if st.Type == "footprint" {
			if hint := a.fpHint(); hint != "" {
				title = append(title, ui.Span{Text: "  ·  " + hint, Style: mygostyle.Of(mygostyle.FontSize(12), mygostyle.TextColor(k.muted))})
			}
		}
	}
	if st.Values {
		col := a.barInkColor(bars, i, k)
		for _, f := range []struct {
			name string
			v    float64
		}{{"开", b.O}, {"高", b.H}, {"低", b.L}, {"收", b.C}} {
			spans = append(spans, ui.Span{Text: lang.T(f.name) + " ", Style: mygostyle.Of(mygostyle.FontSize(12), mygostyle.TextColor(k.muted))}, span(formatPrice(f.v, d)+"    ", 12, col, 0))
		}
	}
	if st.Change {
		prev := b.O
		if i > 0 {
			prev = bars[i-1].C
		}
		move, pct := b.C-prev, 0.0
		if prev != 0 {
			pct = move / prev * 100
		}
		spans = append(spans, span(formatSigned(move, d)+fmt.Sprintf(" (%+.2f%%)    ", pct), 12, k.move(move), 0))
	}
	if st.VolumeValue && hasVolume(a.symbol) {
		spans = append(spans, ui.Span{Text: lang.T("量") + " ", Style: mygostyle.Of(mygostyle.FontSize(12), mygostyle.TextColor(k.muted))}, span(formatVolume(b.V)+" "+a.volumeUnit(a.symbol), 12, k.text, 0))
	}
	return title, spans
}

func suffix(quote string) string {
	if quote == "" {
		return ""
	}
	return "/" + quote
}

// volumeCap is the volume the bars' volume stands up to: the bars' largest,
// unless that is more than volCapTimes their 95th percentile, as a burst of
// trade in a quiet night makes it. Then the cap is there, so the rest still
// read; on liquid markets the largest of 110 bars runs 2 to 5 times that
// percentile, so the cap seldom bites.
func volumeCap(bars []market.Bar) float64 {
	const volCapTimes = 4
	vols := make([]float64, len(bars))
	for i, b := range bars {
		vols[i] = b.V
	}
	slices.Sort(vols)
	if len(vols) == 0 {
		return 0
	}
	top, p95 := vols[len(vols)-1], vols[(len(vols)-1)*95/100]
	if p95 > 0 && top > p95*volCapTimes {
		return p95 * volCapTimes
	}
	return top
}
