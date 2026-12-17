package main

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"sort"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// point is where a drawing is anchored: a bar's open time and a price. Times
// keep a drawing on the same moment whichever bar size shows it.
type point struct {
	T int64
	P float64
}

// drawing is a line or shape drawn on a market's chart.
type drawing struct {
	ID     int64
	Kind   string // a drawTool's kind
	Pts    []point
	Color  hexColor // unset, the accent
	Width  float64
	Text   string  // a text's, a callout's, an arrow's label
	Size   float64 // a text's, 0 for 14; an arrow's height, 0 for 18
	Locked bool    // kept from being moved
	Hidden bool    `json:",omitzero"` // hidden from the chart by the object tree's eye
	Behind bool    `json:",omitzero"` // drawn under the candles, sent there by 视觉顺序 (stack.go)

	// A position's account and what the stop-loss loses of it: in percent,
	// or with RiskAmt in money; 0 for the defaults.
	Account float64 `json:",omitempty"`
	Risk    float64 `json:",omitempty"`
	RiskAmt bool    `json:",omitzero"`

	// How it looks, as its settings dialog sets it (drawing_style.go); a
	// zero is the kind's default.
	Style     int      `json:",omitzero"` // lineSolid, lineDashed, lineDotted
	ExtL      bool     `json:",omitzero"` // the line runs on to the left
	ExtR      bool     `json:",omitzero"` // and to the right
	Back      tri      `json:",omitzero"` // the background
	Fill      hexColor `json:",omitzero"` // its color
	Opacity   float64  `json:",omitzero"` // a retracement's bands'
	Mid       tri      `json:",omitzero"` // a middle line
	Labels    tri      `json:",omitzero"` // its prices and times on the axes
	Stats     tri      `json:",omitzero"` // what it measures, read out
	StartHead tri      `json:",omitzero"` // a path's start, plain by default
	EndHead   tri      `json:",omitzero"` // a path's end, an arrow by default
	Color2    hexColor `json:",omitzero"` // a range's falling, a position's loss, a text's border
	Border    bool     `json:",omitzero"` // a text's
	TextColor hexColor `json:",omitzero"` // a line's text's
	Bold      bool     `json:",omitzero"`
	Italic    bool     `json:",omitzero"`
	TextH     int      `json:",omitzero"` // textLeft…
	TextV     int      `json:",omitzero"` // textAbove…

	// A Fibonacci retracement's levels, nil for those before they could be
	// set; their colors or its own; reversed; the levels' text (0 the
	// values, 1 percent, 2 none) and which side it is on (0 left, 1 right);
	// the line between its points.
	Levels    []fibLevel `json:",omitzero"`
	OneColor  bool       `json:",omitzero"`
	Reverse   bool       `json:",omitzero"`
	LevelText int        `json:",omitzero"`
	LabelSide int        `json:",omitzero"`
	// A Gann box's levels across, at prices, and down, at times, each with
	// the box's sides along them, and its diagonals: shown unless turned
	// off, as when only the prices or the times measure equal spans.
	PriceLevels tri     `json:",omitzero"`
	TimeLevels  tri     `json:",omitzero"`
	Diagonals   tri     `json:",omitzero"`
	Trend       tri     `json:",omitzero"`
	BandMult    float64 `json:",omitzero"` // an anchored VWAP's ±Nσ band multiplier (0 for none)

	HideOn []string `json:",omitzero"` // the intervals it is hidden on
}

func textSize(d *drawing) float64 {
	if d.Size > 0 {
		return d.Size
	}
	return 14
}

// drawTool is a tool on the left of the chart: what it draws and how many
// points that takes, 0 for a brush's as many as the pointer leaves,
// manyPoints for a path's as many as are clicked.
type drawTool struct {
	kind, label string
	points      int
	icon        *ui.SVG
}

const manyPoints = -1

var drawTools = []drawTool{
	{"trend", "趋势线", 2, svg("<path d='M4.4 11.6 11.6 4.4'/><circle cx='3.4' cy='12.6' r='1.4'/><circle cx='12.6' cy='3.4' r='1.4'/>")},
	{"ray", "射线", 2, svg("<circle cx='3.4' cy='12.6' r='1.4'/><path d='M4.4 11.6 14 2M10 2h4v4'/>")},
	{"hline", "水平线", 1, svg("<path d='M1.5 8h4.6M9.9 8h4.6'/><circle cx='8' cy='8' r='1.6'/>")},
	{"hray", "水平射线", 1, svg("<circle cx='3.5' cy='8' r='1.6'/><path d='M5.3 8h9.2'/>")},
	{"vline", "垂直线", 1, svg("<path d='M8 1.5v4.6M8 9.9v4.6'/><circle cx='8' cy='8' r='1.6'/>")},
	{"channel", "平行通道", 3, svg("<path d='M2 9.5 9.5 2M6.5 14 14 6.5'/><path d='M4.5 11.5l7-7' stroke-dasharray='1.4 1.8'/>")},
	{"rect", "矩形", 2, svg("<rect x='2.5' y='4' width='11' height='8' rx='1'/>")},
	{"fib", "斐波那契回撤", 2, svg("<path d='M2 3h12M2 6h12M2 8.5h12M2 13h12'/>")},
	{"fib_channel", "斐波那契通道", 3, svg("<path d='M2 7.5 7.5 2M2 11 11 2M2 14.5 14.5 2M5.5 14.5 14.5 5.5'/>")},
	{"gann_box", "江恩箱", 2, svg("<rect x='2.5' y='2.5' width='11' height='11'/><path d='M2.5 13.5 13.5 2.5M2.5 2.5l11 11M8 2.5v11M2.5 8h11' stroke-width='.8'/>")},
	{"avwap", "锚定 VWAP", 1, svg("<circle cx='3' cy='11.5' r='1.7' fill='currentColor'/><path d='M4.5 10.6C7 9.6 10 8 14 5.5'/><path d='M5 8.2C7.8 6.8 10.8 5 14 2.5' stroke-dasharray='1.6 1.8' stroke-width='1.1'/><path d='M5 13C7.8 12.2 10.8 10.8 14 8.6' stroke-dasharray='1.6 1.8' stroke-width='1.1'/>")},
	{"vprange", "固定范围成交量分布", 2, svg("<path d='M2.5 2v12M13.5 2v12'/><path d='M4.5 4.5h4M4.5 7h7M4.5 9.5h5M4.5 12h2.5'/>")},
	{"range", "价格区间", 2, svg("<path d='M8 3.5v9M5.8 5.5 8 3.2l2.2 2.3M5.8 10.5 8 12.8l2.2-2.3M3 2.5h10M3 13.5h10'/>")},
	{"text", "文字", 1, svg("<path d='M3 3.5h10M8 3.5v10M6 13.5h4'/>")},
	{"long", "多头盈亏比", 4, svg("<rect x='2' y='2.5' width='12' height='11' rx='1'/><path d='M2 9.5h12M8 7.5v-3M6.3 6 8 4.3 9.7 6'/>")},
	{"short", "空头盈亏比", 4, svg("<rect x='2' y='2.5' width='12' height='11' rx='1'/><path d='M2 6.5h12M8 8.5v3M6.3 10 8 11.7 9.7 10'/>")},
	{"arrow_up", "向上箭头", 1, svg("<path d='M8 2.5 13 8h-3v5.5H6V8H3z'/>")},
	{"arrow_down", "向下箭头", 1, svg("<path d='M8 13.5 13 8h-3V2.5H6V8H3z'/>")},
	{"callout", "标注", 2, svg("<path d='M3.5 2.5h9a1 1 0 0 1 1 1v5a1 1 0 0 1-1 1H8l-3 3v-3H3.5a1 1 0 0 1-1-1v-5a1 1 0 0 1 1-1z'/><path d='M5.5 5.5h5'/>")},
	{"brush", "画笔", 0, svg("<path d='M13.5 2.5 7.8 8.2'/><path d='M7.2 8.8c-1.6-.3-3 .7-3.1 2.2-.1 1.3-.9 2-1.6 2.5 2.4.5 5.5-.3 5.9-2.8z'/>")},
	{"path", "路径", manyPoints, svg("<path d='M2.5 13 6 7.5l3.5 3L13.5 3'/><path d='M10.2 3.4l3.3-.4-.4 3.3'/>")},
}

