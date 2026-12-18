package main

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

const (
	titleBarHeight = 44 // the toolbar's, under the tabs
	topChrome      = tabBarHeight + titleBarHeight + panelGap
	panelGap       = 4 // the strip's grey between the toolbar and the panels, and between two of them
	panelRound     = 8
	watchW         = 380 // the watchlist's column on the right, as it starts
	watchMinW      = 280 // and as narrow and wide as it drags
	watchMaxW      = 640
	chartMinW      = 360 // the charts beside it at the narrowest
	detailMinH     = 120 // the market's detail under the watchlist, as low and high as it drags
	detailMaxH     = 320
	watchMinH      = 120 // its band under the charts at the lowest
	watchCellW     = 300 // a market's row in the band at the narrowest
	watchFoldW     = 14  // the strip a folded column leaves, and the button on its edge
	chartMinH      = 200 // the charts over the band at the lowest
	notch          = 99  // DIPs a wheel notch scrolls on Windows: 3 lines of 33
	zoomPerNotch   = 1.12
	axisDrag       = 150 // DIPs dragged down the price axis to widen the prices e times
)

// The watchlist's columns of numbers.
const priceColW, amountColW, pctColW = 84, 72, 56
const watchRemovePad = 22

// panel is one of the panels under the toolbar: rounded at its top on the
// strip's grey, what it draws kept inside.
func panel(e ui.Element, k palette) ui.Element {
	return e.Style(mygostyle.Background(k.bg), mygostyle.Radius(panelRound, panelRound, 0, 0))
}

// quoteRowH is a market's row, in the watchlist and in the search.
const quoteRowH = 44

func svg(body string) *ui.SVG {
	s := stroked(body, "1.4")
	svgBodies[s] = body
	return s
}

func stroked(body, width string) *ui.SVG {
	return ui.MustParseSVG([]byte("<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 16 16' fill='none' stroke='currentColor' stroke-width='" + width + "' stroke-linecap='round' stroke-linejoin='round'>" + body + "</svg>"))
}

// svgBodies are what each icon was drawn from, for fine.
var (
	svgBodies = map[*ui.SVG]string{}
	fineIcons = map[*ui.SVG]*ui.SVG{}
)

// fine is icon with a finer stroke, for drawing it large as the tools'
// column does: at 24 points the usual one reads heavy.
func fine(icon *ui.SVG) *ui.SVG {
	if f, ok := fineIcons[icon]; ok {
		return f
	}
	body, ok := svgBodies[icon]
	if !ok {
		return icon
	}
	f := stroked(body, "1")
	fineIcons[icon] = f
	return f
}

var (
	candleIcon = svg("<path d='M5 1.5v13M11 3v10'/><rect x='3' y='4.5' width='4' height='6.5' rx='.6' fill='currentColor'/><rect x='9' y='6' width='4' height='4.5' rx='.6'/>")
	searchIcon = svg("<circle cx='7' cy='7' r='4.5'/><path d='m10.5 10.5 3.5 3.5'/>")
	clearIcon  = svg("<path d='m4 4 8 8M12 4l-8 8'/>")
	powerIcon  = svg("<path d='M8 1.5v6'/><path d='M4.6 4.6a5 5 0 1 0 6.8 0'/>")
	latestIcon = svg("<path d='m4 4 4 4-4 4M9 4l4 4-4 4'/>")

	// The chart's bottom controls: a bar less, a bar more, either way through
	// the bars, and back to the newest.
	minusIcon       = svg("<path d='M3.5 8h9'/>")
	scrollLeftIcon  = svg("<path d='M9.5 3 4.5 8l5 5'/>")
	scrollRightIcon = svg("<path d='m6.5 3 5 5-5 5'/>")
	resetIcon       = svg("<path d='M13 8A5.6 5.6 0 1 1 11.3 3.8'/><path d='M13.6 1 13 5.2 8.9 3.9z' fill='currentColor' stroke='none'/>")
)

// modelValue projects a backend field onto a retained UI signal. Only changes to that projection notify its readers.
func modelValue[T comparable](a *application, read func() T) *ui.Signal[T] {
	value := ui.NewSignal(read())
	if a.uiReaders == nil {
		a.uiReaders = make(map[any]func())
	}
	a.uiReaders[value] = func() { value.Set(read()) }
	ui.OnCleanup(func() { delete(a.uiReaders, value) })
	return value
}

// publishUI hands the window what changed. Its readers mean the chart shown,
// so they read on it even when a synced chart or another tab's published.
func (a *application) publishUI() {
	if a.trading.Open {
		a.syncTradingIdentity()
		a.autoRefreshTradeTab(a.trading.Tab)
	}
	a.on(a.activeCell(), func() {
		for _, publish := range a.uiReaders {
			publish()
		}
		for field, signal := range a.popupSignals {
			signal.Set(*field)
		}
	})
}

func (a *application) render() {
	c := ui.Current()
	a.chartContext = c
	styleSignal := modelValue(a, func() style { return a.set.Chart })
	a.foldSignal = ui.NewSignal(a.bar.fold)
	a.legendLayout = ui.NewSignal(0)
	watchCol := modelValue(a, a.watchWidth) // the watchlist's column, as wide as the window lets it be
	ui.Watch(func() float32 { return c.Size().Get().Width }, func(w, _ float32) { a.winW = w; watchCol.Set(a.watchWidth()) })
	ui.Watch(func() float32 { return float32(styleSignal.Get().Zoom) }, func(_, _ float32) { c.SetZoom(float32(a.uiZoom())) })
	makePalette := func(dark bool) palette {
		st := styleSignal.Get()
		k := paletteFor(dark)
		k.up, k.down = st.Up.or(k.up), st.Down.or(k.down)
		return k.withInk(&st, st.Background.or(k.bg))
	}
	ui.Watch(func() [2]palette { return [2]palette{makePalette(false), makePalette(true)} }, func(k, _ [2]palette) {
		l, d := ui.LightTheme(), ui.DarkTheme()
		k[0].apply(l)
		k[1].apply(d)
		c.SetThemes(l, d)
	})
	themeState := ui.NewMemo(c.Theme)
	paletteState := ui.NewMemo(func() palette { return makePalette(themeState.Get().Dark) })
	a.cell = a.activeCell()
	a.syncBooks()
	replayKeys := modelValue(a, func() [3]bool { return [3]bool{a.replay.active, a.replay.picking, a.modalOpen() || a.typing()} })
	ui.DynamicOn(replayKeys.Get, func([3]bool) { a.replayShortcuts() })
	drawingKeys := modelValue(a, func() [8]bool {
		return [8]bool{a.modalOpen() || a.typing(), a.sel != 0, a.tool != "" || a.creating != nil || a.ruler.state != rulerOff, a.creating != nil && a.creating.Kind == "path", len(a.undo) > 0, len(a.redo) > 0, a.clip != nil && a.clipSym == a.symbol, a.replay.picking}
	})
	ui.DynamicOn(drawingKeys.Get, func([8]bool) { a.drawingShortcuts() })
	a.zoomShortcuts()
	a.navShortcuts()
	english := modelValue(a, lang.English)
	region := func(build func(*ui.Theme, palette)) {
		type appearance struct {
			t       *ui.Theme
			k       palette
			english bool
		}
		ui.DynamicOn(func() appearance { return appearance{c.Theme(), paletteState.Get(), english.Get()} }, func(theme appearance) { a.pal = theme.k; build(theme.t, theme.k) })
	}
	type panels struct {
		tools, book, gex, fold bool
		watch                  string
	}
	panelState := modelValue(a, func() panels {
		return panels{a.set.DrawTools, a.set.OrderBook, a.set.GEX, a.set.Chart.WatchFolded, a.set.Chart.Watchlist}
	})
	type layoutSelection struct {
		tab, zoom int
		layout    string
	}
	layoutState := modelValue(a, func() layoutSelection {
		return layoutSelection{a.set.Tab, a.maxed, a.set.Layout}
	})
	symbol := modelValue(a, func() [2]string { cl := a.activeCell(); return [2]string{cl.symbol, cl.interval} })
	tabCount := modelValue(a, func() int { return len(a.tabs) })
	ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill), mygostyle.Background(func() mygostyle.Color { return paletteState.Get().bg })).Children(func() {
		region(func(t *ui.Theme, k palette) {
			type strip struct {
				count, tab int
				market     string
				bar        ui.TitleBar
			}
			ui.DynamicOn(func() strip { return strip{tabCount.Get(), layoutState.Get().tab, symbol.Get()[0], c.TitleBar().Get()} }, func(state strip) { a.tabBar(t, k, state.bar) })
		})
		region(func(t *ui.Theme, k palette) {
			type toolbarSelection struct {
				symbol [2]string
				fold   int
			}
			ui.DynamicOn(func() toolbarSelection {
				return toolbarSelection{symbol.Get(), a.foldSignal.Get()}
			}, func(_ toolbarSelection) {
				a.toolbar(t, k)
			})
		})
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Grow(1), mygostyle.MinHeight(0), mygostyle.Background(func() mygostyle.Color { return paletteState.Get().strip }), mygostyle.Gap(panelGap), mygostyle.Padding(panelGap, 0, 0, 0)).Children(func() {
			ui.Show(func() bool { return panelState.Get().tools }, func() { region(a.toolsColumn) })
			ui.Column().Style(mygostyle.Grow(1), mygostyle.Height(mygostyle.Fill), mygostyle.MinWidth(0), mygostyle.Background(func() mygostyle.Color { return paletteState.Get().bg }), mygostyle.Radius(panelRound, panelRound, 0, 0)).Children(func() {
				region(func(t *ui.Theme, k palette) {
					ui.DynamicOn(layoutState.Get, func(_ layoutSelection) {
						a.chartArea(t, k)
					})
				})
				a.syncLiqs()
				a.strategySignalHook()
				ui.DynamicOn(func() bool { return panelState.Get().tools }, func(bool) { region(a.bottomBar) })
				ui.Show(func() bool { return panelState.Get().watch == "bottom" }, func() {
					ui.DynamicOn(func() bool { return panelState.Get().fold }, func(bool) { region(a.watchBandView) })
				})
			})
			ui.Show(func() bool { return panelState.Get().book }, func() { region(a.orderBookPanel) })
			ui.Show(func() bool { return panelState.Get().gex }, func() { region(a.gexPanel) })
			ui.Show(func() bool { return panelState.Get().watch == "" }, func() {
				ui.DynamicOn(func() bool { return panelState.Get().fold }, func(bool) {
					region(func(t *ui.Theme, k palette) { a.watchlist(t, k, watchCol) })
				})
			})
		})
		a.refreshQuoteContext()
		var cancelRefresh func()
		var refresh func()
		refresh = func() { a.refreshQuoteContext(); cancelRefresh = c.After(time.Minute, refresh) }
		cancelRefresh = c.After(time.Minute, refresh)
		ui.OnCleanup(func() { cancelRefresh() })
		dialogs := []struct {
			open  func() bool
			build func(*ui.Theme, palette)
		}{
			{func() bool { return a.symSearch }, a.symbolSearch},
			{func() bool { return a.ivq.open }, a.intervalQuick},
			{func() bool { return a.alertsOpen }, a.alertsDialog},
			{func() bool { return a.gotoOpen }, a.gotoDialog},
			{func() bool { return a.dialog }, a.settingsDialog},
			{func() bool { return a.indList }, a.indicatorsDialog},
			{func() bool { return a.indDialog }, a.indicatorDialog},
			{func() bool { return a.drawDialog }, a.drawingDialog},
			{func() bool { return a.treeOpen }, a.treeDialog},
			{func() bool { return a.ed != nil }, a.editorDialog},
			{func() bool { return a.intra != nil }, a.intradayDialog},
			{func() bool { return a.replay.sim.ReportOpen || a.set.Paper.Acct.ReportOpen }, a.paperReportDialog},
			{func() bool { return a.stratOpen }, a.strategyDialog},
			{func() bool { return a.autoTrade.Dialog }, a.autoDialog},
			{func() bool { return a.scr.Open }, a.screenerDialog},
			{func() bool { return a.mkt.Open }, a.marketMapDialog},
			{func() bool { return a.notesOpen }, a.notesDialog},
			{func() bool { return a.trading.Open }, a.tradingDialog},
			{func() bool { return a.realTrade.Pending != nil || a.realTrade.Editing != nil || a.realTrade.ReportOpen }, a.realTradingDialog},
		}
		for _, dialog := range dialogs {
			open := modelValue(a, dialog.open)
			ui.DynamicOn(func() [2]bool { return [2]bool{themeState.Get().Dark, english.Get()} }, func([2]bool) {
				ui.DynamicOn(open.Get, func(bool) { dialog.build(themeState.Peek(), paletteState.Peek()) })
			})
		}
	})
}

