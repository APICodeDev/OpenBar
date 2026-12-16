package main

import (
	"path/filepath"
	"reflect"
	"testing"

	"candle/lang"

	"github.com/egoist/mygo/ui"
)

func drawingToolbarApp(t *testing.T, kind string) (*application, *ui.Tester) {
	t.Helper()
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	a.set.FavBar, a.set.Magnet = false, false
	tt := newTester(a, true)
	t.Cleanup(tt.Close)
	m := a.mapper()
	a.set.Drawings = map[string][]drawing{a.symbol: {{
		ID: 1, Kind: kind, Width: 2,
		Pts: []point{
			m.snap(300, 300, false),
			m.snap(600, 200, false),
			m.snap(450, 400, false),
			m.snap(650, 250, false),
		},
	}}}
	switch kind {
	case "trend":
		a.set.Drawings[a.symbol][0].Pts = a.set.Drawings[a.symbol][0].Pts[:2]
	case "hline", "text":
		a.set.Drawings[a.symbol][0].Pts = a.set.Drawings[a.symbol][0].Pts[:1]
	}
	a.sel, a.nextID = 1, 1
	a.publishUI()
	tt.Frame()
	tt.Frame()
	return a, tt
}

func dragDrawingToolbar(t *testing.T, tt *ui.Tester, dx, dy float32) ui.Rect {
	t.Helper()
	x, y := center(findBounds(t, tt, lang.T("按住拖动工具栏")))
	tt.MoveTo(testPoint(x, y))
	tt.Frame()
	tt.Press(testPoint(x, y), 0)
	tt.Frame()
	for step := float32(1); step <= 8; step++ {
		tt.MoveTo(testPoint(x+dx*step/8, y+dy*step/8))
		tt.Frame()
	}
	tt.Release(testPoint(x+dx, y+dy))
	tt.Frame()
	tt.Frame()
	return findBounds(t, tt, lang.T("按住拖动工具栏"))
}

func TestDrawingToolbarDraggable(t *testing.T) {
	a, tt := drawingToolbarApp(t, "trend")
	before := findBounds(t, tt, lang.T("画线线型"))
	want := cloneDrawings(drawings(a))
	offset := a.view.offset
	dragDrawingToolbar(t, tt, -100, 140)
	after := findBounds(t, tt, lang.T("画线线型"))
	if abs32(after.X-before.X+100) > 2 || abs32(after.Y-before.Y-140) > 2 {
		t.Fatalf("toolbar did not follow the grip: before=%+v after=%+v", before, after)
	}
	if !reflect.DeepEqual(drawings(a), want) || a.view.offset != offset || len(a.undo) != 0 {
		t.Fatal("dragging the toolbar edited the drawing, panned the chart or added an undo step")
	}
	shot(t, tt, "drawing-toolbar-dragged")
}

func TestDrawingToolbarPlacementSettings(t *testing.T) {
	legacy := parseSettings([]byte("{}"))
	if legacy.DrawBarX != 0.5 || legacy.DrawBarY != 0 {
		t.Fatalf("legacy toolbar position = (%g, %g), want (0.5, 0)", legacy.DrawBarX, legacy.DrawBarY)
	}
	for _, tc := range []struct {
		data string
		x, y float64
	}{
		{`"DrawBarX":-1,"DrawBarY":2`, 0, 1},
		{`"DrawBarX":2,"DrawBarY":-1`, 1, 0},
		{`"DrawBarX":0,"DrawBarY":0`, 0, 0},
	} {
		got := parseSettings([]byte("{" + tc.data + "}"))
		if got.DrawBarX != tc.x || got.DrawBarY != tc.y {
			t.Fatalf("%s: position = (%g, %g), want (%g, %g)", tc.data, got.DrawBarX, got.DrawBarY, tc.x, tc.y)
		}
	}
}

func TestDrawingToolbarSharedPosition(t *testing.T) {
	a := testApp()
	a.setLayout("2v")
	a.file = filepath.Join(t.TempDir(), "settings.json")
	a.set.FavBar = false
	a.set.Drawings = map[string][]drawing{
		a.symbol: {{ID: 1, Kind: "trend", Width: 2, Pts: []point{
			{T: a.bars[500].T, P: 79000},
			{T: a.bars[550].T, P: 81000},
		}}},
	}
	for _, cl := range a.cells[:2] {
		cl.loading, cl.bars, cl.atStart, cl.stream = false, fakeBars(600, 3_600_000), true, live
		cl.sel = 1
	}
	tt := newTester(a, true)
	t.Cleanup(tt.Close)
	grips := func() []ui.Rect {
		var bounds []ui.Rect
		for _, n := range tt.AccessAll() {
			if n.Name == lang.T("按住拖动工具栏") && !n.Offscreen {
				bounds = append(bounds, n.Bounds)
			}
		}
		if len(bounds) != 2 {
			t.Fatalf("want two toolbar grips, got %v", bounds)
		}
		return bounds
	}
	before := grips()
	dragDrawingToolbar(t, tt, -50, 60)
	firstY := a.set.DrawBarY
	after := grips()
	if abs32(after[1].Y-before[1].Y-60) > 2 || abs32(after[1].X-before[1].X+50) > 2 {
		t.Fatalf("second toolbar did not follow shared position: before=%+v after=%+v", before, after)
	}
	x, y := center(after[1])
	tt.MoveTo(testPoint(x, y))
	tt.Frame()
	tt.Press(testPoint(x, y), 0)
	tt.Frame()
	tt.MoveTo(testPoint(x, y+2))
	tt.Frame()
	tt.Release(testPoint(x, y+2))
	tt.Frame()
	tt.Frame()
	if a.set.DrawBarY <= firstY || loadSettings(a.file).DrawBarY != a.set.DrawBarY {
		t.Fatal("dragging the second toolbar lost the shared saved position")
	}
	last := grips()
	for i := range last {
		if abs32(last[i].Y-after[i].Y-2) > 1 {
			t.Fatalf("toolbar %d jumped when dragging the second chart: before=%+v after=%+v", i, after, last)
		}
	}
}

