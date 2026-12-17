package main

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
)

// The drawing tools, after TradingView's: a column of tools on the left of
// the chart, and, over the chart, a bar for the selected drawing's color,
// width, text, price, a copy, the lock, and to delete it. A tool draws one
// drawing, by clicks or by a drag, then the cursor comes back. Drawings
// belong to a market and keep to their moments on every bar size. What
// changes them can be undone (Ctrl+Z) and redone (Ctrl+Y, Ctrl+Shift+Z).

var (
	cursorIcon = svg("<path d='M4 2.5v10l2.8-2.6 1.8 4 1.7-.8-1.8-3.9H12z'/>")
	magnetIcon = svg("<path d='M3.5 2.5h3v5a1.5 1.5 0 0 0 3 0v-5h3v5a4.5 4.5 0 0 1-9 0z'/><path d='M3.5 5h3M9.5 5h3'/>")
	eyeIcon    = svg("<path d='M1.5 8s2.4-4.5 6.5-4.5S14.5 8 14.5 8 12.1 12.5 8 12.5 1.5 8 1.5 8z'/><circle cx='8' cy='8' r='2'/>")
	eyeOffIcon = svg("<path d='M1.5 8s2.4-4.5 6.5-4.5S14.5 8 14.5 8 12.1 12.5 8 12.5 1.5 8 1.5 8z'/><circle cx='8' cy='8' r='2'/><path d='M2.5 2.5l11 11'/>")
	trashIcon  = svg("<path d='M2.5 4.5h11M6.5 4.5V3h3v1.5M4 4.5l.7 9h6.6l.7-9'/>")
	copyIcon   = svg("<rect x='5.5' y='5.5' width='8' height='8' rx='1.2'/><path d='M10.5 3.5v-.3a.7.7 0 0 0-.7-.7H3.2a.7.7 0 0 0-.7.7v6.6a.7.7 0 0 0 .7.7h.3'/>")
	lockIcon   = svg("<rect x='3' y='7' width='10' height='7' rx='1.2'/><path d='M5.5 7V5a2.5 2.5 0 0 1 5 0v2'/>")
	unlockIcon = svg("<rect x='3' y='7' width='10' height='7' rx='1.2'/><path d='M5.5 7V5a2.5 2.5 0 0 1 4.9-.7'/>")
	drawIcon   = svg("<path d='M2.5 13.5 3.3 10 10.6 2.7a1.3 1.3 0 0 1 1.8 0l.9.9a1.3 1.3 0 0 1 0 1.8L6 12.7z'/><path d='m9.5 3.8 2.7 2.7M9 13.5h4.5'/>")
	stayIcon   = svg("<path d='M2.5 13.5 3.2 10.3 9.4 4.1a1.2 1.2 0 0 1 1.7 0l.8.8a1.2 1.2 0 0 1 0 1.7L5.7 12.8z'/><rect x='10' y='10.5' width='4.5' height='3.5' rx='.6'/><path d='M11 10.5v-.9a1.25 1.25 0 0 1 2.5 0v.9'/>")
	layersIcon = svg("<path d='M8 2 14 5.2 8 8.4 2 5.2z'/><path d='M2 8l6 3.2L14 8M2 10.8 8 14l6-3.2'/>")
	moreIcon   = svg("<path d='M12.5 9.5v3h-3z' fill='currentColor'/>")
)

// toolGroup is a button of the column for several tools, as TradingView
// groups them: the one taken up last, kept in last, shows, and all of them
// in a menu from its corner, named more and explained by tip.
type toolGroup struct {
	key, more, tip string
	tools          []string
	last           *string
	menu           *bool
}

func (a *application) toolGroups() []toolGroup {
	return []toolGroup{
		{"line", "更多线条工具", "趋势线、射线、水平线和垂直线", []string{"trend", "ray", "hline", "hray", "vline"}, &a.set.LineTool, &a.lineMenu},
		{"proj", "更多预测和测量工具", "盈亏比、价格区间、锚定 VWAP 和固定范围成交量分布", []string{"long", "short", "range", "avwap", "vprange"}, &a.set.ProjTool, &a.projMenu},
		{"brush", "更多画笔工具", "画笔和路径", []string{"brush", "path"}, &a.set.BrushTool, &a.brushMenu},
		{"fib", "更多斐波那契工具", "斐波那契回撤、通道和江恩箱", []string{"fib", "fib_channel", "gann_box"}, &a.set.FibTool, &a.fibMenu},
		{"text", "更多文字工具", "文字、标注和箭头", []string{"text", "callout", "arrow_up", "arrow_down"}, &a.set.TextTool, &a.textMenu},
	}
}

// groupOf is the group of the column holding the tool kind.
func (a *application) groupOf(kind string) (toolGroup, bool) {
	for _, g := range a.toolGroups() {
		if slices.Contains(g.tools, kind) {
			return g, true
		}
	}
	return toolGroup{}, false
}

const (
	toolsW    = 52  // the column of tools on the left
	toolBtn   = 38  // a button in it, the column whole in the window as it first opens
	toolIcon  = 24  // its icon, drawn fine
	undoLimit = 100 // steps back the drawings remember
)

// drawTextSizes are the sizes a text can take.
var drawTextSizes = []option{{"12", "12"}, {"14", "14"}, {"16", "16"}, {"20", "20"}, {"24", "24"}, {"32", "32"}}

// mapper lays anchors out as the last frame did.
func (a *application) mapper() mapper {
	bars, _ := a.displayBars()
	v := a.view
	a.clampView(&v, a.plotW, len(bars))
	return mapper{v: v, w: a.plotW, h: a.plotH, bars: bars, iv: a.intervalMs(), sc: a.shown, ax: a.axis}
}

