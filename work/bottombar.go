package main

import (
	"fmt"
	"sort"
	"strings"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
)

// bottomBarH is the bar under the charts, as TradingView's: the ranges to
// show, 转到日期, and the clock in the chart's zone.
const bottomBarH = 28

// A rangePreset shows the bars from start (end, the newest bar's time) to
// the newest, in bars of iv when the chart's do not fit it; nil start is
// all there are.
type rangePreset struct {
	key, label, iv string
	start          func(end time.Time) time.Time
}

var rangePresets = []rangePreset{
	{"1D", "1天", "5m", func(t time.Time) time.Time { return t.AddDate(0, 0, -1) }},
	{"5D", "5天", "15m", func(t time.Time) time.Time { return t.AddDate(0, 0, -5) }},
	{"1M", "1个月", "1h", func(t time.Time) time.Time { return t.AddDate(0, -1, 0) }},
	{"3M", "3个月", "4h", func(t time.Time) time.Time { return t.AddDate(0, -3, 0) }},
	{"6M", "6个月", "1d", func(t time.Time) time.Time { return t.AddDate(0, -6, 0) }},
	{"YTD", "YTD", "1d", func(t time.Time) time.Time { return time.Date(t.Year(), 1, 1, 0, 0, 0, 0, t.Location()) }},
	{"1Y", "1年", "1d", func(t time.Time) time.Time { return t.AddDate(-1, 0, 0) }},
	{"All", "全部", "1w", nil},
}

func rangeOf(key string) (rangePreset, bool) {
	for _, p := range rangePresets {
		if p.key == key {
			return p, true
		}
	}
	return rangePreset{}, false
}

var calendarIcon = svg("<rect x='2' y='3' width='12' height='11' rx='1.5'/><path d='M2 6.5h12M5.5 1.5v3M10.5 1.5v3'/>")

// bottomBar is the bar under the charts. Narrow, it shows as many of the
// ranges as fit beside the clock, which stays whole.
var clockStyle = mygostyle.Of(mygostyle.FontSize(12.5), mygostyle.FontWeight(500), mygostyle.FontFeatures("tnum"))

func (a *application) bottomBar(t *ui.Theme, k palette) {
	c := ui.Current()
	pad := float32(6)
	if !a.set.DrawTools {
		pad += toolsFoldW
	}
	row := ui.Row().Key("bottom-bar").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(bottomBarH), mygostyle.NoShrink(true), mygostyle.Padding(0, 6, 0, pad), mygostyle.Gap(2), mygostyle.Align(mygostyle.Center), mygostyle.BorderColor(k.line), mygostyle.BorderWidth(1, 0, 0, 0))
	zone := ui.NewSignal(a.set.Chart.Zone)
	clockWidth := ui.NewMemo(func() float32 {
		zone.Get()
		return c.ShapeText(a.clockLabel(c.Now()), clockStyle, 0).Width + 18
	})
	row.Children(func() {
		if !a.set.DrawTools {
			a.toolsToggle(t, k).Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Left(0), mygostyle.Top(0), mygostyle.Width(toolsFoldW))
		}
		used := pad + 6 + 15 + 28
		for _, preset := range rangePresets {
			text := lang.T(preset.label)
			font := mygostyle.Of(mygostyle.FontSize(12.5), mygostyle.FontWeight(500))
			used += c.ShapeText(text, font, 0).Width + 18
			required := used
			ui.ButtonBase().Key("range-"+preset.key).Label(text).Style(mygostyle.Height(22), mygostyle.Padding(0, 8), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(4), mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.TextColor(t.TextMuted), mygostyle.Hover(mygostyle.Background(k.hover), mygostyle.TextColor(t.Text)), mygostyle.Collapse(func() bool { width := row.Size().Get().Width; return width > 0 && width < required+clockWidth.Get() })).Children(func() { ui.Text(text).Style(font, mygostyle.SingleLine(true)) }).OnClick(func() { a.pickRange(preset) })
		}
		ui.Box().Style(mygostyle.Width(1), mygostyle.Height(16), mygostyle.NoShrink(true), mygostyle.Margin(0, 6), mygostyle.Background(k.line))
		g := ui.ButtonBase().Key("goto-date").Style(mygostyle.Width(26), mygostyle.Height(22), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(4), mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.TextColor(t.TextMuted), mygostyle.Hover(mygostyle.Background(k.hover), mygostyle.TextColor(t.Text))).Label(lang.T("转到日期")).Tooltip(lang.T("转到日期（Alt+G）"))
		if a.gotoOpen {
			g.Style(mygostyle.Background(k.hover), mygostyle.TextColor(t.Text))
		}
		g.Children(func() { ui.Icon(calendarIcon).Style(mygostyle.Width(15), mygostyle.Height(15)) }).OnClick(a.openGoto)
		ui.Box().Style(mygostyle.Grow(1), mygostyle.MinWidth(0))
		a.clockButton(t, k, zone, clockWidth)
	})
}

