package main

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func press(tt *ui.Tester, mods ui.Modifiers, k ui.Key) {
	tt.Key(mods, k)
	tt.Frame()
	tt.Frame()
}

func dragPlot(tt *ui.Tester, a *application, x, y, dx, dy float32) {
	wx, wy := win(a, x, y)
	tt.Press(testPoint(wx, wy), 0)
	tt.MoveTo(testPoint(wx+dx/2, wy+dy/2))
	tt.MoveTo(testPoint(wx+dx, wy+dy))
	tt.Release(testPoint(wx+dx, wy+dy))
	tt.Frame()
}

// Ctrl+Z steps back through drawing, moving and deleting, Ctrl+Y and
// Ctrl+Shift+Z forward again; in the search box Ctrl+Z undoes typing, and
// another market starts with nothing to undo.
func TestUndoRedo(t *testing.T) {
	a, tt := drawApp(t)
	clickTool(t, tt, "水平线")
	clickPlot(tt, a, 300, 200)
	drawn := drawings(a)[0].Pts[0].P
	dragPlot(tt, a, 600, 201, 0, 60)
	moved := drawings(a)[0].Pts[0].P
	if moved == drawn {
		t.Fatal("the drag did not move the line")
	}
	press(tt, 0, ui.KeyDelete)
	if len(drawings(a)) != 0 {
		t.Fatal("Delete left the line")
	}
	for i, s := range []struct {
		mods  ui.Modifiers
		key   ui.Key
		n     int
		price float64
	}{
		{ui.Cmd, ui.KeyZ, 1, moved},
		{ui.Cmd, ui.KeyZ, 1, drawn},
		{ui.Cmd, ui.KeyZ, 0, 0},
		{ui.Cmd, ui.KeyY, 1, drawn},
		{ui.Cmd | ui.Shift, ui.KeyZ, 1, moved},
		{ui.Cmd, ui.KeyY, 0, 0},
	} {
		press(tt, s.mods, s.key)
		if ds := drawings(a); len(ds) != s.n || s.n == 1 && ds[0].Pts[0].P != s.price {
			t.Fatalf("step %d: %+v, want %d drawings at %v", i, ds, s.n, s.price)
		}
	}
	click(t, tt, "切换品种")
	tt.Type("b")
	tt.Frame()
	tt.Frame()
	press(tt, ui.Cmd, ui.KeyZ)
	if len(a.undo) != 3 || len(drawings(a)) != 0 || a.query != "" {
		t.Fatalf("Ctrl+Z in the search box undid a drawing: %d steps left, %d drawings", len(a.undo), len(drawings(a)))
	}
	a.open("ETHUSDT", "1h")
	if len(a.undo)+len(a.redo) != 0 {
		t.Fatal("ETH can undo BTC's drawings")
	}
}

func TestCopyAndPaste(t *testing.T) {
	a, tt := drawApp(t)
	clickTool(t, tt, "趋势线")
	clickPlot(tt, a, 300, 200)
	clickPlot(tt, a, 500, 120)
	orig := drawings(a)[0]
	want := a.mapper().move(orig.Pts, 3, 16)
	click(t, tt, "复制画线")
	ds := drawings(a)
	if len(ds) != 2 || a.sel != ds[1].ID || ds[1].ID == orig.ID || ds[1].Pts[0] != want[0] || ds[1].Pts[1] != want[1] {
		t.Fatalf("copied %+v from %+v, want points %+v", ds, orig, want)
	}
	press(tt, ui.Cmd, ui.KeyC)
	press(tt, ui.Cmd, ui.KeyV)
	press(tt, ui.Cmd, ui.KeyV)
	ds = drawings(a)
	if len(ds) != 4 || ds[3].Pts[0] == ds[2].Pts[0] || ds[2].Pts[0] == ds[1].Pts[0] {
		t.Fatalf("pasted twice: %+v", ds)
	}
	dragPlot(tt, a, 0, 0, 0, 0) // nothing there: unselects
	if ds[0].Pts[0] != orig.Pts[0] {
		t.Fatal("the copies moved the original")
	}
	press(tt, ui.Cmd, ui.KeyZ)
	if len(drawings(a)) != 3 {
		t.Fatalf("Ctrl+Z after pasting: %d drawings", len(drawings(a)))
	}
}

