package main

import (
	"cmp"
	"fmt"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/pine"
)

// The indicators on screen, after TradingView's: 指标 in the top bar lists
// the kinds to add; each indicator has a row in the legend of its pane,
// reading out the bar under the crosshair, with buttons, on hover, to set
// it up, hide it and delete it.

var (
	fxIcon   = svg("<path d='M3 13.5c1.6 0 2.1-.9 2.4-2.6l1.2-6.8C6.9 2.4 7.5 2 9 2'/><path d='M4 6.5h4.4M10 8.5l3.5 5M13.5 8.5l-3.5 5'/>")
	plusIcon = svg("<path d='M8 3v10M3 8h10'/>")
)

// fixedText is spans on one line at the width they take now: MyGo lays a
// frame out with the widths of the last one, and text grown since would wrap.
func fixedText(spans ...ui.Span) ui.Element {
	w := ui.Current().ShapeRichText(spans, mygostyle.Attr{}, 0).Width
	return ui.Spans(spans).Style(mygostyle.SingleLine(true), mygostyle.NoShrink(true), mygostyle.Width(float32(math.Ceil(float64(w)))+1))
}

// Reserve the readout's space once. Crossing a candle changes the paint and accessibility label.
func (a *application) legendReadout(read func(int) []ui.Span) ui.Element {
	cl := a.cell
	spans := ui.NewMemoFunc(func() (out []ui.Span) {
		cl.dataRevision.Get()
		i := cl.hoveredBar.Get()
		a.on(cl, func() { out = read(i) })
		return
	}, nil)
	size := ui.Current().ShapeRichText(spans.Peek(), mygostyle.Attr{}, 0)
	line := ui.Box().Style(mygostyle.Width(float32(math.Ceil(float64(size.Width)))+1), mygostyle.Height(max(size.Height, 16))).PassThrough(true)
	line.Label(func() string {
		var text strings.Builder
		for _, span := range spans.Get() {
			text.WriteString(span.Text)
		}
		return text.String()
	}).Draw(func(p *ui.Painter, r ui.Rect) { p.RichText(r.X, r.Y, 0, spans.Peek()...) })
	ui.WatchFunc(spans.Get, func(_, _ []ui.Span) { line.Repaint() }, nil)
	return line
}

// refreshIndicator repaints the chart and rebuilds the legends after a
// setting that changes what a legend row reads out.
func (a *application) refreshIndicator() {
	a.cell.repaintData()
	if a.cell.legendRevision != nil {
		a.cell.legendRevision.Set(a.cell.legendRevision.Peek() + 1)
	}
}

func (a *application) indicatorByID(id int64) *indicator {
	for i := range a.indicators {
		if a.indicators[i].ID == id {
			return &a.indicators[i]
		}
	}
	return nil
}

func (a *application) addIndicator(k *indKind) {
	var id int64
	for _, ind := range a.indicators {
		id = max(id, ind.ID)
	}
	a.indicators = append(slices.Clone(a.indicators), newIndicator(k, id+1, a.indicators))
	a.save()
}

func (a *application) deleteIndicator(id int64) {
	a.indicators = slices.DeleteFunc(slices.Clone(a.indicators), func(ind indicator) bool { return ind.ID == id })
	delete(a.series, id)
	delete(a.paneViews, id)
	if a.indEdit == id {
		a.indDialog, a.indEditing, a.indEdit, a.indTab = false, false, 0, 0
	}
	if a.stratID == id {
		a.stratID = 0
	}
	a.save()
}

// indicatorsButton opens the list of indicators to add.
func (a *application) indicatorsButton(t *ui.Theme, k palette) {
	pad := float32(10)
	if a.bar.fold >= foldWords {
		pad = 7
	}
	b := ui.Row().Key("indicators").Style(mygostyle.Height(28), mygostyle.Padding(0, pad), mygostyle.Margin(0, 4, 0, 6), mygostyle.Gap(6), mygostyle.Align(mygostyle.Center), mygostyle.Radius(4), mygostyle.Cursor(mygostyle.CursorPointer)).Label(lang.T("指标")).Tooltip(lang.T("添加指标"))
	switch {
	case a.indList:
		b.Style(mygostyle.Background(k.chosen))
	default:
		b.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
	}
	b.Children(func() {
		ui.Icon(fxIcon).Style(mygostyle.Width(18), mygostyle.Height(18), mygostyle.TextColor(t.Text))
		if a.bar.fold < foldWords {
			fixedText(ui.Span{Text: lang.T("指标"), Style: mygostyle.Of(mygostyle.FontSize(13.5), mygostyle.FontWeight(500), mygostyle.TextColor(t.Text))})
		}
	})
	b.OnClick(func() {
		a.indList, a.indFocus, a.indQuery = true, true, ""
		a.publishUI()
	})
}

// legends are, over the candles, the market, bar i read out and a row for
// each indicator drawn over them, and at the top of each indicator's pane
// its row.
func (a *application) legends(t *ui.Theme, k palette, index *ui.Signal[int], height float32) {
	cl := a.cell
	i := index.Peek()
	title, values := a.legendSpans(k, i)
	legend := a.fitLegend(ui.Column().Key("legend").Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Top(8), mygostyle.Left(10), mygostyle.Gap(2)).PassThrough(true))
	picking := modelValue(a, func() bool { return cl.replay.picking })
	legend.IgnoreInput(picking)
	ui.Watch(legend.Size().Get, func(_, _ ui.Size) {
		b := legend.Bounds()
		chart := cl.chartEl.Bounds()
		bounds := ui.Rect{X: b.X - chart.X, Y: b.Y - chart.Y, W: b.W, H: b.H}
		if cl.legendBox != bounds {
			cl.legendBox = bounds
			a.legendLayout.Update(func(v int) int { return v + 1 })
		}
	})
	legend.Children(func() {
		if len(title) > 0 {
			ui.Row().Style(mygostyle.Gap(6), mygostyle.Margin(0, 0, 2, 4), mygostyle.Align(mygostyle.Center)).PassThrough(true).Children(func() {
				if a.set.Chart.Logo {
					a.symIcon(a.symbol, 20).PassThrough(true)
				}
				ui.Spans(func() (title []ui.Span) {
					cl.dataRevision.Get()
					a.on(cl, func() { title, _ = a.legendSpans(k, cl.hoveredBar.Peek()) })
					return
				}).Style(mygostyle.SingleLine(true), mygostyle.NoShrink(true)).PassThrough(true)
			})
		}
		if len(values) > 0 {
			a.legendReadout(func(i int) []ui.Span { _, spans := a.legendSpans(k, i); return spans }).Style(mygostyle.Margin(0, 0, 2, 4))
		}
		for _, cs := range a.compares {
			a.compareLegendRow(t, k, cs, i)
		}
		over := 0
		for j := range a.indicators {
			if a.indicators[j].hiddenOnInterval(a.currentInterval()) {
				continue
			}
			if kind, ok := kindOf(a.indicators[j].Kind); ok && !kind.pane {
				over++
				if !a.indCollapsed {
					a.legendRow(t, k, &a.indicators[j], kind, i, false, nil)
					a.switches(t, k, &a.indicators[j], kind)
				}
			}
		}
		if over > 0 {
			a.legendFold(t, k, over)
		}
	})
	_, panes := a.layout(height - timeH)
	dragging := ui.NewSignal(false)
	for _, pn := range panes {
		ind := &a.indicators[pn.idx]
		kind, _ := kindOf(ind.Kind)
		paneLegend := a.fitLegend(ui.Column().Key(fmt.Sprintf("legend-%d", ind.ID)).Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Top(pn.y+4), mygostyle.Left(10)).PassThrough(true))
		paneLegend.IgnoreInput(picking)
		paneLegend.Children(func() {
			a.legendRow(t, k, ind, kind, i, len(panes) > 1, dragging)
			a.switches(t, k, ind, kind)
		})
	}
	if len(panes) > 1 {
		a.paneDrops(k, panes, dragging)
	}
}

// paneDrag is an indicator's pane dragged by its legend row, to go above
// or below another pane.
type paneDrag struct{ id int64 }

// paneDrops are where a pane dragged by its legend row can go: onto another
// pane, whose edge it comes in by shows, it takes that pane's place. They
// stay when no pane is dragged, letting the pointer through, as the drop
// comes in the frame after the drag ends.
func (a *application) paneDrops(k palette, panes []paneBox, dragging *ui.Signal[bool]) {
	for _, pn := range panes {
		id := a.indicators[pn.idx].ID
		kind, _ := kindOf(a.indicators[pn.idx].Kind)
		drop := ui.Box().Key(fmt.Sprintf("pane-drop-%d", id)).Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Top(pn.y), mygostyle.Height(pn.h), mygostyle.Left(0), mygostyle.Right(axisW)).
			Label(lang.F("放到 %s 的位置", kind.short))
		drop.IgnoreInput(func() bool { return !dragging.Get() })
		direction := ui.NewSignal(0)
		drop.OnDragOver(func(v paneDrag, over bool) {
			side := 0
			if over && v.id != id {
				side = -1
				if a.paneIndex(v.id) < pn.idx {
					side = 1
				}
			}
			direction.Set(side)
			drop.Repaint()
		})
		drop.Draw(func(p *ui.Painter, r ui.Rect) {
			side := direction.Peek()
			if side == 0 {
				return
			}
			p.Fill(r, k.accent.Alpha(.06), 0)
			if side > 0 {
				r.Y += r.H - 2
			}
			r.H = 2
			p.Fill(r, k.accent, 0)
		})
		drop.OnDrop(func(v paneDrag, _ ui.Point) { a.movePane(v.id, id) })
	}
}

func (a *application) paneIndex(id int64) int {
	return slices.IndexFunc(a.indicators, func(ind indicator) bool { return ind.ID == id })
}

