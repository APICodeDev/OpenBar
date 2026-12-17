package main

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
)

// intervalBar is the chart's bar size on the top bar: the starred ones as
// buttons in a row, the chart's own among them, and
// a chevron opening the menu of them all, by minutes, hours and days. A
// narrow window folds the row back into the menu.
func (a *application) intervalBar(t *ui.Theme, k palette) {
	c := ui.Current()
	iv, _ := intervalOf(a.interval)
	choices := modelValue(a, func() [3]string {
		return [3]string{strings.Join(a.set.FavIntervals, "|"), strings.Join(a.set.CustomIntervals, "|"), strconv.FormatBool(a.hasSeconds(a.symbol))}
	})
	row := a.bar.fold < foldStarred
	if row {
		ui.Row().Style(mygostyle.NoShrink(true), mygostyle.Gap(2), mygostyle.Padding(0, 0, 0, 8), mygostyle.Align(mygostyle.Center)).Children(func() {
			ui.DynamicOn(choices.Get, func([3]string) {
				for _, o := range a.chartIntervals() {
					if o.key == a.interval || slices.Contains(a.set.FavIntervals, o.key) {
						a.intervalChip(t, k, o)
					}
				}
			})
		})
	}
	b := ui.ButtonBase().Key("iv-menu").Style(mygostyle.Height(28), mygostyle.NoShrink(true), mygostyle.Radius(4), mygostyle.Cursor(mygostyle.CursorPointer)).
		Label(lang.T("切换周期")).Tooltip(lang.T("切换周期，也可以在图表上直接打数字，如 5、240、2d"))
	if row {
		b.Style(mygostyle.Width(22), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Margin(0, 6, 0, 2))
	} else {
		b.Style(mygostyle.Padding(0, 6, 0, 10), mygostyle.Margin(0, 6))
	}
	open := a.popup(&a.ivMenu)
	b.Style(popupButtonStyle(k, open.Get))
	// A width of its own: restyled, a label is laid out again in the width the
	// last frame left it, which can come out a hair short, and 5分 wrapped.

	w := ui.Current().ShapeText(iv.name(), mygostyle.Of(mygostyle.FontSize(13), mygostyle.FontWeight(600)), 0).Width
	b.Children(func() {
		ui.Row().Style(mygostyle.Height(mygostyle.Fill), mygostyle.Gap(6), mygostyle.Align(mygostyle.Center)).Children(func() {
			if !row {
				ui.Text(iv.name()).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600), mygostyle.TextColor(t.Text), mygostyle.SingleLine(true), mygostyle.Width(float32(math.Ceil(float64(w)))+1))
			}
			ui.Icon(chevronIcon).Style(mygostyle.Width(10), mygostyle.Height(10), mygostyle.NoShrink(true), mygostyle.TextColor(t.TextMuted), mygostyle.Rotate(90))
		})
	})
	b.OnClick(func() {
		a.setPopup(&a.ivMenu, !a.ivMenu)
		a.ivNew = ivNew{unit: ivDays}
	})
	// The list scrolls in what the window has below the bar, the row making
	// a bar size staying at the foot.
	room := func() float32 {
		wh := c.Size().Get().Height
		under := b.Bounds()
		return max(wh-under.Y-under.H-16, 160)
	}
	ui.Popover(b, open, func(panel ui.Element) {
		ui.Column().Style(mygostyle.Width(212), mygostyle.MaxHeight(room)).Children(func() {
			ui.ScrollView().Key("iv-list").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Grow(1), mygostyle.MinHeight(0)).Children(func() {
				ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(4)).Children(func() {
					ui.DynamicOn(choices.Get, func([3]string) {
						heading := func(s string) {
							ui.Text(lang.T(s)).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted), mygostyle.Padding(8, 10, 4, 10), mygostyle.SingleLine(true))
						}
						group := ""
						for _, iv := range a.chartIntervals() {
							if iv.group != group {
								group = iv.group
								heading(group)
							}
							a.intervalRow(t, k, iv)
						}
					})
				})
			})
			a.newIntervalRow(t, k)
		})
	})
}

// ivUnits are the units the menu's foot makes a bar size of, each as
// parseInterval reads it after the number.
var ivUnits = []struct{ suffix, label string }{{"m", "分"}, {"h", "时"}, {"d", "日"}, {"w", "周"}, {"M", "月"}}

const ivDays = 2 // ivUnits' days, chosen as the menu opens

// ivNew is the bar size being made at the menu's foot: the number typed,
// the unit chosen of ivUnits, and what was wrong with them.
type ivNew struct {
	n    string
	unit int
	err  string
}

