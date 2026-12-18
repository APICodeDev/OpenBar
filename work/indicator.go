package main

import (
	"maps"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"

	mygostyle "github.com/egoist/mygo/style"

	"candle/lang"
	"candle/market"
	"candle/pine"
)

// Technical indicators, after TradingView's: MA, EMA and BOLL over the
// candles, MACD, RSI, KDJ and volume in panes of their own below them. The
// settings keep one list for every market; each one's values are kept and
// brought up to date from the newest bar on.

// How a plot draws its values.
const (
	plotLine   = iota
	plotHist   // bars up or down from zero, as MACD's histogram
	plotVolume // bars up from the pane's bottom, rising or falling as the candles
	plotMark   // a dot at its value, on the few bars it has one
)

// The colors of the bars, of the position boxes and of the price range,
// TradingView's: of their own, not the candles', which can be lost on the
// background (white rising candles on white).
const (
	barUp   = "#26a69a"
	barDown = "#ef5350"
)

type plotDef struct {
	name  string // as the legend and the settings name it
	color string // the default; a bar plot's above zero, or rising
	down  string // a bar plot's below zero, or falling
	style int
	free  bool // left out of the price scale's range, as bands far from the candles

	// A script's plots: their width, whether they are worked out only
	// (display.none), and whether their color changes from bar to bar.
	width           float64
	hidden, dynamic bool
}

func line(name, color string) plotDef { return plotDef{name: name, color: color, style: plotLine} }

func pnum(name string, def, lo, hi, step float64) paramDef {
	return paramDef{name: name, def: def, lo: lo, hi: hi, step: step}
}

type paramDef struct {
	name              string
	def, lo, hi, step float64
	kind              int      // paramNumber…
	opts              []option // a choice's, keyed by place
	tip               string
	quiet             bool   // a script's input whose display leaves it out of the legend
	group, inline     string // a script's input's group, and the line it shares with others of its inline
}

// What a parameter is.
const (
	paramNumber    = iota
	paramBool      // 1 or 0
	paramChoice    // the place of one of opts
	paramColor     // a color packed as pine.Pack does
	paramFixed     // a script's text input without choices: not set
	paramNumChoice // a number, one of opts, keyed by its text
	paramLevel     // a pane's dashed level; set in the dialog, not listed in the legend
)

// plevel is a horizontal level across a pane, editable like a number.
func plevel(name string, def, lo, hi, step float64) paramDef {
	return paramDef{name: name, def: def, lo: lo, hi: hi, step: step, kind: paramLevel}
}

// indKind is a kind of indicator.
type indKind struct {
	key, short, name string
	alias            string // more words the search finds it by
	pane             bool   // drawn in a pane of its own, else over the candles
	params           []paramDef
	presets          []float64 // first params, one per instance, so that MA comes as MA5, MA10…
	plots            []plotDef
	state            int       // arrays of working values kept after the plots'
	levels           []float64 // dashed lines across the pane
	band             bool      // the space between the two levels shaded
	fill             []int     // two plots the space between is shaded
	decimals         int       // the values': -1 the prices', -2 volumes, else fixed
	source, offset   bool      // what it is worked out from can be picked; it can be drawn shifted
	calc             func(b []market.Bar, src func(int) float64, p []float64, out [][]float64, from int)
	live             liveKind // in place of calc, for a kind worked out from what streams in besides the bars
	// paint draws a kind over the candles in place of its lines, as the big
	// trades' bubbles.
	paint func(a *application, cv canvas, ind *indicator, k *indKind, s *series)
	under bool // paint draws behind the candles

	category string       // the section of the list of indicators it is in
	script   *pine.Script // a Pine script's, which works it out in place of calc
	custom   string       // a script of the user's: its file; else ""
	broken   string       // why a script of the user's cannot run: it has an error, or is gone
	rev      int64        // a script of the user's: its file's time and size when read
}

// A liveKind works a kind's values out from what streams in besides the
// bars, as open interest, trades or liquidations do, for the chart being
// drawn (a.cell). rev starts what it needs coming, if not yet, and is the
// revision of what has come for the chart, which changes as more does: the
// values are worked out again, all of them, by fill, when it changes or the
// bars do. fill leaves NaN where nothing has come for a bar.
type liveKind interface {
	rev(a *application) int64
	fill(a *application, bars []market.Bar, p []float64, out [][]float64)
}

// The sections of the list of indicators, in order.
var categories = []string{"自定义", "策略", "形态", "均线", "通道", "趋势", "震荡", "波动", "成交量", "订单流"}

// sources are what a kind can be worked out from, after TradingView's.
var sources = []option{{"", "收盘价"}, {"open", "开盘价"}, {"high", "最高价"}, {"low", "最低价"},
	{"hl2", "(高+低)/2"}, {"hlc3", "(高+低+收)/3"}, {"ohlc4", "(开+高+低+收)/4"}}

// source is bar i's value as key picks it.
func source(b []market.Bar, key string) func(int) float64 {
	switch key {
	case "open":
		return func(i int) float64 { return b[i].O }
	case "high":
		return func(i int) float64 { return b[i].H }
	case "low":
		return func(i int) float64 { return b[i].L }
	case "hl2":
		return func(i int) float64 { return (b[i].H + b[i].L) / 2 }
	case "hlc3":
		return func(i int) float64 { return (b[i].H + b[i].L + b[i].C) / 3 }
	case "ohlc4":
		return func(i int) float64 { return (b[i].O + b[i].H + b[i].L + b[i].C) / 4 }
	}
	return func(i int) float64 { return b[i].C }
}