// mapReady reports whether a frame has laid the chart out to draw on.
func (a *application) mapReady() bool {
	return len(a.bars) > 0 && a.plotW > 0 && a.axis.h > 0 && a.shown.hi > a.shown.lo
}

func (a *application) selected() *drawing {
	if a.sel == 0 {
		return nil
	}
	ds := a.set.Drawings[a.symbol]
	for i := range ds {
		if ds[i].ID == a.sel {
			return &ds[i]
		}
	}
	return nil
}

func (a *application) newID() int64 {
	a.nextID++
	return a.nextID
}

// pickTool takes up a tool, or puts it down when it is the one in hand.
func (a *application) pickTool(kind string) {
	defer a.publishUI()
	a.creating, a.sel = nil, 0
	if a.tool == kind {
		kind = ""
	}
	a.clearRuler()
	a.tool = kind
	if g, ok := a.groupOf(kind); ok && *g.last != kind {
		*g.last = kind
		a.save()
	}
}

func cloneDrawings(ds []drawing) []drawing {
	out := make([]drawing, len(ds))
	for i, d := range ds {
		out[i] = cloneDrawing(d)
	}
	return out
}

// cloneDrawing is d with slices of its own.
func cloneDrawing(d drawing) drawing {
	d.Pts, d.Levels, d.HideOn = slices.Clone(d.Pts), slices.Clone(d.Levels), slices.Clone(d.HideOn)
	return d
}

func (a *application) setDrawings(ds []drawing) {
	if len(ds) == 0 {
		delete(a.set.Drawings, a.symbol)
		return
	}
	if a.set.Drawings == nil {
		a.set.Drawings = map[string][]drawing{}
	}
	a.set.Drawings[a.symbol] = ds
}

// remember keeps the market's drawings as they are, for 撤销, before they
// change. Changes under one key in a row, as typing a text or dragging
// through colors, make one step.
func (a *application) remember(key string) {
	if key != "" && key == a.lastEdit {
		return
	}
	a.lastEdit = key
	a.pushUndo(cloneDrawings(a.set.Drawings[a.symbol]))
}

func (a *application) pushUndo(ds []drawing) {
	if len(a.undo) == undoLimit {
		a.undo = a.undo[1:]
	}
	a.undo, a.redo = append(a.undo, ds), nil
}

func (a *application) undoDrawings() { a.step(&a.undo, &a.redo) }
func (a *application) redoDrawings() { a.step(&a.redo, &a.undo) }

// step puts back the drawings from's last entry kept, keeping the present
// ones on to.
func (a *application) step(from, to *[][]drawing) {
	n := len(*from)
	if n == 0 {
		return
	}
	*to = append(*to, cloneDrawings(a.set.Drawings[a.symbol]))
	a.setDrawings((*from)[n-1])
	*from = (*from)[:n-1]
	a.lastEdit, a.creating = "", nil
	if a.drag == dragCreate || a.drag == dragDrawing {
		a.drag = dragNone
	}
	if a.selected() == nil {
		a.sel = 0
	}
	a.save()
}

// add keeps a new drawing and selects it.
func (a *application) add(d drawing) {
	a.remember("")
	a.setDrawings(append(a.set.Drawings[a.symbol], d))
	a.sel = d.ID
	a.save()
}

// finish keeps a drawing just drawn, selects it and goes back to the
// cursor, or keeps the tool in hand with 保持绘图模式 on.
func (a *application) finish(d drawing) {
	a.add(d)
	a.creating, a.drag, a.justDrawn = nil, dragNone, d.ID
	if !a.set.StayDrawing {
		a.tool = ""
	}
	a.editText = textFirst(d.Kind)
}

func (a *application) deleteSelected() {
	if a.selected() == nil {
		return
	}
	a.remember("")
	a.setDrawings(slices.DeleteFunc(a.set.Drawings[a.symbol], func(d drawing) bool { return d.ID == a.sel }))
	a.sel = 0
	a.save()
}

func (a *application) clearDrawings() {
	if len(a.set.Drawings[a.symbol]) > 0 {
		a.remember("")
	}
	delete(a.set.Drawings, a.symbol)
	a.sel, a.creating = 0, nil
	a.save()
}

// duplicate adds a copy of src, unlocked, three bars right of it and 16
// DIPs lower, and selects it.
func (a *application) duplicate(src drawing) (drawing, bool) {
	if !a.mapReady() {
		return drawing{}, false
	}
	d := cloneDrawing(src)
	d.ID, d.Locked = a.newID(), false
	d.Pts = a.mapper().move(src.Pts, 3, 16)
	if d.Kind == "avwap" {
		clampAVWAPAnchor(&d, a.mapper().bars)
	}
	a.add(d)
	return d, true
}

// copySelected keeps the selected drawing for Ctrl+V.
func (a *application) copySelected() {
	if d := a.selected(); d != nil {
		cp := cloneDrawing(*d)
		a.clip, a.clipSym = &cp, a.symbol
		a.publishUI()
	}
}

// pasteClip adds a copy of the copied drawing; pasting again steps on from
// the last copy. A copy stays on its market: another market's prices would
// put it out of sight.
func (a *application) pasteClip() {
	if a.clip == nil || a.clipSym != a.symbol {
		return
	}
	if d, ok := a.duplicate(*a.clip); ok {
		d.Pts = slices.Clone(d.Pts)
		a.clip = &d
	}
}

