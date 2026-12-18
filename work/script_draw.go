package main

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"weak"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/pine"
)

// The series updater replaces params when it runs and records the chart
// environment and tail even for scripts without inputs. A snapshot is shared
// by pane scaling, forced overlays and the drawing pass.
type pineDrawStamp struct {
	vm   weak.Pointer[pine.Machine]
	runs uint64
}

type pineDrawObjects struct {
	stamp     pineDrawStamp
	lines     []pine.Segment
	boxes     []pine.Box
	labels    []pine.Label
	fills     []pine.LineFill
	polylines []pine.Polyline
	tables    []pine.Table
}

var pineDrawCache = make(map[weak.Pointer[series]]*pineDrawObjects)

func (s *series) drawingObjects() *pineDrawObjects {
	key := pineDrawStamp{weak.Make(s.vm), s.vm.Runs()}
	id := weak.Make(s)
	if objects := pineDrawCache[id]; objects != nil && objects.stamp == key {
		return objects
	}
	if pineDrawCache[id] == nil && len(pineDrawCache)%64 == 63 {
		for old := range pineDrawCache {
			if old.Value() == nil {
				delete(pineDrawCache, old)
			}
		}
	}
	vm := s.vm
	objects := &pineDrawObjects{key, vm.Lines(), vm.Boxes(), vm.Labels(), vm.LineFills(), vm.Polylines(), vm.Tables()}
	pineDrawCache[id] = objects
	return objects
}

// Drawing what a Pine script works out: its backgrounds, fills, levels,
// plots in their styles and colors, which may change from bar to bar, and
// its shapes.

// canvas is where indicators are drawn in a frame, a pane or the candles',
// and how bars and values land on it.
type canvas struct {
	p        *ui.Painter
	r        ui.Rect
	x        func(int) float32
	y        func(float64) float32
	from, to int
	bw, px   float32
	sp       float32 // the room a bar takes
	mid      func(float32) float32
	k        palette
	main     bool // the candles': shapes go above and below them
	// The pointer, where it is over the chart (over).
	hx, hy float32
	over   bool
	// scriptPane is that the script drawn has a pane of its own: there go
	// its items but those forced over the candles.
	scriptPane bool
}

// holds is whether an item of the script drawn, forced over the candles or
// not, is drawn on cv.
func (cv canvas) holds(forced bool) bool { return onCandles(cv.scriptPane, forced) == cv.main }

// onCandles is whether an item of a script, with a pane of its own or not,
// is drawn over the candles: forced there or not.
func onCandles(pane, forced bool) bool { return !pane || forced }

func toColor(v float64) (mygostyle.Color, bool) {
	c, ok := packedColor(v)

	return mygostyle.RGBA(c[0], c[1], c[2], float32(c[3])/255), ok && c[3] > 0
}

// plotColor is plot j's color at bar i: as the settings have it, unless it
// changes from bar to bar, else as the script has it. ok is false for none.
func plotColor(ind *indicator, k *indKind, s *series, j, i int) (mygostyle.Color, bool) {
	if !k.plots[j].dynamic && j < len(ind.Colors) && ind.Colors[j].set() {
		return mygostyle.Color(ind.Colors[j]), true
	}
	if s == nil || s.vm == nil || j >= len(s.vm.PlotColors) || i < 0 || i >= len(s.vm.PlotColors[j]) {
		return mygostyle.Color{}, false
	}
	return toColor(s.vm.PlotColors[j][i])
}

// off is whether s's script leaves item key ("plot:0", "hline:1") out of
// the pane on this run, by its display as the inputs have it.
func (s *series) off(key string) bool { return !s.shows(key, pine.DisplayPane) }

// shows is whether s's script shows item key in where (pine.DisplayPane,
// pine.DisplayStatusLine, pine.DisplayPriceScale) on this run.
func (s *series) shows(key string, where int) bool {
	return s == nil || s.vm == nil || s.vm.Shows(key, where)
}

// firstShown is the first bar item key of vm's script is drawn on: of the
// newest show_last, else 0.
func firstShown(vm *pine.Machine, key string) int {
	if n, ok := vm.ShowLast[key]; ok {
		return max(vm.Bars()-n, 0)
	}
	return 0
}

// plotOff is whether plot j is not drawn: by the settings, or by s's script.
func plotOff(ind *indicator, k *indKind, s *series, j int) bool {
	return plotNotIn(ind, k, s, j, pine.DisplayPane)
}

// plotNotIn is whether plot j is not shown in where: off in the settings,
// or left out of where by its display.
func plotNotIn(ind *indicator, k *indKind, s *series, j, where int) bool {
	return ind.plotHidden(k, j) || !s.shows(fmt.Sprintf("plot:%d", j), where)
}

// plotShift is how many bars to the right plot j is drawn.
func plotShift(s *series, j int) int {
	if s == nil || s.vm == nil || j >= len(s.vm.PlotOffset) {
		return 0
	}
	return s.vm.PlotOffset[j]
}

// scriptWidth is plot j's line width, as set, else as the script has it.
func scriptWidth(ind *indicator, s *series, j int) float32 {
	if j < len(ind.Widths) && ind.Widths[j] >= 1 {
		return float32(ind.Widths[j])
	}
	if s != nil && s.vm != nil && j < len(s.vm.PlotWidth) && s.vm.PlotWidth[j] >= 1 {
		return float32(min(s.vm.PlotWidth[j], maxLineWidth))
	}
	return 1
}

// span is the bars of vals, drawn off to the right, that land from from to to,
// and one past each end.
func barSpan(n, from, to, off int) (int, int) {
	return max(from-1-off, 0), min(to+1-off, n-1)
}

// scriptRange widens lo and hi to the values in sight: the plots drawn, the
// levels, and the bases bars rise from.
func scriptRange(k *indKind, s *series, from, to int, lo, hi float64) (float64, float64) {
	return scriptRangeFor(nil, k, s, from, to, lo, hi, !k.pane)
}

// scriptRangeFor is scriptRange of ind's items drawn over the candles, main,
// or those in its pane.
func scriptRangeFor(ind *indicator, k *indKind, s *series, from, to int, lo, hi float64, main bool) (float64, float64) {
	if s == nil || s.vm == nil || s.vm.Err != nil {
		return lo, hi
	}
	sc := k.script
	for j, pl := range sc.Plots {
		if plotOff(ind, k, s, j) || j >= len(s.out) || onCandles(k.pane, pl.ForceOverlay) != main {
			continue
		}
		off := plotShift(s, j)
		vals := s.out[j]
		i0, i1 := max(from-off, firstShown(s.vm, fmt.Sprintf("plot:%d", j))), min(to-off, len(vals)-1)
		seen := false
		for i := i0; i <= i1; i++ {
			if v := vals[i]; !math.IsNaN(v) && !math.IsInf(v, 0) {
				lo, hi, seen = min(lo, v), max(hi, v), true
				if pl.OHLC() {
					cs := s.vm.PlotCandles[j]
					lo, hi = min(lo, cs.Low[i]), max(hi, cs.High[i])
				}
			}
		}
		if seen && (pl.Style == pine.StyleHistogram || pl.Style == pine.StyleColumns || pl.Style == pine.StyleArea || pl.Style == pine.StyleAreaBr) {
			lo, hi = min(lo, pl.Histbase), max(hi, pl.Histbase)
		}
	}
	for j := range sc.Hlines {
		if key := fmt.Sprintf("hline:%d", j); ind.itemHidden(key) || s.off(key) {
			continue
		}
		if v := s.vm.HlinePrice[j]; !math.IsNaN(v) && k.pane && !main {
			lo, hi = min(lo, v), max(hi, v)
		}
	}
	for j, sh := range sc.Shapes {
		key := fmt.Sprintf("shape:%d", j)
		if ind.shapeLoc(j, sh) != pine.LocAbsolute || ind.itemHidden(key) || s.off(key) || onCandles(k.pane, sh.ForceOverlay) != main {
			continue
		}
		off := s.vm.ShapeOff[j]
		vals := s.vm.ShapeVals[j]
		for i := max(from-off, firstShown(s.vm, key)); i <= min(to-off, len(vals)-1); i++ {
			if v := vals[i]; !math.IsNaN(v) {
				lo, hi = min(lo, v), max(hi, v)
			}
		}
	}
	if k.pane && !main {
		if !ind.itemHidden("polylines") {
			for _, pl := range s.drawingObjects().polylines {
				if pl.Overlay {
					continue
				}
				left, right := pl.Points[0].Bar, pl.Points[0].Bar
				low, high := pl.Points[0].Price, pl.Points[0].Price
				for _, p := range pl.Points[1:] {
					left, right = min(left, p.Bar), max(right, p.Bar)
					low, high = min(low, p.Price), max(high, p.Price)
				}
				if left <= to && right >= from {
					lo, hi = min(lo, low), max(hi, high)
				}
			}
		}
		if !ind.itemHidden("linefills") {
			for _, f := range s.drawingObjects().fills {
				if _, ok := toColor(f.Color); !ok || f.First.Overlay || !f.First.HasEndpoints() || !f.Second.HasEndpoints() {
					continue
				}
				left := extendsLeft(f.First) && extendsLeft(f.Second)
				right := extendsRight(f.First) && extendsRight(f.Second)
				if !left && min(f.First.X1, f.First.X2, f.Second.X1, f.Second.X2) > to ||
					!right && max(f.First.X1, f.First.X2, f.Second.X1, f.Second.X2) < from {
					continue
				}
				for _, line := range []pine.Segment{f.First, f.Second} {
					lo, hi = min(lo, line.Y1, line.Y2), max(hi, line.Y1, line.Y2)
					if line.X1 == line.X2 {
						continue
					}
					slope := (line.Y2 - line.Y1) / float64(line.X2-line.X1)
					if left && from < min(line.X1, line.X2) {
						v := line.Y1 + float64(from-line.X1)*slope
						lo, hi = min(lo, v), max(hi, v)
					}
					if right && to > max(line.X1, line.X2) {
						v := line.Y1 + float64(to-line.X1)*slope
						lo, hi = min(lo, v), max(hi, v)
					}
				}
			}
		}
	}
	return lo, hi
}