// The top bar's folds, each taking more off it so that it fits with
// dragRoom left empty: the words of 指标, 警报 and 回放, then the stream's
// state but its dot, the drawings' undo and redo, and a future's ETH and
// RTH but the one chosen; last the row of starred bar sizes: what the user
// asked to have there goes after the rest.
const (
	foldWords = 1 + iota
	foldMore
	foldStarred
)

// barFit is how far the top bar folds, from the widths its buttons took in
// the frames before: need[f] is what they took folded f, 0 till seen.
type barFit struct {
	fold, shown int
	need        [foldStarred + 1]float32
}

// fit folds the bar as far as it needs to in room, and no further.
func (b *barFit) fit(room float32) {
	for b.fold < foldStarred && b.need[b.fold] > 0 && b.need[b.fold]+dragRoom > room {
		b.fold++
	}
	for b.fold > 0 && b.need[b.fold-1]+dragRoom <= room {
		b.fold--
	}
}

// toolbar sits under the tabs, the title bar: the market, the bar sizes and
// the stream's state.
func (a *application) toolbar(t *ui.Theme, k palette) {
	c := ui.Current()
	a.bar.fit(a.winW)
	var left, right ui.Element
	ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(titleBarHeight), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Background(k.bg)).Children(func() {
		// No name or logo: the room goes to the market.
		left = ui.Row().Key("bar-left").Style(mygostyle.Height(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center))
		left.Children(func() { a.toolbarLeft(t, k) })
		// The room to drag the window by: fit keeps dragRoom of it.
		ui.Box().Style(mygostyle.Grow(1), mygostyle.Height(mygostyle.Fill)).DragWindow()
		right = ui.Row().Key("bar-right").Style(mygostyle.Height(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center))
		right.Children(func() {
			ui.DynamicOn(modelValue(a, func() updateStage { return a.upd.stage }).Get, func(updateStage) { a.updateBadge(t, k) })
			a.snapshotButton(t, k)
			ui.DynamicOn(modelValue(a, func() string { return a.set.Chart.Watchlist }).Get, func(string) { a.watchButton(t, k) })
			a.gearButton(t, k)
			type streamStatus struct {
				state  int
				replay bool
				err    string
			}
			ui.DynamicOn(modelValue(a, func() streamStatus {
				return streamStatus{a.stream, a.replay.active, a.err}
			}).Get, func(streamStatus) {
				a.status(t, k)
			})
		})
	})
	fold := a.bar.fold
	ui.Watch(func() [3]float32 {
		return [3]float32{c.Size().Get().Width, left.Size().Get().Width, right.Size().Get().Width}
	}, func(s, _ [3]float32) {
		if s[1] <= 0 || s[2] <= 0 {
			return
		}
		a.bar.need[fold] = s[1] + s[2]
		a.bar.fit(s[0])
		a.bar.shown = a.bar.fold
		a.foldSignal.Set(a.bar.fold)
	})
}

// toolbarLeft is the top bar from the market to the undo and redo.
func (a *application) toolbarLeft(t *ui.Theme, k palette) {
	a.headline(t, k)
	divider(k)
	a.intervalBar(t, k)
	divider(k)
	ui.DynamicOn(modelValue(a, func() string { return a.set.Chart.Type }).Get, func(string) { a.chartTypeButton(t, k) })
	divider(k)
	if hasSessions(a.symbol) { // ETH or RTH
		ui.DynamicOn(modelValue(a, func() bool {
			if market.IsUSStock(a.symbol) {
				return !a.set.StocksETH
			}
			return a.set.FuturesRTH
		}).Get, func(bool) { a.sessionButtons(t, k) })
		divider(k)
	} else if in, _ := market.InstrumentOf(a.symbol); market.IsEastmoney(a.symbol) && !in.Index { // 前复权 or 不复权
		ui.DynamicOn(modelValue(a, func() bool { return a.set.Unadjusted }).Get, func(bool) { a.adjustButtons(t, k) })
		divider(k)
	}
	a.indicatorsButton(t, k)
	a.alertsButton(t, k)
	ui.DynamicOn(modelValue(a, func() [3]bool { return [3]bool{a.replay.active, a.replay.picking, len(a.live()) >= 2} }).Get, func([3]bool) { a.replayButton(t, k) })
	a.toolsButton(t, k)
	a.layoutButton(t, k)
	if a.bar.fold < foldMore {
		ui.DynamicOn(modelValue(a, func() [2]bool { return [2]bool{len(a.undo) > 0, len(a.redo) > 0} }).Get, func([2]bool) { a.undoButtons(t, k) })
	}
	ui.DynamicOn(modelValue(a, func() string { return fmt.Sprint(a.set.FavTop, a.favOn(), a.set.FavTools) }).Get, func(string) { a.favTopBar(t, k) })
}

// dragRoom is the least of the top bar left empty to drag the window by.
const dragRoom = 80

func divider(k palette) {
	ui.Box().Style(mygostyle.Width(1), mygostyle.Height(20), mygostyle.NoShrink(true), mygostyle.Background(k.line))
}

// uiZoom is how much the window's content is zoomed, 1 for none.
func (a *application) uiZoom() float64 { return cmp.Or(a.set.Chart.Zoom, 1) }

// zoom zooms the window a step in, for dir 1, out for -1, or back to its
// size for 0, as ⌘= ⌘- and ⌘0 do in a browser.
func (a *application) zoom(dir int) {
	for _, c := range a.allCells() { // their glides' points are in the DIPs of the zoom before
		c.glide = glide{}
	}
	a.set.Chart.Zoom = zoomed(a.set.Chart.Zoom, dir)
	a.save()
}

// zoomShortcuts are the zoom's keys. On macOS the menu's 放大, 缩小 and 实际大小
// take them first; on Windows, with no menu, these do.
func (a *application) zoomShortcuts() {
	for _, s := range []struct {
		mods ui.Modifiers
		key  ui.Key
		dir  int
	}{{ui.Cmd, ui.KeyEqual, 1}, {ui.Cmd | ui.Shift, ui.KeyEqual, 1}, {ui.Cmd, ui.KeyMinus, -1}, {ui.Cmd, ui.Key0, 0}} {
		ui.Shortcut(s.mods, s.key, func() { a.zoom(s.dir) })
	}
}

// lastPrice is the chart's market's last price, the price its move counts
// from (the day's open or the last close) and the move as a fraction, as
// the top bar and the market's detail show them: the market's now, in a
// replay too.
func (a *application) lastPrice() (last, from, chg float64, ok, moved bool) {
	q, hasQ := a.quotes[a.symbol]
	last, ok = q.Last, hasQ
	if bars := a.live(); len(bars) > 0 && (!hasQ || a.fresherThanQuote(bars[len(bars)-1])) {
		last, ok = bars[len(bars)-1].C, true
	}
	chg, moved = a.change(a.symbol, q)
	return last, q.Last / (1 + chg), chg, ok, moved && hasQ
}

// fresherThanQuote is whether b, the chart's newest bar, is closer to the
// moment than the market's quote: in the regular hours only, not once they
// are over. A CME future's regular hours stop at 16:15; a US stock's last
// hour leaves out the closing auction (AVGO's 15:30 hour closed at 316.91,
// its day at 317.18), and its pre-market's and after-hours' bars are not
// its regular price.
func (a *application) fresherThanQuote(b market.Bar) bool {
	if a.rth() {
		return false
	}
	if !market.IsUSStock(a.symbol) {
		return true
	}
	if _, ext := a.extQuote(a.symbol); ext {
		return false
	}
	return a.intervalMs() >= 86_400_000 || market.USSession(b.T) == market.SessionRegular
}

// headline is the market's code on the top bar: a click
// opens the symbol search, the ⊕ beside it adds a market to compare with.
// What it is, where it trades and its last price are in the chart's legend,
// which says them once.
func (a *application) headline(t *ui.Theme, k palette) {
	base, _ := a.names(a.symbol)
	// As wide as the longest of the tabs' names, in whole pixels: going from
	// tab to tab moves nothing on the bar after it.
	nameW := float32(0)
	for _, sym := range append(a.tabSymbols(), a.symbol) {
		b, _ := a.names(sym)

		w := ui.Current().ShapeText(b, mygostyle.Of(mygostyle.FontSize(15), mygostyle.FontWeight(700)), 0).Width
		nameW = max(nameW, float32(math.Ceil(float64(w)))+1)
	}
	ui.Row().Style(mygostyle.NoShrink(true), mygostyle.Gap(6), mygostyle.Padding(0, 14, 0, 6), mygostyle.Align(mygostyle.Center)).Children(func() {
		name := ui.Row().Key("headline-symbol").Style(mygostyle.NoShrink(true), mygostyle.Height(28), mygostyle.Padding(0, 6, 0, 6), mygostyle.Gap(5), mygostyle.Radius(6), mygostyle.Align(mygostyle.Center), mygostyle.Cursor(mygostyle.CursorPointer)).Label(lang.T("切换品种")).Tooltip(lang.F("切换品种（%sK）", cmdKey))
		name.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
		name.Children(func() {
			ui.Text(base).Style(mygostyle.FontSize(15), mygostyle.FontWeight(700), mygostyle.SingleLine(true), mygostyle.NoShrink(true), mygostyle.Width(nameW))
			ui.Icon(chevronIcon).Style(mygostyle.Width(9), mygostyle.Height(9), mygostyle.NoShrink(true), mygostyle.TextColor(t.TextMuted), mygostyle.Rotate(90))
		})
		name.OnClick(func() {
			a.openSymSearch("")
		})
		plus := ui.ButtonBase().Key("headline-compare").Style(mygostyle.Width(24), mygostyle.Height(24), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(4), mygostyle.Cursor(mygostyle.CursorPointer)).Label(lang.T("对比")).Tooltip(lang.T("对比或叠加品种"))
		ink := t.TextMuted
		switch {
		case a.symSearch && a.symSearchCompare || len(a.compares) > 0:
			plus.Style(mygostyle.Background(k.chosen))
			ink = k.accent
		default:
			plus.Group().Style(mygostyle.Hover(mygostyle.Background(k.hover)))
		}
		plus.Children(func() {
			ui.Icon(compareIcon).Style(mygostyle.Width(16), mygostyle.Height(16), mygostyle.TextColor(ink), mygostyle.GroupHover(mygostyle.TextColor(t.Text)))
		})
		plus.OnClick(func() {
			a.openCompareSearch()
		})
		a.currentWatchButton(t, k)
	})
}