// drawInput takes the pointer for the drawings, before the chart pans or
// zooms: with a tool in hand a press places the next point (a drag places
// two), and with the cursor a press on a drawing selects it and drags it, or
// one of its points; a locked one stays put and the press pans the chart.
// It reports whether it took the event.
func (a *application) drawInput(ev ui.PointerEvent, inPlot bool) bool {
	if !a.mapReady() {
		return false
	}
	m := a.mapper()
	if a.measureInput(ev, inPlot, m) {
		return true
	}
	magnet, shift := a.set.Magnet != (ev.Mods&ui.Cmd != 0), ev.Mods&ui.Shift != 0
	snap := func() point { return m.snap(ev.X, ev.Y, magnet) }
	// aim is where the drawing's next point goes: as snap, or, with Shift
	// held, on a line from the point before across, down or at 45°.
	aim := func() point {
		if d := a.creating; d != nil && shift && (d.Kind == "path" || a.stage == 1 && angled(d.Kind)) {
			return m.angleSnap(d.Pts[a.stage-1], ev.X, ev.Y)
		}
		return snap()
	}

	switch ev.Kind {
	case ui.PointerPress:
		if ev.Button != 0 || !inPlot {
			return false
		}
		if a.tool == "brush" { // a stroke from the press, where the pointer goes
			d := a.newDrawing("brush", a.newID(), 0)
			d.Pts = []point{m.free(ev.X, ev.Y)}
			a.creating, a.sel = &d, 0
			a.drag, a.pressX, a.pressY, a.dragged = dragCreate, ev.X, ev.Y, false
			return true
		}
		if a.creating != nil {
			a.place(m, aim(), ev.X, ev.Y)
			a.drag, a.pressX, a.pressY, a.dragged = dragCreate, ev.X, ev.Y, false
			return true
		}
		if isPosition(a.tool) { // one click places the whole box
			a.finish(position(a.newDrawing(a.tool, a.newID(), 4), snap(), m))
			return true
		}
		if a.tool != "" {
			tool, _ := toolOf(a.tool)
			n := tool.points
			if n == manyPoints { // its first point, and the next following the pointer
				n = 2
			}
			d := a.newDrawing(a.tool, a.newID(), n)
			for i := range d.Pts {
				d.Pts[i] = snap()
			}
			if d.Kind == "avwap" {
				clampAVWAPAnchor(&d, m.bars)
			}
			if tool.points == 1 {
				a.finish(d)
				return true
			}
			a.creating, a.stage = &d, 1
			a.drag, a.pressX, a.pressY, a.dragged = dragCreate, ev.X, ev.Y, false
			return true
		}
		d, h := a.hitDrawing(m, ev.X, ev.Y)
		fresh := d != nil && d.ID == a.justDrawn
		a.justDrawn = 0
		if d == nil {
			a.sel = 0
			return false
		}
		a.sel = d.ID
		// Its settings, as TradingView opens them; not for the press that
		// comes on the click that just drew it, to drag it.
		if ev.Clicks >= 2 && !fresh {
			a.openDrawing(d.ID)
			return true
		}
		if a.drawingLocked(d) {
			return false
		}
		a.drag, a.handle, a.pressX, a.pressY = dragDrawing, h, ev.X, ev.Y
		a.orig, a.dragBefore = slices.Clone(d.Pts), cloneDrawings(a.set.Drawings[a.symbol])
	case ui.PointerMove:
		switch {
		case a.creating != nil && a.creating.Kind == "brush":
			if ev.Button != 0 { // let go somewhere we did not hear of
				a.endStroke()
				return true
			}
			d := a.creating
			lx, ly := m.xy(d.Pts[len(d.Pts)-1])
			if math.Hypot(float64(ev.X-lx), float64(ev.Y-ly)) >= 4 {
				d.Pts = append(d.Pts, m.free(ev.X, ev.Y))
			}
		case a.creating != nil:
			if a.drag == dragCreate && ev.Button == 0 && math.Hypot(float64(ev.X-a.pressX), float64(ev.Y-a.pressY)) > 4 {
				a.dragged = true
			}
			pt := aim()
			for i := a.stage; i < len(a.creating.Pts); i++ {
				a.creating.Pts[i] = pt
			}
		case a.drag == dragDrawing:
			if ev.Button != 0 { // let go somewhere we did not hear of
				a.endDrag()
				return true
			}
			a.dragTo(m, ev.X, ev.Y, magnet, shift)
		default:
			return false
		}
	case ui.PointerRelease, ui.PointerCancel:
		switch {
		case a.creating != nil && a.creating.Kind == "brush":
			if d := a.creating; ev.Kind != ui.PointerCancel {
				d.Pts = append(d.Pts, m.free(ev.X, ev.Y))
			}
			a.endStroke()
		case a.creating != nil && a.drag == dragCreate:
			a.drag = dragNone
			if a.dragged { // drawn by dragging: letting go places the point
				a.place(m, aim(), ev.X, ev.Y)
			}
		case a.drag == dragDrawing:
			a.endDrag()
		default:
			return false
		}
	default:
		return false
	}
	return true
}

// endStroke keeps the brush stroke drawn, or drops a tap, which leaves no
// stroke.
func (a *application) endStroke() {
	d := a.creating
	if m := a.mapper(); len(d.Pts) >= 2 {
		x0, y0 := m.xy(d.Pts[0])
		x1, y1 := m.xy(d.Pts[len(d.Pts)-1])
		if len(d.Pts) == 2 && math.Hypot(float64(x1-x0), float64(y1-y0)) < 4 {
			d.Pts = d.Pts[:1]
		}
	}
	if len(d.Pts) < 2 {
		a.creating, a.drag = nil, dragNone
		return
	}
	a.finish(*d)
}

