package main

import (
	"candle/lang"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *application) drawingEndpoint(t *ui.Theme, k palette, key, name string, head *tri, def, start bool, set func(bool)) {
	value := modelValue(a, func() bool { return head.on(def) })
	choice := ui.SelectBase(value)
	choice.Trigger.Key(key).Label(lang.T(name)).Tooltip(lang.T(name)).
		Style(s.Width(44), s.Height(28), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Radius(4), s.Cursor(s.CursorPointer), s.Hover(s.Background(k.hover))).
		OnChange(func() { set(value.Peek()) }).Children(func() {
		glyph := ui.Box().Style(s.Width(28), s.Height(16)).Draw(func(p *ui.Painter, r ui.Rect) {
			drawingEndpointGlyph(p, r, t.Text, value.Peek(), start)
		})
		ui.Effect(func() { value.Get(); glyph.Repaint() })
	})
	choice.Popup(func(panel ui.Element) {
		panel.Style(s.Width(110), s.Padding(4, 0), s.Radius(6), s.Background(k.field), s.BorderWidth(1), s.BorderColor(k.line))
		for _, on := range []bool{false, true} {
			label := lang.T("普通|端点")
			if on {
				label = lang.T("箭头")
			}
			choice.Item(on).Label(label).Style(s.Width(s.Fill), s.Height(36), s.Padding(0, 10), s.Gap(10), s.Align(s.Center), s.TextColor(t.Text), s.Cursor(s.CursorPointer), s.Hover(s.Background(k.hover)), s.Focused(s.Background(k.hover)), s.Checked(s.Background(k.chosen))).Children(func() {
				ui.Box().Style(s.Width(28), s.Height(16)).Draw(func(p *ui.Painter, r ui.Rect) { drawingEndpointGlyph(p, r, t.Text, on, start) })
				ui.Text(label).Style(s.FontSize(13), s.SingleLine(true))
			})
		}
	})
}

func drawingEndpointGlyph(p *ui.Painter, r ui.Rect, c s.Color, arrow, start bool) {
	x, y, direction := r.X+r.W-3, r.Y+r.H/2, float32(-1)
	if start {
		x, direction = r.X+3, 1
	}
	if arrow {
		p.Line(r.X+3, y, r.X+r.W-3, y, 1, c)
		strokeLine(p, x+direction*5, y-4, x, y, 1, c, lineSolid)
		strokeLine(p, x+direction*5, y+4, x, y, 1, c, lineSolid)
	} else {
		p.Line(x+direction*2, y, x+direction*(r.W-6), y, 1, c)
		p.Border(ui.Rect{X: x - 2, Y: y - 2, W: 4, H: 4}, c, 1, 2)
	}
}
