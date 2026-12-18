package pine

import (
	"maps"
	"math"
	"slices"
	"strings"
	"testing"

	"candle/market"
)

func run(t *testing.T, src string, bars []market.Bar) (*Script, *Machine) {
	t.Helper()
	s, err := Compile(src)
	if err != nil {
		e := err.(*Error)
		t.Fatalf("line %d: %v", Line(src, e.Start), err)
	}
	m := s.Run(nil, bars, nil, 0, Env{IntervalMs: 3_600_000, Period: "60", DayOf: func(t int64) int64 { return t / 86_400_000 }})
	if m.Err != nil {
		t.Fatal(m.Err)
	}
	return s, m
}

func closes(cs ...float64) []market.Bar {
	bars := make([]market.Bar, len(cs))
	for i, c := range cs {
		bars[i] = market.Bar{T: int64(i) * 3_600_000, O: c, H: c + 1, L: c - 1, C: c, V: 10 * float64(i+1)}
	}
	return bars
}

func near(a, b float64) bool {
	return math.IsNaN(a) && math.IsNaN(b) || math.Abs(a-b) <= 1e-9*math.Max(1, math.Abs(b))
}

func checkPlot(t *testing.T, m *Machine, j int, want ...float64) {
	t.Helper()
	got := m.Plots[j]
	for i, w := range want {
		if !near(got[i], w) {
			t.Fatalf("plot %d: %v, want %v", j, got[:len(want)], want)
		}
	}
}

var na = math.NaN()

// Errors name what is wrong, on the line it is on.
func TestErrors(t *testing.T) {
	for _, c := range []struct{ src, msg string }{
		{"plot(close)", "缺少 indicator"},
		{"indicator(\"x\")\nplot(ta.nosuch(close))", "2:OpenBar 不认识函数 ta.nosuch"},
		{"indicator(\"x\")\nx = request.security(\"AAPL\", \"D\", close)", "2:别的品种"},
		{"library(\"x\")\nplot(close)", "1:库"},
		{"indicator(\"x\")\nvar a = array.new<string>()", "2:文字的数组"},
		{"indicator(\"x\")\nvar a = matrix.new<float>()", "2:matrix"},
		{"indicator(\"x\")\na = array.new_float()\na := 1", "3:数组"},
		{"indicator(\"x\")\n    plot(close)", "2:缩进"},
		{"indicator(\"x\")\ns = \"abc", "2:引号"},
		{"indicator(\"x\")\nx := 1", "2:还没声明"},
		{"indicator(\"x\")\nx = 1\nx = 2", "3:已经声明过"},
		{"indicator(\"x\")\nif close > open\n    plot(close)", "3:最外层"},
		{"indicator(\"x\")\nhline(close)", "2:hline 的价格"},
		{"indicator(\"x\")\n[a, b] = ta.macd(close, 12, 26, 9)", "2:3 个值"},
		{"indicator(\"x\")\nf(x) => f(x)\nplot(f(close))", "递归"},
		{"indicator(\"x\")\nplot(close + \"a\")", "2:文字和数值"},
		{"indicator(\"x\")\nplot(ta.sma(close))", "2:少了参数"},
		{"indicator(\"x\")\nplot(close", "2:少了 )"},
		{"indicator(\"x\")\nimport foo/bar/1", "2:import"},
		{"indicator(\"x\")\ntype p\n    float a\nx = p.new()\nplot(x.b)", "5:p 没有字段 b"},
		{"indicator(\"x\")\ntype p\n    foo a", "3:不认识类型 foo"},
		{"indicator(\"x\")\nbreak", "2:循环"},
	} {
		_, err := Compile(c.src)
		if err == nil {
			t.Errorf("%q compiled", c.src)
			continue
		}
		e := err.(*Error)
		msg := e.Msg
		if line, rest, ok := strings.Cut(c.msg, ":"); ok && len(line) == 1 {
			if got := Line(c.src, e.Start); string(rune('0'+got)) != line {
				t.Errorf("%q: error on line %d, want %s (%s)", c.src, got, line, msg)
			}
			c.msg = rest
		}
		if !strings.Contains(msg, c.msg) {
			t.Errorf("%q: %q, want %q", c.src, msg, c.msg)
		}
	}
}