// place puts the drawing's next point at pt, the pointer at x, y, and
// keeps it once it has all. A path takes points till a click on its last
// (a double click's second), Enter or Escape ends it.
func (a *application) place(m mapper, pt point, x, y float32) {
	d := a.creating
	if d.Kind == "path" {
		lx, ly := m.xy(d.Pts[a.stage-1])
		if math.Hypot(float64(x-lx), float64(y-ly)) <= handleRadius+3 {
			a.endPath()
			return
		}
		d.Pts[a.stage] = pt
		d.Pts = append(d.Pts, pt) // the next, following the pointer
		a.stage++
		return
	}
	for i := a.stage; i < len(d.Pts); i++ {
		d.Pts[i] = pt
	}
	if a.stage++; a.stage == len(d.Pts) {
		a.finish(*d)
	}
}

// endPath keeps the path being drawn up to the point placed last, or drops
// it with one point only.
func (a *application) endPath() {
	d := a.creating
	d.Pts = d.Pts[:a.stage]
	if len(d.Pts) < 2 {
		a.creating, a.drag = nil, dragNone
		return
	}
	a.finish(*d)
}

// dragTo moves the selected drawing's point being dragged to x, y, or the
// whole drawing by whole bars along and as far up or down as the pointer
// went. With shift, an end of a line stays across, down or at 45° from the
// other.
func (a *application) dragTo(m mapper, x, y float32, magnet, shift bool) {
	d := a.selected()
	if d == nil || a.drawingLocked(d) {
		a.drag = dragNone
		return
	}
	if a.handle >= 0 && d.Kind != "brush" { // a stroke's ends move it whole
		pt := m.snap(x, y, magnet)
		if shift && a.handle < 2 && angled(d.Kind) {
			pt = m.angleSnap(d.Pts[1-a.handle], x, y)
		}
		grips(d)[a.handle].set(d, pt)
		if d.Kind == "avwap" {
			clampAVWAPAnchor(d, m.bars)
		}
		if isPosition(d.Kind) {
			fixPosition(d)
			a.publishUI()
		}
		return
	}
	bars := int(math.Round(float64((x - a.pressX) / m.v.spacing)))
	copy(d.Pts, m.move(a.orig, bars, y-a.pressY))
	if d.Kind == "avwap" {
		clampAVWAPAnchor(d, m.bars)
	}
}

// endDrag ends a drag of a drawing: one step to undo, when it moved.
func (a *application) endDrag() {
	a.drag = dragNone
	if d := a.selected(); d != nil && !slices.Equal(d.Pts, a.orig) {
		a.pushUndo(a.dragBefore)
		a.lastEdit = ""
	}
	a.dragBefore = nil
	a.save()
}

// toolsFoldW is the corner the folded column leaves at the window's bottom
// left, the button bringing it back in it.
const toolsFoldW = 26

// foldLeftIcon and foldRightIcon are the « and », folding the column of
// drawing tools away, and out again.
var (
	foldLeftIcon  = svg("<path d='M7.6 3.5 3.6 8l4 4.5'/><path d='M12.2 3.5 8.2 8l4 4.5'/>")
	foldRightIcon = svg("<path d='M8.4 3.5 12.4 8l-4 4.5'/><path d='M3.8 3.5 7.8 8l-4 4.5'/>")
)

// toolsToggle folds the column of drawing tools away, or out again: the «
// at the column's foot, on the range bar's row in the window's bottom left
// corner. Folded, the bar of favorites, the drawings and
// their keys still work; a tool taken up keeps the column as it is. The
// caller places it: the column's foot, or the corner it leaves.
func (a *application) toolsToggle(t *ui.Theme, k palette) ui.Element {
	shown := a.set.DrawTools
	tip, icon := "画图工具栏：收起", foldLeftIcon
	if !shown {
		tip, icon = "画图工具栏：展开", foldRightIcon
	}
	b := ui.ButtonBase().Key("tools-toggle").Style(s.Height(bottomBarH), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).
		Label(lang.T(tip)).Tooltip(lang.T(tip))
	ink := t.TextMuted
	b.Group().Style(s.Hover(s.Background(k.hover)))
	b.Children(func() {
		ui.Icon(icon).Style(s.Width(14), s.Height(14), s.TextColor(ink))
	})
	b.OnClick(func() {
		a.set.DrawTools = !shown
		a.save()
	})
	return b
}

// toolsColumn is the column of drawing tools on the left of the chart.
func (a *application) toolsColumn(t *ui.Theme, k palette) {
	type railState struct {
		tool, favorites                                   string
		last                                              [5]string
		creating, magnet, stay, hidden, locked, fav, tree bool
	}
	state := modelValue(a, func() railState {
		return railState{
			tool: a.tool, favorites: strings.Join(a.set.FavTools, "|"),
			last:     [5]string{a.set.LineTool, a.set.ProjTool, a.set.BrushTool, a.set.FibTool, a.set.TextTool},
			creating: a.activeCell().creating != nil, magnet: a.set.Magnet, stay: a.set.StayDrawing,
			hidden: a.set.HideDrawings, locked: a.set.LockDrawings, fav: a.set.FavBar, tree: a.treeOpen,
		}
	})
	panel(ui.Column().Key("tools-rail"), k).Style(s.Width(toolsW), s.Height(s.Fill), s.NoShrink(true)).Children(func() {
		ui.ScrollView().Key("tools").Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.DynamicOn(state.Get, func(railState) { a.toolControls(t, k) })
		})
		a.toolsToggle(t, k).Style(s.Width(s.Fill))
	})
}

