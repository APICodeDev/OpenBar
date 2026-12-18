package main

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// withIndicators is testApp with indicators of keys, made as 指标 makes them.
func withIndicators(keys ...string) *application {
	a := testApp()
	for _, key := range keys {
		k, _ := kindOf(key)
		a.addIndicator(k)
	}
	return a
}

// chartTop and chartBottom are where the chart starts and ends in a test
// window, as the last frame laid it out: under the title bar, over the
// bottom bar.
func chartTop(a *application) float32    { return a.bounds.Y }
func chartBottom(a *application) float32 { return a.bounds.Y + a.bounds.H }

// hoverRow puts the pointer on the legend row of the indicator named name,
// for its buttons.
func hoverRow(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	r, ok := tt.Find(name)
	if !ok {
		t.Fatalf("no legend row %q", name)
	}
	tt.MoveTo(testPoint(r.X+8, r.Y+r.H/2))
	tt.Frame()
	tt.Frame()
}

// Clicking a kind adds one, the list staying open; another MA comes as MA10;
// typing and Enter adds the first kind found; a pane's kind gets a pane.
func TestAddIndicatorsFromTheList(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	mainH := a.plotH
	click(t, tt, "指标")
	if !a.indList {
		t.Fatal("指标 opened nothing")
	}
	click(t, tt, "添加 MA")
	tt.Advance(time.Second) // two clicks, not a double click
	click(t, tt, "添加 MA")
	if len(a.indicators) != 2 || a.indicators[0].Params[0] != 5 || a.indicators[1].Params[0] != 10 || !a.indList {
		t.Fatalf("after two clicks: %+v, list open %v", a.indicators, a.indList)
	}
	if !tt.HasText("已添加 2") {
		t.Fatal("the list does not count what was added")
	}
	click(t, tt, "搜索指标")
	tt.Type("macd")
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if n := len(a.indicators); n != 3 || a.indicators[2].Kind != "macd" {
		t.Fatalf("typing macd and Enter: %+v", a.indicators)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if a.indList {
		t.Fatal("Escape left the list open")
	}
	for _, name := range []string{"MA 5", "MA 10", "MACD 12 26 9"} {
		if _, ok := tt.Find(name); !ok {
			t.Fatalf("no legend row %q", name)
		}
	}
	if a.plotH >= mainH-100 || a.boxH-timeH-a.plotH < 100 {
		t.Fatalf("with MACD the candles take %v of %v", a.plotH, a.boxH-timeH)
	}
}

// A custom kind already on the chart shows "已添加 N", delete and edit in
// its last column at once. That column must fit all three: the edit button
// must not spill past the row and cover the pane column beside it.
func TestCustomKindEditButtonDoesNotOverlap(t *testing.T) {
	beforeCustoms := customs
	customs = map[string]*indKind{}
	t.Cleanup(func() { customs = beforeCustoms })
	kind := &indKind{
		key: "pine:overlap", short: "Overlap", name: "Overlap", category: "自定义",
		custom: "overlap.pine",
		plots:  []plotDef{line("Last Plot", "#2962ff")},
		params: []paramDef{pnum("周期", 5, 1, 100, 1)}, calc: calcMA,
	}
	customs[kind.key] = kind

	a := withIndicators(kind.key)
	tt := newTester(a, true)
	click(t, tt, "指标")
	click(t, tt, lang.T(indPageMine))
	tt.Frame()
	tt.Frame()
	row := findBounds(t, tt, lang.F("添加 %s", kind.short))
	for _, label := range []string{
		lang.F("已添加 %d", 1),
		lang.F("删除 %s", kind.short),
		lang.F("编辑 %s", kind.short),
	} {
		b := findBounds(t, tt, label)
		if !containsBounds(row, b) {
			t.Errorf("%q at %v overflows its row %v", label, b, row)
		}
	}
	shot(t, tt, "custom-kind-edit-fits")
}

func TestIndicatorSearchArrowSelection(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	click(t, tt, "指标")
	tt.Type("rsi")
	tt.Frame()
	press(tt, 0, ui.KeyDown)
	press(tt, 0, ui.KeyEnter)
	if len(a.indicators) != 1 || a.indicators[0].Kind != "stochrsi" {
		t.Fatalf("Down and Enter did not add StochRSI, the second displayed result: %+v", a.indicators)
	}
	press(tt, 0, ui.KeyUp)
	press(tt, 0, ui.KeyEnter)
	if len(a.indicators) != 2 || a.indicators[1].Kind != "rsi" {
		t.Fatalf("Up and Enter did not add RSI, the first displayed result: %+v", a.indicators)
	}
}

func TestIndicatorSettingsScroll(t *testing.T) {
	kind := indKind{key: "test-many-inputs", short: "Many Inputs", name: "Many Inputs", plots: []plotDef{line("Last Plot", "#2962ff")}, calc: calcMA}
	for i := 0; i < 25; i++ {
		kind.params = append(kind.params, pnum(fmt.Sprintf("周期 %d", i+1), 5, 1, 100, 1))
	}
	original := indKinds
	indKinds = append(indKinds, kind)
	t.Cleanup(func() { indKinds = original })

	a := withIndicators(kind.key)
	tt := newTester(a, true)
	tt.Resize(1320, 420)
	a.openIndicator(a.indicators[0].ID)
	tt.Frame()
	tt.Frame()
	panel := findBounds(t, tt, "Many Inputs 设置")
	footer := findBounds(t, tt, "确认")
	if panel.H > 372 || !containsBounds(panel, footer) {
		t.Errorf("settings footer %v is outside the 420px window's capped panel %v", footer, panel)
	}
	if last, found := tt.Find("Many Inputs 周期 25"); found && containsBounds(panel, last) && last.Y < footer.Y {
		t.Error("last input is visible before scrolling")
	}
	tt.Wheel(testPoint(panel.X+panel.W/2, panel.Y+150), 0, 2000, false, 0)
	tt.Advance(time.Second)
	if last, ok := tt.Find("Many Inputs 周期 25"); !ok || !containsBounds(panel, last) || last.Y+last.H > footer.Y {
		t.Errorf("wheel did not reveal the last input above the footer: %v", last)
	}
	if got, _ := tt.Find("确认"); got != footer {
		t.Errorf("footer moved from %v to %v while scrolling", footer, got)
	}
	click(t, tt, "样式")
	panel = findBounds(t, tt, "Many Inputs 设置")
	footer = findBounds(t, tt, "确认")
	if last, ok := tt.Find("Last Plot线色"); !ok || !containsBounds(panel, last) || last.Y+last.H > footer.Y {
		t.Errorf("样式 page does not show the plot's style control above the footer: %v", last)
	}
}

func TestSingleIndicatorSettingsFit(t *testing.T) {
	a := withIndicators("ma")
	tt := newTester(a, true)
	a.openIndicator(a.indicators[0].ID)
	tt.Frame()
	tt.Frame()
	click(t, tt, "样式")
	panel := findBounds(t, tt, "MA 设置")
	style := findBounds(t, tt, "MA线色")
	footer := findBounds(t, tt, "确认")
	if !containsBounds(panel, footer) || footer.Y-style.Y > 380 {
		t.Fatalf("MA style %v and footer %v do not fit compactly in %v", style, footer, panel)
	}
}

// A parameter's description hides until the pointer rests on its circled-!
// icon, as TradingView's: the tip text is never laid out as a row of its own.
// A check box alone on its line and inputs sharing a line show theirs too.
func TestIndicatorParamTipShowsOnHoverOnly(t *testing.T) {
	period := pnum("周期", 5, 1, 100, 1)
	period.tip = "周期是均线计算所用的 K 线根数"
	show := paramDef{name: "显示均线", def: 1, kind: paramBool, tip: "关掉就不画均线"}
	lo := pnum("下限", 1, 0, 100, 1)
	lo.inline = "range"
	hi := pnum("上限", 9, 0, 100, 1)
	hi.inline, hi.tip = "range", "区间的上限"
	kind := indKind{
		key: "test-tip", short: "Tip", name: "Tip",
		plots:  []plotDef{line("Last Plot", "#2962ff")},
		params: []paramDef{period, show, lo, hi},
		calc:   calcMA,
	}
	original := indKinds
	indKinds = append(indKinds, kind)
	t.Cleanup(func() { indKinds = original })

	a := withIndicators(kind.key)
	tt := newTester(a, true)
	tt.Resize(1320, 820)
	a.openIndicator(a.indicators[0].ID)
	tt.Frame()
	tt.Frame()

	for _, pd := range []paramDef{period, show, hi} {
		if _, ok := tt.Find(pd.tip); ok {
			t.Fatalf("%s: tip is shown before hover: %v", pd.name, tt.Texts())
		}
		icon := findBounds(t, tt, lang.F("%s 说明", pd.name))
		tt.MoveTo(testPoint(icon.X+icon.W/2, icon.Y+icon.H/2))
		tt.Frame()
		tt.Advance(700 * time.Millisecond)
		tt.Frame()
		if _, ok := tt.Find(pd.tip); !ok {
			t.Fatalf("%s: hover did not show the tip %q: %v", pd.name, pd.tip, tt.Texts())
		}
		tt.MoveTo(testPoint(1, 1))
		tt.Frame()
		tt.Advance(700 * time.Millisecond)
		tt.Frame()
	}
	if _, ok := tt.Find(lang.F("%s 说明", lo.name)); ok {
		t.Fatalf("an input without a tooltip has a tip icon")
	}
	shot(t, tt, "indicator-param-tip-hover")
}

// The search finds kinds by their Chinese names too.
func TestSearchKinds(t *testing.T) {
	all := "MA EMA BOLL MACD RSI KDJ VOL AMO VPVR OI LIQ LIQMAP CVD VolZ SVWAP BigTrades OBI Absorb SpotPerp Heatmap WMA HMA VWMA VWAP KC DC Ichimoku SAR SuperTrend DMI Aroon Pivots HL StochRSI CCI WR ROC TRIX BIAS ATR OBV MFI CMF EMA Cross ST Strategy Trend Follow SMC Patterns Chan LinReg RSI Div"
	for q, want := range map[string]string{"": all, "布林": "BOLL", "枢轴": "Pivots HL", "均线": "MA EMA MACD WMA HMA VWMA EMA Cross", "rsi": "RSI StochRSI RSI Div",
		"抛物线": "SAR", "超级": "SuperTrend ST Strategy", "策略": "EMA Cross ST Strategy Trend Follow", "ichimoku": "Ichimoku", "成交量": "VOL AMO VPVR CVD VolZ SVWAP VWMA VWAP OBV MFI CMF",
		"形态": "SMC Patterns Chan", "聪明钱": "SMC", "缠论": "Chan", "成交额": "AMO", "中枢": "Chan", "吞没": "Patterns", "线性回归": "LinReg", "背离": "CVD RSI Div", "zz": ""} {
		var got []string
		for _, k := range searchKinds(q) {
			got = append(got, k.short)
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%q finds %v, want %s", q, got, want)
		}
	}
}

// An indicator added by a slip comes off from the list itself: its row's ✕
// takes the one added last off the chart, the list left open.
func TestIndicatorListDeletes(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	click(t, tt, "指标")
	tt.Type("rsi")
	tt.Frame()
	click(t, tt, "添加 RSI")
	click(t, tt, "添加 RSI")
	if n := len(a.indicators); n != 2 {
		t.Fatalf("%d indicators after adding RSI twice", n)
	}
	first := a.indicators[0].ID
	click(t, tt, "删除 RSI")
	if len(a.indicators) != 1 || a.indicators[0].ID != first || !a.indList {
		t.Fatalf("after ✕: indicators %+v, list open %v", a.indicators, a.indList)
	}
	click(t, tt, "删除 RSI")
	if len(a.indicators) != 0 {
		t.Fatalf("after the second ✕: %+v", a.indicators)
	}
	if _, ok := tt.Find("删除 RSI"); ok {
		t.Fatal("✕ stays with no RSI on the chart")
	}
}

// A row's buttons hide, set up and delete its indicator, and stay where they
// are while the values beside them change as the pointer goes to them.
func TestLegendButtons(t *testing.T) {
	a := withIndicators("ma", "macd")
	tt := newTester(a, true)
	if tt.HasText("指标设置") {
		t.Fatal("buttons show without the pointer on a row")
	}
	hoverRow(t, tt, "MACD 12 26 9")
	gear, _ := tt.Find("指标设置")
	tt.MoveTo(testPoint(gear.X+gear.W/2, gear.Y+gear.H/2))
	tt.Frame()
	if moved, _ := tt.Find("指标设置"); moved != gear {
		t.Fatalf("the settings button moved from %v to %v under the pointer", gear, moved)
	}
	click(t, tt, "隐藏指标")
	macd := a.indicatorByID(a.indicators[1].ID)
	if !macd.Hidden || !tt.HasText("显示指标") {
		t.Fatal("隐藏指标 left it shown")
	}
	click(t, tt, "显示指标")
	if macd.Hidden {
		t.Fatal("显示指标 left it hidden")
	}
	hoverRow(t, tt, "MA 5")
	id := a.indicators[0].ID
	a.seriesFor(&a.indicators[0])
	click(t, tt, "删除指标")
	if len(a.indicators) != 1 || a.indicators[0].Kind != "macd" || a.series[id] != nil {
		t.Fatalf("after 删除指标: %+v, cache kept %v", a.indicators, a.series[id] != nil)
	}
}

// The settings change the parameters and the lines at once; 取消 puts them
// back, 确认 keeps them.
func TestIndicatorSettings(t *testing.T) {
	a := withIndicators("ma")
	tt := newTester(a, true)
	ma := &a.indicators[0]
	edit := func() {
		t.Helper()
		hoverRow(t, tt, "MA "+ma.paramText())
		click(t, tt, "指标设置")
		if !a.indDialog {
			t.Fatal("指标设置 opened nothing")
		}
		r, _ := tt.Find("MA 周期")
		tt.ClickAt(testPoint(r.X+30, r.Y+r.H/2)) // the middle is the stepper's
		tt.Frame()
		press(tt, ui.Cmd, ui.KeyA)
		for _, ch := range "30" { // a key at a time, as typed
			tt.Type(string(ch))
			tt.Frame()
		}
		click(t, tt, "样式")
		click(t, tt, "线宽 3")
	}
	edit()
	if ma.Params[0] != 30 || ma.Widths[0] != 3 {
		t.Fatalf("while editing: %+v", *ma)
	}
	if got := a.seriesFor(ma).at(0, 29); math.IsNaN(got) {
		t.Fatal("MA30 has no value on the 30th bar")
	}
	click(t, tt, "取消")
	if ma.Params[0] != 5 || ma.Widths[0] != 1 || a.indDialog {
		t.Fatalf("after 取消: %+v", *ma)
	}
	edit()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if ma.Params[0] != 5 || a.indDialog {
		t.Fatalf("after Escape: %+v", *ma)
	}
	edit()
	click(t, tt, "确认")
	if ma.Params[0] != 30 || ma.Widths[0] != 3 || a.indDialog {
		t.Fatalf("after 确认: %+v", *ma)
	}
	if _, ok := tt.Find("MA 30"); !ok {
		t.Fatal("the legend does not read MA 30")
	}
}

// The settings are three tabs as TradingView's: 输入 the parameters and
// where they come from, 样式 the plots' lines, 可见范围 what of them shows.
// Switching tabs keeps what was set; 取消 puts all of it back.
func TestIndicatorSettingsTabs(t *testing.T) {
	a := withIndicators("ma")
	tt := newTester(a, true)
	ma := &a.indicators[0]
	kind := kindOfMust(t, "ma")
	hoverRow(t, tt, "MA 5")
	click(t, tt, "指标设置")
	if !a.indDialog || a.indTab != 0 {
		t.Fatalf("settings opened on tab %d", a.indTab)
	}
	for _, tab := range []string{"输入", "样式", "可见范围"} {
		if !tt.HasText(tab) {
			t.Fatalf("no %s tab; texts=%v", tab, tt.Texts())
		}
	}
	if _, ok := tt.Find("MA 周期"); !ok {
		t.Fatal("输入 does not show the parameters")
	}
	if _, ok := tt.Find("MA 源"); !ok {
		t.Fatal("输入 does not show the source")
	}
	if _, ok := tt.Find("线宽 1"); ok {
		t.Fatal("the 线宽 buttons show on 输入")
	}
	if tt.HasText("参与价格轴自动缩放") {
		t.Fatal("可见范围's switches show on 输入")
	}
	click(t, tt, "样式")
	if _, ok := tt.Find("线宽 1"); !ok {
		t.Fatal("样式 does not show the line width buttons")
	}
	if tt.HasText("MA 周期") {
		t.Fatal("输入's fields show on 样式")
	}
	click(t, tt, "线宽 3")
	if ma.Widths[0] != 3 {
		t.Fatalf("线宽 3 left width %v", ma.Widths[0])
	}
	if _, ok := tt.Find("显示 MA"); !ok {
		t.Fatalf("样式 does not list the MA plot; texts=%v", tt.Texts())
	}
	click(t, tt, "显示 MA")
	if !ma.plotHidden(kind, 0) {
		t.Fatal("unchecking MA on 样式 did not hide the plot")
	}
	click(t, tt, "样式")
	if !tt.HasText("参与价格轴自动缩放") {
		t.Fatal("样式 does not show the scale switch")
	}
	click(t, tt, "可见范围")
	if tt.HasText("参与价格轴自动缩放") {
		t.Fatal("可见范围 still shows the scale switch")
	}
	if _, ok := tt.Find("MA 1小时 显示"); !ok {
		t.Fatalf("可见范围 does not list the chart's interval; texts=%v", tt.Texts())
	}
	click(t, tt, "MA 1小时 显示")
	if !slices.Contains(ma.HideOn, "1h") {
		t.Fatalf("unchecking 1小时 left HideOn %v", ma.HideOn)
	}
	click(t, tt, "输入")
	if _, ok := tt.Find("MA 周期"); !ok {
		t.Fatal("back on 输入 the parameters are gone")
	}
	click(t, tt, "取消")
	if a.indDialog || ma.Widths[0] != 1 || ma.plotHidden(kind, 0) || len(ma.HideOn) != 0 {
		t.Fatalf("after 取消: %+v, plot hidden %v", *ma, ma.plotHidden(kind, 0))
	}
}

// RSI's 超买 / 超卖 levels are set in the dialog; the legend stays "RSI 14".
func TestRSILevelSettings(t *testing.T) {
	a := withIndicators("rsi")
	tt := newTester(a, true)
	rsi := &a.indicators[0]
	hoverRow(t, tt, "RSI 14")
	click(t, tt, "指标设置")
	if !a.indDialog {
		t.Fatal("指标设置 opened nothing")
	}
	r, ok := tt.Find("RSI 超买")
	if !ok {
		t.Fatal("no 超买 field")
	}
	tt.ClickAt(testPoint(r.X+30, r.Y+r.H/2))
	tt.Frame()
	press(tt, ui.Cmd, ui.KeyA)
	for _, ch := range "80" {
		tt.Type(string(ch))
		tt.Frame()
	}
	r, ok = tt.Find("RSI 超卖")
	if !ok {
		t.Fatal("no 超卖 field")
	}
	tt.ClickAt(testPoint(r.X+30, r.Y+r.H/2))
	tt.Frame()
	press(tt, ui.Cmd, ui.KeyA)
	for _, ch := range "20" {
		tt.Type(string(ch))
		tt.Frame()
	}
	click(t, tt, "确认")
	if rsi.Params[1] != 80 || rsi.Params[2] != 20 || a.indDialog {
		t.Fatalf("after 确认: %+v", *rsi)
	}
	if got := rsi.levels(kindOfMust(t, "rsi")); got[0] != 80 || got[1] != 20 {
		t.Fatalf("levels %v", got)
	}
	if _, ok := tt.Find("RSI 14"); !ok {
		t.Fatal("legend should still read RSI 14")
	}
}

// SuperTrend's legend only names the live side: 上升趋势 or 下降趋势, never
// both, and never a "—" for the inactive one.
func TestSuperTrendLegendSkipsInactive(t *testing.T) {
	a := withIndicators("supertrend")
	tt := newTester(a, true)
	ind := &a.indicators[0]
	s := a.seriesFor(ind)
	last := len(a.bars) - 1
	up, down := !math.IsNaN(s.at(0, last)), !math.IsNaN(s.at(1, last))
	if up == down {
		t.Fatalf("last bar needs one live SuperTrend side: up=%v down=%v", up, down)
	}
	tt.Frame()
	live, dead := "上升趋势", "下降趋势"
	if down {
		live, dead = "下降趋势", "上升趋势"
	}
	if !tt.HasText(live) {
		t.Fatalf("legend missing live %q; texts=%v", live, tt.Texts())
	}
	if tt.HasText(dead) {
		t.Fatalf("legend still shows inactive %q; texts=%v", dead, tt.Texts())
	}
	_ = ind
}

// The line above a pane drags up and down, the candles keeping minMainH.
func TestPaneSeparatorDrags(t *testing.T) {
	a := withIndicators("macd", "rsi")
	tt := newTester(a, true)
	h := a.boxH - timeH
	_, panes := a.layout(h)
	x, y := chartLeft(a)+300, chartTop(a)+panes[1].y
	tt.MoveTo(testPoint(x, y+1))
	tt.Frame()
	if tt.Cursor() != mygostyle.CursorResizeRow {
		t.Fatalf("on the line above RSI the cursor is %v", tt.Cursor())
	}
	before := a.view
	tt.Press(testPoint(x, y+1), 0)
	tt.MoveTo(testPoint(x, y-30))
	tt.MoveTo(testPoint(x, y-59))
	tt.Release(testPoint(x, y-59))
	tt.Frame()
	_, after := a.layout(h)
	if d := after[1].h - panes[1].h; math.Abs(float64(d-60)) > 0.5 || math.Abs(float64(after[0].h-panes[0].h+60)) > 0.5 {
		t.Fatalf("dragged 60 up: MACD %v → %v, RSI %v → %v", panes[0].h, after[0].h, panes[1].h, after[1].h)
	}
	if a.view != before || a.drag != dragNone {
		t.Fatal("dragging the line moved the chart")
	}
	y = chartTop(a) + after[0].y
	tt.Press(testPoint(x, y), 0)
	tt.MoveTo(testPoint(x, chartTop(a)+10))
	tt.Release(testPoint(x, chartTop(a)+10))
	tt.Frame()
	if a.plotH < minMainH-0.5 {
		t.Fatalf("the candles were squeezed to %v", a.plotH)
	}
	if len(a.indicators) != 2 {
		t.Fatalf("dragging the lines left %+v", a.indicators)
	}
}

// In a pane the chart drags, zooms and resets as over the candles, and the
// crosshair runs down to the time axis, labelled on the pane's axis.
func TestPaneInput(t *testing.T) {
	a := withIndicators("macd")
	tt := newTester(a, true)
	_, panes := a.layout(a.boxH - timeH)
	py := chartTop(a) + panes[0].y + panes[0].h/2
	x := chartLeft(a) + 400

	a.scale = prices{manual: true, lo: 70000, hi: 90000}
	off := a.view.offset
	tt.Press(testPoint(x, py), 0)
	tt.MoveTo(testPoint(x+40, py+30))
	tt.MoveTo(testPoint(x+80, py+30))
	tt.Release(testPoint(x+80, py+30))
	tt.Frame()
	if !near(a.view.offset, off-80/a.view.spacing) || a.scale.lo != 70000 {
		t.Fatalf("dragging the pane: offset %v, want %v; prices %+v", a.view.offset, off-80/a.view.spacing, a.scale)
	}
	spacing := a.view.spacing
	tt.Scroll(testPoint(x, py), 0, notch)
	tt.Frame()
	if near(a.view.spacing, spacing) {
		t.Fatal("the wheel over the pane did not zoom")
	}
	spacing = a.view.spacing
	tt.Scroll(testPoint(chartLeft(a)+a.plotW+30, py), 0, notch)
	tt.Frame()
	if a.view.spacing != spacing || a.scale.lo != 70000 {
		t.Fatal("the wheel over the pane's axis scaled something")
	}
	tt.Advance(time.Second)
	tt.ClickAt(testPoint(x, py))
	tt.ClickCount(testPoint(x, py), 2)
	tt.Frame()
	if a.view.offset != a.home() || a.view.spacing != defaultView().spacing {
		t.Fatalf("a double click in the pane left %+v", a.view)
	}

	tt.MoveTo(testPoint(x, py))
	tt.Frame()
	tt.Frame()
	img := tt.Image()
	timeRow := ui.Rect{X: x - 30, Y: chartBottom(a) - timeH + 2, W: 60, H: timeH - 4}
	if box := inkBox(img, timeRow); box[0] < 40 {
		t.Fatalf("no time under the crosshair in the pane: ink %v", box)
	}
	// Beside the axis's numbers, which start 8 DIPs in: the label's fill.
	c := img.RGBAAt(int(chartLeft(a)+a.plotW+5), int(py))
	if luma(mygostyle.RGBA(c.R, c.G, c.B, 1)) < luma(paletteFor(true).bg)+0.05 {
		t.Fatalf("no label on the pane's axis at the crosshair: %v", c)
	}
}

// The time axis stays under the panes, where the labels are.
func TestTimeAxisUnderThePanes(t *testing.T) {
	a := withIndicators("macd", "rsi")
	tt := newTester(a, true)
	if box := inkBox(tt.Image(), ui.Rect{X: chartLeft(a), Y: chartBottom(a) - timeH + 2, W: a.plotW, H: timeH - 4}); float32(box[0]) < a.plotW/2 {
		t.Fatalf("the time axis holds ink %v", box)
	}
}

// Fitted to the bars in sight, the prices make room for the overlays too.
func TestOverlaysWidenThePrices(t *testing.T) {
	a := withIndicators("boll")
	newTester(a, true)
	from, to := a.view.span(a.plotW, len(a.bars))
	lo, hi := priceRange(a.bars[from : to+1])
	s := a.seriesFor(&a.indicators[0])
	for i := from; i <= to; i++ {
		lo, hi = min(lo, s.at(2, i)), max(hi, s.at(1, i))
	}
	if a.shown.lo != lo || a.shown.hi != hi {
		t.Fatalf("prices %v–%v, want the bands' %v–%v", a.shown.lo, a.shown.hi, lo, hi)
	}
	a.indicators[0].Hidden = true
	newTester(a, true)
	if l, h := priceRange(a.bars[from : to+1]); a.shown.lo != l || a.shown.hi != h {
		t.Fatal("a hidden BOLL still widens the prices")
	}
}

// A tick of the newest bar works out only that bar; older ones arriving in
// front work out them all.
func TestLiveBarsUpdateTheTail(t *testing.T) {
	a := withIndicators("ema", "macd")
	tt := newTester(a, true)
	n := len(a.bars)
	last := a.bars[n-1]
	last.C *= 1.002
	a.addBars([]market.Bar{last})
	a.cell.repaintData()
	tt.Frame()
	for _, ind := range a.indicators {
		if s := a.series[ind.ID]; s.from != n-1 {
			t.Fatalf("%s began at %d after a tick, want %d", ind.Kind, s.from, n-1)
		}
	}
	older := fakeBars(n+300, a.intervalMs())[:300]
	a.bars = append(older, a.bars...)
	a.cell.repaintData()
	tt.Frame()
	for _, ind := range a.indicators {
		if s := a.series[ind.ID]; s.from != 0 || s.n != n+300 {
			t.Fatalf("%s began at %d over %d bars after older ones came", ind.Kind, s.from, s.n)
		}
	}
}

// Keys for the drawings wait while an indicator dialog is open.
func TestDialogsKeepDrawingKeys(t *testing.T) {
	a, tt := drawApp(t)
	a.indicators = withIndicators("ma").indicators
	clickTool(t, tt, "水平线")
	clickPlot(tt, a, 300, 200)
	click(t, tt, "指标")
	tt.Key(0, ui.KeyDelete)
	tt.Frame()
	if len(drawings(a)) != 1 {
		t.Fatal("Delete in the indicator list deleted the drawing")
	}
}

// A frame of 3000 bars with every kind on, the pointer moving, drawn by
// the tests' software renderer: the window's GPU is quicker.
func TestFrameWith3000Bars(t *testing.T) {
	keys := []string{"ma", "ma", "ema", "boll", "macd", "rsi", "kdj", "vol"}
	timeFrames := func(keys ...string) time.Duration {
		a := withIndicators(keys...)
		a.bars, a.view.spacing = fakeBars(3000, 3_600_000), minSpacing
		tt := newTester(a, true)
		t0 := time.Now()
		for i := range 20 {
			tt.MoveTo(testPoint(chartLeft(a)+float32(100+20*i), 300))
			tt.Frame()
		}
		return time.Since(t0) / 20
	}
	bare, all := timeFrames(), timeFrames(keys...)
	t.Logf("a frame: %v without indicators, %v with %d", bare, all, len(keys))
	if all > 250*time.Millisecond {
		t.Fatalf("a frame takes %v", all)
	}
}

func TestIndicatorShots(t *testing.T) {
	if os.Getenv("CANDLE_SHOTS") == "" {
		t.Skip("CANDLE_SHOTS names no folder")
	}
	a := withIndicators("ma", "ma", "boll", "macd", "rsi")
	tt := newTester(a, true)
	tt.MoveTo(testPoint(chartLeft(a)+500, chartBottom(a)-timeH-40))
	tt.Frame()
	tt.Frame()
	shot(t, tt, "indicators-dark")

	a = withIndicators("ema", "ema", "kdj", "vol")
	a.view.spacing = 5
	tt = newTester(a, false)
	tt.MoveTo(testPoint(chartLeft(a)+640, 300))
	tt.Frame()
	tt.Frame()
	shot(t, tt, "indicators-light")

	a = withIndicators("ma", "macd")
	tt = newTester(a, true)
	hoverRow(t, tt, "MACD 12 26 9")
	shot(t, tt, "indicators-hover-row")
	click(t, tt, "指标设置")
	shot(t, tt, "indicator-settings")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	click(t, tt, "指标")
	shot(t, tt, "indicators-dialog")

	a = withIndicators("boll", "macd")
	tt = newTester(a, false)
	hoverRow(t, tt, "BOLL 20 2")
	click(t, tt, "指标设置")
	shot(t, tt, "indicator-settings-light")
}

// The indicators dialog as TradingView's: a page for each category, a star
// that keeps a kind in 收藏 without adding it, which the dialog opens on
// once it has some, and a search over every page.
func TestIndicatorsDialogPages(t *testing.T) {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	tt := newTester(a, true)
	shown := func(short string) bool { _, ok := tt.Find(lang.F("添加 %s", short)); return ok }

	click(t, tt, "指标")
	if !shown("MA") || !shown("MACD") {
		t.Fatal("全部 does not list every kind")
	}
	click(t, tt, "均线")
	if !shown("EMA") || shown("MACD") {
		t.Fatal("均线 lists more than the moving averages")
	}
	tt.MoveTo(testPoint(400, 400)) // off the rows
	tt.Frame()
	if _, ok := tt.Find(lang.F("收藏 %s", "EMA")); ok {
		t.Fatal("a star shows on a row the pointer is not on")
	}
	r := findBounds(t, tt, lang.F("添加 %s", "EMA"))
	tt.MoveTo(testPoint(r.X+r.W/2, r.Y+r.H/2))
	tt.Frame()
	n := len(a.indicators)
	click(t, tt, lang.F("收藏 %s", "EMA"))
	if !slices.Equal(a.set.FavKinds, []string{"ema"}) || len(a.indicators) != n {
		t.Fatalf("the star: favorites %v, %d indicators from %d", a.set.FavKinds, len(a.indicators), n)
	}
	if s := loadSettings(a.file); !slices.Equal(s.FavKinds, []string{"ema"}) {
		t.Fatalf("favorites kept as %v", s.FavKinds)
	}

	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	click(t, tt, "指标")
	if !shown("EMA") || shown("MA") || shown("MACD") {
		t.Fatal("the dialog did not open on 收藏")
	}
	tt.Type("macd")
	tt.Frame()
	if !shown("MACD") {
		t.Fatal("the search keeps to 收藏")
	}
	press(tt, 0, ui.KeyEnter)
	if len(a.indicators) != n+1 || a.indicators[n].Kind != "macd" {
		t.Fatalf("Enter added %+v", a.indicators[n:])
	}

	click(t, tt, "我的脚本")
	if _, ok := tt.Find(lang.T("新建指标")); !ok || shown("MACD") {
		t.Fatal("我的脚本 has not the script buttons, or lists the built-in kinds")
	}
}

// A line's style is set in the settings, kept, and drawn: dashes leave gaps
// along the line where a solid one runs on, dots more of them. A plot drawn
// as circles has no line to style.
func TestIndicatorLineStyle(t *testing.T) {
	a, dir := customApp(t)
	write(t, filepath.Join(dir, "flat.pine"), `//@version=6
indicator("Flat")
plot(1, "Flat", color=#00ff00, linewidth=2)
plot(close, "Dots", color=#ff0000, style=plot.style_circles)
`)
	files, _ := readScripts(dir, nil)
	a.takeScripts(files, true)
	k, _ := kindOf("pine:flat")
	a.addIndicator(k)
	ind := findInd(a, "pine:flat")
	tt := newTester(a, true)
	tt.MoveTo(testPoint(1319, 819))
	tt.Frame()
	tt.Frame()
	// gaps counts the breaks in the green line across the middle of the plot.
	gaps := func() int {
		t.Helper()
		tt.Frame()
		m := a.mapper()
		_, panes := a.layout(a.boxH - timeH)
		pv := a.paneView(ind.ID)
		_, y := win(a, 0, panes[0].y+pv.shown.y(1, pv.ax))
		x0, _ := win(a, m.w*0.2, 0)
		x1, _ := win(a, m.w*0.8, 0)
		img := tt.Image()
		n, was := 0, true
		for x := int(x0); x <= int(x1); x++ {
			c := img.RGBAAt(x, int(y))
			on := c.G > 150 && c.R < 80
			if was && !on {
				n++
			}
			was = on
		}
		return n
	}
	if n := gaps(); n != 0 {
		t.Fatalf("a solid line has %d gaps", n)
	}
	a.openIndicator(ind.ID)
	tt.Frame()
	tt.Frame()
	click(t, tt, "样式")
	if _, ok := tt.Find(lang.F("%s线型", "Dots")); ok {
		t.Fatal("a plot of circles has a line style")
	}
	click(t, tt, lang.F("%s线型", "Flat"))
	click(t, tt, lang.T("虚线"))
	click(t, tt, lang.T("确认"))
	ind = findInd(a, "pine:flat")
	if !slices.Equal(ind.Styles, []int{lineDashed, lineSolid}) {
		t.Fatalf("styles %v", ind.Styles)
	}
	dashed := gaps()
	if dashed < 10 {
		t.Fatalf("a dashed line has %d gaps", dashed)
	}
	shot(t, tt, "indicator-line-dashed")
	ind.Styles[0] = lineDotted
	a.cell.repaintData()
	if dotted := gaps(); dotted <= dashed {
		t.Fatalf("dotted %d gaps, dashed %d", dotted, dashed)
	}
	ind.Styles = []int{lineSolid, 7}
	ind.fix()
	if ind.Styles != nil {
		t.Fatalf("solid or unknown styles kept: %v", ind.Styles)
	}
}

// The price axis fits the candles and the overlays, unless set to scale the
// candles alone (TradingView's "Scale price chart only"), or an overlay is
// set to keep out of it, which leaves the others in.
func TestAutoScaleLeavesOverlaysOut(t *testing.T) {
	a, dir := customApp(t)
	write(t, filepath.Join(dir, "far.pine"), `//@version=6
indicator("Far", overlay=true)
plot(close * 1.5, "Far")
`)
	write(t, filepath.Join(dir, "near.pine"), `//@version=6
indicator("Near", overlay=true)
plot(close * 1.1, "Near")
`)
	files, _ := readScripts(dir, nil)
	a.takeScripts(files, true)
	for _, key := range []string{"pine:far", "pine:near"} {
		k, _ := kindOf(key)
		a.addIndicator(k)
	}
	tt := newTester(a, true)
	tt.Frame()
	tt.Frame()
	bars, _ := a.displayBars()
	from, to := a.view.span(a.plotW, len(bars))
	_, high := priceRange(bars[from : to+1])
	top := func() float64 {
		t.Helper()
		a.cell.repaintData()
		tt.Frame()
		return a.shown.hi / high
	}
	if r := top(); r < 1.45 {
		t.Fatalf("the axis does not take in Far: top %.3f of the highest", r)
	}
	tt.RightClickAt(testPoint(chartLeft(a)+320, chartTop(a)+260))
	choose(t, tt, lang.T("仅缩放 K 线"))
	if !a.set.Chart.PriceOnly {
		t.Fatal("the menu did not set 仅缩放 K 线")
	}
	if r := top(); r > 1.05 {
		t.Fatalf("scaling the candles alone: top %.3f of the highest", r)
	}
	a.set.Chart.PriceOnly = false
	far := findInd(a, "pine:far")
	a.openIndicator(far.ID)
	tt.Frame()
	tt.Frame()
	click(t, tt, lang.T("样式"))
	click(t, tt, lang.T("参与价格轴自动缩放"))
	click(t, tt, lang.T("确认"))
	if !findInd(a, "pine:far").NoScale || findInd(a, "pine:near").NoScale {
		t.Fatal("the setting did not keep Far alone out of the scale")
	}
	if r := top(); r < 1.08 || r > 1.2 {
		t.Fatalf("Far out, Near in: top %.3f of the highest", r)
	}
}

// 可见范围 hides an indicator on the bar sizes unticked, live and after 确认;
// 取消 puts the chart and the setting back, and 恢复默认 ticks them all again.
func TestIndicatorTimeframeVisibility(t *testing.T) {
	a := withIndicators("ma")
	a.file = filepath.Join(t.TempDir(), "settings.json")
	tt := newTester(a, true)
	ma := &a.indicators[0]
	if !tt.HasText("MA 5") {
		t.Fatal("the MA legend is missing before hiding it")
	}
	a.openIndicator(ma.ID)
	tt.Frame()
	tt.Frame()
	click(t, tt, "可见范围")
	for _, want := range []string{"MA 1小时 显示", "MA 5分 显示"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("可见范围 does not list %q; texts=%v", want, tt.Texts())
		}
	}
	click(t, tt, "MA 1小时 显示")
	if !slices.Equal(ma.HideOn, []string{"1h"}) || a.indShown(ma) {
		t.Fatalf("unchecking 1小时 left HideOn %v, shown %v", ma.HideOn, a.indShown(ma))
	}
	if tt.HasExactText("MA 5") {
		t.Fatal("an indicator hidden on this interval still shows in the legend")
	}
	a.cell.interval, a.interval = "5m", "5m"
	if !a.indShown(ma) {
		t.Fatal("hiding 1小时 also hid 5分")
	}
	a.cell.interval, a.interval = "1h", "1h"
	click(t, tt, "取消")
	if len(ma.HideOn) != 0 || !a.indShown(ma) || !tt.HasExactText("MA 5") {
		t.Fatalf("after 取消: HideOn %v, shown %v, legend %v", ma.HideOn, a.indShown(ma), tt.HasText("MA 5"))
	}
	a.openIndicator(ma.ID)
	tt.Frame()
	tt.Frame()
	click(t, tt, "可见范围")
	click(t, tt, "MA 1小时 显示")
	click(t, tt, "确认")
	if !slices.Equal(ma.HideOn, []string{"1h"}) || a.indShown(ma) {
		t.Fatalf("after 确认: HideOn %v, shown %v", ma.HideOn, a.indShown(ma))
	}
	if saved := loadSettings(a.file).Charts[0].Indicators[0]; !slices.Equal(saved.HideOn, []string{"1h"}) {
		t.Fatalf("saved HideOn %v", saved.HideOn)
	}
	a.openIndicator(ma.ID)
	tt.Frame()
	tt.Frame()
	click(t, tt, "恢复默认")
	if len(ma.HideOn) != 0 || !a.indShown(ma) {
		t.Fatalf("恢复默认 left HideOn %v", ma.HideOn)
	}
	click(t, tt, "确认")
	ind := indicator{Kind: "ma", HideOn: []string{"1h", "", "1h", "4h"}}
	ind.fix()
	if !slices.Equal(ind.HideOn, []string{"1h", "4h"}) {
		t.Fatalf("fix left HideOn %v", ind.HideOn)
	}
}