// What OpenBar does not draw is skipped, with a warning, not an error.
func TestSkipsDrawings(t *testing.T) {
	s, m := run(t, `//@version=5
indicator("x", overlay = true)
var table tb = table.new(position.top_right, 2, 2)
lf = linefill.new(na, na, color.red)
lf.set_color(color.blue)
plot(close)
alertcondition(close > open, "up")
barcolor(close > open ? color.green : na)
`, closes(1, 2, 3))
	if len(s.Warnings) != 0 || !s.HasTables {
		t.Fatalf("warnings %v, tables %v", s.Warnings, s.HasTables)
	}
	if tb := m.Tables(); len(tb) != 1 || tb[0].Position != PosTopRight || tb[0].Cols != 2 || tb[0].Rows != 2 {
		t.Fatalf("tables %+v", tb)
	}
	checkPlot(t, m, 0, 1, 2, 3)
}

// Scripts of version 4 run: study, the functions without their namespaces,
// input's type.
func TestVersion4(t *testing.T) {
	s, m := run(t, `//@version=4
study("v4")
len = input(2, title = "Length", type = input.integer)
plot(sma(close, len))
plot(iff(close > 2, 1, 0))
plot(tr)
`, closes(1, 2, 3, 5))
	if s.Inputs[0].Kind != "int" || s.Inputs[0].Title != "Length" {
		t.Fatalf("inputs %+v", s.Inputs)
	}
	checkPlot(t, m, 0, na, 1.5, 2.5, 4)
	checkPlot(t, m, 1, 0, 0, 1, 1)
	checkPlot(t, m, 2, na, 2, 2, 3)
}

// The language: var, history, functions with their own state, if, switch,
// for, while, tuples, strings, statements on one line.
func TestLanguage(t *testing.T) {
	_, m := run(t, `//@version=6
indicator("x")
mode = input.string("sum", "模式", options = ["sum", "max"])
var float total = 0
total += close
var string s = ""
s := s + "a"
ago(x) => x[1]
f(src, n = 2) =>
    acc = 0.0
    for i = 0 to n - 1
        acc += src[i]
    acc
g = switch mode
    "sum" => f(close)
    "max" => math.max(close, close[1])
    => na
k = 0, odd = 0
while k < 10
    k += 1, odd -= 1
    if k == 3
        break
for i = 1 to 9 by 2
    if i == 5
        continue
    odd += i
[a, b] = if close > 2
    [close, 1]
else
    [na, 0]
plot(total)
plot(ago(close))
plot(g)
plot(k)
plot(odd)
plot(a)
plot(b)
plot(str.length(s))
plot((close * 2 + bar_index)[1])
plot(nz(ago(close), -1))
plot(fixnan(close > 2 ? close : na))
plot(5 / 2)
plot(math.round(2.345, 2))
`, closes(1, 2, 3, 4))
	checkPlot(t, m, 0, 1, 3, 6, 10)
	checkPlot(t, m, 1, na, 1, 2, 3)
	checkPlot(t, m, 2, na, 3, 5, 7)
	checkPlot(t, m, 3, 3, 3, 3, 3)
	checkPlot(t, m, 4, 17, 17, 17, 17)
	checkPlot(t, m, 5, na, na, 3, 4)
	checkPlot(t, m, 6, 0, 0, 1, 1)
	checkPlot(t, m, 8, na, 2, 5, 8)
	checkPlot(t, m, 9, -1, 1, 2, 3)
	checkPlot(t, m, 10, na, na, 3, 4)
	checkPlot(t, m, 11, 2.5)
	checkPlot(t, m, 12, 2.35)
}

