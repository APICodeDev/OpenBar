package main

import (
	"bytes"
	"errors"
	"image/png"
	"runtime"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
)

// The chart types' icons, by style.Type.
var chartTypeIcons = map[string]*ui.SVG{
	"":          candleIcon,
	"hollow":    svg("<path d='M5 1.5v3M5 11v3.5M11 3v3M11 10.5V13'/><rect x='3' y='4.5' width='4' height='6.5' rx='.6'/><rect x='9' y='6' width='4' height='4.5' rx='.6'/>"),
	"heikin":    svg("<path d='M3.5 7v2M8 4v2M12.5 1.5v2'/><rect x='2' y='9' width='3' height='4.5' rx='.5' fill='currentColor'/><rect x='6.5' y='6' width='3' height='5' rx='.5' fill='currentColor'/><rect x='11' y='3.5' width='3' height='5' rx='.5' fill='currentColor'/>"),
	"renko":     svg("<rect x='2' y='9' width='4' height='4.5' rx='.4' fill='currentColor'/><rect x='6' y='4.5' width='4' height='4.5' rx='.4' fill='currentColor'/><rect x='10' y='9' width='4' height='4.5' rx='.4'/>"),
	"bars":      svg("<path d='M5 2v12M3 5h2M5 11h2M11 3v10M9 9h2M11 5h2'/>"),
	"line":      svg("<path d='M1.5 12l4-5 3 3 6-7'/>"),
	"area":      svg("<path d='M1.5 12l4-5 3 3 6-7v11.5h-13z' fill='currentColor' opacity='.25' stroke='none'/><path d='M1.5 12l4-5 3 3 6-7'/>"),
	"footprint": svg("<path d='M4 1.5v13'/><rect x='6.5' y='3' width='8' height='10' rx='.6'/><path d='M10.5 3v10M6.5 6.3h8M6.5 9.7h8'/>"),
	"baseline":  svg("<path d='M1.5 8.5h1.5M5 8.5h1.5M8.5 8.5h1.5M12 8.5h2.5' opacity='.55'/><path d='M1.5 8.5 5 3 8.5 8.5z' fill='currentColor' opacity='.25' stroke='none'/><path d='M8.5 8.5 11.5 13 14.5 8.5z' fill='currentColor' opacity='.18' stroke='none'/><path d='M1.5 8.5 5 3l3.5 5.5 3 4.5 3-4.5'/>"),
}

var (
	compareIcon    = svg("<circle cx='8' cy='8' r='5.8'/><path d='M8 5v6M5 8h6'/>")
	undoIcon       = svg("<path d='M5 3.5 2 6.5l3 3'/><path d='M2 6.5h7.5a3.5 3.5 0 0 1 0 7H7'/>")
	redoIcon       = svg("<path d='M11 3.5l3 3-3 3'/><path d='M14 6.5H6.5a3.5 3.5 0 0 0 0 7H9'/>")
	cameraIcon     = svg("<path d='M2 5.5a1 1 0 0 1 1-1h2l1-1.5h4l1 1.5h2a1 1 0 0 1 1 1V12a1 1 0 0 1-1 1H3a1 1 0 0 1-1-1z'/><circle cx='8' cy='8.5' r='2.3'/>")
	saveIcon       = svg("<path d='M8 2v8M4.5 6.5 8 10l3.5-3.5M2.5 11v2.5h11V11'/>")
	toolsIcon      = svg("<rect x='2' y='5' width='12' height='8.5' rx='1.5'/><path d='M5.5 5V3.5a1 1 0 0 1 1-1h3a1 1 0 0 1 1 1V5M2 8.8h12M7 8.8v1.6h2V8.8'/>")
	marketMapIcon  = svg("<rect x='2' y='2' width='12' height='12' rx='1.5'/><path d='M8 2v12M8 8.5h6M2 10h6M11 8.5V14'/>")
	screenerIcon   = svg("<circle cx='8' cy='8' r='5.8'/><circle cx='8' cy='8' r='2.6'/><path d='M8 8l4-3.2'/>")
	strategyIcon   = svg("<path d='M2.5 12.5 6 8.5l2.8 2.2L13.5 4.5'/><path d='M10.5 4.5h3v3'/>")
	liveTradeIcon  = svg("<path d='M9.2 1.5 3.4 8.8h3.5L6.4 14.5 12.6 7.1H9.1z'/>")
	exchangeAPIcon = svg("<circle cx='5' cy='5.2' r='2.7'/><path d='M6.9 7.1 13.2 13.4M10.2 10.2l1.7-1.7M12 12l1.6-1.6'/>")
)

func popupButtonStyle(k palette, open func() bool) s.Attr {
	return s.Dynamic(func() s.Attr {
		if open() {
			return s.Background(k.chosen)
		}
		return s.Hover(s.Background(k.hover))
	})
}