// newIntervalRow, at the menu's foot, makes a bar size of a number and a
// unit, 2 日 or 15 日, and shows it.
func (a *application) newIntervalRow(t *ui.Theme, k palette) {
	f := &a.ivNew
	labels := make([]string, len(ivUnits))
	for i, u := range ivUnits {
		labels[i] = lang.T(u.label)
	}
	ui.Column().Key("iv-new").Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Padding(8), mygostyle.Gap(6), mygostyle.BorderColor(k.line), mygostyle.BorderWidth(1, 0, 0, 0)).Children(func() {
		ui.Text(lang.T("添加自定义周期")).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted), mygostyle.Padding(0, 2), mygostyle.SingleLine(true))

		unitValue := ui.NewSignal(f.unit)
		ui.Segmented(unitValue, labels...).OnChange(func() { f.unit = unitValue.Peek() }).Key("iv-new-unit").Style(mygostyle.Width(mygostyle.Fill)).Label(lang.T("周期单位"))
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(6), mygostyle.Align(mygostyle.Center)).Children(func() {
			nValue := ui.NewSignal(f.n)
			in := ui.TextInput(nValue).OnChange(func() { f.n = nValue.Peek() }).Placeholder(lang.T("如 2"))
			in.Key("iv-new-n").Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Height(28), mygostyle.FontSize(13), mygostyle.FontFeatures("tnum"), mygostyle.Background(k.field)).Label(lang.T("周期数量"))
			submit := func() {
				a.newInterval()
			}
			ui.Button(lang.T("添加")).Key("iv-new-add").Label(lang.T("添加周期")).OnClick(submit)
			in.OnSubmit(submit)
		})
		msg := modelValue(a, func() string { return f.err })
		ui.Show(func() bool { return msg.Get() != "" }, func() {
			ui.Text(msg).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(k.downInk), mygostyle.Padding(0, 2))
		})
	})
}

// newInterval keeps the bar size made at the menu's foot among the user's
// own, unless the menu has it already, and shows it.
func (a *application) newInterval() {
	defer a.publishUI()
	f := &a.ivNew
	n := strings.TrimSpace(f.n)
	iv, ok := parseInterval(n + ivUnits[f.unit].suffix)
	if n == "" || !ok {
		f.err = lang.T("没有这个周期：最多 1440 分、24 小时、365 日、52 周、12 个月")
		return
	}
	a.addInterval(iv.key)
	a.setPopup(&a.ivMenu, false)
	if iv.key != a.interval {
		a.openSynced(a.symbol, iv.key)
	}
}

// intervalChip is a bar size as a button on the top bar's row: a click
// shows it. Its label is the row's own, so a lookup by the bar size's name
// finds the menu's row alone.
func (a *application) intervalChip(t *ui.Theme, k palette, iv interval) {
	chosen := iv.key == a.interval
	b := ui.ButtonBase().Key("iv-bar-"+iv.key).Style(mygostyle.Height(28), mygostyle.Padding(0, 6, 0, 6), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Cursor(mygostyle.CursorPointer)).
		Label(lang.F("顶栏周期 %s", iv.name())).Tooltip(iv.name())
	// No band: the bar size shown is dark and bold, the others grey, darkening
	// under the pointer.
	col, weight := t.TextMuted, 400
	switch {
	case chosen:
		col, weight = t.Text, 600
	default:
		b.Group()
	}
	// As wide as its wider weight, whichever is drawn: picking another moves
	// nothing, and a regular weight falling back to a wider face than the
	// bold's (1分 read 1… so) still fits.
	ctx := ui.Current()
	w := max(ctx.ShapeText(iv.name(), mygostyle.Of(mygostyle.FontSize(13), mygostyle.FontWeight(600)), 0).Width,
		ctx.ShapeText(iv.name(), mygostyle.Of(mygostyle.FontSize(13), mygostyle.FontWeight(400)), 0).Width)
	b.Children(func() {
		ui.Text(iv.name()).Label(lang.F("顶栏周期 %s", iv.name())).Style(mygostyle.FontSize(13), mygostyle.FontWeight(mygostyle.Weight(weight)), mygostyle.TextColor(col), mygostyle.GroupHover(mygostyle.TextColor(t.Text)), mygostyle.SingleLine(true), mygostyle.TextAlign(mygostyle.Center), mygostyle.Width(float32(math.Ceil(float64(w)))+1))
	})
	b.OnClick(func() {
		a.setPopup(&a.ivMenu, false)
		if !chosen {
			a.openSynced(a.symbol, iv.key)
		}
	})
}