func (a *application) toolControls(t *ui.Theme, k palette) {
	c := ui.Current()
	ui.Column().Style(s.Width(s.Fill), s.Padding(6, 0), s.Align(s.Center)).Children(func() {
		toolButton(t, k, "tool-cursor", "光标", cursorIcon, a.tool == "" && a.creating == nil).OnClick(func() {
			a.pickTool("")
		})
		for _, group := range [][]string{
			{"trend", "channel"},
			{"rect", "brush"},
			{"fib", "long"},
			{"text"},
		} {
			toolSeparator(k)
			for _, kind := range group {
				if g, ok := a.groupOf(kind); ok {
					a.groupButton(t, k, g)
				} else {
					tl, _ := toolOf(kind)
					a.toolWithStar(t, k, tl)
				}
			}
		}
		toolSeparator(k)
		ruler, _ := starToolOf("measure")
		a.toolWithStar(t, k, ruler).Tooltip(lang.T("测量（光标下按住 Shift 拖动也行）"))
		toolSeparator(k)
		favTip := "常用工具栏：显示（工具上点 ☆ 加入）"
		if a.set.FavBar {
			favTip = "常用工具栏：隐藏"
		}
		fb := toolButton(t, k, "tool-favbar", "常用工具栏", starIcon, a.set.FavBar).Tooltip(lang.T(favTip) + "\n" + lang.T("右键可固定到顶栏"))
		fb.ContextMenu(a.favPlaceMenu)
		fb.OnClick(func() {
			a.set.FavBar = !a.set.FavBar
			a.save()
		})
		magnetTip := "磁吸：关"
		if a.set.Magnet {
			magnetTip = "磁吸：开（靠近时吸到开高低收）"
		}
		magnetTip = lang.T(magnetTip) + "\n" + lang.T("按住 ⌘ / Ctrl 临时切换磁吸")
		toolButton(t, k, "tool-magnet", "磁吸", magnetIcon, a.set.Magnet).Tooltip(magnetTip).OnClick(func() {
			a.set.Magnet = !a.set.Magnet
			a.save()
		})
		stayTip := "保持绘图模式：关（画完一条回到光标）"
		if a.set.StayDrawing {
			stayTip = "保持绘图模式：开（画完接着画，Esc 退出）"
		}
		toolButton(t, k, "tool-stay", "保持绘图模式", stayIcon, a.set.StayDrawing).Tooltip(lang.T(stayTip)).OnClick(func() {
			a.set.StayDrawing = !a.set.StayDrawing
			a.save()
		})
		lockTip, lockIco := "锁定全部画线：关", unlockIcon
		if a.set.LockDrawings {
			lockTip, lockIco = "锁定全部画线：开（都拖不动）", lockIcon
		}
		toolButton(t, k, "tool-lock-all", "锁定全部画线", lockIco, a.set.LockDrawings).Tooltip(lang.T(lockTip)).OnClick(func() {
			a.set.LockDrawings = !a.set.LockDrawings
			if a.set.LockDrawings && a.drag == dragDrawing {
				a.endDrag()
			}
			a.save()
		})
		eye := eyeIcon
		if a.set.HideDrawings {
			eye = eyeOffIcon
		}
		toolButton(t, k, "tool-hide", "隐藏画线", eye, a.set.HideDrawings).OnClick(func() {
			a.set.HideDrawings = !a.set.HideDrawings
			a.sel, a.creating = 0, nil
			a.save()
		})
		toolButton(t, k, "tool-tree", "对象树", layersIcon, a.treeOpen).Tooltip(lang.T("对象树：图上的指标、画线和警报（Alt+O）")).OnClick(func() {
			a.openTree()
		})
		armed := ui.NewSignal(false)
		var cancel func()
		ui.OnCleanup(func() {
			if cancel != nil {
				cancel()
			}
		})
		trash := toolButton(t, k, "tool-trash", "删除全部画线", trashIcon, false)
		trash.Style(s.When(armed, s.Background(k.down.Alpha(.25)))).Tooltip(func() string {
			if armed.Get() {
				return lang.T("再点一次，删除这个交易对的全部画线")
			}
			return lang.T("删除全部画线")
		})
		trash.OnClick(func() {
			if cancel != nil {
				cancel()
			}
			if armed.Peek() {
				a.clearDrawings()
				a.trashArmed = time.Time{}
				armed.Set(false)
			} else if len(a.set.Drawings[a.symbol]) > 0 {
				a.trashArmed = c.Now()
				armed.Set(true)
				cancel = c.After(3*time.Second, func() { armed.Set(false); a.trashArmed = time.Time{} })
			}
		})
	})
}

func toolSeparator(k palette) {
	ui.Box().Style(s.Width(30), s.Height(1), s.NoShrink(true), s.Margin(1, 0), s.Background(k.line))
}

