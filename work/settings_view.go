package main

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// The settings dialog, after TradingView's: its pages on the left, a page's
// rows on the right. What changes shows on the chart at once; 确认 keeps it,
// 取消, Escape or a click beside the dialog puts it back as it was.

var (
	gearIcon  = svg("<path d='M13.5 5H8M8 11H2.5'/><circle cx='5' cy='5' r='2.2'/><circle cx='11' cy='11' r='2.2'/>")
	lookIcon  = svg("<circle cx='8' cy='8' r='5.5'/><path d='M8 2.5a5.5 5.5 0 0 1 0 11z' fill='currentColor'/>")
	scaleIcon = svg("<path d='M2.5 2v11.5H14'/><path d='m5 10 3-3 2 2 3.5-4.5'/>")
	chartIcon = svg("<rect x='2.5' y='2.5' width='11' height='11' rx='1.5'/><path d='M2.5 8h11M8 2.5v11'/>")
	dataIcon  = svg("<path d='M3 4.5c0-1.2 2.5-2 5-2s5 .8 5 2-2.5 2-5 2-5-.8-5-2z'/><path d='M3 4.5v3c0 1.2 2.5 2 5 2s5-.8 5-2v-3'/><path d='M3 7.5v3c0 1.2 2.5 2 5 2s5-.8 5-2v-3'/>")
	syncIcon  = svg("<path d='M13 6.5A5 5 0 0 0 3.6 5M3 9.5A5 5 0 0 0 12.4 11'/><path d='M3.5 2.5V5H6M12.5 13.5V11H10'/>")
	aboutIcon = svg("<circle cx='8' cy='8' r='6'/><path d='M8 7.3v3.9'/><circle cx='8' cy='5.1' r='.5' fill='currentColor'/>")
	tradeIcon = svg("<path d='M2.5 12.5 6 8.5l2.8 2.2L13.5 4.5'/><path d='M10.5 4.5h3v3'/><path d='M2.5 14.5h11'/>")
)

// settingsPages are the settings' pages; style is a page of the chart's
// style, the one 恢复默认 puts back.
var settingsPages = []struct {
	label string
	icon  *ui.SVG
	build func(a *application, t *ui.Theme, k palette)
	style bool
}{
	{"外观", lookIcon, (*application).lookPage, true},
	{"K线", candleIcon, (*application).candlesPage, true},
	{"图表", chartIcon, (*application).chartPage, true},
	{"坐标", scaleIcon, (*application).scalesPage, true},
	{"数据源", dataIcon, (*application).dataPage, false},
	{"本地接口", apiIcon, (*application).apiPage, false},
	{"同步", syncIcon, (*application).syncPage, false},
	{"交易", tradeIcon, (*application).tradePage, false},
	{"关于", aboutIcon, (*application).aboutPage, false},
}

// choice is the field handle retained by the position model.
type choice[T comparable] struct{}

func (a *application) openSettings() {
	defer a.publishUI()
	a.before, a.editing, a.dialog = a.set.Chart, true, true
	a.oandaBefore = a.set.Oanda
	a.beforeTq = [2]string{a.set.TqUser, a.set.TqPass}
	a.beforeAPI, a.beforeAPIPort = a.set.LocalAPI, a.set.LocalAPIPort
	a.apiPortInput = strconv.Itoa(localAPIPort(a.set.LocalAPIPort))
	c := a.set.OrderConfirm
	a.confirmAll, a.confirmBuy, a.confirmSell = !c.SkipAll, !c.SkipBuy, !c.SkipSell
	a.confirmClose, a.confirmStop, a.confirmCancel = !c.SkipClose, !c.SkipStop, !c.SkipCancel
	a.signalHookBefore, a.signalWebhookBefore, a.signalMessageBefore = a.set.AutoTrade.SignalHook, a.set.AutoTrade.SignalWebhook, a.set.AutoTrade.SignalMessage
	a.langBefore = a.lang.chosen()
}

// openSettingsPage opens the settings on the page labeled label.
func (a *application) openSettingsPage(label string) {
	defer a.publishUI()
	a.openSettings()
	for i, pg := range settingsPages {
		if pg.label == label {
			a.page = i
			return
		}
	}
}

// closeSettings keeps the settings, or puts back what they were.
func (a *application) closeSettings(keep bool) {
	defer a.publishUI()
	a.editing, a.dialog = false, false
	if keep {
		if port, ok := validatePortInput(a.apiPortInput); ok {
			if port == defaultLocalAPIPort && a.beforeAPIPort == 0 {
				a.set.LocalAPIPort = 0
			} else {
				a.set.LocalAPIPort = port
			}
		} else {
			a.set.LocalAPIPort = a.beforeAPIPort
			a.apiPortInput = strconv.Itoa(localAPIPort(a.beforeAPIPort))
			a.notify(lang.T("API 端口无效（需为 1024–65535），已保留原端口"), "")
		}
		if a.set.Chart.Scale != a.before.Scale {
			a.clearCompareAutoPct()
		}
		a.set.OrderConfirm = orderConfirmSettings{
			SkipAll: !a.confirmAll, SkipBuy: !a.confirmBuy, SkipSell: !a.confirmSell,
			SkipClose: !a.confirmClose, SkipStop: !a.confirmStop, SkipCancel: !a.confirmCancel,
		}
		a.save()
		if a.set.Oanda != a.oandaBefore {
			a.applyOanda()
		}
		a.syncLocalAPI()
		if [2]string{a.set.TqUser, a.set.TqPass} != a.beforeTq {
			a.tq.SetLogin(a.set.TqUser, a.set.TqPass)
			for _, cl := range a.allCells() { // their charts, failed for the account, load again
				if market.IsCnFuture(cl.symbol) {
					a.on(cl, func() { a.open(cl.symbol, cl.interval) })
				}
			}
		}
	} else {
		if a.set.Chart.Theme != a.before.Theme {
			applyTheme(a.before.Theme)
		}
		a.set.Chart = a.before
		a.set.Oanda = a.oandaBefore
		a.set.TqUser, a.set.TqPass = a.beforeTq[0], a.beforeTq[1]
		a.set.LocalAPI, a.set.LocalAPIPort = a.beforeAPI, a.beforeAPIPort
		a.apiPortInput = strconv.Itoa(localAPIPort(a.set.LocalAPIPort))
		a.set.AutoTrade.SignalHook, a.set.AutoTrade.SignalWebhook, a.set.AutoTrade.SignalMessage = a.signalHookBefore, a.signalWebhookBefore, a.signalMessageBefore
		if a.lang.chosen() != a.langBefore {
			a.lang.choose(a.langBefore)
		}
	}
}

