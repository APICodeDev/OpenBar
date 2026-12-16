package main

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
)

var drawingSwatches = [...][10]string{
	{"#FFFFFF", "#D1D4DC", "#B2B5BE", "#9598A1", "#787B86", "#5D606B", "#434651", "#2A2E39", "#131722", "#000000"},
	{"#F23645", "#FF9800", "#FFEB3B", "#4CAF50", "#089981", "#00BCD4", "#2962FF", "#673AB7", "#9C27B0", "#E91E63"},
	{"#FCCBCE", "#FFE0B2", "#FFF9C4", "#C8E6C9", "#ACE5DC", "#B2EBF2", "#BBDEFB", "#D1C4E9", "#E1BEE7", "#F8BBD0"},
	{"#F9A7AD", "#FFCC80", "#FFF59D", "#A5D6A7", "#70CCBD", "#80DEEA", "#90CAF9", "#B39DDB", "#CE93D8", "#F48FB1"},
	{"#F77C85", "#FFB74D", "#FFF176", "#81C784", "#42BDA8", "#4DD0E1", "#64B5F6", "#9575CD", "#BA68C8", "#F06292"},
	{"#F7525F", "#FFA726", "#FFEE58", "#66BB6A", "#22AB94", "#26C6DA", "#42A5F5", "#7E57C2", "#AB47BC", "#EC407A"},
	{"#B22833", "#F57C00", "#FBC02D", "#388E3C", "#056656", "#0097A7", "#1848CC", "#512DA8", "#7B1FA2", "#C2185B"},
	{"#801922", "#E65100", "#F57F17", "#1B5E20", "#00332A", "#006064", "#0C3299", "#311B92", "#4A148C", "#880E4F"},
}

func drawingColorHex(c s.Color) string { return fmt.Sprintf("#%02X%02X%02X", c.R, c.G, c.B) }

func (a *application) drawingColorWell(t *ui.Theme, k palette, key string, read func() (s.Color, hexColor), set func(hexColor)) ui.Element {
	cur, _ := read()
	return a.drawingColorControl(t, k, key, cur, set, false, read)
}

func (a *application) drawingColorPen(t *ui.Theme, k palette, key string, cur s.Color, set func(hexColor)) ui.Element {
	return a.drawingColorControl(t, k, key, cur, set, true, nil)
}