// movePane puts indicator id's pane where onto's is, the panes between
// making room: going down it lands below onto, going up above it.
func (a *application) movePane(id, onto int64) {
	from, to := a.paneIndex(id), a.paneIndex(onto)
	if from < 0 || to < 0 || from == to {
		return
	}
	ind := a.indicators[from]
	// Taken out first, onto is one to the left going down: to is just past it.
	a.indicators = slices.Insert(slices.Delete(slices.Clone(a.indicators), from, from+1), to, ind)
	a.save()
}

var switchIcon = svg("<rect x='1.5' y='4.5' width='13' height='7' rx='3.5'/><circle cx='11' cy='8' r='1.6'/>")

// switches, under ind's row in its legend once pinned there from the row,
// are its switches (a script's input.bool) under their groups: a click
// turns one on or off and the indicator works itself out again, its
// settings not opened.
func (a *application) switches(t *ui.Theme, k palette, ind *indicator, kind *indKind) {
	if !ind.Toggles || len(kind.switches()) == 0 {
		return
	}
	ui.Column().Key(fmt.Sprintf("switches-%d", ind.ID)).Style(mygostyle.AlignSelf(mygostyle.Start), mygostyle.Margin(0, 0, 4, 8), mygostyle.Padding(4, 10), mygostyle.Gap(2), mygostyle.Radius(6), mygostyle.Background(a.set.Chart.Background.or(k.bg).Alpha(0.92)), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line)).Children(func() {
		group := ""
		for _, p := range kind.switches() {
			pd := kind.params[p]
			if pd.group != group {
				group = pd.group
				if group != "" {
					ui.Text(group).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true), mygostyle.Margin(4, 0, 0, 0))
				}
			}
			on := ind.Params[p] != 0
			name := lang.T(pd.name)

			onValue := ui.NewSignal(on)
			ui.Checkbox(onValue, name).OnChange(func() { ind.Params[p] = map[bool]float64{true: 1, false: 0}[onValue.Peek()]; a.save() }).Key(fmt.Sprintf("switch-%d-%d", ind.ID, p)).Label(lang.F("开关 %s %s", kind.short, name))

		}
	})
}

// legendRow is ind's row in a legend: its name, parameters and values at
// bar i in its lines' colors and, on hover, its buttons. Hidden, it is
// grey and keeps the button to show it. With drag, it drags its pane above
// or below another, and reports whether it is.
func (a *application) legendRow(t *ui.Theme, k palette, ind *indicator, kind *indKind, i int, drag bool, dragging *ui.Signal[bool]) {
	owner := a.cell
	id := ind.ID
	param := ind.paramText()
	if ind.NoStatusInputs {
		param = ""
	}
	// MinWidth keeps a row without its name and values under the pointer, for its buttons.
	row := ui.Row().Key(fmt.Sprintf("ind-%d", id)).Style(mygostyle.Height(22), mygostyle.MinWidth(30), mygostyle.Padding(0, 4), mygostyle.Gap(2), mygostyle.Align(mygostyle.Center), mygostyle.Radius(4)).
		Label(strings.TrimSpace(kind.short + " " + param))
	if drag {
		row.Drag(paneDrag{id}).Style(mygostyle.Cursor(mygostyle.CursorGrab)).Tooltip(lang.T("拖动可上下调整副图顺序"))
	}
	hovered := ui.NewSignal(false)
	row.OnHover(hovered.Set)
	row.Style(mygostyle.Hover(mygostyle.Background(a.set.Chart.Background.or(k.bg)), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line)))
	row.Children(func() {
		name := t.Text
		if ind.Hidden {
			name = t.TextMuted.Alpha(0.6)
		}
		// The buttons go between the name (and strategy pill) and the values, as
		// TradingView's: neither the name nor the clickable backtest pill moves
		// away when the pointer hovers the row.
		if st := a.set.Chart; st.IndTitles {
			title := []ui.Span{{Text: kind.short, Style: mygostyle.Of(mygostyle.FontSize(12), mygostyle.FontWeight(500), mygostyle.TextColor(name))}}
			// A script's inputs can run past the chart, taking the buttons after them
			// along (#128): cut short, as TradingView's legend does.
			if short := shorten(param, legendInputs); st.IndInputs && short != "" {
				title = append(title, span(" "+short, 12, t.TextMuted, 0))
			}
			fixedText(title...).Style(mygostyle.Margin(0, 4, 0, 0)).IgnoreInput(drag)
		}
		var s *series
		if !ind.Hidden && kind.broken == "" && kind.key != "vpvr" {
			s = a.seriesFor(ind)
			if kind.script != nil && kind.script.IsStrategy && s != nil && s.vm != nil && s.vm.Strategy != nil {
				a.strategyLegendPill(t, k, id, kind, s.vm.Strategy)
			}
		}
		failed := s != nil && s.vm != nil && s.vm.Err != nil
		switch {
		case kind.broken != "":
			fixedText(span(shorten(kind.broken, 48), 12, k.down, 0)).Style(mygostyle.Margin(0, 4, 0, 0))
		case failed:
			why := lang.F("运行出错：%s", s.vm.Err.Error())
			fixedText(span(shorten(why, 48), 12, k.down, 0)).Style(mygostyle.Margin(0, 4, 0, 0)).Tooltip(why)
		case kind.live != nil && !ind.Hidden:
			cl := a.cell
			ui.Text(func() (hint string) { cl.dataRevision.Get(); a.on(cl, func() { hint, _ = a.liveHint(kind) }); return }).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true), mygostyle.Margin(0, 4, 0, 0))
		}
		ui.Show(func() bool { return hovered.Get() || ind.Hidden }, func() {
			label, icon := "隐藏指标", eyeIcon
			if ind.Hidden {
				label, icon = "显示指标", eyeOffIcon
			}
			legendButton(t, k, fmt.Sprintf("ind-eye-%d", id), label, icon).OnClick(func() {
				ind.Hidden = !ind.Hidden
				a.save()
			})
		})
		ui.Show(hovered, func() {
			legendButton(t, k, fmt.Sprintf("ind-gear-%d", id), "指标设置", gearIcon).OnClick(func() {
				if kind.broken != "" {
					a.openEditor(kind.key, "")
				} else {
					a.openIndicator(id)
				}
			})
			if len(kind.switches()) > 0 {
				label := "开关：在图例下展开"
				if ind.Toggles {
					label = "开关：收起"
				}
				legendButton(t, k, fmt.Sprintf("ind-switches-%d", id), label, switchIcon).OnClick(func() {
					ind.Toggles = !ind.Toggles
					a.save()
				})
			}
			if a.canAlertIndicator(kind) {
				legendButton(t, k, fmt.Sprintf("ind-alert-%d", id), "添加指标警报", bellIcon).OnClick(func() {
					a.on(owner, func() { a.openIndicatorAlert(id) })
				})
			}
			legendButton(t, k, fmt.Sprintf("ind-del-%d", id), "删除指标", clearIcon).OnClick(func() {
				a.on(owner, func() { a.deleteIndicator(id) })
			})
		})
		if ind.Hidden || kind.broken != "" || failed || ind.NoStatusValues {
			return
		}
		a.legendReadout(func(i int) []ui.Span {
			s := a.seriesFor(ind)
			if kind.key == "vpvr" {
				var spans []ui.Span
				_, _, _, showVA := vpvrParams(ind)
				pocCol, vaCol := ind.color(kind, 1), ind.color(kind, 2)
				var prof vpvrProfile
				if from, to, ok := a.visibleSpan(); ok {
					prof = a.vpvrProfile(ind, from, to)
				}
				if len(prof.Bins) > 0 {
					spans = append(spans, span("POC "+a.valueTextPrec(kind, prof.POC, ind.precision(kind)), 12, pocCol, 0))
					if showVA {
						spans = append(spans,
							span("  VAH "+a.valueTextPrec(kind, prof.VAH, ind.precision(kind)), 12, vaCol, 0),
							span("  VAL "+a.valueTextPrec(kind, prof.VAL, ind.precision(kind)), 12, vaCol, 0),
						)
					}
				} else {
					spans = append(spans, span("POC —", 12, pocCol, 0))
					if showVA {
						spans = append(spans,
							span("  VAH —", 12, vaCol, 0),
							span("  VAL —", 12, vaCol, 0),
						)
					}
				}
				return spans
			}
			var spans []ui.Span
			// Skip na plots so SuperTrend's inactive 上升/下降趋势 (and the like)
			// do not show as "—" beside the name; keep plot titles when the kind
			// has more than one visible series.
			named := 0
			for j := range kind.plots {
				if !plotNotIn(ind, kind, s, j, pine.DisplayStatusLine) {
					named++
				}
			}
			for j, pl := range kind.plots {
				if plotNotIn(ind, kind, s, j, pine.DisplayStatusLine) {
					continue
				}
				off := ind.shift()
				if kind.script != nil {
					off = plotShift(s, j)
				}
				v := s.at(j, i-off)
				if math.IsNaN(v) {
					continue
				}
				text, col := a.valueTextPrec(kind, v, ind.precision(kind)), ind.color(kind, j)
				switch {
				case kind.script != nil:
					col = t.TextMuted
					if c, ok := plotColor(ind, kind, s, j, i-off); ok {
						col = c.Alpha(1)
					}
				case pl.style != plotLine:
					col = a.plotBarColor(ind, kind, j, s.out[j], i).Alpha(1)
				}
				if named > 1 {
					text = lang.T(pl.name) + " " + text
				}
				if len(spans) > 0 {
					text = "  " + text
				}
				spans = append(spans, span(text, 12, col, 0))
			}
			if ll, ok := kind.live.(liveLegend); ok {
				spans = append(spans, ll.legend(a, k)...)
			}
			return spans
		}).Style(mygostyle.Margin(0, 4))
	})
	if drag {
		row.OnDragging(dragging.Set)
	}
}

// legendInputs is how many characters of an indicator's inputs its legend
// row shows.
const legendInputs = 40

