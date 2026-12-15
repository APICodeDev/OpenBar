package main

import (
	"image"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
)

func center(r ui.Rect) (float32, float32) { return r.X + r.W/2, r.Y + r.H/2 }

// hover rests the pointer on what label names.
func hover(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	r, ok := tt.Find(label)
	if !ok {
		t.Fatalf("no %q", label)
	}
	tt.MoveTo(testPoint(center(r)))
	for range 5 {
		tt.Frame()
	}
}

// A tool's star shows while the pointer is on it, and puts it on the bar, in
// the column's order; again, takes it off.
func TestStarATool(t *testing.T) {
	a := testApp()
	a.set.FavTools = []string{"trend", "fib"}
	tt := newTester(a, true)
	tool, _ := tt.Find("平行通道")
	corner := ui.Rect{X: tool.X + tool.W - 6, Y: tool.Y, W: 10, H: 11} // where the star goes: past the icon, below the group above's corner
	if box := inkBox(tt.Image(), corner); box[0] > 3 || box[1] > 3 {   // the button's own edge, at most
		t.Fatalf("a star shows before the pointer is on the tool: %v", box)
	}
	hover(t, tt, "平行通道")
	if box := inkBox(tt.Image(), corner); box[0] < 7 || box[1] < 7 {
		t.Fatalf("no star with the pointer on the tool: %v", box)
	}
	click(t, tt, "加入常用工具栏 平行通道")
	if want := []string{"trend", "channel", "fib"}; !slices.Equal(a.set.FavTools, want) {
		t.Fatalf("favorites %v, want %v", a.set.FavTools, want)
	}
	if _, ok := tt.Find("常用 平行通道"); !ok {
		t.Fatal("not on the bar")
	}
	hover(t, tt, "平行通道")
	click(t, tt, "从常用工具栏移除 平行通道")
	if want := []string{"trend", "fib"}; !slices.Equal(a.set.FavTools, want) {
		t.Fatalf("favorites %v, want %v", a.set.FavTools, want)
	}
}

// A tool on the bar is taken up as from the column, and draws.
func TestDrawFromTheBar(t *testing.T) {
	a, tt := drawApp(t)
	click(t, tt, "常用 水平线")
	if a.tool != "hline" {
		t.Fatalf("tool %q", a.tool)
	}
	clickPlot(tt, a, 300, 300)
	if ds := drawings(a); len(ds) != 1 || ds[0].Kind != "hline" {
		t.Fatalf("drew %+v", ds)
	}
	if _, ok := tt.Find("常用工具栏"); !ok {
		t.Fatal("the bar went")
	}
}

// The bar goes where its grip is dragged, no further than the chart's
// edges, and stays there; the switch in the column hides it.
func TestMoveTheBar(t *testing.T) {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	tt := newTester(a, true)
	before := a.set.FavX
	g, ok := tt.Find("拖动常用工具栏")
	if !ok {
		t.Fatal("no grip")
	}
	x0, y0 := center(g)
	tt.MoveTo(testPoint(x0, y0))
	tt.Frame()
	tt.Press(testPoint(x0, y0), 0)
	tt.Frame()
	for s := float32(1); s <= 10; s++ {
		tt.MoveTo(testPoint(x0-30*s, y0+25*s))
		tt.Frame()
	}
	tt.Release(testPoint(x0-300, y0+250))
	tt.Frame()
	tt.Frame()
	g2, _ := tt.Find("拖动常用工具栏")
	if dx, dy := g2.X-g.X, g2.Y-g.Y; abs32(dx+300) > 2 || abs32(dy-250) > 2 {
		t.Fatalf("the grip moved by %v, %v, want -300, 250", dx, dy)
	}
	if a.set.FavX >= before || a.set.FavY <= 0.01 {
		t.Fatalf("kept at %v, %v", a.set.FavX, a.set.FavY)
	}
	if s := loadSettings(a.file); s.FavX != a.set.FavX || s.FavY != a.set.FavY {
		t.Fatalf("saved at %v, %v; it is at %v, %v", s.FavX, s.FavY, a.set.FavX, a.set.FavY)
	}
	// Far past the chart's corner: it stops at it.
	x0, y0 = center(g2)
	tt.Press(testPoint(x0, y0), 0)
	tt.Frame()
	for s := float32(1); s <= 10; s++ {
		tt.MoveTo(testPoint(x0+300*s, y0+300*s))
		tt.Frame()
	}
	tt.Release(testPoint(x0+3000, y0+3000))
	tt.Frame()
	if a.set.FavX != 1 || a.set.FavY != 1 {
		t.Fatalf("past the corner: %v, %v", a.set.FavX, a.set.FavY)
	}
	bar, _ := tt.Find("常用工具栏")
	if bar.X+bar.W > chartLeft(a)+a.plotW+1 || bar.Y+bar.H > chartBottom(a)-timeH+1 {
		t.Fatalf("the bar %+v is off the chart", bar)
	}
	click(t, tt, "常用工具栏")
	if a.set.FavBar {
		t.Fatal("the switch did not hide it")
	}
	tt.Frame()
	if _, ok := tt.Find("拖动常用工具栏"); ok {
		t.Fatal("hidden, it shows")
	}
}