// sessionButtons choose a future's or a US stock's trading hours, as
// TradingView's ETH and RTH do: a future's whole electronic session or
// 9:30 to 16:15 New York time; a stock's 4:00 to 20:00 with the pre-market
// and the after-hours, or 9:30 to 16:00. Days and weeks are the same either
// way.
func (a *application) sessionButtons(t *ui.Theme, k palette) {
	daily := a.intervalMs() >= 86_400_000
	open := time.Now().In(newYork)
	open = time.Date(open.Year(), open.Month(), open.Day(), 9, 30, 0, 0, newYork)
	local := func(d time.Duration) string {
		return open.In(time.Local).Format("15:04") + "–" + open.Add(d).In(time.Local).Format("15:04")
	}
	rth := &a.set.FuturesRTH
	ethTip := lang.T("全时段：CME 电子盘整个交易时段，纽约时间 18:00 到第二天 17:00")
	rthTip := lang.F("常规时段：纽约时间 9:30–16:15（你这里 %s），和 TradingView 的 RTH 一样", local(6*time.Hour+45*time.Minute))
	stock := market.IsUSStock(a.symbol)
	stockRTH := !a.set.StocksETH
	if stock {
		rth = &stockRTH
		ethTip = lang.T("延长时段：加上纽约时间 4:00–9:30 的盘前和 16:00–20:00 的盘后，盘前盘后底色不同（雅虎没有 20:00 到 4:00 的夜盘）")
		rthTip = lang.F("常规时段：纽约时间 9:30–16:00（你这里 %s）", local(6*time.Hour+30*time.Minute))
	}
	opts := [2]pairOption{{"ETH", ethTip, false}, {"RTH", rthTip, true}}
	a.pairButtons(t, k, *rth, opts, daily, lang.T("日线和周线不分时段，两种都一样"), func() {
		if stock {
			a.set.StocksETH = !a.set.StocksETH
		} else {
			a.set.FuturesRTH = !a.set.FuturesRTH
		}
		a.save()
		a.reopen(hasSessions)
	})
}

// adjustButtons choose how an A share's or a Hong Kong stock's days, weeks
// and months are priced: adjusted for dividends and splits from the newest
// back (前复权), as Chinese apps show them, or as traded. Minutes are as
// traded either way, and an index is never adjusted.
func (a *application) adjustButtons(t *ui.Theme, k palette) {
	opts := [2]pairOption{
		{lang.T("前复权"), lang.T("前复权：按分红送转从最新一根往前调整日线、周线和月线，国内行情软件默认如此"), false},
		{lang.T("不复权"), lang.T("不复权：日线、周线和月线是当时实际成交的价格"), true},
	}
	a.pairButtons(t, k, a.set.Unadjusted, opts, a.intervalMs() < 86_400_000, lang.T("分钟和小时 K 线本来就不复权，两种都一样"), func() {
		a.set.Unadjusted = !a.set.Unadjusted
		a.save()
		a.reopen(market.IsEastmoney)
	})
}

// pairOption is one of the two values pairButtons switches a setting
// between: its label and tip, shown as they are.
type pairOption struct {
	label, tip string
	on         bool
}

// pairButtons are two buttons on the top bar switching a setting, now cur,
// between opts, as ETH and RTH do: folded, the one chosen only, a click
// switching to the other; off, both greyed, offTip saying why. It says
// whether a click switched it.
func (a *application) pairButtons(t *ui.Theme, k palette, cur bool, opts [2]pairOption, off bool, offTip string, switched func()) {
	folded := a.bar.fold >= foldMore
	ui.Row().Style(mygostyle.NoShrink(true), mygostyle.Gap(2), mygostyle.Padding(0, 10), mygostyle.Align(mygostyle.Center)).Children(func() {
		for _, o := range opts {
			chosen := cur == o.on
			if folded && !chosen {
				continue
			}
			b := ui.ButtonBase().Key("session-"+o.label).Style(mygostyle.Height(28), mygostyle.Padding(0, 8, 0, 8), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(4)).Label(o.label)
			if off {
				b.Disabled(true).Tooltip(offTip)
			} else {
				b.Style(mygostyle.Cursor(mygostyle.CursorPointer)).Tooltip(o.tip)
			}
			col := t.TextMuted
			switch {
			case chosen && !off:
				b.Style(mygostyle.Background(k.chosen))
				col = k.accent
			case !off:
				b.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
			}
			if off {
				col = col.Alpha(0.5)
			}

			w := ui.Current().ShapeText(o.label, mygostyle.Of(mygostyle.FontSize(12), mygostyle.FontWeight(600)), 0).Width
			b.Children(func() {
				ui.Text(o.label).Style(mygostyle.FontSize(12), mygostyle.FontWeight(600), mygostyle.TextColor(col), mygostyle.SingleLine(true), mygostyle.Width(max(28, float32(math.Ceil(float64(w)))+1)), mygostyle.TextAlign(mygostyle.Center))
			})
			if (!chosen || folded) && !off {
				b.OnClick(switched)
			}
		}
	})
}

func (a *application) status(t *ui.Theme, k palette) {
	text, col := a.streamState(t, k)
	if a.replay.active { // the chart is not the market as it is: never to be taken for it
		text, col = lang.T("回放中"), k.amber
	}
	// Folded, its dot only, its word told on hover and to a screen reader.
	folded := a.bar.fold >= foldMore
	row := ui.Row().Style(mygostyle.NoShrink(true), mygostyle.Gap(6), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.End), mygostyle.Padding(0, 14, 0, 0))
	if !folded {
		row.Style(mygostyle.Width(84))
	} else {
		row.Style(mygostyle.Height(28), mygostyle.Padding(0, 14, 0, 8)).Label(text).Tooltip(text)
	}
	row.Children(func() {
		ui.Box().Style(mygostyle.Width(7), mygostyle.Height(7), mygostyle.Radius(3.5), mygostyle.Background(col))
		if !folded {
			ui.Text(text).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
		}
	})
	if d := a.delay(); d > 0 {
		row.Tooltip(lang.F("%s的行情免费的都晚 %d 分钟：价格是交易所的真实成交，只是晚到", lateWhat(a.symbol), int(d.Minutes())))
	}
}

// streamState is how the chart's prices come, in a word and a color: 实时,
// 晚 10 分, 连接中.
func (a *application) streamState(t *ui.Theme, k palette) (string, mygostyle.Color) {
	text, col := lang.T("连接中"), k.muted
	switch {
	case a.err != "":
		text, col = lang.T("加载失败"), k.down
	case a.stream == live && a.delay() > 0:
		text, col = lang.F("晚 %d 分", int(a.delay().Minutes())), k.amber
	case a.stream == live:
		text, col = lang.T("实时"), paletteFor(t.Dark).up // green whichever way the bars are colored
	case a.stream == reconnecting:
		text, col = lang.T("重连中"), k.amber
	}
	return text, col
}

// chartArea is the charts as the layout has them.
func (a *application) chartArea(t *ui.Theme, k palette) {
	area := ui.Box().Key("chart-area").Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(0))
	ui.Watch(area.Size().Get, func(_, _ ui.Size) { a.area = area.Bounds() })
	// The pointer is over the charts only with nothing on top of them: a
	// dialog's backdrop takes the hover, though the pointer is inside them.
	area.OnHover(func(in bool) { a.onCharts = in })
	area.Children(func() {
		a.charts(t, k, area)
		// Over all the charts, once: the bar of favorite tools and the
		// notices of the indicators folder.
		fav := modelValue(a, func() string { return strings.Join(a.set.FavTools, "|") + fmt.Sprint(a.favOn(), a.set.FavTop) })
		ui.Dynamic(func() { fav.Get(); area.Size().Get(); a.area = area.Bounds(); a.favBar(t, k) })
		type notifications struct {
			rows      [3]notice
			saveError string
		}
		notes := modelValue(a, func() notifications { n := notifications{saveError: a.saveErr}; copy(n.rows[:], a.notices); return n })
		ui.DynamicOn(notes.Get, func(notifications) { a.noticeBar(t, k) })
	})
}

// cellBox is a chart of the layout, in its box: the chart drawn by
// drawChart, with the messages and the button to the newest bar on top of it.
// It reports whether the pointer went down outside it since the last frame.
func (a *application) cellBox(t *ui.Theme, k palette, i int, box ui.Element) {
	hovered := ui.NewSignal(false)
	box.OnHover(hovered.Set).OnPressInside(func() {
		if a.active != i {
			a.setActive(i)
		}
	})
	a.on(a.cells[i], func() {
		cl := a.cell
		prefs := modelValue(a, func() style { return a.set.Chart })
		ui.Watch(prefs.Get, func(now, old style) {
			a.on(cl, func() {
				if st := &a.set.Chart; st.Scale != a.scaleMode { // the prices refit on another scale
					a.scaleMode, a.scale = st.Scale, prices{}
					if !a.editing && st.Scale != "percent" {
						a.compareAutoPct = false
					}
				}
				if h := a.home(); h != a.homeShown { // more or less room on the right: resting there, follow it
					if a.view.offset == a.homeShown {
						a.view.offset = h
					}
					a.homeShown = h
				}
				if cl.legendRevision != nil && (now.Logo != old.Logo || now.Title != old.Title || now.Values != old.Values || now.VolumeValue != old.VolumeValue || now.Change != old.Change || now.IndTitles != old.IndTitles || now.IndInputs != old.IndInputs) {
					cl.legendRevision.Set(cl.legendRevision.Peek() + 1)
				}
				cl.repaintData()
			})
		})
		a.seekPending()

		box.Style(mygostyle.Overflow(mygostyle.Clip)).Children(func() {
			a.chart(t, k)
			a.cellFrame(k, i, hovered)
		})

		a.syncChart()
	})
}