// language is the language OpenBar shows, as the user chose it: "" follows
// the system's, else "zh-Hans" or "en". The app's is MyGo's, which keeps
// the choice for the next launches; ownLanguage stands in for it in tests.
type language struct {
	chosen func() string
	choose func(tag string)
}

func ownLanguage() language {
	var tag string
	return language{
		chosen: func() string { return tag },
		choose: func(t string) { tag = t; lang.Set(cmp.Or(t, "zh-Hans")) },
	}
}

// languages are those OpenBar speaks, each named in itself.
var languages = []option{{"", "跟随系统"}, {"zh-Hans", "简体中文"}, {"en", "English"}}

// gearButton opens the settings.
func (a *application) gearButton(t *ui.Theme, k palette) {
	b := ui.ButtonBase().Key("gear").Style(s.Width(32), s.Height(32), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Radius(6), s.Cursor(s.CursorPointer)).Label(lang.T("图表设置")).Tooltip(lang.T("图表设置"))
	b.Style(s.Hover(s.Background(k.hover)))
	b.Children(func() {
		ui.Icon(gearIcon).Style(s.Width(19), s.Height(19), s.TextColor(t.TextMuted))
	}).OnClick(func() {
		a.openSettings()
	})
}

func (a *application) settingsDialog(t *ui.Theme, k palette) {
	c := ui.Current()
	if a.editing && !a.dialog { // closed by Escape or a click beside it
		a.closeSettings(false)
	}
	if !a.dialog {
		return
	}
	page := modelValue(a, func() int { return a.page })
	revision := modelValue(a, func() int { return a.settingsRevision })
	wh := func() float32 { return min(680, c.Size().Get().Height-48) }
	dialogBase(&a.dialog, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Background(s.RGBA(0, 0, 0, 0.45)))

		panel.Style(s.Width(720), s.Height(wh), s.Radius(10), s.Background(k.bg), s.BorderWidth(1), s.BorderColor(k.line), s.Shadow(s.BoxShadow{Y: 12, Blur: 40, Color: s.RGBA(0, 0, 0, 0.35)})).Label(lang.T("图表设置"))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			dialogHeader(t, k, "设置", "关闭设置", func() { a.closeSettings(false) })
			ui.Row().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
				ui.Column().Style(s.Width(168), s.NoShrink(true), s.Height(s.Fill), s.Padding(4, 10, 0, 12), s.Gap(2)).Children(func() {
					ui.DynamicOn(page.Get, func(int) {
						for i, pg := range settingsPages {
							a.pageButton(t, k, i, pg.label, pg.icon)
						}
					})
				})
				ui.DynamicOn(func() [2]int { return [2]int{page.Get(), revision.Get()} }, func(state [2]int) {
					i := state[0]
					pg := settingsPages[i]
					ui.ScrollView().Key("settings-"+pg.label).Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0)).Children(func() {
						ui.Column().Style(s.Width(s.Fill), s.Padding(0, 28, 24, 16)).Children(func() {
							k := paletteFor(t.Dark)
							st := a.set.Chart
							k.up, k.down = st.Up.or(k.up), st.Down.or(k.down)
							pg.build(a, t, k.withInk(&st, st.Background.or(k.bg)))
						})
					})
				})
			})
			ui.Row().Style(s.Width(s.Fill), s.Height(64), s.NoShrink(true), s.Padding(0, 20), s.Gap(10), s.Align(s.Center), s.BorderColor(k.line), s.BorderWidth(1, 0, 0, 0)).Children(func() {
				ui.Show(func() bool { return settingsPages[page.Get()].style }, func() {
					ui.Button(lang.T("恢复默认")).OnClick(func() {
						theme := a.set.Chart.Theme
						a.set.Chart = defaultStyle()
						a.set.Chart.Theme = theme
						a.settingsRevision++
						a.publishUI()
					})
				})
				ui.Box().Style(s.Grow(1))
				ui.Button(lang.T("取消")).OnClick(func() {
					a.closeSettings(false)
				})
				ui.PrimaryButton(lang.T("确认")).OnClick(func() {
					a.closeSettings(true)
				})
			})
		})
	}, func() { a.closeSettings(false) })
}

func (a *application) pageButton(t *ui.Theme, k palette, i int, label string, icon *ui.SVG) {
	key, label := label, lang.T(label)
	b := ui.Row().Key("page-"+key).Style(s.Width(s.Fill), s.Height(36), s.Padding(0, 10), s.Gap(10), s.Align(s.Center), s.Radius(6), s.Cursor(s.CursorPointer)).Label(label)
	col, weight := t.Text, 400
	switch {
	case i == a.page:
		b.Style(s.Background(k.field))
		weight = 600
	default:
		b.Style(s.Hover(s.Background(k.hover)))
	}
	b.Children(func() {
		ui.Icon(icon).Style(s.Width(16), s.Height(16), s.TextColor(col))
		ui.Text(label).Style(s.FontSize(13), s.FontWeight(s.Weight(weight)), s.TextColor(col), s.SingleLine(true))
	})
	b.OnClick(func() {
		a.page = i
		a.publishUI()
	})
}