// legendFold, under the rows of the indicators over the candles, folds
// them away to leave the candles room, as TradingView's ^ does, and opens
// them again; folded, it says how many there are.
func (a *application) legendFold(t *ui.Theme, k palette, n int) {
	label, angle := "收起指标", float32(-90)
	if a.indCollapsed {
		label, angle = "展开指标", 90
	}
	b := ui.ButtonBase().Key("ind-fold").Style(mygostyle.AlignSelf(mygostyle.Start), mygostyle.Height(20), mygostyle.Padding(0, 5, 0, 5), mygostyle.Gap(4), mygostyle.Margin(0, 0, 0, 4), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(4), mygostyle.Background(a.set.Chart.Background.or(k.bg).Alpha(0.85)), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line), mygostyle.Cursor(mygostyle.CursorPointer)).Label(lang.T(label)).Tooltip(lang.T(label))
	b.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
	b.Children(func() {
		ui.Icon(chevronIcon).Style(mygostyle.Width(11), mygostyle.Height(11), mygostyle.TextColor(t.TextMuted), mygostyle.Rotate(angle))
		if a.indCollapsed {
			ui.Text(strconv.Itoa(n)).Style(mygostyle.FontSize(11), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
		}
	})
	b.OnClick(func() {
		a.indCollapsed = !a.indCollapsed
		a.save()
	})
}

func legendButton(t *ui.Theme, k palette, key, label string, icon *ui.SVG) ui.Element {
	label = lang.T(label)
	b := ui.ButtonBase().Key(key).Style(mygostyle.Width(22), mygostyle.Height(22), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(4), mygostyle.Cursor(mygostyle.CursorPointer)).Label(label).Tooltip(label)
	b.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
	return b.Children(func() {
		ui.Icon(icon).Style(mygostyle.Width(15), mygostyle.Height(15), mygostyle.TextColor(t.TextMuted))
	})
}

// movingPanel is the panel of the dialogBase being built, which its
// dialogHeader drags; nil outside one.
var movingPanel *struct {
	panel  ui.Element
	offset *ui.Signal[ui.Point]
	size   ui.Reader[ui.Size]
}

func (a *application) popup(open *bool) *ui.Signal[bool] {
	if a.popupSignals == nil {
		a.popupSignals = make(map[*bool]*ui.Signal[bool])
	}
	s := ui.NewSignal(*open)
	a.popupSignals[open] = s
	ui.Watch(s.Get, func(v, _ bool) {
		if a.popupSignals[open] == s {
			*open = v
		}
	})
	ui.OnCleanup(func() {
		if a.popupSignals[open] == s {
			delete(a.popupSignals, open)
		}
	})
	return s
}

func (a *application) setPopup(open *bool, value bool) {
	*open = value
	if s := a.popupSignals[open]; s != nil {
		s.Set(value)
	}
}

func dialogBase(open *bool, fn func(backdrop, panel ui.Element), dismiss ...func()) {
	signal := ui.NewSignal(*open)
	ui.Watch(signal.Get, func(v, was bool) {
		if was && !v && len(dismiss) > 0 {
			dismiss[0]()
			signal.Set(*open)
			return
		}
		*open = v
	})
	size := ui.Current().Size()
	ui.DialogBase(signal, func(backdrop, panel ui.Element) {
		off := ui.NewSignal(ui.Point{})
		panel.Style(ui.LivePose(func() mygostyle.Transform { p := off.Get(); return mygostyle.Transform{X: p.X, Y: p.Y} }))
		prev := movingPanel
		movingPanel = &struct {
			panel  ui.Element
			offset *ui.Signal[ui.Point]
			size   ui.Reader[ui.Size]
		}{panel, off, size}
		defer func() { movingPanel = prev }()
		fn(backdrop, panel)
	})
}

// clampTo is v held between lo and hi; 0, where a dialog rests centered,
// when they cross, as for a dialog wider than the window.
func clampTo(v, lo, hi float32) float32 {
	if lo > hi {
		return 0
	}
	return max(lo, min(v, hi))
}

// dialogHeader is a dialog's title and its close button, named closeLabel,
// both in Chinese and said in the language shown. Dragging it moves the
// dialogBase it is in.
func dialogHeader(t *ui.Theme, k palette, title, closeLabel string, close func()) {
	h := ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(56), mygostyle.NoShrink(true), mygostyle.Padding(0, 14, 0, 24), mygostyle.Align(mygostyle.Center))
	if p := movingPanel; p != nil {
		h.Style(mygostyle.Cursor(mygostyle.CursorMove))
		onHandleDrag(h, func(dx, dy float32) {
			r := p.panel.LayoutBounds()
			size := p.size.Get()
			off := p.offset.Peek()
			p.offset.Set(ui.Point{X: clampTo(off.X+dx, -r.X, size.Width-r.X-r.W), Y: clampTo(off.Y+dy, -r.Y, size.Height-r.Y-r.H)})
		}, nil, nil)
	}
	h.Children(func() {
		ui.Text(lang.T(title)).Style(mygostyle.FontSize(18), mygostyle.FontWeight(600), mygostyle.Grow(1))
		x := ui.ButtonBase().Key(closeLabel).Style(mygostyle.Width(30), mygostyle.Height(30), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(6), mygostyle.Cursor(mygostyle.CursorPointer)).Label(lang.T(closeLabel))
		x.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
		x.Children(func() {
			ui.Icon(clearIcon).Style(mygostyle.Width(14), mygostyle.Height(14), mygostyle.TextColor(t.TextMuted))
		}).OnClick(func() {
			close()
		})
	})
}

// searchKinds are the kinds whose names hold query, all for none: those
// built in, then the user's.
func searchKinds(query string) []*indKind {
	q := strings.ToLower(strings.TrimSpace(query))
	var out []*indKind
	all := make([]*indKind, 0, len(indKinds)+len(customs))
	for i := range indKinds {
		all = append(all, &indKinds[i])
	}
	all = append(all, customList()...)
	for _, k := range all {
		if q == "" || strings.Contains(strings.ToLower(k.key+" "+k.short+" "+k.name+" "+k.alias+" "+k.category+" "+lang.T(k.name)), q) {
			out = append(out, k)
		}
	}
	return out
}

// The indicators dialog's pages besides the categories, as TradingView's:
// the starred kinds, the user's scripts and the templates, then every kind
// built in.
const (
	indPageFav  = "收藏"
	indPageMine = "我的脚本"
	indPageTpl  = "指标模板"
	indPageAll  = "全部"
)

// indPageIcons are the sidebar's marks for its pages.
var indPageIcons = map[string]*ui.SVG{
	indPageFav:  starIcon,
	indPageMine: svg("<path d='M5.5 4.5 2 8l3.5 3.5M10.5 4.5 14 8l-3.5 3.5M9 3l-2 10'/>"),
	indPageTpl:  svg("<path d='M8 2l6 3-6 3-6-3z'/><path d='M2 8l6 3 6-3M2 11l6 3 6-3'/>"),
	indPageAll:  svg("<rect x='2.5' y='2.5' width='4.5' height='4.5' rx='1'/><rect x='9' y='2.5' width='4.5' height='4.5' rx='1'/><rect x='2.5' y='9' width='4.5' height='4.5' rx='1'/><rect x='9' y='9' width='4.5' height='4.5' rx='1'/>"),
	"策略":        svg("<circle cx='8' cy='8' r='5.8'/><circle cx='8' cy='8' r='2.8'/>"),
	"形态":        svg("<path d='M2 12.5l3.5-6 2.5 3.5 2.5-5 3.5 7.5'/>"),
	"均线":        svg("<path d='M2 10.5c2 0 2.5-4 4.5-4s2.5 3 4.5 3 2-2.5 3-2.5'/>"),
	"通道":        svg("<path d='M2 5.5c2.5-1.5 4 .8 6-.8s4-1.6 6-.8M2 12c2.5-1.5 4 .8 6-.8s4-1.6 6-.8'/>"),
	"趋势":        svg("<path d='M2 12l4-4 2.5 2.5L14 5'/><path d='M10.5 5H14v3.5'/>"),
	"震荡":        svg("<path d='M2 8c1.2-4 2.4-4 3.2 0s2 4 3.2 0 2-4 3.2 0 1.6 3.2 2.4 1.6'/>"),
	"波动":        svg("<path d='M2 8h2.5L6 4l2.5 8L10 6.5 11.2 8H14'/>"),
	"成交量":       svg("<path d='M3.5 13V9M6.5 13V5M9.5 13V7.5M12.5 13V3.5'/>"),
	"订单流":       svg("<path d='M2.5 4h7M2.5 7h10M2.5 10h5.5M2.5 13h11'/>"),
}

// indPageOf is the page the dialog opens on: the starred kinds when there
// are some, else every kind.
func (a *application) indPageOf() string {
	if len(a.set.FavKinds) > 0 {
		return indPageFav
	}
	return indPageAll
}

// indHits are the kinds the dialog lists for page and query, in the order of
// the categories; a query searches them all, the user's among them.
func (a *application) indHits(page, query string) []*indKind {
	var from []*indKind
	switch {
	case strings.TrimSpace(query) != "":
		from = searchKinds(query)
	case page == indPageMine:
		return customList()
	case page == indPageTpl:
		return nil
	default:
		from = searchKinds("")
	}
	var out []*indKind
	for _, cat := range categories {
		for _, kind := range from {
			if kind.category != cat || strings.TrimSpace(query) == "" && !a.onPage(kind, page) {
				continue
			}
			out = append(out, kind)
		}
	}
	return out
}

func (a *application) onPage(kind *indKind, page string) bool {
	switch page {
	case indPageFav:
		return slices.Contains(a.set.FavKinds, kind.key)
	case indPageAll:
		return kind.category != "自定义" // the user's are on their own page
	}
	return kind.category == page
}

// toggleFavKind stars key, or takes its star off.
func (a *application) toggleFavKind(key string) {
	if i := slices.Index(a.set.FavKinds, key); i >= 0 {
		a.set.FavKinds = slices.Delete(a.set.FavKinds, i, i+1)
	} else {
		a.set.FavKinds = append(a.set.FavKinds, key)
	}
	a.save()
}