// chart is the chart itself and, as its siblings on top so that they take
// their own clicks, the messages, the button to the newest bar and the
// switch for scaling the prices automatically.
func (a *application) chart(t *ui.Theme, k palette) {
	box := ui.Box().Key("chart").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill))
	cl := a.cell
	cl.chartEl = box
	cl.dataRevision = ui.NewSignal(uint64(0))
	cl.legendRevision = ui.NewSignal(uint64(0))
	cl.hoveredBar = ui.NewSignal(a.legendBar(0, 0, false))
	ui.OnCleanup(func() {
		if cl.chartEl == box {
			cl.chartEl = ui.Element{}
			cl.hoveredBar = nil
			cl.dataRevision = nil
			cl.legendRevision = nil
		}
	})
	var countdownAxis ui.Element
	var timer barCountdown
	var hx, hy float32
	var over, dot bool
	nearAxis := ui.NewSignal(false)
	nearZoom := ui.NewSignal(false)
	var movePlus func(float32, float32, bool)
	cursorShape := ui.NewSignal(mygostyle.CursorCrosshair)
	refreshPointer := func() {
		a.on(cl, func() {
			cursor := mygostyle.CursorCrosshair
			// The system's hands are big, the more so with the pointer made larger
			// in its settings: on a grip, dragging a drawing and panning, the
			// pointer hides and the chart draws a dot where it is, as TradingView's
			// dot cursor. Dragged off the chart, it is the arrow.
			dot = false
			switch {
			case a.drag == dragSep || a.drag == dragNone && over && len(a.bars) > 0 && a.sepAt(hy) >= 0:
				cursor = mygostyle.CursorResizeRow
			case a.drag == dragDrawing || a.drag == dragChart && math.Hypot(float64(hx-a.pressX), float64(hy-a.pressY)) > 3:
				dot = true
			case a.drag == dragAxis || a.drag == dragPaneAxis || (len(a.bars) > 0 && hx > a.plotW && hy < a.boxH-timeH):
				cursor = mygostyle.CursorResizeNS
			case len(a.bars) == 0 || hx > a.plotW:
				cursor = mygostyle.CursorDefault
			case a.tool == "" && a.creating == nil && over && hy < a.plotH && a.mapReady():
				if d, h := a.hitDrawing(a.mapper(), hx, hy); h >= 0 {
					dot = true
				} else if d != nil {
					cursor = mygostyle.CursorPointer
				}
			}
			if dot {
				cursor = mygostyle.CursorNone
				if !over {
					cursor, dot = mygostyle.CursorDefault, false
				}
			}
			cursorShape.Set(cursor)
			nearAxis.Set(over && hx > a.plotW)
			left := (a.plotW - zoomBarW) / 2
			bottom := a.boxH - zoomBarB
			nearZoom.Set(over && a.plotW >= zoomBarW+8 && hx >= left-zoomBarSlack && hx <= left+zoomBarW+zoomBarSlack && hy >= bottom-zoomChip-zoomBarSlack && hy <= bottom+zoomBarSlack)
			if movePlus != nil {
				movePlus(hx, hy, over)
			}
			a.findCross(cl, hx, hy, over)
			for _, other := range a.cells[:min(layoutCells(a.set.Layout), len(a.cells))] {
				if other != cl && !a.set.Sync.Crosshair || !other.chartEl.Valid() {
					continue
				}
				a.on(other, func() { other.hoveredBar.Set(a.legendBar(hx, hy, over && other == cl)) })
				other.chartEl.Repaint()
			}
		})
	}
	viewChanged := func(was view) {
		if a.view != was {
			a.syncTime()
			cl.repaintData()
			a.syncChart()
			a.publishUI()
		}
	}
	box.Style(mygostyle.Cursor(cursorShape)).OnHover(func(in bool) { over = in; refreshPointer() }).OnPointerMove(func(x, y float32) {
		r := box.Bounds()
		hx, hy, over = x, y, x >= 0 && y >= 0 && x < r.W && y < r.H
		a.on(cl, func() {
			a.drawInput(ui.PointerEvent{Kind: ui.PointerMove, X: x, Y: y, Button: -1, Mods: a.chartContext.Modifiers()}, x < a.plotW && y < a.plotH)
		})
		refreshPointer()
	}).OnPointer(func(ev ui.PointerEvent) {
		hx, hy = ev.X, ev.Y
		r := box.Bounds()
		over = hx >= 0 && hy >= 0 && hx < r.W && hy < r.H
		a.on(cl, func() {
			if ev.Kind == ui.PointerPress {
				a.menuDrawing = 0
				if ev.Button != 0 && a.tool == "" && a.creating == nil {
					if d, _ := a.hitDrawing(a.mapper(), ev.X, ev.Y); d != nil {
						a.menuDrawing, a.sel = d.ID, d.ID // selected, as TradingView's
					}
				}
			}
			was := a.view
			a.chartInput(ev)
			if ev.Kind != ui.PointerMove {
				a.publishUI()
			}
			viewChanged(was)
		})
		refreshPointer()
	}).OnPinch(func(p ui.Pinch) {
		if p.Scale <= 0 || p.Scale == 1 {
			return
		}
		a.on(cl, func() {
			a.glide = glide{}
			was := a.view
			a.chartZoom(p.X, p.Y, float64(p.Scale))
			viewChanged(was)
			box.Repaint()
		})
	}).OnScroll(func(ev ui.ScrollEvent) bool {
		return a.onCell(cl, func() bool {
			was := a.view
			took := a.chartScroll(ev, a.chartTime())
			viewChanged(was)
			box.Repaint()
			return took
		})
	}).
		ContextMenu(func(m *ui.Menu) {
			a.on(cl, func() {
				price := math.NaN()
				a.menuDrawing = 0
				if hx >= 0 && hy >= 0 && hx < a.plotW && hy < a.plotH && a.shown.hi > a.shown.lo {
					price = a.roundPrice(a.symbol, a.shown.at(hy, a.axis))
					if a.tool == "" && a.creating == nil {
						if d, _ := a.hitDrawing(a.mapper(), hx, hy); d != nil {
							a.menuDrawing, a.sel = d.ID, d.ID
						}
					}
				}
				a.chartMenu(m, price)
			})
		}).
		Draw(func(p *ui.Painter, r ui.Rect) {
			a.on(cl, func() {
				a.bounds = r
				if a.glideStep(p.Now(), p.ReduceMotion()) {
					p.RepaintNext()
				}
				var next barCountdown
				a.drawChart(p, r, k, hx, hy, over, &next)
				if timer != next {
					timer = next
					countdownAxis.Repaint()
				}
			})
			if dot {
				pointerDot(p, r.X+hx, r.Y+hy, k)
			}
		})
	countdownAxis = ui.Box().Key("bar-countdown").Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Top(0), mygostyle.Bottom(0), mygostyle.Right(0), mygostyle.Width(axisW)).IgnoreInput(true)
	countdownAxis.Draw(func(p *ui.Painter, r ui.Rect) {
		if timer.deadline == 0 {
			return
		}
		left := timer.deadline - p.Now().UnixMilli()
		if left <= 0 {
			box.Repaint()
			return
		}
		timer.paint(p, r, left)
		p.RepaintAfter(time.Duration(left%1000+1) * time.Millisecond)
	})
	type chartStatus struct {
		empty, away bool
		message     string
	}
	status := modelValue(a, func() chartStatus { return chartStatus{len(cl.bars) == 0, cl.view.offset < -1, cl.err} })
	ui.DynamicOn(status.Get, func(chartStatus) {
		a.on(cl, func() {
			switch {
			case len(a.bars) == 0 && a.err != "":
				overlay().Children(func() {
					ui.Text(lang.T("K 线没加载上")).Style(mygostyle.FontSize(15), mygostyle.FontWeight(600))
					ui.Text(a.err).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.MaxWidth(520), mygostyle.TextAlign(mygostyle.Center))
					ui.Button(lang.T("重试")).OnClick(func() {
						a.open(a.symbol, a.interval)
					})
					if market.IsCnFuture(a.symbol) {
						ui.Button(lang.T("填写快期账号")).OnClick(func() {
							a.openSettingsPage("数据源")
						})
					}
				})
			case len(a.bars) == 0:
				base, _ := a.names(a.symbol)
				overlay().Children(func() {
					ui.Text(lang.F("正在加载 %s …", base+a.after(a.symbol))).Style(mygostyle.FontSize(13), mygostyle.TextColor(t.TextMuted))
				})
			case a.view.offset < -1:
				a.latestButton(k)
			}
		})
	})
	ui.Show(func() bool { return !status.Get().empty }, func() {
		a.on(cl, func() {
			a.zoomBar(k, box, nearZoom)
			ui.Dynamic(func() {
				cl.legendRevision.Get()
				height := box.Size().Get().Height
				a.on(cl, func() { a.legends(t, k, cl.hoveredBar, height) })
			})
			type scaleSelection struct {
				mode, scale string
				manual      bool
			}
			scaleControls := modelValue(a, func() scaleSelection {
				return scaleSelection{a.set.Chart.Buttons, a.set.Chart.Scale, cl.scale.manual}
			})
			ui.DynamicOn(scaleControls.Get, func(_ scaleSelection) {
				a.on(cl, func() { a.scaleButtons(k, nearAxis) })
			})
			type selection struct {
				id                       int64
				creating, hidden, locked bool
			}
			sel := modelValue(a, func() selection {
				var d *drawing
				a.on(cl, func() { d = a.drawingByID(cl.sel) })
				return selection{cl.sel, cl.creating != nil, a.set.HideDrawings, d != nil && d.Locked}
			})
			ui.DynamicOn(sel.Get, func(selection) { a.on(cl, func() { a.drawingBar(t, k) }) })
			movePlus = a.plusButton(k)
			type transport struct {
				active, playing, picking, stepping, atStart, atEnd bool
				step                                               string
				speed                                              float64
			}
			replay := modelValue(a, func() transport {
				r := &cl.replay
				return transport{r.active, r.playing, r.picking, r.stepping, r.active && r.atStart(), r.active && r.atEnd(), r.step, a.replayRate()}
			})
			ui.Dynamic(func() {
				r := replay.Get()
				if r.active || r.picking {
					w := box.Size().Get().Width - axisW
					a.on(cl, func() { a.replayBar(t, k, w) })
				}
			})
			a.paperBar(t, k)
			a.realTradingBar(t, k)
			a.realTradingOverlay(t, k)
		})
	})
	ui.Show(modelValue(a, func() bool { return cl.older }), func() {
		ui.Text(lang.T("正在加载更早的 K 线…")).Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Left(14), mygostyle.Bottom(timeH+10), mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted)).PassThrough(true)
	})
}

// pointerDot is the pointer where it hides over the chart: a small dot,
// ringed in the background to show on lines and candles.
func pointerDot(p *ui.Painter, x, y float32, k palette) {
	p.Fill(ui.Rect{X: x - 4, Y: y - 4, W: 8, H: 8}, k.bg, 4)
	p.Fill(ui.Rect{X: x - 2.75, Y: y - 2.75, W: 5.5, H: 5.5}, k.text, 2.75)
}