// Each call of a function keeps its own history: two moving averages in one
// function, called twice, are four.
func TestCallsKeepTheirOwnState(t *testing.T) {
	_, m := run(t, `indicator("x")
ma(src) => ta.sma(src, 2)
plot(ma(close))
plot(ma(close * 10))
`, closes(1, 3, 5))
	checkPlot(t, m, 0, na, 2, 4)
	checkPlot(t, m, 1, na, 20, 40)
}

// The ta functions, against what their definitions work out by hand.
func TestTa(t *testing.T) {
	bars := closes(5, 3, 8, 6, 9, 9, 4)
	_, m := run(t, `indicator("x")
plot(ta.wma(close, 3))
plot(ta.stdev(close, 3))
plot(ta.stdev(close, 3, false))
plot(ta.highestbars(close, 3))
plot(ta.lowestbars(close, 3))
plot(ta.pivothigh(close, 1, 1))
plot(ta.crossover(close, 6.5) ? 1 : 0)
plot(ta.barssince(close > 8))
plot(ta.valuewhen(close < 5, bar_index, 0))
plot(ta.cum(close))
plot(ta.change(close, 2))
plot(ta.vwma(close, 2))
plot(ta.atr(2))
plot(ta.roc(close, 1))
plot(ta.rising(close, 1) ? 1 : 0)
`, bars)
	wma := func(a, b, c float64) float64 { return (a + 2*b + 3*c) / 6 }
	checkPlot(t, m, 0, na, na, wma(5, 3, 8), wma(3, 8, 6), wma(8, 6, 9), wma(6, 9, 9), wma(9, 9, 4))
	sd := func(xs ...float64) (float64, float64) {
		mu := (xs[0] + xs[1] + xs[2]) / 3
		s := 0.0
		for _, x := range xs {
			s += (x - mu) * (x - mu)
		}
		return math.Sqrt(s / 3), math.Sqrt(s / 2)
	}
	b1, u1 := sd(5, 3, 8)
	checkPlot(t, m, 1, na, na, b1)
	checkPlot(t, m, 2, na, na, u1)
	// The newest of equal highs: 9, 9 at bars 4 and 5.
	checkPlot(t, m, 3, na, na, 0, -1, 0, 0, -1)
	checkPlot(t, m, 4, na, na, -1, -2, -1, -2, 0)
	checkPlot(t, m, 5, na, na, na, 8, na, na, 9) // the newer of the equal 9s
	checkPlot(t, m, 6, 0, 0, 1, 0, 1, 0, 0)
	checkPlot(t, m, 7, na, na, na, na, 0, 0, 1)
	checkPlot(t, m, 8, na, 1, 1, 1, 1, 1, 6)
	checkPlot(t, m, 9, 5, 8, 16, 22, 31, 40, 44)
	checkPlot(t, m, 10, na, na, 3, 3, 1, 3, -5)
	checkPlot(t, m, 11, na, (5*10+3*20)/30.0)
	// TR: high - low (2) on the first bar, then the gap to the close before.
	trs := []float64{2, 3, 6, 3, 4, 1, 6}
	checkPlot(t, m, 12, na, (trs[0]+trs[1])/2, ((trs[0]+trs[1])/2+trs[2])/2)
	checkPlot(t, m, 13, na, -40, 100*5/3.0)
	checkPlot(t, m, 14, 0, 0, 1, 0, 1, 0, 0)
}

// Of equal highs (or lows) in a pivot's window, TradingView takes the newest:
// a tie with a bar on the left is still a pivot, one with a bar on the right
// is not.
func TestPivotTies(t *testing.T) {
	_, m := run(t, `indicator("x")
plot(ta.pivothigh(close, 1, 1))
plot(ta.pivotlow(close, 1, 1))
plot(ta.pivothigh(close, 2, 2))
`, closes(1, 5, 5, 2, 2, 4, 3, 1))
	checkPlot(t, m, 0, na, na, na, 5, na, na, 4, na)
	checkPlot(t, m, 1, na, na, na, na, na, 2, na, na)
	checkPlot(t, m, 2, na, na, na, na, 5, na, na, 4)
}