// angled reports whether kind's first two points make a line Shift holds
// across, down or at 45°.
func angled(kind string) bool {
	return kind == "trend" || kind == "ray" || kind == "channel" || kind == "fib_channel"
}

// arrowKind reports whether kind is an arrow marker, and which way it points.
func arrowKind(kind string) (up, ok bool) {
	return kind == "arrow_up", kind == "arrow_up" || kind == "arrow_down"
}

func toolOf(kind string) (drawTool, bool) {
	return findTool(drawTools, kind)
}

// starTools are the tools the bar of favorites can hold: the drawing tools
// and, last as in the column, the ruler, which leaves no drawing.
var starTools = append(slices.Clip(drawTools), drawTool{"measure", "测量", 0, rulerIcon})

func starToolOf(kind string) (drawTool, bool) {
	return findTool(starTools, kind)
}

func findTool(tools []drawTool, kind string) (drawTool, bool) {
	for _, t := range tools {
		if t.kind == kind {
			return t, true
		}
	}
	return drawTool{}, false
}

// fibPrice is the price of the level v of retracement d: 0 at its second
// point, 1 at its first, or the other way reversed.
func fibPrice(d *drawing, v float64) float64 {
	p0, p1 := d.Pts[0].P, d.Pts[1].P
	if d.Reverse {
		p0, p1 = p1, p0
	}
	return p1 + (p0-p1)*v
}

// spanX is how far across a box or a retracement from x0 to x1 runs: to
// left or right where it extends that way.
func spanX(d *drawing, left, right, x0, x1 float32) (float32, float32) {
	l, r := min(x0, x1), max(x0, x1)
	if d.ExtL {
		l = left
	}
	if d.ExtR {
		r = right
	}
	return l, r
}

// mapper turns anchors into places on a plot and back, as a frame lays the
// chart out. x and y are relative to the plot's top left.
type mapper struct {
	v    view
	w, h float32
	bars []market.Bar
	iv   int64 // the bar size, ms
	sc   prices
	ax   axis
}

// idx is the bar at time t, fractional: between bars it is where t falls
// between their opening times, and past either end it counts bar sizes.
func (m mapper) idx(t int64) float64 {
	n := len(m.bars)
	i := sort.Search(n, func(i int) bool { return m.bars[i].T >= t })
	switch {
	case i < n && m.bars[i].T == t:
		return float64(i)
	case i == n:
		return float64(n-1) + float64(t-m.bars[n-1].T)/float64(m.iv)
	case i == 0:
		return float64(t-m.bars[0].T) / float64(m.iv)
	}
	a, b := m.bars[i-1].T, m.bars[i].T
	return float64(i-1) + float64(t-a)/float64(b-a)
}

// timeAt is the inverse of idx.
func (m mapper) timeAt(f float64) int64 {
	n := len(m.bars)
	switch {
	case f >= float64(n-1):
		return m.bars[n-1].T + int64(math.Round((f-float64(n-1))*float64(m.iv)))
	case f <= 0:
		return m.bars[0].T + int64(math.Round(f*float64(m.iv)))
	}
	i := int(math.Floor(f))
	a, b := m.bars[i].T, m.bars[i+1].T
	return a + int64(math.Round((f-float64(i))*float64(b-a)))
}

func (m mapper) x(t int64) float32   { return m.v.xf(float32(m.idx(t)), m.w, len(m.bars)) }
func (m mapper) y(p float64) float32 { return m.sc.y(p, m.ax) }
func (m mapper) xy(pt point) (float32, float32) {
	return m.x(pt.T), m.y(pt.P)
}

// magnetRange is how near, in DIPs, a price must be to an open, high, low or
// close for the magnet to take it there.
const magnetRange = 20

// snap is the anchor at x, y: on the nearest bar, and with the magnet on, on
// that bar's open, high, low or close when one is near.
func (m mapper) snap(x, y float32, magnet bool) point {
	n := len(m.bars)
	i := int(math.Round(float64(m.v.index(x, m.w, n))))
	pt := point{T: m.timeAt(float64(i)), P: m.sc.at(y, m.ax)}
	if magnet && i >= 0 && i < n {
		b, best := m.bars[i], float32(magnetRange)
		for _, p := range []float64{b.O, b.H, b.L, b.C} {
			if d := float32(math.Abs(float64(m.y(p) - y))); d < best {
				pt.P, best = p, d
			}
		}
	}
	return pt
}

// angleSnap is the anchor for x, y on a line from from held, as Shift
// holds it, across, down or at 45° on the screen, whichever is nearest: on
// the bar under x, at 45° as many DIPs up or down as that bar is across.
func (m mapper) angleSnap(from point, x, y float32) point {
	x0, y0 := m.xy(from)
	dx, dy := math.Abs(float64(x-x0)), math.Abs(float64(y-y0))
	tan := math.Tan(math.Pi / 8) // 22.5°, halfway to the next 45°
	switch {
	case dy <= dx*tan:
		return point{T: m.snap(x, y, false).T, P: from.P}
	case dx <= dy*tan:
		return point{T: from.T, P: m.sc.at(y, m.ax)}
	}
	t := m.snap(x, y, false).T
	rise := float32(math.Abs(float64(m.x(t) - x0)))
	if y < y0 {
		rise = -rise
	}
	return point{T: t, P: m.sc.at(y0+rise, m.ax)}
}

// free is the anchor at x, y as it is, between bars too, with no magnet:
// a freehand stroke's, smooth however the chart is zoomed.
func (m mapper) free(x, y float32) point {
	return point{T: m.timeAt(float64(m.v.index(x, m.w, len(m.bars)))), P: m.sc.at(y, m.ax)}
}

