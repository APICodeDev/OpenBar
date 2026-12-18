package main

import (
	"encoding/json"
	"fmt"
	"image/color"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"candle/market"
	"candle/pine"
)

const crossScript = `//@version=6
indicator("双均线交叉", overlay = true)
fastLen = input.int(9, "快线", minval = 1)
slowLen = input.int(21, "慢线", minval = 1)
plot(ta.ema(close, fastLen), "快线", color = color.orange)
plot(ta.ema(close, slowLen), "慢线", color = color.blue)
plotshape(ta.crossover(ta.ema(close, fastLen), ta.ema(close, slowLen)), "金叉", shape.triangleup, location.belowbar, color.green)
`

// customApp is a test app with a folder of scripts of its own, and no
// scripts known from another test.
func customApp(t *testing.T) (*application, string) {
	t.Helper()
	before := customs
	customs = map[string]*indKind{}
	t.Cleanup(func() { customs = before })
	a := testApp()
	a.indDir = t.TempDir()
	files, _ := readScripts(a.indDir, nil)
	a.takeScripts(files, true)
	return a, a.indDir
}

func write(t *testing.T, path, src string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
}

func findInd(a *application, kind string) *indicator {
	for i := range a.indicators {
		if a.indicators[i].Kind == kind {
			return &a.indicators[i]
		}
	}
	return nil
}

// A script put in the folder while OpenBar runs, as an agent puts it there,
// goes onto the chart; one with an error says where; one changed is worked
// out again; one taken away leaves its indicator, settings and all, till it
// comes back.
func TestScriptsFromTheFolder(t *testing.T) {
	a, dir := customApp(t)
	files, _ := readScripts(dir, nil)
	write(t, filepath.Join(dir, "双均线.pine"), crossScript)
	files, changed := readScripts(dir, files)
	if !changed {
		t.Fatal("a new file is no change")
	}
	a.takeScripts(files, false)
	ind := findInd(a, "pine:双均线")
	if ind == nil {
		t.Fatalf("not on the chart: %+v", a.indicators)
	}
	if len(a.notices) != 1 || !strings.Contains(a.notices[0].text, "双均线交叉") {
		t.Fatalf("notices %+v", a.notices)
	}
	k, _ := kindOf(ind.Kind)
	s := a.seriesFor(ind)
	if k.pane || len(k.params) != 2 || s.vm == nil || s.vm.Err != nil {
		t.Fatalf("kind %+v, machine %+v", k, s.vm)
	}
	if v := s.at(0, len(a.bars)-1); v != v {
		t.Fatal("no value on the newest bar")
	}

	// The status for an agent.
	var st struct {
		Files map[string]struct {
			OK      bool     `json:"ok"`
			Error   string   `json:"error"`
			OnChart bool     `json:"on_chart"`
			Inputs  []string `json:"inputs"`
		} `json:"files"`
	}
	data, err := os.ReadFile(filepath.Join(dir, "_status.json"))
	if err != nil || json.Unmarshal(data, &st) != nil {
		t.Fatal(err)
	}
	if f := st.Files["双均线.pine"]; !f.OK || !f.OnChart || strings.Join(f.Inputs, ",") != "快线,慢线" {
		t.Fatalf("status %s", data)
	}

	// An error, told of with its line.
	write(t, filepath.Join(dir, "坏的.pine"), "//@version=6\nindicator(\"坏\")\nplot(ta.nosuch(close))\n")
	files, _ = readScripts(dir, files)
	a.takeScripts(files, false)
	if findInd(a, "pine:坏的") != nil {
		t.Fatal("a script with an error went onto the chart")
	}
	last := a.notices[len(a.notices)-1]
	if !strings.Contains(last.text, "第 3 行") || last.edit != "pine:坏的" {
		t.Fatalf("notice %+v", last)
	}
	data, _ = os.ReadFile(filepath.Join(dir, "_status.json"))
	json.Unmarshal(data, &st)
	if f := st.Files["坏的.pine"]; f.OK || !strings.Contains(f.Error, "ta.nosuch") {
		t.Fatalf("status %s", data)
	}

	// Set up, then changed on disk: the settings stay, the values follow.
	ind.Params[0] = 5
	write(t, filepath.Join(dir, "双均线.pine"), strings.Replace(crossScript, "ta.ema(close, fastLen), \"快线\"", "ta.sma(close, fastLen), \"快线\"", 1)+"\n")
	files, _ = readScripts(dir, files)
	a.takeScripts(files, false)
	if ind = findInd(a, "pine:双均线"); ind == nil || ind.Params[0] != 5 {
		t.Fatalf("after the change %+v", ind)
	}
	if got, want := a.seriesFor(ind).at(0, len(a.bars)-1), smaOf(a, 5); abs64(got-want) > 1e-6 {
		t.Fatalf("worked out %v after the change, want the SMA %v", got, want)
	}
	if len(a.indicators) != 1 {
		t.Fatalf("a change added it again: %+v", a.indicators)
	}

	// Gone, then back.
	os.Rename(filepath.Join(dir, "双均线.pine"), filepath.Join(dir, "双均线.txt"))
	files, _ = readScripts(dir, files)
	a.takeScripts(files, false)
	ind = findInd(a, "pine:双均线")
	if k, _ := kindOf("pine:双均线"); ind == nil || k.broken == "" || ind.Params[0] != 5 {
		t.Fatalf("gone: %+v, %+v", ind, k)
	}
	tt := newTester(a, true)
	if _, ok := tt.Find("双均线 5 21"); !ok {
		t.Fatal("no legend row for the script that is gone")
	}
	os.Rename(filepath.Join(dir, "双均线.txt"), filepath.Join(dir, "双均线.pine"))
	files, _ = readScripts(dir, files)
	a.takeScripts(files, false)
	if ind = findInd(a, "pine:双均线"); ind == nil || ind.Params[0] != 5 || len(a.indicators) != 1 {
		t.Fatalf("back: %+v", a.indicators)
	}
}

func smaOf(a *application, n int) float64 {
	s := 0.0
	for _, b := range a.bars[len(a.bars)-n:] {
		s += b.C
	}
	return s / float64(n)
}

func abs64(v float64) float64 { return max(v, -v) }

// Many files at once are not all put on the chart.
func TestManyScriptsAreOnlyListed(t *testing.T) {
	a, dir := customApp(t)
	files, _ := readScripts(dir, nil)
	for _, n := range []string{"a", "b", "c", "d"} {
		write(t, filepath.Join(dir, n+".pine"), strings.Replace(crossScript, "双均线交叉", n, 1))
	}
	files, _ = readScripts(dir, files)
	a.takeScripts(files, false)
	if len(a.indicators) != 0 || len(customList()) != 4 || !strings.Contains(a.notices[0].text, "4 个指标") {
		t.Fatalf("indicators %+v, notices %+v", a.indicators, a.notices)
	}
}