// Settings from before the bar get the default favorites; an emptied list
// stays empty; tools OpenBar does not have are dropped.
func TestFavoritesInTheSettings(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "settings.json")
	os.WriteFile(file, []byte(`{"Symbol":"ETHUSDT"}`), 0o644)
	if s := loadSettings(file); !s.FavBar || len(s.FavTools) != 6 || s.FavX != 1 {
		t.Fatalf("old settings: %v %v %v", s.FavBar, s.FavTools, s.FavX)
	}
	os.WriteFile(file, []byte(`{"FavTools":[],"FavBar":false}`), 0o644)
	if s := loadSettings(file); s.FavBar || len(s.FavTools) != 0 {
		t.Fatalf("emptied: %v %v", s.FavBar, s.FavTools)
	}
	os.WriteFile(file, []byte(`{"FavTools":["trend","nope","trend","fib"],"FavX":7,"FavY":-1}`), 0o644)
	if s := loadSettings(file); !slices.Equal(s.FavTools, []string{"trend", "fib"}) || s.FavX != 1 || s.FavY != 0 {
		t.Fatalf("damaged: %v %v %v", s.FavTools, s.FavX, s.FavY)
	}
}

// Opening the Order Book narrows the chart; the default top-right favorites bar
// steps below the legend instead of covering it, and returns when closed.
func TestFavBarAvoidsLegendWhenNarrow(t *testing.T) {
	a := readmeApp("ma", "ema")
	a.set.DrawTools = false
	tt := newTester(a, true)
	wideBar, ok := tt.Find("常用工具栏")
	if !ok {
		t.Fatal("missing favorites bar")
	}
	origFavY := a.set.FavY

	a.toggleOrderBook()
	tt.Frame()
	tt.Frame()
	narrowBar, ok := tt.Find("常用工具栏")
	if !ok {
		t.Fatal("missing favorites bar with order book open")
	}
	leg := a.legendBox
	legWin := ui.Rect{X: a.bounds.X + leg.X, Y: a.bounds.Y + leg.Y, W: leg.W, H: leg.H}
	if meets(narrowBar, legWin) {
		t.Fatalf("favorites bar %+v overlaps legend %+v when Order Book is open", narrowBar, legWin)
	}
	if a.set.FavY != origFavY {
		t.Fatalf("FavY mutated from %v to %v", origFavY, a.set.FavY)
	}

	a.toggleOrderBook()
	tt.Frame()
	tt.Frame()
	restoredBar, _ := tt.Find("常用工具栏")
	if abs32(restoredBar.Y-wideBar.Y) > 1 {
		t.Fatalf("bar did not return to original Y after closing Order Book: got %v want %v", restoredBar.Y, wideBar.Y)
	}
}