// groupButton is g in the column: the tool of it taken up last, and, from
// the corner, a menu of them all, each with its star.
func (a *application) groupButton(t *ui.Theme, k palette, g toolGroup) {
	shown, _ := toolOf(g.tools[0])
	if slices.Contains(g.tools, *g.last) {
		shown, _ = toolOf(*g.last)
	}
	ui.Box().Key(g.key+"-tools").Style(s.Width(toolBtn), s.Height(toolBtn), s.NoShrink(true)).Children(func() {
		a.toolWithStar(t, k, shown)
		more := ui.ButtonBase().Key(g.key+"-tools-more").Style(s.Position(s.Absolute), s.Right(-6), s.Bottom(-2), s.Width(14), s.Height(14), s.Align(s.Center), s.Justify(s.Center), s.Radius(3), s.Cursor(s.CursorPointer)).Label(lang.T(g.more)).Tooltip(lang.T(g.tip))
		col := t.TextMuted
		more.Group().Style(s.Hover(s.Background(k.hover)))
		if *g.menu {
			more.Style(s.Background(k.hover))
			col = t.Text
		}
		more.Children(func() {
			ui.Icon(moreIcon).Style(s.Width(14), s.Height(14), s.TextColor(col), s.GroupHover(s.TextColor(t.Text)))
		})
		more.OnClick(func() {
			a.setPopup(g.menu, !*g.menu)
		})
		ui.Popover(more, a.popup(g.menu), func(panel ui.Element) {
			ui.Column().Style(s.Width(184), s.Padding(4), s.Gap(2)).Children(func() {
				for _, kind := range g.tools {
					tl, _ := toolOf(kind)
					row := ui.Row().Key(g.key+"-tool-"+kind).Style(s.Width(s.Fill), s.Height(32), s.Padding(0, 4, 0, 10), s.Gap(10), s.Align(s.Center), s.Radius(4), s.Cursor(s.CursorPointer)).Label(lang.T(tl.label))
					ink := t.Text
					switch {
					case a.tool == kind:
						row.Style(s.Background(k.chosen))
						ink = k.accent
					default:
						row.Style(s.Hover(s.Background(k.hover)))
					}
					row.Children(func() {
						ui.Icon(tl.icon).Style(s.Width(18), s.Height(18), s.TextColor(ink))
						ui.Text(lang.T(tl.label)).Style(s.FontSize(13), s.TextColor(ink), s.Grow(1), s.SingleLine(true))
						fav := a.isFav(kind)
						label, icon, scol := lang.T("加入常用工具栏"), starIcon, t.TextMuted
						if fav {
							label, icon, scol = lang.T("从常用工具栏移除"), starFillIcon, s.Hex("#f0b90b")
						}
						star := ui.ButtonBase().Key(g.key+"-star-"+kind).Style(s.Width(24), s.Height(24), s.Align(s.Center), s.Justify(s.Center), s.Radius(4), s.Cursor(s.CursorPointer)).
							Label(label + " " + lang.T(tl.label)).Tooltip(label)
						star.Style(s.Hover(s.Background(k.hover)))
						star.Children(func() {
							ui.Icon(icon).Style(s.Width(13), s.Height(13), s.TextColor(scol))
						}).OnClick(func() {
							a.toggleFav(kind)
						})
					})
					row.OnClick(func() {
						a.setPopup(g.menu, false)
						if a.tool != kind { // the menu takes a tool up, never puts it down
							a.pickTool(kind)
						}
					})
				}
			})
		})
	})
}

func toolButton(t *ui.Theme, k palette, key, tip string, icon *ui.SVG, on bool) ui.Element {
	tip = lang.T(tip)
	b := ui.ButtonBase().Key(key).Style(s.Width(toolBtn), s.Height(toolBtn), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Radius(6), s.Cursor(s.CursorPointer)).Label(tip).Tooltip(tip)
	col := t.Text
	switch {
	case on:
		b.Style(s.Background(k.chosen))
		col = k.accent
	default:
		b.Style(s.Hover(s.Background(k.hover)))
	}
	return b.Children(func() {
		ui.Icon(fine(icon)).Style(s.Width(toolIcon), s.Height(toolIcon), s.TextColor(col))
	})
}

// barButton is an icon button of the drawing bar, named label, explained by tip.
func barButton(t *ui.Theme, k palette, key, label, tip string, icon *ui.SVG, on bool) ui.Element {
	b := ui.ButtonBase().Key(key).Style(s.Width(28), s.Height(28), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Radius(4), s.Cursor(s.CursorPointer)).Label(lang.T(label)).Tooltip(lang.T(tip))
	col := t.TextMuted
	switch {
	case on:
		b.Style(s.Background(k.chosen))
		col = k.accent
	default:
		b.Style(s.Hover(s.Background(k.hover)))
	}
	return b.Children(func() {
		ui.Icon(icon).Style(s.Width(16), s.Height(16), s.TextColor(col))
	})
}

// drawingBar floats over the chart while a drawing is selected.
func (a *application) drawingBar(t *ui.Theme, k palette) {
	d := a.selected()
	if d == nil || a.set.HideDrawings || a.creating != nil || !a.visible(d) {
		a.barFor = 0
		return
	}
	if a.barFor != d.ID { // another drawing, or the same one again: its edits make steps of their own
		a.barFor, a.lastEdit = d.ID, ""
	}
	cl := a.cell
	selection := modelValue(a, func() (current *drawing) {
		a.on(cl, func() { current = a.selected() })
		return
	})
	// Undo and dialog cancellation can replace the drawing under the same ID.
	// Bind controls to the drawing currently owned by this cell.
	ui.Box().Key("drawing-bar-area").Style(s.Position(s.Absolute), s.Top(58), s.Left(0), s.Right(0), s.Bottom(0)).PassThrough(true).Children(func() {
		a.floatingBar(t, k, "drawing", &a.set.DrawBarX, &a.set.DrawBarY, lang.T("按住拖动工具栏"), func(grip func()) {
			ui.DynamicOn(selection.Get, func(current *drawing) {
				if current != nil {
					tool, _ := toolOf(current.Kind)
					a.on(cl, func() { a.drawingBarItems(t, k, current, tool, grip) })
				}
			})
		})
	})
}