// The scripts there when OpenBar opens stay off the chart; the README is
// written for agents.
func TestFolderAtStart(t *testing.T) {
	before := customs
	customs = map[string]*indKind{}
	t.Cleanup(func() { customs = before })
	a := testApp()
	a.indDir = t.TempDir()
	write(t, filepath.Join(a.indDir, "双均线.pine"), crossScript)
	writeReadme(a.indDir)
	files, _ := readScripts(a.indDir, nil)
	a.takeScripts(files, true)
	if len(a.indicators) != 0 || len(a.notices) != 0 || customs["pine:双均线"] == nil {
		t.Fatalf("at the start: %+v %+v", a.indicators, a.notices)
	}
	data, err := os.ReadFile(filepath.Join(a.indDir, "README.md"))
	if err != nil || !strings.Contains(string(data), "_status.json") || string(data) != readmeText() {
		t.Fatalf("README: %v", err)
	}
	// An older README is replaced, its first line from another text: a
	// release's before the hash, or one whose text has changed since.
	for _, old := range []string{"<!-- openbar-indicators-readme 7 -->\n" + readme, "<!-- openbar-indicators-readme 000000000000 -->\n" + readme} {
		write(t, filepath.Join(a.indDir, "README.md"), old)
		writeReadme(a.indDir)
		if data, _ := os.ReadFile(filepath.Join(a.indDir, "README.md")); string(data) != readmeText() {
			t.Fatalf("kept an old README: %.60q", data)
		}
	}
}

// The clipboard's script is saved, named after its title, and goes onto the
// chart; one that does not run opens in the editor to be put right.
func TestImportFromTheClipboard(t *testing.T) {
	a, dir := customApp(t)
	clip := crossScript
	before := readClipboard
	readClipboard = func() string { return clip }
	t.Cleanup(func() { readClipboard = before })
	a.importClipboard()
	if _, err := os.Stat(filepath.Join(dir, "双均线交叉.pine")); err != nil {
		t.Fatal(err)
	}
	if findInd(a, "pine:双均线交叉") == nil {
		t.Fatalf("indicators %+v", a.indicators)
	}
	a.importClipboard() // again: a file of its own
	if _, err := os.Stat(filepath.Join(dir, "双均线交叉 2.pine")); err != nil {
		t.Fatal(err)
	}
	clip = "indicator(\"x\")\nplot(request.security(\"AAPL\", \"D\", close))"
	a.importClipboard()
	if a.ed == nil || a.ed.key != "" || !strings.Contains(a.ed.st.Buffer.String(), "request.security") {
		t.Fatal("the editor did not open on the script that does not run")
	}
	a.ed.check()
	if !strings.Contains(a.ed.err, "第 2 行") || !strings.Contains(a.ed.err, "别的品种") {
		t.Fatalf("editor's error %q", a.ed.err)
	}
}

func TestImportedLineFillRenders(t *testing.T) {
	for _, name := range []string{"overlay", "pane"} {
		t.Run(name, func(t *testing.T) { checkImportedLineFill(t, name == "overlay") })
	}
}

func checkImportedLineFill(t *testing.T, overlay bool) {
	t.Helper()
	a, _ := customApp(t)
	tt := newTester(a, true)
	const src = `//@version=6
indicator("Channel fill test", overlay = true)
if barstate.islast
    a = line.new(bar_index - 24, close * 1.005, bar_index - 12, close * 1.005, extend = extend.right, color = na)
    b = line.new(bar_index - 24, close * 0.995, bar_index - 12, close * 0.995, extend = extend.right, color = na)
    linefill.new(a, b, #ff00ff)
`
	clip := src
	if !overlay {
		clip = strings.Replace(src, "overlay = true", "overlay = false", 1)
	}
	before := readClipboard
	readClipboard = func() string { return clip }
	t.Cleanup(func() { readClipboard = before })
	click(t, tt, "指标")
	click(t, tt, "我的脚本")
	click(t, tt, "从剪贴板导入")
	ind := findInd(a, "pine:Channel fill test")
	if ind == nil {
		t.Fatal("channel indicator was not imported")
	}
	tt.Key(0, ui.KeyEscape)
	tt.MoveTo(testPoint(1100, 500))
	tt.Frame()
	tt.Frame()
	m := a.mapper()
	last := len(m.bars) - 1
	price := m.bars[last].C * 1.002
	y := m.y(price)
	if overlay {
		shot(t, tt, "pine-linefill")
	} else {
		_, panes := a.layout(a.boxH - timeH)
		if len(panes) != 1 {
			t.Fatalf("expected one indicator pane, got %d", len(panes))
		}
		pv := a.paneView(ind.ID)
		if price < pv.shown.lo || price > pv.shown.hi {
			t.Fatalf("channel price %v is outside the pane scale %v to %v", price, pv.shown.lo, pv.shown.hi)
		}
		y = panes[0].y + pv.shown.y(price, pv.ax)
	}
	img := tt.Image()
	want := color.RGBA{R: 255, B: 255, A: 255}
	for _, tc := range []struct {
		offset int
		filled bool
	}{{30, false}, {18, true}, {6, true}} {
		x, y := win(a, m.v.x(last-tc.offset, m.w, len(m.bars)), y)
		if got := img.RGBAAt(int(x), int(y)); (got == want) != tc.filled {
			t.Errorf("%d bars back: pixel %v, want line fill %v", tc.offset, got, tc.filled)
		}
	}
}

// 新建 opens the editor; what is typed is checked as it is typed; saving
// puts the file in the folder and the indicator on the chart.
func TestEditorMakesAScript(t *testing.T) {
	a, dir := customApp(t)
	tt := newTester(a, true)
	click(t, tt, "指标")
	click(t, tt, "我的脚本")
	click(t, tt, "新建指标")
	if a.ed == nil {
		t.Fatal("no editor")
	}
	a.ed.st.Buffer.Set("//@version=6\nindicator(\"我的 RSI\")\nplot(ta.rsi(close, 14)\n")
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find("第 3 行：少了 )"); !ok {
		t.Fatalf("the error is not shown: %q", a.ed.err)
	}
	if _, ok := tt.Find("保存并加到图上"); ok {
		t.Fatal("offered to put a script with an error on the chart")
	}
	a.ed.st.Buffer.Set("//@version=6\nindicator(\"我的 RSI\")\nplot(ta.rsi(close, 14), \"RSI\")\nhline(70)\n")
	tt.Frame()
	tt.Frame()
	click(t, tt, "保存并加到图上")
	if a.ed != nil {
		t.Fatal("the editor stayed open")
	}
	if _, err := os.Stat(filepath.Join(dir, "我的 RSI.pine")); err != nil {
		t.Fatal(err)
	}
	ind := findInd(a, "pine:我的 RSI")
	if k, _ := kindOf("pine:我的 RSI"); ind == nil || !k.pane {
		t.Fatalf("on the chart: %+v", a.indicators)
	}
	tt.Frame()
	if _, ok := tt.Find("我的 RSI"); !ok {
		t.Fatal("no legend row")
	}
}

