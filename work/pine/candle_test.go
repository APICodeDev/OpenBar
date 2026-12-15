package pine

import "testing"

func TestPlotCandleHistogram(t *testing.T) {
	s, m := run(t, `//@version=6
indicator("Histogram")
v = close - 10
col = v > 0 ? #26a69a : #ff5252
plotcandle(v, v, 0, 0, title="Histogram", color=col, bordercolor=col, wickcolor=na)
`, closes(12, 8, 15))
	if len(s.Warnings) != 0 || len(s.Plots) != 1 {
		t.Fatalf("plotcandle skipped: %d plots, warnings %v", len(s.Plots), s.Warnings)
	}
	checkPlot(t, m, 0, 0, 0, 0)
	cs := m.PlotCandles[0]
	for i, want := range []float64{2, -2, 5} {
		if cs.Open[i] != want || cs.High[i] != max(want, 0) || cs.Low[i] != min(want, 0) {
			t.Errorf("bar %d OHLC = %v %v %v %v", i, cs.Open[i], cs.High[i], cs.Low[i], m.Plots[0][i])
		}
		col := float64(0x26a69aff)
		if want < 0 {
			col = float64(0xff5252ff)
		}
		if m.PlotColors[0][i] != col || cs.Border[i] != col || !near(cs.Wick[i], na) {
			t.Errorf("bar %d colors = %v %v %v", i, m.PlotColors[0][i], cs.Border[i], cs.Wick[i])
		}
	}
}

// plotbar keeps a bar's open, high, low and close and draws in one color,
// with no wick or border of its own.
func TestPlotBar(t *testing.T) {
	s, m := run(t, `//@version=6
indicator("Bars", overlay=true)
plotbar(open - 0.5, high, low, close, title="Bars", color=close > close[1] ? #26a69a : #ff5252, show_last=2)
`, closes(12, 8, 15))
	if len(s.Warnings) != 0 || len(s.Plots) != 1 || s.Plots[0].Style != StyleBars || s.Plots[0].Title != "Bars" || m.ShowLast["plot:0"] != 2 {
		t.Fatalf("plotbar: plots %+v, warnings %v, show_last %v", s.Plots, s.Warnings, m.ShowLast)
	}
	checkPlot(t, m, 0, 12, 8, 15)
	cs := m.PlotCandles[0]
	for i, c := range []float64{12, 8, 15} {
		if cs.Open[i] != c-0.5 || cs.High[i] != c+1 || cs.Low[i] != c-1 || !near(cs.Wick[i], na) || !near(cs.Border[i], na) {
			t.Errorf("bar %d: open %v high %v low %v wick %v border %v", i, cs.Open[i], cs.High[i], cs.Low[i], cs.Wick[i], cs.Border[i])
		}
	}
	if m.PlotColors[0][1] != float64(0xff5252ff) || m.PlotColors[0][2] != float64(0x26a69aff) {
		t.Errorf("colors = %v", m.PlotColors[0])
	}
}

func TestCandleLabel(t *testing.T) {
	_, m := run(t, `//@version=6
indicator("Sample")
plotcandle(open, high, low, close)
if barstate.islast
    label.new(bar_index, high, str.format("Close {0,number,0.00}", close))
`, closes(2, 3.5))
	checkPlot(t, m, 0, 2, 3.5)
	if labels := m.Labels(); len(labels) != 1 || labels[0].Text != "Close 3.50" {
		t.Fatalf("candle labels = %+v", labels)
	}
}

func TestPlotCandleMissingValueAndDisplay(t *testing.T) {
	s, m := run(t, `//@version=6
indicator("Candles")
plotcandle(open, high, bar_index == 1 ? na : low, close, color=na, wickcolor=#00ff00, bordercolor=#ff00ff, show_last=2, display=display.pane, force_overlay=true)
`, closes(12, 8, 15))
	checkPlot(t, m, 0, 12, na, 15)
	if !near(m.PlotCandles[0].High[1], na) || !near(m.PlotCandles[0].Low[1], na) || !s.ForceOverlay || !s.Plots[0].ForceOverlay || m.ShowLast["plot:0"] != 2 || m.Shows("plot:0", DisplayPriceScale) {
		t.Fatalf("candle missing value/display metadata incorrect")
	}
	full := s.Run(nil, closes(12, 8, 15, 11), nil, 0, Env{})
	incremental := s.Run(m, closes(12, 8, 15, 11), nil, 2, Env{})
	for i := range full.Plots[0] {
		if !near(full.Plots[0][i], incremental.Plots[0][i]) || !near(full.PlotCandles[0].Open[i], incremental.PlotCandles[0].Open[i]) || !near(full.PlotCandles[0].High[i], incremental.PlotCandles[0].High[i]) {
			t.Fatalf("incremental candle differs at %d", i)
		}
	}
}