// noticeBar shows, above the time axis, what came into the indicators
// folder, for a few seconds each, and, till they save, that the settings
// did not.
func (a *application) noticeBar(t *ui.Theme, k palette) {
	c := ui.Current()
	const stay = 8 * time.Second
	a.notices = slices.DeleteFunc(a.notices, func(n notice) bool { return c.Now().Sub(n.at) > stay })
	if len(a.notices) == 0 && a.saveErr == "" {
		return
	}
	ui.Column().Key("notices").Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Left(0), mygostyle.Right(axisW), mygostyle.Bottom(timeH+52), mygostyle.Align(mygostyle.Center), mygostyle.Gap(6)).PassThrough(true).Children(func() {
		if a.saveErr != "" {
			ui.Row().Key("save-failed").Style(mygostyle.Height(34), mygostyle.Padding(0, 14), mygostyle.Align(mygostyle.Center), mygostyle.MaxWidth(640), mygostyle.Radius(6), mygostyle.Background(k.field), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.down), mygostyle.Shadow(mygostyle.BoxShadow{X: 0, Y: 4, Blur: 14, Spread: 0, Color: mygostyle.RGBA(0, 0, 0, 0.25)})).Children(func() {
				ui.Text(lang.F("设置没存上，正在重试；现在关掉会丢掉刚才的改动：%s", a.saveErr)).Style(mygostyle.FontSize(12), mygostyle.SingleLine(true), mygostyle.MinWidth(0), mygostyle.Shrink(1))
			})
		}
		for i, n := range a.notices {
			ui.Row().Key(fmt.Sprintf("notice-%d", i)).Style(mygostyle.Height(34), mygostyle.Padding(0, 6, 0, 14), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), mygostyle.MaxWidth(640), mygostyle.Radius(6), mygostyle.Background(k.field), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line), mygostyle.Shadow(mygostyle.BoxShadow{X: 0, Y: 4, Blur: 14, Spread: 0, Color: mygostyle.RGBA(0, 0, 0, 0.25)})).Children(func() {
				ui.Text(n.text).Style(mygostyle.FontSize(12), mygostyle.SingleLine(true), mygostyle.MinWidth(0), mygostyle.Shrink(1))
				if n.edit != "" {
					ui.Button(lang.T("去改")).OnClick(func() {
						key := n.edit
						a.openEditor(key, "")
					})
				}
				legendButton(t, k, fmt.Sprintf("notice-close-%d", i), "关闭提示", clearIcon).OnClick(func() {
					a.notices = slices.DeleteFunc(a.notices, func(m notice) bool { return m == n })
					a.publishUI()
				})
			})
		}
	})
	if len(a.notices) > 0 {
		ui.OnCleanup(c.After(a.notices[0].at.Add(stay).Sub(c.Now()), func() {
			a.notices = slices.DeleteFunc(a.notices, func(n notice) bool { return c.Now().Sub(n.at) >= stay })
			a.publishUI()
		}))
	}
}

func overlay() ui.Element {
	return ui.Column().Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Top(0), mygostyle.Left(0), mygostyle.Right(axisW), mygostyle.Bottom(timeH), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Gap(10))
}

func (a *application) latestButton(k palette) {
	b := ui.Row().Key("latest").Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Right(axisW+14), mygostyle.Bottom(timeH+14), mygostyle.Height(28), mygostyle.Padding(0, 12, 0, 12), mygostyle.Gap(6), mygostyle.Align(mygostyle.Center), mygostyle.Radius(14), mygostyle.Cursor(mygostyle.CursorPointer)).Label(lang.T("回到最新"))
	b.Style(mygostyle.Background(k.label), mygostyle.Hover(mygostyle.Background(k.accent))).Children(func() {
		ui.Text(lang.T("回到最新")).Style(mygostyle.FontSize(12), mygostyle.TextColor(k.onLabel))
		ui.Icon(latestIcon).Style(mygostyle.Width(12), mygostyle.Height(12), mygostyle.TextColor(k.onLabel))
	})
	b.OnClick(func() {
		a.view.offset = a.home()
		a.syncTime()
		a.cell.repaintData()
		a.publishUI()
	})
}

// scaleButtons, in the corner under the price axis, are TradingView's A and
// L: 自动 fits the prices to the bars in sight or holds them where they are,
// 对数 switches the log scale. Unless the settings say otherwise they show
// while the pointer is on the price axis (near) or on them.
func (a *application) scaleButtons(k palette, near *ui.Signal[bool]) {
	st := &a.set.Chart
	if st.Buttons == "never" {
		return
	}
	var auto, log ui.Element
	buttons := ui.Row().Key("scale-buttons").Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Right(3), mygostyle.Bottom((timeH-20)/2), mygostyle.Width(axisW-6), mygostyle.Height(20), mygostyle.Gap(2))
	buttons.Children(func() {
		auto = cornerButton(k, "自动", "价格轴跟着 K 线自动缩放", !a.scale.manual)
		log = cornerButton(k, "对数", "对数坐标", st.Scale == "log")
	})
	if st.Buttons == "" {
		hover := ui.NewSignal(false)
		buttons.OnHover(hover.Set).Style(ui.LiveOpacity(func() float32 {
			if near.Get() || hover.Get() {
				return 1
			}
			return 0
		}))
	}
	auto.OnClick(func() {
		if a.scale.manual {
			a.scale = prices{}
		} else {
			a.manualScale()
		}
		a.publishUI()
		a.cell.repaintData()
	})
	log.OnClick(func() {
		st.Scale = map[bool]string{true: "", false: "log"}[st.Scale == "log"]
		a.clearCompareAutoPct()
		a.save()
	})
}

// The chart's bottom controls: chips 20 square with 3 cut
// corners, two of them a pair 5 apart, the pairs 10 apart, 10 above the
// time axis, centred on the plot.
const (
	zoomChip = 20
	zoomPair = 5
	zoomGap  = 10
	zoomBarW = 5*zoomChip + 2*zoomPair + 2*zoomGap
	zoomBarB = timeH + 10 // the bar's bottom, over the chart's
	// How far around the whole bar the pointer still brings it out: a
	// rectangle a ring or so wider than the bar itself.
	zoomBarSlack = 12
)

// zoomBar is the row of controls in the middle of the chart's bottom:
// zoom out and in around the middle of the plot, a scroll a
// bar either way through the bars, and back to the newest at the default
// zoom. It shows while the pointer is on it and the ring around it, and not
// otherwise.
func (a *application) zoomBar(k palette, chart ui.Element, near *ui.Signal[bool]) {
	cl := a.cell
	left := func() float32 { return (chart.Size().Get().Width - axisW - zoomBarW) / 2 }
	var out, in, back, on, reset ui.Element
	bar := ui.Row().Key("zoom-bar").Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Left(left), mygostyle.Bottom(zoomBarB), mygostyle.Height(zoomChip), mygostyle.Gap(zoomGap), mygostyle.Align(mygostyle.Center)).PassThrough(true)
	bar.Children(func() {
		ui.Row().Key("zoom-zoom").Style(mygostyle.Height(zoomChip), mygostyle.Gap(zoomPair)).PassThrough(true).Children(func() {
			out = a.zoomBarButton(k, "out", "缩小图表", minusIcon)
			in = a.zoomBarButton(k, "in", "放大图表", plusIcon)
		})
		ui.Row().Key("zoom-pan").Style(mygostyle.Height(zoomChip), mygostyle.Gap(zoomPair)).PassThrough(true).Children(func() {
			back = a.zoomBarButton(k, "back", "向左滚动", scrollLeftIcon)
			on = a.zoomBarButton(k, "on", "向右滚动", scrollRightIcon)
		})
		reset = a.zoomBarButton(k, "reset", "重置图表", resetIcon)
	})
	hover := ui.NewSignal(false)
	bar.OnHover(hover.Set).Hidden(func() bool { return !near.Get() && !hover.Get() })
	action := func(button ui.Element, change func(n int)) {
		button.OnClick(func() {
			a.setActive(slices.Index(a.cells, cl))
			a.on(cl, func() {
				bars, _ := a.displayBars()
				n := len(bars)
				if n == 0 {
					return
				}
				change(n)
				a.clampView(&a.view, a.plotW, n)
				a.syncTime()
				cl.chartEl.Repaint()
			})
		})
	}
	action(in, func(n int) { a.view.zoom(zoomPerNotch, a.plotW/2, a.plotW, n, a.widest()) })
	action(out, func(n int) { a.view.zoom(1/zoomPerNotch, a.plotW/2, a.plotW, n, a.widest()) })
	action(back, func(int) { a.view.pan(a.view.spacing) })
	action(on, func(int) { a.view.pan(-a.view.spacing) })
	action(reset, func(int) { a.resetView() })
}

// zoomBarButton is one control of zoomBar: a chip with an icon, named on
// hover.
func (a *application) zoomBarButton(k palette, key, label string, icon *ui.SVG) ui.Element {
	b := ui.ButtonBase().Key("zoom-"+key).Style(mygostyle.Width(zoomChip), mygostyle.Height(zoomChip), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(3), mygostyle.Background(k.chip), mygostyle.Cursor(mygostyle.CursorPointer)).Label(lang.T(label)).Tooltip(lang.T(label))
	b.Style(mygostyle.Hover(mygostyle.Background(k.chip.Mix(k.text, 0.1))))
	return b.Children(func() {
		ui.Icon(icon).Style(mygostyle.Width(13), mygostyle.Height(13), mygostyle.TextColor(k.text))
	})
}

func cornerButton(k palette, text, tip string, on bool) ui.Element {
	key, text := text, lang.T(text)
	b := ui.ButtonBase().Key("corner-"+key).Style(mygostyle.Grow(1), mygostyle.Height(mygostyle.Fill), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(4), mygostyle.Cursor(mygostyle.CursorPointer)).Label(text).Tooltip(lang.T(tip))
	col := k.muted
	switch {
	case on:
		col = k.accent

		b.Style(mygostyle.Background(k.chosen))
	default:
		b.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
	}
	return b.Children(func() {
		ui.Text(text).Style(mygostyle.FontSize(12), mygostyle.FontWeight(500), mygostyle.TextColor(col), mygostyle.SingleLine(true))
	})
}

