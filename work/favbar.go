package main

import (
	"math"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
)

// The bar of favorite drawing tools, after TradingView's: the tools starred
// in the column on the left, on a bar that floats over the chart where it
// is dragged by its grip, so that they are at hand where the drawing is.

var (
	starIcon     = svg("<path d='M8 1.8l1.9 3.9 4.2.6-3 3 .7 4.2L8 11.5l-3.8 2 .7-4.2-3-3 4.2-.6z'/>")
	starFillIcon = svg("<path d='M8 1.8l1.9 3.9 4.2.6-3 3 .7 4.2L8 11.5l-3.8 2 .7-4.2-3-3 4.2-.6z' fill='currentColor'/>")
	gripIcon     = svg("<circle cx='6' cy='4' r='.9' fill='currentColor'/><circle cx='10' cy='4' r='.9' fill='currentColor'/><circle cx='6' cy='8' r='.9' fill='currentColor'/><circle cx='10' cy='8' r='.9' fill='currentColor'/><circle cx='6' cy='12' r='.9' fill='currentColor'/><circle cx='10' cy='12' r='.9' fill='currentColor'/>")
)

const (
	favTradeW = 54 // the 交易 button after the last drawing tool
	favGrip   = 20
)

func (a *application) isFav(kind string) bool { return slices.Contains(a.set.FavTools, kind) }

// toggleFav stars a tool, or takes its star away. The bar keeps the order
// of the column.
func (a *application) toggleFav(kind string) {
	if a.isFav(kind) {
		a.set.FavTools = slices.DeleteFunc(slices.Clone(a.set.FavTools), func(k string) bool { return k == kind })
	} else {
		var out []string
		for _, tl := range starTools {
			if tl.kind == kind || a.isFav(tl.kind) {
				out = append(out, tl.kind)
			}
		}
		a.set.FavTools = out
		a.set.FavBar = true
	}
	a.save()
}

// favSize is the bar's width and height.
func (a *application) favSize() (float32, float32) {
	return 10 + favGrip + float32(len(a.set.FavTools))*(toolBtn+2) + 2 + favTradeW, toolBtn + 8
}

// favRoom is how far across and down the charts the bar's top left can go:
// off the price axis and the time axis on the right and at the bottom.
func (a *application) favRoom() (float32, float32) {
	w, h := a.favSize()
	return max(a.area.W-axisW-w, 0), max(a.area.H-timeH-h, 0)
}

// favAt is the bar's top left in the chart, on whole DIPs so its icons draw
// as sharp as the tools' column.
func (a *application) favAt() (float32, float32) {
	x, y := a.favSpot()
	return float32(math.Round(float64(x))), float32(math.Round(float64(y)))
}

// favSpot is where the bar goes. When the docked Order Book panel narrows the
// chart and the bar is kept near its top-right default, step it visually below
// the chart legend without mutating FavX/FavY so it returns to the top-right
// corner once the panel closes.
func (a *application) favSpot() (float32, float32) {
	rw, rh := a.favRoom()
	x, y := float32(a.set.FavX)*rw, float32(a.set.FavY)*rh
	if !a.set.OrderBook && !a.set.GEX || a.set.FavY > 0.05 || a.area.W <= 0 || len(a.cells) == 0 {
		return x, y
	}
	w, h := a.favSize()
	n := a.shownCells()
	cells := a.cells[:n]
	if a.maxed >= 0 && a.maxed < n {
		cells = a.cells[a.maxed : a.maxed+1]
	}
	for _, cl := range cells {
		lb, bounds := cl.legendBox, cl.bounds
		if cl.chartEl.Valid() {
			bounds = cl.chartEl.Bounds()
		}
		if lb.W <= 0 || lb.H <= 0 || bounds.W <= 0 {
			continue
		}
		lx := lb.X + bounds.X - a.area.X
		ly := lb.Y + bounds.Y - a.area.Y
		if ly > 40 {
			continue
		}
		if x < lx+lb.W+8 && x+w > lx-4 && y < ly+lb.H+6 && y+h > ly {
			y = min(max(y, ly+lb.H+6), rh)
		}
	}
	return x, y
}