var indKinds = []indKind{
	{key: "ma", short: "MA", name: "移动平均线", alias: "均线 SMA", decimals: -1, source: true, offset: true, category: "均线",
		params:  []paramDef{pnum("周期", 5, 1, 1000, 1)},
		presets: []float64{5, 10, 20, 30, 60, 120},
		plots:   []plotDef{line("MA", "#f0b90b")}, calc: calcMA},
	{key: "ema", short: "EMA", name: "指数移动平均线", alias: "均线", decimals: -1, source: true, offset: true, category: "均线",
		params:  []paramDef{pnum("周期", 12, 1, 1000, 1)},
		presets: []float64{12, 26, 50, 100, 200},
		plots:   []plotDef{line("EMA", "#f0b90b")}, calc: calcEMA},
	{key: "boll", short: "BOLL", name: "布林带", alias: "BB Bollinger", decimals: -1, source: true, offset: true, category: "通道",
		params: []paramDef{pnum("周期", 20, 1, 500, 1), pnum("倍数", 2, 0.1, 10, 0.1)},
		plots:  []plotDef{line("中轨", "#ff6d00"), line("上轨", "#2962ff"), line("下轨", "#2962ff")},
		fill:   []int{1, 2}, calc: calcBOLL},
	{key: "macd", short: "MACD", name: "指数平滑异同移动平均线", pane: true, decimals: -1, source: true, category: "震荡",
		params: []paramDef{pnum("快线", 12, 1, 500, 1), pnum("慢线", 26, 1, 500, 1), pnum("信号线", 9, 1, 500, 1)},
		plots:  []plotDef{line("DIF", "#2962ff"), line("DEA", "#ff6d00"), {name: "柱", color: barUp, down: barDown, style: plotHist}},
		state:  2, levels: []float64{0}, calc: calcMACD},
	{key: "rsi", short: "RSI", name: "相对强弱指数", pane: true, decimals: 2, source: true, category: "震荡",
		params: []paramDef{pnum("周期", 14, 1, 500, 1), plevel("超买", 70, 0, 100, 1), plevel("超卖", 30, 0, 100, 1)},
		plots:  []plotDef{line("RSI", "#7e57c2")},
		state:  2, levels: []float64{70, 30}, band: true, calc: calcRSI},
	{key: "kdj", short: "KDJ", name: "随机指标", alias: "Stochastic", pane: true, decimals: 2, category: "震荡",
		params: []paramDef{
			pnum("周期", 9, 1, 500, 1), pnum("K 平滑", 3, 1, 100, 1), pnum("D 平滑", 3, 1, 100, 1),
			plevel("超买", 80, 0, 100, 1), plevel("超卖", 20, 0, 100, 1),
		},
		plots:  []plotDef{line("K", "#2962ff"), line("D", "#ff9800"), line("J", "#e040fb")},
		levels: []float64{80, 20}, calc: calcKDJ},
	{key: "vol", short: "VOL", name: "成交量", alias: "Volume", pane: true, decimals: -2, category: "成交量",
		params: []paramDef{pnum("均线周期", 20, 0, 500, 1)},
		plots:  []plotDef{{name: "成交量", color: barUp, down: barDown, style: plotVolume}, line("均线|线", "#2962ff")}, calc: calcVOL},
	{key: "amo", short: "AMO", name: "成交额（估算）", alias: "Turnover Amount 成交金额", pane: true, decimals: -2, category: "成交量",
		params: []paramDef{pnum("均线周期", 20, 0, 500, 1)},
		plots:  []plotDef{{name: "成交额", color: barUp, down: barDown, style: plotVolume}, line("均线|线", "#2962ff")}, calc: calcAMO},
	{key: "vpvr", short: "VPVR", name: "成交量分布", alias: "Volume Profile POC VAH VAL 筹码分布", decimals: -1, category: "成交量",
		params: []paramDef{
			pnum("行数", 24, 10, 120, 1),
			pnum("价值区 %", 70, 10, 100, 1),
			pnum("宽度 %", 30, 10, 60, 5),
			{name: "显示价值区", def: 1, kind: paramBool},
		},
		plots: []plotDef{
			{name: "成交量", color: barUp, down: barDown, style: plotVolume},
			{name: "POC", color: "#ff9800", style: plotLine, width: 2},
			line("价值区", "#2962ff"),
		},
		calc: calcVPVR},
	{key: "oi", short: "OI", name: "持仓量", alias: "Open Interest 未平仓 持仓 衍生品 永续", pane: true, decimals: -2, category: "订单流",
		params: []paramDef{
			{name: "显示", kind: paramChoice, opts: []option{{"0", "持仓量"}, {"1", "持仓量变化"}}},
			{name: "单位", kind: paramChoice, opts: []option{{"0", "币"}, {"1", "USDT"}}},
		},
		plots: []plotDef{line("持仓量", "#f0b90b"), {name: "变化", color: barUp, down: barDown, style: plotHist}},
		live:  oiKind{}},
	{key: "liq", short: "LIQ", name: "爆仓", alias: "Liquidations 强平 清算 衍生品 永续", pane: true, decimals: -2, category: "订单流",
		params: []paramDef{pnum("气泡门槛 USDT", 100_000, 0, 1e9, 10_000)},
		plots:  []plotDef{{name: "空头爆仓", color: barUp, down: barUp, style: plotHist}, {name: "多头爆仓", color: barDown, down: barDown, style: plotHist}},
		live:   liqKind{}},
	{key: "liqmap", short: "LIQMAP", name: "爆仓价位热力图（估算）", alias: "Liquidation heatmap levels 清算 强平 热力图 衍生品 永续", decimals: -1, category: "订单流",
		params: []paramDef{{name: "窗口", def: 1, kind: paramChoice, opts: []option{{"0", "12h"}, {"1", "24h"}, {"2", "3d"}, {"3", "7d"}}}},
		live:   liqMapKind{}},
}

