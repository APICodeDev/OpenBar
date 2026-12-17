package main

import (
	"image/color"
	"path/filepath"
	"testing"
)

// findColor is the leftmost x in the window between x0 and x1, y0 and y1,
// of a pixel near want; -1 for none.
func findColor(img interface{ RGBAAt(x, y int) color.RGBA }, x0, y0, x1, y1 int, want color.RGBA) int {
	near := func(a, b uint8) bool { return a > b-30 && a < b+30 || a == b }
	for x := x0; x < x1; x++ {
		for y := y0; y < y1; y++ {
			if c := img.RGBAAt(x, y); near(c.R, want.R) && near(c.G, want.G) && near(c.B, want.B) {
				return x
			}
		}
	}
	return -1
}

// A script's table shows at its place on the chart (middle right), its cells
// in order and their colors, and goes with 表格 unticked in the indicator's
// settings; a script stopped by runtime.error draws nothing and says why in
// its legend.
func TestScriptTableAndRunError(t *testing.T) {
	a, dir := customApp(t)
	files, _ := readScripts(dir, nil)
	write(t, filepath.Join(dir, "Table Test.pine"), `//@version=6
indicator("Table Test", overlay = true)
var table tb = table.new(position.middle_right, 2, 1, border_color = color.white, border_width = 2)
if barstate.islast
    tb.cell(0, 0, "Close", bgcolor = color.rgb(255, 0, 255), text_color = color.white, width = 6, height = 5)
    tb.cell(1, 0, str.tostring(close), bgcolor = color.rgb(0, 255, 255), text_color = color.black, width = 6, height = 5)
`)
	write(t, filepath.Join(dir, "Stops.pine"), `//@version=6
indicator("Stops", overlay = true)
if barstate.islast
    runtime.error("boom on the last bar")
plot(close, color = color.rgb(255, 255, 0), linewidth = 4)
`)
	files, _ = readScripts(dir, files)
	a.takeScripts(files, false)
	tb, stops := findInd(a, "pine:Table Test"), findInd(a, "pine:Stops")
	if tb == nil || stops == nil {
		t.Fatalf("not on the chart: %+v", a.indicators)
	}
	tt := newTester(a, true)
	shot(t, tt, "script-table")

	left, top := int(chartLeft(a)), int(chartTop(a))
	right, bottom, mid := left+int(a.plotW), top+int(a.plotH), top+int(a.plotH)/2
	magenta, cyan, yellow := color.RGBA{255, 0, 255, 255}, color.RGBA{0, 255, 255, 255}, color.RGBA{255, 255, 0, 255}
	m := findColor(tt.Image(), right-400, mid-40, right, mid+40, magenta)
	c := findColor(tt.Image(), right-400, mid-40, right, mid+40, cyan)
	if m < 0 || c < 0 || m >= c || right-c > 200 {
		t.Fatalf("the table's cells at the middle right: magenta at x %d, cyan at x %d, the plot's right %d", m, c, right)
	}
	if findColor(tt.Image(), left, top, right, mid-60, magenta) >= 0 || findColor(tt.Image(), left, mid+60, right, bottom, magenta) >= 0 {
		t.Fatal("the table shows away from the middle of the chart")
	}

	if findColor(tt.Image(), left, top, right, bottom, yellow) >= 0 {
		t.Fatal("the stopped script's plot is drawn")
	}
	if !tt.HasText("运行出错：boom on the last bar") {
		t.Fatalf("the legend does not say why the script stopped: %q", tt.Texts())
	}

	a.openIndicator(tb.ID)
	tt.Frame()
	tt.Frame()
	click(t, tt, "样式")
	click(t, tt, "显示 表格")
	click(t, tt, "确认")
	if !findInd(a, "pine:Table Test").itemHidden("tables") {
		t.Fatal("unticking 表格 kept the tables shown")
	}
	tt.Frame()
	if findColor(tt.Image(), right-400, mid-40, right, mid+40, magenta) >= 0 {
		t.Fatal("the hidden table is drawn")
	}
}