// VWAP starts again with each trading day, and its bands are the standard
// deviation of the prices about it, by volume.
func TestVWAP(t *testing.T) {
	bars := closes(10, 20, 30, 40)
	for i := range bars {
		bars[i].T = int64(i) * 43_200_000 // two bars a day
		bars[i].H, bars[i].L = bars[i].C, bars[i].C
	}
	_, m := run(t, `indicator("x", overlay = true)
plot(ta.vwap)
[v, u, l] = ta.vwap(close, timeframe.change("D"), 1)
plot(u)
`, bars)
	w := (10*10 + 20*20) / 30.0
	sd := math.Sqrt((10*10*10+20*20*20)/30.0 - w*w)
	checkPlot(t, m, 0, 10, w, 30, (30*30+40*40)/70.0)
	checkPlot(t, m, 1, 10, w+sd)
}

// SAR and SuperTrend turn with the trend: below a rising market, above a
// falling one.
func TestTrendFollowers(t *testing.T) {
	var cs []float64
	for i := 0; i < 40; i++ {
		cs = append(cs, 100+float64(i))
	}
	for i := 0; i < 40; i++ {
		cs = append(cs, 140-float64(i)*2)
	}
	bars := closes(cs...)
	_, m := run(t, `indicator("x", overlay = true)
plot(ta.sar(0.02, 0.02, 0.2))
[st, dir] = ta.supertrend(3, 10)
plot(st)
plot(dir)
`, bars)
	if v := m.Plots[0][30]; !(v < bars[30].L) {
		t.Fatalf("SAR %v above a rising market (low %v)", v, bars[30].L)
	}
	if v := m.Plots[0][75]; !(v > bars[75].H) {
		t.Fatalf("SAR %v below a falling market (high %v)", v, bars[75].H)
	}
	if m.Plots[2][30] != -1 || m.Plots[2][75] != 1 {
		t.Fatalf("SuperTrend's direction %v then %v", m.Plots[2][30], m.Plots[2][75])
	}
	if !(m.Plots[1][30] < bars[30].C) || !(m.Plots[1][75] > bars[75].C) {
		t.Fatal("SuperTrend on the wrong side")
	}
}

// What a script draws: colors by bar, offsets, levels, fills, backgrounds,
// shapes, plots worked out but not drawn.
func TestOutputs(t *testing.T) {
	s, m := run(t, `indicator("x", precision = 3)
lvl = input.int(50, "线")
p1 = plot(close, "c", color = close > 2 ? color.green : color.red, offset = 2, linewidth = 3)
p2 = plot(open, "o", display = display.none)
h = hline(lvl, "h", color = #112233, linestyle = hline.style_dotted)
fill(p1, p2, color = color.new(color.blue, 80))
bgcolor(close > 2 ? color.yellow : na)
plotshape(close > 2, "s", shape.triangleup, location.belowbar, color.lime, text = "买")
`, closes(1, 2, 3))
	if s.Precision != 3 || s.Plots[0].Width != 3 || !s.Plots[0].Dynamic || !s.Plots[1].Hidden || s.Hlines[0].Style != LineDotted {
		t.Fatalf("script %+v", s)
	}
	if m.PlotOffset[0] != 2 || m.HlinePrice[0] != 50 || s.Hlines[0].Color != 0x112233ff {
		t.Fatalf("offset %v, level %v", m.PlotOffset, m.HlinePrice)
	}
	if uint32(m.PlotColors[0][0]) != colors["red"] || uint32(m.PlotColors[0][2]) != colors["green"] {
		t.Fatalf("colors %v", m.PlotColors[0])
	}
	if _, _, _, a, _ := Unpack(m.FillColors[0][1]); a != 51 {
		t.Fatalf("fill alpha %d", a)
	}
	if !math.IsNaN(m.BgColors[0][0]) || uint32(m.BgColors[0][2]) != colors["yellow"] {
		t.Fatalf("backgrounds %v", m.BgColors[0])
	}
	if m.ShapeVals[0][1] != 0 || m.ShapeVals[0][2] != 1 || s.Shapes[0].Text != "买" || s.Shapes[0].Location != LocBelowBar {
		t.Fatalf("shapes %v %+v", m.ShapeVals[0], s.Shapes[0])
	}
	// The input set otherwise moves the level.
	m = s.Run(nil, closes(1, 2, 3), []float64{70}, 0, Env{})
	if m.HlinePrice[0] != 70 {
		t.Fatalf("level %v", m.HlinePrice[0])
	}
}