// move is d's anchors, as at the start of a drag, moved by whole bars and dy DIPs.
func (m mapper) move(orig []point, bars int, dy float32) []point {
	out := make([]point, len(orig))
	for i, pt := range orig {
		out[i] = point{T: m.timeAt(m.idx(pt.T) + float64(bars)), P: m.sc.at(m.y(pt.P)+dy, m.ax)}
	}
	return out
}

// distSeg is how far x, y is from the segment x0, y0 – x1, y1.
func distSeg(x, y, x0, y0, x1, y1 float32) float32 {
	dx, dy := x1-x0, y1-y0
	t := float32(0)
	if l := dx*dx + dy*dy; l > 0 {
		t = min(max(((x-x0)*dx+(y-y0)*dy)/l, 0), 1)
	}
	return float32(math.Hypot(float64(x-x0-t*dx), float64(y-y0-t*dy)))
}

// far is where the line from x0, y0 through x1, y1 leaves any plot: 4000
// DIPs on. Much farther and the rasterizer drops the line.
func far(x0, y0, x1, y1 float32) (float32, float32) {
	dx, dy := x1-x0, y1-y0
	l := float32(math.Hypot(float64(dx), float64(dy)))
	if l == 0 {
		return x1, y1
	}
	k := 4000 / l
	return x0 + dx*k, y0 + dy*k
}

// channelOffset is how far down the second line of a channel runs from its first.
func channelOffset(m mapper, d *drawing) float32 {
	x0, y0 := m.xy(d.Pts[0])
	x1, y1 := m.xy(d.Pts[1])
	x2, y2 := m.xy(d.Pts[2])
	if x1 == x0 {
		return y2 - y0
	}
	return y2 - (y0 + (y1-y0)*(x2-x0)/(x1-x0))
}

// hitTolerance is how near, in DIPs, the pointer must be to a line to take it.
const hitTolerance = 6

// hits reports whether x, y is on d.
func (a *application) hits(m mapper, d *drawing, x, y float32) bool {
	x0, y0 := m.xy(d.Pts[0])
	near := func(x0, y0, x1, y1 float32) bool { return distSeg(x, y, x0, y0, x1, y1) <= hitTolerance }
	inside := func(x0, y0, x1, y1 float32) bool {
		return x >= min(x0, x1)-hitTolerance && x <= max(x0, x1)+hitTolerance && y >= min(y0, y1)-hitTolerance && y <= max(y0, y1)+hitTolerance
	}
	switch d.Kind {
	case "hline":
		return math.Abs(float64(y-y0)) <= hitTolerance
	case "hray":
		return x >= x0-hitTolerance && math.Abs(float64(y-y0)) <= hitTolerance
	case "vline":
		return math.Abs(float64(x-x0)) <= hitTolerance
	case "avwap":
		return a.hitAVWAP(m, d, x, y)
	case "text", "arrow_up", "arrow_down":
		r, ok := a.textBox[d.ID]
		return ok && x >= r.X && x <= r.X+r.W && y >= r.Y && y <= r.Y+r.H
	case "brush", "path":
		for i := 1; i < len(d.Pts); i++ {
			x1, y1 := m.xy(d.Pts[i])
			if near(x0, y0, x1, y1) {
				return true
			}
			x0, y0 = x1, y1
		}
		return false
	}
	x1, y1 := m.xy(d.Pts[1])
	switch d.Kind {
	case "callout": // its bubble, or the leader from it to what it points at
		r, ok := a.textBox[d.ID]
		return ok && (x >= r.X && x <= r.X+r.W && y >= r.Y && y <= r.Y+r.H || near(x0, y0, r.X+r.W/2, r.Y+r.H/2))
	case "trend", "ray":
		return near(extended(d, x0, y0, x1, y1))
	case "channel":
		off := channelOffset(m, d)
		ax0, ay0, ax1, ay1 := extended(d, x0, y0, x1, y1)
		if near(ax0, ay0, ax1, ay1) || near(ax0, ay0+off, ax1, ay1+off) {
			return true
		}
		// Between its lines where its background shows, as a rectangle's.
		if !backOn(d) || ax0 == ax1 || x < min(ax0, ax1) || x > max(ax0, ax1) {
			return false
		}
		yl := ay0 + (ay1-ay0)*(x-ax0)/(ax1-ax0)
		return y >= min(yl, yl+off) && y <= max(yl, yl+off)
	case "rect":
		// Inside it where its background shows, else on its edges and
		// middle line: an empty one lets the chart pan inside it.
		l, r := spanX(d, 0, m.w, x0, x1)
		if backOn(d) {
			return inside(l, y0, r, y1)
		}
		ym := (y0 + y1) / 2
		return near(l, y0, r, y0) || near(l, y1, r, y1) || near(l, y0, l, y1) || near(r, y0, r, y1) ||
			midOn(d) && near(l, ym, r, ym)
	case "range":
		return inside(x0, y0, x1, y1)
	case "vprange":
		_, box, ok := fixedRange(m, d)
		return ok && inside(box.X, box.Y, box.X+box.W, box.Y+box.H)
	case "long", "short":
		_, ys := m.xy(d.Pts[2])
		x3, _ := m.xy(d.Pts[3])
		return inside(x0, y1, x3, ys)
	case "fib":
		if fibTrendOn(d) && near(x0, y0, x1, y1) {
			return true
		}
		l, r := spanX(d, 0, m.w, x0, x1)
		if x < l-hitTolerance || x > r+hitTolerance {
			return false
		}
		for _, lv := range fibLevels(d) {
			if !lv.Off && math.Abs(float64(y-m.y(fibPrice(d, lv.V)))) <= hitTolerance {
				return true
			}
		}
	case "fib_channel":
		// On a level's line, or between the outer two where the bands show.
		off := channelOffset(m, d)
		ax0, ay0, ax1, ay1 := extended(d, x0, y0, x1, y1)
		lo, hi := float32(math.Inf(1)), float32(math.Inf(-1))
		for _, lv := range shownLevels(d) {
			o := levelShare(d, lv.V) * off
			if near(ax0, ay0+o, ax1, ay1+o) {
				return true
			}
			lo, hi = min(lo, o), max(hi, o)
		}
		if !backOn(d) || lo > hi || ax0 == ax1 || x < min(ax0, ax1) || x > max(ax0, ax1) {
			return false
		}
		yl := ay0 + (ay1-ay0)*(x-ax0)/(ax1-ax0)
		return y >= yl+lo && y <= yl+hi
	case "gann_box":
		// Inside it where its background shows, as a rectangle; else on the
		// sides, levels and diagonals it draws.
		if backOn(d) && inside(x0, y0, x1, y1) {
			return true
		}
		prices, times := d.PriceLevels.on(true), d.TimeLevels.on(true)
		if prices && (near(x0, y0, x1, y0) || near(x0, y1, x1, y1)) || times && (near(x0, y0, x0, y1) || near(x1, y0, x1, y1)) ||
			d.Diagonals.on(true) && (near(x0, y0, x1, y1) || near(x0, y1, x1, y0)) {
			return true
		}
		for _, lv := range shownLevels(d) {
			f := levelShare(d, lv.V)
			gx, gy := x0+(x1-x0)*f, y0+(y1-y0)*f
			if times && near(gx, y0, gx, y1) || prices && near(x0, gy, x1, gy) {
				return true
			}
		}
	}
	return false
}