// The widths of the list's columns: the star, the name, the category when
// the list mixes them, where it draws and what is on the chart.
const (
	indStarW  = 20
	indNameW  = 120
	indCatW   = 56
	indPaneW  = 40
	indAddedW = 112 // count, delete and edit: a custom kind shows all three at once
)

// indicatorsDialog lists the kinds to add, as TradingView's: a sidebar of
// pages, the starred, the user's scripts, the templates and the categories,
// and the list of the page picked or of what the search finds. A click adds
// one, the dialog staying open to add more.
func (a *application) indicatorsDialog(t *ui.Theme, k palette) {
	c := ui.Current()
	if !a.indList {
		a.indSeen, a.indIdx, a.indReveal, a.indPage = "", 0, false, ""
		return
	}
	if a.indPage == "" {
		a.indPage = a.indPageOf()
	}
	size := c.Size()
	dialogBase(&a.indList, func(backdrop, panel ui.Element) {
		backdrop.Style(mygostyle.Background(mygostyle.RGBA(0, 0, 0, 0.45)))
		ring, shade := mygostyle.RGBA(0, 0, 0, 0.06), mygostyle.RGBA(0, 0, 0, 0.2)
		if t.Dark {
			ring, shade = mygostyle.RGBA(255, 255, 255, 0.07), mygostyle.RGBA(0, 0, 0, 0.55)
		}

		panel.Style(mygostyle.Width(func() float32 { return min(860, size.Get().Width-48) })).Style(mygostyle.Height(func() float32 { return min(680, size.Get().Height-48) })).Style(mygostyle.Radius(18), mygostyle.Background(k.bg), mygostyle.BorderWidth(1), mygostyle.BorderColor(ring), mygostyle.Shadow(mygostyle.BoxShadow{Y: 16, Blur: 48, Color: shade})).Label(lang.T("添加指标"))
		query := modelValue(a, func() string { return a.indQuery })
		page := modelValue(a, func() string { return a.indPage })
		selected := modelValue(a, func() int { return a.indIdx })
		catalog := modelValue(a, func() string { return strings.Join(a.set.FavKinds, "|") })
		owner := a.cell
		hits := func() []*indKind { return a.indHits(a.indPage, a.indQuery) }
		ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill)).Children(func() {
			ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Padding(22, 20, 0, 28), mygostyle.Align(mygostyle.Center)).Children(func() {
				ui.Text(lang.T("指标")).Style(mygostyle.FontSize(22), mygostyle.FontWeight(700), mygostyle.Grow(1), mygostyle.SingleLine(true))
				x := ui.ButtonBase().Key("关闭指标列表").Style(mygostyle.Width(34), mygostyle.Height(34), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(8), mygostyle.Cursor(mygostyle.CursorPointer)).Label(lang.T("关闭指标列表"))
				x.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
				x.Children(func() {
					ui.Icon(clearIcon).Style(mygostyle.Width(16), mygostyle.Height(16), mygostyle.TextColor(t.TextMuted))
				}).OnClick(func() {
					a.indList = false
					a.publishUI()
				})
			})
			ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Padding(16, 28, 10, 28)).Children(func() {
				box := ui.Row().Key("ind-search").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(46), mygostyle.Padding(0, 14), mygostyle.Gap(12), mygostyle.Align(mygostyle.Center), mygostyle.Radius(10), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line))
				box.Children(func() {
					ui.Icon(searchIcon).Style(mygostyle.Width(18), mygostyle.Height(18), mygostyle.TextColor(t.TextMuted), mygostyle.NoShrink(true))

					in := ui.TextInput(query).OnChange(func() { a.indQuery = query.Peek() }).
						Placeholder(lang.T("搜索指标，如 MA、MACD、布林")).
						OnTextKey(func(key ui.TextKey) bool {
							if key.Mods == 0 && stepSearchIndex(&a.indIdx, len(hits()), key.Key) {
								a.indReveal = true
								selected.Set(a.indIdx)
								return true
							}
							return false
						})
					in.Key("ind-query").Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Background(mygostyle.Transparent), mygostyle.BorderWidth(0), mygostyle.BorderColor(mygostyle.Transparent), mygostyle.Padding(0), mygostyle.FontSize(16)).Label(lang.T("搜索指标"))

					if a.indFocus {
						in.Focus()
						a.indFocus = false
					}
					if in.Focused() {
						box.Style(mygostyle.BorderWidth(1), mygostyle.BorderColor(t.TextMuted))
					}
					in.OnSubmit(func() {
						if kinds := hits(); len(kinds) > 0 {
							a.chooseKind(kinds[min(a.indIdx, len(kinds)-1)])
						}
					})
				})
			})
			ui.Dynamic(func() {
				query.Get()
				page.Get()
				selected.Get()
				catalog.Get()
				owner.legendRevision.Get()
				searching := strings.TrimSpace(a.indQuery) != ""
				hits := a.indHits(a.indPage, a.indQuery)
				if seen := a.indPage + "\x00" + a.indQuery; a.indSeen != seen {
					// Enter adds the first hit the market can have.
					a.indSeen, a.indIdx, a.indReveal = seen, 0, true
					for i, kind := range hits {
						if _, ok := a.liveHint(kind); ok {
							a.indIdx = i
							break
						}
					}
				}
				a.indIdx = min(a.indIdx, max(0, len(hits)-1))
				ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Grow(1), mygostyle.MinHeight(0)).Children(func() {
					ui.ScrollView().Key("ind-nav").Style(mygostyle.Width(220), mygostyle.Height(mygostyle.Fill), mygostyle.NoShrink(true)).Children(func() {
						ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(4, 8, 16, 20)).Children(func() {
							a.indNavGroup(t, "个人")
							for _, p := range []string{indPageFav, indPageMine, indPageTpl} {
								a.indNavItem(t, k, p, searching)
							}
							a.indNavGroup(t, "内置")
							a.indNavItem(t, k, indPageAll, searching)
							for _, cat := range categories[1:] { // 自定义 is 我的脚本
								a.indNavItem(t, k, cat, searching)
							}
						})
					})
					ui.Column().Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Height(mygostyle.Fill), mygostyle.Padding(0, 20, 0, 8)).Children(func() {
						a.indPane(t, k, hits, searching)
					})
				})
			})
		})
	}, func() { a.indList = false; a.publishUI() })
}

func (a *application) indNavGroup(t *ui.Theme, label string) {
	ui.Text(lang.T(label)).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.Padding(12, 12, 4, 12), mygostyle.SingleLine(true))
}

// indNavItem is a page in the sidebar; picking one leaves the search.
func (a *application) indNavItem(t *ui.Theme, k palette, page string, searching bool) {
	on := a.indPage == page && !searching
	b := ui.ButtonBase().Key("ind-page-"+page).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(36), mygostyle.NoShrink(true), mygostyle.Padding(0, 12, 0, 12), mygostyle.Radius(8), mygostyle.Cursor(mygostyle.CursorPointer)).Label(lang.T(page)).AccessSelected(on)
	switch {
	case on:
		b.Style(mygostyle.Background(k.sel))
	default:
		b.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
	}
	b.Children(func() {
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill), mygostyle.Gap(12), mygostyle.Align(mygostyle.Center)).Children(func() {
			ui.Icon(indPageIcons[page]).Style(mygostyle.Width(18), mygostyle.Height(18), mygostyle.NoShrink(true), mygostyle.TextColor(t.Text))
			name := ui.Text(lang.T(page)).Style(mygostyle.FontSize(14), mygostyle.SingleLine(true))
			if on {
				name.Style(mygostyle.FontWeight(600))
			}
		})
	})
	b.OnClick(func() {
		a.indPage, a.indQuery, a.indFocus = page, "", true
		a.publishUI()
	})
}

// indPane is the list of the page picked, or of what the search finds.
func (a *application) indPane(t *ui.Theme, k palette, hits []*indKind, searching bool) {
	note := func(s string) {
		ui.Text(s).Style(mygostyle.FontSize(14), mygostyle.TextColor(t.TextMuted), mygostyle.Padding(32, 12), mygostyle.Width(mygostyle.Fill))
	}
	switch {
	case searching:
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(40), mygostyle.NoShrink(true), mygostyle.Padding(0, 12, 0, 12), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
			ui.Text(lang.T("搜索结果")).Style(mygostyle.FontSize(15), mygostyle.FontWeight(600), mygostyle.SingleLine(true))
			ui.Text(strconv.Itoa(len(hits))).Style(mygostyle.FontSize(13), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
		})
		if len(hits) == 0 {
			note(lang.F("没有找到「%s」", strings.TrimSpace(a.indQuery)))
			return
		}
	case a.indPage == indPageTpl:
		ui.ScrollView().Key("ind-tpl").Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(0)).Children(func() {
			ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(0, 0, 16, 0)).Children(func() { a.templates(t, k) })
		})
		return
	case a.indPage == indPageMine:
		a.customButtons(t, k)
		if len(hits) == 0 {
			note(lang.T("还没有自己的指标：新建一个，或者从 TradingView 复制 Pine 脚本后点「从剪贴板导入」。"))
			return
		}
	case a.indPage == indPageFav && len(hits) == 0:
		note(lang.T("点指标前面的 ☆ 收藏，常用的就都在这里。"))
		return
	}
	mixed := searching || a.indPage == indPageFav // the categories mixed: a column says which
	ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(30), mygostyle.NoShrink(true), mygostyle.Padding(0, 12, 0, 12), mygostyle.Gap(12), mygostyle.Align(mygostyle.Center)).Children(func() {
		head := func(s string, w float32) ui.Element {
			e := ui.Text(lang.T(s)).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true), mygostyle.NoShrink(true))
			if w > 0 {
				e.Style(mygostyle.Width(w))
			}
			return e
		}
		ui.Box().Style(mygostyle.Width(indStarW), mygostyle.NoShrink(true))
		head("名称", indNameW)
		head("说明", 0).Style(mygostyle.Grow(1), mygostyle.MinWidth(0))
		if mixed {
			head("分类", indCatW)
		}
		head("位置", indPaneW)
		ui.Box().Style(mygostyle.Width(indAddedW), mygostyle.NoShrink(true))
	})
	ui.ScrollView().Key("ind-kinds").Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(0)).Children(func() {
		ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(0, 0, 16, 0)).Children(func() {
			cat := ""
			for i, kind := range hits {
				if a.indPage == indPageAll && !searching && kind.category != cat {
					cat = kind.category
					ui.Text(lang.T(cat)).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.Padding(14, 12, 6, 12), mygostyle.SingleLine(true))
				}
				a.kindRow(t, k, kind, i == a.indIdx, mixed)
			}
		})
	})
}