// display leaves an item out of the pane: fixed, or as an input picks it,
// on every kind of item; an input's leaves it out of the legend; the
// status line and the price scale go by their own parts of it.
func TestDisplay(t *testing.T) {
	s, m := run(t, `indicator("x")
show = input.bool(false, "显示")
len = input.int(14, "长度", display = display.none)
src = input.source(close, "源", display = display.data_window)
d = show ? display.all : display.none
p1 = plot(close, display = d)
p2 = plot(open, display = display.all - display.status_line)
hline(50, display = d)
hline(30, display = display.none)
fill(p1, p2, display = d)
bgcolor(color.red, display = d)
plotshape(close > 2, display = d)
plotchar(close > 2, display = display.none)
plotarrow(close - 2, display = d)
plot(ta.sma(src, len))
plot(high, display = display.pane)
plot(low, display = display.status_line)
`, closes(1, 2, 3))
	hidden := func(m *Machine) []string {
		var out []string
		for _, key := range []string{"plot:0", "plot:1", "plot:2", "plot:3", "plot:4", "hline:0", "hline:1", "fill:0", "bg:0", "shape:0", "shape:1", "shape:2"} {
			if !m.Shows(key, DisplayPane) {
				out = append(out, key)
			}
		}
		return out
	}
	if got := hidden(m); !slices.Equal(got, []string{"plot:0", "plot:4", "hline:0", "hline:1", "fill:0", "bg:0", "shape:0", "shape:1", "shape:2"}) {
		t.Errorf("left out of the pane: %v", got)
	}
	if s.Plots[1].Hidden || m.Shows("plot:1", DisplayStatusLine) {
		t.Errorf("display.all - display.status_line: hidden %v, in the legend %v", s.Plots[1].Hidden, m.Shows("plot:1", DisplayStatusLine))
	}
	if m.Shows("plot:3", DisplayStatusLine) || m.Shows("plot:3", DisplayPriceScale) || !m.Shows("plot:4", DisplayStatusLine) {
		t.Errorf("display.pane in the legend %v, on the scale %v; display.status_line in the legend %v",
			m.Shows("plot:3", DisplayStatusLine), m.Shows("plot:3", DisplayPriceScale), m.Shows("plot:4", DisplayStatusLine))
	}
	if s.Inputs[0].Quiet || !s.Inputs[1].Quiet || !s.Inputs[2].Quiet {
		t.Fatalf("legend inputs %+v", s.Inputs)
	}
	m = s.Run(m, closes(1, 2, 3), []float64{1, 14, 0}, 0, Env{})
	if got := hidden(m); !slices.Equal(got, []string{"plot:4", "hline:1", "shape:1"}) {
		t.Fatalf("show = true still leaves out %v", got)
	}
}