// drawScript draws what ind's script worked out on cv.
func (a *application) drawScript(cv canvas, ind *indicator, k *indKind, s *series) {
	if s == nil || s.vm == nil || s.vm.Err != nil || k.script == nil {
		return
	}
	vm, sc, p := s.vm, k.script, cv.p
	cv.scriptPane = k.pane
	// Backgrounds, behind everything.
	for j := range sc.Bgs {
		key := fmt.Sprintf("bg:%d", j)
		if ind.itemHidden(key) || s.off(key) || !cv.holds(sc.Bgs[j].ForceOverlay) {
			continue
		}
		cols, off := vm.BgColors[j], vm.BgOff[j]
		for i := max(cv.from-off, firstShown(vm, key)); i <= min(cv.to-off, len(cols)-1); i++ {
			c, ok := toColor(drawColorOf(ind, key, cols[i]))
			if !ok {
				continue
			}
			x0 := cv.x(i+off) - cv.sp/2
			p.Fill(ui.Rect{X: x0, Y: cv.r.Y, W: cv.sp, H: cv.r.H}, c, 0)
		}
	}
	for j, f := range sc.Fills {
		if key := fmt.Sprintf("fill:%d", j); ind.itemHidden(key) || s.off(key) || !cv.holds(!f.Levels && sc.Plots[f.A].ForceOverlay) {
			continue
		}
		drawFill(cv, vm, ind, j, f)
	}
	if !ind.itemHidden("linefills") {
		drawLineFills(cv, ind, s.drawingObjects().fills)
	}
	for j, h := range sc.Hlines {
		key := fmt.Sprintf("hline:%d", j)
		if ind.itemHidden(key) || s.off(key) || !cv.holds(false) {
			continue
		}
		v := vm.HlinePrice[j]
		if math.IsNaN(v) {
			continue
		}
		c, ok := toColor(drawColorOf(ind, key, vm.HlineColor[j]))
		if !ok {
			continue
		}
		pattern := map[int]string{pine.LineSolid: "solid", pine.LineDashed: "", pine.LineDotted: "dotted"}[h.Style]
		yy := cv.mid(cv.y(v))
		dash(p, cv.r.X, yy, cv.r.X+cv.r.W, yy, float32(max(h.Width, 1))*cv.px, c, pattern)
	}
	// The bars and areas first, behind the lines, which they would cut.
	for pass := 0; pass < 2; pass++ {
		for j, pl := range sc.Plots {
			if plotOff(ind, k, s, j) || j >= len(s.out) || !cv.holds(pl.ForceOverlay) {
				continue
			}
			bars := pl.Style == pine.StyleColumns || pl.Style == pine.StyleHistogram || pl.Style == pine.StyleArea || pl.Style == pine.StyleAreaBr || pl.OHLC()
			if bars != (pass == 0) {
				continue
			}
			a.drawPlot(cv, ind, k, s, j, pl)
		}
	}
	for j, sh := range sc.Shapes {
		if key := fmt.Sprintf("shape:%d", j); ind.itemHidden(key) || s.off(key) || !cv.holds(sh.ForceOverlay) {
			continue
		}
		drawShapes(cv, ind, s, j, sh)
	}
	// The objects, boxes under lines under labels, as TradingView stacks them.
	if !ind.itemHidden("polylines") {
		drawPolylines(cv, ind, s.drawingObjects().polylines)
	}
	if !ind.itemHidden("boxes") {
		drawBoxes(cv, ind, s)
	}
	if !ind.itemHidden("lines") {
		drawLines(cv, ind, s)
	}
	if !ind.itemHidden("labels") {
		drawLabels(cv, ind, s)
	}
	if !ind.itemHidden("tables") {
		drawTables(cv, ind, s.drawingObjects().tables)
	}
	if vm.Strategy != nil && cv.main {
		a.drawStrategyTrades(cv, s, vm.Strategy)
	}
}

// drawStrategyTrades draws Pine strategy trade execution triangles, exit
// markers, dotted trade connecting lines, and the active open position line.
func (a *application) drawStrategyTrades(cv canvas, s *series, res *pine.StrategyResult) {
	if res == nil || (len(res.Trades) == 0 && res.PosSide == 0) {
		return
	}
	p, r, k := cv.p, cv.r, cv.k
	bg := a.set.Chart.Background.or(k.bg)
	halo := bg.Alpha(0.85)

	drawDiamond := func(cx, cy float32, col mygostyle.Color) {
		const rad = float32(3.5)
		var outer ui.Path
		outer.MoveTo(cx, cy-rad-1).LineTo(cx+rad+1, cy).LineTo(cx, cy+rad+1).LineTo(cx-rad-1, cy).Close()
		p.FillPath(&outer, halo)
		var d ui.Path
		d.MoveTo(cx, cy-rad).LineTo(cx+rad, cy).LineTo(cx, cy+rad).LineTo(cx-rad, cy).Close()
		p.FillPath(&d, col)
	}

	for _, tr := range res.Trades {
		connCol := k.up
		if tr.PnL < 0 {
			connCol = k.down
		}
		if tr.EntryBar <= cv.to && tr.ExitBar >= cv.from {
			ex, ey := cv.mid(cv.x(tr.EntryBar)), cv.mid(cv.y(tr.Entry))
			xx, xy := cv.mid(cv.x(tr.ExitBar)), cv.mid(cv.y(tr.Exit))
			strokeLine(p, ex, ey, xx, xy, max(cv.px, 1.25), connCol.Alpha(0.55), lineDotted)
		}
		if tr.EntryBar >= cv.from && tr.EntryBar <= cv.to {
			ex := cv.mid(cv.x(tr.EntryBar))
			if tr.Side > 0 {
				tip := min(cv.y(barLow(s, tr.EntryBar))+4, r.Y+r.H-11)
				replayTriangle(p, ex, tip, true, k.up, halo)
			} else {
				tip := max(cv.y(barHigh(s, tr.EntryBar))-4, r.Y+11)
				replayTriangle(p, ex, tip, false, k.down, halo)
			}
		}
		if tr.ExitBar >= cv.from && tr.ExitBar <= cv.to {
			xx, xy := cv.mid(cv.x(tr.ExitBar)), cv.mid(cv.y(tr.Exit))
			if xy >= r.Y-4 && xy <= r.Y+r.H+4 {
				drawDiamond(xx, xy, connCol)
			}
		}
	}

	if res.PosSide == 0 {
		return
	}
	posCol := k.up
	sideLabel := lang.T("多")
	if res.PosSide < 0 {
		posCol = k.down
		sideLabel = lang.T("空")
	}
	if res.PosEntryBar >= cv.from && res.PosEntryBar <= cv.to {
		ex := cv.mid(cv.x(res.PosEntryBar))
		if res.PosSide > 0 {
			tip := min(cv.y(barLow(s, res.PosEntryBar))+4, r.Y+r.H-11)
			replayTriangle(p, ex, tip, true, k.up, halo)
		} else {
			tip := max(cv.y(barHigh(s, res.PosEntryBar))-4, r.Y+11)
			replayTriangle(p, ex, tip, false, k.down, halo)
		}
	}
	ey := cv.mid(cv.y(res.PosAvgPrice))
	if ey >= r.Y && ey <= r.Y+r.H {
		x0 := max(r.X, cv.x(res.PosEntryBar))
		if x0 < r.X+r.W {
			dash(p, x0, ey, r.X+r.W, ey, max(cv.px, 1.25), posCol.Alpha(0.85), "")
		}
		sp := span(sideLabel+" "+a.commaPrice(a.symbol, res.PosAvgPrice), 11, onColor(posCol), 600)
		tw, _ := paintTextSize(p, 0, sp)
		pw, ph := tw+12, float32(19)
		rx := max(r.X+8, r.X+r.W-pw-8)
		ry := min(max(ey-ph/2, r.Y+4), r.Y+r.H-ph-4)
		p.Fill(ui.Rect{X: rx, Y: ry, W: pw, H: ph}, posCol, 3)
		label(p, rx+6, ry+ph/2, sp, alignStart)
	}
}