// The helpers below take what they say in Chinese, as their keys, and say
// it in the language shown.

func section(t *ui.Theme, title string) {
	ui.Text(lang.T(title)).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(t.Text), s.Padding(22, 0, 6, 0))
}

// noteW is how wide a page's notes run, the width of its rows.
const noteW = 480

// sectionNote says what a section is for, under its title.
func sectionNote(t *ui.Theme, title string) {
	ui.Text(lang.T(title)).Style(s.FontSize(12), s.TextColor(t.TextMuted), s.MaxWidth(noteW), s.Padding(0, 0, 8, 0))
}

// checkW is how far a dependent check box sits under the one that controls it.
const checkW = 24

// row is a setting: its name, and the controls beside it.
func row(name string, controls func()) {
	ui.Row().Style(s.Width(s.Fill), s.MinHeight(40), s.Gap(12), s.Align(s.Center)).Children(func() {
		ui.Text(lang.T(name)).Style(s.FontSize(13), s.Width(150), s.NoShrink(true))
		ui.Row().Style(s.Grow(1), s.Gap(8), s.Align(s.Center)).Children(controls)
	})
}

// checkRow is a setting switched by a check box, with what else it takes
// beside it; with nothing else its name takes the row.
func (a *application) checkRow(on *bool, name string, controls func(), changed ...func()) {
	ui.Row().Style(s.Width(s.Fill), s.MinHeight(40), s.Gap(12), s.Align(s.Center)).Children(func() {
		onValue := ui.NewSignal(*on)
		box := ui.Checkbox(onValue, lang.T(name)).OnChange(func() {
			*on = onValue.Peek()
			for _, fn := range changed {
				fn()
			}
			a.publishUI()
			a.cell.repaintData()
		}).Key("check-" + name)
		if controls != nil {
			box.Style(s.Width(150), s.Shrink(0))
			ui.Row().Style(s.Grow(1), s.Gap(8), s.Align(s.Center)).Children(controls)
		}
	})
}

// dropdown is a drop-down of opts showing the one keyed cur; set takes what the
// user picks.
func (a *application) dropdown(key string, opts []option, cur string, set func(string)) ui.Element {
	selected := ui.NewSignal(lang.T(labelOf(opts, cur)))
	labels := make([]string, len(opts))
	for i, o := range opts {
		labels[i] = lang.T(o.label)
	}
	return ui.Select(selected, labels).OnChange(func() {
		if i := slices.Index(labels, selected.Peek()); i >= 0 {
			set(opts[i].key)
			a.publishUI()
			a.cell.repaintData()
		}
	}).Key(key).Style(s.Width(240)).Label(lang.T(key))
}

// well follows the effective color, including inherited defaults.
func (a *application) well(key string, read func() (s.Color, hexColor), set func(hexColor)) ui.Element {
	theme := ui.Current().Theme()
	current, _ := read()
	return a.drawingColorControl(theme, a.pal, key, current, set, false, read)
}

// upDown is a pair of color wells, for rising and for falling bars.
func (a *application) upDown(key string, up, down *hexColor, defaults func() (s.Color, s.Color)) {
	a.well(key+"涨", func() (s.Color, hexColor) { def, _ := defaults(); return up.or(def), *up }, func(h hexColor) { *up = h }).Label(lang.F("%s%s颜色", lang.T(key), lang.T("上涨"))).Tooltip(lang.T("上涨"))
	a.well(key+"跌", func() (s.Color, hexColor) { _, def := defaults(); return down.or(def), *down }, func(h hexColor) { *down = h }).Label(lang.F("%s%s颜色", lang.T(key), lang.T("下跌"))).Tooltip(lang.T("下跌"))
}

// lookPage is what the window looks like and speaks, the things looked for
// first: the theme, the language, the zoom and where the watchlist goes.
func (a *application) lookPage(t *ui.Theme, k palette) {
	st := &a.set.Chart
	section(t, "窗口")
	row("主题", func() {
		a.dropdown("主题", themes, st.Theme, func(v string) {
			st.Theme = v
			applyTheme(v)
		})
	})
	row("语言", func() { a.dropdown("语言", languages, a.lang.chosen(), a.lang.choose) })
	row("界面缩放", func() {
		a.dropdown("界面缩放", zooms, strconv.FormatFloat(a.uiZoom(), 'f', -1, 64), func(v string) { st.Zoom, _ = strconv.ParseFloat(v, 64) }).
			Tooltip(lang.T("整个窗口的文字、图标和图表一起放大缩小；也可以按 ⌘= 和 ⌘-，⌘0 回到实际大小"))
	})
	row("标签宽度", func() {
		cur := ""
		if st.TabWidth != 0 {
			cur = strconv.FormatFloat(st.TabWidth, 'f', -1, 64)
		}
		a.dropdown("标签宽度", tabWidths, cur, func(v string) { st.TabWidth, _ = strconv.ParseFloat(v, 64) }).
			Tooltip(lang.T("顶部每个标签的宽度；标签多到放不下时一起变窄，文字放不下以省略号结尾"))
	})
	row("自选列表", func() {
		a.dropdown("自选列表", watchPlaces, st.Watchlist, func(v string) { st.Watchlist = v }).
			Tooltip(lang.T("搜索框和自选列表放在哪里；顶栏右边的按钮也能换，放在下方时拖它的上沿调高度"))
	})
}