// levelShare is how far level v of a Fibonacci channel or a Gann box is
// from its first line or corner toward the other: v, or reversed 1 - v.
func levelShare(d *drawing, v float64) float32 {
	if d.Reverse {
		v = 1 - v
	}
	return float32(v)
}

// handleRadius is the radius, in DIPs, of the grips that move a drawing's
// points.
const handleRadius = 5

// grip is a handle that moves a drawing's points: it sets the time of
// Pts[T] and the price of Pts[P], -1 for neither, and stands midway between
// the first two points along the axis it leaves.
type grip struct{ T, P int }

// rectGrips are a rectangle's, as TradingView's: its corners, and its
// edges' middles, which move one edge.
var rectGrips = []grip{{0, 0}, {1, 1}, {0, 1}, {1, 0}, {0, -1}, {1, -1}, {-1, 0}, {-1, 1}}

// pointGrips are a grip on each of n points.
func pointGrips(n int) []grip {
	g := make([]grip, n)
	for i := range g {
		g[i] = grip{i, i}
	}
	return g
}

// brushGrips are a brush stroke's ends: dragging either moves the whole
// stroke, as reshaping a freehand line one sample at a time would not.
func brushGrips(d *drawing) []grip {
	return []grip{{0, 0}, {len(d.Pts) - 1, len(d.Pts) - 1}}
}

func grips(d *drawing) []grip {
	switch d.Kind {
	case "rect", "gann_box":
		return rectGrips
	case "brush":
		return brushGrips(d)
	}
	return pointGrips(len(d.Pts))
}

// edge reports whether g moves one edge, drawn square.
func (g grip) edge() bool { return g.T < 0 || g.P < 0 }

func (g grip) xy(m mapper, d *drawing) (float32, float32) {
	if d.Kind == "avwap" {
		if x, y, ok := avwapAnchorXY(m, d); ok {
			return x, y
		}
	}
	x0, y0 := m.xy(d.Pts[0])
	x, y := x0, y0
	if g.T >= 0 {
		x = m.x(d.Pts[g.T].T)
	} else {
		x = (x0 + m.x(d.Pts[1].T)) / 2
	}
	if g.P >= 0 {
		y = m.y(d.Pts[g.P].P)
	} else {
		y = (y0 + m.y(d.Pts[1].P)) / 2
	}
	return x, y
}

// set moves what g holds of d to pt.
func (g grip) set(d *drawing, pt point) {
	if g.T >= 0 {
		d.Pts[g.T].T = pt.T
	}
	if g.P >= 0 {
		d.Pts[g.P].P = pt.P
	}
}

// gripAt is d's grip nearest x, y within reach, -1 for none: a locked
// drawing has none.
func (a *application) gripAt(m mapper, d *drawing, x, y float32) int {
	if a.drawingLocked(d) {
		return -1
	}
	if d.Kind == "avwap" {
		if _, _, ok := avwapAnchorXY(m, d); !ok {
			return -1
		}
	}
	at, best := -1, float64(handleRadius+3)
	for i, g := range grips(d) {
		gx, gy := g.xy(m, d)
		if r := math.Hypot(float64(x-gx), float64(y-gy)); r <= best {
			at, best = i, r
		}
	}
	return at
}

// hitDrawing is the drawing at x, y, the topmost, and which of its grips is
// there (-1 for none): the selected one's, or, as TradingView shows them on
// hover, those of the one under the pointer, which take a drag unselected.
func (a *application) hitDrawing(m mapper, x, y float32) (*drawing, int) {
	if a.set.HideDrawings {
		return nil, -1
	}
	if d := a.selected(); d != nil && a.visible(d) {
		if g := a.gripAt(m, d, x, y); g >= 0 {
			return d, g
		}
	}
	// The one on top first: those over the candles, then those under.
	ds := a.set.Drawings[a.symbol]
	for _, behind := range []bool{false, true} {
		for i := len(ds) - 1; i >= 0; i-- {
			if d := &ds[i]; d.Behind == behind && a.visible(d) && a.hits(m, d, x, y) {
				return d, a.gripAt(m, d, x, y)
			}
		}
	}
	return nil, -1
}

// visible reports whether d shows on the chart's bars: not hidden by the
// object tree's eye, nor on this bar size.
func (a *application) visible(d *drawing) bool { return !d.Hidden && !hiddenOn(d, a.interval) }

// drawingLocked reports whether d stays put: locked itself, or all of them
// by the column's padlock, which leaves each one's own lock as it was.
func (a *application) drawingLocked(d *drawing) bool { return a.set.LockDrawings || d.Locked }

// drawDrawings paints completed foreground drawings and records their hit boxes.
func (a *application) drawDrawings(p *ui.Painter, plot ui.Rect, m mapper, k palette) {
	clear(a.textBox)
	if a.set.HideDrawings {
		return
	}
	ds := a.set.Drawings[a.symbol]
	for i := range ds {
		if !ds[i].Behind && a.visible(&ds[i]) {
			a.drawOne(p, plot, m, k, &ds[i])
		}
	}
}

// drawDrawingInteraction paints a drawing in progress and the selected or hovered
// grips. Its result tells the retained overlay when to paint the grip cursor.
func (a *application) drawDrawingInteraction(p *ui.Painter, plot ui.Rect, m mapper, k palette, hx, hy float32, over bool) bool {
	if a.set.HideDrawings {
		return false
	}
	if d := a.creating; d != nil {
		a.drawOne(p, plot, m, k, d)
		if d.Kind != "brush" {
			a.drawGrips(p, plot, m, k, d, pointGrips(len(d.Pts)), -1)
		}
		return false
	}
	var hov *drawing
	lit := -1 // the grip under the pointer, or being dragged
	switch {
	case a.drag == dragDrawing:
		hov, lit = a.selected(), a.handle
	case over && a.tool == "" && a.drag == dragNone:
		hov, lit = a.hitDrawing(m, hx, hy)
	}
	sel := a.selected()
	if sel != nil && sel != hov && !a.drawingLocked(sel) && a.visible(sel) {
		a.drawGrips(p, plot, m, k, sel, grips(sel), -1)
	}
	if hov != nil && !a.drawingLocked(hov) { // a locked drawing shows no grips
		a.drawGrips(p, plot, m, k, hov, grips(hov), lit)
	}
	return lit >= 0 && over && hx <= plot.W && hy < plot.H
}