// show_last keeps an item to the newest bars, an input setting how many;
// bgcolor's offset moves the background as plot's does.
func TestShowLastAndBgOffset(t *testing.T) {
	s, m := run(t, `indicator("x", overlay = true)
n = input.int(5)
p = plot(close, show_last = n)
plotshape(true, show_last = 2)
bgcolor(color.red, offset = 2, show_last = na)
fill(p, plot(open), show_last = 1)
`, closes(1, 2, 3, 4, 5, 6, 7, 8))
	want := map[string]int{"plot:0": 5, "shape:0": 2, "fill:0": 1}
	if !maps.Equal(m.ShowLast, want) || m.BgOff[0] != 2 {
		t.Fatalf("show_last %v, background offset %v", m.ShowLast, m.BgOff)
	}
	if m = s.Run(m, closes(1, 2, 3, 4, 5, 6, 7, 8), []float64{0}, 0, Env{}); m.ShowLast["plot:0"] != 0 {
		t.Fatalf("show_last = 0 still cuts the plot: %v", m.ShowLast)
	}
}

// Version 4's transp makes colors see-through; a shape's text color may come
// from an input; a gradient fill keeps to show_last too.
func TestTranspTextColorGradientShowLast(t *testing.T) {
	_, m := run(t, `//@version=4
study("v4", overlay = true)
bgcolor(color.red, transp = 90)
p1 = plot(high, color = color.blue, transp = 50)
p2 = plot(low)
fill(p1, p2, color = color.green, transp = 80)
`, closes(1, 2, 3))
	for name, c := range map[string]float64{"bgcolor": m.BgColors[0][1], "plot": m.PlotColors[0][1], "fill": m.FillColors[0][1]} {
		if _, _, _, a, _ := Unpack(c); a == 255 {
			t.Errorf("%s with transp is opaque", name)
		}
	}
	_, m = run(t, `//@version=6
indicator("x", overlay = true)
tc = input.color(color.white)
plotshape(true, style = shape.labelup, text = "UP", textcolor = tc)
p1 = plot(high)
p2 = plot(low)
fill(p1, p2, top_value = high, bottom_value = low, top_color = color.blue, bottom_color = color.aqua, show_last = 2)
`, closes(1, 2, 3))
	if uint32(m.ShapeTextCols[0][1]) != colors["white"] {
		t.Errorf("text color %x, want the input's white", uint32(m.ShapeTextCols[0][1]))
	}
	if m.ShowLast["fill:0"] != 2 {
		t.Errorf("gradient fill show_last %v", m.ShowLast)
	}
}

// A loop that does not end is stopped, with an error, not a hang.
func TestEndlessLoop(t *testing.T) {
	s, err := Compile("indicator(\"x\")\nk = 0\nwhile true\n    k += 1\nplot(k)")
	if err != nil {
		t.Fatal(err)
	}
	m := s.Run(nil, closes(1, 2), nil, 0, Env{})
	if m.Err == nil || !strings.Contains(m.Err.Error(), "循环") {
		t.Fatalf("error %v", m.Err)
	}
}