// candlesPage is how the bars are drawn: their type, their colors, and what
// else goes with them.
func (a *application) candlesPage(t *ui.Theme, k palette) {
	st := &a.set.Chart
	section(t, "类型")
	row("图表类型", func() { a.dropdown("图表类型", chartTypes, st.Type, func(v string) { st.Type = v }) })
	ui.Show(modelValue(a, func() bool { return st.Type == "renko" }), func() {
		step := 0.01
		if len(a.bars) > 0 {
			step = max(math.Pow(10, -float64(a.chartDecimals(a.bars[len(a.bars)-1].C))), 1e-8)
		}
		row("砖块大小", func() {
			renkoBoxValue := ui.NewSignal(st.RenkoBox)
			ui.NumberInput(renkoBoxValue, 0, 1e12, step).OnChange(func() { st.RenkoBox = renkoBoxValue.Peek() }).Key("renko-box").Style(s.Width(170), s.NoShrink(true)).Label(lang.T("砖块大小"))
			ui.Text(lang.T("0 为自动 (ATR)")).Style(s.FontSize(12), s.TextColor(t.TextMuted), s.Grow(1), s.MinWidth(0))
		})
	})
	section(t, "颜色")
	row("快速配色", func() {
		def := paletteFor(t.Dark)
		ui.Button(lang.T("绿涨红跌")).OnClick(func() {
			st.colors(hexColor{}, hexColor{}, hexColor{})
			a.settingsRevision++
			a.publishUI()
			a.cell.repaintData()
		})
		ui.Button(lang.T("红涨绿跌")).OnClick(func() {
			st.colors(hexColor(def.down), hexColor(def.up), hexColor{})
			a.settingsRevision++
			a.publishUI()
			a.cell.repaintData()
		})
		ui.Button(lang.T("白涨黑跌")).OnClick(func() {
			st.mono(t.Dark)
			a.settingsRevision++
			a.publishUI()
			a.cell.repaintData()
		})
	})
	def := paletteFor(t.Dark)
	bodyColors := func() (s.Color, s.Color) { return def.up, def.down }
	barColors := func() (s.Color, s.Color) { return st.Up.or(def.up), st.Down.or(def.down) }
	a.checkRow(&st.Body, "实体", func() { a.upDown("实体", &st.Up, &st.Down, bodyColors) })
	a.checkRow(&st.Borders, "边框", func() { a.upDown("边框", &st.BorderUp, &st.BorderDown, barColors) })
	a.checkRow(&st.Wick, "影线", func() { a.upDown("影线", &st.WickUp, &st.WickDown, barColors) })
	row("折线和面积", func() {
		a.well("折线", func() (s.Color, hexColor) { return st.Line.or(k.accent), st.Line }, func(h hexColor) { st.Line = h })
	})
	// What reads on the chart in the up and down colors: the last price's
	// label and line, the legend, the top bar's price, the watchlist's moves.
	row("标签和文字", func() {
		a.dropdown("标签和文字", inkModes, st.Ink, func(v string) { st.Ink = v }).
			Tooltip(lang.T("价格标签、图例和涨跌数字用的颜色；实体颜色和背景太接近时，自动换成边框色"))
	})
	ui.Show(modelValue(a, func() bool { return st.Ink == "custom" }), func() {
		row("文字颜色", func() {
			a.upDown("文字", &st.InkUp, &st.InkDown, func() (s.Color, s.Color) {
				auto := *st
				auto.Ink = ""
				colors := def
				colors.up, colors.down = barColors()
				colors = colors.withInk(&auto, st.Background.or(colors.bg))
				return colors.upInk, colors.downInk
			})
		})
	})
	a.checkRow(&st.PrevClose, "按前收盘价着色", nil)

	section(t, "显示")
	a.checkRow(&st.Volume, "成交量", nil)
	row("价格精度", func() {
		a.dropdown("价格精度", precisions, strconv.Itoa(st.Precision), func(v string) { st.Precision, _ = strconv.Atoi(v) })
	})
	ui.Row().Style(s.Width(s.Fill), s.MinHeight(40), s.Align(s.Center)).Children(func() {
		clickIntradayValue := ui.NewSignal(st.ClickIntraday)
		ui.Checkbox(clickIntradayValue, lang.T("单击 K 线打开分时")).OnChange(func() { st.ClickIntraday = clickIntradayValue.Peek() }).Key("check-单击 K 线打开分时").
			Tooltip(lang.T("日线上双击一根 K 线总能打开那天的分时；勾上后单击也行"))
	})
}