// drawBehind draws the drawings sent under the candles, before them; their
// grips come with the others', over the candles.
func (a *application) drawBehind(p *ui.Painter, plot ui.Rect, m mapper, k palette) {
	if a.set.HideDrawings {
		return
	}
	ds := a.set.Drawings[a.symbol]
	for i := range ds {
		if ds[i].Behind && a.visible(&ds[i]) {
			a.drawOne(p, plot, m, k, &ds[i])
		}
	}
}

// drawGrips draws gs of d, the grip lit filled.
func (a *application) drawGrips(p *ui.Painter, plot ui.Rect, m mapper, k palette, d *drawing, gs []grip, lit int) {
	if d.Kind == "avwap" {
		if _, _, ok := avwapAnchorXY(m, d); !ok {
			return
		}
	}
	col := drawColor(d, k)
	for i, g := range gs {
		x, y := g.xy(m, d)
		c := ui.Rect{X: plot.X + x - handleRadius, Y: plot.Y + y - handleRadius, W: 2 * handleRadius, H: 2 * handleRadius}
		radius := float32(handleRadius)
		if g.edge() {
			radius = 1.5
		}
		fill := k.bg
		if i == lit {
			fill = col
		}
		p.Fill(c, fill, radius)
		p.Border(c, col, 1.5, radius)
	}
}

func (a *application) drawOne(p *ui.Painter, plot ui.Rect, m mapper, k palette, d *drawing) {
	col, w, style := drawColor(d, k), lineWidth(d), d.Style
	at := func(pt point) (float32, float32) {
		x, y := m.xy(pt)
		return plot.X + x, plot.Y + y
	}
	if isPosition(d.Kind) {
		a.drawPosition(p, plot, m, k, d)
		return
	}
	left, right := plot.X, plot.X+plot.W
	x0, y0 := at(d.Pts[0])
	switch d.Kind {
	case "hline", "hray":
		if d.Kind == "hray" {
			left = x0
		}
		strokeLine(p, left, y0, right, y0, w, col, style)
		lineText(p, d, left, y0, right, y0, textColor(d, col))
		return
	case "vline":
		strokeLine(p, x0, plot.Y, x0, plot.Y+plot.H, w, col, style)
		lineText(p, d, x0, plot.Y+plot.H, x0, plot.Y, textColor(d, col))
		return
	case "avwap":
		a.drawAVWAP(p, plot, m, k, d)
		return
	case "text":
		sp := textSpan(d, d.Text, col)

		tw, th := paintTextSize(p, 0, sp)
		box := ui.Rect{X: x0 - 2, Y: y0 - th/2 - 2, W: tw + 4, H: th + 4}
		if backOn(d) || d.Border {
			box = ui.Rect{X: x0 - 6, Y: y0 - th/2 - 4, W: tw + 12, H: th + 8}
		}
		if backOn(d) {
			p.Fill(box, backColor(d, col), 4)
		}
		if d.Border {
			p.Border(box, d.Color2.or(col), 1, 4)
		}
		p.RichText(x0, y0-th/2, 0, sp)
		a.textBox[d.ID] = ui.Rect{X: box.X - plot.X, Y: box.Y - plot.Y, W: box.W, H: box.H}
		return
	case "arrow_up", "arrow_down":
		box := drawArrow(p, d, x0, y0, col)
		a.textBox[d.ID] = ui.Rect{X: box.X - plot.X, Y: box.Y - plot.Y, W: box.W, H: box.H}
		return
	case "brush":
		l := liner{p: p, w: w, c: col}
		if style != lineSolid { // dashes along a freehand stroke, segment by segment
			for i := 1; i < len(d.Pts); i++ {
				x1, y1 := at(d.Pts[i])
				strokeLine(p, x0, y0, x1, y1, w, col, style)
				x0, y0 = x1, y1
			}
			return
		}
		l.moveTo(x0, y0)
		for _, pt := range d.Pts[1:] {
			l.lineTo(at(pt))
		}
		l.flush()
		return
	}
	x1, y1 := at(d.Pts[1])
	switch d.Kind {
	case "callout":
		box := drawCallout(p, d, x0, y0, x1, y1, col, a.set.Chart.Background.or(k.bg), k.text)
		a.textBox[d.ID] = ui.Rect{X: box.X - plot.X, Y: box.Y - plot.Y, W: box.W, H: box.H}
	case "trend", "ray":
		ex0, ey0, ex1, ey1 := extendedIn(d, left, right, x0, y0, x1, y1)
		strokeLine(p, ex0, ey0, ex1, ey1, w, col, style)
		lineText(p, d, x0, y0, x1, y1, textColor(d, col))
		if statsOn(d) {
			angle := -math.Atan2(float64(y1-y0), float64(x1-x0)) * 180 / math.Pi
			a.statsBox(p, plot, k, trendStats(m, d.Pts[0], d.Pts[1], a.chartDecimals(d.Pts[0].P), angle), x1, y1, col)
		}
	case "channel":
		off := channelOffset(m, d)
		ax0, ay0, ax1, ay1 := extendedIn(d, left, right, x0, y0, x1, y1)
		if backOn(d) {
			var band ui.Path
			band.MoveTo(ax0, ay0).LineTo(ax1, ay1).LineTo(ax1, ay1+off).LineTo(ax0, ay0+off).Close()
			p.FillPath(&band, backColor(d, col))
		}
		strokeLine(p, ax0, ay0, ax1, ay1, w, col, style)
		strokeLine(p, ax0, ay0+off, ax1, ay1+off, w, col, style)
		if midOn(d) {
			strokeLine(p, ax0, ay0+off/2, ax1, ay1+off/2, 1, col.Alpha(0.5), lineDashed)
		}
	case "rect":
		l, r := spanX(d, left, right, x0, x1)
		box := ui.Rect{X: l, Y: min(y0, y1), W: r - l, H: float32(math.Abs(float64(y1 - y0)))}
		if backOn(d) {
			p.Fill(box, backColor(d, col), 0)
		}
		strokeBox(p, box, w, col, style)
		if midOn(d) {
			strokeLine(p, l, box.Y+box.H/2, r, box.Y+box.H/2, 1, col.Alpha(0.6), lineDashed)
		}
		boxText(p, d, box, textColor(d, col))
	case "fib":
		a.drawFib(p, plot, m, d, x0, y0, x1, y1, col, w)
	case "fib_channel":
		a.drawFibChannel(p, plot, m, d, x0, y0, x1, y1, col, w)
	case "gann_box":
		a.drawGannBox(p, plot, m, d, x0, y0, x1, y1, col, w)
	case "path":
		for _, pt := range d.Pts[1:] {
			x1, y1 = at(pt)
			strokeLine(p, x0, y0, x1, y1, w, col, style)
			x0, y0 = x1, y1
		}
		pathHead(p, d, at, w, col)
	case "range":
		a.drawRange(p, plot, m, k, d, x0, y0, x1, y1)
	case "vprange":
		drawFixedRange(p, plot, m, k, d)
	}
}