// A locked drawing can be selected but not moved: dragging it pans the chart.
func TestLockedDrawingStaysPut(t *testing.T) {
	a, tt := drawApp(t)
	clickTool(t, tt, "水平线")
	clickPlot(tt, a, 300, 200)
	click(t, tt, "锁定画线")
	d := drawings(a)[0]
	if !d.Locked {
		t.Fatal("锁定画线 left it unlocked")
	}
	offset := a.view.offset
	dragPlot(tt, a, 600, 201, -80, 60)
	if got := drawings(a)[0].Pts[0]; got != d.Pts[0] || a.sel != d.ID {
		t.Fatalf("dragging the locked line moved it to %+v (selected %d)", got, a.sel)
	}
	if a.view.offset == offset {
		t.Fatal("dragging the locked line did not pan the chart")
	}
	if _, h := a.hitDrawing(a.mapper(), 300, a.mapper().y(d.Pts[0].P)); h >= 0 {
		t.Fatal("a locked line offers a point to drag")
	}
	click(t, tt, "解锁画线")
	if drawings(a)[0].Locked {
		t.Fatal("解锁画线 left it locked")
	}
	press(tt, ui.Cmd, ui.KeyZ)
	if !drawings(a)[0].Locked {
		t.Fatal("Ctrl+Z did not lock it again")
	}
}

// From 14 to 24 the text grows by at least half of those 10 pixels: line
// heights differ between the system fonts, and macOS's is tighter at 20 and up.
func TestTextSize(t *testing.T) {
	a, tt := drawApp(t)
	click(t, tt, "文字")
	clickPlot(tt, a, 300, 200)
	id := drawings(a)[0].ID
	h := a.textBox[id].H
	click(t, tt, "文字大小")
	click(t, tt, "24")
	if d := drawings(a)[0]; d.Size != 24 || a.textBox[id].H < h+5 {
		t.Fatalf("size %v, the text %v tall (was %v)", d.Size, a.textBox[id].H, h)
	}
}

// A horizontal line takes a price typed into the bar, as one step to undo.
func TestHorizontalLinePrice(t *testing.T) {
	a, tt := drawApp(t)
	clickTool(t, tt, "水平线")
	clickPlot(tt, a, 300, 200)
	drawn := drawings(a)[0].Pts[0].P
	r, ok := tt.Find("价格")
	if !ok {
		t.Fatal("no price in the bar")
	}
	tt.ClickAt(testPoint(r.X+30, r.Y+r.H/2))
	tt.Frame()
	press(tt, ui.Cmd, ui.KeyA)
	for _, ch := range "80000.5" { // a key at a time, as typed
		tt.Type(string(ch))
		tt.Frame()
	}
	tt.Frame()
	if p := drawings(a)[0].Pts[0].P; p != 80000.5 {
		t.Fatalf("typed 80000.5, the line is at %v", p)
	}
	clickPlot(tt, a, 300, 420)
	press(tt, ui.Cmd, ui.KeyZ)
	if p := drawings(a)[0].Pts[0].P; p != drawn {
		t.Fatalf("one Ctrl+Z after typing a price: %v, want %v", p, drawn)
	}
}

func TestInkSetting(t *testing.T) {
	a := testApp()
	st := &a.set.Chart
	white := mygostyle.Hex("#ffffff")
	st.Up, st.Background = hexColor(white), hexColor(white)
	k := paletteFor(false)
	k.up = white
	if c := k.withInk(st, white).upInk; c == white {
		t.Fatal("automatic: white text on white")
	}
	st.Ink = "body"
	if c := k.withInk(st, white).upInk; c != white {
		t.Fatalf("跟实体颜色: %+v", c)
	}
	st.Ink, st.InkUp = "custom", hexColor(mygostyle.Hex("#ff9800"))
	if c := k.withInk(st, white); c.upInk != mygostyle.Hex("#ff9800") || c.downInk != k.down {
		t.Fatalf("自定义: %+v %+v", c.upInk, c.downInk)
	}
	st.Ink, st.InkUp = "", hexColor{}
	tt := newTester(a, false)
	openSettings(t, tt, "K线")
	if _, ok := tt.Find("文字上涨颜色"); ok {
		t.Fatal("colors to pick while automatic")
	}
	click(t, tt, labelOf(inkModes, ""))
	click(t, tt, "自定义")
	if _, ok := tt.Find("文字上涨颜色"); st.Ink != "custom" || !ok {
		t.Fatalf("after 自定义: ink %q, colors to pick %v", st.Ink, ok)
	}
	click(t, tt, "取消")
	if st.Ink != "" {
		t.Fatalf("取消 kept ink %q", st.Ink)
	}
}