// lineColors take turns among the instances of a one-line kind.
var lineColors = []string{"#f0b90b", "#e040fb", "#2962ff", "#00bcd4", "#ff7043", "#66bb6a"}

// kindOf is the kind keyed key: built in, or a script of the user's. A
// script of the user's that is gone is a kind that draws nothing, so that
// the indicator keeps its settings till it comes back.
func kindOf(key string) (*indKind, bool) {
	for i := range indKinds {
		if indKinds[i].key == key {
			return &indKinds[i], true
		}
	}
	if k := customKind(key); k != nil {
		return k, true
	}
	return nil, false
}

// indicator is one on the chart, as settings.json keeps it.
type indicator struct {
	ID      int64
	Kind    string
	Params  []float64
	Colors  []hexColor      // by plot; unset, the kind's
	Downs   []hexColor      // by plot, a bar plot's second color
	Widths  []float64       // by plot
	Styles  []int           `json:",omitempty"` // by plot: lineSolid, lineDashed or lineDotted; nil, all solid
	PlotOff []bool          `json:",omitempty"` // by plot; true hides plot j
	Hide    map[string]bool `json:",omitempty"` // script layer keys hidden
	Hidden  bool
	HideOn  []string `json:",omitzero"` // the intervals it is hidden on, as TradingView's 可见范围
	// ShapeLocs are the shapes' locations over the script's own, encoded as
	// the location plus one; zero leaves the script's.
	ShapeLocs []int `json:",omitempty"`
	// ShapeColors are the shapes' colors; unset, the script's.
	ShapeColors []hexColor `json:",omitempty"`
	// DrawColors are the drawing objects' colors by layer key ("boxes",
	// "labels", "lines", "tables", "hline:0"…); unset, the script's.
	DrawColors map[string]hexColor `json:",omitempty"`
	// NoLabels hides its newest values on the axes, as TradingView's last
	// value label switch does.
	NoLabels bool `json:",omitempty"`
	// NoStatusValues and NoStatusInputs hide the values and the inputs in the
	// legend's status line, as TradingView's switches do.
	NoStatusValues bool `json:",omitempty"`
	NoStatusInputs bool `json:",omitempty"`
	// Precision is the decimals of its values, encoded as the decimals plus
	// one; zero is the kind's system preset.
	Precision int     `json:",omitempty"`
	Height    float64 `json:",omitempty"` // a pane's share of the chart's height
	Source    string  `json:",omitempty"` // a key of sources, "" the close
	Offset    float64 `json:",omitempty"` // bars the plots are drawn to the right
	Toggles   bool    `json:",omitempty"` // its switches shown under its legend row: see switches
	// NoScale keeps an overlay out of the price axis's auto scale, as
	// TradingView's "No scale": the candles fill the chart, and it runs off
	// it where it strays.
	NoScale bool `json:",omitempty"`
}

// switches are the places of k's parameters that are on or off, a script's
// input.bool, in order.
func (k *indKind) switches() []int {
	var out []int
	for j, pd := range k.params {
		if pd.kind == paramBool {
			out = append(out, j)
		}
	}
	return out
}

// hiddenOnInterval reports whether ind is set not to show on bars of iv.
func (ind *indicator) hiddenOnInterval(iv string) bool { return slices.Contains(ind.HideOn, iv) }

// showsOn reports whether ind is drawn on bars of iv: not hidden by its
// legend's eye, and not hidden on iv by its 可见范围.
func (ind *indicator) showsOn(iv string) bool { return !ind.Hidden && !ind.hiddenOnInterval(iv) }

// currentInterval is the bar size of the chart being drawn or handled.
func (a *application) currentInterval() string {
	if a.cell != nil {
		return a.cell.interval
	}
	return a.interval
}

// indShown reports whether ind is drawn on the chart being drawn: not hidden
// by its legend's eye and not hidden on the chart's bar size.
func (a *application) indShown(ind *indicator) bool {
	return ind != nil && ind.showsOn(a.currentInterval())
}

func (ind *indicator) plotHidden(k *indKind, j int) bool {
	return k != nil && j < len(k.plots) && k.plots[j].hidden || ind != nil && j < len(ind.PlotOff) && ind.PlotOff[j]
}

func (ind *indicator) setPlotHidden(n, j int, off bool) {
	if len(ind.PlotOff) < n {
		po := make([]bool, n)
		copy(po, ind.PlotOff)
		ind.PlotOff = po
	}
	if j >= 0 && j < len(ind.PlotOff) {
		ind.PlotOff[j] = off
	}
	if !slices.Contains(ind.PlotOff, true) {
		ind.PlotOff = nil
	}
}

func (ind *indicator) itemHidden(key string) bool {
	return ind != nil && ind.Hide[key]
}