// Hiding a pane indicator on the chart's interval takes its pane away, as
// TradingView's timeframe visibility does, and brings it back elsewhere.
func TestIndicatorHiddenOnIntervalCollapsesPane(t *testing.T) {
	a := withIndicators("ma", "macd")
	tt := newTester(a, true)
	if _, panes := a.layout(a.boxH - timeH); len(panes) != 1 {
		t.Fatalf("panes before hiding: %v", panes)
	}
	a.indicators[1].HideOn = []string{"1h"}
	a.cell.repaintData()
	a.cell.legendRevision.Set(a.cell.legendRevision.Peek() + 1)
	tt.Frame()
	tt.Frame()
	if _, panes := a.layout(a.boxH - timeH); len(panes) != 0 {
		t.Fatalf("panes with MACD hidden on 1h: %v", panes)
	}
	if tt.HasText("MACD 12 26 9") {
		t.Fatal("MACD legend still shows on an interval it is hidden on")
	}
	a.indicators[1].HideOn = nil
	a.cell.repaintData()
	a.cell.legendRevision.Set(a.cell.legendRevision.Peek() + 1)
	tt.Frame()
	tt.Frame()
	if _, panes := a.layout(a.boxH - timeH); len(panes) != 1 || !tt.HasText("MACD 12 26 9") {
		t.Fatalf("MACD after unhiding: panes %v, legend %v", panes, tt.HasText("MACD 12 26 9"))
	}
}