// chartPage is the chart's own face: its background, lines, legend and
// margins.
func (a *application) chartPage(t *ui.Theme, k palette) {
	st := &a.set.Chart
	section(t, "背景和网格")
	row("背景", func() {
		a.well("背景", func() (s.Color, hexColor) { return st.Background.or(k.bg), st.Background }, func(h hexColor) { st.Background = h })
	})
	a.checkRow(&st.VertGrid, "垂直网格线", func() {
		a.well("垂直网格线颜色", func() (s.Color, hexColor) { return st.VertColor.or(k.grid), st.VertColor }, func(h hexColor) { st.VertColor = h })
	})
	a.checkRow(&st.HorzGrid, "水平网格线", func() {
		a.well("水平网格线颜色", func() (s.Color, hexColor) { return st.HorzColor.or(k.grid), st.HorzColor }, func(h hexColor) { st.HorzColor = h })
	})
	a.checkRow(&st.Breaks, "交易日分隔线", func() {
		a.well("分隔线颜色", func() (s.Color, hexColor) { return st.BreakColor.or(k.breaks()), st.BreakColor }, func(h hexColor) { st.BreakColor = h })
		a.dropdown("分隔线线型", crossStyles, st.BreakStyle, func(v string) { st.BreakStyle = v }).Style(s.Width(120))
		a.dropdown("分隔线粗细", lineWidths, strconv.Itoa(st.BreakWidth), func(v string) { st.BreakWidth, _ = strconv.Atoi(v) }).Style(s.Width(96))
	})
	row("十字光标", func() {
		a.well("十字光标颜色", func() (s.Color, hexColor) { return st.Cross.or(k.cross), st.Cross }, func(h hexColor) { st.Cross = h })
		a.dropdown("十字光标线型", crossStyles, st.CrossStyle, func(v string) { st.CrossStyle = v }).Style(s.Width(120))
	})
	a.checkRow(&st.Watermark, "水印", func() {
		a.well("水印颜色", func() (s.Color, hexColor) { return st.WatermarkColor.or(k.text.Alpha(0.07)), st.WatermarkColor }, func(h hexColor) { st.WatermarkColor = h })
		cur := ""
		if st.WatermarkSize != 0 {
			cur = strconv.FormatFloat(st.WatermarkSize, 'f', -1, 64)
		}
		a.dropdown("水印大小", watermarkSizes, cur, func(v string) { st.WatermarkSize, _ = strconv.ParseFloat(v, 64) }).Style(s.Width(96))
	})

	section(t, "图例")
	a.checkRow(&st.Title, "商品名称和周期", nil)
	if st.Title {
		ui.Row().Style(s.Width(s.Fill), s.MinHeight(34), s.Padding(0, 0, 0, checkW), s.Align(s.Center)).Children(func() {
			logoValue := ui.NewSignal(st.Logo)
			ui.Checkbox(logoValue, lang.T("商品图标")).OnChange(func() { st.Logo = logoValue.Peek() }).Key("check-商品图标")
		})
	}
	a.checkRow(&st.Values, "开高低收", nil)
	a.checkRow(&st.Change, "K线涨跌", nil)
	a.checkRow(&st.VolumeValue, "成交量", nil)
	a.checkRow(&st.IndTitles, "指标名称", nil)
	if st.IndTitles {
		ui.Row().Style(s.Width(s.Fill), s.MinHeight(34), s.Padding(0, 0, 0, checkW), s.Align(s.Center)).Children(func() {
			inputsValue := ui.NewSignal(st.IndInputs)
			ui.Checkbox(inputsValue, lang.T("指标输入")).OnChange(func() { st.IndInputs = inputsValue.Peek() }).Key("check-指标输入")
		})
	}

	section(t, "边距")
	margin := func(name string, v *float64, hi float64, unit string) {
		row(name, func() {
			vValue := ui.NewSignal(*v)
			ui.NumberInput(vValue, 0, hi, 1).OnChange(func() { *v = vValue.Peek() }).Key("margin-"+name).Style(s.Width(170), s.NoShrink(true)).Label(lang.T(name))
			ui.Text(lang.T(unit)).Style(s.FontSize(13), s.TextColor(t.TextMuted))
		})
	}
	margin("顶部", &st.TopMargin, 40, "%")
	margin("底部", &st.BottomMargin, 60, "%")
	margin("右侧", &st.RightBars, 200, "根K线")
	a.checkRow(&st.LockEdges, "拖动和缩放不越过首尾K线", nil)
}

// scalesPage is the price and time axes: how they scale, what they label,
// and the time they tell.
func (a *application) scalesPage(t *ui.Theme, k palette) {
	st := &a.set.Chart
	section(t, "价格坐标")
	row("坐标模式", func() { a.dropdown("坐标模式", scaleModes, st.Scale, func(v string) { st.Scale = v }) })
	row("自动缩放", func() {
		autoValue := ui.NewSignal(!st.HoldScale)
		ui.Checkbox(autoValue, lang.T("新开图表默认开启")).OnChange(func() { st.HoldScale = !autoValue.Peek() }).Key("check-新开图表默认开启").
			Tooltip(lang.T("不勾时，新开的图表和换品种、换周期后，价格坐标固定在第一次显示的范围，不跟着 K 线缩放；右键菜单的「自动缩放价格」随时可以打开"))

		priceOnlyValue := ui.NewSignal(st.PriceOnly)
		ui.Checkbox(priceOnlyValue, lang.T("仅缩放 K 线")).OnChange(func() { st.PriceOnly = priceOnlyValue.Peek(); a.publishUI(); a.cell.repaintData() }).Key("check-仅缩放 K 线")
	})
	row("自动和对数按钮", func() {
		a.dropdown("自动和对数按钮", buttonModes, st.Buttons, func(v string) { st.Buttons = v })
	})
	row("坐标文字", func() {
		a.well("坐标文字颜色", func() (s.Color, hexColor) { return st.TextColor.or(k.muted), st.TextColor }, func(h hexColor) { st.TextColor = h })
		a.dropdown("坐标文字大小", textSizes, strconv.Itoa(int(st.TextSize)), func(v string) { st.TextSize, _ = strconv.ParseFloat(v, 64) }).Style(s.Width(120))
	})
	a.checkRow(&st.NoOverlap, "无重叠标签", nil)

	section(t, "价格标签和价格线")
	row("最新价", func() { a.dropdown("最新价", lastPrices, st.LastPrice, func(v string) { st.LastPrice = v }) })
	row("可见范围的高低点", func() {
		highLowMarksValue := ui.NewSignal(st.HighLowMarks)
		ui.Checkbox(highLowMarksValue, lang.T("K 线旁")).OnChange(func() { st.HighLowMarks = highLowMarksValue.Peek() }).Key("check-高低点K线旁").
			Tooltip(lang.T("在最高那根 K 线的上影线顶端、最低那根的下影线底端标出价格，跟着 K 线走"))

		highLowValue := ui.NewSignal(st.HighLow)
		ui.Checkbox(highLowValue, lang.T("价格轴上")).OnChange(func() { st.HighLow = highLowValue.Peek() }).Key("check-高低点价格轴上")
	})
	a.checkRow(&st.Countdown, "当前K线结束倒计时", nil)
	a.checkRow(&st.IndValues, "指标最新值", nil)

	section(t, "时间")
	row("时区", func() { a.dropdown("时区", timeZones, st.Zone, func(v string) { st.Zone = v }) })
	row("一天的起点", func() {
		a.dropdown("一天的起点", dayStarts(st), st.BreakZone, func(v string) { st.BreakZone = v }).Style(s.Width(300)).
			Tooltip(lang.T("自选和顶栏里币安交易对的涨跌幅从这个时刻的价格算起（搜索结果是 24 小时）；交易日分隔线也画在这个时刻，只在 1 天以下的周期画。美股、期货、A 股、港股跟昨收比，分隔线按各自的交易时段画，不看这里；OANDA 和 biquote 的贵金属、指数 CFD、美油和天然气（以及 OANDA 的铜）按纽约 18:00 的交易时段画，布伦特原油（UKOIL、BCOUSD）和 biquote 的 LME 工业金属（铜、铝、锌、铅、镍）按伦敦 01:00 开盘画，货币对按各自日线的开盘时刻画（OANDA 是伦敦 0:00，biquote 是 UTC 0:00）"))
	})
	row("日期格式", func() {
		a.dropdown("日期格式", dateFormats, st.DateFormat, func(v string) { st.DateFormat = v })
	})
	clock := ""
	if st.Clock12 {
		clock = "12"
	}
	row("时间格式", func() { a.dropdown("时间格式", clocks, clock, func(v string) { st.Clock12 = v == "12" }) })
	a.checkRow(&st.Weekday, "标签上的星期几", nil)
}