func (ind *indicator) setItemHidden(key string, off bool) {
	if !off {
		delete(ind.Hide, key)
		if len(ind.Hide) == 0 {
			ind.Hide = nil
		}
		return
	}
	if ind.Hide == nil {
		ind.Hide = map[string]bool{}
	}
	ind.Hide[key] = true
}

// shapeLoc is shape j's location: the one set for it, else the script's.
func (ind *indicator) shapeLoc(j int, sh pine.Shape) int {
	if ind != nil && j >= 0 && j < len(ind.ShapeLocs) && ind.ShapeLocs[j] >= 1 && ind.ShapeLocs[j] <= pine.LocAbsolute+1 {
		return ind.ShapeLocs[j] - 1
	}
	return sh.Location
}

// shapeColor is shape j's color: the one set for it, else the script's fixed
// color, or unset when it changes by the bar.
func (ind *indicator) shapeColor(j int, sh pine.Shape) mygostyle.Color {
	var def mygostyle.Color
	if sh.Color != 0 {
		def = mygostyle.Hex(packedHex(sh.Color))
	}
	if ind != nil && j >= 0 && j < len(ind.ShapeColors) {
		return ind.ShapeColors[j].or(def)
	}
	return def
}

// drawColor is the color set for a script's drawing object layer, if any.
func (ind *indicator) drawColor(key string) (hexColor, bool) {
	if ind == nil || ind.DrawColors == nil {
		return hexColor{}, false
	}
	h, ok := ind.DrawColors[key]
	if !ok || !h.set() {
		return hexColor{}, false
	}
	return h, true
}

func (ind *indicator) setDrawColor(key string, h hexColor) {
	if !h.set() {
		delete(ind.DrawColors, key)
		if len(ind.DrawColors) == 0 {
			ind.DrawColors = nil
		}
		return
	}
	if ind.DrawColors == nil {
		ind.DrawColors = map[string]hexColor{}
	}
	ind.DrawColors[key] = h
}

func (ind *indicator) setShapeColor(j int, h hexColor) {
	if len(ind.ShapeColors) <= j {
		ind.ShapeColors = append(ind.ShapeColors, make([]hexColor, j+1-len(ind.ShapeColors))...)
	}
	ind.ShapeColors[j] = h
}

func (ind *indicator) setShapeLoc(j, loc int) {
	if loc < pine.LocAboveBar || loc > pine.LocAbsolute {
		return
	}
	if len(ind.ShapeLocs) <= j {
		ind.ShapeLocs = append(ind.ShapeLocs, make([]int, j+1-len(ind.ShapeLocs))...)
	}
	ind.ShapeLocs[j] = loc + 1
}

// precision is the decimals its values show, -1 for the kind's system preset.
func (ind *indicator) precision(k *indKind) int {
	if ind != nil && ind.Precision >= 1 && ind.Precision <= 9 {
		return ind.Precision - 1
	}
	return -1
}

// fit is v as the parameter can take it.
func (pd paramDef) fit(v float64) float64 {
	switch pd.kind {
	case paramBool:
		if v != 0 {
			return 1
		}
		return 0
	case paramChoice:
		return min(max(math.Round(v), 0), float64(len(pd.opts)-1))
	case paramColor:
		if _, _, _, _, ok := pine.Unpack(v); ok {
			return v
		}
		return pd.def
	case paramFixed:
		return pd.def
	case paramLevel:
		return min(max(v, pd.lo), pd.hi)
	case paramNumChoice:
		if slices.ContainsFunc(pd.opts, func(o option) bool { return o.key == strconv.FormatFloat(v, 'f', -1, 64) }) {
			return v
		}
		return pd.def
	}
	return min(max(v, pd.lo), pd.hi)
}

const (
	defaultPaneHeight = 0.2
	maxLineWidth      = 4
	maxOffset         = 500
)