// chartTypeButton shows the chart type's icon, and a menu of them all.
func (a *application) chartTypeButton(t *ui.Theme, k palette) {
	st := &a.set.Chart
	b := ui.ButtonBase().Key("chart-type").Style(s.Width(32), s.Height(28), s.NoShrink(true), s.Margin(0, 2, 0, 6), s.Align(s.Center), s.Justify(s.Center), s.Radius(4), s.Cursor(s.CursorPointer)).
		Label(lang.T("图表类型")).Tooltip(lang.T("图表类型"))
	open := a.popup(&a.typeMenu)
	b.Style(popupButtonStyle(k, open.Get))
	icon := chartTypeIcons[st.Type]
	if icon == nil {
		icon = candleIcon
	}
	b.Children(func() {
		ui.Icon(icon).Style(s.Width(18), s.Height(18), s.TextColor(t.Text))
	})
	b.OnClick(func() {
		a.setPopup(&a.typeMenu, !a.typeMenu)
	})
	ui.Popover(b, open, func(panel ui.Element) {
		ui.Column().Style(s.Width(184), s.Padding(4), s.Gap(2)).Children(func() {
			_, hasTrades := a.tradesOf(a.symbol)
			for _, o := range chartTypes {
				chosen := st.Type == o.key
				off := o.key == "footprint" && !hasTrades
				row := ui.Row().Key("chart-type-"+o.key).Style(s.Width(s.Fill), s.Height(32), s.Padding(0, 10), s.Gap(10), s.Align(s.Center), s.Radius(4), s.Cursor(s.CursorPointer)).Label(lang.T(o.label))
				col := t.Text
				switch {
				case off:
					row.Style(s.Cursor(s.CursorDefault)).Tooltip(lang.T("足迹图目前只支持币安现货和永续")).AccessDisabled(true)
					col = t.TextMuted.Alpha(0.6)
				case chosen:
					row.Style(s.Background(k.chosen))
					col = k.accent
				default:
					row.Style(s.Hover(s.Background(k.hover)))
				}
				row.Children(func() {
					ui.Icon(chartTypeIcons[o.key]).Style(s.Width(16), s.Height(16), s.TextColor(col))
					ui.Text(lang.T(o.label)).Style(s.FontSize(13), s.TextColor(col), s.Grow(1), s.SingleLine(true))
					if chosen {
						ui.Icon(checkIcon).Style(s.Width(14), s.Height(14), s.TextColor(col))
					}
				})
				row.OnClick(func() {
					if !off {
						a.setPopup(&a.typeMenu, false)
						st.Type = o.key
						a.save()
					}
				})
			}
		})
	})
}

// currentWatchButton watches the chart's market, or takes it off: the star
// beside its name on the top bar.
func (a *application) currentWatchButton(t *ui.Theme, k palette) {
	state := modelValue(a, func() bool { return a.watched(a.symbol) })
	ui.DynamicOn(state.Get, func(watched bool) {
		label, icon, ink := lang.T("将当前品种加入自选"), starIcon, t.TextMuted
		if watched {
			label, icon, ink = lang.T("将当前品种移出自选"), starFillIcon, k.amber
		}
		shortcut := "Alt+W"
		if runtime.GOOS == "darwin" {
			shortcut = "⌥W"
		}
		b := ui.ButtonBase().Key("watch-current").Style(s.Width(24), s.Height(24), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Radius(4), s.Cursor(s.CursorPointer)).Label(label).Tooltip(label + " (" + shortcut + ")").AccessSelected(watched)
		b.Group().Style(s.Hover(s.Background(k.hover)))
		b.Children(func() {
			ui.Icon(icon).Style(s.Width(15), s.Height(15), s.TextColor(ink))
		}).OnClick(func() {
			a.toggleWatchCurrent()
		})
	})
}