func (a *application) kindRow(t *ui.Theme, k palette, kind *indKind, selected, mixed bool) {
	count := 0
	for _, ind := range a.indicators {
		if ind.Kind == kind.key {
			count++
		}
	}
	hint, ok := a.liveHint(kind) // ok false greys it out: the market cannot have it
	row := ui.Row().Key("kind-"+kind.key).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(40), mygostyle.NoShrink(true), mygostyle.Padding(0, 12, 0, 12), mygostyle.Gap(12), mygostyle.Align(mygostyle.Center), mygostyle.Radius(8), mygostyle.Cursor(mygostyle.CursorPointer)).Label(lang.F("添加 %s", kind.short))
	if !ok {
		row.Style(mygostyle.Cursor(mygostyle.CursorDefault)).Tooltip(hint)
	}
	hovered := ui.NewSignal(false)
	row.OnHover(hovered.Set)
	switch {
	case selected:
		row.Style(mygostyle.Background(k.sel)).AccessSelected(true)
		if a.indReveal {
			row.ScrollIntoView(ui.ScrollIntoViewOptions{})
			a.indReveal = false
		}
	default:
		row.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
	}

	row.Children(func() {
		fav := slices.Contains(a.set.FavKinds, kind.key)
		ui.Show(func() bool { return fav || hovered.Get() }, func() {
			label, icon, ink := lang.F("收藏 %s", kind.short), starIcon, t.TextMuted
			if fav {
				label, icon, ink = lang.F("取消收藏 %s", kind.short), starFillIcon, k.amber
			}
			st := ui.ButtonBase().Key("fav-"+kind.key).Style(mygostyle.Width(indStarW), mygostyle.Height(indStarW), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Cursor(mygostyle.CursorPointer)).Label(label).Tooltip(label)
			if !fav {
				st.Group()
			}
			st.Children(func() {
				ui.Icon(icon).Style(mygostyle.Width(15), mygostyle.Height(15), mygostyle.TextColor(ink), mygostyle.GroupHover(mygostyle.TextColor(t.Text)))
			}).OnClick(func() {
				a.toggleFavKind(kind.key)
			})
		}, func() {
			ui.Box().Style(mygostyle.Width(indStarW), mygostyle.NoShrink(true))
		})
		name := ui.Text(kind.short).Style(mygostyle.FontSize(14), mygostyle.FontWeight(500), mygostyle.Width(indNameW), mygostyle.NoShrink(true), mygostyle.SingleLine(true))
		desc := lang.T(kind.name)
		descInk := t.TextMuted
		switch {
		case kind.broken != "":
			desc, descInk = kind.broken, k.down
		case !ok:
			name.Style(mygostyle.TextColor(t.TextMuted.Alpha(0.6)))
			desc, descInk = desc+" · "+hint, t.TextMuted.Alpha(0.6)
		}
		ui.Text(desc).Style(mygostyle.FontSize(14), mygostyle.TextColor(descInk), mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.SingleLine(true))
		if mixed {
			ui.Text(lang.T(cmp.Or(map[string]string{"自定义": indPageMine}[kind.category], kind.category))).Style(mygostyle.FontSize(13), mygostyle.TextColor(t.TextMuted), mygostyle.Width(indCatW), mygostyle.NoShrink(true), mygostyle.SingleLine(true))
		}
		ui.Text(map[bool]string{false: lang.T("主图"), true: lang.T("副图")}[kind.pane]).Style(mygostyle.FontSize(13), mygostyle.TextColor(t.TextMuted), mygostyle.Width(indPaneW), mygostyle.NoShrink(true), mygostyle.SingleLine(true))
		ui.Row().Style(mygostyle.Width(indAddedW), mygostyle.NoShrink(true), mygostyle.Gap(4), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.End)).Children(func() {
			if count > 0 {
				fixedText(span(lang.F("已添加 %d", count), 12, k.accent, 0))
				// Takes the one added last off the chart, the list left open.
				legendButton(t, k, "kind-del-"+kind.key, lang.F("删除 %s", kind.short), clearIcon).OnClick(func() {
					var id int64
					for _, ind := range a.indicators {
						if ind.Kind == kind.key {
							id = ind.ID
						}
					}
					a.deleteIndicator(id)
				})
			}
			if kind.custom != "" {
				legendButton(t, k, "edit-"+kind.key, lang.F("编辑 %s", kind.short), editIcon).OnClick(func() {
					a.openEditor(kind.key, "")
				})
			}
		})
	})
	row.OnClick(func() { a.chooseKind(kind) })
}

func (a *application) chooseKind(kind *indKind) {
	if _, ok := a.liveHint(kind); !ok {
		return
	}
	if kind.broken != "" {
		a.openEditor(kind.key, "")
	} else {
		a.addIndicator(kind)
	}
}

func (a *application) openIndicator(id int64) {
	defer a.publishUI()
	if ind := a.indicatorByID(id); ind != nil {
		a.indEdit, a.indBefore, a.indDialog, a.indEditing, a.indTab = id, cloneIndicator(*ind), true, true, 0
	}
}

// closeIndicator keeps the indicator as set, or puts it back as it was.
func (a *application) closeIndicator(keep bool) {
	if ind := a.indicatorByID(a.indEdit); ind != nil && !keep {
		*ind = cloneIndicator(a.indBefore)
	}
	a.indDialog, a.indEditing, a.indEdit, a.indTab = false, false, 0, 0
	a.save()
}

// indTabs are the pages of an indicator's settings, after TradingView's:
// its inputs, the style of its plots, and the bar sizes it shows on.
var indTabs = []string{"输入", "样式", "可见范围"}

// indicatorNote says why a page has nothing to show.
func indicatorNote(t *ui.Theme, text string) {
	ui.Text(lang.T(text)).Style(mygostyle.FontSize(13), mygostyle.TextColor(t.TextMuted), mygostyle.Padding(22, 0, 8, 0))
}

// indicatorDialog sets an indicator up on three tabs, as TradingView's:
// 输入 its parameters, 样式 its plots, shapes, drawing objects and outputs,
// and 可见范围 the bar sizes it shows on. As the chart settings, what changes
// shows at once.
func (a *application) indicatorDialog(t *ui.Theme, k palette) {
	c := ui.Current()
	if a.indEditing && !a.indDialog { // closed by Escape or a click beside it
		a.closeIndicator(false)
	}
	if !a.indDialog {
		return
	}
	ind := a.indicatorByID(a.indEdit)
	if ind == nil {
		a.indDialog, a.indEditing, a.indTab = false, false, 0
		return
	}
	kind, _ := kindOf(ind.Kind)
	id := strconv.FormatInt(ind.ID, 10)
	size := c.Size()
	a.indTab = min(max(a.indTab, 0), len(indTabs)-1)
	reset := ui.NewSignal(0)
	tabValue := ui.NewSignal(a.indTab)
	dialogBase(&a.indDialog, func(backdrop, panel ui.Element) {
		backdrop.Style(mygostyle.Background(mygostyle.RGBA(0, 0, 0, 0.45)))
		const headerH, tabsH, footerH = 56, 40, 64
		height := func() float32 { return min(640, size.Get().Height-48) }

		panel.Style(mygostyle.Width(540), mygostyle.MaxHeight(height), mygostyle.Radius(10), mygostyle.Background(k.bg), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line), mygostyle.Shadow(mygostyle.BoxShadow{Y: 12, Blur: 40, Color: mygostyle.RGBA(0, 0, 0, 0.35)})).Label(lang.F("%s 设置", kind.short))
		ui.Column().Style(mygostyle.Width(mygostyle.Fill)).Children(func() {
			dialogHeader(t, k, kind.short+" · "+lang.T(kind.name), "关闭指标设置", func() { a.closeIndicator(false) })
			shown := make([]string, len(indTabs))
			for i, tab := range indTabs {
				shown[i] = lang.T(tab)
			}
			ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(tabsH), mygostyle.NoShrink(true), mygostyle.Padding(0, 24, 6, 24)).Children(func() {
				ui.Tabs(tabValue, shown...).OnChange(func() { a.indTab = tabValue.Peek() }).Key("indicator-tabs")
			})
			ui.Dynamic(func() {
				reset.Get()
				tab := indTabs[tabValue.Get()]
				ui.ScrollView().Key("ind-settings-"+id+"-"+tab).Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(0), mygostyle.MaxHeight(func() float32 { return max(0, height()-headerH-tabsH-footerH-2) })).Children(func() {
					ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(0, 28, 16, 24)).Children(func() {
						switch tab {
						case "输入":
							a.indicatorInputsPage(t, kind, ind, id)
						case "样式":
							a.indicatorStylePage(t, k, kind, ind, id)
						case "可见范围":
							a.indicatorVisibilityPage(t, kind, ind, id)
						}
					})
				})
			})
			ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(footerH), mygostyle.NoShrink(true), mygostyle.Padding(0, 20), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center), mygostyle.BorderColor(k.line), mygostyle.BorderWidth(1, 0, 0, 0)).Children(func() {
				ui.Button(lang.T("恢复默认")).OnClick(func() {
					fresh := indicator{ID: ind.ID, Kind: ind.Kind, Hidden: ind.Hidden, Height: ind.Height}
					fresh.fix()
					*ind = fresh
					reset.Update(func(rev int) int { return rev + 1 })
					a.cell.repaintData()
				})
				if a.canAlertIndicator(kind) {
					ui.Button(lang.T("添加警报")).OnClick(func() {
						indID := ind.ID
						a.closeIndicator(true)
						a.openIndicatorAlert(indID)
					})
				}
				if kind.custom != "" {
					ui.Button(lang.T("编辑代码")).OnClick(func() {
						key := kind.key
						a.closeIndicator(true)
						a.openEditor(key, "")
					})
				}
				ui.Box().Style(mygostyle.Grow(1))
				ui.Button(lang.T("取消")).OnClick(func() {
					a.closeIndicator(false)
				})
				ui.PrimaryButton(lang.T("确认")).OnClick(func() {
					a.closeIndicator(true)
				})
			})
		})
	}, func() { a.closeIndicator(false) })
}