// pickRange shows the newest bars back to p's start: in the chart's bars
// when they fit it, twenty to five hundred of them, else in p's, fitted as
// they come.
func (a *application) pickRange(p rangePreset) {
	if a.rangeFits(p) {
		a.fitRange(p)
		return
	}
	a.openSynced(a.symbol, p.iv)
	a.pendingFit = p.key
}

func (a *application) rangeFits(p rangePreset) bool {
	bars, _ := a.displayBars()
	n := len(bars)
	if n == 0 || a.loading {
		return false
	}
	if a.interval == p.iv {
		return true
	}
	ivMs := a.intervalMs()
	if p.start == nil {
		want, _ := intervalOf(p.iv)
		return ivMs >= want.ms
	}
	end := time.UnixMilli(bars[n-1].T).In(a.set.Chart.loc())
	from := p.start(end).UnixMilli()
	if a.set.Chart.Type == "renko" && bars[0].T <= from {
		i0 := sort.Search(n, func(i int) bool { return bars[i].T >= from })
		if n-i0 >= 2 {
			return true
		}
	}
	count := (end.UnixMilli() - from) / ivMs
	return count >= 20 && count <= 500
}

// fitRange fits the bars from p's start to the newest into the chart, the
// room on the right kept, the prices fitted to them.
func (a *application) fitRange(p rangePreset) {
	bars, _ := a.displayBars()
	n := len(bars)
	if n == 0 || a.plotW <= 0 {
		return
	}
	i0 := 0
	if p.start != nil {
		end := time.UnixMilli(bars[n-1].T).In(a.set.Chart.loc())
		from := p.start(end).UnixMilli()
		i0 = sort.Search(n, func(i int) bool { return bars[i].T >= from })
	}
	a.view.spacing = min(max(a.plotW/(float32(n-i0)+a.home()), minSpacing), a.widest())
	a.view.offset = a.home()
	a.clampView(&a.view, a.plotW, n)
	a.scale = prices{}
	a.syncTime()
}

// seekPending does, on the chart being built, what waited for its bars: a
// range picked, fitted once they come, and a date gone to.
func (a *application) seekPending() {
	bars, _ := a.displayBars()
	if a.loading || len(bars) == 0 || a.plotW <= 0 {
		if a.err != "" {
			a.pendingFit, a.gotoAt = "", 0
		}
		return
	}
	if p, ok := rangeOf(a.pendingFit); ok {
		a.pendingFit = ""
		a.fitRange(p)
	}
	if a.gotoAt != 0 {
		a.seekDate()
	}
}

// seekDate centers the bar holding gotoAt. One older than the bars loaded
// waits while the pages before them come, the first bar centered so that
// loadOlder asks for them; older than the market's first, it is the first.
func (a *application) seekDate() {
	bars, _ := a.displayBars()
	n := len(bars)
	if n == 0 {
		return
	}
	if a.gotoAt < bars[0].T && !a.atStart {
		a.centerOn(0)
		return
	}
	i := max(sort.Search(n, func(i int) bool { return bars[i].T > a.gotoAt })-1, 0)
	a.gotoAt = 0
	a.centerOn(i)
	a.scale = prices{}
	a.syncTime()
}

// centerOn scrolls bar i to the middle of the chart.
func (a *application) centerOn(i int) {
	bars, _ := a.displayBars()
	n := len(bars)
	if n == 0 {
		return
	}
	right := float32(i) + (a.plotW/2-a.view.spacing/2)/a.view.spacing
	a.view.offset = right - float32(n-1)
	a.clampView(&a.view, a.plotW, n)
}