// The editor opened from the indicator list tells a warning with its line,
// and 取消 or 保存并关闭 go back to the list.
func TestEditorFromListWarnsWithLineAndGoesBack(t *testing.T) {
	a, dir := customApp(t)
	write(t, filepath.Join(dir, "转换.pine"), `//@version=6
indicator("转换", overlay = true)
var line l = line(na)
label.set_x2(label(na), 1)
plot(close)
`)
	files, _ := readScripts(dir, nil)
	a.takeScripts(files, true)
	k, _ := kindOf("pine:转换")
	a.addIndicator(k)
	tt := newTester(a, true)
	for _, button := range []string{"取消", "保存并关闭"} {
		click(t, tt, "指标")
		click(t, tt, "我的脚本")
		click(t, tt, "编辑 转换")
		if a.ed == nil || a.indList {
			t.Fatalf("the editor did not open from the list: editor %v, list %v", a.ed != nil, a.indList)
		}
		if !slices.ContainsFunc(tt.Texts(), func(s string) bool { return strings.Contains(s, "第 4 行：OpenBar 还不支持 label.set_x2") }) {
			t.Fatalf("no warning with its line in %q", tt.Texts())
		}
		if slices.ContainsFunc(tt.Texts(), func(s string) bool { return strings.Contains(s, "line.") }) {
			t.Fatalf("line(na) warned: %q", tt.Texts())
		}
		click(t, tt, button)
		if a.ed != nil || !a.indList {
			t.Fatalf("%s: editor %v, back on the list %v", button, a.ed != nil, a.indList)
		}
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
	}
}

// Closing the editor with changes not saved asks again; 删除 asks again,
// then moves the file to the trash and takes it off the chart.
func TestEditorAsksBeforeLosingWork(t *testing.T) {
	a, dir := customApp(t)
	write(t, filepath.Join(dir, "双均线.pine"), crossScript)
	files, _ := readScripts(dir, nil)
	a.takeScripts(files, true)
	k, _ := kindOf("pine:双均线")
	a.addIndicator(k)
	var trashed string
	before := trashFile
	trashFile = func(p string) error { trashed = p; return os.Remove(p) }
	t.Cleanup(func() { trashFile = before })
	tt := newTester(a, true)
	a.openEditor("pine:双均线", "")
	tt.Frame()
	a.ed.st.Buffer.Set(crossScript + "// 改了\n")
	tt.Frame()
	click(t, tt, "取消")
	if a.ed == nil {
		t.Fatal("closed with the change unsaved")
	}
	click(t, tt, "放弃修改")
	if a.ed != nil {
		t.Fatal("did not close the second time")
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "双均线.pine")); string(data) != crossScript {
		t.Fatal("the file changed")
	}
	a.openEditor("pine:双均线", "")
	tt.Frame()
	click(t, tt, "删除指标")
	if trashed != "" {
		t.Fatal("deleted at the first click")
	}
	click(t, tt, "删除指标")
	if trashed != filepath.Join(dir, "双均线.pine") || a.ed != nil || len(a.indicators) != 0 || customs["pine:双均线"] != nil {
		t.Fatalf("trashed %q, editor %v, indicators %+v", trashed, a.ed != nil, a.indicators)
	}
}

// A script's display, set by a 显示 switch among its inputs, leaves its plot
// and background off the chart and the price scale until the switch is on;
// an input with display = display.none stays out of the legend.
func TestCustomIndicatorDisplayByInput(t *testing.T) {
	a, _ := customApp(t)
	tt := newTester(a, true)
	const src = `//@version=6
indicator("Display Test", overlay = true)
show = input.bool(false, "显示上轨")
len = input.int(20, "长度", display = display.none)
d = show ? display.all : display.none
plot(close * 1.01, "Upper", color = #00ff00, display = d)
plot(ta.sma(close, len), "Mid", color = #ff0000)
bgcolor(#0000ff, display = d)
`
	before := readClipboard
	readClipboard = func() string { return src }
	t.Cleanup(func() { readClipboard = before })
	click(t, tt, "指标")
	click(t, tt, "我的脚本")
	click(t, tt, "从剪贴板导入")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	ind := findInd(a, "pine:Display Test")
	if ind == nil {
		t.Fatal("Display Test was not imported")
	}
	k, _ := kindOf(ind.Kind)
	if got := ind.paramText(); got != "" {
		t.Fatalf("legend lists %q, display.none inputs included", got)
	}
	tt.MoveTo(testPoint(1319, 819)) // no crosshair over the sampled pixel
	check := func(shown bool) {
		t.Helper()
		tt.Frame()
		tt.Frame()
		if n := len(a.newestTags(ind, k, a.seriesFor(ind), true)); n != map[bool]int{false: 1, true: 2}[shown] {
			t.Fatalf("show = %v: %d price tags", shown, n)
		}
		m := a.mapper()
		x, y := win(a, m.v.x(len(m.bars)-10, m.w, len(m.bars)), 100) // under the floating drawing toolbar
		if got := tt.Image().RGBAAt(int(x), int(y)); (got.B > 200 && got.R < 60 && got.G < 60) != shown {
			t.Fatalf("show = %v: background pixel %v", shown, got)
		}
	}
	check(false)
	ind.Params[0] = 1
	a.cell.repaintData()
	check(true)
}

// The settings head a script's inputs by group and put those of one inline
// on one line, an untitled color beside its switch, as TradingView's.
func TestCustomIndicatorInputGroups(t *testing.T) {
	a, _ := customApp(t)
	tt := newTester(a, true)
	const src = `//@version=6
indicator("Groups Test", overlay = true)
len = input.int(14, "Length")
showSwing = input.bool(true, "Show Swing", group = "Swing", inline = "s")
swingCol = input.color(color.teal, "", group = "Swing", inline = "s")
swingLen = input.int(50, "Swing Length", group = "Swing")
showInt = input.bool(true, "Show Internal", group = "Internal", inline = "i")
intCol = input.color(color.red, "", group = "Internal", inline = "i")
plot(ta.sma(close, len))
`
	before := readClipboard
	readClipboard = func() string { return src }
	t.Cleanup(func() { readClipboard = before })
	click(t, tt, "指标")
	click(t, tt, "我的脚本")
	click(t, tt, "从剪贴板导入")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	ind := findInd(a, "pine:Groups Test")
	if ind == nil {
		t.Fatal("Groups Test was not imported")
	}
	a.openIndicator(ind.ID)
	tt.Frame()
	tt.Frame()
	y := func(label string) float32 {
		t.Helper()
		return findBounds(t, tt, label).Y
	}
	for _, s := range []string{"参数", "Swing", "Internal"} {
		if !slices.Contains(tt.Texts(), s) {
			t.Fatalf("no heading %q in %q", s, tt.Texts())
		}
	}
	if slices.Contains(tt.Texts(), "参数 3") {
		t.Fatal("the untitled color on a line is named 参数 3")
	}
	if !(y("Swing") < y("Groups Test Show Swing") && y("Groups Test Show Swing") < y("Internal") && y("Internal") < y("Groups Test Show Internal")) {
		t.Fatal("the inputs are not under their groups' headings")
	}
	if sw, col := findBounds(t, tt, "Groups Test Show Swing"), findBounds(t, tt, "Groups Test 参数 3"); sw.Y > col.Y+col.H || col.Y > sw.Y+sw.H {
		t.Fatalf("Show Swing %v and its color %v are not on one line", sw, col)
	}
	if math.Abs(float64(y("Groups Test Swing Length")-y("Groups Test Show Swing"))) < 20 {
		t.Fatal("Swing Length, of no inline, shares the line")
	}
}