// indicatorInputsPage is 输入: the kind's inputs in their groups, then the
// source it is worked out from and the bars it is drawn shifted.
func (a *application) indicatorInputsPage(t *ui.Theme, kind *indKind, ind *indicator, id string) {
	group := "\x00" // the one headed last, none yet
	hasParams := false
	for _, line := range paramLines(kind.params) {
		hasParams = true
		if g := kind.params[line[0]].group; g != group {
			section(t, cmp.Or(g, "参数"))
			group = g
		}
		a.paramRow(kind, ind, id, line)
	}
	if kind.source || kind.offset {
		section(t, "数据")
	}
	if kind.source {
		row("源", func() {
			a.dropdown(kind.short+" 源", sources, ind.Source, func(v string) { ind.Source = v }).Style(mygostyle.Width(170), mygostyle.MinWidth(170)).Label(lang.F("%s 源", kind.short))
		})
	}
	if kind.offset {
		row("偏移", func() {
			offsetValue := ui.NewSignal(ind.Offset)
			ui.NumberInput(offsetValue, -maxOffset, maxOffset, 1).OnChange(func() { ind.Offset = offsetValue.Peek(); a.cell.repaintData() }).Key("ind-offset-"+id).Style(mygostyle.Width(170), mygostyle.NoShrink(true)).Label(lang.F("%s 偏移", kind.short))
			ui.Text(lang.T("根K线")).Style(mygostyle.FontSize(13), mygostyle.TextColor(t.TextMuted))
		})
	}
	if !hasParams && !kind.source && !kind.offset {
		indicatorNote(t, "此指标没有可调参数。")
	}
}

// indicatorStylePage is 样式: each plot's show switch, colors, line width
// and line style, a script's shapes and drawing objects, then its outputs'
// precision and status-line switches, as TradingView's.
func (a *application) indicatorStylePage(t *ui.Theme, k palette, kind *indKind, ind *indicator, id string) {
	sc := kind.script
	shown := 0
	for j, pl := range kind.plots {
		if pl.hidden {
			continue
		}
		shown++
		key := "ind-" + id + "-" + strconv.Itoa(j)
		title := lang.T(pl.name)
		styleRow := func(controls func()) {
			ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(40), mygostyle.Gap(12), mygostyle.Align(mygostyle.Center)).Children(func() {
				visible := ui.NewSignal(!ind.plotHidden(kind, j))
				ui.Checkbox(visible, title).OnChange(func() {
					ind.setPlotHidden(len(kind.plots), j, !visible.Peek())
					a.cell.repaintData()
				}).Key(key+"-vis").Style(mygostyle.Width(160), mygostyle.NoShrink(true)).Label(lang.F("显示 %s", title))
				ui.Row().Style(mygostyle.Grow(1), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(controls)
			})
		}
		// A line's style, as TradingView's: a script's plot drawn as bars,
		// circles or crosses has none.
		lineStyle := func() {
			if sc != nil && j < len(sc.Plots) && !slices.Contains(strokedStyles, sc.Plots[j].Style) {
				return
			}
			a.dropdown(key+"-style", lineStyles, strconv.Itoa(ind.lineStyle(j)), func(v string) {
				st, _ := strconv.Atoi(v)
				ind.setLineStyle(len(kind.plots), j, st)
			}).Style(mygostyle.Width(96), mygostyle.MinWidth(96)).Label(lang.F("%s线型", title))
		}
		width := func() {
			widthButtons(t, k, key+"-width", ind.Widths[j], func(w float64) {
				ind.Widths[j] = w
				a.cell.repaintData()
			})
		}
		switch {
		case pl.dynamic:
			styleRow(func() {
				ui.Text(lang.T("颜色随脚本")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.Width(60))
				width()
				lineStyle()
			})
		case pl.style != plotLine:
			up, down := "上涨", "下跌"
			if pl.style == plotHist {
				up, down = "零轴上方", "零轴下方"
			}
			styleRow(func() {
				a.well(key+"-up", func() (mygostyle.Color, hexColor) { return ind.color(kind, j), ind.Colors[j] }, func(h hexColor) { ind.Colors[j] = h }).Label(lang.F("%s%s颜色", title, lang.T(up))).Tooltip(lang.T(up))
				a.well(key+"-down", func() (mygostyle.Color, hexColor) { return ind.downColor(kind, j), ind.Downs[j] }, func(h hexColor) { ind.Downs[j] = h }).Label(lang.F("%s%s颜色", title, lang.T(down))).Tooltip(lang.T(down))
			})
		default:
			styleRow(func() {
				a.well(key+"-color", func() (mygostyle.Color, hexColor) { return ind.color(kind, j), ind.Colors[j] }, func(h hexColor) { ind.Colors[j] = h }).Label(lang.F("%s线色", title)).Tooltip(lang.T("线色"))
				width()
				lineStyle()
			})
		}
	}
	// A script's plotshape, plotchar and plotarrow rows: each shape's show
	// switch, its glyph and its location, as TradingView's.
	shapes := 0
	if sc != nil {
		for j, sh := range sc.Shapes {
			shapes++
			key := fmt.Sprintf("ind-%s-shape-%d", id, j)
			title := cmp.Or(lang.T(sh.Title), lang.F("标记 %d", j+1))
			ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(40), mygostyle.Gap(12), mygostyle.Align(mygostyle.Center)).Children(func() {
				visible := ui.NewSignal(!ind.itemHidden(fmt.Sprintf("shape:%d", j)))
				ui.Checkbox(visible, title).OnChange(func() {
					ind.setItemHidden(fmt.Sprintf("shape:%d", j), !visible.Peek())
					a.cell.repaintData()
				}).Key(key+"-vis").Style(mygostyle.Width(160), mygostyle.NoShrink(true)).Label(lang.F("显示 %s", title))
				ui.Box().Key(key+"-icon").Style(mygostyle.Width(22), mygostyle.Height(22), mygostyle.NoShrink(true)).Draw(func(p *ui.Painter, r ui.Rect) {
					col := ind.shapeColor(j, sh)
					if !col.IsSet() {
						col = t.Text
					}
					drawShape(p, sh.Style, sh.Char, r.X+r.W/2, r.Y+r.H/2, 13, col, col, "")
				})
				if !sh.Arrow {
					cur := strconv.Itoa(ind.shapeLoc(j, sh) + 1)
					a.dropdown(key+"-loc", shapeLocations, cur, func(v string) {
						loc, _ := strconv.Atoi(v)
						ind.setShapeLoc(j, loc-1)
						a.cell.repaintData()
					}).Style(mygostyle.Width(130), mygostyle.MinWidth(130)).Label(lang.F("%s位置", title))
				}
				ui.Box().Style(mygostyle.Grow(1))
				a.well(key+"-color", func() (mygostyle.Color, hexColor) {
					var h hexColor
					if j < len(ind.ShapeColors) {
						h = ind.ShapeColors[j]
					}
					return ind.shapeColor(j, sh), h
				}, func(h hexColor) {
					ind.setShapeColor(j, h)
					a.cell.repaintData()
				}).Label(lang.F("%s颜色", title)).Tooltip(lang.T("颜色"))
			})
		}
	}
	// The drawing objects the script makes, by kind, then each line, fill,
	// background and bar color it declares, as TradingView's 图形对象.
	objects := 0
	if sc != nil {
		type objectRow struct{ key, name string }
		var rows []objectRow
		add := func(used bool, key, name string) {
			if used {
				rows = append(rows, objectRow{key, name})
			}
		}
		add(sc.HasBoxes, "boxes", lang.T("框"))
		add(sc.HasLabels, "labels", lang.T("窗格标签"))
		add(sc.HasLines, "lines", lang.T("线"))
		add(sc.HasTables, "tables", lang.T("表格"))
		add(sc.HasPolylines, "polylines", lang.T("多段线"))
		add(sc.HasLineFills, "linefills", lang.T("线间填充"))
		for j, h := range sc.Hlines {
			rows = append(rows, objectRow{fmt.Sprintf("hline:%d", j), cmp.Or(lang.T(h.Title), lang.F("水平线 %d", j+1))})
		}
		for j, f := range sc.Fills {
			if !f.Hidden {
				rows = append(rows, objectRow{fmt.Sprintf("fill:%d", j), cmp.Or(lang.T(f.Title), lang.F("填充 %d", j+1))})
			}
		}
		for j, bg := range sc.Bgs {
			rows = append(rows, objectRow{fmt.Sprintf("bg:%d", j), cmp.Or(lang.T(bg.Title), lang.F("背景 %d", j+1))})
		}
		for j, bc := range sc.Barcolors {
			rows = append(rows, objectRow{fmt.Sprintf("barcolor:%d", j), cmp.Or(lang.T(bc.Title), lang.F("K 线颜色 %d", j+1))})
		}
		if len(rows) > 0 {
			section(t, "图形对象")
			for _, o := range rows {
				objects++
				itemKey, name := o.key, o.name
				ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(40), mygostyle.Gap(12), mygostyle.Align(mygostyle.Center)).Children(func() {
					on := ui.NewSignal(!ind.itemHidden(itemKey))
					ui.Checkbox(on, name).OnChange(func() {
						ind.setItemHidden(itemKey, !on.Peek())
						a.cell.repaintData()
					}).Key("ind-"+id+"-obj-"+strings.ReplaceAll(itemKey, ":", "-")).Style(mygostyle.Width(260), mygostyle.NoShrink(true)).Label(lang.F("显示 %s", name))
					ui.Box().Style(mygostyle.Grow(1))
					a.well("ind-"+id+"-obj-"+strings.ReplaceAll(itemKey, ":", "-")+"-color", func() (mygostyle.Color, hexColor) {
						return a.drawObjectColor(ind, itemKey, t.TextMuted)
					}, func(h hexColor) {
						ind.setDrawColor(itemKey, h)
						a.cell.repaintData()
					}).Label(lang.F("%s颜色", name)).Tooltip(lang.T("颜色"))
					if itemKey == "polylines" && a.scriptHasPolylineFill(ind) {
						a.well("ind-"+id+"-obj-polylines-fill-color", func() (mygostyle.Color, hexColor) {
							return a.drawObjectColor(ind, "polylines-fill", t.TextMuted)
						}, func(h hexColor) {
							ind.setDrawColor("polylines-fill", h)
							a.cell.repaintData()
						}).Label(lang.F("%s填充颜色", name)).Tooltip(lang.T("填充颜色"))
					}
				})
			}
		}
	}
	if shown+shapes+objects == 0 {
		indicatorNote(t, "此指标没有可调样式。")
	}
	section(t, "输出值")
	row("精确度", func() {
		cur := ""
		if ind.Precision > 0 {
			cur = strconv.Itoa(ind.Precision - 1)
		}
		a.dropdown("ind-"+id+"-precision", precisionOpts, cur, func(v string) {
			if v == "" {
				ind.Precision = 0
				return
			}
			n, _ := strconv.Atoi(v)
			ind.Precision = n + 1
		}).Style(mygostyle.Width(170), mygostyle.MinWidth(170)).Label(lang.T("精确度"))
	})
	ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(40), mygostyle.Align(mygostyle.Center)).Children(func() {
		labels := ui.NewSignal(!ind.NoLabels)
		ui.Checkbox(labels, lang.T("价格坐标上的标签")).OnChange(func() {
			ind.NoLabels = !labels.Peek()
			a.cell.repaintData()
		}).Key("ind-" + id + "-labels")
	})
	ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(40), mygostyle.Align(mygostyle.Center)).Children(func() {
		vals := ui.NewSignal(!ind.NoStatusValues)
		ui.Checkbox(vals, lang.T("状态行中的值")).OnChange(func() {
			ind.NoStatusValues = !vals.Peek()
			a.refreshIndicator()
		}).Key("ind-" + id + "-status-values")
	})
	if len(kind.params) > 0 {
		section(t, "输入值")
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(40), mygostyle.Align(mygostyle.Center)).Children(func() {
			inputs := ui.NewSignal(!ind.NoStatusInputs)
			ui.Checkbox(inputs, lang.T("状态行中的输入")).OnChange(func() {
				ind.NoStatusInputs = !inputs.Peek()
				a.refreshIndicator()
			}).Key("ind-" + id + "-status-inputs")
		})
	}
	if (!kind.pane || sc != nil && sc.ForceOverlay) && kind.key != "vpvr" {
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(40), mygostyle.Align(mygostyle.Center)).Children(func() {
			scaled := ui.NewSignal(!ind.NoScale)
			ui.Checkbox(scaled, lang.T("参与价格轴自动缩放")).OnChange(func() { ind.NoScale = !scaled.Peek(); a.cell.repaintData() }).Key("ind-" + id + "-scale")
		})
	}
}

