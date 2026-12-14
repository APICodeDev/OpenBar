package pine

import (
	"fmt"
	"math"
)

func compileCandle(c *compiler, a []cx, x *callX) (cx, error) {
	if err := need(x, a, []string{"open", "high", "low", "close"}, "open", "high", "low", "close"); err != nil {
		return cx{}, err
	}
	title, ok := konstStr(a[4], "PlotCandle")
	if !ok {
		return cx{}, errAt(a[4].tok, "plot 的 title 要是固定的文字")
	}
	col, first, dynamic := colorArg(a[5], defaultPlotColor)
	wick, _, _ := colorArg(a[6], defaultPlotColor)
	border, _, _ := colorArg(a[9], defaultPlotColor)
	j := len(c.s.Plots)
	hidden, shown := drawArgs(fmt.Sprintf("plot:%d", j), a[10], a[8])
	c.s.Plots = append(c.s.Plots, Plot{Title: title, Color: first, Dynamic: dynamic, Style: StyleCandles, Width: 1, Hidden: hidden, ForceOverlay: c.forced(a[13])})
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