// chartMenu is the chart's right-click menu; price is where it was
// right-clicked on the candles, NaN elsewhere. The items have IDs, as
// Chosen matches by place and label without one, and the rows before
// them come and go with the price and the layout.
func (a *application) chartMenu(m *ui.Menu, price float64) {
	st := &a.set.Chart
	if d := a.drawingByID(a.menuDrawing); d != nil {
		a.stackMenu(m, d.ID)
		m.Separator()
	}
	if !math.IsNaN(price) {
		m.Item(lang.F("复制价格 %s", a.commaPrice(a.symbol, price))).ID("copy-price").OnClick(func() {
			a.copyText(a.priceText(a.symbol, price))
		})
	}
	m.Item(lang.T("重置图表")).ID("reset").OnClick(func() {
		a.resetView()
	})
	m.Item(lang.T("对比品种…")).ID("compare").OnClick(func() {
		a.openCompareSearch()
	})
	if !math.IsNaN(price) {
		m.Item(lang.F("在 %s 添加警报…", a.commaPrice(a.symbol, price))).ID("alert").OnClick(func() {
			a.openAlerts(price)
		})
	}
	if len(a.cells) > 1 && layoutCells(a.set.Layout) > 1 {
		label := "最大化这个图表"
		if a.maxed >= 0 {
			label = "还原布局"
		}
		m.Item(lang.T(label)).ID("maximize").OnClick(func() {
			a.maximize(slices.Index(a.cells, a.cell))
		})
	}
	m.Separator()
	m.Item(lang.T("自动缩放价格")).ID("autoscale").Checked(!a.scale.manual).OnClick(func() {
		if a.scale.manual {
			a.scale = prices{}
		} else {
			a.manualScale()
		}
		a.publishUI()
		a.cell.repaintData()
	})
	m.Item(lang.T("仅缩放 K 线")).ID("price-only").Checked(st.PriceOnly).OnClick(func() {
		st.PriceOnly = !st.PriceOnly
		a.save()
		a.cell.repaintData()
	})
	for _, o := range scaleModes {
		m.Item(lang.F("%s坐标", lang.T(o.label))).ID("scale-" + o.key).Checked(st.Scale == o.key).OnClick(func() {
			st.Scale = o.key
			a.clearCompareAutoPct()
			a.save()
		})
	}
	m.Separator()
	m.Item(lang.T("撤销画线")).ID("undo").Shortcut(ui.Cmd, ui.KeyZ).Disabled(len(a.undo) == 0).OnClick(func() {
		a.undoDrawings()
	})
	m.Item(lang.T("重做画线")).ID("redo").Shortcut(redoMods, redoKey).Disabled(len(a.redo) == 0).OnClick(func() {
		a.redoDrawings()
	})
	m.Item(lang.T("隐藏画线")).ID("hide").Checked(a.set.HideDrawings).OnClick(func() {
		a.set.HideDrawings, a.sel, a.creating = !a.set.HideDrawings, 0, nil
		a.save()
	})
	if n := len(a.set.Drawings[a.symbol]); n > 0 {
		m.Item(lang.F("删除全部画线（%d）", n)).ID("clear").OnClick(a.clearDrawings)
	}
	m.Item(lang.T("对象树…")).ID("tree").OnClick(func() {
		a.openTree()
	})
	m.Item(lang.T("导出 CSV 数据…")).ID("export-csv").OnClick(func() {
		a.post(a.exportCSV)
	})
	m.Separator()
	m.Item(lang.T("设置…")).ID("settings").OnClick(func() {
		a.openSettings()
	})
}

// resetView goes back to the newest bar at the default zoom, the prices
// fitted, the panes' too.
func (a *application) resetView() {
	a.view, a.scale = view{spacing: defaultView().spacing, offset: a.home()}, prices{}
	for _, pv := range a.paneViews {
		pv.scale = prices{}
	}
	a.syncTime()
}

func (a *application) chartTime() time.Time {
	if a.chartContext != nil {
		return a.chartContext.Now()
	}
	return time.Now()
}

// chartInput pans on a drag and zooms on the wheel, around the pointer, a
// mouse wheel's notches easing in (glide); a sideways swipe pans. Over the
// price axis the wheel, and a drag up or down, scale the prices, which then
// stay put, the chart dragging them up and down too, until a double click:
// on the axis that only fits them to the bars again, on the chart it goes
// back to the newest bar as well. On a chart of days a double click in a
// day's column opens its minutes, and so does a click when the settings say
// so. An indicator's pane is the same (paneInput), its prices scaled on
// their own; the time is the same for all panes.
func (a *application) chartInput(ev ui.PointerEvent) bool {
	bars, _ := a.displayBars()
	n := len(bars)
	if n == 0 || a.plotW <= 0 {
		return false
	}
	inMain := ev.Y < a.plotH
	onAxis := ev.X > a.plotW
	corner := onAxis && ev.Y >= a.boxH-timeH // under the price axes, the auto switch's
	paneAxis := onAxis && !inMain && !corner
	// Picking the bar to replay from: a click anywhere over the bars.
	if a.replay.picking && ev.Kind == ui.PointerPress && ev.Button == 0 && !onAxis && ev.Y < a.boxH-timeH {
		a.cutAt(a.rawBarIndex(a.hoverBar(ev.X, ev.Y, true)))
		return true
	}
	if a.paneInput(ev) || a.drawInput(ev, !onAxis && inMain) {
		return true
	}

	switch ev.Kind {
	case ui.PointerPress:
		if ev.Button != 0 || corner || paneAxis {
			return false
		}
		a.glide = glide{} // the chart taken in hand stops
		if ev.Clicks >= 2 {
			switch {
			case onAxis:
				a.scale = prices{}
			case !a.openIntraday(ev.X, ev.Y, time.Time{}):
				a.resetView()
			}
			return true
		}
		if onAxis && !a.manualScale() {
			return false
		}
		a.drag, a.dragX, a.dragY, a.dragPane = dragChart, ev.X, ev.Y, 0
		a.pressX, a.pressY = ev.X, ev.Y
		if pn, ok := a.paneAt(ev.Y); ok {
			a.dragPane = a.indicators[pn.idx].ID
		}
		if onAxis {
			a.drag = dragAxis
		}
	case ui.PointerMove:
		if a.drag == dragNone {
			return false
		}
		if ev.Button != 0 { // let go somewhere we did not hear of
			a.drag = dragNone
			return true
		}
		dx, dy := ev.X-a.dragX, ev.Y-a.dragY
		a.dragX, a.dragY = ev.X, ev.Y
		if a.drag == dragAxis {
			m := a.axis
			a.scale.zoom(math.Exp(float64(dy)/axisDrag), a.scale.at(m.h*(m.top+m.bottom)/2, m), m)
			return true
		}
		a.view.pan(dx)
		switch pv := a.paneViews[a.dragPane]; {
		case a.dragPane == 0 && a.scale.manual:
			a.scale.pan(dy, a.axis)
		case pv != nil && pv.scale.manual:
			pv.scale.pan(dy, pv.ax)
		}
	case ui.PointerRelease, ui.PointerCancel:
		if a.drag == dragNone {
			return false
		}
		clicked := a.drag == dragChart && ev.Kind != ui.PointerCancel && a.tool == "" && a.creating == nil &&
			math.Hypot(float64(ev.X-a.pressX), float64(ev.Y-a.pressY)) <= 3
		a.drag = dragNone
		if clicked && a.set.Chart.ClickIntraday {
			// The second click of a double click lands on the dialog's
			// backdrop: for a moment, that closes nothing.
			a.openIntraday(ev.X, ev.Y, a.chartTime().Add(500*time.Millisecond))
		}

	default:
		return false
	}
	a.clampView(&a.view, a.plotW, n)
	return true
}

func (a *application) chartScroll(ev ui.ScrollEvent, now time.Time) bool {
	sideways := math.Abs(float64(ev.DX)) > math.Abs(float64(ev.DY))
	f := math.Pow(zoomPerNotch, float64(-ev.DY/notch))
	if ev.X > a.plotW || ev.Precise && !sideways {
		return a.chartZoom(ev.X, ev.Y, f)
	}
	bars, _ := a.displayBars()
	if len(bars) == 0 || a.plotW <= 0 {
		return false
	}
	switch {
	case ev.Precise:
		a.view.pan(-ev.DX)
		a.clampView(&a.view, a.plotW, len(bars))
	case sideways:
		a.wheel(1, ev.X, -ev.DX, now)
	default:
		a.wheel(f, ev.X, 0, now)
	}
	return true
}

// A pinch or precise scroll scales bar spacing under the pointer, or the
// inverse price range when over a price axis.
func (a *application) chartZoom(x, y float32, f float64) bool {
	bars, _ := a.displayBars()
	n := len(bars)
	if n == 0 || a.plotW <= 0 {
		return false
	}
	switch {
	case x <= a.plotW:
		a.view.zoom(float32(f), x, a.plotW, n, a.widest())
		a.clampView(&a.view, a.plotW, n)
	case y < a.plotH:
		if !a.manualScale() {
			return false
		}
		a.scale.zoom(1/f, a.scale.at(y, a.axis), a.axis)
	default:
		pn, ok := a.paneAt(y)
		if !ok {
			return false
		}
		pv := a.paneView(a.indicators[pn.idx].ID)
		if holdPrices(&pv.scale, pv.shown) {
			pv.scale.zoom(1/f, pv.scale.at(y-pn.y, pv.ax), pv.ax)
		}
	}
	return true
}

// wheel eases in a mouse wheel's notch: a zoom by f around x, or a pan of
// dx, added to what the glide has still to do unless the view moved since.
func (a *application) wheel(f float64, x, dx float32, at time.Time) {
	g := &a.glide
	if !g.moving() || a.view != g.last {
		*g = glide{at: at}
	}
	g.zoom, g.x, g.pan, g.last = g.zoom+math.Log(f), x, g.pan+dx, a.view
}

// glideStep moves the chart its glide's step at now, the charts synced to
// it too, and reports whether there is more to come. Asked for less
// motion, the step is all of it.
func (a *application) glideStep(now time.Time, still bool) bool {
	g := &a.glide
	if !g.moving() {
		return false
	}
	bars, _ := a.displayBars()
	n := len(bars)
	if a.view != g.last || n == 0 || a.plotW <= 0 {
		*g = glide{}
		return false
	}
	k := 1 - math.Exp(-float64(max(now.Sub(g.at), 0))/float64(glideTau))
	done := still || math.Abs(g.zoom*(1-k)) < 1e-3 && math.Abs(float64(g.pan)*(1-k)) < 0.25
	if done {
		k = 1
	}
	dz, dp := g.zoom*k, g.pan*float32(k)
	g.zoom, g.pan, g.at = g.zoom-dz, g.pan-dp, now
	if dz != 0 {
		a.view.zoom(float32(math.Exp(dz)), g.x, a.plotW, n, a.widest())
	}
	a.view.pan(dp)
	a.clampView(&a.view, a.plotW, n)
	a.syncTime()
	if done {
		*g = glide{}
		return false
	}
	g.last = a.view
	return true
}

// watchlist is the column on the right: the watched markets, headed by the
// list's bar, whose 🔍 opens the symbol search; w is how wide it is.
func (a *application) watchlist(t *ui.Theme, k palette, w *ui.Signal[float32]) {
	if a.set.Chart.WatchFolded {
		a.watchFoldStrip(t, k)
		return
	}
	panel(ui.Column().Key("watch-column"), k).Style(mygostyle.Width(w), mygostyle.Height(mygostyle.Fill), mygostyle.NoShrink(true)).Children(func() {
		ui.Box().Style(mygostyle.Height(6), mygostyle.NoShrink(true))
		a.watchBar(t, k)
		a.watchTable(t, k, w.Get, false)
		a.watchDetail(t, k)
		a.watchSplitter(k, w)
	})
}