// force_overlay draws an item of a script in a pane over the candles: its
// prices leave the pane's scale alone, and its tag goes on the candles' axis.
func TestCustomIndicatorForceOverlay(t *testing.T) {
	a, _ := customApp(t)
	tt := newTester(a, true)
	const src = `//@version=6
indicator("Forced Test", overlay = false)
plot(ta.rsi(close, 14), "RSI")
plot(close * 1.02, "Forced", color = #ff00ff, linewidth = 4, force_overlay = true)
if barstate.islast
    line.new(bar_index - 20, close * 0.98, bar_index, close * 0.98, color = #00ffff, width = 4, force_overlay = true)
`
	before := readClipboard
	readClipboard = func() string { return src }
	t.Cleanup(func() { readClipboard = before })
	click(t, tt, "指标")
	click(t, tt, "我的脚本")
	click(t, tt, "从剪贴板导入")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	ind := findInd(a, "pine:Forced Test")
	if ind == nil {
		t.Fatal("Forced Test was not imported")
	}
	if pv := a.paneView(ind.ID); pv.shown.hi > 1000 {
		t.Fatalf("the prices forced over the candles stretch the pane to %v", pv.shown.hi)
	}
	k, _ := kindOf(ind.Kind)
	s := a.seriesFor(ind)
	if main, pane := len(a.newestTags(ind, k, s, true)), len(a.newestTags(ind, k, s, false)); main != 1 || pane != 1 {
		t.Fatalf("tags over the candles %d, in the pane %d: want Forced's and RSI's", main, pane)
	}
	m := a.mapper()
	last := len(m.bars) - 1
	at := func(back int, price float64) color.RGBA {
		x, y := win(a, m.v.x(last-back, m.w, len(m.bars)), m.y(price))
		return tt.Image().RGBAAt(int(x), int(y))
	}
	if c := at(3, m.bars[last-3].C*1.02); c.R < 200 || c.B < 200 || c.G > 80 {
		t.Errorf("the forced plot is not over the candles: %v", c)
	}
	if c := at(5, m.bars[last].C*0.98); c.G < 200 || c.B < 200 || c.R > 80 {
		t.Errorf("the forced line is not over the candles: %v", c)
	}
}

// display.pane draws a plot with no tag on the price scale; display.status_line
// leaves it off the chart.
func TestCustomIndicatorDisplayParts(t *testing.T) {
	a, _ := customApp(t)
	tt := newTester(a, true)
	const src = `//@version=6
indicator("Display Parts", overlay = true)
plot(close * 1.02, "OnPane", color = #00ff00, linewidth = 4, display = display.pane)
plot(close * 0.98, "InLegend", color = #ff00ff, linewidth = 4, display = display.status_line)
plot(close, "Both", color = #ff0000)
`
	before := readClipboard
	readClipboard = func() string { return src }
	t.Cleanup(func() { readClipboard = before })
	click(t, tt, "指标")
	click(t, tt, "我的脚本")
	click(t, tt, "从剪贴板导入")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	ind := findInd(a, "pine:Display Parts")
	if ind == nil {
		t.Fatal("Display Parts was not imported")
	}
	k, _ := kindOf(ind.Kind)
	if n := len(a.newestTags(ind, k, a.seriesFor(ind), true)); n != 1 {
		t.Fatalf("%d price tags, want the one of Both", n)
	}
	m := a.mapper()
	last := len(m.bars) - 1
	at := func(price float64) color.RGBA {
		x, y := win(a, m.v.x(last-3, m.w, len(m.bars)), m.y(price))
		return tt.Image().RGBAAt(int(x), int(y))
	}
	if c := at(m.bars[last-3].C * 1.02); c.G < 200 || c.R > 80 {
		t.Errorf("display.pane not drawn: %v", c)
	}
	if c := at(m.bars[last-3].C * 0.98); c.R > 200 && c.B > 200 && c.G < 80 {
		t.Errorf("display.status_line drawn on the chart: %v", c)
	}
}

// show_last draws a plot on the newest bars alone; bgcolor's offset draws
// the background that many bars to the right.
func TestCustomIndicatorShowLastAndBgOffset(t *testing.T) {
	a, _ := customApp(t)
	tt := newTester(a, true)
	const src = `//@version=6
indicator("Show Last Test", overlay = true)
plot(close * 1.02, "Recent", color = #ff00ff, linewidth = 4, show_last = 5)
bgcolor(bar_index == last_bar_index - 10 ? #0000ff : na, offset = 3)
`
	before := readClipboard
	readClipboard = func() string { return src }
	t.Cleanup(func() { readClipboard = before })
	click(t, tt, "指标")
	click(t, tt, "我的脚本")
	click(t, tt, "从剪贴板导入")
	tt.Key(0, ui.KeyEscape)
	tt.MoveTo(testPoint(1319, 819)) // no crosshair over the sampled pixels
	tt.Frame()
	tt.Frame()
	if findInd(a, "pine:Show Last Test") == nil {
		t.Fatal("Show Last Test was not imported")
	}
	m := a.mapper()
	last := len(m.bars) - 1
	img := tt.Image()
	at := func(back int, price float64) color.RGBA {
		x, y := win(a, m.v.x(last-back, m.w, len(m.bars)), m.y(price))
		return img.RGBAAt(int(x), int(y))
	}
	magenta := func(c color.RGBA) bool { return c.R > 200 && c.B > 200 && c.G < 80 }
	if !magenta(at(2, m.bars[last-2].C*1.02)) || magenta(at(20, m.bars[last-20].C*1.02)) || magenta(at(5, m.bars[last-5].C*1.02)) {
		t.Fatalf("show_last = 5: 2 bars back %v, 20 bars back %v", at(2, m.bars[last-2].C*1.02), at(20, m.bars[last-20].C*1.02))
	}
	bg := func(back int) color.RGBA {
		x, y := win(a, m.v.x(last-back, m.w, len(m.bars)), 100)
		return img.RGBAAt(int(x), int(y))
	}
	blue := func(c color.RGBA) bool { return c.B > 200 && c.R < 60 && c.G < 60 }
	if !blue(bg(7)) || blue(bg(10)) {
		t.Fatalf("offset = 3: 7 bars back %v, 10 bars back %v", bg(7), bg(10))
	}
}