// Hidden layout cells with stale legend bounds must not shift the favorites bar
// when the Order Book is open on a single-pane chart.
func TestFavBarIgnoresHiddenCellLegend(t *testing.T) {
	a := testApp()
	a.set.FavX, a.set.FavY = 1, 0
	a.set.OrderBook = true
	a.area = ui.Rect{X: 0, Y: 0, W: 900, H: 600}
	a.cells[0].bounds = ui.Rect{X: 0, Y: 0, W: 900, H: 600}
	a.cells[0].legendBox = ui.Rect{X: 12, Y: 8, W: 220, H: 44} // far left, does not overlap top-right favBar
	hidden := newCell(a.cells[0].saved(), a.set.Chart)
	hidden.bounds = ui.Rect{X: 450, Y: 0, W: 450, H: 600}
	hidden.legendBox = ui.Rect{X: 12, Y: 8, W: 400, H: 90} // stale legend from a previous 2-pane layout
	a.cells = append(a.cells, hidden)
	a.set.Layout = "" // single-pane: hidden cell is not shown

	_, y := a.favAt()
	if y > 1 {
		t.Fatalf("stale hidden cell legend shifted favBar Y to %v, want 0", y)
	}
}

// The paper trading and the replay bars dock over the bottom pane; dragged
// by their grips, they leave it, stay on the chart however far they are
// pulled, and are where they were dropped after a restart.
func TestMoveTheTradingBars(t *testing.T) {
	for _, tc := range []struct{ grip, bar string }{
		{"拖动模拟交易工具栏", "模拟交易"},
		{"拖动回放控制栏", "回放控制"},
	} {
		a := testApp()
		a.file = filepath.Join(t.TempDir(), "settings.json")
		tt := newTester(a, true)
		if tc.bar == "模拟交易" {
			a.set.Paper.On = true
			a.publishUI()
		} else {
			click(t, tt, "回放")
			tt.ClickAt(testPoint(barX(a, len(a.bars)-60), chartTop(a)+200))
		}
		tt.Frame()
		bar, ok := tt.Find(tc.bar)
		if !ok {
			t.Fatalf("no %s bar", tc.bar)
		}
		if got := bar.Y + bar.H; abs32(got-(chartBottom(a)-timeH-12)) > 1 {
			t.Fatalf("%s docks with its bottom at %v, want %v", tc.bar, got, chartBottom(a)-timeH-12)
		}
		drag := func(dx, dy float32) {
			g, ok := tt.Find(tc.grip)
			if !ok {
				t.Fatalf("no %q", tc.grip)
			}
			x0, y0 := center(g)
			tt.MoveTo(testPoint(x0, y0))
			tt.Frame()
			tt.Press(testPoint(x0, y0), 0)
			tt.Frame()
			for s := float32(1); s <= 10; s++ {
				tt.MoveTo(testPoint(x0+dx*s/10, y0+dy*s/10))
				tt.Frame()
			}
			tt.Release(testPoint(x0+dx, y0+dy))
			tt.Frame()
			tt.Frame()
		}
		drag(-20, -250)
		moved, _ := tt.Find(tc.bar)
		if dx, dy := moved.X-bar.X, moved.Y-bar.Y; abs32(dx+20) > 2 || abs32(dy+250) > 2 {
			t.Fatalf("%s moved by %v, %v, want -20, -250", tc.bar, dx, dy)
		}
		s := loadSettings(a.file)
		x, y := s.PaperBarX, s.PaperBarY
		if tc.bar == "回放控制" {
			x, y = s.ReplayBarX, s.ReplayBarY
		}
		if x >= 0.5 || y >= 1 || y <= 0 {
			t.Fatalf("%s saved at %v, %v", tc.bar, x, y)
		}
		drag(-3000, -3000)
		corner, _ := tt.Find(tc.bar)
		if abs32(corner.X-chartLeft(a)) > 1 || abs32(corner.Y-chartTop(a)) > 1 {
			t.Fatalf("%s pulled past the corner is at %v, %v, want %v, %v", tc.bar, corner.X, corner.Y, chartLeft(a), chartTop(a))
		}
	}
}