// drawObjectColor is a script drawing object layer's color: the one set for
// it, else a color from the objects the script drew, else fallback.
func (a *application) drawObjectColor(ind *indicator, key string, fallback mygostyle.Color) (mygostyle.Color, hexColor) {
	if h, ok := ind.drawColor(key); ok {
		return mygostyle.Color(h), h
	}
	if c, ok := a.scriptDrawColor(ind, key); ok {
		return c, hexColor{}
	}
	return fallback, hexColor{}
}

func (a *application) scriptDrawColor(ind *indicator, key string) (mygostyle.Color, bool) {
	k, ok := kindOf(ind.Kind)
	if !ok || k.script == nil {
		return mygostyle.Color{}, false
	}
	s := a.seriesFor(ind)
	if s == nil || s.vm == nil || s.vm.Err != nil {
		return mygostyle.Color{}, false
	}
	return drawingObjectColor(s.drawingObjects(), s.vm, key)
}

// scriptHasPolylineFill is whether the script drew a polyline with a visible
// fill, so that the style tab offers a color well for it.
func (a *application) scriptHasPolylineFill(ind *indicator) bool {
	k, ok := kindOf(ind.Kind)
	if !ok || k.script == nil {
		return false
	}
	s := a.seriesFor(ind)
	if s == nil || s.vm == nil || s.vm.Err != nil {
		return false
	}
	for _, pl := range s.drawingObjects().polylines {
		if _, ok := toColor(pl.FillColor); ok {
			return true
		}
	}
	return false
}

// drawingObjectColor picks a representative color of a script's drawing
// object layer for its color well.
func drawingObjectColor(objs *pineDrawObjects, vm *pine.Machine, key string) (mygostyle.Color, bool) {
	first := func(vals ...float64) (mygostyle.Color, bool) {
		for _, v := range vals {
			if c, ok := toColor(v); ok && c.A > 0 {
				return c, true
			}
		}
		return mygostyle.Color{}, false
	}
	if rest, ok := strings.CutPrefix(key, "hline:"); ok {
		j, _ := strconv.Atoi(rest)
		if j >= 0 && j < len(vm.HlineColor) {
			return first(vm.HlineColor[j])
		}
		return mygostyle.Color{}, false
	}
	if rest, ok := strings.CutPrefix(key, "fill:"); ok {
		j, _ := strconv.Atoi(rest)
		if j >= 0 && j < len(vm.FillColors) {
			if c, ok := first(vm.FillColors[j]...); ok {
				return c, true
			}
		}
		if j >= 0 && j < len(vm.FillTopCol) {
			if c, ok := first(vm.FillTopCol[j]...); ok {
				return c, true
			}
		}
		if j >= 0 && j < len(vm.FillBotCol) {
			return first(vm.FillBotCol[j]...)
		}
		return mygostyle.Color{}, false
	}
	if rest, ok := strings.CutPrefix(key, "bg:"); ok {
		j, _ := strconv.Atoi(rest)
		if j >= 0 && j < len(vm.BgColors) {
			return first(vm.BgColors[j]...)
		}
		return mygostyle.Color{}, false
	}
	if rest, ok := strings.CutPrefix(key, "barcolor:"); ok {
		j, _ := strconv.Atoi(rest)
		if j >= 0 && j < len(vm.BarColors) {
			return first(vm.BarColors[j]...)
		}
		return mygostyle.Color{}, false
	}
	switch key {
	case "boxes":
		for _, b := range objs.boxes {
			if c, ok := first(b.Bg, b.Border); ok {
				return c, true
			}
		}
	case "labels":
		for _, lb := range objs.labels {
			if c, ok := first(lb.Color); ok {
				return c, true
			}
			if c, ok := first(lb.TextColor); ok {
				return c, true
			}
		}
	case "lines":
		for _, l := range objs.lines {
			if c, ok := first(l.Color); ok {
				return c, true
			}
		}
	case "tables":
		for _, t := range objs.tables {
			if c, ok := first(t.Bg); ok {
				return c, true
			}
			for _, cell := range t.Cells {
				if c, ok := first(cell.Bg); ok {
					return c, true
				}
			}
			if c, ok := first(t.Frame, t.Border); ok {
				return c, true
			}
		}
	case "polylines":
		for _, pl := range objs.polylines {
			if c, ok := first(pl.LineColor, pl.FillColor); ok {
				return c, true
			}
		}
	case "polylines-fill":
		for _, pl := range objs.polylines {
			if c, ok := first(pl.FillColor); ok {
				return c, true
			}
		}
	case "linefills":
		for _, f := range objs.fills {
			if c, ok := first(f.Color); ok {
				return c, true
			}
		}
	}
	return mygostyle.Color{}, false
}

// indicatorVisibilityPage is 可见范围: the bar sizes the kind shows on, as
// TradingView's.
func (a *application) indicatorVisibilityPage(t *ui.Theme, kind *indKind, ind *indicator, id string) {
	ui.Text(lang.T("在这些周期上显示：")).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600), mygostyle.Padding(8, 0, 10, 0))
	ivs := a.allIntervals()
	const cols = 3
	for start := 0; start < len(ivs); start += cols {
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(34), mygostyle.Gap(12), mygostyle.Align(mygostyle.Center)).Children(func() {
			for j := range cols {
				if start+j >= len(ivs) {
					ui.Box().Style(mygostyle.Grow(1))
					continue
				}
				iv := ivs[start+j]
				onValue := ui.NewSignal(!ind.hiddenOnInterval(iv.key))
				ui.Box().Style(mygostyle.Grow(1), mygostyle.MinWidth(0)).Children(func() {
					ui.Checkbox(onValue, iv.name()).OnChange(func() {
						if onValue.Peek() {
							ind.HideOn = slices.DeleteFunc(ind.HideOn, func(s string) bool { return s == iv.key })
						} else if !ind.hiddenOnInterval(iv.key) {
							ind.HideOn = append(ind.HideOn, iv.key)
						}
						if len(ind.HideOn) == 0 {
							ind.HideOn = nil
						}
						a.cell.repaintData()
						if a.cell.legendRevision != nil {
							a.cell.legendRevision.Set(a.cell.legendRevision.Peek() + 1)
						}
					}).Key("ind-visible-" + id + "-" + iv.key).Label(lang.F("%s %s 显示", kind.short, iv.name()))
				})
			}
		})
	}
	ui.Text(lang.T("在没勾的周期上看不到它，也点不到它。")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.Padding(10, 0, 0, 0))
}