// watchFoldStrip is the column folded away: a strip on its edge to open it
// again, the charts taking the room. Its button is at the top, where the
// column's bar had the one that folded it.
func (a *application) watchFoldStrip(t *ui.Theme, k palette) {
	panel(ui.Column().Key("watch-folded"), k).Style(mygostyle.Width(watchFoldW), mygostyle.Height(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Padding(4, 0, 0, 0)).Children(func() { a.watchFoldButton(t, k, true, false) })
}

// watchFoldButton opens the folded column, its chevron pointing back at the
// charts; on the band's edge it folds the band down, or opens it up. The
// column folds from the button in its bar.
func (a *application) watchFoldButton(t *ui.Theme, k palette, folded, band bool) {
	label, angle := "打开自选列表", float32(180)
	if band {
		label, angle = "折叠自选列表", 90
		if folded {
			label, angle = "打开自选列表", -90
		}
	}
	w, h := float32(watchFoldW), float32(40)
	if band {
		w, h = 40, watchFoldW
	}
	b := ui.ButtonBase().Key("watch-fold").Style(mygostyle.Width(w), mygostyle.Height(h), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(4), mygostyle.Cursor(mygostyle.CursorPointer)).Label(lang.T(label))
	b.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
	b.Children(func() {
		ui.Icon(chevronIcon).Style(mygostyle.Width(10), mygostyle.Height(10), mygostyle.TextColor(t.TextMuted), mygostyle.Rotate(angle))
	})
	b.OnClick(func() { a.foldWatch(!folded) })
}

func (a *application) foldWatch(folded bool) {
	a.set.Chart.WatchFolded = folded
	a.save()
	a.publishUI()
}

// watchWidth is the watchlist's column as wide as the settings have it, but
// narrower where the window would leave the charts less than chartMinW.
func (a *application) watchWidth() float32 {
	return min(max(float32(cmp.Or(a.set.Chart.WatchW, watchW)), watchMinW), a.watchMaxWidth())
}

func (a *application) watchMaxWidth() float32 {
	if a.winW <= 0 { // not built yet
		return watchMaxW
	}
	room := a.winW - chartMinW
	if a.set.OrderBook {
		room -= orderBookWidth
	}
	if a.set.GEX {
		room -= gexWidth
	}
	return min(watchMaxW, max(room, watchMinW))
}

// watchSplitter is the column's left edge, dragged to make it wider or
// narrower, as TradingView's.
func (a *application) watchSplitter(k palette, w *ui.Signal[float32]) {
	grip := ui.Box().Key("watch-splitter").Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Left(0), mygostyle.Top(0), mygostyle.Bottom(0), mygostyle.Width(5), mygostyle.Cursor(mygostyle.CursorResizeColumn)).
		Label(lang.T("拖动调整自选列表的宽度"))
	grip.Draw(func(p *ui.Painter, r ui.Rect) {
		if p.Hovered() || p.Pressed() {
			r.W = 3
			p.Fill(r, k.accent.Alpha(.6), 0)
		}
	})
	onHandleDrag(grip, func(dx, _ float32) {
		next := min(max(w.Peek()-dx, watchMinW), a.watchMaxWidth())
		a.set.Chart.WatchW = float64(next)
		w.Set(next)
	}, a.save, nil)
}

// watchBandView is the watchlist in a band under the charts, as wide as
// they are, its top edge dragged to make it higher or lower: the search
// over it, the watched markets in as many columns as fit, and what the
// search finds in a column of its own on the left while it finds.
func (a *application) watchBandView(t *ui.Theme, k palette) {
	c := ui.Current()
	st := &a.set.Chart
	wh := c.Size().Get().Height
	if st.WatchFolded {
		ui.Row().Key("watch-folded").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(watchFoldW), mygostyle.NoShrink(true), mygostyle.BorderColor(k.line), mygostyle.Justify(mygostyle.Center), mygostyle.BorderWidth(1, 0, 0, 0)).Children(func() { a.watchFoldButton(t, k, true, true) })
		return
	}
	top := max(wh-topChrome-chartMinH, watchMinH)
	h := ui.NewSignal(min(float32(st.WatchH), top))
	band := ui.Column().Key("watch-band").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(h), mygostyle.NoShrink(true))
	ui.Watch(band.Size().Get, func(_, _ ui.Size) { a.watchBand = band.Bounds() })
	band.Children(func() {
		grip := ui.Box().Key("watch-grip").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(5), mygostyle.NoShrink(true), mygostyle.Cursor(mygostyle.CursorResizeRow)).
			Label(lang.T("拖动调整自选列表的高度"))
		grip.Draw(func(p *ui.Painter, r ui.Rect) {
			edge := k.line
			r.H = 1
			if p.Hovered() || p.Pressed() {
				edge = k.accent.Alpha(.6)
				r.H = 3
			}
			p.Fill(r, edge, 0)
		})
		onHandleDrag(grip, func(_, dy float32) {
			next := min(max(h.Peek()-dy, watchMinH), top)
			st.WatchH = float64(next)
			h.Set(next)
		}, a.save, nil)
		// The fold button in the middle of the band's top edge, half over the
		// charts.
		ui.Row().Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Left(0), mygostyle.Right(0), mygostyle.Top(-watchFoldW/2), mygostyle.Height(watchFoldW), mygostyle.Justify(mygostyle.Center)).PassThrough(true).
			Children(func() { a.watchFoldButton(t, k, false, true) })
		a.watchBar(t, k)
		ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Grow(1), mygostyle.MinHeight(0)).Children(func() { a.watchTable(t, k, func() float32 { return band.Size().Get().Width }, true) })
	})
}

// The places the watchlist can go, each with its icon.
var (
	watchRightIcon  = svg("<rect x='1.5' y='2.5' width='13' height='11' rx='1.5'/><path d='M10 2.5v11'/>")
	watchBottomIcon = svg("<rect x='1.5' y='2.5' width='13' height='11' rx='1.5'/><path d='M1.5 9.5h13'/>")
	watchHiddenIcon = svg("<rect x='1.5' y='2.5' width='13' height='11' rx='1.5'/>")
	watchIcons      = map[string]*ui.SVG{"": watchRightIcon, "bottom": watchBottomIcon, "hidden": watchHiddenIcon}
)

// watchButton, in the title bar, opens a menu of where the watchlist goes:
// on the right, under the charts or nowhere, which it brings back from.
func (a *application) watchButton(t *ui.Theme, k palette) {
	st := &a.set.Chart
	b := ui.ButtonBase().Key("watch-place").Style(mygostyle.Width(32), mygostyle.Height(32), mygostyle.NoShrink(true), mygostyle.Margin(0, 4, 0, 0), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(6), mygostyle.Cursor(mygostyle.CursorPointer)).
		Label(lang.T("自选列表的位置")).Tooltip(lang.T("自选列表：放在右边、下方，或者隐藏"))
	open := a.popup(&a.watchMenu)
	b.Style(popupButtonStyle(k, open.Get))
	b.Children(func() {
		ui.Icon(watchIcons[st.Watchlist]).Style(mygostyle.Width(19), mygostyle.Height(19), mygostyle.TextColor(t.TextMuted))
	})

	b.OnClick(func() {
		open.Set(!open.Peek())
	})
	ui.Popover(b, open, func(panel ui.Element) {
		ui.Column().Style(mygostyle.Width(200), mygostyle.Padding(4), mygostyle.Gap(2)).Children(func() {
			for _, o := range watchPlaces {
				chosen := st.Watchlist == o.key
				item := ui.Row().Key("watch-place-"+o.key).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(32), mygostyle.Padding(0, 10), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center), mygostyle.Radius(4), mygostyle.Cursor(mygostyle.CursorPointer)).Label(lang.F("自选列表：%s", lang.T(o.label)))
				col := t.Text
				switch {
				case chosen:
					item.Style(mygostyle.Background(k.chosen))
					col = k.accent
				default:
					item.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
				}
				item.Children(func() {
					ui.Icon(watchIcons[o.key]).Style(mygostyle.Width(16), mygostyle.Height(16), mygostyle.TextColor(col))
					ui.Text(lang.T(o.label)).Style(mygostyle.FontSize(13), mygostyle.TextColor(col), mygostyle.SingleLine(true))
				})
				item.OnClick(func() {
					a.setPopup(&a.watchMenu, false)
					st.Watchlist = o.key
					st.WatchFolded = false
					a.save()
				})
			}
		})
	})
}

// results lists what the symbol search finds; picking one shows it, a
// button on its row watching it. The search shows the first few of each
// section, the section with the best match first; a category or an exchange
// picked shows all of it, up to searchWhole.
const (
	searchPeek  = 4
	searchWhole = 100
)

func (a *application) results(t *ui.Theme, k palette) {
	note := func(s string) {
		ui.Text(s).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.Padding(4, 28))
	}
	q := a.searchQuery()
	if a.allState == 3 {
		ui.Row().Style(mygostyle.Padding(4, 12), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
			ui.Text(lang.T("币安的交易对列表没加载上")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))
			ui.Button(lang.T("重试")).OnClick(func() {
				a.loadAll()
			})
		})
	}
	f := a.filter(q)
	groups := a.searchGroups(f)
	if f != a.searchShown {
		a.searchShown, a.searchIdx, a.searchReveal = f, 0, true
	}
	n := searchPeek
	if f.kind != "" || f.exchange != "" {
		n = searchWhole
	}
	shown := a.visibleSearchHits[:0]
	for _, g := range groups {
		shown = append(shown, g.hits[:min(n, len(g.hits))]...)
	}
	a.visibleSearchHits = shown
	a.searchIdx = min(a.searchIdx, max(0, len(shown)-1))
	var selected string
	if len(shown) > 0 {
		selected = shown[a.searchIdx].Symbol
	}
	a.qb.selected = ui.NewSignal(selected)
	if len(shown) == 0 {
		switch {
		case q == "":
			note(lang.T("没有可浏览的品种"))
		case a.allState < 2 || a.perpState < 2 && a.perpState != 0 || a.usAsking == q || a.zhAsking == q:
			note(lang.F("正在搜索「%s」…", q))
		default:
			note(lang.F("没有找到「%s」", q))
		}
		a.perpNote(t)
		return
	}
	// The rows have no prices, nor a heading for each section: a row says
	// what it is.

	ui.ScrollView().Key("results").Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(0)).Children(func() {
		for _, g := range groups {
			count := min(n, len(g.hits))
			for _, h := range shown[:count] {
				a.pickRow(t, k, h.Symbol)
			}
			shown = shown[count:]
			if n == searchWhole && len(g.hits) > n {
				note(lang.F("还有 %d 个，打得再具体些", len(g.hits)-n))
			}
		}
		a.perpNote(t)
		if q != "" && a.usAsking == q {
			note(lang.T("正在问 Yahoo 美股…"))
		}
		if q != "" && a.zhAsking == q {
			note(lang.T("正在问东方财富…"))
		}
	})
}