// The layouts 转到日期 reads, with a time for bars under a day.
var gotoLayouts = []string{"2006-01-02 15:04", "2006-01-02", "2006/01/02 15:04", "2006/01/02", "20060102"}

// openGoto opens 转到日期, the date of the bar in the middle of the chart
// in it.
func (a *application) openGoto() {
	defer a.publishUI()
	at := time.Now()
	if bars, _ := a.displayBars(); len(bars) > 0 && a.plotW > 0 {
		n := len(bars)
		v := a.view
		a.clampView(&v, a.plotW, n)
		i := min(max(int(v.index(a.plotW/2, a.plotW, n)+0.5), 0), n-1)
		at = time.UnixMilli(bars[i].T)
	}
	layout := gotoLayouts[1]
	if a.intervalMs() < 86_400_000 {
		layout = gotoLayouts[0]
	}
	a.gotoOpen, a.gotoErr, a.gotoFocus = true, "", true
	a.gotoText = at.In(a.set.Chart.loc()).Format(layout)
}

// submitGoto goes to the date typed, in the chart's zone, or says how to
// write one.
func (a *application) submitGoto() {
	defer a.publishUI()
	s := strings.Join(strings.Fields(a.gotoText), " ")
	for _, l := range gotoLayouts {
		if t, err := time.ParseInLocation(l, s, a.set.Chart.loc()); err == nil {
			a.gotoOpen, a.gotoErr = false, ""
			a.gotoAt = t.UnixMilli()
			if len(a.bars) > 0 && !a.loading && a.plotW > 0 {
				a.seekDate()
				a.syncChart()
				a.cell.repaintData()
			}
			return
		}
	}
	a.gotoErr = lang.T("日期要写成 2026-12-02，或带上时间 2026-12-02 09:30")
}

func (a *application) gotoDialog(t *ui.Theme, k palette) {
	if !a.gotoOpen {
		return
	}
	dialogBase(&a.gotoOpen, func(backdrop, panel ui.Element) {
		backdrop.Style(mygostyle.Background(mygostyle.RGBA(0, 0, 0, 0.45)))

		panel.Style(mygostyle.Width(340), mygostyle.Radius(10), mygostyle.Background(k.bg), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line), mygostyle.Shadow(mygostyle.BoxShadow{Y: 12, Blur: 40, Color: mygostyle.RGBA(0, 0, 0, 0.35)})).Label(lang.T("转到日期"))
		ui.Column().Style(mygostyle.Width(mygostyle.Fill)).Children(func() {
			dialogHeader(t, k, "转到日期", "关闭", func() { a.gotoOpen = false; a.publishUI() })
			ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(0, 20, 18, 20), mygostyle.Gap(8)).Children(func() {
				gotoTextValue := ui.NewSignal(a.gotoText)
				in := ui.TextInput(gotoTextValue).OnChange(func() { a.gotoText = gotoTextValue.Peek() })
				in.Key("goto-input").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(34), mygostyle.FontSize(14), mygostyle.FontFeatures("tnum"), mygostyle.Background(k.field)).Label(lang.T("日期"))
				if a.gotoFocus {
					in.Focus()
					a.gotoFocus = false
				}
				message := modelValue(a, func() string { return a.gotoErr })
				ui.DynamicOn(message.Get, func(err string) {
					if err != "" {
						ui.Text(err).Style(mygostyle.FontSize(12), mygostyle.TextColor(k.down))
						return
					}
					ui.Text(lang.F("%s时间，如 2026-12-02 09:30", zoneLabel(a.set.Chart.loc(), time.Now()))).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))
				})
				ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8), mygostyle.Margin(6, 0, 0, 0)).Children(func() {
					ui.Box().Style(mygostyle.Grow(1))
					ui.Button(lang.T("取消")).Key("goto-cancel").OnClick(func() {
						a.gotoOpen = false
						a.publishUI()
					})
					submit := func() {
						a.submitGoto()
					}
					ui.PrimaryButton(lang.T("转到")).Key("goto-go").Label(lang.T("转到")).OnClick(submit)
					in.OnSubmit(submit)
				})
			})
		})
	}, func() { a.gotoOpen = false; a.publishUI() })
}