// The grip's menu pins the bar to the top bar: its tools sit there, still
// draw, and stay there after a restart; a tool's menu floats it back.
func TestPinTheBarToTheTopBar(t *testing.T) {
	a, tt := drawApp(t)
	a.file = filepath.Join(t.TempDir(), "settings.json")
	grip, ok := tt.Find("拖动常用工具栏")
	if !ok {
		t.Fatal("no grip")
	}
	tt.RightClickAt(testPoint(center(grip)))
	if err := tt.ChooseMenuItem("固定到顶栏"); err != nil {
		t.Fatalf("%v; menu %v", err, tt.Menu())
	}
	tt.Frame()
	tt.Frame()
	shot(t, tt, "favbar-top")
	if _, ok := tt.Find("拖动常用工具栏"); ok || a.favRect() != (ui.Rect{}) {
		t.Fatal("the bar still floats over the chart")
	}
	tool, ok := tt.Find("常用 水平线")
	if !ok || tool.Y+tool.H > titleBarHeight*2 {
		t.Fatalf("常用 水平线 at %+v, %v: not in the top bar", tool, ok)
	}
	if !loadSettings(a.file).FavTop {
		t.Fatal("not saved")
	}
	click(t, tt, "常用 水平线")
	clickPlot(tt, a, 300, 300)
	if ds := drawings(a); len(ds) != 1 || ds[0].Kind != "hline" {
		t.Fatalf("drew %+v", ds)
	}

	tool, _ = tt.Find("常用 矩形")
	tt.RightClickAt(testPoint(center(tool)))
	if err := tt.ChooseMenuItem("改为浮在图表上"); err != nil {
		t.Fatalf("%v; menu %v", err, tt.Menu())
	}
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find("拖动常用工具栏"); !ok || a.set.FavTop {
		t.Fatal("the bar did not float back")
	}
}

// The ruler is starred like a drawing tool (#69), and on the bar it measures;
// the settings keep it there.
func TestStarTheRuler(t *testing.T) {
	a, tt := drawApp(t)
	hover(t, tt, "测量")
	click(t, tt, "加入常用工具栏 测量")
	click(t, tt, "常用 测量")
	if a.tool != "measure" {
		t.Fatalf("tool %q", a.tool)
	}
	clickPlot(tt, a, 300, 300)
	clickPlot(tt, a, 500, 200)
	if ds := drawings(a); len(ds) != 0 {
		t.Fatalf("the ruler drew %+v", ds)
	}
	file := filepath.Join(t.TempDir(), "settings.json")
	os.WriteFile(file, []byte(`{"FavTools":["trend","measure"]}`), 0o644)
	if s := loadSettings(file); !slices.Equal(s.FavTools, []string{"trend", "measure"}) {
		t.Fatalf("loaded %v", s.FavTools)
	}
}

// The floating bar draws a tool's icon as the tools' column does: as large,
// and as fine.
func TestFavBarIconsMatchTheToolColumn(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	img := tt.Image()
	ink := func(label string) (w, h, n int) {
		t.Helper()
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("no %q", label)
		}
		box := image.Rect(int(r.X+1), int(r.Y+1), int(r.X+r.W-1), int(r.Y+r.H-1))
		bg := img.RGBAAt(box.Min.X, box.Min.Y)
		ink := image.Rectangle{}
		for y := box.Min.Y; y < box.Max.Y; y++ {
			for x := box.Min.X; x < box.Max.X; x++ {
				c := img.RGBAAt(x, y)
				if absDiff(c.R, bg.R)+absDiff(c.G, bg.G)+absDiff(c.B, bg.B) > 60 {
					ink = ink.Union(image.Rect(x, y, x+1, y+1))
					n++
				}
			}
		}
		return ink.Dx(), ink.Dy(), n
	}
	cw, ch, cn := ink("趋势线")
	fw, fh, fn := ink("常用 趋势线")
	if cw != fw || ch != fh || cn != fn {
		t.Fatalf("the column's trend line icon is %dx%d with %d pixels inked, the bar's %dx%d with %d", cw, ch, cn, fw, fh, fn)
	}
}

func absDiff(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}