// moveFav moves the bar by dx, dy, keeping it on the chart.
func (a *application) moveFav(dx, dy float32) {
	rw, rh := a.favRoom()
	x, y := a.favAt()
	dropAt(&a.set.FavX, &a.set.FavY, x, y, dx, dy, rw, rh)
}

// dropAt moves a dragged bar's top left x, y by dx, dy, keeping it in the
// room rw × rh it may travel, and keeps it in fx, fy as fractions of that
// room: the bar holds its place as the window resizes.
func dropAt(fx, fy *float64, x, y, dx, dy, rw, rh float32) {
	x, y = min(max(x+dx, 0), rw), min(max(y+dy, 0), rh)
	if rw > 0 {
		*fx = float64(x / rw)
	}
	if rh > 0 {
		*fy = float64(y / rh)
	}
}

// dragGrip is the handle a bar floating over the charts is dragged by: move
// takes each step of the drag, and the drop is saved.
func (a *application) dragGrip(t *ui.Theme, k palette, key, label, tip string, w, h, icon float32, move func(dx, dy float32)) ui.Element {
	grip := ui.Box().Key(key).Style(s.Width(w), s.Height(h), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Radius(4), s.Cursor(s.CursorGrab)).Label(label).Tooltip(tip)
	grip.Style(s.Hover(s.Background(k.hover)), s.Pressed(s.Background(k.hover)))
	grip.Children(func() {
		ui.Icon(gripIcon).Style(s.Width(icon), s.Height(icon), s.TextColor(t.TextMuted))
	})
	onHandleDrag(grip, move, a.save, nil)
	return grip
}

// floatingBar lays out a toolbar over the chart, sized to its controls,
// where it was dragged: fx, fy are fractions of the room it leaves in the
// chart, off the price axis and clear of the time axis, the default (0.5, 1)
// docking it bottom-centre. Spacers growing fx : 1-fx and fy : 1-fy place it,
// so it keeps its spot as its controls come and go; what they took is the
// room a drag moves it in. bar lays the bar out, putting grip, its handle
// labelled label, first.
func (a *application) floatingBar(t *ui.Theme, k palette, key string, fx, fy *float64, label string, bar func(grip func())) {
	pos := modelValue(a, func() ui.Point { return ui.Point{X: float32(*fx), Y: float32(*fy)} })
	var left, right, top, bottom ui.Element
	grip := func() {
		a.dragGrip(t, k, key+"-grip", label, lang.T("按住拖动工具栏"), 14, 30, 13, func(dx, dy float32) {
			l, r, tp, b := left.Bounds(), right.Bounds(), top.Bounds(), bottom.Bounds()
			dropAt(fx, fy, l.W, tp.H, dx, dy, l.W+r.W, tp.H+b.H)
			pos.Set(ui.Point{X: float32(*fx), Y: float32(*fy)}) // the others follow at the drop, as saving publishes
		})
	}
	ui.Column().Key(key+"-lane").Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(axisW), s.Bottom(timeH+12)).PassThrough(true).Children(func() {
		top = ui.Box().Key(key + "-top").Style(s.Grow(func() float32 { return pos.Get().Y })).PassThrough(true)
		ui.Row().Key(key + "-row").PassThrough(true).Children(func() {
			left = ui.Box().Key(key + "-left").Style(s.Grow(func() float32 { return pos.Get().X })).PassThrough(true)
			bar(grip)
			right = ui.Box().Key(key + "-right").Style(s.Grow(func() float32 { return 1 - pos.Get().X })).PassThrough(true)
		})
		bottom = ui.Box().Key(key + "-bottom").Style(s.Grow(func() float32 { return 1 - pos.Get().Y })).PassThrough(true)
	})
}