// fix fits what a damaged or older file holds to the kind, and reports
// whether the kind is one this program knows.
func (ind *indicator) fix() bool {
	if ind.Precision < 0 || ind.Precision > 9 {
		ind.Precision = 0
	}
	if len(ind.DrawColors) > 0 {
		for key, h := range ind.DrawColors {
			if !h.set() {
				delete(ind.DrawColors, key)
			}
		}
		if len(ind.DrawColors) == 0 {
			ind.DrawColors = nil
		}
	}
	if len(ind.ShapeLocs) > 0 {
		for j, v := range ind.ShapeLocs {
			if v < 0 || v > pine.LocAbsolute+1 {
				ind.ShapeLocs[j] = 0
			}
		}
		if !slices.ContainsFunc(ind.ShapeLocs, func(v int) bool { return v != 0 }) {
			ind.ShapeLocs = nil
		}
	}
	if len(ind.HideOn) > 0 {
		var clean []string
		for _, iv := range ind.HideOn {
			if iv != "" && !slices.Contains(clean, iv) {
				clean = append(clean, iv)
			}
		}
		ind.HideOn = clean
	}
	k, ok := kindOf(ind.Kind)
	if !ok {
		return false
	}
	if k.broken != "" { // kept as it is till the script runs again
		if ind.Height < 0.02 || ind.Height > 0.9 || math.IsNaN(ind.Height) {
			ind.Height = defaultPaneHeight
		}
		return true
	}
	ps := make([]float64, len(k.params))
	for j, pd := range k.params {
		ps[j] = pd.def
		if j < len(ind.Params) && !math.IsNaN(ind.Params[j]) {
			ps[j] = pd.fit(ind.Params[j])
		}
	}
	ind.Params = ps
	cs, ds, ws := make([]hexColor, len(k.plots)), make([]hexColor, len(k.plots)), make([]float64, len(k.plots))
	for j := range k.plots {
		if j < len(ind.Colors) {
			cs[j] = ind.Colors[j]
		}
		if j < len(ind.Downs) {
			ds[j] = ind.Downs[j]
		}
		ws[j] = min(max(math.Round(k.plots[j].width), 1), maxLineWidth)
		if j < len(ind.Widths) && ind.Widths[j] >= 1 && ind.Widths[j] <= maxLineWidth {
			ws[j] = math.Round(ind.Widths[j])
		}
	}
	ind.Colors, ind.Downs, ind.Widths = cs, ds, ws
	if len(ind.Styles) > 0 {
		st := make([]int, len(k.plots))
		for j := range st {
			if j < len(ind.Styles) && ind.Styles[j] >= lineSolid && ind.Styles[j] <= lineDotted {
				st[j] = ind.Styles[j]
			}
		}
		ind.Styles = nil
		if slices.ContainsFunc(st, func(s int) bool { return s != lineSolid }) {
			ind.Styles = st
		}
	}
	if len(ind.PlotOff) > 0 {
		po := make([]bool, len(k.plots))
		copy(po, ind.PlotOff)
		if slices.Contains(po, true) {
			ind.PlotOff = po
		} else {
			ind.PlotOff = nil
		}
	}
	for key, off := range ind.Hide {
		if !off {
			delete(ind.Hide, key)
		}
	}
	if len(ind.Hide) == 0 {
		ind.Hide = nil
	}
	if !k.source || !slices.ContainsFunc(sources, func(o option) bool { return o.key == ind.Source }) {
		ind.Source = ""
	}
	if !k.offset || math.IsNaN(ind.Offset) {
		ind.Offset = 0
	}
	ind.Offset = min(max(math.Round(ind.Offset), -maxOffset), maxOffset)
	switch {
	case !k.pane:
		ind.Height = 0
	case ind.Height < 0.02 || ind.Height > 0.9 || math.IsNaN(ind.Height):
		ind.Height = defaultPaneHeight
	}
	return true
}

// fixIndicators drops what cannot be drawn and gives every one an ID of its own.
func fixIndicators(list []indicator) []indicator {
	out := make([]indicator, 0, len(list))
	seen := map[int64]bool{}
	var top int64
	for _, ind := range list {
		top = max(top, ind.ID)
	}
	for _, ind := range list {
		if !ind.fix() {
			continue
		}
		if ind.ID <= 0 || seen[ind.ID] {
			top++
			ind.ID = top
		}
		seen[ind.ID] = true
		out = append(out, ind)
	}
	return out
}

func cloneIndicator(ind indicator) indicator {
	ind.Params, ind.Colors, ind.Downs, ind.Widths = slices.Clone(ind.Params), slices.Clone(ind.Colors), slices.Clone(ind.Downs), slices.Clone(ind.Widths)
	ind.PlotOff, ind.Hide, ind.Styles = slices.Clone(ind.PlotOff), maps.Clone(ind.Hide), slices.Clone(ind.Styles)
	ind.HideOn, ind.ShapeLocs, ind.ShapeColors = slices.Clone(ind.HideOn), slices.Clone(ind.ShapeLocs), slices.Clone(ind.ShapeColors)
	ind.DrawColors = maps.Clone(ind.DrawColors)
	return ind
}

// paramText is the parameters as the legend lists them, the source and the
// offset when not the default.
func (ind *indicator) paramText() string {
	k, _ := kindOf(ind.Kind)
	parts := make([]string, 0, len(ind.Params))
	for i, p := range ind.Params {
		if k != nil && i < len(k.params) && k.broken == "" {
			pd := k.params[i]
			if pd.quiet {
				continue
			}
			switch pd.kind {
			case paramBool, paramColor, paramFixed, paramLevel:
				continue // as TradingView's legend: the numbers and the choices
			case paramChoice:
				lbl := labelOf(pd.opts, strconv.Itoa(int(p)))
				if lbl != "" && lbl != "图表周期" {
					parts = append(parts, lang.T(lbl))
				}
				continue
			}
		}
		parts = append(parts, strconv.FormatFloat(p, 'f', -1, 64))
	}
	if ind.Source != "" {
		parts = append(parts, lang.T(labelOf(sources, ind.Source)))
	}
	if ind.Offset != 0 {
		parts = append(parts, lang.F("偏移 %s", strconv.FormatFloat(ind.Offset, 'f', -1, 64)))
	}
	return strings.Join(parts, " ")
}

// shift is how many bars to the right the plots are drawn.
func (ind *indicator) shift() int { return int(ind.Offset) }

// levels are the dashed lines across a pane: the kind's, or the 超买 / 超卖
// (and the like) kept with the indicator when those are parameters.
func (ind *indicator) levels(k *indKind) []float64 {
	if k == nil {
		return nil
	}
	var out []float64
	for i, pd := range k.params {
		if pd.kind != paramLevel || i >= len(ind.Params) {
			continue
		}
		out = append(out, ind.Params[i])
	}
	if len(out) > 0 {
		return out
	}
	return k.levels
}