// barcolor colors the candles it gives a color, until its barcolor layer is
// hidden, as older settings can keep it.
func TestCustomIndicatorBarcolor(t *testing.T) {
	a, _ := customApp(t)
	tt := newTester(a, true)
	const src = `//@version=6
indicator("Bar Color Test", overlay = true)
barcolor(bar_index > last_bar_index - 5 ? #ff00ff : na)
`
	before := readClipboard
	readClipboard = func() string { return src }
	t.Cleanup(func() { readClipboard = before })
	click(t, tt, "指标")
	click(t, tt, "我的脚本")
	click(t, tt, "从剪贴板导入")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	ind := findInd(a, "pine:Bar Color Test")
	if ind == nil {
		t.Fatal("Bar Color Test was not imported")
	}
	m := a.mapper()
	last := len(m.bars) - 1
	tallest := func(from, to int) int { // the bar with the tallest body, to hit it and not the wick
		best := from
		for i := from; i <= to; i++ {
			if math.Abs(m.bars[i].C-m.bars[i].O) > math.Abs(m.bars[best].C-m.bars[best].O) {
				best = i
			}
		}
		return best
	}
	body := func(i int) color.RGBA {
		x, y := win(a, m.v.x(i, m.w, len(m.bars)), m.y((m.bars[i].O+m.bars[i].C)/2))
		return tt.Image().RGBAAt(int(x), int(y))
	}
	magenta := func(c color.RGBA) bool { return c.R > 200 && c.B > 200 && c.G < 80 }
	colored, plain := tallest(last-3, last), tallest(last-30, last-10)
	if !magenta(body(colored)) || magenta(body(plain)) {
		t.Fatalf("barcolor: colored bar %v, plain bar %v", body(colored), body(plain))
	}
	a.openIndicator(ind.ID)
	tt.Frame()
	tt.Frame()
	click(t, tt, "可见范围")
	if _, ok := tt.Find("显示 K 线颜色 1"); ok {
		t.Fatal("可见范围 still lists a script's barcolor layer")
	}
	click(t, tt, "样式")
	click(t, tt, "显示 K 线颜色 1")
	click(t, tt, "确认")
	tt.Frame()
	if magenta(body(colored)) {
		t.Fatalf("barcolor hidden still colors the bar: %v", body(colored))
	}
}

func TestCustomIndicatorItemVisibilityToggles(t *testing.T) {
	a, _ := customApp(t)
	tt := newTester(a, true)
	const src = `//@version=6
indicator("Layers Test", overlay = true)
plot(close * 1.01, "Upper Line", color = #00ff00, linewidth = 2)
plot(close * 0.99, "Lower Line", color = #ff0000, linewidth = 2)
if barstate.islast
    box.new(bar_index - 20, close * 1.005, bar_index, close * 0.995, bgcolor = #0000ff, border_color = #0000ff)
`
	before := readClipboard
	readClipboard = func() string { return src }
	t.Cleanup(func() { readClipboard = before })
	click(t, tt, "指标")
	click(t, tt, "我的脚本")
	click(t, tt, "从剪贴板导入")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	ind := findInd(a, "pine:Layers Test")
	if ind == nil {
		t.Fatal("Layers Test was not imported")
	}
	k, _ := kindOf(ind.Kind)
	if len(a.newestTags(ind, k, a.seriesFor(ind), true)) != 2 {
		t.Fatalf("expected 2 visible plot tags initially")
	}

	m := a.mapper()
	last := len(m.bars) - 1
	bx, by := win(a, m.v.x(last-10, m.w, len(m.bars)), m.y(m.bars[last].C))
	// The box, beside the candle it may be under: a few pixels either side.
	blueNear := func() bool {
		img := tt.Image()
		for dx := -6; dx <= 6; dx++ {
			if c := img.RGBAAt(int(bx)+dx, int(by)); c.B >= 200 && c.R < 80 {
				return true
			}
		}
		return false
	}
	if !blueNear() {
		t.Fatalf("expected blue box before hiding boxes, got %v", tt.Image().RGBAAt(int(bx), int(by)))
	}

	a.openIndicator(ind.ID)
	tt.Frame()
	tt.Frame()
	click(t, tt, "样式")
	click(t, tt, "显示 Lower Line")
	click(t, tt, "显示 框")
	click(t, tt, "可见范围")
	if _, ok := tt.Find("显示 框"); ok {
		t.Fatal("可见范围 still lists a script's box layer")
	}
	click(t, tt, "确认")
	tt.Frame()

	if len(a.newestTags(ind, k, a.seriesFor(ind), true)) != 1 {
		t.Fatalf("expected 1 visible plot tag after hiding Lower Line")
	}
	m = a.mapper()
	bx, by = win(a, m.v.x(last-10, m.w, len(m.bars)), m.y(m.bars[last].C))
	if got := tt.Image().RGBAAt(int(bx), int(by)); got.B > 180 {
		t.Fatalf("expected blue box to be hidden, got %v", got)
	}
}