// 样式 switches each plot and the price scale labels, live, and 取消 puts
// them back.
func TestIndicatorStyleSwitches(t *testing.T) {
	a := withIndicators("ma")
	tt := newTester(a, true)
	ma := &a.indicators[0]
	kind := kindOfMust(t, "ma")
	s := a.seriesFor(ma)
	if len(a.newestTags(ma, kind, s, true)) == 0 {
		t.Fatal("MA has no last value label before hiding it")
	}
	a.openIndicator(ma.ID)
	tt.Frame()
	tt.Frame()
	click(t, tt, "样式")
	click(t, tt, "价格坐标上的标签")
	if !ma.NoLabels || len(a.newestTags(ma, kind, s, true)) != 0 {
		t.Fatalf("价格坐标上的标签 left NoLabels %v, tags %v", ma.NoLabels, a.newestTags(ma, kind, s, true))
	}
	click(t, tt, "显示 MA")
	if !ma.plotHidden(kind, 0) {
		t.Fatal("unchecking MA on 样式 did not hide the plot")
	}
	click(t, tt, "取消")
	if ma.NoLabels || ma.plotHidden(kind, 0) || len(a.newestTags(ma, kind, s, true)) == 0 {
		t.Fatalf("after 取消: NoLabels %v, plot hidden %v", ma.NoLabels, ma.plotHidden(kind, 0))
	}
}