// clockLabel is the time at now in the chart's zone, as TradingView's
// clock reads it: 15:04:05 UTC+8, or 下午3:04:05 UTC+8 on a 12-hour clock.
func (a *application) clockLabel(now time.Time) string {
	st := &a.set.Chart
	now = now.In(st.loc())
	return clockSecondsText(now, st.Clock12) + " " + zoneLabel(st.loc(), now)
}

// clockButton is text, the time now in the chart's zone, every second. A
// click picks another zone.
func (a *application) clockButton(t *ui.Theme, k palette, zone *ui.Signal[string], width *ui.Memo[float32]) {
	c := ui.Current()
	open := ui.NewSignal(a.zoneMenu)
	b := ui.ButtonBase().Key("clock").Label(lang.T("时区")).Tooltip(func() string { return lang.F("时区：%s", lang.T(labelOf(timeZones, zone.Get()))) }).Style(mygostyle.Width(width), mygostyle.Height(22), mygostyle.NoShrink(true), mygostyle.Radius(4), mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.Hover(mygostyle.Background(k.hover)))
	b.Style(mygostyle.Dynamic(func() mygostyle.Attr {
		if open.Get() {
			return mygostyle.Background(k.chosen)
		}
		return mygostyle.Attr{}
	}))
	b.Draw(func(p *ui.Painter, r ui.Rect) {
		now := p.Now()
		layout := p.ShapeText(a.clockLabel(now), clockStyle, 0)
		ink := t.TextMuted
		if p.Hovered() || open.Peek() {
			ink = t.Text
		}
		p.Text(layout, r.X+(r.W-layout.Width)/2, r.Y+(r.H-layout.Height)/2, ink)
		p.RepaintAfter(now.Truncate(time.Second).Add(time.Second).Sub(now))
	})
	ui.Watch(open.Get, func(v, _ bool) { a.zoneMenu = v; b.Repaint() })
	b.OnClick(func() { open.Set(!open.Peek()) })
	ui.Popover(b, open, func(panel ui.Element) {
		now := c.Now()
		ui.Column().Style(mygostyle.Width(220), mygostyle.Padding(4), mygostyle.Gap(2)).Children(func() {
			for _, o := range timeZones {
				chosen := zone.Peek() == o.key
				row := ui.Row().Key("zone-"+o.key).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(32), mygostyle.Padding(0, 10), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center), mygostyle.Radius(4), mygostyle.Cursor(mygostyle.CursorPointer)).Label(lang.T(o.label))
				ink := t.Text
				if chosen {
					row.Style(mygostyle.Background(k.chosen))
					ink = k.accent
				} else {
					row.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
				}
				z := zoneOf(o.key)
				row.Children(func() {
					ui.Text(lang.T(o.label)).Style(mygostyle.FontSize(13), mygostyle.TextColor(ink), mygostyle.Grow(1), mygostyle.SingleLine(true))

					ui.Text(zoneLabel(z, now)).Style(mygostyle.FontSize(12), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
					ui.Box().Style(mygostyle.Width(14), mygostyle.Height(14), mygostyle.NoShrink(true)).Children(func() {
						if chosen {
							ui.Icon(checkIcon).Style(mygostyle.Width(14), mygostyle.Height(14), mygostyle.TextColor(ink))
						}
					})
				})

				row.OnClick(func() {
					a.set.Chart.Zone = o.key
					zone.Set(o.key)
					open.Set(false)
					b.Repaint()
					a.save()
				})
			}
		})
	})
}

// zoneOf is the zone a key of timeZones names.
func zoneOf(key string) *time.Location { return style{Zone: key}.loc() }

// zoneLabel is loc's offset from UTC at t: UTC, UTC+8, UTC-5, UTC+5:30.
func zoneLabel(loc *time.Location, t time.Time) string {
	_, off := t.In(loc).Zone()
	if off == 0 {
		return "UTC"
	}
	sign := "+"
	if off < 0 {
		sign, off = "-", -off
	}
	if m := off % 3600 / 60; m != 0 {
		return fmt.Sprintf("UTC%s%d:%02d", sign, off/3600, m)
	}
	return fmt.Sprintf("UTC%s%d", sign, off/3600)
}