func TestSecurityDynamicTimeframeAndOuterSeries(t *testing.T) {
	const src = `//@version=6
indicator("MTF Test", overlay = true)
htf = input.timeframe("4H", "Higher Timeframe")
src = input.source(close, "Source")
fast = ta.sma(src, 2)
f_sec(sym, tf) =>
    request.security(sym, tf, [fast, fast[1], timeframe.main_period == "60" ? 1 : 0], lookahead = barmerge.lookahead_on)
[cur, prev, isMain60] = f_sec(ticker.standard(syminfo.tickerid), htf)
autoTF = timeframe.from_seconds(timeframe.in_seconds() * 4)
autoClose = request.security("", autoTF, close, lookahead = barmerge.lookahead_on)
haClose = request.security(ticker.heikinashi(syminfo.tickerid), "4H", close, lookahead = barmerge.lookahead_on)
changed = timeframe.change(htf) ? 1 : 0
plot(cur)
plot(prev)
plot(isMain60)
plot(autoClose)
plot(haClose)
plot(changed)
`
	s, err := Compile(src)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Inputs) != 2 || s.Inputs[0].Kind != "timeframe" {
		t.Fatalf("expected timeframe + source inputs, got %+v", s.Inputs)
	}
	var bars []market.Bar
	t0 := int64(1704067200_000) // 2024-01-01 00:00 UTC
	for i := range 12 {
		c := float64((i/4 + 1) * 100)
		bars = append(bars, market.Bar{T: t0 + int64(i)*3_600_000, O: c - 10, H: c + 20, L: c - 20, C: c, V: 1})
	}
	env := Env{Ticker: "BTCUSDT", IntervalMs: 3_600_000, Period: "60", DayOf: func(ts int64) int64 { return ts / 86_400_000 * 86_400_000 }}
	m := s.Run(nil, bars, nil, 0, env)
	if m.Err != nil {
		t.Fatal(m.Err)
	}
	// Three 4h buckets with closes 100, 200, 300 -> SMA(2) on bucket 1 is 150, bucket 2 is 250 (prev 150).
	if got := m.Plots[0][8]; got != 250 {
		t.Fatalf("4H SMA(2) at bar 8 = %v, want 250", got)
	}
	if got := m.Plots[1][8]; got != 150 {
		t.Fatalf("4H prev SMA(2) at bar 8 = %v, want 150", got)
	}
	if got := m.Plots[2][8]; got != 1 {
		t.Fatalf("timeframe.main_period inside security = %v, want 1", got)
	}
	if got := m.Plots[3][8]; got != 300 {
		t.Fatalf("timeframe.from_seconds 4H close = %v, want 300", got)
	}
	if math.IsNaN(m.Plots[4][8]) || m.Plots[4][8] == 300 {
		t.Fatalf("heikinashi close = %v, expected smoothed HA close != raw 300", m.Plots[4][8])
	}
	if m.Plots[5][4] != 1 || m.Plots[5][5] != 0 {
		t.Fatalf("timeframe.change(htf) at bars 4,5 = %v,%v, want 1,0", m.Plots[5][4], m.Plots[5][5])
	}
}

func TestAlertConditionAndAlertCall(t *testing.T) {
	const src = `//@version=6
indicator("Alerts Test")
bull = close > open
alertcondition(bull, "Bullish Bar", "Price closed higher")
if not bull
    alert("Bearish close " + str.tostring(close), alert.freq_once_per_bar_close)
plot(close)
`
	s, err := Compile(src)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Alerts) != 1 || s.Alerts[0].Title != "Bullish Bar" || !s.HasAlertCall {
		t.Fatalf("alerts metadata: %+v hasCall=%v", s.Alerts, s.HasAlertCall)
	}
	bars := []market.Bar{
		{T: 1000, O: 10, H: 12, L: 9, C: 11},
		{T: 2000, O: 11, H: 11, L: 8, C: 9},
	}
	m := s.Run(nil, bars, nil, 0, Env{})
	if m.Err != nil {
		t.Fatal(m.Err)
	}
	if m.AlertVals[0][0] != 1 || m.AlertVals[0][1] != 0 {
		t.Fatalf("AlertVals = %v, want [1 0]", m.AlertVals[0])
	}
	if len(m.AlertCalls) != 1 || m.AlertCalls[0].Bar != 1 || !m.AlertCalls[0].CloseOnly || !strings.Contains(m.AlertCalls[0].Message, "Bearish close 9") {
		t.Fatalf("AlertCalls = %+v", m.AlertCalls)
	}
}

func TestChartColorLabel(t *testing.T) {
	_, m := run(t, `//@version=6
indicator("Chart colors", overlay=true)
if barstate.isfirst
    label.new(bar_index, high, "level", color=chart.bg_color, textcolor=chart.fg_color)
plot(close, color=color.new(chart.fg_color, 0))`, closes(1, 2, 3))
	labels := m.Labels()
	if len(labels) != 1 || labels[0].Color != 0x131722ff || labels[0].TextColor != 0xffffffff || m.PlotColors[0][0] != labels[0].TextColor {
		t.Fatalf("default chart colors: %+v, plot %v", labels, m.PlotColors[0])
	}
}