// dayStarts are when a day may begin for the day lines. UTC's midnight
// reads in the chart's time too, unless the chart tells time in UTC.
func dayStarts(st *style) []option {
	utc := lang.T("UTC 0 点（币安日线开盘）")
	now := time.Now().UTC()
	if at := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).In(st.loc()); at.Hour() != 0 || at.Minute() != 0 {
		utc = lang.F("UTC 0 点（图表时间 %s，币安日线开盘）", at.Format("15:04"))
	}
	return []option{{"", "图表时区 0 点"}, {"utc", utc}}
}

// dataPage is the 快期 account China's futures come with, from
// Shinnytech's market data (天勤).
func (a *application) dataPage(t *ui.Theme, k palette) {
	section(t, "国内期货")
	sectionNote(t, "上期所、大商所、郑商所、中金所、广期所和上期能源的期货，行情来自信易科技（天勤），要一个免费的快期账号。搜 au、黄金、hj 都能找到主力连续，具体合约写 SHFE:au2606。")
	row("快期账号", func() {
		tqUserValue := ui.NewSignal(a.set.TqUser)
		ui.TextInput(tqUserValue).OnChange(func() { a.set.TqUser = tqUserValue.Peek() }).
			Placeholder(lang.T("手机号、邮箱或用户名")).Key("tq-user").Style(s.Grow(1), s.MinWidth(0), s.Height(32), s.FontSize(13), s.Background(k.field)).Label(lang.T("快期账号"))
	})
	row("密码", func() {
		tqPassValue := ui.NewSignal(a.set.TqPass)
		ui.TextInput(tqPassValue).OnChange(func() { a.set.TqPass = tqPassValue.Peek() }).Password(true).Key("tq-pass").Style(s.Grow(1), s.MinWidth(0), s.Height(32), s.FontSize(13), s.Background(k.field)).Label(lang.T("快期密码"))
	})
	ui.Column().Style(s.Width(s.Fill), s.Padding(4, 0, 0, 162), s.Gap(6)).Children(func() {
		ui.Text(lang.T("账号和密码原样存在这台电脑的 OpenBar 设置文件里，只用来登录天勤行情。")).Style(s.FontSize(12), s.TextColor(t.TextMuted))
		ui.Link(lang.T("没有账号？到信易科技免费注册"), "https://www.shinnytech.com/register-intro/")
	})
	a.oandaSettings(t, k)
}

// oandaEnvs are the two accounts OANDA takes: the practice one, and the live.
var oandaEnvs = []option{{"practice", "模拟盘"}, {"live", "实盘"}}

// oandaSettings is the OANDA account the bars and prices come from: its
// environment, token and account. 确认 reads its markets again.
func (a *application) oandaSettings(t *ui.Theme, k palette) {
	o := &a.set.Oanda
	env := "practice"
	if o.Live {
		env = "live"
	}
	section(t, "Oanda")
	sectionNote(t, "Oanda 账户的外汇、金属和 CFD，K 线和价格都来自 OANDA 中间价；填好 Token 和账号后确认，搜索里会出现这个账户的全部品种。")
	row("环境", func() { a.dropdown("环境", oandaEnvs, env, func(v string) { o.Live = v == "live" }) })
	row("账号", func() {
		account := ui.NewSignal(o.Account)
		ui.TextInput(account).OnChange(func() { o.Account = account.Peek() }).Key("oanda-account").
			Style(s.Grow(1), s.MinWidth(0), s.Height(32), s.FontSize(13), s.FontFeatures("tnum"), s.Background(k.field)).Label(lang.T("账号"))
	})
	row("API Token", func() {
		token := ui.NewSignal(o.Token)
		ui.TextInput(token).OnChange(func() { o.Token = token.Peek() }).Password(true).Key("oanda-token").
			Style(s.Grow(1), s.MinWidth(0), s.Height(32), s.FontSize(13), s.Background(k.field)).Label(lang.T("API Token"))
	})
	ui.Column().Style(s.Width(s.Fill), s.Padding(4, 0, 0, 162), s.Gap(6)).Children(func() {
		ui.Text(lang.T("Token 在 OANDA 后台「管理 API 访问」里生成，只存在这台电脑的设置文件里。")).Style(s.FontSize(12), s.TextColor(t.TextMuted))
		if o.Account != "" && !oandaAccountOK(o.Account) {
			ui.Text(lang.T("账号是数字和短横线，如 101-001-1234567-001；格式不对时不会读取这个账户的品种。")).Style(s.FontSize(12), s.TextColor(t.TextMuted))
		}
	})
}