// strokeStyle is a Pine line style as the drawings' strokeLine takes it.
func strokeStyle(style int) int {
	switch style {
	case pine.LineDashed:
		return lineDashed
	case pine.LineDotted:
		return lineDotted
	}
	return lineSolid
}

// drawColorOf replaces v with the color set for a script's drawing object
// layer, keeping v where the script gave none.
func drawColorOf(ind *indicator, key string, v float64) float64 {
	h, ok := ind.drawColor(key)
	if !ok {
		return v
	}
	return replaceColor(v, h)
}

// replaceColor is v in h's color where v has one; v itself where it has none.
func replaceColor(v float64, h hexColor) float64 {
	if _, _, _, _, valid := pine.Unpack(v); !valid {
		return v
	}
	return pine.Pack(h.R, h.G, h.B, h.A)
}

func drawLineFills(cv canvas, ind *indicator, fills []pine.LineFill) {
	for _, f := range fills {
		if !cv.holds(f.First.Overlay) {
			continue
		}
		c, ok := toColor(drawColorOf(ind, "linefills", f.Color))
		if !ok || !f.First.HasEndpoints() || !f.Second.HasEndpoints() {
			continue
		}
		a, b := lineFillEdge(cv, f.First), lineFillEdge(cv, f.Second)
		left, right := a.left && b.left, a.right && b.right
		if !left && max(a.end.X, b.end.X) < cv.r.X || !right && min(a.start.X, b.start.X) > cv.r.X+cv.r.W {
			continue
		}
		if left {
			x := min(cv.r.X, a.start.X, b.start.X)
			a.start, b.start = a.at(x, min(cv.r.Y, a.start.Y)), b.at(x, min(cv.r.Y, b.start.Y))
		}
		if right {
			x := max(cv.r.X+cv.r.W, a.end.X, b.end.X)
			a.end, b.end = a.at(x, max(cv.r.Y+cv.r.H, a.end.Y)), b.at(x, max(cv.r.Y+cv.r.H, b.end.Y))
		}
		var path ui.Path
		path.MoveTo(a.start.X, a.start.Y).LineTo(a.end.X, a.end.Y).
			LineTo(b.end.X, b.end.Y).LineTo(b.start.X, b.start.Y).Close()
		cv.p.FillPath(&path, c)
	}
}

type fillEdge struct {
	start, end  ui.Point
	left, right bool
}

func extendsLeft(l pine.Segment) bool {
	return l.Extend == pine.ExtendLeft || l.Extend == pine.ExtendBoth
}
func extendsRight(l pine.Segment) bool {
	return l.Extend == pine.ExtendRight || l.Extend == pine.ExtendBoth
}

func lineFillEdge(cv canvas, l pine.Segment) fillEdge {
	e := fillEdge{
		start: ui.Point{X: cv.x(l.X1), Y: cv.y(l.Y1)}, end: ui.Point{X: cv.x(l.X2), Y: cv.y(l.Y2)},
		left: extendsLeft(l), right: extendsRight(l),
	}
	if e.start.X > e.end.X || e.start.X == e.end.X && e.start.Y > e.end.Y {
		if e.start.X == e.end.X {
			e.left, e.right = e.right, e.left
		}
		e.start, e.end = e.end, e.start
	}
	return e
}

// at extends the edge to the given x, or y when the edge is vertical.
func (e fillEdge) at(x, y float32) ui.Point {
	if e.start.X == e.end.X {
		return ui.Point{X: e.start.X, Y: y}
	}
	t := (x - e.start.X) / (e.end.X - e.start.X)
	return ui.Point{X: x, Y: e.start.Y + t*(e.end.Y-e.start.Y)}
}

func drawPolylines(cv canvas, ind *indicator, polylines []pine.Polyline) {
	for _, pl := range polylines {
		if !cv.holds(pl.Overlay) {
			continue
		}
		pts := make([]ui.Point, 0, len(pl.Points))
		for _, pt := range pl.Points {
			y := cv.y(pt.Price)
			if !math.IsNaN(float64(y)) && !math.IsInf(float64(y), 0) {
				pts = append(pts, ui.Point{X: cv.x(pt.Bar), Y: y})
			}
		}
		n := len(pts)
		if n < 2 {
			continue
		}
		at := func(i int) ui.Point {
			if pl.Closed {
				return pts[(i+n)%n]
			}
			return pts[min(max(i, 0), n-1)]
		}
		var path ui.Path
		path.MoveTo(pts[0].X, pts[0].Y)
		end := n - 1
		if pl.Closed && pl.Curved {
			end = n
		}
		for i := 0; i < end; i++ {
			b := at(i + 1)
			if !pl.Curved {
				path.LineTo(b.X, b.Y)
				continue
			}
			// Convert this Catmull-Rom segment to a cubic Bézier.
			prev, a, next := at(i-1), at(i), at(i+2)
			path.CubeTo(a.X+(b.X-prev.X)/6, a.Y+(b.Y-prev.Y)/6,
				b.X-(next.X-a.X)/6, b.Y-(next.Y-a.Y)/6, b.X, b.Y)
		}
		if pl.Closed {
			path.Close()
		}
		if c, ok := toColor(pl.FillColor); ok {
			if h, has := ind.drawColor("polylines-fill"); has {
				c = mygostyle.Color(h)
			}
			cv.p.FillPath(&path, c)
		}
		if c, ok := toColor(drawColorOf(ind, "polylines", pl.LineColor)); ok {
			w := float32(min(max(pl.LineWidth, 1), 10))
			switch pl.LineStyle {
			case pine.LineDashed:
				path.Dash(0, max(4, 3*w), max(3, 2*w))
			case pine.LineDotted:
				path.Dash(0, w, max(2, 1.6*w))
			}
			cv.p.StrokePath(&path, w, c)
			if pl.LineStyle == pine.LineArrowLeft || pl.LineStyle == pine.LineArrowBoth {
				arrowHead(cv.p, pts[1].X, pts[1].Y, pts[0].X, pts[0].Y, w, c)
			}
			if pl.LineStyle == pine.LineArrowRight || pl.LineStyle == pine.LineArrowBoth {
				arrowHead(cv.p, pts[n-2].X, pts[n-2].Y, pts[n-1].X, pts[n-1].Y, w, c)
			}
		}
	}
}