// extendedIn is extended, kept to the plot from left to right: so that a
// background between extended lines is no wider than it.
func extendedIn(d *drawing, left, right, x0, y0, x1, y1 float32) (float32, float32, float32, float32) {
	x0, y0, x1, y1 = extended(d, x0, y0, x1, y1)
	t0, t1 := clipSeg(x0, y0, x1, y1, left-4, -1e9, right+4, 1e9)
	if t1 <= t0 || x0 == x1 {
		return x0, y0, x1, y1
	}
	dx, dy := x1-x0, y1-y0
	return x0 + dx*t0, y0 + dy*t0, x0 + dx*t1, y0 + dy*t1
}

// statsBox reads lines out in a box by the point x, y, in the drawing's color.
func (a *application) statsBox(p *ui.Painter, plot ui.Rect, k palette, lines []string, x, y float32, col mygostyle.Color) {
	spans := make([]ui.Span, len(lines))
	var bw, bh float32
	for i, s := range lines {
		spans[i] = span(s, 11.5, k.text, map[bool]int{true: 600, false: 0}[i == 0])

		w, h := paintTextSize(p, 0, spans[i])
		bw, bh = max(bw, w), bh+h
	}
	bw, bh = bw+14, bh+8
	bx, by := min(x+10, plot.X+plot.W-bw-4), y+10
	if by+bh > plot.Y+plot.H {
		by = y - 10 - bh
	}
	box := ui.Rect{X: bx, Y: by, W: bw, H: bh}
	p.Fill(box, k.bg.Alpha(0.92), 4)
	p.Border(box, col, 1, 4)
	ty := by + 4
	for _, sp := range spans {
		_, h := paintTextSize(p, 0, sp)
		p.RichText(bx+7, ty, 0, sp)
		ty += h
	}
}

// fibSize is the size of a retracement's labels.
func fibSize(d *drawing) float32 {
	if d.Size > 0 {
		return float32(d.Size)
	}
	return 11
}

// drawFib draws a retracement: its levels across from one point to the
// other, or on as it extends, the bands between them, their labels, and
// the line between the points.
func (a *application) drawFib(p *ui.Painter, plot ui.Rect, m mapper, d *drawing, x0, y0, x1, y1 float32, col mygostyle.Color, w float32) {
	l, r := spanX(d, plot.X, plot.X+plot.W, x0, x1)
	on := shownLevels(d)
	colOf := func(lv fibLevel) mygostyle.Color { return levelColor(d, lv, col) }
	yOf := func(lv fibLevel) float32 { return plot.Y + m.y(fibPrice(d, lv.V)) }
	if backOn(d) {
		for i := 1; i < len(on); i++ {
			ya, yb := yOf(on[i-1]), yOf(on[i])
			p.Fill(ui.Rect{X: l, Y: min(ya, yb), W: r - l, H: float32(math.Abs(float64(yb - ya)))}, colOf(on[i]).Alpha(fibOpacity(d)), 0)
		}
	}
	if fibTrendOn(d) {
		strokeLine(p, x0, y0, x1, y1, 1, col.Alpha(0.6), lineDashed)
	}
	dec := a.chartDecimals(d.Pts[0].P)
	for _, lv := range on {
		ly, c := yOf(lv), colOf(lv)
		strokeLine(p, l, ly, r, ly, w, c, d.Style)
		text := fibText(d, lv, fibPrice(d, lv.V), dec)
		if text == "" {
			continue
		}
		sp := span(text, fibSize(d), c, 0)
		if d.LabelSide == 1 {
			label(p, r-4, ly-fibSize(d)*0.75, sp, alignEnd)
		} else {
			label(p, l+4, ly-fibSize(d)*0.75, sp, alignStart)
		}
	}
}

// shownLevels are d's levels that show, from the lowest value up.
func shownLevels(d *drawing) []fibLevel {
	var on []fibLevel
	for _, lv := range fibLevels(d) {
		if !lv.Off {
			on = append(on, lv)
		}
	}
	slices.SortStableFunc(on, func(a, b fibLevel) int { return cmp.Compare(a.V, b.V) })
	return on
}

// levelColor is the color of d's level lv: its own, or d's line's col.
func levelColor(d *drawing, lv fibLevel, col mygostyle.Color) mygostyle.Color {
	if oneColor(d) || !lv.C.set() {
		return col
	}
	return mygostyle.Color(lv.C)
}

// drawFibChannel draws a Fibonacci channel: its levels as lines parallel
// to the one between its first two points, 0 on it and 1 through its third,
// run on as it extends, the bands between them and their labels at the
// left or right end.
func (a *application) drawFibChannel(p *ui.Painter, plot ui.Rect, m mapper, d *drawing, x0, y0, x1, y1 float32, col mygostyle.Color, w float32) {
	off := channelOffset(m, d)
	ax0, ay0, ax1, ay1 := extendedIn(d, plot.X, plot.X+plot.W, x0, y0, x1, y1)
	on := shownLevels(d)
	if backOn(d) {
		for i := 1; i < len(on); i++ {
			oa, ob := levelShare(d, on[i-1].V)*off, levelShare(d, on[i].V)*off
			var band ui.Path
			band.MoveTo(ax0, ay0+oa).LineTo(ax1, ay1+oa).LineTo(ax1, ay1+ob).LineTo(ax0, ay0+ob).Close()
			p.FillPath(&band, levelColor(d, on[i], col).Alpha(fibOpacity(d)))
		}
	}
	// The labels go by the left or right end of the line between its points.
	lx, ly, align, dx := x0, y0, alignStart, float32(4)
	if (x1 < x0) != (d.LabelSide == 1) {
		lx, ly = x1, y1
	}
	if d.LabelSide == 1 {
		align, dx = alignEnd, -4
	}
	dec := a.chartDecimals(d.Pts[0].P)
	for _, lv := range on {
		o, c := levelShare(d, lv.V)*off, levelColor(d, lv, col)
		strokeLine(p, ax0, ay0+o, ax1, ay1+o, w, c, d.Style)
		if text := fibText(d, lv, m.sc.at(ly+o-plot.Y, m.ax), dec); text != "" {
			label(p, lx+dx, ly+o-fibSize(d)*0.75, span(text, fibSize(d), c, 0), align)
		}
	}
}

// gannLevels are a Gann box's divisions, as TradingView's, across its
// prices and its times alike.
func gannLevels() []fibLevel {
	return []fibLevel{
		{0, hx("#787b86"), false}, {0.25, hx("#ff9800"), false}, {0.382, hx("#00bcd4"), false},
		{0.5, hx("#4caf50"), false}, {0.618, hx("#089981"), false}, {0.75, hx("#2962ff"), false},
		{1, hx("#787b86"), false},
	}
}