// intervalRow is a bar size in the menu: a click shows it, its star puts it
// on the top bar's row or takes it off, the menu staying open; one of the
// user's own has an × that deletes it. The last starred stays: the row
// keeps one.
func (a *application) intervalRow(t *ui.Theme, k palette, iv interval) {
	chosen := iv.key == a.interval
	starred := slices.Contains(a.set.FavIntervals, iv.key)
	row := ui.Row().Key("iv-row-"+iv.key).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(30), mygostyle.Padding(0, 4, 0, 10), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), mygostyle.Radius(4), mygostyle.Cursor(mygostyle.CursorPointer)).Label(iv.name())
	col := t.Text
	switch {
	case chosen:
		row.Style(mygostyle.Background(k.chosen))
		col = k.accent
	default:
		row.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
	}
	var star, drop ui.Element
	row.Children(func() {
		ui.Text(iv.name()).Style(mygostyle.FontSize(13), mygostyle.TextColor(col), mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.SingleLine(true))
		label := lang.F("把%s放到顶栏", iv.name())
		icon, ink := starIcon, t.TextMuted.Alpha(0.6)
		if starred {
			label, icon, ink = lang.F("把%s从顶栏移除", iv.name()), starFillIcon, k.amber
		}
		star = ui.ButtonBase().Key("iv-star-"+iv.key).Style(mygostyle.Width(24), mygostyle.Height(24), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(4), mygostyle.Cursor(mygostyle.CursorPointer)).Label(label).Tooltip(label)
		star.Group().Style(mygostyle.Hover(mygostyle.Background(k.hover)))
		star.Children(func() {
			ui.Icon(icon).Style(mygostyle.Width(14), mygostyle.Height(14), mygostyle.TextColor(ink), mygostyle.GroupHover(mygostyle.TextColor(k.amber)))
		})
		if !iv.custom() {
			return
		}
		label = lang.F("删除自定义周期%s", iv.name())
		drop = ui.ButtonBase().Key("iv-drop-"+iv.key).Style(mygostyle.Width(24), mygostyle.Height(24), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(4), mygostyle.Cursor(mygostyle.CursorPointer)).Label(label).Tooltip(label)
		drop.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
		drop.Children(func() {
			ui.Icon(clearIcon).Style(mygostyle.Width(12), mygostyle.Height(12), mygostyle.TextColor(t.TextMuted))
		})
	})
	if iv.custom() {
		drop.OnClick(func() {
			a.dropInterval(iv.key)
		})
	}
	star.OnClick(func() {
		a.starInterval(iv.key, !starred)
	})
	row.OnClick(func() {
		a.setPopup(&a.ivMenu, false)
		if !chosen {
			a.openSynced(a.symbol, iv.key)
		}
	})
}

// starInterval puts key among 常用, or takes it off, and saves.
func (a *application) starInterval(key string, on bool) {
	favs := slices.DeleteFunc(slices.Clone(a.set.FavIntervals), func(s string) bool { return s == key })
	if on {
		favs = append(favs, key)
	}
	if len(favs) == 0 {
		return
	}
	a.set.FavIntervals = favIntervals(favs, a.set.CustomIntervals)
	a.save()
}

// allIntervals are the menu's bar sizes, the user's own among them.
func (a *application) allIntervals() []interval { return intervalsWith(a.set.CustomIntervals) }

// chartIntervals are the bar sizes the chart's market has bars of: all of
// them, but seconds where its feed has none (hasSeconds).
func (a *application) chartIntervals() []interval {
	ivs := a.allIntervals()
	return slices.DeleteFunc(ivs, func(iv interval) bool { return !a.hasBars(iv.key) })
}

// hasBars is whether the chart's market has bars of key.
func (a *application) hasBars(key string) bool { return !secondsKey(key) || a.hasSeconds(a.symbol) }

// addInterval keeps key, a bar size typed over the chart or made at the
// menu's foot that the menu lacks, among the user's own, and saves.
func (a *application) addInterval(key string) {
	if iv, ok := intervalOf(key); ok && iv.custom() && !slices.Contains(a.set.CustomIntervals, key) {
		a.set.CustomIntervals = append(a.set.CustomIntervals, key)
		a.save()
	}
}

// dropInterval deletes key, one of the user's own, from the menu and from
// 常用, and saves; a chart showing it keeps it till it shows another.
func (a *application) dropInterval(key string) {
	a.set.CustomIntervals = slices.DeleteFunc(slices.Clone(a.set.CustomIntervals), func(s string) bool { return s == key })
	a.set.FavIntervals = favIntervals(slices.DeleteFunc(slices.Clone(a.set.FavIntervals), func(s string) bool { return s == key }), a.set.CustomIntervals)
	a.save()
}