func (a *application) drawingBarItems(t *ui.Theme, k palette, d *drawing, tool drawTool, grip func()) {
	id := strconv.FormatInt(d.ID, 10)
	chart := a.cell.chartEl
	ui.Row().Key("drawing-bar").Style(s.MinHeight(38), s.MaxWidth(func() float32 { return max(0, chart.Size().Get().Width-axisW) }), s.Wrap(true), s.Padding(3, 6), s.Gap(4), s.Align(s.Center), s.Radius(6), s.Background(k.field), s.BorderWidth(1), s.BorderColor(k.line), s.Shadow(s.BoxShadow{X: 0, Y: 4, Blur: 14, Spread: 0, Color: s.RGBA(0, 0, 0, 0.25)})).Children(func() {
		grip()
		ui.Text(lang.T(tool.label)).Style(s.FontSize(12), s.TextColor(t.TextMuted), s.Padding(0, 6, 0, 4), s.SingleLine(true))
		if d.Kind != "range" && !isPosition(d.Kind) { // those take the up and down colors
			a.drawingColorControl(t, k, "画线颜色", drawColor(d, k), func(h hexColor) {
				a.remember("color:" + id)
				d.Color = h
				a.save()
			}, true, nil).Tooltip(lang.T("颜色"))
		}
		switch d.Kind {
		case "text", "callout", "arrow_up", "arrow_down":
			pValue := ui.NewSignal(d.Text)
			in := ui.TextInput(pValue).OnChange(func() { a.remember("text:" + id); d.Text = pValue.Peek(); a.save() }).Placeholder(lang.T("文字"))
			in.Key("drawing-text").Style(s.Width(150), s.FontSize(13)).Label(lang.T("文字内容"))
			if a.editText {
				in.Focus()
				a.editText = false
			}
			sizes, size, tip := drawTextSizes, int(textSize(d)), "文字大小"
			if _, arrow := arrowKind(d.Kind); arrow {
				sizes, size, tip = arrowSizes, int(arrowSize(d)), "箭头大小"
			}
			a.dropdown(tip, sizes, strconv.Itoa(size), func(v string) {
				a.remember("")
				d.Size, _ = strconv.ParseFloat(v, 64)
				a.save()
			}).Style(s.Width(76), s.MinWidth(76)).Tooltip(lang.T(tip)) // Select keeps 140 at least otherwise
		case "range":
		case "long", "short":
			// Readers outlive the bar until it rebuilds: deleting the drawing
			// publishes while d still points at its old place in the list.
			cl, did := a.cell, d.ID
			ratio := modelValue(a, func() (text string) {
				a.on(cl, func() {
					if cur := a.drawingByID(did); cur != nil {
						text = ratioText(cur)
					}
				})
				return
			})
			ui.Text(ratio.Get).Style(s.FontSize(12), s.TextColor(t.Text), s.FontWeight(600), s.Margin(0, 6))
			// The account and the risk size the position the box reads out.
			for _, f := range []numField{
				{"account", "账户金额", "账户里有多少钱（按报价币计）", "账户", &a.accountPick, account(d), 1, 1e12, 100, func(v float64) { d.Account = v }},
				riskField(d, &a.riskPick),
			} {
				ui.Text(lang.T(f.unit)).Style(s.FontSize(12), s.TextColor(t.TextMuted), s.Margin(0, 0, 0, 6), s.SingleLine(true))
				pValue := ui.NewSignal(f.cur)
				ui.NumberInput(pValue, f.lo, f.hi, f.step).OnChange(func() {
					if !a.drawingLocked(d) {
						a.remember(f.key + ":" + id)
						f.set(pValue.Peek())
						a.save()
					}
				}).Key("position-"+f.key).Style(s.Width(150), s.NoShrink(true)).ReadOnly(a.drawingLocked(d)).Label(lang.T(f.name)).Tooltip(lang.T(f.tip))
			}
		default:
			a.drawingWidth(t, k, d)
			a.dropdown("画线线型", lineStyles, strconv.Itoa(d.Style), func(v string) {
				a.remember("")
				d.Style, _ = strconv.Atoi(v)
				a.save()
			}).Style(s.Width(84), s.MinWidth(84)).Tooltip(lang.T("线型"))
			if d.Kind == "path" {
				for _, end := range []struct {
					name       string
					value      *tri
					start, def bool
				}{{"起点", &d.StartHead, true, false}, {"终点", &d.EndHead, false, true}} {
					a.drawingEndpoint(t, k, "drawing-"+end.name, end.name, end.value, end.def, end.start, func(on bool) {
						a.remember("")
						*end.value = triOf(on)
						a.save()
					})
				}
			}
		}
		if d.Kind == "hline" || d.Kind == "hray" {
			step := math.Pow(10, -float64(a.chartDecimals(d.Pts[0].P)))
			pValue := ui.NewSignal(d.Pts[0].P)
			ui.NumberInput(pValue, -1e15, 1e15, step).OnChange(func() {
				if !a.drawingLocked(d) {
					a.remember("price:" + id)
					d.Pts[0].P = pValue.Peek()
					a.save()
				}
			}).Key("drawing-price").Style(s.Width(170)).ReadOnly(a.drawingLocked(d)).Label(lang.T("价格")).Tooltip(lang.T("价格"))
		}
		if d.Kind == "avwap" {
			cur := strconv.FormatFloat(d.BandMult, 'f', -1, 64)
			a.dropdown("画线标准差", avwapBands, cur, func(v string) {
				a.remember("")
				d.BandMult, _ = strconv.ParseFloat(v, 64)
				a.save()
			}).Style(s.Width(80), s.MinWidth(80)).Tooltip(lang.T("标准差倍数"))
		}
		barButton(t, k, "drawing-settings", "画线设置", "设置（双击画线也能打开）", gearIcon, false).OnClick(func() {
			id := d.ID
			a.openDrawing(id)
		})
		barButton(t, k, "drawing-copy", "复制画线", lang.F("复制一份（%sC、%sV）", cmdKey, cmdKey), copyIcon, false).OnClick(func() {
			a.duplicate(*d)
			return // d now points into the list before the copy was added
		})
		lockLabel, lockTip, icon := "锁定画线", "锁定：不能再拖动", unlockIcon
		if d.Locked {
			lockLabel, lockTip, icon = "解锁画线", "已锁定，点一下解锁", lockIcon
		}
		barButton(t, k, "drawing-lock", lockLabel, lockTip, icon, d.Locked).OnClick(func() {
			a.remember("")
			d.Locked = !d.Locked
			a.save()
		})
		barButton(t, k, "drawing-delete", "删除画线", "删除（Delete）", trashIcon, false).OnClick(func() {
			a.deleteSelected()
		})
	})
}