// drawGannBox draws a Gann box: its background between its corners, its
// levels across as prices and down as times, labeled by the side and over
// the top, each with the box's sides along it, and its two diagonals; its
// settings turn off either set of levels and the diagonals.
func (a *application) drawGannBox(p *ui.Painter, plot ui.Rect, m mapper, d *drawing, x0, y0, x1, y1 float32, col mygostyle.Color, w float32) {
	box := ui.Rect{X: min(x0, x1), Y: min(y0, y1), W: float32(math.Abs(float64(x1 - x0))), H: float32(math.Abs(float64(y1 - y0)))}
	if backOn(d) {
		p.Fill(box, backColor(d, col), 0)
	}
	lx, align, dx := box.X, alignEnd, float32(-4)
	if d.LabelSide == 1 {
		lx, align, dx = box.X+box.W, alignStart, 4
	}
	dec, size := a.chartDecimals(d.Pts[0].P), fibSize(d)
	type timeLabel struct {
		x  float32
		sp ui.Span
	}
	var times []timeLabel
	priceOn, timeOn := d.PriceLevels.on(true), d.TimeLevels.on(true)
	for _, lv := range shownLevels(d) {
		f, c := levelShare(d, lv.V), levelColor(d, lv, col)
		gx, gy := x0+(x1-x0)*f, y0+(y1-y0)*f
		if timeOn {
			strokeLine(p, gx, box.Y, gx, box.Y+box.H, 1, c, d.Style)
			if text := levelName(d, lv.V); text != "" {
				times = append(times, timeLabel{gx, span(text, size, c, 0)})
			}
		}
		if priceOn {
			strokeLine(p, box.X, gy, box.X+box.W, gy, 1, c, d.Style)
			if text := fibText(d, lv, m.sc.at(gy-plot.Y, m.ax), dec); text != "" {
				label(p, lx+dx, gy, span(text, size, c, 0), align)
			}
		}
	}
	// The times over the top, left to right, each that has room beside the last.
	slices.SortFunc(times, func(a, b timeLabel) int { return cmp.Compare(a.x, b.x) })
	end := float32(math.Inf(-1))
	for _, tl := range times {
		if w, _ := paintTextSize(p, 0, tl.sp); tl.x-w/2 >= end+4 {
			label(p, tl.x, box.Y-size*0.75, tl.sp, alignCenter)
			end = tl.x + w/2
		}
	}
	if d.Diagonals.on(true) {
		strokeLine(p, x0, y0, x1, y1, 1, col.Alpha(0.7), d.Style)
		strokeLine(p, x0, y1, x1, y0, 1, col.Alpha(0.7), d.Style)
	}
	switch {
	case priceOn && timeOn:
		strokeBox(p, box, w, col, d.Style)
	case priceOn:
		strokeLine(p, box.X, box.Y, box.X+box.W, box.Y, w, col, d.Style)
		strokeLine(p, box.X, box.Y+box.H, box.X+box.W, box.Y+box.H, w, col, d.Style)
	case timeOn:
		strokeLine(p, box.X, box.Y, box.X, box.Y+box.H, w, col, d.Style)
		strokeLine(p, box.X+box.W, box.Y, box.X+box.W, box.Y+box.H, w, col, d.Style)
	}
}

// pathHead draws the arrowheads at a path's ends, each pointing on from the
// nearest point before it elsewhere.
func pathHead(p *ui.Painter, d *drawing, at func(point) (float32, float32), w float32, col mygostyle.Color) {
	head := func(tip, step int) {
		tx, ty := at(d.Pts[tip])
		for i := tip + step; i >= 0 && i < len(d.Pts); i += step {
			fx, fy := at(d.Pts[i])
			l := float32(math.Hypot(float64(tx-fx), float64(ty-fy)))
			if l < 1 {
				continue
			}
			ux, uy, size := (tx-fx)/l, (ty-fy)/l, max(14, 4*w) // past the grip on its tip
			// Back along the line and out to either side, 30° off it.
			bx, by := tx-ux*size*0.87, ty-uy*size*0.87
			strokeLine(p, bx-uy*size/2, by+ux*size/2, tx, ty, w, col, lineSolid)
			strokeLine(p, bx+uy*size/2, by-ux*size/2, tx, ty, w, col, lineSolid)
			return
		}
	}
	if d.StartHead.on(false) {
		head(0, 1)
	}
	if d.EndHead.on(true) {
		head(len(d.Pts)-1, -1)
	}
}

// drawRange is the price range: the box between its points, an arrow from
// the first price to the second, and how far that is in price, percent,
// bars and time.
func (a *application) drawRange(p *ui.Painter, plot ui.Rect, m mapper, k palette, d *drawing, x0, y0, x1, y1 float32) {
	from, to := d.Pts[0], d.Pts[1]
	col := d.Color.or(mygostyle.Hex(barUp))
	if to.P < from.P {
		col = d.Color2.or(mygostyle.Hex(barDown))
	}
	l, r, top, bottom := min(x0, x1), max(x0, x1), min(y0, y1), max(y0, y1)
	if backOn(d) {
		p.Fill(ui.Rect{X: l, Y: top, W: r - l, H: bottom - top}, col.Alpha(0.15), 0)
	}
	cx := (l + r) / 2
	lw := max(lineWidth(d)-0.5, 1.5)
	strokeLine(p, cx, y0, cx, y1, lw, col, lineSolid)
	head := float32(5)
	if y1 > y0 {
		head = -5
	}
	strokeLine(p, cx-5, y1+head, cx, y1, lw, col, lineSolid)
	strokeLine(p, cx+5, y1+head, cx, y1, lw, col, lineSolid)
	if !statsOn(d) {
		return
	}
	dec := a.chartDecimals(from.P)
	move, pct := to.P-from.P, 0.0
	if from.P != 0 {
		pct = move / from.P * 100
	}
	bars := int(math.Round(m.idx(to.T) - m.idx(from.T)))
	size := float32(12)
	if d.Size > 0 {
		size = float32(d.Size)
	}
	ink := onColor(col)
	lines := []ui.Span{
		span(fmt.Sprintf("%s (%+.2f%%)", formatSigned(move, dec), pct), size, ink, 600),
		span(lang.F("%d 根K线 · %s", bars, spanText(to.T-from.T)), size-0.5, ink, 0),
	}
	var bw, bh float32
	for _, sp := range lines {
		w, h := paintTextSize(p, 0, sp)
		bw, bh = max(bw, w), bh+h
	}
	bw, bh = bw+16, bh+10
	// Past the end the arrow points to, unless the plot has no room there.
	above, below := top-6-bh, bottom+6
	by := below
	if to.P >= from.P && above >= plot.Y || below+bh > plot.Y+plot.H {
		by = above
	}
	box := ui.Rect{X: cx - bw/2, Y: by, W: bw, H: bh}
	p.Fill(box, col, 4)
	ty := box.Y + 5
	for _, sp := range lines {
		w, h := paintTextSize(p, 0, sp)
		p.RichText(cx-w/2, ty, 0, sp)
		ty += h
	}
}