func (a *application) drawingColorControl(t *ui.Theme, k palette, key string, cur s.Color, set func(hexColor), pen bool, read func() (s.Color, hexColor)) ui.Element {
	color := ui.NewSignal(cur)
	if read != nil {
		source := modelValue(a, func() s.Color { c, _ := read(); return c })
		ui.Watch(source.Get, func(c, _ s.Color) { cur = c; color.Set(c) })
	}
	open := ui.NewSignal(false)
	choose := func(c s.Color) {
		if c != cur {
			cur = c
			color.Set(c)
			set(hexColor(c))
			a.publishUI()
			a.cell.repaintData()
		}
	}
	button := ui.ButtonBase().Key(key).Label(lang.T(key)).Style(s.Width(28), s.Height(28), s.Padding(4), s.Radius(4), s.NoShrink(true), s.AlignSelf(s.Start), s.Cursor(s.CursorPointer), s.Hover(s.Background(k.hover))).
		OnClick(func() { open.Set(!open.Peek()) })
	button.Children(func() {
		if pen {
			button.Style(s.Width(36), s.Height(32), s.Padding(2, 4), s.Gap(2), s.Direction(s.Vertical), s.Align(s.Center))
			ui.Icon(editIcon).Style(s.Width(22), s.Height(22), s.TextColor(t.Text))
		}
		w, h := float32(20), float32(20)
		if pen {
			w, h = 28, 4
		}
		chip := ui.Box().Style(s.Width(w), s.Height(h), s.Radius(2), s.Overflow(s.Clip)).Draw(func(p *ui.Painter, r ui.Rect) {
			drawingCheckers(p, r, 5)
			p.Fill(r, color.Peek(), 0)
		})
		ui.Effect(func() { color.Get(); chip.Repaint() })
	})
	ui.Popover(button, open, func(panel ui.Element) {
		panel.Style(s.Width(302), s.MinWidth(302), s.Padding(14), s.Gap(12), s.Radius(6), s.Background(k.field), s.BorderColor(k.line))
		custom := ui.NewSignal(false)
		customBefore := hexColor(color.Peek())
		revision := ui.NewSignal(0)
		ui.Show(func() bool { return !custom.Get() }, func() {
			ui.Column().Style(s.Gap(6)).Children(func() {
				for i, row := range drawingSwatches {
					gap := float32(0)
					if i == 2 {
						gap = 8
					}
					ui.Row().Style(s.Gap(6), s.Margin(gap, 0, 0, 0)).Children(func() {
						for _, hex := range row {
							drawingColorSwatch(t, color, s.Hex(hex), choose)
						}
					})
				}
			})
			ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(k.line))
			ui.Row().Style(s.Gap(6), s.Wrap(true), s.Align(s.Center)).Children(func() {
				ui.DynamicOn(revision.Get, func(int) {
					for _, h := range a.set.DrawColors {
						drawingColorSwatch(t, color, drawingRGB(s.Color(h)), choose)
					}
				})
				ui.ButtonBase().Key(key+"-custom").Label(lang.T("自定义颜色")).Tooltip(lang.T("自定义颜色")).
					Style(s.Width(22), s.Height(26), s.Align(s.Center), s.Justify(s.Center), s.Radius(3), s.Cursor(s.CursorPointer), s.Hover(s.Background(k.hover))).
					Children(func() { ui.Icon(plusIcon).Style(s.Width(18), s.Height(18), s.TextColor(t.Text)) }).
					OnClick(func() {
						customBefore = hexColor(color.Peek())
						if read != nil {
							_, customBefore = read()
						}
						custom.Set(true)
					})
			})
		})
		ui.Show(custom.Get, func() {
			ui.ColorPicker(color).Style(s.Width(s.Fill)).Label(lang.T("自定义颜色")).OnChange(func() { choose(color.Peek()) })
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				ui.Button(lang.T("取消")).OnClick(func() {
					set(customBefore)
					cur = s.Color(customBefore)
					if read != nil {
						cur, _ = read()
					}
					color.Set(cur)
					a.publishUI()
					a.cell.repaintData()
					custom.Set(false)
				})
				ui.PrimaryButton(lang.T("添加颜色")).OnClick(func() {
					h := hexColor(drawingRGB(color.Peek()))
					if !slices.Contains(a.set.DrawColors, h) {
						a.set.DrawColors = append(a.set.DrawColors, h)
						a.save()
						revision.Set(revision.Peek() + 1)
					}
					custom.Set(false)
				})
			})
		})
		ui.Show(func() bool { return !custom.Get() }, func() {
			ui.Text(lang.T("不透明度")).Style(s.FontSize(12), s.TextColor(t.TextMuted))
			drawingColorOpacity(t, k, key, color, choose)
		})
	})
	return button
}

func drawingColorSwatch(t *ui.Theme, selected *ui.Signal[s.Color], c s.Color, choose func(s.Color)) {
	label := drawingColorHex(c)
	b := ui.ButtonBase().Label(label).Tooltip(label).Checked(func() bool {
		return drawingRGB(selected.Get()) == c
	}).Style(s.Width(22), s.Height(22), s.Radius(2), s.Background(c), s.Cursor(s.CursorPointer)).
		OnClick(func() { choose(c.Alpha(float32(selected.Peek().A) / 255)) })
	b.Draw(func(p *ui.Painter, r ui.Rect) {
		if drawingRGB(selected.Peek()) == c {
			p.Border(ui.Rect{X: r.X - 3, Y: r.Y - 3, W: r.W + 6, H: r.H + 6}, t.Text, 2, 5)
		}
	})
	ui.Effect(func() { selected.Get(); b.Repaint() })
}