// newIndicator is a kind with its defaults; MA and EMA take the first of
// their presets the list does not have yet, and the next color.
func newIndicator(k *indKind, id int64, list []indicator) indicator {
	ind := indicator{ID: id, Kind: k.key}
	ind.fix()
	same := 0
	used := map[float64]bool{}
	for _, o := range list {
		if o.Kind == k.key {
			same++
			used[o.Params[0]] = true
		}
	}
	for _, p := range k.presets {
		if !used[p] {
			ind.Params[0] = p
			break
		}
	}
	if len(k.presets) > 0 {
		ind.Colors[0] = hexColor(mygostyle.Hex(lineColors[same%len(lineColors)]))
	}
	return ind
}

// series is an indicator's values on the bars, by plot then by bar, NaN
// where there is none. It remembers what it was worked out from: while the
// bars before the newest one it had stay the same, only that one and the
// ones after it are worked out again.
type series struct {
	kind, src  string
	params     []float64
	script     *pine.Script // the script it was worked out by, for a script's kind
	vm         *pine.Machine
	env        string // what the script knew of the chart
	barsTag    string // derived series key (e.g. "heikin", "renko:<size>")
	gen, n     int
	rev        int64 // a live kind's data's, as it was worked out from
	obi        obiRange
	first      int64
	prev, last market.Bar // the bars before and at the newest one it had
	out        [][]float64
	from       int // where the last update began, for the tests
}

// Book samples append or replace their last second. A changed feed or oldest
// sample signals retention trimming, which also invalidates historical bars.
type obiRange struct {
	feed        *bookFeed
	base        int64
	first, last int64
}

// a is the app whose chart a live kind reads, nil where there is none (an
// alert's bars): its values are then NaN.
func (s *series) update(k *indKind, params []float64, src string, bars []market.Bar, gen int, env pine.Env, envKey string, a *application) {
	n := len(bars)
	from := 0
	var rev int64
	if k.live != nil && a != nil {
		rev = k.live.rev(a)
	}
	var obi obiRange
	if k.key == "obi" && a != nil {
		if f := a.books[a.symbol]; f != nil {
			obi = f.obiRange()
		}
	}
	if s.kind == k.key && s.src == src && slices.Equal(s.params, params) && s.gen == gen && s.n > 0 && n >= s.n &&
		s.script == k.script && (k.script == nil || s.env == envKey) &&
		bars[0].T == s.first && bars[s.n-1].T == s.last.T && (s.n < 2 || bars[s.n-2] == s.prev) {
		if s.rev == rev && s.obi == obi && n == s.n && bars[n-1] == s.last {
			return
		}
		switch {
		case k.live == nil:
			from = s.n - 1
		case obi.feed != nil && obi.feed == s.obi.feed && obi.base == s.obi.base && obi.first == s.obi.first && len(a.bars) == n && &bars[0] == &a.bars[0]:
			iv := a.intervalMs()
			from = min(s.n-1, sort.Search(n, func(i int) bool { return bars[i].T+iv > s.obi.last }))
		}
	}
	s.obi = obi
	if k.script != nil || k.broken != "" {
		s.out = nil
		if k.script != nil {
			s.vm = k.script.Run(s.vm, bars, params, from, env)
			s.out = s.vm.Plots
			if s.vm.Err != nil { // stopped part way: nothing of it shows, as on TradingView
				s.out = nil
			}
		}
		s.remember(k, params, src, bars, gen, from)
		s.script, s.env = k.script, envKey
		return
	}
	s.script, s.vm = nil, nil
	if len(s.out) != len(k.plots)+k.state {
		s.out, from = make([][]float64, len(k.plots)+k.state), 0
	}
	for j, o := range s.out {
		if cap(o) < n {
			grown := make([]float64, n, n+n/4+64)
			copy(grown, o[:from])
			o = grown
		}
		s.out[j] = o[:n]
	}
	switch {
	case n == 0:
	case k.live == nil:
		k.calc(bars, source(bars, src), params, s.out, from)
	default:
		for _, o := range s.out {
			for i := from; i < len(o); i++ {
				o[i] = math.NaN()
			}
		}
		if from > 0 { // OBI is independent per bar and has one plot.
			calcOBI(a, bars[from:], a.books[a.symbol], params, [][]float64{s.out[0][from:]})
		} else if a != nil {
			k.live.fill(a, bars, params, s.out)
		}
	}
	s.rev = rev
	s.remember(k, params, src, bars, gen, from)
}

// remember keeps what the values were worked out from.
func (s *series) remember(k *indKind, params []float64, src string, bars []market.Bar, gen, from int) {
	n := len(bars)
	if n > 0 {
		s.first, s.last = bars[0].T, bars[n-1]
	}
	if n > 1 {
		s.prev = bars[n-2]
	}
	s.kind, s.src, s.params, s.gen, s.n, s.from = k.key, src, append(s.params[:0], params...), gen, n, from
}

// at is plot j's value at bar i, NaN for none.
func (s *series) at(j, i int) float64 {
	if s == nil || j >= len(s.out) || i < 0 || i >= len(s.out[j]) {
		return math.NaN()
	}
	return s.out[j][i]
}

// The formulas, as TradingView's ta functions work them out.

var nan = math.NaN()

func iparam(p []float64, j int) int { return int(math.Round(p[j])) }