// A script without plots still fills 样式 with its shapes' rows and its
// drawing objects, as TradingView's, and the output and input switches work.
func TestCustomIndicatorShapeStyleRows(t *testing.T) {
	a, dir := customApp(t)
	files, _ := readScripts(dir, nil)
	write(t, filepath.Join(dir, "Shape Style Test.pine"), `//@version=6
indicator("Shape Style Test", overlay = true)
len = input.int(14, "Length")
plot(close, "Line", color = #00ff00)
plotshape(bar_index % 7 == 0, "Bull FVG", shape.triangleup, location.belowbar, color.new(color.lime, 0), size = size.tiny)
plotshape(bar_index % 9 == 0, "Bear FVG", shape.triangledown, location.abovebar, color.new(color.red, 0), size = size.tiny)
if barstate.islast
    box.new(bar_index - 20, close * 1.005, bar_index, close * 0.995, bgcolor = #0000ff, border_color = #0000ff)
    label.new(bar_index, high, "L")
    line.new(bar_index - 10, close, bar_index, close)
    table.new(position.middle_right, 1, 1)
`)
	files, _ = readScripts(dir, files)
	a.takeScripts(files, false)
	ind := findInd(a, "pine:Shape Style Test")
	if ind == nil {
		t.Fatalf("not on the chart: %+v", a.indicators)
	}
	k, _ := kindOf(ind.Kind)
	if len(k.script.Shapes) != 2 {
		t.Fatalf("shapes %d, want 2", len(k.script.Shapes))
	}
	if got := packedHex(k.script.Shapes[0].Color); got != "#00e676ff" {
		t.Fatalf("Bull FVG default color %q, want lime", got)
	}
	tt := newTester(a, true)
	a.openIndicator(ind.ID)
	tt.Frame()
	tt.Frame()
	click(t, tt, "样式")
	if tt.HasText("此指标没有可调样式。") {
		t.Fatal("样式 says there is nothing to style for a script with shapes")
	}
	for _, want := range []string{"显示 Bull FVG", "显示 Bear FVG", "图形对象", "显示 框", "显示 窗格标签",
		"显示 线", "显示 表格", "输出值", "精确度", "价格坐标上的标签", "状态行中的值", "输入值", "状态行中的输入"} {
		if !tt.HasText(want) {
			t.Fatalf("样式 lacks %q; texts %q", want, tt.Texts())
		}
	}
	if _, ok := tt.Find("Bull FVG位置"); !ok {
		t.Fatal("Bull FVG has no location control")
	}
	click(t, tt, "显示 Bull FVG")
	if !ind.itemHidden("shape:0") {
		t.Fatal("unchecking Bull FVG did not hide shape 0")
	}
	click(t, tt, "显示 框")
	if !ind.itemHidden("boxes") {
		t.Fatal("unchecking 框 did not hide the boxes")
	}
	click(t, tt, "状态行中的值")
	if !ind.NoStatusValues {
		t.Fatal("状态行中的值 did not set NoStatusValues")
	}
	panel := findBounds(t, tt, "Shape Style Test 设置")
	tt.Wheel(testPoint(panel.X+panel.W/2, panel.Y+panel.H/2), 0, 600, false, 0)
	tt.Advance(time.Second)
	tt.Frame()
	click(t, tt, "状态行中的输入")
	if !ind.NoStatusInputs || tt.HasText("Shape Style Test 14") {
		t.Fatalf("状态行中的输入 left NoStatusInputs %v, legend row still shows 14", ind.NoStatusInputs)
	}
	click(t, tt, "取消")
	if ind.itemHidden("shape:0") || ind.itemHidden("boxes") || ind.NoStatusValues || ind.NoStatusInputs {
		t.Fatalf("取消 kept changes: Hide %v NoStatusValues %v NoStatusInputs %v", ind.Hide, ind.NoStatusValues, ind.NoStatusInputs)
	}
	// Shape location and precision overrides persist through fix and clone.
	ind.setShapeLoc(0, pine.LocAboveBar)
	ind.Precision = 3
	cp := cloneIndicator(*ind)
	if !cp.fix() || cp.shapeLoc(0, k.script.Shapes[0]) != pine.LocAboveBar || cp.precision(k) != 2 {
		t.Fatalf("copied overrides: loc %d precision %d", cp.shapeLoc(0, k.script.Shapes[0]), cp.precision(k))
	}
	if got := a.valueTextPrec(k, 1.23456, cp.precision(k)); got != "1.23" {
		t.Fatalf("precision 2 formats %q, want 1.23", got)
	}
}

// 图形对象 rows carry color wells; a color set for boxes, lines or tables
// replaces the script's color on the chart.
func TestCustomIndicatorDrawingObjectColors(t *testing.T) {
	a, dir := customApp(t)
	files, _ := readScripts(dir, nil)
	write(t, filepath.Join(dir, "Draw Color Test.pine"), `//@version=6
indicator("Draw Color Test", overlay = true)
if barstate.islast
    box.new(bar_index - 20, close * 1.005, bar_index, close * 0.995, bgcolor = color.rgb(0, 0, 255), border_color = color.rgb(0, 0, 255))
    line.new(bar_index - 20, close, bar_index, close, color = color.rgb(0, 255, 0), width = 3)
    points = array.from(chart.point.from_index(bar_index - 30, close * 1.004), chart.point.from_index(bar_index - 24, close * 1.004), chart.point.from_index(bar_index - 24, close * 0.996), chart.point.from_index(bar_index - 30, close * 0.996))
    polyline.new(points, closed = true, line_color = color.rgb(255, 255, 255), fill_color = color.rgb(0, 255, 255))
    label.new(bar_index - 5, close, "X", color = color.new(color.black, 100), textcolor = color.rgb(255, 255, 0), size = size.huge)
    var table tb = table.new(position.top_left, 1, 1)
    tb.cell(0, 0, "T", bgcolor = color.rgb(255, 0, 255), text_color = color.white, width = 10, height = 10)
`)
	files, _ = readScripts(dir, files)
	a.takeScripts(files, false)
	ind := findInd(a, "pine:Draw Color Test")
	if ind == nil {
		t.Fatalf("not on the chart: %+v", a.indicators)
	}
	tt := newTester(a, true)
	a.openIndicator(ind.ID)
	tt.Frame()
	tt.Frame()
	click(t, tt, "样式")
	for _, want := range []string{"框颜色", "窗格标签颜色", "线颜色", "表格颜色", "多段线颜色", "多段线填充颜色"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("图形对象 lacks color well %q", want)
		}
	}
	click(t, tt, "取消")
	m := a.mapper()
	left, top := int(chartLeft(a)), int(chartTop(a))
	near := func(x, y int, want color.RGBA) bool {
		img := tt.Image()
		for dx := -6; dx <= 6; dx++ {
			for dy := -6; dy <= 6; dy++ {
				if c := img.RGBAAt(x+dx, y+dy); c.R == want.R && c.G == want.G && c.B == want.B {
					return true
				}
			}
		}
		return false
	}
	last := len(m.bars) - 1
	blue, red := color.RGBA{0, 0, 255, 255}, color.RGBA{242, 54, 69, 255}
	boxX, boxY := win(a, m.v.x(last-10, m.w, len(m.bars)), m.y(m.bars[last].C))
	if !near(int(boxX), int(boxY), blue) {
		t.Fatal("box is not blue before its color override")
	}
	lineX, lineY := win(a, m.v.x(last-15, m.w, len(m.bars)), m.y(m.bars[last].C))
	if !near(int(lineX), int(lineY), color.RGBA{0, 255, 0, 255}) {
		t.Fatal("line is not green before its color override")
	}
	if findColor(tt.Image(), left, top, left+int(a.plotW)/6, top+int(a.plotH)/6, color.RGBA{255, 0, 255, 255}) < 0 {
		t.Fatal("table is not magenta before its color override")
	}
	cyan, orange := color.RGBA{0, 255, 255, 255}, color.RGBA{255, 152, 0, 255}
	polyX, polyY := win(a, m.v.x(last-27, m.w, len(m.bars)), m.y(m.bars[last].C))
	if !near(int(polyX), int(polyY), cyan) {
		t.Fatal("polyline fill is not cyan before its color override")
	}
	ind.setDrawColor("boxes", hexColor{R: 242, G: 54, B: 69, A: 255})
	ind.setDrawColor("lines", hexColor{R: 41, G: 98, B: 255, A: 255})
	ind.setDrawColor("tables", hexColor{R: 255, G: 152, B: 0, A: 255})
	ind.setDrawColor("labels", hexColor{R: 255, G: 152, B: 0, A: 255})
	ind.setDrawColor("polylines-fill", hexColor{R: 255, G: 152, B: 0, A: 255})
	a.cell.repaintData()
	tt.Frame()
	if near(int(boxX), int(boxY), blue) || !near(int(boxX), int(boxY), red) {
		t.Fatal("box color override did not recolor the box")
	}
	if near(int(lineX), int(lineY), color.RGBA{0, 255, 0, 255}) || !near(int(lineX), int(lineY), color.RGBA{41, 98, 255, 255}) {
		t.Fatal("line color override did not recolor the line")
	}
	if findColor(tt.Image(), left, top, left+int(a.plotW)/6, top+int(a.plotH)/6, color.RGBA{255, 0, 255, 255}) >= 0 ||
		findColor(tt.Image(), left, top, left+int(a.plotW)/6, top+int(a.plotH)/6, orange) < 0 {
		t.Fatal("table color override did not recolor the table")
	}
	if near(int(polyX), int(polyY), cyan) || !near(int(polyX), int(polyY), orange) {
		t.Fatal("polyline fill color override did not recolor the fill")
	}
	// A transparent label takes the color in its text, an opaque one in its
	// background, so text and background never become one color.
	clear, text := pine.Pack(0, 0, 0, 0), pine.Pack(255, 255, 0, 255)
	lb := labelColorOf(ind, pine.Label{Color: clear, TextColor: text})
	if lb.Color != clear || lb.TextColor != pine.Pack(255, 152, 0, 255) {
		t.Fatalf("transparent label color %v text %v", lb.Color, lb.TextColor)
	}
	lb = labelColorOf(ind, pine.Label{Color: pine.Pack(0, 0, 255, 255), TextColor: text})
	if lb.Color != pine.Pack(255, 152, 0, 255) || lb.TextColor != text {
		t.Fatalf("opaque label color %v text %v", lb.Color, lb.TextColor)
	}
	cp := cloneIndicator(*ind)
	if !cp.fix() || len(cp.DrawColors) != 5 || cp.DrawColors["boxes"] != ind.DrawColors["boxes"] {
		t.Fatalf("copied drawing colors %v", cp.DrawColors)
	}
}