func drawLines(cv canvas, ind *indicator, s *series) {
	p, r := cv.p, cv.r
	for _, l := range s.drawingObjects().lines {
		if !cv.holds(l.Overlay) {
			continue
		}
		c, ok := toColor(drawColorOf(ind, "lines", l.Color))
		if !ok || !l.HasEndpoints() {
			continue
		}
		left, right := extendsLeft(l), extendsRight(l)
		lo, hi := min(l.X1, l.X2), max(l.X1, l.X2)
		if hi < cv.from-1 && !right || lo > cv.to+1 && !left {
			continue
		}
		x0, y0, x1, y1 := cv.x(l.X1), cv.y(l.Y1), cv.x(l.X2), cv.y(l.Y2)
		if math.IsNaN(float64(y0)) || math.IsNaN(float64(y1)) {
			continue
		}
		ax0, ay0, ax1, ay1 := x0, y0, x1, y1 // where the arrows point, before the line runs on
		if x1 < x0 {                         // left and right are on the screen
			left, right = right, left
		}
		if right {
			x1, y1 = far(x0, y0, x1, y1)
		}
		if left {
			x0, y0 = far(x1, y1, x0, y0)
		}
		if left || right { // kept to the pane, so that it is drawn in a few pieces
			if t0, t1 := clipSeg(x0, y0, x1, y1, r.X-4, r.Y-4, r.X+r.W+4, r.Y+r.H+4); t1 > t0 {
				dx, dy := x1-x0, y1-y0
				x0, y0, x1, y1 = x0+dx*t0, y0+dy*t0, x0+dx*t1, y0+dy*t1
			}
		}
		w := float32(min(max(l.Width, 1), 10))
		strokeLine(p, x0, y0, x1, y1, w, c, strokeStyle(l.Style))
		if l.Style == pine.LineArrowLeft || l.Style == pine.LineArrowBoth {
			arrowHead(p, ax1, ay1, ax0, ay0, w, c)
		}
		if l.Style == pine.LineArrowRight || l.Style == pine.LineArrowBoth {
			arrowHead(p, ax0, ay0, ax1, ay1, w, c)
		}
	}
}

// arrowHead is an arrow's head at x1, y1, pointing on from x0, y0.
func arrowHead(p *ui.Painter, x0, y0, x1, y1, w float32, c mygostyle.Color) {
	dx, dy := x1-x0, y1-y0
	n := float32(math.Hypot(float64(dx), float64(dy)))
	if n == 0 {
		return
	}
	dx, dy = dx/n, dy/n
	size := 6 + 2*w
	bx, by := x1-dx*size, y1-dy*size
	var path ui.Path
	p.FillPath(path.MoveTo(x1, y1).LineTo(bx-dy*size/2, by+dx*size/2).LineTo(bx+dy*size/2, by-dx*size/2).Close(), c)
}

// drawBoxes draws the boxes the script left: the background, the border,
// and the text where its alignment puts it.
func drawBoxes(cv canvas, ind *indicator, s *series) {
	p, r := cv.p, cv.r
	for _, b := range s.drawingObjects().boxes {
		if !cv.holds(b.Overlay) {
			continue
		}
		b.Bg, b.Border = drawColorOf(ind, "boxes", b.Bg), drawColorOf(ind, "boxes", b.Border)
		left, right := b.Extend == pine.ExtendLeft || b.Extend == pine.ExtendBoth, b.Extend == pine.ExtendRight || b.Extend == pine.ExtendBoth
		lo, hi := min(b.Left, b.Right), max(b.Left, b.Right)
		if hi < cv.from-1 && !right || lo > cv.to+1 && !left {
			continue
		}
		x0, x1 := cv.x(lo), cv.x(hi)
		y0, y1 := cv.y(max(b.Top, b.Bottom)), cv.y(min(b.Top, b.Bottom))
		if math.IsNaN(float64(y0)) || math.IsNaN(float64(y1)) {
			continue
		}
		if left {
			x0 = r.X - 4
		}
		if right {
			x1 = r.X + r.W + 4
		}
		box := ui.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
		if bg, ok := toColor(b.Bg); ok {
			p.Fill(box, bg, 0)
		}
		if bc, ok := toColor(b.Border); ok && b.BorderWidth > 0 {
			strokeBox(p, box, float32(min(b.BorderWidth, 10)), bc, strokeStyle(b.BorderStyle))
		}
		if b.Text != "" {
			textIn(p, scriptText(p, b.Text, b.TextColor, b.TextSize), box, b.HAlign, b.VAlign, 4, 4)
		}
	}
}

// scriptLines are a script's text, line by line, in its color and size,
// and how wide and high they are; none when its color is none.
type scriptLines struct {
	spans []ui.Span
	w, h  float32
}

func scriptText(p *ui.Painter, text string, color float64, size int) scriptLines {
	tc, ok := toColor(color)
	if !ok || text == "" {
		return scriptLines{}
	}
	fs := labelFontSize(size)
	var out scriptLines
	for _, ln := range strings.Split(text, "\n") {
		sp := span(ln, fs, tc, 0)

		w, h := paintTextSize(p, 0, sp)
		out.spans, out.w, out.h = append(out.spans, sp), max(out.w, w), out.h+h
	}
	return out
}

// textIn writes lines in box, aligned as the script says, padX and padY
// in from its edges, cut off at them.
func textIn(p *ui.Painter, lines scriptLines, box ui.Rect, halign, valign int, padX, padY float32) {
	y := box.Y + (box.H-lines.h)/2
	switch valign {
	case pine.AlignTop:
		y = box.Y + padY
	case pine.AlignBottom:
		y = box.Y + box.H - padY - lines.h
	}
	p.Clip(box, 0, func() {
		for _, sp := range lines.spans {
			w, h := paintTextSize(p, 0, sp)
			x := box.X + (box.W-w)/2
			switch halign {
			case pine.AlignLeft:
				x = box.X + padX
			case pine.AlignRight:
				x = box.X + box.W - padX - w
			}
			p.RichText(x, y, 0, sp)
			y += h
		}
	})
}

// tableMargin, tablePadX and tablePadY are the room between a table and
// its pane's edges, and between a cell's edges and its text.
const tableMargin, tablePadX, tablePadY = 8, 6, 3

// drawTables draws the tables the script left, over everything else of
// it: at each place on the pane the newest, which would cover the others,
// as a script making one on every bar has them.
func drawTables(cv canvas, ind *indicator, tables []pine.Table) {
	var drawn [9]bool
	for _, t := range slices.Backward(tables) {
		at := min(max(t.Position, 0), 8)
		if cv.holds(t.Overlay) && !drawn[at] {
			drawn[at] = true
			drawTable(cv.p, cv.r, t, ind)
		}
	}
}