// favOn is whether the bar shows, wherever it sits: switched on, with tools,
// the drawings not hidden.
func (a *application) favOn() bool {
	return a.set.FavBar && len(a.set.FavTools) > 0 && !a.set.HideDrawings
}

// favShown is whether the bar floats over the charts: on, not kept in the
// top bar, over the active chart's bars.
func (a *application) favShown() bool {
	return a.favOn() && !a.set.FavTop && a.area.W > axisW && len(a.activeCell().bars) > 0
}

// favRect is the bar in the window, as the last frame laid the charts out;
// empty while it does not show.
func (a *application) favRect() ui.Rect {
	if !a.favShown() {
		return ui.Rect{}
	}
	x, y := a.favAt()
	w, h := a.favSize()
	return ui.Rect{X: a.area.X + x, Y: a.area.Y + y, W: w, H: h}
}

// favBar floats over the charts while it is shown and has tools, one bar
// for them all.
func (a *application) favBar(t *ui.Theme, k palette) {
	if !a.favShown() {
		return
	}
	position := func() ui.Point { x, y := a.favAt(); return ui.Point{X: x, Y: y} }
	pos := modelValue(a, position)
	bar := ui.Row().Key("fav-bar").Style(s.Position(s.Absolute), ui.LivePose(func() s.Transform { p := pos.Get(); return s.Transform{X: p.X, Y: p.Y} }), s.Height(toolBtn+8), s.Padding(0, 4), s.Gap(2), s.Align(s.Center), s.Radius(7), s.Background(k.field), s.BorderWidth(1), s.BorderColor(k.line), s.Shadow(s.BoxShadow{X: 0, Y: 4, Blur: 14, Spread: 0, Color: s.RGBA(0, 0, 0, 0.22)})).Label(lang.T("常用工具栏"))
	type placement struct {
		size   ui.Size
		legend int
	}
	ui.Watch(func() placement { return placement{bar.Size().Get(), a.legendLayout.Get()} }, func(_, _ placement) { pos.Set(position()) })
	bar.Children(func() {
		a.dragGrip(t, k, "fav-grip", lang.T("拖动常用工具栏"), lang.T("按住拖动，右键可固定到顶栏"), favGrip, toolBtn, 17, func(dx, dy float32) { a.moveFav(dx, dy); pos.Set(position()) }).
			ContextMenu(a.favPlaceMenu)
		a.favButtons(t, k, toolBtn, toolIcon, favTradeW) // as large as the tools' column
	})
}

// favTopBar is the bar kept in the top bar, after the drawings' undo and
// redo, while FavTop says so.
func (a *application) favTopBar(t *ui.Theme, k palette) {
	if !a.favOn() || !a.set.FavTop {
		return
	}
	divider(k)
	ui.Row().Key("fav-top").Style(s.NoShrink(true), s.Gap(2), s.Margin(0, 6), s.Align(s.Center)).Label(lang.T("常用工具栏")).Children(func() {
		a.favButtons(t, k, 28, 17, 46)
	})
}

// favPlaceMenu moves the bar between the charts and the top bar.
func (a *application) favPlaceMenu(m *ui.Menu) {
	label := "固定到顶栏"
	if a.set.FavTop {
		label = "改为浮在图表上"
	}
	m.Item(lang.T(label)).OnClick(func() {
		a.set.FavTop = !a.set.FavTop
		a.save()
	})
}