// TestBarShots saves the drawing bar for a text, a horizontal line and a
// locked trend line.
func TestBarShots(t *testing.T) {
	dir := os.Getenv("CANDLE_SHOTS")
	if dir == "" {
		t.Skip("CANDLE_SHOTS names no folder")
	}
	for _, c := range []struct {
		name, tool string
		clicks     [][2]float32
		then       string
	}{
		{"bar-text", "文字", [][2]float32{{300, 200}}, ""},
		{"bar-hline", "水平线", [][2]float32{{300, 200}}, ""},
		{"bar-locked", "趋势线", [][2]float32{{300, 200}, {500, 120}}, "锁定画线"},
	} {
		a, tt := drawApp(t)
		click(t, tt, c.tool)
		for _, p := range c.clicks {
			clickPlot(tt, a, p[0], p[1])
		}
		if c.then != "" {
			click(t, tt, c.then)
		}
		img := tt.Image().SubImage(image.Rect(int(chartLeft(a)), topChrome, int(chartLeft(a)+a.plotW+axisW), topChrome+260))
		f, err := os.Create(filepath.Join(dir, c.name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		png.Encode(f, img)
		f.Close()
	}
}

// drawTrend draws a trend line from 300, 300 to 500, 200 and lets go of it,
// past the time a second click would make a double click.
func drawTrend(t *testing.T) (*application, *ui.Tester) {
	a, tt := drawApp(t)
	clickTool(t, tt, "趋势线")
	clickPlot(tt, a, 300, 300)
	clickPlot(tt, a, 500, 200)
	press(tt, 0, ui.KeyEscape)
	tt.Advance(time.Second)
	return a, tt
}

// Pressing at once where the click that drew a line landed drags its end,
// as TradingView does, instead of taking the two for a double click that
// opens the settings; a double click later still opens them.
func TestPressOnJustDrawnDrags(t *testing.T) {
	a, tt := drawApp(t)
	clickTool(t, tt, "趋势线")
	clickPlot(tt, a, 300, 300)
	clickPlot(tt, a, 500, 200)
	before := slices.Clone(drawings(a)[0].Pts)
	dragPlot(tt, a, 500, 200, 0, 60)
	after := drawings(a)[0].Pts
	if a.drawDialog || after[0] != before[0] || after[1].P == before[1].P {
		t.Fatalf("pressing the end just drawn: settings open %v, points %+v -> %+v", a.drawDialog, before, after)
	}
	tt.Advance(time.Second)
	clickPlot(tt, a, 300, 300)
	tt.ClickCount(testPoint(win(a, 300, 300)), 2)
	if !a.drawDialog {
		t.Fatal("a double click on the line did not open its settings")
	}
}

// An end of a line not selected moves on its own when dragged, its grips
// showing under the pointer as TradingView's do.
func TestDragEndUnselected(t *testing.T) {
	a, tt := drawTrend(t)
	before := slices.Clone(drawings(a)[0].Pts)
	dragPlot(tt, a, 500, 200, 0, 60)
	after := drawings(a)[0].Pts
	if after[0] != before[0] || after[1].T != before[1].T || after[1].P >= before[1].P {
		t.Fatalf("dragging the end down: %+v -> %+v", before, after)
	}
}

// A rectangle has eight grips: dragging the corner it was not drawn by
// moves the two edges there, an edge's middle that edge alone.
func TestRectangleGrips(t *testing.T) {
	a, tt := drawApp(t)
	click(t, tt, "矩形")
	clickPlot(tt, a, 300, 150)
	clickPlot(tt, a, 500, 300)
	tt.Advance(time.Second)
	b := slices.Clone(drawings(a)[0].Pts)
	dragPlot(tt, a, 500, 150, 40, -30) // the top right corner
	c := slices.Clone(drawings(a)[0].Pts)
	if c[0].T != b[0].T || c[1].P != b[1].P || c[1].T <= b[1].T || c[0].P <= b[0].P {
		t.Fatalf("the top right corner dragged out: %+v -> %+v", b, c)
	}
	tt.Advance(time.Second)
	m := a.mapper()
	dragPlot(tt, a, (m.x(c[0].T)+m.x(c[1].T))/2, m.y(c[1].P), 0, 40) // the bottom edge's middle
	d := drawings(a)[0].Pts
	if d[0] != c[0] || d[1].T != c[1].T || d[1].P >= c[1].P {
		t.Fatalf("the bottom edge dragged down: %+v -> %+v", c, d)
	}
}

// Inside a rectangle without a background the chart pans, as on the
// chart; with one, and between a channel's lines with one, the drawing moves.
func TestInsideFollowsBackground(t *testing.T) {
	a, tt := drawApp(t)
	click(t, tt, "矩形")
	clickPlot(tt, a, 100, 60)
	clickPlot(tt, a, 700, 400)
	press(tt, 0, ui.KeyEscape)
	tt.Advance(time.Second)
	before := slices.Clone(drawings(a)[0].Pts)
	dragPlot(tt, a, 400, 230, -120, 0)
	if moved := drawings(a)[0].Pts; moved[0] == before[0] {
		t.Fatal("inside a rectangle with a background the drag did not move it")
	}
	tt.Advance(time.Second)
	a.set.Drawings[a.symbol][0].Back = triOff
	before, offset := slices.Clone(drawings(a)[0].Pts), a.view.offset
	dragPlot(tt, a, 400, 230, -120, 0)
	if drawings(a)[0].Pts[0] != before[0] || a.view.offset == offset {
		t.Fatal("inside an empty rectangle the drag did not pan the chart")
	}

	a, tt = drawApp(t)
	click(t, tt, "平行通道")
	clickPlot(tt, a, 200, 300)
	clickPlot(tt, a, 600, 200)
	clickPlot(tt, a, 400, 150)
	press(tt, 0, ui.KeyEscape)
	tt.Advance(time.Second)
	before = slices.Clone(drawings(a)[0].Pts)
	dragPlot(tt, a, 400, 200, 0, 40)
	if drawings(a)[0].Pts[0] == before[0] {
		t.Fatal("between a channel's lines, on its background, the drag did not move it")
	}
}

// The system's hands are big: on a grip and while dragging, over the
// chart, the pointer hides for a dot the chart draws; dragged off the
// chart it is the arrow. On a line it is the pointing hand, as TradingView's.
func TestPointerOverDrawings(t *testing.T) {
	a, tt := drawTrend(t)
	at := func(x, y float32, want mygostyle.CursorShape, what string) {
		t.Helper()
		wx, wy := win(a, x, y)
		tt.MoveTo(testPoint(wx, wy))
		tt.Frame()
		if got := tt.Cursor(); got != want {
			t.Fatalf("%s: the cursor is %v, want %v", what, got, want)
		}
	}
	at(400, 250, mygostyle.CursorPointer, "on the line")
	at(400, 100, mygostyle.CursorCrosshair, "on the chart")
	at(500, 200, mygostyle.CursorNone, "on the line's end")
	wx, wy := win(a, 500, 200)
	tt.Press(testPoint(wx, wy), 0)
	at(500, 240, mygostyle.CursorNone, "dragging the end")
	tt.MoveTo(testPoint(chartLeft(a)+a.plotW+axisW+40, wy))
	tt.Frame()
	if got := tt.Cursor(); got != mygostyle.CursorDefault {
		t.Fatalf("dragged off the chart: the cursor is %v", got)
	}
	tt.Release(testPoint(chartLeft(a)+a.plotW+axisW+40, wy))
	tt.Frame()
	tt.Advance(time.Second)
	wx, wy = win(a, 400, 100)
	tt.Press(testPoint(wx, wy), 0)
	at(380, 100, mygostyle.CursorNone, "panning")
	tt.Release(testPoint(wx-20, wy))
}

// The path, under 画笔: each click a point, a line on from the last to the
// pointer, an arrowhead at its tip; a click on its last point (a double
// click's second), Enter or Escape ends it, and one point leaves nothing.
// Each point has its grip, a press on a line drags it whole, and it is
// copied, undone and kept as the rest.
func TestPath(t *testing.T) {
	a := savedApp(t)
	a.set.Magnet = false
	tt := newTester(a, false)
	click(t, tt, "更多画笔工具")
	click(t, tt, "路径")
	m := a.mapper()
	want := []point{m.snap(200, 300, false), m.snap(320, 180, false), m.snap(460, 260, false)}
	clickPlot(tt, a, 200, 300)
	clickPlot(tt, a, 320, 180)
	clickPlot(tt, a, 460, 260)
	tt.MoveTo(testPoint(win(a, 560, 200)))
	tt.Frame()
	if d := a.creating; d == nil || len(d.Pts) != 4 || d.Pts[3] != m.snap(560, 200, false) {
		t.Fatalf("drawing a path: %+v", a.creating)
	}
	clickPlot(tt, a, 460, 260) // its last point again: the end
	ds := drawings(a)
	if len(ds) != 1 || ds[0].Kind != "path" || !equalPts(ds[0].Pts, want) || a.tool != "" || a.creating != nil {
		t.Fatalf("drew %+v, want points %+v; tool %q", ds, want, a.tool)
	}
	if _, ok := tt.Find("路径"); !ok || a.set.BrushTool != "path" {
		t.Fatalf("画笔's button shows %q", a.set.BrushTool)
	}
	tt.MoveTo(testPoint(1319, 819))
	tt.Frame()
	// The arrowhead's barbs, back from the tip either side of the line.
	accent := paletteFor(false).accent
	for _, side := range []float32{1, -1} {
		ux, uy := float32(140)/161.25, float32(80)/161.25 // along the last line
		bx, by := 460-ux*10.3, 260-uy*10.3
		x, y := win(a, bx-uy*6*side, by+ux*6*side)
		if n := inkIn(tt, ui.Rect{X: x - 1.5, Y: y - 1.5, W: 3, H: 3}, accent); n == 0 {
			t.Errorf("no barb on side %v of the arrowhead", side)
		}
	}
	if d, g := a.hitDrawing(m, 260, 240); d == nil || d.Kind != "path" || g != -1 {
		t.Fatalf("a press on its first line takes %+v, grip %d", d, g)
	}
	tt.Advance(time.Second)          // a press, not a double click's second
	dragPlot(tt, a, 320, 180, 0, 40) // its middle point's grip
	d := cloneDrawing(drawings(a)[0])
	if d.Pts[0] != want[0] || d.Pts[2] != want[2] || d.Pts[1].T != want[1].T || d.Pts[1].P >= want[1].P {
		t.Fatalf("its middle point dragged down: %+v", d.Pts)
	}
	before := d.Pts
	tt.Advance(time.Second)
	dragPlot(tt, a, 260, 260, 40, 0) // its first line: the whole of it
	d = drawings(a)[0]
	for i := range d.Pts {
		if d.Pts[i].T <= before[i].T {
			t.Fatalf("dragged right whole: %+v, from %+v", d.Pts, before)
		}
	}
	press(tt, ui.Cmd, ui.KeyC)
	press(tt, ui.Cmd, ui.KeyV)
	if ds := drawings(a); len(ds) != 2 || ds[1].Kind != "path" || len(ds[1].Pts) != 3 {
		t.Fatalf("pasted %+v", ds)
	}
	press(tt, ui.Cmd, ui.KeyZ)
	if kept := loadSettings(a.file).Drawings["BTCUSDT"]; len(kept) != 1 || kept[0].Kind != "path" || !equalPts(kept[0].Pts, d.Pts) {
		t.Fatalf("kept %+v", kept)
	}
	end := func(how string, finish func()) {
		t.Helper()
		n := len(drawings(a))
		a.pickTool("path")
		clickPlot(tt, a, 200, 420)
		clickPlot(tt, a, 300, 400)
		finish()
		if ds := drawings(a); len(ds) != n+1 || len(ds[n].Pts) != 2 || a.creating != nil {
			t.Fatalf("ended by %s: %+v", how, ds)
		}
	}
	end("Enter", func() { press(tt, 0, ui.KeyEnter) })
	end("Escape", func() { press(tt, 0, ui.KeyEscape) })
	end("a double click", func() { clickPlot(tt, a, 300, 400) })
	n := len(drawings(a))
	a.pickTool("path")
	clickPlot(tt, a, 600, 100)
	press(tt, 0, ui.KeyEscape)
	if len(drawings(a)) != n || a.creating != nil {
		t.Fatal("a path of one point was kept")
	}
}

// The Fibonacci channel, under 斐波那契回撤: three clicks, as a parallel
// channel's. Its levels run along the line between its first two points, 0
// on it and 1 through the third, in their colors with bands between; a
// click on one takes it, it drags whole, its settings list the levels, and
// 反转 puts 1 on the first line.
func TestFibChannel(t *testing.T) {
	a := savedApp(t)
	a.set.Magnet = false
	tt := newTester(a, false)
	click(t, tt, "更多斐波那契工具")
	click(t, tt, "斐波那契通道")
	clickPlot(tt, a, 250, 220)
	clickPlot(tt, a, 450, 220)
	clickPlot(tt, a, 350, 380)
	ds := drawings(a)
	if len(ds) != 1 || ds[0].Kind != "fib_channel" || len(ds[0].Pts) != 3 || a.set.FibTool != "fib_channel" {
		t.Fatalf("drew %+v; 斐波那契回撤's button shows %q", ds, a.set.FibTool)
	}
	if _, ok := tt.Find("斐波那契通道"); !ok {
		t.Fatal("the column shows no 斐波那契通道")
	}
	d := cloneDrawing(ds[0])
	m := a.mapper()
	_, y0 := m.xy(d.Pts[0])
	off := channelOffset(m, &d)
	tt.MoveTo(testPoint(1319, 819))
	tt.Frame()
	lineAt := func(v float64, c string) {
		t.Helper()
		y := y0 + off*float32(v)
		x, wy := win(a, 330, y)
		if n := inkIn(tt, ui.Rect{X: x, Y: wy - 1, W: 40, H: 3}, mygostyle.Hex(c)); n < 20 {
			t.Errorf("%d pixels of level %v's %s at %v", n, v, c, y)
		}
		if hit, _ := a.hitDrawing(m, 330, y+3); hit == nil || hit.ID != d.ID {
			t.Errorf("no channel 3 DIPs off level %v", v)
		}
	}
	lineAt(0.5, "#4caf50")
	lineAt(0.618, "#089981")
	a.openDrawing(d.ID)
	tt.Frame()
	if !tt.HasText("添加档位") || !tt.HasText("档位线") {
		t.Fatal("its settings list no levels")
	}
	a.drawingByID(d.ID).Reverse = true
	a.closeDrawing(true)
	tt.Frame()
	tt.MoveTo(testPoint(1319, 819))
	tt.Frame()
	lineAt(1-0.618, "#089981")
	tt.Advance(time.Second)
	dragPlot(tt, a, 330, y0+off*0.5, 40, 20)
	moved := drawings(a)[0]
	for i := range moved.Pts {
		if moved.Pts[i].T <= d.Pts[i].T || moved.Pts[i].P >= d.Pts[i].P {
			t.Fatalf("dragged right and down whole: %+v, from %+v", moved.Pts, d.Pts)
		}
	}
	if kept := loadSettings(a.file).Drawings["BTCUSDT"]; len(kept) != 1 || !kept[0].Reverse || !equalPts(kept[0].Pts, moved.Pts) {
		t.Fatalf("kept %+v", kept)
	}
}

// The Gann box, under 斐波那契回撤: two clicks for its corners. Its levels
// divide it across in price and down in time, in their colors, between its
// diagonals; a click inside takes it while its background shows, else one
// on its lines, and its corners drag as a rectangle's.
func TestGannBox(t *testing.T) {
	a := savedApp(t)
	a.set.Magnet = false
	tt := newTester(a, false)
	click(t, tt, "更多斐波那契工具")
	click(t, tt, "江恩箱")
	clickPlot(tt, a, 300, 150)
	clickPlot(tt, a, 500, 350)
	ds := drawings(a)
	if len(ds) != 1 || ds[0].Kind != "gann_box" || len(grips(&ds[0])) != 8 {
		t.Fatalf("drew %+v", ds)
	}
	d := cloneDrawing(ds[0])
	m := a.mapper()
	x0, y0 := m.xy(d.Pts[0])
	x1, y1 := m.xy(d.Pts[1])
	tt.MoveTo(testPoint(1319, 819))
	tt.Frame()
	gx, _ := win(a, x0+(x1-x0)*0.5, 0)
	_, top := win(a, 0, y0)
	if n := inkIn(tt, ui.Rect{X: gx - 1, Y: top + 60, W: 3, H: 30}, mygostyle.Hex("#4caf50")); n < 20 {
		t.Errorf("%d pixels of the time level 0.5", n)
	}
	lx, ly := win(a, x0+60, y0+(y1-y0)*0.25)
	if n := inkIn(tt, ui.Rect{X: lx, Y: ly - 1, W: 30, H: 3}, mygostyle.Hex("#ff9800")); n < 20 {
		t.Errorf("%d pixels of the price level 0.25", n)
	}
	inside, onLevel := [2]float32{x0 + 30, y0 + 62}, [2]float32{x0 + 30, y0 + (y1-y0)*0.5 + 3}
	takes := func(at [2]float32) bool {
		hit, _ := a.hitDrawing(m, at[0], at[1])
		return hit != nil && hit.ID == d.ID
	}
	if !takes(inside) || !takes(onLevel) {
		t.Fatal("with its background, a click inside it missed")
	}
	a.drawingByID(d.ID).Back = triOff
	if takes(inside) || !takes(onLevel) {
		t.Fatalf("without its background: inside %v, on a level %v", takes(inside), takes(onLevel))
	}
	// Its price levels turned off in its settings (#96): the times alone
	// show, its lines across neither drawn nor taking a click.
	a.openDrawing(d.ID)
	tt.Frame()
	tt.Frame()
	click(t, tt, "价格水平（横线和价格）")
	click(t, tt, "确认")
	tt.MoveTo(testPoint(1319, 819))
	tt.Frame()
	if n := inkIn(tt, ui.Rect{X: lx, Y: ly - 1, W: 30, H: 3}, mygostyle.Hex("#ff9800")); n > 2 {
		t.Errorf("price levels off: %d pixels of the price level 0.25", n)
	}
	if n := inkIn(tt, ui.Rect{X: gx - 1, Y: top + 60, W: 3, H: 30}, mygostyle.Hex("#4caf50")); n < 20 {
		t.Errorf("price levels off: %d pixels of the time level 0.5", n)
	}
	if takes(onLevel) {
		t.Fatal("price levels off: a click on the hidden level 0.5 took it")
	}
	if kept := loadSettings(a.file).Drawings["BTCUSDT"]; len(kept) != 1 || kept[0].PriceLevels != triOff || kept[0].TimeLevels != triDefault {
		t.Fatalf("kept price levels %v, time levels %v", kept[0].PriceLevels, kept[0].TimeLevels)
	}
	tt.Advance(time.Second)
	dragPlot(tt, a, x1, y1, 40, 20)
	got := drawings(a)[0]
	if got.Pts[0] != d.Pts[0] || got.Pts[1].T <= d.Pts[1].T || got.Pts[1].P >= d.Pts[1].P {
		t.Fatalf("its corner dragged: %+v, from %+v", got.Pts, d.Pts)
	}
	if kept := loadSettings(a.file).Drawings["BTCUSDT"]; len(kept) != 1 || kept[0].Kind != "gann_box" || !equalPts(kept[0].Pts, got.Pts) {
		t.Fatalf("kept %+v", kept)
	}
}

// A Gann box measuring equal spans of price (#98): its times and its
// diagonals turned off in its settings, and levels on past 1, it draws its
// lines across alone, the box's sides and diagonals neither drawn nor
// taking a click.
func TestGannBoxPricesOnly(t *testing.T) {
	a := savedApp(t)
	a.set.Magnet = false
	tt := newTester(a, false)
	click(t, tt, "更多斐波那契工具")
	click(t, tt, "江恩箱")
	clickPlot(tt, a, 300, 150)
	clickPlot(tt, a, 500, 250)
	d := a.drawingByID(drawings(a)[0].ID)
	ink := mygostyle.Hex("#ff00ff")
	d.Color, d.OneColor, d.Back = hexColor(ink), true, triOff
	d.Levels = []fibLevel{{V: 0}, {V: 0.5}, {V: 0.75}, {V: 1}, {V: 2}, {V: 3}}
	a.openDrawing(d.ID)
	tt.Frame()
	tt.Frame()
	click(t, tt, "时间水平（竖线和时间）")
	click(t, tt, "对角线")
	click(t, tt, "确认")
	tt.MoveTo(testPoint(1319, 819))
	tt.Frame()
	d = a.drawingByID(d.ID)
	m := a.mapper()
	x0, y0 := m.xy(d.Pts[0])
	x1, y1 := m.xy(d.Pts[1])
	at := func(fx, fy float32) (float32, float32) { return x0 + (x1-x0)*fx, y0 + (y1-y0)*fy }
	inked := func(fx, fy, w, h float32) int {
		x, y := at(fx, fy)
		wx, wy := win(a, x, y)
		return inkIn(tt, ui.Rect{X: wx - w/2, Y: wy - h/2, W: w, H: h}, ink)
	}
	if n := inked(0.5, 2, 40, 3); n < 20 {
		t.Errorf("%d pixels of the level 2, below the box", n)
	}
	for _, side := range []float32{0, 1} {
		if n := inked(side, 0.25, 3, 16); n > 2 {
			t.Errorf("%d pixels of the side at %v", n, side)
		}
	}
	if n := inked(0.3, 0.3, 4, 4) + inked(0.3, 0.7, 4, 4); n > 2 {
		t.Errorf("%d pixels of the diagonals", n)
	}
	takes := func(fx, fy float32) bool {
		x, y := at(fx, fy)
		hit, _ := a.hitDrawing(m, x, y)
		return hit != nil && hit.ID == d.ID
	}
	if takes(0, 0.25) || takes(0.3, 0.3) || !takes(0.5, 2) {
		t.Fatalf("a click on its side %v, its diagonal %v, its level 2 %v", takes(0, 0.25), takes(0.3, 0.3), takes(0.5, 2))
	}
	if kept := loadSettings(a.file).Drawings["BTCUSDT"]; len(kept) != 1 || kept[0].TimeLevels != triOff || kept[0].Diagonals != triOff {
		t.Fatalf("kept %+v", kept)
	}
}

// The visibility tab lays out intervals in rows of three rather than a tall
// single column, and the dialog sizes to its content instead of leaving half
// the modal blank.
func TestDrawingVisibilityGridAndFitHeight(t *testing.T) {
	a := testApp()
	a.set.Drawings = map[string][]drawing{"BTCUSDT": {{ID: 1, Kind: "trend", Pts: []point{{T: a.bars[500].T, P: 79000}, {T: a.bars[550].T, P: 81000}}}}}
	a.openDrawing(1)
	tt := newTester(a, false)
	panel := findBounds(t, tt, "趋势线 设置")
	if panel.H > 460 {
		t.Fatalf("trendline style dialog stretched to %v high", panel.H)
	}
	click(t, tt, "可见性")
	r1 := findBounds(t, tt, "1分 显示")
	r2 := findBounds(t, tt, "3分 显示")
	if r1.Y != r2.Y || r2.X <= r1.X {
		t.Fatalf("1分 %v and 3分 %v are not on the same row", r1, r2)
	}
}