// drawTable draws t on pane r: its columns as wide and its rows as high as
// their widest and highest cell, those of merged cells widening the last
// they span when they need more; a cell given a width or a height takes
// that percent of the pane.
func drawTable(p *ui.Painter, r ui.Rect, t pine.Table, ind *indicator) {
	if t.Cols <= 0 || t.Rows <= 0 {
		return
	}
	if h, ok := ind.drawColor("tables"); ok {
		t.Bg = replaceColor(t.Bg, h)
		t.Frame = replaceColor(t.Frame, h)
		t.Border = replaceColor(t.Border, h)
		t.Cells = slices.Clone(t.Cells)
		for i := range t.Cells {
			t.Cells[i].Bg = replaceColor(t.Cells[i].Bg, h)
		}
	}
	frame, border := float32(0), float32(0)
	frameCol, hasFrame := toColor(t.Frame)
	if hasFrame && t.FrameWidth > 0 {
		frame = float32(min(t.FrameWidth, 10))
	}
	borderCol, hasBorder := toColor(t.Border)
	if hasBorder && t.BorderWidth > 0 {
		border = float32(min(t.BorderWidth, 10))
	}
	// merged is, by cell, the merge it is in, -1 for none.
	merged := make([]int, t.Cols*t.Rows)
	for i := range merged {
		merged[i] = -1
	}
	for mi, g := range t.Merges {
		for row := g.Row0; row <= g.Row1; row++ {
			for col := g.Col0; col <= g.Col1; col++ {
				merged[row*t.Cols+col] = mi
			}
		}
	}
	texts := make([]scriptLines, len(t.Cells))
	sizeOf := func(i int) (float32, float32) {
		c := t.Cells[i]
		if !c.Set {
			return 0, 0
		}
		texts[i] = scriptText(p, c.Text, c.TextColor, c.TextSize)
		w, h := texts[i].w+2*tablePadX, texts[i].h+2*tablePadY
		if c.Width > 0 {
			w = float32(c.Width) / 100 * r.W
		}
		if c.Height > 0 {
			h = float32(c.Height) / 100 * r.H
		}
		return w, h
	}
	colW, rowH := make([]float32, t.Cols), make([]float32, t.Rows)
	for i := range t.Cells {
		if merged[i] < 0 {
			w, h := sizeOf(i)
			colW[i%t.Cols], rowH[i/t.Cols] = max(colW[i%t.Cols], w), max(rowH[i/t.Cols], h)
		}
	}
	spanOf := func(sizes []float32, from, to int) float32 {
		var s float32
		for _, v := range sizes[from : to+1] {
			s += v
		}
		return s + border*float32(to-from)
	}
	for _, g := range t.Merges {
		w, h := sizeOf(g.Row0*t.Cols + g.Col0)
		colW[g.Col1] += max(0, w-spanOf(colW, g.Col0, g.Col1))
		rowH[g.Row1] += max(0, h-spanOf(rowH, g.Row0, g.Row1))
	}
	inW, inH := spanOf(colW, 0, t.Cols-1), spanOf(rowH, 0, t.Rows-1)
	if inW <= border*float32(t.Cols-1) || inH <= border*float32(t.Rows-1) {
		return // no cell set
	}
	w, h := inW+2*frame, inH+2*frame
	at := min(max(t.Position, 0), 8)
	x := [3]float32{r.X + tableMargin, r.X + (r.W-w)/2, r.X + r.W - w - tableMargin}[at%3]
	y := [3]float32{r.Y + tableMargin, r.Y + (r.H-h)/2, r.Y + r.H - h - tableMargin}[at/3]
	colX, rowY := make([]float32, t.Cols), make([]float32, t.Rows)
	for i := range colX {
		colX[i] = x + frame
		if i > 0 {
			colX[i] = colX[i-1] + colW[i-1] + border
		}
	}
	for i := range rowY {
		rowY[i] = y + frame
		if i > 0 {
			rowY[i] = rowY[i-1] + rowH[i-1] + border
		}
	}
	p.Clip(r, 0, func() {
		if bg, ok := toColor(t.Bg); ok {
			p.Fill(ui.Rect{X: x, Y: y, W: w, H: h}, bg, 0)
		}
		if frame > 0 {
			p.Fill(ui.Rect{X: x, Y: y, W: w, H: frame}, frameCol, 0)
			p.Fill(ui.Rect{X: x, Y: y + h - frame, W: w, H: frame}, frameCol, 0)
			p.Fill(ui.Rect{X: x, Y: y, W: frame, H: h}, frameCol, 0)
			p.Fill(ui.Rect{X: x + w - frame, Y: y, W: frame, H: h}, frameCol, 0)
		}
		for i, c := range t.Cells {
			col, row := i%t.Cols, i/t.Cols
			last := pine.TableMerge{Col1: col, Row1: row}
			if mi := merged[i]; mi >= 0 {
				if g := t.Merges[mi]; g.Col0 != col || g.Row0 != row {
					continue // drawn with the merge's first cell
				}
				last = t.Merges[mi]
			}
			cell := ui.Rect{X: colX[col], Y: rowY[row], W: spanOf(colW, col, last.Col1), H: spanOf(rowH, row, last.Row1)}
			if bg, ok := toColor(c.Bg); ok && c.Set {
				p.Fill(cell, bg, 0)
			}
			if len(texts[i].spans) > 0 {
				textIn(p, texts[i], cell, c.HAlign, c.VAlign, tablePadX, tablePadY)
			}
			if border > 0 && last.Col1 < t.Cols-1 {
				bh := cell.H
				if last.Row1 < t.Rows-1 {
					bh += border
				}
				p.Fill(ui.Rect{X: cell.X + cell.W, Y: cell.Y, W: border, H: bh}, borderCol, 0)
			}
			if border > 0 && last.Row1 < t.Rows-1 {
				bw := cell.W
				if last.Col1 < t.Cols-1 {
					bw += border
				}
				p.Fill(ui.Rect{X: cell.X, Y: cell.Y + cell.H, W: bw, H: border}, borderCol, 0)
			}
		}
	})
}

// labelFont is a label's text size by its size: auto, tiny … huge; past
// those, version 6's size in points.
var labelFont = []float32{11, 9, 10, 12, 15, 20}

func labelFontSize(size int) float32 {
	if size < len(labelFont) {
		return labelFont[max(size, 0)]
	}
	return float32(size)
}

func isPaneText(lb pine.Label) bool {
	return !lb.Overlay && lb.YLoc == pine.LocAbsolute && lb.Style == pine.LabelNone
}

// Plain text ends at its price. Fit the anchors first, then leave enough
// room above each one for the text, even in a short pane.
func paneTextRange(p *ui.Painter, labels []pine.Label, from, to int, ax axis, lo, hi float64) (float64, float64) {
	type anchor struct {
		y      float64
		height float32
	}
	var tall []anchor
	for _, lb := range labels {
		if !isPaneText(lb) || lb.X < from || lb.X > to || lb.Text == "" || math.IsInf(lb.Y, 0) {
			continue
		}
		c, ok := toColor(lb.TextColor)
		if !ok {
			continue
		}
		lo, hi = min(lo, lb.Y), max(hi, lb.Y)
		_, h := paintTextSize(p, 0, span(lb.Text, labelFontSize(lb.Size), c, 500))
		if h > ax.h*ax.top {
			tall = append(tall, anchor{lb.Y, h})
		}
	}
	for _, a := range tall {
		// The distance from lo to the anchor must fit below the text.
		if room := ax.h*ax.bottom - a.height; room > 0 {
			hi = max(hi, lo+(a.y-lo)*float64(ax.band()/room))
		}
	}
	return lo, hi
}

// drawLabels draws the labels the script left, as TradingView does: the
// label styles a box pointing at the point, the shapes a shape there with
// the text above, style_none the text alone.
func drawLabels(cv canvas, ind *indicator, s *series) {
	p := cv.p
	for _, lb := range s.drawingObjects().labels {
		if !cv.holds(lb.Overlay) {
			continue
		}
		lb = labelColorOf(ind, lb)
		if lb.X < cv.from-50 || lb.X > cv.to+50 { // a wide label reaches in from past the edge
			continue
		}
		x := cv.x(lb.X)
		loc := lb.YLoc
		if !cv.main && loc != pine.LocAbsolute {
			loc = map[int]int{pine.LocAboveBar: pine.LocTop, pine.LocBelowBar: pine.LocBottom}[loc]
		}
		var y float32
		switch loc {
		case pine.LocAboveBar:
			y = cv.y(barHigh(s, lb.X)) - 4
		case pine.LocBelowBar:
			y = cv.y(barLow(s, lb.X)) + 4
		case pine.LocTop:
			y = cv.r.Y + 4
		case pine.LocBottom:
			y = cv.r.Y + cv.r.H - 4
		default:
			y = cv.y(lb.Y)
		}
		if math.IsNaN(float64(y)) {
			continue
		}
		drawLabel(p, lb, x, y, !cv.main)
	}
}

// labelColorOf applies the color set for 窗格标签: its background where the
// script gives it one, else its text, so the two never become one color.
func labelColorOf(ind *indicator, lb pine.Label) pine.Label {
	h, ok := ind.drawColor("labels")
	if !ok {
		return lb
	}
	if c, ok := toColor(lb.Color); ok && c.A > 0 {
		lb.Color = pine.Pack(h.R, h.G, h.B, h.A)
	} else {
		lb.TextColor = replaceColor(lb.TextColor, h)
	}
	return lb
}

func drawLabel(p *ui.Painter, lb pine.Label, x, y float32, pane bool) {
	fs := labelFontSize(lb.Size)
	fill, filled := toColor(lb.Color)
	textCol, _ := toColor(lb.TextColor)
	sp := span(lb.Text, fs, textCol, 500)

	w, th := paintTextSize(p, 0, sp)
	bw, bh := w+fs, th+fs*0.6
	const tip = 5
	var path ui.Path
	box := func(cx, cy float32) {
		if filled {
			p.Fill(ui.Rect{X: cx - bw/2, Y: cy - bh/2, W: bw, H: bh}, fill, 3)
		}
		if lb.Text != "" {
			label(p, cx, cy, sp, alignCenter)
		}
	}
	switch lb.Style {
	case pine.ShapeLabelDown: // above the point, pointing down at it
		if filled {
			p.FillPath(path.MoveTo(x, y).LineTo(x+tip, y-tip).LineTo(x-tip, y-tip).Close(), fill)
		}
		box(x, y-tip-bh/2)
	case pine.ShapeLabelUp:
		if filled {
			p.FillPath(path.MoveTo(x, y).LineTo(x+tip, y+tip).LineTo(x-tip, y+tip).Close(), fill)
		}
		box(x, y+tip+bh/2)
	case pine.LabelLeft: // right of the point, pointing left at it
		if filled {
			p.FillPath(path.MoveTo(x, y).LineTo(x+tip, y-tip).LineTo(x+tip, y+tip).Close(), fill)
		}
		box(x+tip+bw/2, y)
	case pine.LabelRight:
		if filled {
			p.FillPath(path.MoveTo(x, y).LineTo(x-tip, y-tip).LineTo(x-tip, y+tip).Close(), fill)
		}
		box(x-tip-bw/2, y)
	case pine.LabelCenter:
		box(x, y)
	case pine.LabelNone:
		if lb.Text != "" {
			if pane && isPaneText(lb) {
				y -= th / 2
			}
			label(p, x, y, sp, alignCenter)
		}
	default: // a shape at the point, the text above it
		sz := shapeSizes[min(max(lb.Size, 0), len(shapeSizes)-1)]
		if filled {
			drawShape(p, lb.Style, "", x, y, sz, fill, textCol, "")
		}
		if lb.Text != "" {
			label(p, x, y-sz/2-th/2-2, sp, alignCenter)
		}
	}
}

