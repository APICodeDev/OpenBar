package main

import (
	"context"
	"errors"
	"fmt"
	"image/png"
	"math"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// fakeBars is a random walk of n bars ivMs apart, the newest one open now,
// the same every run.
func fakeBars(n int, ivMs int64) []market.Bar {
	r := rand.New(rand.NewPCG(1, 2))
	end := time.Unix(1_000_000, 0).UnixMilli() / ivMs * ivMs
	bars := make([]market.Bar, n)
	price := 80000.0
	for i := range bars {
		o := price
		c := o * (1 + (r.Float64()-0.5)*0.012)
		bars[i] = market.Bar{T: end - int64(n-1-i)*ivMs, O: o, C: c,
			H: max(o, c) * (1 + r.Float64()*0.004), L: min(o, c) * (1 - r.Float64()*0.004), V: 200 + r.Float64()*1800}
		price = c
	}
	return bars
}

func init() { applyTheme = func(string) {} }

type offlineRoundTripper struct{}

func (offlineRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("offline test client")
}

var offlineHTTP = &http.Client{Transport: offlineRoundTripper{}}

// testApp shows fake hourly BTC bars without touching the network.
func testApp() *application { return testAppFrom(defaultSettings()) }

// testAppFrom is testApp started on set, as from a settings file.
func testAppFrom(set settings) *application {
	a := newApplication(set, "", market.Binance{HTTP: offlineHTTP}, func(f func()) { f() })
	a.yahoo.HTTP = offlineHTTP
	a.east.HTTP = offlineHTTP
	a.tv.HTTP = offlineHTTP
	a.webhookHTTP = offlineHTTP
	a.us.fetch = func(context.Context) ([]byte, error) { return nil, errors.New("offline test") }
	a.nse.fetch = a.us.fetch
	a.spawn = func(func()) {}
	a.set.DrawTools = true // the tests draw from the column, which starts folded away
	a.open("BTCUSDT", "1h")
	a.loading, a.bars, a.atStart, a.stream = false, fakeBars(600, 3_600_000), true, live
	for i, s := range a.set.Watch {
		base, _ := strings.CutSuffix(s, "USDT")
		a.infos[s] = market.Symbol{Name: s, Base: base, Quote: "USDT", Tick: 0.0001}
		a.quotes[s] = market.Ticker{Symbol: s, Open: 1, Last: 1 + float64(i%3-1)*0.021, QuoteVolume: 1e6}
	}
	a.infos["BTCUSDT"] = market.Symbol{Name: "BTCUSDT", Base: "BTC", Quote: "USDT", Tick: 0.01}
	a.quotes["BTCUSDT"] = market.Ticker{Symbol: "BTCUSDT", Open: 79000, Last: a.bars[599].C, QuoteVolume: 2e9}
	a.all = []market.Ticker{
		{Symbol: "PEPEUSDT", Open: 0.000004, Last: 0.00000412, QuoteVolume: 5e7},
		{Symbol: "PEPEFDUSD", Open: 0.000004, Last: 0.00000411, QuoteVolume: 1e6},
		{Symbol: "BTCUSDT", Open: 79000, Last: 80000, QuoteVolume: 2e9},
	}
	a.allState = 2
	a.icons = newIcons("",
		func(context.Context) (map[string]string, error) { return map[string]string{}, nil },
		func(context.Context, string) ([]byte, error) { return nil, errors.New("offline") },
	)
	return a
}

// chartLeft is where the chart starts in a test window 1320 wide: right of
// the drawing tools.
func chartLeft(a *application) float32 { return 1320 - watchW - panelGap - axisW - a.plotW }

func testPoint(x, y float32) ui.Point { return ui.Point{X: x, Y: y} }

func clickAtWith(tt *ui.Tester, mods ui.Modifiers, x, y float32) {
	tt.HoldModifiers(mods)
	tt.ClickAt(testPoint(x, y))
	tt.HoldModifiers(0)
}

func typeKey(tt *ui.Tester, mods ui.Modifiers, key ui.Key, text string) {
	tt.KeyPress(mods, key)
	tt.Type(text)
	tt.KeyRelease(mods, key)
}

func newTester(a *application, dark bool) *ui.Tester {
	tt := ui.NewTesterWith(a.render, 1320, 820, ui.TesterOptions{Dark: dark})
	tt.SetTitleBar(ui.TitleBar{Height: tabBarHeight, Right: 138})
	tt.Frame()
	tt.Frame()
	return tt
}

// pickInterval shows the bar size labeled label, from the top bar's menu.
func pickInterval(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	click(t, tt, "切换周期")
	click(t, tt, label)
}

func click(t *testing.T, tt *ui.Tester, s string) {
	t.Helper()
	if err := tt.Click(s); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
}

// clickTool picks the drawing tool labeled label from the tools' column:
// its button when the column shows it, else from the menu of its group.
func clickTool(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if _, ok := tt.Find(label); !ok {
		for _, tl := range drawTools {
			if lang.T(tl.label) != label {
				continue
			}
			for _, g := range (&application{}).toolGroups() {
				if slices.Contains(g.tools, tl.kind) {
					click(t, tt, lang.T(g.more))
				}
			}
		}
	}
	click(t, tt, label)
}

// shot saves what the tester shows, for a person to look at, when CANDLE_SHOTS
// names a folder.
func shot(t *testing.T, tt *ui.Tester, name string) {
	dir := os.Getenv("CANDLE_SHOTS")
	if dir == "" {
		return
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

func TestDragPans(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	before := a.view.offset
	tt.Press(testPoint(500, 300), 0)
	tt.MoveTo(testPoint(560, 300))
	tt.MoveTo(testPoint(620, 300))
	tt.Release(testPoint(620, 300))
	tt.Frame()
	if want := before - 120/a.view.spacing; !near(a.view.offset, want) {
		t.Fatalf("offset %v after dragging 120 DIPs, want %v", a.view.offset, want)
	}
	if a.drag != dragNone {
		t.Fatal("still dragging after the release")
	}
}

func TestWheelZoomsAroundThePointer(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	n := len(a.bars)
	left := chartLeft(a)
	at := a.view.index(400, a.plotW, n)
	tt.Scroll(testPoint(left+400, 300), 0, notch)
	tt.Frame()
	if want := defaultView().spacing / zoomPerNotch; !near(a.view.spacing, want) {
		t.Fatalf("spacing %v after a notch down, want %v", a.view.spacing, want)
	}
	if got := a.view.index(400, a.plotW, n); !near(got, at) {
		t.Fatalf("the bar under the pointer moved from %v to %v", at, got)
	}
	spacing := a.view.spacing
	tt.Scroll(testPoint(left+a.plotW+20, 300), 0, notch)
	tt.Frame()
	if a.view.spacing != spacing {
		t.Fatal("the wheel over the price axis zoomed")
	}
}

func TestChartPinchPriceAxis(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	before, shown := a.view, a.shown
	y := a.plotH * 0.4
	tt.Pinch(testPoint(chartLeft(a)+a.plotW+30, chartTop(a)+y), 2)
	tt.Frame()
	if a.view != before || !a.scale.manual || math.Abs((a.scale.hi-a.scale.lo)/(shown.hi-shown.lo)-0.5) > 1e-6 {
		t.Fatalf("pinch on price axis: view %+v, scale %+v from %+v", a.view, a.scale, shown)
	}
	if got, want := a.scale.at(y, a.axis), shown.at(y, a.axis); math.Abs(got-want) > 1e-6*math.Abs(want) {
		t.Fatalf("price under the pointer moved from %v to %v", want, got)
	}
}

func TestLatestButton(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	if tt.HasText("回到最新") {
		t.Fatal("the button shows at the newest bar")
	}
	a.view.offset = -200
	a.cell.repaintData()
	a.publishUI()
	tt.Frame()
	tt.Frame()
	click(t, tt, "回到最新")
	if a.view.offset != defaultView().offset || a.drag != dragNone {
		t.Fatalf("offset %v drag %v after the click", a.view.offset, a.drag)
	}
}

// The price axis scales like TradingView's: the wheel and a drag on it, the
// chart then dragging the prices too, until a double click or 自动.
func TestPriceAxis(t *testing.T) {
	a := testApp()
	a.set.Chart.Buttons = "always"
	tt := newTester(a, true)
	top := chartTop(a)
	ax, y := chartLeft(a)+a.plotW+30, float32(300)
	if a.scale.manual {
		t.Fatal("the prices start out by hand")
	}
	shown := a.shown
	at := shown.at(y-top, a.axis)
	tt.Scroll(testPoint(ax, y), 0, notch)
	tt.Frame()
	rel := func(got, want float64) bool { return math.Abs(got-want) <= math.Abs(want)*1e-6 }
	if !a.scale.manual || !rel(a.scale.hi-a.scale.lo, (shown.hi-shown.lo)*zoomPerNotch) {
		t.Fatalf("after a notch down on the axis: %+v, from %+v", a.scale, shown)
	}
	if got := a.scale.at(y-top, a.axis); !rel(got, at) {
		t.Fatalf("the price under the pointer moved from %v to %v", at, got)
	}
	span := a.scale.hi - a.scale.lo
	tt.Press(testPoint(ax, 300), 0)
	tt.MoveTo(testPoint(ax, 360))
	tt.Release(testPoint(ax, 360))
	tt.Frame()
	if got := a.scale.hi - a.scale.lo; !rel(got, span*math.Exp(60.0/axisDrag)) || a.drag != dragNone {
		t.Fatalf("dragging the axis 60 DIPs down: span %v, want %v", got, span*math.Exp(60.0/axisDrag))
	}
	lo := a.scale.lo
	tt.Press(testPoint(500, 300), 0)
	tt.MoveTo(testPoint(500, 340))
	tt.Release(testPoint(500, 340))
	tt.Frame()
	if a.scale.lo <= lo {
		t.Fatal("dragging the chart down with the prices set by hand left them")
	}
	click(t, tt, "自动")
	if a.scale.manual {
		t.Fatal("自动 left the prices by hand")
	}
	click(t, tt, "自动")
	if !a.scale.manual {
		t.Fatal("自动 did not hold the prices")
	}
	a.view.offset = -40
	a.chartInput(ui.PointerEvent{Kind: ui.PointerPress, X: ax, Y: 100, Clicks: 2})
	if a.scale.manual || a.view.offset != -40 {
		t.Fatalf("a double click on the axis: manual %v, offset %v", a.scale.manual, a.view.offset)
	}
	tt.Scroll(testPoint(ax, y), 0, notch)
	tt.Frame()
	pickInterval(t, tt, "4小时")
	if a.scale.manual {
		t.Fatal("another bar size kept the prices set by hand")
	}
}

func TestIntervalAndWatchlist(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	pickInterval(t, tt, "4小时")
	if a.interval != "4h" || a.symbol != "BTCUSDT" || len(a.bars) != 0 {
		t.Fatalf("after 4小时: %s %s, %d bars", a.symbol, a.interval, len(a.bars))
	}
	click(t, tt, "ETH/USDT")
	if a.symbol != "ETHUSDT" || a.interval != "4h" {
		t.Fatalf("after ETH: %s %s", a.symbol, a.interval)
	}
	click(t, tt, "SOL/USDT")
	tt.Key(0, ui.KeyDelete)
	tt.Frame()
	if strings.Contains(strings.Join(a.set.Watch, ","), "SOLUSDT") {
		t.Fatalf("SOL clicked, then Delete: watch %v", a.set.Watch)
	}
}

// The watchlist has no search box of its own: the 🔍 on its bar opens the
// symbol search, as ⌘K does, and what is picked there shows on the chart,
// the watchlist left as it is.
func TestWatchlistSearchButton(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	if _, ok := tt.Find(searchLabel); ok {
		t.Fatal("a search box over the watchlist")
	}
	watch := slices.Clone(a.set.Watch)
	click(t, tt, "打开品种搜索")
	if !a.symSearch {
		t.Fatal("the 🔍 did not open the symbol search")
	}
	tt.Type("pepe")
	tt.Frame()
	tt.Frame()
	shot(t, tt, "search")
	press(tt, 0, ui.KeyEnter)
	if a.symSearch || a.symbol != "PEPEUSDT" || !slices.Equal(a.set.Watch, watch) || a.query != "" {
		t.Fatalf("after picking PEPE: search open %v, showing %s, watch %v, query %q", a.symSearch, a.symbol, a.set.Watch, a.query)
	}
}

func TestShots(t *testing.T) {
	if os.Getenv("CANDLE_SHOTS") == "" {
		t.Skip("CANDLE_SHOTS names no folder")
	}
	for _, dark := range []bool{true, false} {
		name := map[bool]string{true: "dark", false: "light"}[dark]
		a := testApp()
		tt := newTester(a, dark)
		shot(t, tt, name)
		tt.MoveTo(testPoint(640, 420))
		tt.Frame()
		tt.Frame()
		shot(t, tt, name+"-hover")
	}
	a := testApp()
	a.view.spacing = 2.5
	tt := newTester(a, true)
	shot(t, tt, "dark-zoomed-out")
}

// The chart's menu keeps to the chart; the tools live in the top bar's
// 工具 and keep their shortcuts.
func TestChartMenuLeavesToolsToTheTopBar(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	tt.RightClickAt(testPoint(chartLeft(a)+300, 300))
	menu := tt.Menu()
	for _, gone := range []string{"盘口深度", "技术扫描器…", "策略回测报告…", "交易笔记…"} {
		if slices.Contains(menu, gone) {
			t.Errorf("chart menu still has %q: %v", gone, menu)
		}
	}
	for _, kept := range []string{"重置图表", "对比品种…", "撤销画线", "对象树…", "导出 CSV 数据…", "设置…"} {
		if !slices.Contains(menu, kept) {
			t.Errorf("chart menu lost %q: %v", kept, menu)
		}
	}
	tt.CloseMenu()

	click(t, tt, "工具")
	for _, want := range []string{"盘口深度", "技术扫描器", "策略回测", "交易笔记", "Alt+D", "Alt+S", "Alt+B", "Alt+N"} {
		if !tt.HasText(want) {
			t.Errorf("Tools popover missing %q: %v", want, tt.Texts())
		}
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	press(tt, ui.Alt, ui.KeyD)
	if !a.set.OrderBook {
		t.Error("Alt+D did not open the order book")
	}
	for _, s := range []struct {
		key   ui.Key
		open  func() bool
		close string
	}{
		{ui.KeyS, func() bool { return a.scr.Open }, "关闭扫描器"},
		{ui.KeyB, func() bool { return a.stratOpen }, "关闭策略回测"},
		{ui.KeyN, func() bool { return a.notesOpen }, "关闭笔记"},
	} {
		press(tt, ui.Alt, s.key)
		if !s.open() {
			t.Errorf("Alt+%v did not open its tool", s.key)
			continue
		}
		click(t, tt, s.close)
	}
}

// A dialog's header drags it about, within the window, the chart behind
// it staying put; it opens centered again.
func TestDialogHeaderDragsTheDialog(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	open := func() ui.Rect {
		a.openNotes()
		tt.Frame()
		tt.Frame()
		return findBounds(t, tt, "交易笔记")
	}
	within := func(v, want float32) bool { return math.Abs(float64(v-want)) < 0.5 }
	drag := func(dx, dy float32) ui.Rect {
		r := findBounds(t, tt, "交易笔记")
		x, y := r.X+r.W/2, r.Y+28 // the header, beside its title
		tt.Press(testPoint(x, y), 0)
		tt.MoveTo(testPoint(x+dx/2, y+dy/2))
		tt.MoveTo(testPoint(x+dx, y+dy))
		tt.Release(testPoint(x+dx, y+dy))
		tt.Frame()
		tt.Frame()
		return findBounds(t, tt, "交易笔记")
	}
	start := open()
	offset := a.view.offset
	if moved := drag(-150, 60); !within(moved.X-start.X, -150) || !within(moved.Y-start.Y, 60) {
		t.Fatalf("dialog at %v after dragging (-150, 60) from %v", moved, start)
	}
	if a.view.offset != offset || !a.notesOpen {
		t.Fatalf("dragging the dialog panned the chart or closed it: offset %v→%v open %v", offset, a.view.offset, a.notesOpen)
	}
	click(t, tt, "关闭笔记") // its buttons go with it
	if a.notesOpen {
		t.Fatal("the moved dialog's close button did not close it")
	}

	if again := open(); again != start {
		t.Fatalf("reopened at %v, want centered at %v", again, start)
	}
	if r := drag(-2000, -2000); r.X != 0 || r.Y != 0 || r.W == 0 {
		t.Fatalf("dragged past the top left to %v, want held at the window's corner", r)
	}
	if r := drag(4000, 4000); !within(r.X+r.W, 1320) || !within(r.Y+r.H, 820) {
		t.Fatalf("dragged past the bottom right to %v, want held in the 1320×820 window", r)
	}
}

// A mouse wheel's notch eases the zoom in around the pointer over a few
// frames, the bar under it staying there, a synced chart following each
// step, and stops there with no frame after; two notches take it twice as
// far. A touchpad zooms at once.
func TestWheelGlides(t *testing.T) {
	a := layoutApp("2h", [2]string{"BTCUSDT", "1h"})
	a.set.Sync.Time = true
	tt := newTester(a, true)
	one, two := a.cells[0], a.cells[1]
	x, y := one.bounds.X+one.plotW*0.4, one.bounds.Y+200
	n := len(one.bars)
	s0, at := one.view.spacing, one.view.index(x-one.bounds.X, one.plotW, n)
	tt.Wheel(testPoint(x, y), 0, -notch, false, 0)
	tt.Frame()
	if one.view.spacing <= s0 || one.view.spacing >= s0*zoomPerNotch || !one.glide.moving() {
		t.Fatalf("a notch jumped to %.3f at once", one.view.spacing)
	}
	settle := func(grow bool) (steps int) {
		t.Helper()
		prev := one.view.spacing
		for one.glide.moving() {
			if steps++; steps > 40 {
				t.Fatal("the glide never stops")
			}
			tt.Advance(17 * time.Millisecond)
			s := one.view.spacing
			if grow && s < prev || !grow && s > prev {
				t.Fatalf("step %d went back: %.4f after %.4f", steps, s, prev)
			}
			if two.view != one.view {
				t.Fatalf("step %d: the synced chart at %+v, this one %+v", steps, two.view, one.view)
			}
			prev = s
		}
		return steps
	}
	steps := settle(true)
	if want := s0 * zoomPerNotch; steps < 4 || math.Abs(float64(one.view.spacing-want)) > 1e-3*float64(want) {
		t.Fatalf("after %d steps at %.4f, want %.4f", steps, one.view.spacing, want)
	}
	if d := one.view.index(x-one.bounds.X, one.plotW, n) - at; math.Abs(float64(d)) > 1e-2 {
		t.Fatalf("the bar under the pointer moved by %.4f bars", d)
	}
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatal("frames go on at rest")
	}

	s1 := one.view.spacing
	tt.Wheel(testPoint(x, y), 0, notch, false, 0)
	tt.Wheel(testPoint(x, y), 0, notch, false, 0)
	tt.Frame()
	settle(false)
	if want := s1 / zoomPerNotch / zoomPerNotch; math.Abs(float64(one.view.spacing-want)) > 1e-3*float64(want) {
		t.Fatalf("two notches out: %.4f, want %.4f", one.view.spacing, want)
	}

	s2 := one.view.spacing
	tt.Scroll(testPoint(x, y), 0, -notch)
	tt.Frame()
	if want := s2 * zoomPerNotch; one.glide.moving() || math.Abs(float64(one.view.spacing-want)) > 1e-3*float64(want) {
		t.Fatalf("a touchpad zoomed to %.4f, want %.4f at once", one.view.spacing, want)
	}
}

func TestChartPinch(t *testing.T) {
	a := layoutApp("2h", [2]string{"BTCUSDT", "1h"})
	a.set.Sync.Time = false
	tt := newTester(a, true)
	one, two := a.cells[0], a.cells[1]
	x, n := two.plotW*0.3, len(two.bars)
	at := two.view.index(x, two.plotW, n)
	pinch := func(scale float32) {
		t.Helper()
		want := two.view.spacing * scale
		tt.Pinch(testPoint(two.bounds.X+x, two.bounds.Y+200), scale)
		tt.Frame()
		if two.glide.moving() || !near(two.view.spacing, want) {
			t.Errorf("pinch by %g: spacing %g, want %g at once without glide", scale, two.view.spacing, want)
		}
		if got := two.view.index(x, two.plotW, n); !near(got, at) {
			t.Errorf("pinch by %g: bar under fingers moved from %g to %g", scale, at, got)
		}
	}
	before := one.view
	pinch(1.5)
	if one.view != before {
		t.Errorf("time sync off: first chart moved from %+v to %+v", before, one.view)
	}
	a.set.Sync.Time = true
	pinch(0.8)
	if one.view != two.view {
		t.Errorf("time sync on: first chart at %+v, want %+v", one.view, two.view)
	}
}

// A glide stops where it is when the chart is taken in hand, when another
// interval shows, or when its view moves under it.
func TestWheelGlideStops(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	x, y := chartLeft(a)+a.plotW*0.5, chartTop(a)+200
	start := func() {
		t.Helper()
		tt.Wheel(testPoint(x, y), 0, -notch, false, 0)
		tt.Frame()
		tt.Advance(17 * time.Millisecond)
		if !a.glide.moving() {
			t.Fatal("no glide")
		}
	}
	held := func(what string) {
		t.Helper()
		v := a.view
		tt.Advance(300 * time.Millisecond)
		if a.glide.moving() || a.view != v {
			t.Fatalf("%s: glide %+v, view %+v after %+v", what, a.glide, a.view, v)
		}
	}
	start()
	tt.Press(testPoint(x, y), 0)
	tt.Frame()
	held("pressed")
	tt.MoveTo(testPoint(x-40, y))
	tt.Release(testPoint(x-40, y))
	tt.Frame()

	start()
	a.view.pan(25) // as the sync or a reset moves it
	held("moved")

	start()
	tt.Pinch(testPoint(x, y), 1.1)
	held("pinched")

	start()
	pickInterval(t, tt, "4小时")
	if a.glide.moving() {
		t.Fatal("another interval kept the glide")
	}
}

// zoomBarAt is where the bottom controls of the chart in r are, for the
// pointer to rest on.
func zoomBarAt(a *application, r ui.Rect) (x, y float32) {
	return r.X + a.plotW/2, r.Y + a.boxH - zoomBarB - zoomChip/2
}

// The chart's bottom buttons: zoom either way, scroll a
// bar either way, and back to the newest at the default zoom. They show
// while the pointer is on them or the ring around them, and not elsewhere.
func TestZoomBar(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	if _, ok := tt.Find("放大图表"); ok {
		t.Fatal("the chart's buttons show with the pointer off it")
	}
	tt.MoveTo(testPoint(chartLeft(a)+300, 300))
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find("放大图表"); ok {
		t.Fatal("the chart's buttons show with the pointer elsewhere on the chart")
	}
	tt.MoveTo(testPoint(zoomBarAt(a, a.bounds)))
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find("放大图表"); !ok {
		t.Fatal("the chart's buttons hide with the pointer on them")
	}
	// A little around them still counts: the pointer comes at them from
	// above, over the chart.
	x, y := zoomBarAt(a, a.bounds)
	tt.MoveTo(testPoint(x, y-zoomChip/2-8))
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find("放大图表"); !ok {
		t.Fatal("the chart's buttons hide with the pointer just above them")
	}
	tt.MoveTo(testPoint(x, y-zoomChip/2-40))
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find("放大图表"); ok {
		t.Fatal("the chart's buttons show with the pointer well above them")
	}
	tt.MoveTo(testPoint(zoomBarAt(a, a.bounds)))
	tt.Frame()
	tt.Frame()
	press := func(label string) {
		t.Helper()
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("no %s on the hovered chart", label)
		}
		tt.ClickAt(testPoint(r.X+r.W/2, r.Y+r.H/2))
		tt.Frame()
		tt.Frame()
		if a.drag != dragNone {
			t.Fatalf("still dragging after %s", label)
		}
	}
	press("放大图表")
	if want := defaultView().spacing * zoomPerNotch; !near(a.view.spacing, want) {
		t.Fatalf("spacing %v after 放大图表, want %v", a.view.spacing, want)
	}
	press("缩小图表")
	if !near(a.view.spacing, defaultView().spacing) {
		t.Fatalf("spacing %v after 缩小图表, want the default %v", a.view.spacing, defaultView().spacing)
	}
	before := a.view.offset
	press("向左滚动")
	if want := before - 1; !near(a.view.offset, want) { // a bar back
		t.Fatalf("offset %v after 向左滚动, want %v", a.view.offset, want)
	}
	before = a.view.offset
	press("向右滚动")
	if want := before + 1; !near(a.view.offset, want) {
		t.Fatalf("offset %v after 向右滚动, want %v", a.view.offset, want)
	}
	a.scale.manual = true
	press("重置图表")
	if a.view.spacing != defaultView().spacing || a.view.offset != defaultView().offset || a.scale.manual {
		t.Fatalf("after 重置图表: %+v, prices by hand %v", a.view, a.scale.manual)
	}
}

// The buttons of one chart of several act on that one, which a press on
// them makes the chart the toolbar acts on.
func TestZoomBarOnOneOfTwoCharts(t *testing.T) {
	a := layoutApp("2h", [2]string{"ETHUSDT", "1h"})
	tt := newTester(a, true)
	a.setActive(1)
	tt.MoveTo(testPoint(zoomBarAt(a, a.cells[0].bounds)))
	tt.Frame()
	tt.Frame()
	b, ok := tt.Find("放大图表")
	if !ok {
		t.Fatal("no 放大图表 on the hovered chart")
	}
	tt.ClickAt(testPoint(b.X+b.W/2, b.Y+b.H/2))
	tt.Frame()
	tt.Frame()
	if a.active != 0 || a.cell != a.cells[0] {
		t.Fatalf("active %d after a press on the first chart's buttons", a.active)
	}
	if got := a.cells[0].view.spacing; !near(got, defaultView().spacing*zoomPerNotch) {
		t.Fatalf("the first chart's spacing %v after its 放大图表", got)
	}
}

// With the edges locked, a drag either way stops at the first and last bars,
// and zooming out stops once every bar is in sight; a market with too few
// bars to fill the chart keeps its first bar at the left edge. Unlocked, a
// drag still goes past them.
func TestLockedEdges(t *testing.T) {
	drag := func(tt *ui.Tester, a *application, dx float32) {
		x := chartLeft(a) + 400
		tt.Press(testPoint(x, 300), 0)
		for i := 1; i <= 10; i++ {
			tt.MoveTo(testPoint(x+dx*float32(i)/10, 300))
		}
		tt.Release(testPoint(x+dx, 300))
		tt.Frame()
	}
	// shown is the view as the chart draws it.
	shown := func(a *application) view {
		v := a.view
		a.clampView(&v, a.plotW, len(a.bars))
		return v
	}
	// leftGap is the empty room left of the oldest bar, in DIPs.
	leftGap := func(a *application) float32 {
		v := shown(a)
		return v.x(0, a.plotW, len(a.bars)) - v.spacing/2
	}

	a := testApp()
	tt := newTester(a, true)
	drag(tt, a, 8000) // past the first bar
	if leftGap(a) <= 0 {
		t.Fatalf("unlocked, a drag stopped at the first bar: gap %v", leftGap(a))
	}

	a = testApp()
	a.set.Chart.LockEdges = true
	tt = newTester(a, true)
	drag(tt, a, -3000) // far into the future
	if shown(a).offset > a.home()+1e-3 {
		t.Fatalf("the newest bar went %v bars from the right edge, past the %v kept", shown(a).offset, a.home())
	}
	drag(tt, a, 8000)
	if g := leftGap(a); g > 0.01 {
		t.Fatalf("%v DIPs left empty before the first bar", g)
	}
	tt.MoveTo(testPoint(zoomBarAt(a, a.bounds)))
	tt.Frame()
	tt.Frame()
	for range 40 {
		r, ok := tt.Find("缩小图表")
		if !ok {
			t.Fatal("no 缩小图表")
		}
		tt.ClickAt(testPoint(r.X+r.W/2, r.Y+r.H/2))
		tt.Frame()
	}
	if want := a.plotW / (float32(len(a.bars)) + a.home()); !near(a.view.spacing, want) || leftGap(a) > 0.01 || shown(a).offset > a.home()+1e-3 {
		t.Fatalf("zoomed out to spacing %v (all bars at %v), gap %v, offset %v", shown(a).spacing, want, leftGap(a), shown(a).offset)
	}

	// Just listed: 30 bars stay their default width from the left edge.
	a = testApp()
	a.set.Chart.LockEdges = true
	a.bars = a.bars[len(a.bars)-30:]
	tt = newTester(a, true)
	drag(tt, a, 2000)
	drag(tt, a, -2000)
	if g := leftGap(a); g > 0.01 || g < -0.01 || shown(a).spacing < defaultView().spacing-1e-3 {
		t.Fatalf("30 bars: gap %v left of the first, spacing %v", g, shown(a).spacing)
	}
}

func TestChartPointerRetainedBudget(t *testing.T) {
	a := testApp()
	mounts := 0
	tt := ui.NewTesterWith(func() { mounts++; a.render() }, 1320, 820, ui.TesterOptions{Dark: true})
	tt.SetTitleBar(ui.TitleBar{Height: tabBarHeight, Right: 138})
	tt.Frame()
	tt.Frame()
	cl := a.activeCell()
	r := cl.chartEl.Bounds()
	at := ui.Point{X: r.X + r.W*.3, Y: r.Y + r.H*.45}
	tt.MoveTo(at)
	tt.Frame()
	bar := cl.hoveredBar.Peek()
	before := tt.Stats()
	for i := 0; i < 30; i++ {
		at.X += 3
		at.Y++
		tt.MoveTo(at)
		tt.Frame()
	}
	after := tt.Stats()
	if mounts != 1 {
		t.Errorf("window view ran %d times, want 1", mounts)
	}
	t.Logf("chart pointer before %+v, after %+v", before, after)
	if bar == cl.hoveredBar.Peek() || after.Painted == before.Painted {
		t.Errorf("pointer did not cross and paint a bar: %d → %d", bar, cl.hoveredBar.Peek())
	}
	if after.Made != before.Made || after.Measured != before.Measured {
		t.Errorf("pointer made %d nodes, measured %d", after.Made-before.Made, after.Measured-before.Measured)
	}
	if u, w, e := tt.Untracked(), tt.OwnedWrites(), tt.StaticEffects(); len(u)+len(w)+len(e) > 0 {
		t.Errorf("untracked %v; owned writes %v; static effects %v", u, w, e)
	}
}

// An exchange's throttle reads out on the chart as OpenBar resting, in the
// language shown, however the feed wrapped it (#82).
func TestThrottleReadsOut(t *testing.T) {
	err := fmt.Errorf("bybit klines: %w", &market.StatusError{Code: 429, Text: "10006 Too many visits!"})
	if got, want := errText(err), lang.T(market.ErrThrottled.Error()); got != want {
		t.Fatalf("errText = %q, want %q", got, want)
	}
	if got := errText(&market.StatusError{Code: 404, Text: "404 Not Found"}); got != "404 Not Found" {
		t.Fatalf("a 404 reads %q", got)
	}
}