// favButtons are the bar's tools, size wide and high, and the trading
// shortcut after them, tradeW wide.
func (a *application) favButtons(t *ui.Theme, k palette, size, icon, tradeW float32) {
	selected := modelValue(a, func() string { return a.tool })
	for _, kind := range a.set.FavTools {
		tl, ok := starToolOf(kind)
		if !ok {
			continue
		}
		b := ui.ButtonBase().Key("fav-"+kind).Style(s.Width(size), s.Height(size), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Radius(5), s.Cursor(s.CursorPointer)).
			Label(lang.F("常用 %s", lang.T(tl.label))).Tooltip(lang.T(tl.label))
		on := func() bool { return selected.Get() == kind }
		b.Style(s.Hover(s.Background(k.hover)), s.When(on, s.Background(k.chosen)))
		glyph := tl.icon
		if icon >= toolIcon {
			glyph = fine(glyph)
		}
		b.Children(func() {
			ui.Icon(glyph).Style(s.Width(icon), s.Height(icon), s.TextColor(t.Text), s.When(on, s.TextColor(k.accent)))
		})
		b.ContextMenu(func(m *ui.Menu) {
			m.Item(lang.T("从常用工具栏移除")).OnClick(func() {
				a.toggleFav(kind)
			})
			a.favPlaceMenu(m)
		})
		b.OnClick(func() {
			a.pickTool(kind)
		})
	}
	// The trading shortcut sits after the last drawing tool (the
	// 空头盈亏比 button in the default layout), on the same bar.
	trade := ui.ButtonBase().Key("fav-real-trade").Style(s.Width(tradeW), s.Height(size), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Radius(5), s.Cursor(s.CursorPointer)).Label(lang.T("交易")).Tooltip(lang.T("显示真实交易工具栏"))
	on := modelValue(a, func() bool { return a.realTrade.On })
	trade.Style(s.Hover(s.Background(k.hover)), s.When(on, s.Background(k.chosen)))
	ink := s.When(on, s.TextColor(k.accent))
	trade.Children(func() {
		ui.Icon(liveTradeIcon).Style(s.Width(icon-4), s.Height(icon-4), s.TextColor(t.Text), ink)
		ui.Text(lang.T("交易")).Style(s.FontSize(10), s.FontWeight(600), s.TextColor(t.Text), ink, s.SingleLine(true))
	})
	trade.ContextMenu(a.favPlaceMenu)
	trade.OnClick(func() {
		a.showRealTradingToolbar()
		a.publishUI()
	})
}

// toolWithStar is a tool's button in the column, with, while the pointer
// is on it, a star that puts it on the bar of favorites or takes it off.
func (a *application) toolWithStar(t *ui.Theme, k palette, tl drawTool) (b ui.Element) {
	ui.Box().Key("tool-wrap-"+tl.kind).Group().Style(s.Width(toolBtn), s.Height(toolBtn), s.NoShrink(true)).Children(func() {
		b = toolButton(t, k, "tool-"+tl.kind, tl.label, tl.icon, a.tool == tl.kind)
		fav := a.isFav(tl.kind)
		label, icon, col := lang.T("加入常用工具栏"), starIcon, t.TextMuted
		if fav {
			label, icon, col = lang.T("从常用工具栏移除"), starFillIcon, s.Hex("#f0b90b")
		}
		b.ContextMenu(func(m *ui.Menu) {
			m.Item(label).OnClick(func() {
				a.toggleFav(tl.kind)
			})
		})
		star := ui.ButtonBase().Key("star-"+tl.kind).Style(s.Position(s.Absolute), s.Top(-3), s.Right(-5), s.Width(16), s.Height(16), s.Align(s.Center), s.Justify(s.Center), s.Radius(8), s.Cursor(s.CursorPointer)).Label(label + " " + lang.T(tl.label)).Tooltip(label)
		star.Children(func() {
			ui.Icon(icon).Style(s.Width(11), s.Height(11), s.TextColor(col))
		})
		star.Style(s.Invisible(true), s.GroupHover(s.Invisible(false)), s.FocusVisible(s.Invisible(false)))
		star.OnClick(func() {
			a.toggleFav(tl.kind)
		})
		b.OnClick(func() {
			a.pickTool(tl.kind)
		})
	})
	return b
}