// spanText is a stretch of time, as the price range reads it.
func spanText(ms int64) string {
	s := ms / 1000
	if s < 0 {
		s = -s
	}
	d, h, m := s/86400, s/3600%24, s/60%60
	switch {
	case d > 0 && h > 0:
		return lang.F("%d天%d小时", d, h)
	case d > 0:
		return lang.F("%d天", d)
	case h > 0 && m > 0:
		return lang.F("%d小时%d分", h, m)
	case h > 0:
		return lang.F("%d小时", h)
	}
	return lang.F("%d分", m)
}

// drawDrawingLabels puts where drawings are on the axes, as they show it:
// prices on the price axis, times on the time axis, whose top is bottom.
func (a *application) drawDrawingLabels(p *ui.Painter, plot ui.Rect, m mapper, k palette, priceText func(float64) string, size, bottom float32) {
	if a.set.HideDrawings {
		return
	}
	st, iv := &a.set.Chart, a.intervalMs()
	for i := range a.set.Drawings[a.symbol] {
		d := &a.set.Drawings[a.symbol][i]
		if !labelsOn(d) || !a.visible(d) || !hasLabels(d.Kind) {
			continue
		}
		col := drawColor(d, k)
		if d.Kind == "avwap" {
			if _, pts := a.anchored(m.bars, d); len(pts) > 0 {
				pr := pts[len(pts)-1].VWAP
				if y := m.y(pr); y >= 0 && y <= plot.H {
					y += plot.Y
					p.Fill(ui.Rect{X: plot.X + plot.W, Y: y - 10, W: axisW, H: 20}, col, 2)
					label(p, plot.X+plot.W+8, y, span(priceText(pr), size+0.5, onColor(col), 0), alignStart)
				}
			}
			continue
		}
		pts := d.Pts
		if d.Kind == "hline" || d.Kind == "hray" || d.Kind == "vline" {
			pts = pts[:1]
		}
		for _, pt := range pts {
			if d.Kind != "vline" {
				if y := m.y(pt.P); y >= 0 && y <= plot.H {
					y += plot.Y
					p.Fill(ui.Rect{X: plot.X + plot.W, Y: y - 10, W: axisW, H: 20}, col, 2)
					label(p, plot.X+plot.W+8, y, span(priceText(pt.P), size+0.5, onColor(col), 0), alignStart)
				}
			}
			if d.Kind == "hline" || d.Kind == "hray" {
				continue
			}
			x := m.x(pt.T)
			if x < 0 || x > plot.W {
				continue
			}
			ts := span(st.crossTime(pt.T, iv), size+0.5, onColor(col), 0)

			w, _ := paintTextSize(p, 0, ts)
			bx := min(max(plot.X+x-w/2-8, plot.X), plot.X+plot.W-w-16)
			p.Fill(ui.Rect{X: bx, Y: bottom + 3, W: w + 16, H: timeH - 6}, col, 2)
			label(p, bx+8, bottom+timeH/2, ts, alignStart)
		}
	}
}

// drawColor is d's color as set, else its kind's: an arrow up rises in the
// up color, one down falls in the down color, the rest take the accent.
func drawColor(d *drawing, k palette) mygostyle.Color {
	switch d.Kind {
	case "arrow_up":
		return d.Color.or(k.up)
	case "arrow_down":
		return d.Color.or(k.down)
	}
	return d.Color.or(k.accent)
}

// arrowSize is an arrow marker's height in DIPs.
func arrowSize(d *drawing) float32 {
	if d.Size > 0 {
		return float32(d.Size)
	}
	return 18
}

// drawArrow draws an arrow marker with its tip at x, y, pointing up from
// below or down from above, and its label past its tail. It returns the
// box it covers, for a click to take it.
func drawArrow(p *ui.Painter, d *drawing, x, y float32, col mygostyle.Color) ui.Rect {
	up, _ := arrowKind(d.Kind)
	h := arrowSize(d)
	w, sw, head := h*0.8, h*0.36, h*0.5
	dir := float32(1) // from the tip toward the tail
	if !up {
		dir = -1
	}
	var path ui.Path
	path.MoveTo(x, y).LineTo(x+w/2, y+dir*head).LineTo(x+sw/2, y+dir*head).LineTo(x+sw/2, y+dir*h).
		LineTo(x-sw/2, y+dir*h).LineTo(x-sw/2, y+dir*head).LineTo(x-w/2, y+dir*head).Close()
	p.FillPath(&path, col)
	box := ui.Rect{X: x - w/2, Y: min(y, y+dir*h), W: w, H: h}
	if d.Text == "" {
		return box
	}
	sp := span(d.Text, 12, textColor(d, col), 600)
	sp.Style = mygostyle.Of(sp.Style, mygostyle.Italic(d.Italic))

	tw, th := paintTextSize(p, 0, sp)
	ty := y + h + 3
	if !up {
		ty = y - h - 3 - th
	}
	p.RichText(x-tw/2, ty, 0, sp)
	l, r := min(box.X, x-tw/2), max(box.X+box.W, x+tw/2)
	t, b := min(box.Y, ty), max(box.Y+box.H, ty+th)
	return ui.Rect{X: l, Y: t, W: r - l, H: b - t}
}

// drawCallout draws a callout: its text in a rounded bubble centered on
// x1, y1, edged in its color, and a leader from the bubble to the dot at
// x0, y0 it points at. It returns the bubble.
func drawCallout(p *ui.Painter, d *drawing, x0, y0, x1, y1 float32, col, bg, ink mygostyle.Color) ui.Rect {
	sp := textSpan(d, d.Text, d.TextColor.or(ink))
	if d.Text == "" { // what to type, till it is
		sp = textSpan(d, lang.T("标注"), d.TextColor.or(ink).Alpha(0.45))
	}

	tw, th := paintTextSize(p, 0, sp)
	tw, th = max(tw, 16), max(th, float32(textSize(d))*1.2)
	box := ui.Rect{X: x1 - tw/2 - 10, Y: y1 - th/2 - 6, W: tw + 20, H: th + 12}
	// The leader runs from the dot to where it meets the bubble's edge.
	if t0, _ := clipSeg(x0, y0, x1, y1, box.X, box.Y, box.X+box.W, box.Y+box.H); t0 > 0 {
		strokeLine(p, x0, y0, x0+(x1-x0)*t0, y0+(y1-y0)*t0, 1.5, col, lineSolid)
	}
	p.Fill(ui.Rect{X: x0 - 3.5, Y: y0 - 3.5, W: 7, H: 7}, col, 3.5)
	if backOn(d) {
		fill := bg.Mix(col, 0.12)
		if d.Fill.set() {
			fill = mygostyle.Color(d.Fill)
		}
		p.Fill(box, fill, 6)
	}
	p.Border(box, col, 1.5, 6)
	p.RichText(x1-tw/2, y1-th/2, 0, sp)
	return box
}