func (a *application) drawPlot(cv canvas, ind *indicator, k *indKind, s *series, j int, pl pine.Plot) {
	p, vals, off := cv.p, s.out[j], plotShift(s, j)
	i0, i1 := barSpan(len(vals), cv.from, cv.to, off)
	i0 = max(i0, firstShown(s.vm, fmt.Sprintf("plot:%d", j)))
	w := scriptWidth(ind, s, j)
	base := cv.y(pl.Histbase)
	switch pl.Style {
	case pine.StyleCandles:
		cs := s.vm.PlotCandles[j]
		for i := i0; i <= i1; i++ {
			if math.IsNaN(vals[i]) {
				continue
			}
			xc := cv.mid(cv.x(i + off))
			o, cl := cv.y(cs.Open[i]), cv.y(vals[i])
			if col, ok := toColor(cs.Wick[i]); ok {
				p.Line(xc, cv.y(cs.High[i]), xc, min(o, cl), cv.px, col)
				p.Line(xc, max(o, cl), xc, cv.y(cs.Low[i]), cv.px, col)
			}
			top, h := min(o, cl), max(float32(math.Abs(float64(o-cl))), cv.px)
			r := ui.Rect{X: xc - cv.bw/2, Y: top, W: cv.bw, H: h}
			if col, ok := plotColor(ind, k, s, j, i); ok {
				p.Fill(r, col, 0)
			}
			if col, ok := toColor(cs.Border[i]); ok {
				p.Line(r.X, top, r.X+r.W, top, cv.px, col)
				p.Line(r.X, top+h, r.X+r.W, top+h, cv.px, col)
				p.Line(r.X, top, r.X, top+h, cv.px, col)
				p.Line(r.X+r.W, top, r.X+r.W, top+h, cv.px, col)
			}
		}
	case pine.StyleBars: // a high-low line, the open ticked left, the close right
		cs := s.vm.PlotCandles[j]
		for i := i0; i <= i1; i++ {
			col, ok := plotColor(ind, k, s, j, i)
			if math.IsNaN(vals[i]) || !ok {
				continue
			}
			xc, o, cl := cv.mid(cv.x(i+off)), cv.y(cs.Open[i]), cv.y(vals[i])
			p.Line(xc, cv.y(cs.High[i]), xc, cv.y(cs.Low[i]), cv.px, col)
			p.Line(xc-cv.bw/2, o, xc, o, cv.px, col)
			p.Line(xc, cl, xc+cv.bw/2, cl, cv.px, col)
		}
	case pine.StyleColumns, pine.StyleHistogram:
		for i := i0; i <= i1; i++ {
			v := vals[i]
			c, ok := plotColor(ind, k, s, j, i)
			if math.IsNaN(v) || !ok {
				continue
			}
			xc, yy := cv.mid(cv.x(i+off)), cv.y(v)
			top, h := min(base, yy), max(float32(math.Abs(float64(yy-base))), cv.px)
			bw := cv.bw
			if pl.Style == pine.StyleHistogram {
				bw = max(w*cv.px, cv.px)
			}
			p.Fill(ui.Rect{X: xc - bw/2, Y: top, W: bw, H: h}, c, 0)
		}
	case pine.StyleCircles, pine.StyleCross:
		r := 1.5 + w
		for i := i0; i <= i1; i++ {
			v := vals[i]
			c, ok := plotColor(ind, k, s, j, i)
			if math.IsNaN(v) || !ok {
				continue
			}
			xc, yy := cv.x(i+off), cv.y(v)
			if pl.Style == pine.StyleCircles {
				p.Fill(ui.Rect{X: xc - r, Y: yy - r, W: 2 * r, H: 2 * r}, c, r)
			} else {
				p.Line(xc-r-1, yy, xc+r+1, yy, cv.px*max(w/2, 1), c)
				p.Line(xc, yy-r-1, xc, yy+r+1, cv.px*max(w/2, 1), c)
			}
		}
	default:
		if pl.Style == pine.StyleArea || pl.Style == pine.StyleAreaBr {
			a.fillArea(cv, ind, k, s, j, pl, i0, i1, base)
		}
		strokePlot(cv, ind, k, s, j, pl.Style, i0, i1, w)
	}
}

// strokePlot draws plot j as a line, in runs of one color: over bars
// without a value unless the style breaks there, stepping for the step
// styles. A bar without a color draws nothing into it.
func strokePlot(cv canvas, ind *indicator, k *indKind, s *series, j, style, i0, i1 int, w float32) {
	vals, off := s.out[j], plotShift(s, j)
	breaks := style == pine.StyleLineBr || style == pine.StyleStepBr || style == pine.StyleAreaBr
	step := style == pine.StyleStep || style == pine.StyleStepBr
	l := liner{p: cv.p, w: w}
	l.on, l.off = dashOf(ind.lineStyle(j), w)
	open := false // a run in l.c has begun
	flush := func() {
		l.lift()
		open = false
	}
	prev, px, py := -1, float32(0), float32(0)
	// Start from the last value before the span, so the line comes in, but
	// not from before the bars show_last keeps it to.
	for i := i0 - 1; i >= firstShown(s.vm, fmt.Sprintf("plot:%d", j)) && !breaks; i-- {
		if !math.IsNaN(vals[i]) {
			prev, px, py = i, cv.x(i+off), cv.y(vals[i])
			break
		}
	}
	for i := i0; i <= i1; i++ {
		v := vals[i]
		if math.IsNaN(v) {
			if breaks {
				prev = -1
				flush()
			}
			continue
		}
		x, y := cv.x(i+off), cv.y(v)
		c, ok := plotColor(ind, k, s, j, i)
		if prev >= 0 && ok && (!breaks || prev == i-1) {
			if !open || c != l.c {
				flush()
				l.c, open = c, true
				l.moveTo(px, py)
			}
			if step {
				l.lineTo(x, py)
			}
			l.lineTo(x, y)
		} else {
			flush()
		}
		if !ok {
			flush()
		}
		prev, px, py = i, x, y
	}
	flush()
	if i1 >= 0 && i0 == i1 && !math.IsNaN(vals[i0]) { // a lone value: a dot
		if c, ok := plotColor(ind, k, s, j, i0); ok {
			cv.p.Fill(ui.Rect{X: cv.x(i0+off) - w, Y: cv.y(vals[i0]) - w, W: 2 * w, H: 2 * w}, c, w)
		}
	}
}

func (a *application) fillArea(cv canvas, ind *indicator, k *indKind, s *series, j int, pl pine.Plot, i0, i1 int, base float32) {
	vals, off := s.out[j], plotShift(s, j)
	breaks := pl.Style == pine.StyleAreaBr
	x := func(i int) float32 { return cv.x(i + off) }
	yt := func(i int) float32 { return cv.y(vals[i]) }
	yb := func(int) float32 { return base }
	start := -1
	var cur mygostyle.Color
	flush := func(end int) {
		if start >= 0 && end > start {
			fillPieces(cv.p, x, yt, yb, start, end, cur)
		}
		start = -1
	}
	for i := i0; i <= i1; i++ {
		if math.IsNaN(vals[i]) {
			if breaks || start >= 0 {
				flush(i - 1)
			}
			continue
		}
		c, ok := plotColor(ind, k, s, j, i)
		if !ok {
			flush(i)
			continue
		}
		c = c.Alpha(float32(c.A) / 255 * 0.25)
		switch {
		case start >= 0 && c != cur:
			flush(i)
			start, cur = i-1, c
			if i == 0 || math.IsNaN(vals[i-1]) {
				start = i
			}
		case start < 0:
			start, cur = i, c
		}
	}
	flush(i1)
}