// toolsButton opens a compact popover menu of power tools (Order Book,
// Technical Screener, Strategy Tester, Chart Notes, CSV Export, Local AI API)
// without crowding the top bar.
func (a *application) toolsButton(t *ui.Theme, k palette) {
	b := ui.ButtonBase().Key("tools").Style(s.Width(32), s.Height(28), s.NoShrink(true), s.Margin(0, 4, 0, 2), s.Align(s.Center), s.Justify(s.Center), s.Radius(4), s.Cursor(s.CursorPointer)).
		Label(lang.T("工具")).Tooltip(lang.T("工具：盘口深度、技术扫描器、市场热力图、策略回测、交易笔记"))
	open := a.popup(&a.toolsMenu)
	active := modelValue(a, func() bool {
		return a.set.OrderBook || a.set.GEX || a.scr.Open || a.mkt.Open || a.stratOpen || a.notesOpen || a.set.Paper.On || a.trading.Open || a.realTrade.On
	})
	selected := func() bool { return open.Get() || active.Get() }
	b.Style(popupButtonStyle(k, selected))
	b.Children(func() {
		ui.Icon(toolsIcon).Style(s.Width(17), s.Height(17), s.TextColor(func() s.Color {
			if selected() {
				return k.accent
			}
			return t.Text
		}))
	})
	b.OnClick(func() {
		a.setPopup(&a.toolsMenu, !a.toolsMenu)
	})
	ui.Popover(b, open, func(panel ui.Element) {
		type toolItem struct {
			key, label, shortcut string
			icon                 *ui.SVG
			active               bool
			count                int
			dot                  bool
			sepBefore            bool
			do                   func()
		}
		items := []toolItem{
			{key: "tool-orderbook", label: "盘口深度", shortcut: "Alt+D", icon: orderBookIcon, active: a.set.OrderBook, do: a.toggleOrderBook},
			{key: "tool-gex", label: "期权 Gamma（GEX）", icon: gexIcon, active: a.set.GEX, do: a.toggleGEX},
			{key: "tool-screener", label: "技术扫描器", shortcut: "Alt+S", icon: screenerIcon, active: a.scr.Open, do: a.openScreener},
			{key: "tool-market-map", label: "市场热力图", shortcut: "Alt+H", icon: marketMapIcon, active: a.mkt.Open, do: a.openMarketMap},
			{key: "tool-strategy", label: "策略回测", shortcut: "Alt+B", icon: strategyIcon, active: a.stratOpen, do: func() { a.openStrategyTester(0) }},
			{key: "tool-notes", label: "交易笔记", shortcut: "Alt+N", icon: notesIcon, active: a.notesOpen, count: a.notesCount(a.symbol), do: a.openNotes},
			{key: "tool-real-trading", label: "真实交易", icon: liveTradeIcon, active: a.realTrade.On, do: a.toggleRealTrading},
			{key: "tool-paper", label: "模拟交易", icon: paperIcon, active: a.set.Paper.On, do: a.togglePaper},
			{key: "tool-exchange-trading", label: "交易所 API", icon: exchangeAPIcon, active: a.trading.Open, do: a.openTrading},
			{key: "tool-csv", label: "导出 CSV 数据…", icon: csvIcon, sepBefore: true, do: func() { a.post(a.exportCSV) }},
			{key: "tool-api", label: "本地 AI / API", icon: apiIcon, dot: a.api != nil, do: func() { a.openSettingsPage("本地接口") }},
		}
		ui.Column().Style(s.Width(244), s.Padding(4), s.Gap(2)).Children(func() {
			for _, it := range items {
				if it.sepBefore {
					ui.Box().Style(s.Height(1), s.Margin(2, 6), s.Background(k.line))
				}
				row := ui.Row().Key(it.key).Style(s.Width(s.Fill), s.Height(32), s.Padding(0, 10), s.Gap(10), s.Align(s.Center), s.Radius(4), s.Cursor(s.CursorPointer)).Label(lang.T(it.label))
				ink := t.Text
				switch {
				case it.active:
					row.Style(s.Background(k.chosen))
					ink = k.accent
				default:
					row.Style(s.Hover(s.Background(k.hover)))
				}
				row.Children(func() {
					ui.Icon(it.icon).Style(s.Width(16), s.Height(16), s.TextColor(ink))
					ui.Text(lang.T(it.label)).Style(s.FontSize(13), s.TextColor(ink), s.Grow(1), s.SingleLine(true))
					if it.count > 0 {
						pill(strconv.Itoa(it.count), k.accent, 16)
					}
					if it.dot {
						ui.Box().Style(s.Width(7), s.Height(7), s.Radius(3.5), s.NoShrink(true), s.Background(paletteFor(t.Dark).up))
					}
					if it.active {
						ui.Icon(checkIcon).Style(s.Width(14), s.Height(14), s.TextColor(ink))
					}
					if it.shortcut != "" {
						ui.Text(it.shortcut).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(t.TextMuted), s.NoShrink(true), s.SingleLine(true))
					}
				})
				row.OnClick(func() {
					a.setPopup(&a.toolsMenu, false)
					it.do()
				})
			}
		})
	})
}