// A shape's color and location set in 样式 move and recolor it on the chart;
// a bar the script gives na stays empty, as TradingView keeps it.
func TestCustomIndicatorShapeOverrides(t *testing.T) {
	a, dir := customApp(t)
	files, _ := readScripts(dir, nil)
	write(t, filepath.Join(dir, "Shape Override Test.pine"), `//@version=6
indicator("Shape Override Test", overlay = true)
plotshape(bar_index == last_bar_index - 70 or bar_index == last_bar_index - 50, "Dot", shape.square, location.top, bar_index == last_bar_index - 50 ? na : color.rgb(255, 0, 255), size = size.large)
`)
	files, _ = readScripts(dir, files)
	a.takeScripts(files, false)
	ind := findInd(a, "pine:Shape Override Test")
	if ind == nil {
		t.Fatalf("not on the chart: %+v", a.indicators)
	}
	tt := newTester(a, true)
	m := a.mapper()
	last := len(m.bars) - 1
	top, bottom := int(chartTop(a)), int(chartTop(a)+a.plotH)
	// Whether bar i has want in the strip at the plot's top, or its bottom.
	at := func(i int, upper bool, want color.RGBA) bool {
		x, _ := win(a, m.v.x(i, m.w, len(m.bars)), 0)
		y0, y1 := top, top+60
		if !upper {
			y0, y1 = bottom-60, bottom
		}
		return findColor(tt.Image(), int(x)-4, y0, int(x)+4, y1, want) >= 0
	}
	magenta, blue := color.RGBA{255, 0, 255, 255}, color.RGBA{0, 0, 255, 255}
	tt.Frame()
	if !at(last-70, true, magenta) || at(last-50, true, magenta) {
		t.Fatal("the script's own shape is not at the top in magenta, or its na bar is drawn")
	}
	ind.setShapeColor(0, hexColor{R: 0, G: 0, B: 255, A: 255})
	ind.setShapeLoc(0, pine.LocBottom)
	a.cell.repaintData()
	tt.Frame()
	if at(last-70, true, magenta) || !at(last-70, false, blue) {
		t.Fatal("the shape did not move to the bottom in the color set for it")
	}
	if at(last-50, false, blue) {
		t.Fatal("the color set for the shape drew the bar the script gives na")
	}
}

func TestCustomIndicatorAlertsConditionAndPlotCross(t *testing.T) {
	a, _ := customApp(t)
	var desk []string
	a.notifyDesktop = func(title, body string) { desk = append(desk, title+"|"+body) }
	tt := newTester(a, true)
	lastClose := a.bars[len(a.bars)-1].C
	triggerLevel := lastClose + 500
	src := fmt.Sprintf(`//@version=6
indicator("Signal Bot", overlay = true)
alertcondition(close >= %g, "Breakout", "Broke above resistance")
plot(close, "SignalLine")
`, triggerLevel)
	before := readClipboard
	readClipboard = func() string { return src }
	t.Cleanup(func() { readClipboard = before })
	click(t, tt, "指标")
	click(t, tt, "我的脚本")
	click(t, tt, "从剪贴板导入")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	ind := findInd(a, "pine:Signal Bot")
	if ind == nil {
		t.Fatal("Signal Bot was not imported")
	}
	a.openIndicator(ind.ID)
	tt.Frame()
	tt.Frame()
	click(t, tt, "添加警报")
	tt.Frame()
	tt.Frame()
	if !a.alertsOpen || !strings.HasPrefix(a.af.target, "cond:") {
		t.Fatalf("expected alert dialog opened on condition target, got open=%v target=%q", a.alertsOpen, a.af.target)
	}
	srv, calls := hookServer(t, a, http.StatusOK)
	a.af.hook, a.af.webhook = true, srv.URL
	click(t, tt, "创建警报")
	tt.Frame()
	if len(a.set.Alerts) != 1 || a.set.Alerts[0].Cond != "cond" {
		t.Fatalf("expected saved condition alert, got %+v", a.set.Alerts)
	}

	// Also add a plot-crossing alert on SignalLine crossing up through triggerLevel.
	a.pickAlertTarget(fmt.Sprintf("plot:%d:0", ind.ID))
	a.af.cond = "up"
	a.af.price = fmt.Sprintf("%.2f", triggerLevel)
	a.submitAlert()
	if len(a.set.Alerts) != 2 || a.set.Alerts[1].Cond != "up" {
		t.Fatalf("expected saved plot alert, got %+v", a.set.Alerts)
	}

	// Advance the live bar past triggerLevel and check indicator alerts.
	nb := a.bars[len(a.bars)-1]
	nb.C = triggerLevel + 10
	nb.H = max(nb.H, nb.C)
	a.addBars([]market.Bar{nb})
	a.checkIndicatorAlerts(a.symbol, a.interval, a.bars, true)

	if len(desk) != 2 {
		t.Fatalf("expected both condition and plot alerts to fire, got %v", desk)
	}
	if len(*calls) != 2 || (*calls)[0].body != "Broke above resistance" {
		t.Fatalf("expected each indicator alert to post its webhook, got %q", *calls)
	}
	if a.set.Alerts[0].Active || a.set.Alerts[1].Active {
		t.Fatalf("expected one-shot alerts to deactivate after firing: %+v", a.set.Alerts)
	}
}