// drawFill shades between two plots, or two levels, in the colors the
// script gives each bar.
func drawFill(cv canvas, vm *pine.Machine, ind *indicator, j int, f pine.Fill) {
	if f.Hidden {
		return
	}
	h, hasColor := ind.drawColor(fmt.Sprintf("fill:%d", j))
	if f.Gradient {
		drawGradientFill(cv, vm, j, f, h, hasColor)
		return
	}
	cols := vm.FillColors[j]
	if f.Levels {
		ya, yb := vm.HlinePrice[f.A], vm.HlinePrice[f.B]
		if math.IsNaN(ya) || math.IsNaN(yb) {
			return
		}
		for i := len(cols) - 1; i >= 0; i-- { // its color now
			v := cols[i]
			if hasColor {
				v = replaceColor(v, h)
			}
			if c, ok := toColor(v); ok {
				y0, y1 := cv.y(ya), cv.y(yb)
				cv.p.Fill(ui.Rect{X: cv.r.X, Y: min(y0, y1), W: cv.r.W, H: float32(math.Abs(float64(y1 - y0)))}, c, 0)
				return
			}
			if !math.IsNaN(cols[i]) {
				return
			}
		}
		return
	}
	if f.A >= len(vm.Plots) || f.B >= len(vm.Plots) {
		return
	}
	top, bottom := vm.Plots[f.A], vm.Plots[f.B]
	off := vm.PlotOffset[f.A]
	i0, i1 := barSpan(len(top), cv.from, cv.to, off)
	i0 = max(i0, firstShown(vm, fmt.Sprintf("fill:%d", j)))
	// Runs of bars with both values and one color, each a shape.
	start := -1
	var cur mygostyle.Color
	x := func(i int) float32 { return cv.x(i + off) }
	yt := func(i int) float32 { return cv.y(top[i]) }
	yb := func(i int) float32 { return cv.y(bottom[i]) }
	flush := func(end int) {
		if start >= 0 && end > start {
			fillPieces(cv.p, x, yt, yb, start, end, cur)
		}
		start = -1
	}
	for i := i0; i <= i1; i++ {
		v := cols[i]
		if hasColor {
			v = replaceColor(v, h)
		}
		c, ok := toColor(v)
		has := !math.IsNaN(top[i]) && !math.IsNaN(bottom[i])
		switch {
		case !has:
			flush(i - 1)
		case !ok:
			flush(i)
		case start >= 0 && c != cur:
			flush(i)
			start, cur = i-1, c
			if math.IsNaN(top[i-1]) || math.IsNaN(bottom[i-1]) {
				start = i
			}
		case start < 0:
			start, cur = i, c
		}
	}
	flush(i1)
}