// An input the script reads to draw its table or not takes effect at once
// from the indicator's settings, both ways, as its plots do (#93).
func TestScriptTableFollowsInput(t *testing.T) {
	a, dir := customApp(t)
	files, _ := readScripts(dir, nil)
	write(t, filepath.Join(dir, "Toggle Table.pine"), `//@version=6
indicator("Toggle Table", overlay = true)
show = input.bool(true, "Show the table")
var table tb = table.new(position.middle_right, 1, 1)
if barstate.islast and show
    tb.cell(0, 0, "on", bgcolor = color.rgb(255, 0, 255), text_color = color.white, width = 6, height = 5)
`)
	files, _ = readScripts(dir, files)
	a.takeScripts(files, false)
	ind := findInd(a, "pine:Toggle Table")
	if ind == nil {
		t.Fatalf("not on the chart: %+v", a.indicators)
	}
	tt := newTester(a, true)
	right, mid := int(chartLeft(a)+a.plotW), int(chartTop(a)+a.plotH/2)
	shown := func() bool {
		return findColor(tt.Image(), right-300, mid-40, right, mid+40, color.RGBA{255, 0, 255, 255}) >= 0
	}
	if !shown() {
		t.Fatal("the table is not drawn")
	}
	toggle := func() {
		t.Helper()
		a.openIndicator(ind.ID)
		tt.Frame()
		tt.Frame()
		click(t, tt, "Toggle Table Show the table")
		click(t, tt, "确认")
	}
	toggle()
	if shown() {
		t.Fatal("unticked, the table still shows")
	}
	toggle()
	if !shown() {
		t.Fatal("ticked again, the table does not show")
	}
}

// A table given na frame_width or border_width still renders instead of
// turning its bounds into NaN.
func TestScriptTableNaNWidths(t *testing.T) {
	a, dir := customApp(t)
	files, _ := readScripts(dir, nil)
	write(t, filepath.Join(dir, "NaN Table.pine"), `//@version=6
indicator("NaN Table", overlay = true)
var table tb = table.new(position.middle_right, 1, 1, frame_color = color.white, frame_width = na, border_color = color.white, border_width = na)
if barstate.islast
    tb.cell(0, 0, "ok", bgcolor = color.rgb(255, 0, 255), text_color = color.white, width = 6, height = 5)
`)
	files, _ = readScripts(dir, files)
	a.takeScripts(files, false)
	tt := newTester(a, true)
	right, mid := int(chartLeft(a)+a.plotW), int(chartTop(a)+a.plotH/2)
	if findColor(tt.Image(), right-300, mid-40, right, mid+40, color.RGBA{255, 0, 255, 255}) < 0 {
		t.Fatal("table with na frame_width/border_width was not drawn")
	}
}

func TestScriptChartColors(t *testing.T) {
	a, dir := customApp(t)
	files, _ := readScripts(dir, nil)
	write(t, filepath.Join(dir, "Theme.pine"), `//@version=6
indicator("Theme", overlay = true)
if barstate.isfirst
    label.new(bar_index, high, "level", color = chart.bg_color, textcolor = chart.fg_color)
`)
	files, _ = readScripts(dir, files)
	a.takeScripts(files, false)
	ind := findInd(a, "pine:Theme")
	if ind == nil {
		t.Fatal("theme script missing")
	}
	tt := newTester(a, true)
	check := func(bg, fg float64) {
		t.Helper()
		tt.Frame()
		run := &autoTradeRuntime{Symbol: a.symbol, Interval: a.interval}
		env := a.runPineEnv(run, a.bars)
		if env.ChartBG != bg || env.ChartFG != fg {
			t.Fatalf("strategy colors %08x/%08x, want %08x/%08x", uint32(env.ChartBG), uint32(env.ChartFG), uint32(bg), uint32(fg))
		}
		vm := a.series[ind.ID].vm
		if vm == nil {
			t.Fatal("chart script did not run")
		}
		labels := vm.Labels()
		if len(labels) != 1 || labels[0].Color != bg || labels[0].TextColor != fg {
			t.Fatalf("labels %+v, want background %08x and text %08x", labels, uint32(bg), uint32(fg))
		}
	}
	check(0x131722ff, 0xffffffff)
	tt.SetDark(false)
	check(0xffffffff, 0x131722ff)
	a.set.Chart.Background = hexColor{R: 12, G: 34, B: 56, A: 255}
	a.chartEl.Repaint()
	check(0x0c2238ff, 0xffffffff)
}