// ivQuick is TradingView's 切换周期: a digit typed over the chart opens it
// with the digit in it, and what is typed (5, 240, 4h, 1M, 6) shows the
// bar size it reads as; Enter switches to it, one the menu lacks kept in
// it as the user's own.
type ivQuick struct {
	open, shown bool
	text        string
	// seed is the digit that opened it, typed in it at seeded: the key's
	// own text, should it come after, doubles it.
	seed   string
	seeded time.Time
}

// stockCode is whether digits typed over the chart are a stock's code,
// not a bar size: a 0 and more (000001, 00700), five digits or more, or
// more minutes than a day has (6007 on the way to 600795).
func stockCode(s string) bool {
	if s == "" || strings.ContainsFunc(s, func(r rune) bool { return r < '0' || r > '9' }) {
		return false
	}
	n, _ := strconv.Atoi(s)
	return len(s) >= 2 && s[0] == '0' || len(s) >= 5 || n > 1440
}

func (a *application) openIntervalQuick(digit string) {
	defer a.publishUI()
	a.ivq = ivQuick{open: true, text: digit, seed: digit, seeded: time.Now()}
}

// intervalQuick is the box ivQuick opens over the charts. Digits that are
// a stock's code (stockCode) the symbol search takes over.
func (a *application) intervalQuick(t *ui.Theme, k palette) {
	c := ui.Current()
	q := &a.ivq
	if !q.open {
		q.shown = false
		return
	}
	first := !q.shown
	q.shown = true
	dialogBase(&q.open, func(backdrop, panel ui.Element) {
		backdrop.Style(mygostyle.Background(mygostyle.RGBA(0, 0, 0, 0.2)))

		panel.Style(mygostyle.Width(260), mygostyle.Radius(10), mygostyle.Background(k.bg), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line), mygostyle.Shadow(mygostyle.BoxShadow{Y: 12, Blur: 40, Color: mygostyle.RGBA(0, 0, 0, 0.35)})).Label(lang.T("切换周期"))
		ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(14, 16, 16, 16), mygostyle.Gap(10)).Children(func() {
			ui.Text(lang.T("切换周期")).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600), mygostyle.TextColor(t.Text))

			textValue := ui.NewSignal(q.text)
			ui.OnCleanup(c.After(100*time.Millisecond, func() { q.seed = "" }))
			in := ui.TextInput(textValue).OnChange(func() {
				value := textValue.Peek()
				if q.seed != "" && value == q.seed+q.seed && time.Since(q.seeded) < 100*time.Millisecond {
					value = q.seed
					textValue.Set(value)
				}
				q.seed = ""
				q.text = value
				if query := strings.TrimSpace(value); stockCode(query) {
					q.open = false
					a.openSymSearch(query)
				}
			})
			in.Key("iv-quick-input").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(36), mygostyle.FontSize(15), mygostyle.Background(k.field)).Label(lang.T("周期"))
			if first {
				in.Focus()
			}
			ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(24), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
				ui.DynamicOn(textValue.Get, func(value string) {
					text := strings.TrimSpace(value)
					iv, ok := parseInterval(text)
					switch {
					case ok && !a.hasBars(iv.key):
						ui.Text(lang.T("这个品种没有秒级 K 线")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
					case ok:
						ui.Row().Style(mygostyle.Height(24), mygostyle.Padding(0, 8, 0, 8), mygostyle.Radius(4), mygostyle.Align(mygostyle.Center), mygostyle.Background(k.chosen)).Children(func() {
							ui.Text(iv.name()).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600), mygostyle.TextColor(k.accent), mygostyle.SingleLine(true))
						})
						hint := "回车切换"
						if !slices.ContainsFunc(a.allIntervals(), func(o interval) bool { return o.key == iv.key }) {
							hint = "回车切换，并加进周期菜单"
						}
						ui.Text(lang.T(hint)).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
					case text != "":
						ui.Text(lang.T("没有这个周期")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
					}
				})
			})
			in.OnSubmit(func() {
				if iv, ok := parseInterval(strings.TrimSpace(q.text)); ok && a.hasBars(iv.key) {
					defer a.publishUI()
					q.open = false
					a.addInterval(iv.key)
					if iv.key != a.interval {
						a.openSynced(a.symbol, iv.key)
					}
				}
			})
		})
	}, func() { q.open = false; a.publishUI() })
}