type fillVertex struct {
	x     float32
	price float64
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

type fillGradient struct {
	top, bottom           float64
	topColor, bottomColor [4]uint8
}

func gradientAt(vm *pine.Machine, j, i int, a, b float64, h hexColor, hasColor bool) (fillGradient, bool) {
	top, bottom := vm.FillTopVal[j][i], vm.FillBotVal[j][i]
	if !finite(top) || !finite(bottom) {
		top, bottom = max(a, b), min(a, b)
	}
	tc, topOK := packedColor(vm.FillTopCol[j][i])
	bc, botOK := packedColor(vm.FillBotCol[j][i])
	if !topOK {
		tc = [4]uint8{bc[0], bc[1], bc[2], 0}
	}
	if !botOK {
		bc = [4]uint8{tc[0], tc[1], tc[2], 0}
	}
	if hasColor && (topOK || botOK) {
		tc = [4]uint8{h.R, h.G, h.B, h.A}
		bc = tc
	}
	return fillGradient{top, bottom, tc, bc}, top != bottom && (tc[3] != 0 || bc[3] != 0)
}

func (g fillGradient) colors(cv canvas, lo, hi float32) (ui.LinearGradient, bool) {
	top, bottom := cv.y(g.top), cv.y(g.bottom)
	if !finite(float64(top)) || !finite(float64(bottom)) || top == bottom || lo >= hi {
		return ui.LinearGradient{}, false
	}
	colorAt := func(y float32) mygostyle.Color {
		t := float64(min(max((y-top)/(bottom-top), 0), 1))
		var c [4]uint8
		for i := range c {
			a, b := float64(g.topColor[i]), float64(g.bottomColor[i])
			c[i] = uint8(math.Round(a + t*(b-a)))
		}

		return mygostyle.RGBA(c[0], c[1], c[2], float32(c[3])/255)
	}
	return ui.LinearGradient{From: colorAt(lo), To: colorAt(hi), Angle: 180}, true
}

func drawGradientFill(cv canvas, vm *pine.Machine, j int, f pine.Fill, h hexColor, hasColor bool) {
	if f.Levels {
		a, b := vm.HlinePrice[f.A], vm.HlinePrice[f.B]
		i := len(vm.FillTopVal[j]) - 1
		if i < 0 || !finite(a) || !finite(b) {
			return
		}
		g, ok := gradientAt(vm, j, i, a, b, h, hasColor)
		lo, hi := max(min(a, b), min(g.top, g.bottom)), min(max(a, b), max(g.top, g.bottom))
		if ok && lo < hi {
			y0, y1 := cv.y(hi), cv.y(lo)
			if colors, ok := g.colors(cv, y0, y1); ok {
				cv.p.FillGradient(ui.Rect{X: cv.r.X, Y: y0, W: cv.r.W, H: y1 - y0}, colors, 0)
			}
		}
		return
	}
	a, b := vm.Plots[f.A], vm.Plots[f.B]
	off := vm.PlotOffset[f.A]
	i0, i1 := barSpan(len(a), cv.from, cv.to, off)
	i0 = max(i0, firstShown(vm, fmt.Sprintf("fill:%d", j)))
	if cv.sp <= 3 {
		drawGradientColumns(cv, vm, j, a, b, off, i0, i1, h, hasColor)
		return
	}
	var path ui.Path
	for i := i0 + 1; i <= i1; i++ {
		a0, a1, b0, b1 := a[i-1], a[i], b[i-1], b[i]
		if !finite(a0) || !finite(a1) || !finite(b0) || !finite(b1) || a0 == b0 && a1 == b1 {
			continue
		}
		g, ok := gradientAt(vm, j, i, a1, b1, h, hasColor)
		if !ok {
			continue
		}
		x0, x1 := cv.x(i-1+off), cv.x(i+off)
		d0, d1 := a0-b0, a1-b1
		if d0 > 0 && d1 < 0 || d0 < 0 && d1 > 0 {
			t := d0 / (d0 - d1)
			x, price := x0+float32(t)*(x1-x0), a0+t*(a1-a0)
			drawGradientStrip(cv, &path, g, x0, x, a0, price, b0, price)
			drawGradientStrip(cv, &path, g, x, x1, price, a1, price, b1)
		} else {
			drawGradientStrip(cv, &path, g, x0, x1, a0, a1, b0, b1)
		}
	}
}

func drawGradientColumns(cv canvas, vm *pine.Machine, j int, a, b []float64, off, i0, i1 int, h hexColor, hasColor bool) {
	if i1 <= i0 {
		return
	}
	sc := cv.p.Scale()
	vis := cv.p.Visible()
	xStart := max(cv.x(i0+off), vis.X)
	xEnd := min(cv.x(i1+off), vis.X+vis.W)
	c0 := int(math.Ceil(float64(xStart*sc - 0.5)))
	c1 := int(math.Floor(float64(xEnd*sc - 0.5)))
	if c1 < c0 {
		return
	}
	snap := func(v float32) float32 { return float32(math.Round(float64(v*sc))) / sc }
	cur := i0
	x0, x1 := cv.x(cur+off), cv.x(cur+1+off)
	for col := c0; col <= c1; col++ {
		xc := (float32(col) + 0.5) / sc
		for cur+1 < i1 && x1 < xc {
			cur++
			x0, x1 = x1, cv.x(cur+1+off)
		}
		a0, a1, b0, b1 := a[cur], a[cur+1], b[cur], b[cur+1]
		if !finite(a0) || !finite(a1) || !finite(b0) || !finite(b1) {
			continue
		}
		g, ok := gradientAt(vm, j, cur+1, a1, b1, h, hasColor)
		if !ok {
			continue
		}
		t := 0.0
		if x1 > x0 {
			t = float64(min(max((xc-x0)/(x1-x0), 0), 1))
		}
		av, bv := a0+t*(a1-a0), b0+t*(b1-b0)
		lo := max(min(av, bv), min(g.top, g.bottom))
		hi := min(max(av, bv), max(g.top, g.bottom))
		if lo >= hi {
			continue
		}
		y0, y1 := snap(cv.y(hi)), snap(cv.y(lo))
		if colors, ok := g.colors(cv, y0, y1); ok {
			rx := float32(col) / sc
			cv.p.FillGradient(ui.Rect{X: rx, Y: y0, W: float32(col+1)/sc - rx, H: y1 - y0}, colors, 0)
		}
	}
}

func drawGradientStrip(cv canvas, path *ui.Path, g fillGradient, x0, x1 float32, a0, a1, b0, b1 float64) {
	quad := [...]fillVertex{{x0, min(a0, b0)}, {x1, min(a1, b1)}, {x1, max(a1, b1)}, {x0, max(a0, b0)}}
	var low, high [8]fillVertex
	poly := clipFill(low[:0], quad[:], min(g.top, g.bottom), true)
	poly = clipFill(high[:0], poly, max(g.top, g.bottom), false)
	if len(poly) < 3 || x0 == x1 {
		return
	}
	path.Reset()
	minY, maxY := float32(math.Inf(1)), float32(math.Inf(-1))
	for i, v := range poly {
		y := cv.y(v.price)
		if !finite(float64(y)) {
			return
		}
		minY, maxY = min(minY, y), max(maxY, y)
		if i == 0 {
			path.MoveTo(v.x, y)
		} else {
			path.LineTo(v.x, y)
		}
	}
	if colors, ok := g.colors(cv, minY, maxY); ok {
		cv.p.FillPathGradient(path.Close(), colors)
	}
}

// clipFill clips a polygon against one horizontal price boundary.
func clipFill(out, poly []fillVertex, price float64, above bool) []fillVertex {
	if len(poly) == 0 {
		return out
	}
	inside := func(v fillVertex) bool { return v.price == price || (v.price > price) == above }
	prev := poly[len(poly)-1]
	for _, pt := range poly {
		if inside(pt) != inside(prev) {
			t := (price - prev.price) / (pt.price - prev.price)
			out = append(out, fillVertex{prev.x + float32(t)*(pt.x-prev.x), price})
		}
		if inside(pt) {
			out = append(out, pt)
		}
		prev = pt
	}
	return out
}

var shapeSizes = []float32{9, 6, 9, 13, 18, 26}

// drawShapes marks the bars where shape j's series holds.
func drawShapes(cv canvas, ind *indicator, s *series, j int, sh pine.Shape) {
	vm, p := s.vm, cv.p
	vals, cols, off := vm.ShapeVals[j], vm.ShapeCols[j], vm.ShapeOff[j]
	sz := shapeSizes[min(max(sh.Size, 0), len(shapeSizes)-1)]
	shapeText, _ := toColor(float64(sh.TextColor))
	i0, i1 := barSpan(len(vals), cv.from, cv.to, off)
	i0 = max(i0, firstShown(vm, fmt.Sprintf("shape:%d", j)))
	for i := i0; i <= i1; i++ {
		v := vals[i]
		show := pine.Truth(v)
		if sh.Arrow {
			show = !math.IsNaN(v) && v != 0
		}
		if !show {
			continue
		}
		c, ok := toColor(cols[i])
		if !ok {
			continue // na: the script leaves this bar unmarked
		}
		if ind != nil && j < len(ind.ShapeColors) && ind.ShapeColors[j].set() {
			c = mygostyle.Color(ind.ShapeColors[j])
		}
		textCol := shapeText
		if tc, ok := toColor(vm.ShapeTextCols[j][i]); ok {
			textCol = tc
		}
		xc := cv.x(i + off)
		loc, style := sh.Location, sh.Style
		if sh.Arrow {
			loc, style = pine.LocBelowBar, pine.ShapeArrowUp
			if v < 0 {
				loc, style = pine.LocAboveBar, pine.ShapeArrowDown
			}
		} else {
			loc = ind.shapeLoc(j, sh)
		}
		if !cv.main && (loc == pine.LocAboveBar || loc == pine.LocBelowBar) {
			loc = map[int]int{pine.LocAboveBar: pine.LocTop, pine.LocBelowBar: pine.LocBottom}[loc]
		}
		var cy float32
		bar := i + off
		switch loc {
		case pine.LocAboveBar:
			cy = cv.y(barHigh(s, bar)) - 6 - sz/2
		case pine.LocBelowBar:
			cy = cv.y(barLow(s, bar)) + 6 + sz/2
		case pine.LocTop:
			cy = cv.r.Y + 6 + sz/2
		case pine.LocBottom:
			cy = cv.r.Y + cv.r.H - 6 - sz/2
		default:
			cy = cv.y(v)
		}
		if math.IsNaN(float64(cy)) {
			continue
		}
		drawShape(p, style, sh.Char, xc, cy, sz, c, textCol, sh.Text)
		if sh.Text != "" && style != pine.ShapeLabelUp && style != pine.ShapeLabelDown {
			ty := cy - sz/2 - 8
			if loc == pine.LocBelowBar || loc == pine.LocBottom {
				ty = cy + sz/2 + 8
			}
			label(p, xc, ty, span(sh.Text, 11, textCol, 0), alignCenter)
		}
	}
}

// barHigh and barLow are bar i's high and low, past the newest the newest's.
func barHigh(s *series, i int) float64 { return s.barAt(i).H }
func barLow(s *series, i int) float64  { return s.barAt(i).L }

func drawShape(p *ui.Painter, style int, char string, x, y, sz float32, c, textCol mygostyle.Color, text string) {
	h := sz / 2
	var path ui.Path
	switch style {
	case pine.ShapeTriangleUp, pine.ShapeFlag:
		p.FillPath(path.MoveTo(x, y-h).LineTo(x+h, y+h).LineTo(x-h, y+h).Close(), c)
	case pine.ShapeTriangleDown:
		p.FillPath(path.MoveTo(x-h, y-h).LineTo(x+h, y-h).LineTo(x, y+h).Close(), c)
	case pine.ShapeArrowUp:
		p.FillPath(path.MoveTo(x, y-h).LineTo(x+h*0.8, y).LineTo(x-h*0.8, y).Close(), c)
		p.Line(x, y, x, y+h, max(h*0.45, 1.5), c)
	case pine.ShapeArrowDown:
		p.FillPath(path.MoveTo(x, y+h).LineTo(x+h*0.8, y).LineTo(x-h*0.8, y).Close(), c)
		p.Line(x, y-h, x, y, max(h*0.45, 1.5), c)
	case pine.ShapeCircle:
		p.Fill(ui.Rect{X: x - h, Y: y - h, W: 2 * h, H: 2 * h}, c, h)
	case pine.ShapeSquare:
		p.Fill(ui.Rect{X: x - h, Y: y - h, W: sz, H: sz}, c, 1)
	case pine.ShapeDiamond:
		p.FillPath(path.MoveTo(x, y-h).LineTo(x+h, y).LineTo(x, y+h).LineTo(x-h, y).Close(), c)
	case pine.ShapeCross:
		p.Line(x-h, y, x+h, y, max(sz/6, 1.5), c)
		p.Line(x, y-h, x, y+h, max(sz/6, 1.5), c)
	case pine.ShapeLabelUp, pine.ShapeLabelDown:
		sp := span(text, 11, textCol, 600)

		w, th := paintTextSize(p, 0, sp)
		bw, bh := max(w+10, sz), th+6
		top := y - bh/2
		p.Fill(ui.Rect{X: x - bw/2, Y: top, W: bw, H: bh}, c, 3)
		if style == pine.ShapeLabelUp {
			p.FillPath(path.MoveTo(x, top-4).LineTo(x+4, top).LineTo(x-4, top).Close(), c)
		} else {
			p.FillPath(path.MoveTo(x, top+bh+4).LineTo(x+4, top+bh).LineTo(x-4, top+bh).Close(), c)
		}
		if text != "" {
			label(p, x, y, sp, alignCenter)
		}
	case pine.ShapeChar:
		label(p, x, y, span(char, sz+3, c, 0), alignCenter)
	default: // xcross
		p.Line(x-h, y-h, x+h, y+h, max(sz/6, 1.5), c)
		p.Line(x-h, y+h, x+h, y-h, max(sz/6, 1.5), c)
	}
}