// precisionOpts are an output's decimals, or its kind's own preset.
var precisionOpts = []option{
	{"", "系统预设"}, {"0", "0"}, {"1", "1"}, {"2", "2"}, {"3", "3"},
	{"4", "4"}, {"5", "5"}, {"6", "6"}, {"7", "7"}, {"8", "8"},
}

// shapeLocations are where a plotshape or plotchar sits, as TradingView's.
var shapeLocations = []option{
	{strconv.Itoa(pine.LocAboveBar + 1), "Bar上方"},
	{strconv.Itoa(pine.LocBelowBar + 1), "Bar下方"},
	{strconv.Itoa(pine.LocTop + 1), "列上"},
	{strconv.Itoa(pine.LocBottom + 1), "列下"},
	{strconv.Itoa(pine.LocAbsolute + 1), "绝对位置"},
}

// strokedStyles are the plot styles of a script's drawn as a line.
var strokedStyles = []int{pine.StyleLine, pine.StyleLineBr, pine.StyleStep, pine.StyleStepBr, pine.StyleArea, pine.StyleAreaBr}

// widthButtons are buttons for line widths 1 to 4, each drawing its width;
// set takes the one clicked.
func widthButtons(t *ui.Theme, k palette, key string, cur float64, set func(float64)) {
	for _, w := range []float64{1, 2, 3, 4} {
		b := ui.ButtonBase().Key(fmt.Sprintf("%s-%g", key, w)).Style(mygostyle.Width(28), mygostyle.Height(28), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(4), mygostyle.Cursor(mygostyle.CursorPointer)).
			Label(lang.F("线宽 %g", w)).Tooltip(lang.F("线宽 %g", w))
		switch {
		case cur == w:
			b.Style(mygostyle.Background(k.chosen))
		default:
			b.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
		}
		b.Children(func() {
			ui.Box().Style(mygostyle.Width(14), mygostyle.Height(float32(w)), mygostyle.Background(t.Text))
		})
		b.OnClick(func() {
			if cur != w {
				set(w)
			}
		})
	}
}

var editIcon = svg("<path d='M10.5 3 13 5.5 6 12.5H3.5V10z'/><path d='M9 4.5 11.5 7'/>")

// tipIcon marks a parameter whose description shows on hover, as TradingView's.
var tipIcon = svg("<circle cx='8' cy='8' r='6.2'/><path d='M8 4.6v4.2'/><circle cx='8' cy='11.4' r='.6' fill='currentColor' stroke='none'/>")

// paramRow sets parameter j of ind as its kind has it: a number, a check
// box, a choice or a color.
// paramLines are the places of params as the settings lay them out: a line
// each, or those of one inline in a group on one, as TradingView's; the
// text inputs not set left out.
func paramLines(params []paramDef) [][]int {
	var lines [][]int
	for j, pd := range params {
		if pd.kind == paramFixed {
			continue
		}
		if n := len(lines); n > 0 && pd.inline != "" {
			if prev := params[lines[n-1][0]]; prev.inline == pd.inline && prev.group == pd.group {
				lines[n-1] = append(lines[n-1], j)
				continue
			}
		}
		lines = append(lines, []int{j})
	}
	return lines
}

// paramRow is a line of the settings' inputs: the first one's name, then
// the controls, each but the first after its own name.
func (a *application) paramRow(kind *indKind, ind *indicator, id string, line []int) {
	first := kind.params[line[0]]
	if len(line) == 1 && first.kind == paramBool {
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(40), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
			a.paramControl(kind, ind, id, line[0], true)
			paramTip(first)
		})
		return
	}
	name := first.name
	if first.kind == paramBool { // its box carries its name
		name = ""
	}
	if len(line) == 1 {
		row(name, func() {
			a.paramControl(kind, ind, id, line[0], true)
			paramTip(first)
		})
		return
	}
	// A line too long for the dialog wraps, each name with its control.
	ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(40), mygostyle.Gap(12), mygostyle.Align(mygostyle.Start)).Children(func() {
		ui.Row().Style(mygostyle.Width(150), mygostyle.Height(40), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center)).Children(func() {
			ui.Text(lang.T(name)).Style(mygostyle.FontSize(13))
		})
		ui.Row().Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Wrap(true), mygostyle.GapX(12), mygostyle.GapY(6), mygostyle.Padding(6, 0), mygostyle.Align(mygostyle.Center)).Children(func() {
			for n, j := range line {
				ui.Row().Style(mygostyle.NoShrink(true), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
					if pd := kind.params[j]; n > 0 && pd.name != "" && pd.kind != paramBool {
						ui.Text(lang.T(pd.name)).Style(mygostyle.FontSize(13), mygostyle.NoShrink(true), mygostyle.SingleLine(true))
					}
					a.paramControl(kind, ind, id, j, false)
					paramTip(kind.params[j])
				})
			}
		})
	})
}

// paramTip is the icon after pd's control that shows its tooltip on hover.
func paramTip(pd paramDef) {
	if pd.tip == "" {
		return
	}
	label := lang.T("说明")
	if pd.name != "" {
		label = lang.F("%s 说明", lang.T(pd.name))
	}
	ui.Icon(tipIcon).Style(mygostyle.Width(14), mygostyle.Height(14), mygostyle.NoShrink(true), mygostyle.TextColor(mygostyle.Palette.TextMuted)).Label(label).Tooltip(lang.T(pd.tip))
}

// paramControl is input j's control, full width when alone on its line.
func (a *application) paramControl(kind *indKind, ind *indicator, id string, j int, alone bool) {
	pd := kind.params[j]
	key := "ind-param-" + id + "-" + strconv.Itoa(j)
	name := lang.T(pd.name)
	label := kind.short + " " + name
	if name == "" { // untitled beside another on its line: read out by its place
		label = kind.short + " " + lang.F("参数 %d", j+1)
	}
	wide, narrow := float32(220), float32(170)
	if !alone {
		wide, narrow = 120, 90
	}
	switch pd.kind {
	case paramBool:
		on := ind.Params[j] != 0

		onValue := ui.NewSignal(on)
		ui.Checkbox(onValue, name).OnChange(func() { ind.Params[j] = map[bool]float64{true: 1, false: 0}[onValue.Peek()]; a.cell.repaintData() }).Key(key).Label(label)
	case paramChoice:
		a.dropdown(key, pd.opts, strconv.Itoa(int(ind.Params[j])), func(v string) {
			ind.Params[j], _ = strconv.ParseFloat(v, 64)
		}).Style(mygostyle.Width(wide), mygostyle.MinWidth(narrow)).Label(label)
	case paramNumChoice:
		a.dropdown(key, pd.opts, strconv.FormatFloat(ind.Params[j], 'f', -1, 64), func(v string) {
			ind.Params[j], _ = strconv.ParseFloat(v, 64)
		}).Style(mygostyle.Width(narrow), mygostyle.MinWidth(narrow)).Label(label)
	case paramColor:
		a.well(key, func() (mygostyle.Color, hexColor) { col, _ := toColor(ind.Params[j]); return col, hexColor(col) }, func(h hexColor) {
			ind.Params[j] = pine.Pack(h.R, h.G, h.B, h.A)
		}).Label(label)
	default:
		paramsValue := ui.NewSignal(ind.Params[j])
		ui.NumberInput(paramsValue, pd.lo, pd.hi, pd.step).OnChange(func() { ind.Params[j] = paramsValue.Peek(); a.cell.repaintData() }).Key(key).Style(mygostyle.Width(narrow), mygostyle.NoShrink(true)).Label(label)
	}
}

// customButtons, under the search, make a script of the user's, take one
// from the clipboard, and open the folder they are in.
func (a *application) customButtons(t *ui.Theme, k palette) {
	ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Padding(2, 0, 8, 12), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
		ui.Row().Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Gap(8), mygostyle.Align(mygostyle.Baseline)).Children(func() {
			ui.Text(lang.T("我的脚本")).Style(mygostyle.FontSize(15), mygostyle.FontWeight(600), mygostyle.SingleLine(true), mygostyle.NoShrink(true))
			ui.Text("Pine Script").Style(mygostyle.FontSize(13), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
		})
		ui.Button(lang.T("从剪贴板导入")).OnClick(func() {
			a.importClipboard()
		})
		ui.Button(lang.T("打开文件夹")).OnClick(func() {
			if dir := a.indicatorsDir(); dir != "" {
				os.MkdirAll(dir, 0o755)
				writeReadme(dir)
				openPath(dir)
			}
		})
		ui.PrimaryButton(lang.T("新建")).Label(lang.T("新建指标")).OnClick(func() {
			a.openEditor("", newScript())
		})
	})
}

var openPath = func(path string) { mygo.Shell.OpenPath(path) }

// newScript is what a new indicator starts as, in the language shown.
func newScript() string {
	if lang.English() {
		return newScriptEn
	}
	return newScriptZh
}

const newScriptEn = `//@version=6
indicator("My indicator", overlay = true)
length = input.int(20, "Length", minval = 1)
src = input.source(close, "Source")
plot(ta.sma(src, length), "MA", color = color.orange, linewidth = 2)
`

const newScriptZh = `//@version=6
indicator("我的指标", overlay = true)
length = input.int(20, "周期", minval = 1)
src = input.source(close, "源")
plot(ta.sma(src, length), "均线", color = color.orange, linewidth = 2)
`

// onHandleDrag delivers distances in window coordinates so moving the handle itself does not change the delta.
func onHandleDrag(el ui.Element, move func(dx, dy float32), end, doubleClick func()) {
	var last ui.Point
	var pressed bool
	el.OnPointer(func(ev ui.PointerEvent) {
		if ev.Button != 0 {
			return
		}
		switch ev.Kind {
		case ui.PointerPress:
			pressed = true
			last = ev.Window
			if ev.Clicks == 2 && doubleClick != nil {
				doubleClick()
			}
		case ui.PointerMove:
			if pressed {
				move(ev.Window.X-last.X, ev.Window.Y-last.Y)
				last = ev.Window
			}
		case ui.PointerRelease, ui.PointerCancel:
			if pressed && end != nil {
				end()
			}
			pressed = false
		}
	})
}