// sma is the mean of src's n values up to i: NaN before there are n, or when
// one of them is NaN.
func sma(src func(int) float64, i, n int) float64 {
	if n < 1 || i < n-1 {
		return nan
	}
	s := 0.0
	for j := i - n + 1; j <= i; j++ {
		s += src(j)
	}
	return s / float64(n)
}

// smooth is ta.ema at bar i for alpha 2/(n+1), ta.rma for 1/n: the SMA of
// the first n values, then each value weighed in by alpha.
func smooth(out []float64, src func(int) float64, i, n int, alpha float64, nextSeed *int) float64 {
	v := src(i)
	if math.IsNaN(v) {
		*nextSeed = i + n
		return nan
	}
	if i > 0 && !math.IsNaN(out[i-1]) {
		return alpha*v + (1-alpha)*out[i-1]
	}
	if i < *nextSeed {
		return nan
	}
	return sma(src, i, n)
}

// Each window straddles at most two period-sized blocks. Accumulate the
// right prefix forwards and the left suffix backwards. No stale NaN or
// rounding error survives the window it came from. Anchoring the blocks at
// bar zero also makes a tail refresh use exactly the same arithmetic.
func rollingWindow[T any](src func(int) float64, length, from, n int, add func(T, float64, int) T, emit func(int, T, T, int)) {
	var zero T
	for ; from < length && (n < 1 || from < n-1); from++ {
		emit(from, zero, zero, 0)
	}
	if from == length {
		return
	}
	var local [256]T
	prefix := windowBuffer(local[:], min(n, length-from))
	for from < length {
		base := from / n * n
		end := min(length, base+n)
		right := zero
		for i := base; i < end; i++ {
			right = add(right, src(i), i-base+1)
			if i >= from {
				prefix[i-from] = right
			}
		}
		left := zero
		for i := base + n - 1; i >= from; i-- {
			if i < base+n-1 {
				left = add(left, src(i-n+1), base+n-1-i)
			}
			if i < end {
				emit(i, left, prefix[i-from], i-base+1)
			}
		}
		from = end
	}
}

func windowBuffer[T any](local []T, size int) []T {
	if size <= len(local) {
		return local[:size:size]
	}
	return make([]T, size)
}

func movingAverage(src func(int) float64, dst []float64, from, n int) {
	rollingWindow(src, len(dst), from, n, func(sum, v float64, _ int) float64 { return sum + v }, func(i int, left, right float64, count int) {
		dst[i] = nan
		if count > 0 {
			dst[i] = (left + right) / float64(n)
		}
	})
}

// Center each block at its first value before accumulating the mean and
// squared deviations, so tightly spaced prices retain their dispersion.
type windowMoments struct{ origin, mean, m2, sum float64 }

func addMoment(m windowMoments, value float64, count int) windowMoments {
	if count == 1 {
		m.origin = value
	}
	x := value - m.origin
	d := x - m.mean
	m.mean += d / float64(count)
	m.m2 += d * (x - m.mean)
	m.sum += value
	return m
}

func rollingDeviation(src func(int) float64, length, from, n int, emit func(int, float64, float64)) {
	rollingWindow(src, length, from, n, addMoment, func(i int, left, right windowMoments, nr int) {
		if nr == 0 {
			emit(i, nan, nan)
			return
		}
		m2 := right.m2
		if nl := n - nr; nl > 0 {
			d := (left.origin - right.origin) + (left.mean - right.mean)
			m2 += left.m2 + d*d*(float64(nl)*float64(nr)/float64(n))
		}
		emit(i, (left.sum+right.sum)/float64(n), math.Sqrt(m2/float64(n)))
	})
}

func calcMA(b []market.Bar, src func(int) float64, p []float64, out [][]float64, from int) {
	movingAverage(src, out[0], from, iparam(p, 0))
}

func calcEMA(b []market.Bar, src func(int) float64, p []float64, out [][]float64, from int) {
	n := iparam(p, 0)
	alpha := 2 / float64(n+1)
	var seed int
	for i := from; i < len(b); i++ {
		out[0][i] = smooth(out[0], src, i, n, alpha, &seed)
	}
}

// calcBOLL: the middle band is the SMA, the others that and the standard
// deviation times the multiplier above and below it.
func calcBOLL(b []market.Bar, src func(int) float64, p []float64, out [][]float64, from int) {
	n, mult := iparam(p, 0), p[1]
	rollingDeviation(src, len(b), from, n, func(i int, mid, dev float64) {
		out[0][i], out[1][i], out[2][i] = mid, mid+mult*dev, mid-mult*dev
	})
}

// calcMACD: DIF is the fast EMA less the slow one, DEA the EMA of DIF, and
// the histogram DIF less DEA. It keeps the two EMAs after its plots.
func calcMACD(b []market.Bar, c func(int) float64, p []float64, out [][]float64, from int) {
	fast, slow, signal := iparam(p, 0), iparam(p, 1), iparam(p, 2)
	dif, dea, hist, ef, es := out[0], out[1], out[2], out[3], out[4]
	difAt := func(i int) float64 { return dif[i] }
	var fastSeed, slowSeed, signalSeed int
	for i := from; i < len(b); i++ {
		ef[i] = smooth(ef, c, i, fast, 2/float64(fast+1), &fastSeed)
		es[i] = smooth(es, c, i, slow, 2/float64(slow+1), &slowSeed)
		dif[i] = ef[i] - es[i]
		dea[i] = smooth(dea, difAt, i, signal, 2/float64(signal+1), &signalSeed)
		hist[i] = dif[i] - dea[i]
	}
}