func TestDrawingToolbarRemembersPosition(t *testing.T) {
	a, tt := drawingToolbarApp(t, "trend")
	id := a.sel
	moved := dragDrawingToolbar(t, tt, -90, 160)
	checkPosition := func(tt *ui.Tester) {
		t.Helper()
		got := findBounds(t, tt, lang.T("按住拖动工具栏"))
		if abs32(got.X-moved.X) > 2 || abs32(got.Y-moved.Y) > 2 {
			t.Fatalf("toolbar position reset: got %+v want %+v", got, moved)
		}
	}
	press(tt, 0, ui.KeyEscape)
	if _, ok := tt.Find(lang.T("按住拖动工具栏")); ok {
		t.Fatal("deselected drawing still has a toolbar")
	}
	x, y := a.mapper().xy(a.set.Drawings[a.symbol][0].Pts[0])
	clickPlot(tt, a, x, y)
	if a.sel != id {
		t.Fatalf("did not reselect drawing %d, selected %d", id, a.sel)
	}
	checkPosition(tt)
	click(t, tt, lang.T("锁定画线"))
	checkPosition(tt)
	click(t, tt, lang.T("解锁画线"))
	checkPosition(tt)
	loaded := loadSettings(a.file)
	if loaded.DrawBarX != a.set.DrawBarX || loaded.DrawBarY != a.set.DrawBarY || loaded.DrawBarY <= 0 {
		t.Fatalf("toolbar position was not saved: (%g, %g), want (%g, %g)", loaded.DrawBarX, loaded.DrawBarY, a.set.DrawBarX, a.set.DrawBarY)
	}
	restarted := testAppFrom(loaded)
	restarted.sel = id
	restartUI := newTester(restarted, true)
	t.Cleanup(restartUI.Close)
	checkPosition(restartUI)
}

func TestDrawingToolbarControlsAfterDrag(t *testing.T) {
	a, tt := drawingToolbarApp(t, "path")
	dragDrawingToolbar(t, tt, -70, 180)
	grip := findBounds(t, tt, lang.T("按住拖动工具栏"))
	click(t, tt, lang.T("画线线型"))
	click(t, tt, lang.T("虚线"))
	if a.selected().Style != lineDashed {
		t.Fatalf("toolbar controls stopped applying after dragging: %+v", a.selected())
	}
	click(t, tt, lang.T("画线设置"))
	if !a.drawDialog {
		t.Fatal("settings button stopped working after dragging")
	}
	click(t, tt, lang.T("取消"))
	got := findBounds(t, tt, lang.T("按住拖动工具栏"))
	if abs32(got.X-grip.X) > 2 || abs32(got.Y-grip.Y) > 2 {
		t.Fatalf("using toolbar controls moved the toolbar: before=%+v after=%+v", grip, got)
	}
	click(t, tt, lang.T("复制画线"))
	if len(drawings(a)) != 2 || a.sel == 1 {
		t.Fatal("copy button stopped working after dragging")
	}
	click(t, tt, lang.T("删除画线"))
	if len(drawings(a)) != 1 || drawings(a)[0].ID != 1 {
		t.Fatal("delete button stopped working after dragging")
	}
}

func TestDrawingToolbarAccessibleAfterResize(t *testing.T) {
	for _, kind := range []string{"path", "hline", "long", "text"} {
		t.Run(kind, func(t *testing.T) {
			a, tt := drawingToolbarApp(t, kind)
			dragDrawingToolbar(t, tt, 3000, 3000)
			for i, size := range []ui.Size{{Width: 860, Height: 560}, {Width: 700, Height: 460}, {Width: 1320, Height: 820}} {
				tt.Resize(size.Width, size.Height)
				tt.Frame()
				tt.Frame()
				plot := a.cell.chartEl.Bounds()
				labels := []string{"按住拖动工具栏", "画线设置", "复制画线", "锁定画线", "删除画线"}
				if kind != "long" {
					labels = append(labels, "画线颜色")
				}
				if kind == "path" || kind == "hline" {
					labels = append(labels, "画线线型")
				}
				for _, label := range labels {
					r, ok := tt.Find(lang.T(label))
					if !ok || r.X < plot.X-1 || r.Y < plot.Y-1 || r.X+r.W > plot.X+plot.W-axisW+1 || r.Y+r.H > plot.Y+plot.H-timeH+1 {
						t.Fatalf("%s is inaccessible at %gx%g: control=%+v chart=%+v", label, size.Width, size.Height, r, plot)
					}
				}
				if kind == "path" || kind == "hline" {
					style := []struct {
						label string
						value int
					}{{"虚线", lineDashed}, {"点线", lineDotted}, {"实线", lineSolid}}[i]
					click(t, tt, lang.T("画线线型"))
					click(t, tt, lang.T(style.label))
					if a.selected().Style != style.value {
						t.Fatal("line style control is not clickable after resizing")
					}
				}
				if size.Width == 700 {
					shot(t, tt, "drawing-toolbar-narrow-"+kind)
				}
				click(t, tt, lang.T("画线设置"))
				if !a.drawDialog {
					t.Fatal("settings button is not clickable after resizing")
				}
				click(t, tt, lang.T("取消"))
			}
		})
	}
}