func drawingColorOpacity(t *ui.Theme, k palette, key string, color *ui.Signal[s.Color], choose func(s.Color)) {
	opacity := ui.NewSignal(math.Round(float64(color.Peek().A) * 100 / 255))
	ui.Watch(color.Get, func(c, _ s.Color) { opacity.Set(math.Round(float64(c.A) * 100 / 255)) })
	change := func() { choose(drawingRGB(color.Peek()).Alpha(float32(opacity.Peek() / 100))) }
	ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
		slider := ui.SliderBase(opacity, 0, 100, ui.SliderOptions{Step: 1}).Key(key+"-opacity").Label(lang.T("不透明度")).
			Style(s.Grow(1), s.MinWidth(0), s.Height(24), s.Padding(0, 6), s.Cursor(s.CursorPointer)).OnChange(change)
		slider.Draw(func(p *ui.Painter, r ui.Rect) {
			track := ui.Rect{X: r.X, Y: r.Y + (r.H-10)/2, W: r.W, H: 10}
			p.Clip(track, 5, func() {
				drawingCheckers(p, track, 5)
				c := drawingRGB(color.Peek())
				p.FillGradient(track, ui.LinearGradient{From: c.Alpha(0), To: c, Angle: 90}, 0)
			})
			p.Border(track, t.TextMuted, 1, 5)
			x := r.X + 6 + (r.W-12)*float32(opacity.Peek()/100)
			knob := ui.Rect{X: x - 6, Y: r.Y + r.H/2 - 6, W: 12, H: 12}
			p.Fill(knob, k.field, 6)
			p.Border(knob, t.Text, 2, 6)
		})
		ui.Effect(func() { opacity.Get(); color.Get(); slider.Repaint() })
		ui.Row().Style(s.Width(62), s.Height(28), s.BorderWidth(1), s.BorderColor(k.line), s.Radius(4), s.Align(s.Center)).Children(func() {
			text := ui.NewSignal(strconv.FormatFloat(opacity.Peek(), 'f', 0, 64))
			ui.Watch(opacity.Get, func(v, _ float64) { text.Set(strconv.FormatFloat(v, 'f', 0, 64)) })
			ui.TextInput(text).Key(key+"-opacity-percent").Label(lang.T("不透明度百分比")).Style(s.Width(44), s.MinWidth(0), s.Height(26), s.Padding(0, 4), s.BorderWidth(0), s.Background(s.Transparent), s.FontSize(12)).OnChange(func() {
				if v, err := strconv.ParseFloat(strings.TrimSpace(text.Peek()), 64); err == nil && v >= 0 && v <= 100 {
					opacity.Set(math.Round(v))
					change()
				}
			}).OnFocus(func(focused bool) {
				if !focused {
					text.Set(strconv.FormatFloat(opacity.Peek(), 'f', 0, 64))
				}
			})
			ui.Text("%").Style(s.FontSize(12), s.TextColor(t.TextMuted))
		})
	})
}

func drawingRGB(c s.Color) s.Color { return s.RGB(c.R, c.G, c.B) }

func drawingCheckers(p *ui.Painter, r ui.Rect, size float32) {
	p.Fill(r, s.RGB(255, 255, 255), 0)
	for y, row := r.Y, 0; y < r.Y+r.H; y, row = y+size, row+1 {
		for x, col := r.X, 0; x < r.X+r.W; x, col = x+size, col+1 {
			if (row+col)%2 == 0 {
				p.Fill(ui.Rect{X: x, Y: y, W: min(size, r.X+r.W-x), H: min(size, r.Y+r.H-y)}, s.RGB(180, 180, 180), 0)
			}
		}
	}
}