// calcRSI is Wilder's: the RMAs of the rises and of the falls from one close
// (or other source) to the next, which it keeps after its plot.
func calcRSI(b []market.Bar, src func(int) float64, p []float64, out [][]float64, from int) {
	n := iparam(p, 0)
	rsi, up, down := out[0], out[1], out[2]
	change := func(i int) float64 {
		if i == 0 {
			return nan
		}
		return src(i) - src(i-1)
	}
	rise := func(i int) float64 { return math.Max(change(i), 0) }
	fall := func(i int) float64 { return -math.Min(change(i), 0) }
	var riseSeed, fallSeed int
	for i := from; i < len(b); i++ {
		up[i] = smooth(up, rise, i, n, 1/float64(n), &riseSeed)
		down[i] = smooth(down, fall, i, n, 1/float64(n), &fallSeed)
		switch {
		case math.IsNaN(up[i]) || math.IsNaN(down[i]):
			rsi[i] = nan
		case down[i] == 0:
			rsi[i] = 100
		case up[i] == 0:
			rsi[i] = 0
		default:
			rsi[i] = 100 - 100/(1+up[i]/down[i])
		}
	}
}

// calcKDJ is TradingView's KDJ script: RSV is where the close sits between
// the lowest low and the highest high of the period, K its moving average
// (1/m1 of the new value, the rest the last K, starting from 0), D that of K,
// and J 3K - 2D. A period without any range counts as halfway.
func calcKDJ(b []market.Bar, _ func(int) float64, p []float64, out [][]float64, from int) {
	n, m1, m2 := iparam(p, 0), float64(iparam(p, 1)), float64(iparam(p, 2))
	kk, dd, jj := out[0], out[1], out[2]
	nz := func(v float64) float64 {
		if math.IsNaN(v) {
			return 0
		}
		return v
	}
	// At twice the period, each deque can advance at least n times between compactions.
	var hiLocal, loLocal [256]int
	size := min(2*n, len(b))
	hiBuf, loBuf := windowBuffer(hiLocal[:], size), windowBuffer(loLocal[:], size)
	highs, lows := hiBuf[:0], loBuf[:0]
	lastNaN := -n
	for i := max(0, from-n+1); i < len(b); i++ {
		if len(highs) > 0 && highs[0] <= i-n {
			highs = highs[1:]
		}
		if len(lows) > 0 && lows[0] <= i-n {
			lows = lows[1:]
		}
		for len(highs) > 0 && b[highs[len(highs)-1]].H <= b[i].H {
			highs = highs[:len(highs)-1]
		}
		for len(lows) > 0 && b[lows[len(lows)-1]].L >= b[i].L {
			lows = lows[:len(lows)-1]
		}
		if len(highs) == cap(highs) {
			highs = hiBuf[:copy(hiBuf, highs)]
		}
		if len(lows) == cap(lows) {
			lows = loBuf[:copy(loBuf, lows)]
		}
		highs, lows = append(highs, i), append(lows, i)
		if math.IsNaN(b[i].H) || math.IsNaN(b[i].L) {
			lastNaN = i
		}
		if i < from {
			continue
		}
		if i < n-1 {
			kk[i], dd[i], jj[i] = nan, nan, nan
			continue
		}
		hh, ll := b[highs[0]].H, b[lows[0]].L
		rsv := 50.0
		if hh > ll && lastNaN <= i-n {
			rsv = 100 * (b[i].C - ll) / (hh - ll)
		}
		pk, pd := 0.0, 0.0
		if i > 0 {
			pk, pd = nz(kk[i-1]), nz(dd[i-1])
		}
		kk[i] = (rsv + (m1-1)*pk) / m1
		dd[i] = (kk[i] + (m2-1)*pd) / m2
		jj[i] = 3*kk[i] - 2*dd[i]
	}
}

// calcVOL is the volume and its SMA, none for a period of 0.
func calcVOL(b []market.Bar, _ func(int) float64, p []float64, out [][]float64, from int) {
	n := iparam(p, 0)
	v := func(i int) float64 { return b[i].V }
	for i := from; i < len(b); i++ {
		out[0][i] = b[i].V
	}
	movingAverage(v, out[1], from, n)
}

// calcAMO is the turnover, estimated as the volume at the bar's typical
// price, (H+L+C)/3, and its SMA, none for a period of 0.
func calcAMO(b []market.Bar, _ func(int) float64, p []float64, out [][]float64, from int) {
	v := func(i int) float64 { return b[i].V * (b[i].H + b[i].L + b[i].C) / 3 }
	for i := from; i < len(b); i++ {
		out[0][i] = v(i)
	}
	movingAverage(v, out[1], from, iparam(p, 0))
}

// calcVPVR leaves per-bar plots as NaN; VPVR computes over the visible bars
// when drawn and when read out in the legend (see vpvr.go).
func calcVPVR(b []market.Bar, _ func(int) float64, _ []float64, out [][]float64, from int) {
	for j := range out {
		for i := from; i < len(b); i++ {
			out[j][i] = nan
		}
	}
}

// barAt is bar i of those the values were worked out on, the newest for
// one past it.
func (s *series) barAt(i int) market.Bar {
	if s.vm == nil || s.vm.Bars() == 0 {
		return market.Bar{H: math.NaN(), L: math.NaN()}
	}
	return s.vm.Bar(min(max(i, 0), s.vm.Bars()-1))
}