func (a *application) drawingWidth(t *ui.Theme, k palette, d *drawing) {
	width := modelValue(a, func() float64 { return float64(lineWidth(d)) })
	choice := ui.SelectBase(width)
	choice.Trigger.Key("drawing-width").Label(lang.T("线宽")).Tooltip(lang.T("线宽")).
		Style(s.Width(72), s.Height(28), s.NoShrink(true), s.Padding(0, 8), s.Gap(8), s.Align(s.Center), s.Justify(s.Center), s.Radius(4), s.Cursor(s.CursorPointer), s.Hover(s.Background(k.hover))).
		OnChange(func() {
			if w := width.Peek(); w != d.Width {
				a.remember("")
				d.Width = w
				a.save()
			}
		}).Children(func() {
		ui.Box().Style(s.Width(20), s.Height(func() float32 { return float32(width.Get()) }), s.Radius(2), s.Background(t.Text))
		ui.Text(func() string { return strconv.FormatFloat(width.Get(), 'f', -1, 64) + "px" }).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(t.Text), s.SingleLine(true))
	})
	choice.Popup(func(panel ui.Element) {
		panel.Style(s.Width(104), s.Padding(4, 0), s.Radius(6), s.Background(k.field), s.BorderWidth(1), s.BorderColor(k.line), s.Shadow(s.BoxShadow{X: 0, Y: 4, Blur: 14, Color: s.RGBA(0, 0, 0, 0.25)}))
		for _, w := range []float64{1, 2, 3, 4} {
			label := strconv.FormatFloat(w, 'f', -1, 64) + "px"
			choice.Item(w).Label(label).Style(s.Width(s.Fill), s.Height(36), s.Padding(0, 14), s.Gap(12), s.Align(s.Center), s.Cursor(s.CursorPointer), s.TextColor(t.Text), s.Hover(s.Background(k.hover)), s.Focused(s.Background(k.hover)), s.Checked(s.Background(k.chosen))).Children(func() {
				ui.Box().Style(s.Width(20), s.Height(float32(w)), s.Radius(2), s.Background(t.Text))
				ui.Text(label).Style(s.FontSize(14), s.FontWeight(600), s.SingleLine(true))
			})
		}
	})
}

// drawingShortcuts: Escape puts the tool down, drops what is half drawn (a
// path is kept as far as it was placed) and unselects; Enter ends a path;
// Delete and Backspace delete the selected drawing; Cmd+Z, Cmd+Y, Cmd+C
// and Cmd+V (Ctrl on Windows) undo, redo, copy and paste drawings. A text
// input with the focus takes all of those keys first, so typing edits text.
func (a *application) drawingShortcuts() {
	// The search box edits with these keys, as a field does.
	if a.modalOpen() || a.typing() {
		return
	}
	if (a.creating != nil || a.tool != "" || a.sel != 0 || a.ruler.state != rulerOff) && !a.replay.picking {
		ui.Shortcut(0, ui.KeyEscape, func() {
			defer a.publishUI()
			a.clearRuler()
			if d := a.creating; d != nil && d.Kind == "path" { // kept as far as it was placed
				a.endPath()
			}
			a.creating, a.tool, a.sel = nil, "", 0
			if a.drag == dragCreate || a.drag == dragDrawing {
				a.drag = dragNone
			}
		})
	}
	if d := a.creating; d != nil && d.Kind == "path" {
		ui.Shortcut(0, ui.KeyEnter, a.endPath)
	}
	if a.sel != 0 {
		ui.Shortcut(0, ui.KeyDelete, a.deleteSelected)
		ui.Shortcut(0, ui.KeyBackspace, a.deleteSelected)
	}
	if len(a.undo) > 0 {
		ui.Shortcut(ui.Cmd, ui.KeyZ, a.undoDrawings)
	}
	if len(a.redo) > 0 {
		ui.Shortcut(ui.Cmd, ui.KeyY, a.redoDrawings)
		ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyZ, a.redoDrawings)
	}
	if a.sel != 0 {
		ui.Shortcut(ui.Cmd, ui.KeyC, a.copySelected)
	}
	if a.clip != nil && a.clipSym == a.symbol {
		ui.Shortcut(ui.Cmd, ui.KeyV, a.pasteClip)
	}
}