// Inputs sharing an inline that do not fit one line wrap, each name kept
// beside its control, inside the dialog and clear of one another.
func TestCustomIndicatorInlineInputsFit(t *testing.T) {
	a, _ := customApp(t)
	tt := newTester(a, true)
	const src = `//@version=6
indicator("Wide Test", overlay = true)
fast = input.int(12, "Fast Length", group = "MACD", inline = "m")
slow = input.int(26, "Slow Length", group = "MACD", inline = "m")
sig = input.int(9, "Signal Smoothing", group = "MACD", inline = "m")
col = input.color(color.teal, "Line Color", group = "MACD", inline = "m")
plot(ta.ema(close, fast) - ta.ema(close, slow))
`
	before := readClipboard
	readClipboard = func() string { return src }
	t.Cleanup(func() { readClipboard = before })
	click(t, tt, "指标")
	click(t, tt, "我的脚本")
	click(t, tt, "从剪贴板导入")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	ind := findInd(a, "pine:Wide Test")
	if ind == nil {
		t.Fatal("Wide Test was not imported")
	}
	a.openIndicator(ind.ID)
	tt.Frame()
	tt.Frame()
	panel := findBounds(t, tt, "Wide Test 设置")
	var boxes []ui.Rect
	for _, s := range []string{"Wide Test Fast Length", "Slow Length", "Wide Test Slow Length", "Signal Smoothing",
		"Wide Test Signal Smoothing", "Line Color", "Wide Test Line Color"} {
		r := findBounds(t, tt, s)
		if r.X < panel.X || r.X+r.W > panel.X+panel.W {
			t.Errorf("%q at %v is clipped by the dialog %v", s, r, panel)
		}
		for i, o := range boxes {
			if r.X < o.X+o.W && o.X < r.X+r.W && r.Y < o.Y+o.H && o.Y < r.Y+r.H {
				t.Errorf("%q at %v overlaps item %d at %v", s, r, i, o)
			}
		}
		boxes = append(boxes, r)
	}
	for _, pair := range [][2]string{{"Slow Length", "Wide Test Slow Length"}, {"Line Color", "Wide Test Line Color"}} {
		name, ctl := findBounds(t, tt, pair[0]), findBounds(t, tt, pair[1])
		if name.Y > ctl.Y+ctl.H || ctl.Y > name.Y+name.H || name.X > ctl.X {
			t.Errorf("%q %v is not beside its control %v", pair[0], name, ctl)
		}
	}
	shot(t, tt, "indicator-inline-wrap")
}

// A script's switches (input.bool) open from its legend row under it, by
// their groups: a click there turns a layer off and the script works itself
// out again, its settings not opened; the row's button folds them away.
func TestSwitchesUnderLegend(t *testing.T) {
	a, _ := customApp(t)
	tt := newTester(a, true)
	const src = `//@version=6
indicator("Layers", overlay = true)
len = input.int(14, "Length")
showW = input.bool(true, "1W", group = "Layers")
showD = input.bool(true, "1D", group = "Layers")
plot(showW ? ta.sma(close, len) : na, "W")
plot(showD ? ta.sma(close, len * 2) : na, "D")
`
	before := readClipboard
	readClipboard = func() string { return src }
	t.Cleanup(func() { readClipboard = before })
	click(t, tt, "指标")
	click(t, tt, "我的脚本")
	click(t, tt, "从剪贴板导入")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	ind := findInd(a, "pine:Layers")
	if ind == nil {
		t.Fatal("Layers was not imported")
	}
	if _, ok := tt.Find("开关 Layers 1W"); ok {
		t.Fatal("the switches show before they are pinned")
	}
	row := findBounds(t, tt, "Layers 14")
	tt.MoveTo(testPoint(row.X+row.W/2, row.Y+row.H/2))
	tt.Frame()
	tt.Frame()
	click(t, tt, "开关：在图例下展开")
	sw := findBounds(t, tt, "开关 Layers 1W")
	if sw.Y < row.Y+row.H || sw.Y > row.Y+row.H+60 || sw.X > row.X+row.W {
		t.Fatalf("the switches at %+v, not under the legend row at %+v", sw, row)
	}
	plotted := func() bool {
		s := a.seriesFor(findInd(a, "pine:Layers"))
		v := s.out[0][len(a.bars)-1]
		return v == v // not NaN
	}
	if !plotted() {
		t.Fatal("1W not drawn while on")
	}
	click(t, tt, "开关 Layers 1W")
	if ind := findInd(a, "pine:Layers"); ind.Params[1] != 0 || plotted() || a.indDialog {
		t.Fatalf("1W after a click: param %v, still drawn %v, settings open %v", ind.Params[1], plotted(), a.indDialog)
	}
	tt.MoveTo(testPoint(row.X+row.W/2, row.Y+row.H/2))
	tt.Frame()
	tt.Frame()
	click(t, tt, "开关：收起")
	if _, ok := tt.Find("开关 Layers 1W"); ok {
		t.Fatal("the switches stay after unpinning")
	}
}

// The script editor's code box sits inside its dialog, its margins kept on
// both sides, not past the right edge (#92); so does the intraday chart.
func TestDialogBoxesInside(t *testing.T) {
	a, tt := dailyApp(t)
	winW := float32(tt.Image().Bounds().Dx())
	inside := func(what, label string, panelW float32) {
		t.Helper()
		tt.Frame()
		tt.Frame()
		r, ok := tt.Find(label)
		left, right := (winW-panelW)/2, (winW+panelW)/2
		if !ok || r.X < left+15 || r.X+r.W > right-15 {
			t.Fatalf("%s at %+v, the dialog from %v to %v", what, r, left, right)
		}
	}
	a.openEditor("", newScript())
	inside("the code box", "Pine 代码", min(980, winW-60))
	a.closeEditor(true)

	n := len(a.bars)
	b := a.bars[n-2]
	if !a.openIntraday(a.view.x(n-2, a.plotW, n), a.shown.y((b.H+b.L)/2, a.axis), time.Time{}) {
		t.Fatal("no candle to open")
	}
	fillMinutes(tt, a.intra)
	inside("the intraday chart", "分时图", min(880, winW-60))
}
