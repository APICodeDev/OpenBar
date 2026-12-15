package pine

import (
	"fmt"
	"math"
)

// ohlcArgs are where plotcandle's and plotbar's arguments sit; -1 for one
// the call does not have.
type ohlcArgs struct {
	style                                           int
	title                                           string
	color, wick, border, showLast, display, overlay int
}

var (
	candleArgs = ohlcArgs{style: StyleCandles, title: "PlotCandle", color: 5, wick: 6, showLast: 8, border: 9, display: 10, overlay: 13}
	barArgs    = ohlcArgs{style: StyleBars, title: "PlotBar", color: 5, wick: -1, showLast: 7, border: -1, display: 8, overlay: 11}
)

func compileCandle(c *compiler, a []cx, x *callX) (cx, error) {
	return compileOHLC(c, a, x, candleArgs)
}
func compileBar(c *compiler, a []cx, x *callX) (cx, error) { return compileOHLC(c, a, x, barArgs) }

// compileOHLC is a plot of a bar's open, high, low and close: the close as
// its value, the rest in m.PlotCandles.
func compileOHLC(c *compiler, a []cx, x *callX, at ohlcArgs) (cx, error) {
	if err := need(x, a, []string{"open", "high", "low", "close"}, "open", "high", "low", "close"); err != nil {
		return cx{}, err
	}
	title, ok := konstStr(a[4], at.title)
	if !ok {
		return cx{}, errAt(a[4].tok, "plot 的 title 要是固定的文字")
	}
	col, first, dynamic := colorArg(a[at.color], defaultPlotColor)
	wick, border := naX, naX
	if at.wick >= 0 {
		wick, _, _ = colorArg(a[at.wick], defaultPlotColor)
		border, _, _ = colorArg(a[at.border], defaultPlotColor)
	}
	j := len(c.s.Plots)
	hidden, shown := drawArgs(fmt.Sprintf("plot:%d", j), a[at.display], a[at.showLast])
	c.s.Plots = append(c.s.Plots, Plot{Title: title, Color: first, Dynamic: dynamic, Style: at.style, Width: 1, Hidden: hidden, ForceOverlay: c.forced(a[at.overlay])})
	c.s.uniformPlots = append(c.s.uniformPlots, false)
	c.s.plotColors = append(c.s.plotColors, col.kv)
	return cx{k: kVoid, f: func(m *Machine) float64 {
		o, h, l, cl := a[0].f(m), a[1].f(m), a[2].f(m), a[3].f(m)
		cs := &m.PlotCandles[j]
		if math.IsNaN(o) || math.IsNaN(h) || math.IsNaN(l) || math.IsNaN(cl) {
			o, h, l, cl = nan, nan, nan, nan
		} else {
			h, l = math.Max(math.Max(o, cl), math.Max(h, l)), math.Min(math.Min(o, cl), math.Min(h, l))
		}
		m.Plots[j][m.i] = cl
		m.PlotColors[j][m.i] = col.f(m)
		cs.Open[m.i], cs.High[m.i], cs.Low[m.i] = o, h, l
		cs.Wick[m.i], cs.Border[m.i] = wick.f(m), border.f(m)
		if m.i == 0 {
			shown(m)
		}
		return nan
	}}, nil
}