// apiPage is the local HTTP API that AI assistants and scripts on this
// machine drive the charts through.
func (a *application) apiPage(t *ui.Theme, k palette) {
	c := ui.Current()
	section(t, "本地 AI / Agent 接口")
	sectionNote(t, "供本机 AI 助手或脚本读取图表状态、K 线、截图，并切换品种、添加警报、画线与记录交易笔记。仅监听 127.0.0.1 本机回环地址，不会暴露到局域网。")
	a.checkRow(&a.set.LocalAPI, "启用本地 HTTP API（仅限 127.0.0.1）", nil)

	row("API 端口", func() {
		apiPortInputValue := ui.NewSignal(a.apiPortInput)
		ui.TextInput(apiPortInputValue).OnChange(func() { a.apiPortInput = apiPortInputValue.Peek() }).
			Placeholder("19836").Key("local-api-port").Style(s.Width(120), s.Height(32), s.FontSize(13), s.FontFeatures("tnum"), s.Background(k.field)).Label(lang.T("API 端口"))
		ui.Show(func() bool { _, ok := validatePortInput(apiPortInputValue.Get()); return !ok }, func() {
			ui.Text(lang.T("端口需为 1024–65535 的整数，留空默认 19836")).Style(s.FontSize(12), s.TextColor(k.down), s.Grow(1), s.MinWidth(0))
		}, func() {
			ui.Text(lang.T("默认 19836，点「确认」后生效")).Style(s.FontSize(12), s.TextColor(t.TextMuted), s.Grow(1), s.MinWidth(0))
		})
	})
	row("状态", func() {
		dotCol, statusText := k.muted, lang.T("未启用")
		switch {
		case a.api != nil && a.apiAddr != "":
			dotCol = paletteFor(t.Dark).up
			statusText = lang.F("运行中：http://%s", a.apiAddr)
		case a.apiErr != "":
			dotCol = k.down
			statusText = lang.F("启动失败：%s", a.apiErr)
		}
		ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.NoShrink(true), s.Background(dotCol))
		ui.Text(statusText).Style(s.FontSize(12.5), s.FontFeatures("tnum"), s.TextColor(t.Text), s.Grow(1), s.MinWidth(0))
	})
	section(t, "可用接口")
	ui.Column().Style(s.Width(s.Fill), s.MaxWidth(noteW), s.Padding(10, 12), s.Gap(8), s.Radius(6), s.Background(k.field)).Children(func() {
		for _, g := range []struct{ method, paths string }{
			{"GET", "/api/state  /api/bars  /api/export.csv  /api/snapshot.png  /api/notes"},
			{"POST", "/api/chart  /api/alert  /api/drawing  /api/notes"},
			{"MCP", "POST /mcp"},
		} {
			ui.Row().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
				ui.Text(g.method).Style(s.FontSize(11.5), s.FontWeight(700), s.TextColor(k.accent), s.Width(40), s.NoShrink(true))
				ui.Text(g.paths).Style(s.FontSize(12), s.TextColor(t.Text), s.Grow(1), s.MinWidth(0))
			})
		}
	})
	section(t, "MCP")
	sectionNote(t, "Claude Code 等 MCP 客户端可把 OpenBar 当工具用：读图表状态、K 线、足迹、GEX、永续的持仓量与资金费率、爆仓和爆仓价位估算。先启用上面的本地 API，再在终端运行：")
	cmd := "claude mcp add --transport http openbar http://127.0.0.1:" + strconv.Itoa(localAPIPort(a.set.LocalAPIPort)) + "/mcp"
	ui.Row().Style(s.Width(s.Fill), s.MaxWidth(noteW), s.Padding(8, 12), s.Gap(10), s.Align(s.Center), s.Radius(6), s.Background(k.field)).Children(func() {
		ui.Text(cmd).Style(s.FontSize(12), s.FontFeatures("tnum"), s.TextColor(t.Text), s.Grow(1), s.MinWidth(0))
		ui.Button(lang.T("复制")).Key("mcp-copy").OnClick(func() {
			c.WriteClipboard(cmd)
			a.notify(lang.T("已复制"), "")
		})
	})
	ui.Text(lang.F("工具：%s", mcpToolNames())).Style(s.FontSize(12), s.TextColor(t.TextMuted), s.MaxWidth(noteW), s.Padding(6, 0, 0, 0))
}

// syncPage carries the setup to other machines: in a file exported and
// imported, or through a folder they all sync.
func (a *application) syncPage(t *ui.Theme, k palette) {
	type folderStatus struct {
		dir, message string
		offer        *syncOffer
		at           time.Time
	}
	status := modelValue(a, func() folderStatus { return folderStatus{a.set.SyncDir, a.syncer.err, a.syncer.offer, a.set.SyncAt} })
	ui.DynamicOn(status.Get, func(folderStatus) { a.syncFolderControls(t, k) })
}