// perpNote says the perpetuals did not come, which is a proxy missing from
// mainland China, with a button to ask again.
func (a *application) perpNote(t *ui.Theme) {
	if a.perpState != 3 {
		return
	}
	ui.Row().Style(mygostyle.Padding(4, 12), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
		ui.Text(lang.T("币安永续没连上（国内要开代理）")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))
		ui.Button(lang.T("重试")).OnClick(func() {
			a.loadPerps()
		})
	})
}

var checkIcon = svg("<path d='m3.5 8.5 3 3 6-7'/>")

// quoteRow is one market on the watchlist: name, last price and the day's
// move, with a flag and a remove button. act reports a click on the remove
// button. Listed names and crypto exchanges sit below the symbol.
func (a *application) quoteRow(t *ui.Theme, k palette, sym string, nums []shownCol) {
	base, _ := a.names(sym)
	tag, label := exchangeTag(sym), base+a.after(sym)
	if tag != "" {
		label += "  " + tag
	}
	head, sub := a.after(sym), tag
	if market.IsListed(sym) {
		head, sub = "", strings.TrimSpace(a.after(sym))
	}
	in, _ := market.InstrumentOf(sym)
	row := ui.Row().Key("row-"+sym).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(quoteRowH), mygostyle.NoShrink(true), mygostyle.Padding(0, watchRemovePad, 0, 16), mygostyle.Gap(6), mygostyle.Align(mygostyle.Center), mygostyle.Cursor(mygostyle.CursorPointer)).Label(label).ContextMenu(func(m *ui.Menu) { a.rowMenu(m, sym) })
	hovered := ui.NewSignal(false)
	row.OnHover(hovered.Set).OnClick(func() {
		if sym != a.symbol {
			a.openSynced(sym, a.interval)
		}
	})
	row.Style(mygostyle.Background(func() mygostyle.Color {
		a.watchRevision.Get()
		if sym == a.symbol {
			return k.sel
		}
		return mygostyle.Color{}
	}), mygostyle.Dynamic(func() mygostyle.Attr {
		a.watchRevision.Get()
		if sym == a.symbol {
			return mygostyle.Hover(mygostyle.Background(k.sel))
		}
		return mygostyle.Hover(mygostyle.Background(k.sel.Alpha(0.55)))
	}))
	ui.Watch(func() string { a.watchRevision.Get(); return a.reveal }, func(reveal, _ string) {
		if reveal == sym {
			row.ScrollIntoView(ui.ScrollIntoViewOptions{})
			a.reveal = ""
		}
	})
	row.Children(func() {
		ui.Row().Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center)).Children(func() {
			a.symIcon(sym, 24)
			ui.Column().Style(mygostyle.Grow(1), mygostyle.MinWidth(0)).Children(func() {
				ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(2), mygostyle.Align(mygostyle.Start)).Children(func() {
					ui.RichText(func() {
						ui.Text(base).Style(mygostyle.FontSize(14), mygostyle.FontWeight(600), mygostyle.TextColor(k.text))
						ui.Text(head).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))
					}).
						Style(mygostyle.Shrink(1), mygostyle.MinWidth(0), mygostyle.SingleLine(true))
					if in.Delay > 0 { // TradingView's D, high beside the name

						ui.Text("D").Style(mygostyle.FontSize(9), mygostyle.FontWeight(700), mygostyle.TextColor(k.amber), mygostyle.NoShrink(true), mygostyle.SingleLine(true))
					}
				})

				if sub != "" {
					ui.Text(sub).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true), mygostyle.MinWidth(0))
				}
			})
		})
		type values struct {
			price, move, pct, vol string
			ink                   mygostyle.Color
		}
		day := modelValue(a, func() dayOpen { return a.dayOpens[sym] })
		quote := ui.NewMemo(func() values {
			day.Get()
			a.watchRevision.Get()
			q, hasQ := a.quotes[sym]
			price, move, pct, vol, col := "—", "", "", "", t.TextMuted
			if hasQ && q.QuoteVolume > 0 {
				vol = formatVolume(q.QuoteVolume)
			}
			if hasQ {
				price = a.commaPrice(sym, q.Last)
				if chg, ok := a.change(sym, q); ok { // from when the day began
					move, pct, col = a.signedPrice(sym, q.Last-q.Last/(1+chg)), fmt.Sprintf("%+.2f%%", chg*100), k.move(chg)
				}
			}
			return values{price, move, pct, vol, col}
		})
		for _, n := range nums {
			cell := func(s func() string, size float32, ink func() mygostyle.Color) ui.Element {
				return ui.Text(s).Style(mygostyle.FontSize(size), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(ink), mygostyle.Width(n.w), mygostyle.NoShrink(true), mygostyle.TextAlign(mygostyle.End), mygostyle.SingleLine(true))
			}
			switch n.key {
			case "last":
				cell(func() string { return quote.Get().price }, 14, func() mygostyle.Color { return k.text }).Style(mygostyle.FontWeight(500))
			case "chg":
				cell(func() string { return quote.Get().move }, 13, func() mygostyle.Color { return quote.Get().ink })
			case "pct":
				cell(func() string { return quote.Get().pct }, 13, func() mygostyle.Color { return quote.Get().ink }).Style(mygostyle.FontWeight(500))
			case "vol":
				cell(func() string { return quote.Get().vol }, 13, func() mygostyle.Color { return t.TextMuted })
			}
		}
		a.flagRibbon(k, sym, hovered)
		ui.Show(hovered, func() {
			remove := ui.ButtonBase().Key("watch-del-"+sym).Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Right(2), mygostyle.Top((quoteRowH-20)/2), mygostyle.Width(18), mygostyle.Height(20), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(4), mygostyle.Cursor(mygostyle.CursorPointer)).Label(lang.F("移出自选 %s", base)).Tooltip(lang.T("移出自选"))
			remove.Style(mygostyle.Hover(mygostyle.Background(k.chosen))).Group().OnClick(func() { a.unwatch(sym) }).Children(func() {
				ui.Icon(clearIcon).Style(mygostyle.Width(12), mygostyle.Height(12), mygostyle.TextColor(t.TextMuted), mygostyle.GroupHover(mygostyle.TextColor(t.Text)))
			})
		})
	})
}

// flagRibbon is a watchlist row's flag, on its left edge as TradingView's:
// in its color while the market wears one, a click taking it off; faint
// while the pointer is on a row without, a click putting the red one on. It
// reports a click.
func (a *application) flagRibbon(k palette, sym string, hovered *ui.Signal[bool]) {
	flag := ui.NewMemo(func() string { a.watchRevision.Get(); return a.set.Flags[sym] })
	ui.Show(func() bool { return hovered.Get() || flag.Get() != "" }, func() {
		label := func() string {
			if f, ok := flagColorOf(flag.Get()); ok {
				return lang.F("清除%s", lang.T(f.label))
			}
			return lang.T("加红旗")
		}
		b := ui.ButtonBase().Key("flag-"+sym).Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Left(0), mygostyle.Top((quoteRowH-20)/2), mygostyle.Width(14), mygostyle.Height(20), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Cursor(mygostyle.CursorPointer)).Label(label).Tooltip(label)
		b.Group().OnClick(func() {
			key := flagColors[0].key
			if flag.Peek() != "" {
				key = ""
			}
			a.setFlag(sym, key)
		}).Children(func() {
			ui.Icon(flagIcon).Style(mygostyle.Width(10), mygostyle.Height(14), mygostyle.TextColor(func() mygostyle.Color {
				if f, ok := flagColorOf(flag.Get()); ok {
					return f.color
				}
				return k.muted.Alpha(0.5)
			}), mygostyle.Dynamic(func() mygostyle.Attr {
				if f, ok := flagColorOf(flag.Get()); ok {
					return mygostyle.GroupHover(mygostyle.TextColor(f.color))
				}
				return mygostyle.GroupHover(mygostyle.TextColor(flagColors[0].color.Alpha(0.75)))
			}))
		})
	})
}

// watchToggle is the symbol search's button that watches a market, or
// takes it off the watchlist, a tick showing it is on. It reports a click.
func (a *application) watchToggle(t *ui.Theme, k palette, sym string) ui.Element {
	on := modelValue(a, func() bool { return a.watched(sym) })
	label := func() string {
		if on.Get() {
			return lang.T("已在自选，点一下移出")
		}
		return lang.T("加入自选")
	}
	b := ui.ButtonBase().Key("watch-toggle-"+sym).Style(mygostyle.Width(36), mygostyle.Height(36), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(18), mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.Hover(mygostyle.Background(k.line.Alpha(0.6)))).Label(label).Tooltip(label)
	return b.Children(func() {
		ui.DynamicOn(on.Get, func(on bool) {
			icon, col := plusIcon, t.Text
			if on {
				icon, col = checkIcon, k.accent
			}
			ui.Icon(icon).Style(mygostyle.Width(16), mygostyle.Height(16), mygostyle.TextColor(col))
		})
	})
}

// priceText is a price in a list: at the market's step once known, else as
// short as it goes.
func (a *application) priceText(sym string, p float64) string {
	if tick := a.tick(sym); tick > 0 {
		return formatPrice(p, decimals(tick))
	}
	return strconv.FormatFloat(p, 'f', -1, 64)
}

// commaPrice is priceText with its thousands apart, as the watchlist, the
// top bar and the market's detail read: 80,076.68.
func (a *application) commaPrice(sym string, p float64) string { return commas(a.priceText(sym, p)) }

// signedPrice is a move in price, signed: +7.22, -214.50.
func (a *application) signedPrice(sym string, d float64) string {
	if d < 0 {
		return "-" + a.commaPrice(sym, -d)
	}
	return "+" + a.commaPrice(sym, d)
}

// commas puts a comma between each three digits of a number's whole part.
func commas(s string) string {
	sign := ""
	if s != "" && (s[0] == '-' || s[0] == '+') {
		sign, s = s[:1], s[1:]
	}
	whole, frac, dot := strings.Cut(s, ".")
	if len(whole) <= 3 || strings.ContainsAny(whole, "eE") {
		return sign + s
	}
	var b strings.Builder
	b.WriteString(sign)
	for i := range len(whole) {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteByte(whole[i])
	}
	if dot {
		b.WriteString("." + frac)
	}
	return b.String()
}

// sortBy is how the watchlist's sections are sorted: by col ("sym", "last",
// "chg", "pct"), high to low when desc; "" as dragged.
type sortBy struct {
	Col  string `json:",omitempty"`
	Desc bool   `json:",omitempty"`
}

// next is the sort after a click on col's name: high to low, low to high,
// then as dragged.
func (s sortBy) next(col string) sortBy {
	switch {
	case s.Col != col:
		return sortBy{col, true}
	case s.Desc:
		return sortBy{col, false}
	}
	return sortBy{}
}