// A script's long inputs stop short in its legend row, its buttons on the
// chart (#128); 指标输入 and 指标名称 in the settings take them and the name away,
// the buttons still there on hover.
func TestLegendLongInputsKeepButtons(t *testing.T) {
	a, _ := customApp(t)
	tt := newTester(a, true)
	var src strings.Builder
	src.WriteString("//@version=6\nindicator(\"SMC\", overlay = true)\n")
	for _, name := range "ABCDEFGH" {
		src.WriteString(`m` + string(name) + ` = input.string("实体折线 (默认)", "` + string(name) + `", options = ["实体折线 (默认)", "影线判 Sweep"])` + "\n")
	}
	src.WriteString("len = input.int(14, \"Length\")\nplot(ta.sma(close, len), \"MA\")\n")
	before := readClipboard
	readClipboard = func() string { return src.String() }
	t.Cleanup(func() { readClipboard = before })
	click(t, tt, "指标")
	click(t, tt, "我的脚本")
	click(t, tt, "从剪贴板导入")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	ind := findInd(a, "pine:SMC")
	if ind == nil {
		t.Fatal("SMC was not imported")
	}
	label := "SMC " + ind.paramText()
	edge := a.cell.chartEl.Bounds().X + a.cell.chartEl.Bounds().W - axisW
	gear := func() ui.Rect {
		t.Helper()
		hoverRow(t, tt, label)
		return findBounds(t, tt, "指标设置")
	}
	if g := gear(); g.X+g.W > edge {
		t.Fatalf("指标设置 at %+v, past the chart's edge at %v", g, edge)
	}
	full := gear().X
	shot(t, tt, "legend-long-inputs")

	legendSettings := func() {
		t.Helper()
		tt.MoveTo(testPoint(1000, 600))
		openSettings(t, tt, "图表")
		r := findBounds(t, tt, "开高低收")
		tt.Scroll(testPoint(r.X+r.W/2, r.Y), 0, 600)
		tt.Frame()
	}
	legendSettings()
	shot(t, tt, "legend-settings")
	click(t, tt, "指标输入")
	click(t, tt, "确认")
	named := gear().X
	if a.set.Chart.IndInputs || named >= full-50 {
		t.Fatalf("without 指标输入 指标设置 is at x %v, %v with them", named, full)
	}
	legendSettings()
	click(t, tt, "指标名称")
	click(t, tt, "确认")
	x := gear().X
	shot(t, tt, "legend-no-title")
	if a.set.Chart.IndTitles || x >= named {
		t.Fatalf("without 指标名称 指标设置 is at x %v, %v with it", x, named)
	}
}