func (a *application) syncFolderControls(t *ui.Theme, k palette) {
	section(t, "配置文件")
	sectionNote(t, "自选、版面、指标模板、画线、警报、笔记和自己的指标脚本存成一个文件，在另一台电脑上导入。快期账号和本地接口留在这台电脑上。")
	ui.Row().Style(s.Gap(8)).Children(func() {
		ui.Button(lang.T("导出配置…")).OnClick(func() {
			a.exportBundle()
			a.publishUI()
		})
		ui.Button(lang.T("导入配置…")).OnClick(func() {
			a.importBundle()
			a.publishUI()
		})
	})

	section(t, "同步文件夹")
	sectionNote(t, "每台电脑都选同一个由 iCloud 云盘、OneDrive、Dropbox 或 Syncthing 同步的文件夹：一台改了设置，别的电脑几秒后跟着变。不用账号，也不经过服务器。")
	row("文件夹", func() {
		dir := a.set.SyncDir
		if dir == "" {
			dir = lang.T("未设置")
		}
		ui.Text(dir).Style(s.FontSize(12.5), s.TextColor(t.Text), s.Grow(1), s.MinWidth(0), s.SingleLine(true)).Tooltip(dir)
		ui.Button(lang.T("选择…")).Label(lang.T("选择同步文件夹")).OnClick(func() {
			defer a.publishUI()
			if a.syncer.pickDir != nil {
				switch dir, err := a.syncer.pickDir(); {
				case err != nil:
					a.syncer.err = err.Error()
				case dir != "":
					a.chooseSyncDir(dir)
				}
			}
		})
		if a.set.SyncDir != "" {
			ui.Button(lang.T("停止同步")).OnClick(func() {
				a.stopSync()
			})
		}
	})
	if o := a.syncer.offer; o != nil {
		ui.Column().Style(s.Width(s.Fill), s.MaxWidth(noteW), s.Margin(6, 0, 0, 0), s.Padding(10, 12), s.Gap(8), s.Radius(6), s.Background(k.field), s.BorderWidth(1), s.BorderColor(k.line)).Children(func() {
			ui.Text(lang.F("这个文件夹里已经有一份 %s 存的配置。用哪一份？", o.b.Saved.Local().Format("2006-01-02 15:04"))).Style(s.FontSize(12.5))
			ui.Row().Style(s.Gap(8)).Children(func() {
				ui.PrimaryButton(lang.T("用文件夹里的")).OnClick(func() {
					a.settleOffer(true)
				})
				ui.Button(lang.T("用这台电脑的")).OnClick(func() {
					a.settleOffer(false)
				})
				ui.Button(lang.T("取消")).Label(lang.T("不同步这个文件夹")).OnClick(func() {
					a.syncer.offer = nil
					a.publishUI()
				})
			})
		})
	}
	if a.set.SyncDir != "" && !a.set.SyncAt.IsZero() {
		row("上次同步", func() {
			ui.Text(a.set.SyncAt.Local().Format("2006-01-02 15:04:05")).Style(s.FontSize(12.5), s.FontFeatures("tnum"), s.TextColor(t.TextMuted))
		})
	}
	if a.syncer.err != "" {
		ui.Text(a.syncer.err).Style(s.FontSize(12), s.TextColor(k.down), s.MaxWidth(noteW), s.Padding(0, 0, 8, 0))
	}
}

// tradePage configures live trading's review dialogs and the strategy
// signal webhook. Both are kept in this machine's settings.
func (a *application) tradePage(t *ui.Theme, k palette) {
	section(t, "下单确认")
	sectionNote(t, "关闭后对应操作不再显示核对对话框，点击即直接提交；总开关关闭时全部跳过。")
	enabled := ui.NewSignal(a.confirmAll)
	a.checkRow(&a.confirmAll, "启用下单确认", nil, func() { enabled.Set(a.confirmAll) })
	// Each action's own, under the switch that skips them all.
	for _, it := range []struct {
		on   *bool
		name string
	}{{&a.confirmBuy, "买入确认"}, {&a.confirmSell, "卖出确认"}, {&a.confirmClose, "平仓确认"}, {&a.confirmStop, "止盈止损确认"}, {&a.confirmCancel, "撤单确认"}} {
		ui.Row().Style(s.Width(s.Fill), s.MinHeight(34), s.Padding(0, 0, 0, checkW), s.Align(s.Center)).Children(func() {
			onValue := ui.NewSignal(*it.on)
			ui.Checkbox(onValue, lang.T(it.name)).OnChange(func() { *it.on = onValue.Peek() }).Key("check-" + it.name).Disabled(func() bool { return !enabled.Get() })
		})
	}

	section(t, "策略信号通知")
	sectionNote(t, "启用的策略在新收盘 K 线出现信号时，向指定地址发送一条 TradingView 风格的 JSON 警报。")
	a.checkRow(&a.set.AutoTrade.SignalHook, "启用策略信号 Webhook", nil)
	row("信号 Webhook", func() {
		signalWebhookValue := ui.NewSignal(a.set.AutoTrade.SignalWebhook)
		ui.TextInput(signalWebhookValue).OnChange(func() { a.set.AutoTrade.SignalWebhook = signalWebhookValue.Peek() }).
			Placeholder("https://").Key("signal-webhook").
			Style(s.Grow(1), s.MinWidth(0), s.Height(32), s.FontSize(13), s.Background(k.field)).
			Label(lang.T("信号 Webhook"))
	})
	ui.Text(lang.T("格式：ticker、action、price、time、strategy 等字段；发送失败不影响下单。")).
		Style(s.FontSize(12), s.TextColor(t.TextMuted), s.Padding(2, 0, 0, 162))
	row("信号内容", func() {
		messageValue := ui.NewSignal(a.set.AutoTrade.SignalMessage)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
			ui.TextArea(messageValue).OnChange(func() { a.set.AutoTrade.SignalMessage = messageValue.Peek() }).
				Placeholder(defaultSignalMessage).Key("signal-message").
				Style(s.Grow(1), s.MinWidth(0), s.Height(78), s.FontSize(12), s.Background(k.field)).
				Label(lang.T("信号内容"))
			ui.Text(lang.F("可用参数：%s", signalPlaceholders)).
				Style(s.FontSize(10.5), s.TextColor(t.TextMuted), s.MinWidth(0))
		})
	})
}