// undoButtons are 撤销 and 重做 for the drawings, as the keys and the
// chart's menu do them, faint with nothing to take back or do again.
func (a *application) undoButtons(t *ui.Theme, k palette) {
	ui.Row().Style(s.NoShrink(true), s.Gap(2), s.Margin(0, 6, 0, 0), s.Align(s.Center)).Children(func() {
		for _, o := range []struct {
			key, label, tip string
			icon            *ui.SVG
			none            bool
			do              func()
		}{
			{"undo", "撤销画线", lang.F("撤销画线（%sZ）", cmdKey), undoIcon, len(a.undo) == 0, a.undoDrawings},
			{"redo", "重做画线", lang.T("重做画线"), redoIcon, len(a.redo) == 0, a.redoDrawings},
		} {
			b := ui.ButtonBase().Key(o.key).Style(s.Width(28), s.Height(28), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Radius(4)).Label(lang.T(o.label)).Tooltip(o.tip)
			ink := t.TextMuted
			if o.none {
				b.Disabled(true)
				ink = ink.Alpha(0.4)
			} else {
				b.Style(s.Cursor(s.CursorPointer))
				b.Style(s.Hover(s.Background(k.hover)))
			}
			b.Children(func() {
				ui.Icon(o.icon).Style(s.Width(17), s.Height(17), s.TextColor(ink))
			})
			b.OnClick(func() {
				if !o.none {
					o.do()
					a.save()
				}
			})
		}
	})
}

// snapshotButton, by the watchlist's, copies the chart as a picture or
// saves it to a file, as TradingView's camera does.
func (a *application) snapshotButton(t *ui.Theme, k palette) {
	b := ui.ButtonBase().Key("snapshot").Style(s.Width(32), s.Height(32), s.NoShrink(true), s.Margin(0, 4, 0, 0), s.Align(s.Center), s.Justify(s.Center), s.Radius(6), s.Cursor(s.CursorPointer)).
		Label(lang.T("图表截图")).Tooltip(lang.T("图表截图"))
	open := a.popup(&a.shotMenu)
	b.Style(popupButtonStyle(k, open.Get))
	b.Children(func() {
		ui.Icon(cameraIcon).Style(s.Width(19), s.Height(19), s.TextColor(t.TextMuted))
	})
	b.OnClick(func() {
		a.setPopup(&a.shotMenu, !a.shotMenu)
	})
	ui.Popover(b, open, func(panel ui.Element) {
		ui.Column().Style(s.Width(212), s.Padding(4), s.Gap(2)).Children(func() {
			menuItem(k, "shot-copy", copyIcon, lang.T("复制图表图片")).OnClick(func() {
				a.setPopup(&a.shotMenu, false)
				a.post(a.copySnapshot)
			})
			menuItem(k, "shot-save", saveIcon, lang.T("保存图表图片…")).OnClick(func() {
				a.setPopup(&a.shotMenu, false)
				a.post(a.saveSnapshot)
			})
			menuItem(k, "shot-csv", csvIcon, lang.T("导出 CSV 数据…")).OnClick(func() {
				a.setPopup(&a.shotMenu, false)
				a.post(a.exportCSV)
			})
		})
	})
}

func (a *application) copySnapshot() {
	data, err := a.snapshot()
	if err == nil {
		err = a.copyImage(data)
	}
	if err != nil {
		a.notify(lang.F("图表图片没复制上：%s", err), "")
		return
	}
	a.notify(lang.T("已复制图表图片到剪贴板"), "")
}

func (a *application) saveSnapshot() {
	data, err := a.snapshot()
	if err != nil {
		a.notify(lang.F("图表图片没保存上：%s", err), "")
		return
	}
	cl := a.activeCell()
	sym := strings.NewReplacer(":", "-", "/", "-").Replace(cl.symbol)
	name := sym + "-" + cl.interval + "-" + time.Now().In(a.set.Chart.loc()).Format("20060102-150405") + ".png"
	switch path, err := a.saveImage(name, data); {
	case err != nil:
		a.notify(lang.F("图表图片没保存上：%s", err), "")
	case path != "":
		a.notify(lang.F("已保存图表图片：%s", path), "")
	}
}

// snapshot is the chart the toolbar acts on as a PNG at twice its size,
// drawn again as it shows, without the pointer's crosshair, its market and
// bar size written in its top left corner.
func (a *application) snapshot() ([]byte, error) {
	cl := a.activeCell()
	r := cl.bounds
	if r.W < 1 || r.H < 1 || len(cl.bars) == 0 {
		return nil, errors.New(lang.T("图表还没画出来"))
	}
	k := a.pal
	img := ui.Render(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Draw(func(p *ui.Painter, rr ui.Rect) {
			a.on(cl, func() {
				a.drawChart(p, rr, k, -1, -1, false, nil)
				base, quote := a.names(a.symbol)
				iv, _ := intervalOf(a.interval)
				title := span(base+suffix(quote)+" · "+iv.name()+" · "+venue(a.symbol), 13, k.text, 600)

				w, h := paintTextSize(p, 0, title)
				p.Fill(ui.Rect{X: rr.X + 8, Y: rr.Y + 6, W: w + 12, H: h + 6}, a.set.Chart.Background.or(k.bg).Alpha(0.85), 4)
				p.RichText(rr.X+14, rr.Y+9, 0, title)
			})
		})
	}, int(r.W), int(r.H), 2)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
