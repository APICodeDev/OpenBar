package main

import (
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
)

// A drawing's settings, after TradingView's: its style, its text, where its
// points are, and on which bar sizes it shows. Double-clicking a drawing,
// or the gear on its bar, opens them. As the chart settings, what changes
// shows at once; 确认 keeps it as one step to undo, 取消, Escape or a click
// beside the dialog puts it back. 存为默认 makes the tool draw so from then on.

const timeLayout = "2006-01-02 15:04"

var (
	fibSizes   = []option{{"10", "10"}, {"11", "11"}, {"12", "12"}, {"14", "14"}, {"16", "16"}}
	riskModes  = []option{{"pct", "账户的 %"}, {"amt", "金额"}}
	vlineTextH = []option{{"1", "底部"}, {"2", "中间"}, {"3", "顶部"}}
	vlineTextV = []option{{"1", "左侧"}, {"2", "线上"}, {"3", "右侧"}}
)

// drawTabs are the tabs of a drawing of kind's settings.
func drawTabs(kind string) []string {
	var tabs []string
	if kind != "text" {
		tabs = append(tabs, "样式")
	}
	if hasText(kind) {
		tabs = append(tabs, "文字")
	}
	if kind != "brush" { // a stroke's points are its samples: it moves whole
		tabs = append(tabs, "坐标|画线")
	}
	return append(tabs, "可见性")
}

// arrowSizes are the heights an arrow marker can take.
var arrowSizes = []option{{"12", "12"}, {"18", "18"}, {"24", "24"}, {"32", "32"}, {"40", "40"}}

func (a *application) drawingByID(id int64) *drawing {
	ds := a.set.Drawings[a.symbol]
	for i := range ds {
		if ds[i].ID == id {
			return &ds[i]
		}
	}
	return nil
}

// openDrawing opens the settings of drawing id, selecting it.
func (a *application) openDrawing(id int64) {
	defer a.publishUI()
	d := a.drawingByID(id)
	if d == nil {
		return
	}
	before := cloneDrawings(a.set.Drawings[a.symbol])
	// What showed by default becomes what the dialog edits.
	if hasLevels(d.Kind) && len(d.Levels) == 0 {
		d.Levels, d.OneColor = slices.Clone(fibLevels(d)), true
	}
	if isPosition(d.Kind) {
		d.Account = account(d)
		if d.RiskAmt {
			d.Risk = riskMoney(d)
		} else {
			d.Risk = riskPct(d)
		}
	}
	a.sel, a.drawEdit, a.drawBefore, a.drawDialog, a.drawEditing, a.drawTab = id, id, before, true, true, 0
	a.drawOpened = cloneDrawings(a.set.Drawings[a.symbol])
	clear(a.ptTimes)
}

// closeDrawing keeps the drawing as set, one step to undo, or puts back the
// market's drawings as they were.
func (a *application) closeDrawing(keep bool) {
	switch {
	case !keep || reflect.DeepEqual(a.drawOpened, a.set.Drawings[a.symbol]): // nothing changed: not even the defaults made plain as it opened
		a.setDrawings(a.drawBefore)
	default:
		a.pushUndo(a.drawBefore)
		a.lastEdit = ""
	}
	a.drawDialog, a.drawEditing, a.drawEdit, a.drawBefore, a.drawOpened = false, false, 0, nil, nil
	a.save()
}

func (a *application) drawingDialog(t *ui.Theme, k palette) {
	c := ui.Current()
	if a.drawEditing && !a.drawDialog { // closed by Escape or a click beside it
		a.closeDrawing(false)
	}
	if !a.drawDialog {
		return
	}
	d := a.drawingByID(a.drawEdit)
	if d == nil {
		a.drawDialog, a.drawEditing = false, false
		return
	}
	tool, _ := toolOf(d.Kind)
	tabs := drawTabs(d.Kind)
	a.drawTab = min(max(a.drawTab, 0), len(tabs)-1)
	size := c.Size()
	dialogBase(&a.drawDialog, func(backdrop, panel ui.Element) {
		backdrop.Style(mygostyle.Background(mygostyle.RGBA(0, 0, 0, 0.45)))
		const headerH, tabsH, footerH = 56, 40, 64
		height := func() float32 { return min(600, size.Get().Height-48) }

		panel.Style(mygostyle.Width(540), mygostyle.MaxHeight(height), mygostyle.Radius(10), mygostyle.Background(k.bg), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line), mygostyle.Shadow(mygostyle.BoxShadow{Y: 12, Blur: 40, Color: mygostyle.RGBA(0, 0, 0, 0.35)})).Label(lang.F("%s 设置", lang.T(tool.label)))
		drawTabValue := ui.NewSignal(a.drawTab)
		reset := ui.NewSignal(0)
		type pageShape struct {
			levels               *fibLevel
			count                int
			oneColor, riskAmount bool
			width                float64
		}
		shape := modelValue(a, func() pageShape {
			var first *fibLevel
			if len(d.Levels) > 0 {
				first = &d.Levels[0]
			}
			return pageShape{first, len(d.Levels), d.OneColor, d.RiskAmt, d.Width}
		})
		ui.Column().Style(mygostyle.Width(mygostyle.Fill)).Children(func() {
			dialogHeader(t, k, tool.label, "关闭画线设置", func() { a.closeDrawing(false) })
			ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(tabsH), mygostyle.NoShrink(true), mygostyle.Padding(0, 24, 6, 24)).Children(func() {
				shown := make([]string, len(tabs))
				for i, tab := range tabs {
					shown[i] = lang.T(tab)
				}

				ui.Tabs(drawTabValue, shown...).OnChange(func() { a.drawTab = drawTabValue.Peek() }).Key("drawing-tabs")
			})
			ui.Dynamic(func() {
				shape.Get()
				reset.Get()
				tab := tabs[drawTabValue.Get()]
				ui.ScrollView().Key("drawing-tab-"+tab).Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(0), mygostyle.MaxHeight(func() float32 { return max(0, height()-headerH-tabsH-footerH-2) })).Children(func() {
					ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(4, 28, 20, 24)).Children(func() {
						switch tab {
						case "样式":
							a.drawStylePage(t, k, d)
						case "文字":
							a.drawTextPage(t, k, d)
						case "坐标|画线":
							a.drawPointsPage(t, d)
						case "可见性":
							a.drawVisibilityPage(t, d)
						}
					})
				})
			})
			a.drawDialogButtons(k, d, tool, func() { reset.Set(reset.Peek() + 1) })
		})
	}, func() { a.closeDrawing(false) })
}

func (a *application) drawDialogButtons(k palette, d *drawing, tool drawTool, reset func()) {
	ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(64), mygostyle.NoShrink(true), mygostyle.Padding(0, 20), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center), mygostyle.BorderColor(k.line), mygostyle.BorderWidth(1, 0, 0, 0)).Children(func() {
		isDefault := modelValue(a, func() bool {
			def, kept := a.set.DrawDefaults[d.Kind]
			return kept && reflect.DeepEqual(def, styleOf(*d))
		})
		ui.Button(func() string {
			if isDefault.Get() {
				return lang.T("已是默认")
			}
			return lang.T("存为默认")
		}).Key("drawing-save-default").Tooltip(lang.F("以后新画的%s都用这个样式", lang.T(tool.label))).OnClick(func() {
			if !isDefault.Peek() {
				if a.set.DrawDefaults == nil {
					a.set.DrawDefaults = map[string]drawing{}
				}
				a.set.DrawDefaults[d.Kind] = styleOf(*d)
				a.save()
			}
		})
		ui.Button(lang.T("恢复默认")).Key("drawing-reset").Tooltip(lang.T("换回默认的样式，位置不变")).OnClick(func() {
			fresh := a.newDrawing(d.Kind, d.ID, 0)
			fresh.Pts, fresh.Locked, fresh.Text = d.Pts, d.Locked, d.Text
			*d = fresh
			if hasLevels(d.Kind) && len(d.Levels) == 0 {
				d.Levels = builtinDrawing(d.Kind).Levels
			}
			reset()
			a.previewDrawing()
		})
		ui.Box().Style(mygostyle.Grow(1))
		ui.Button(lang.T("取消")).OnClick(func() {
			a.closeDrawing(false)
		})
		ui.PrimaryButton(lang.T("确认")).OnClick(func() {
			a.closeDrawing(true)
		})
	})
}

func (a *application) previewDrawing() {
	a.cell.chartEl.Repaint()
	a.publishUI()
}

// triCheck is a check box for a switch whose default is def.
func (a *application) triCheck(key, name string, v *tri, def bool) {
	on := v.on(def)
	ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(36), mygostyle.Align(mygostyle.Center)).Children(func() {
		onValue := ui.NewSignal(on)
		ui.Checkbox(onValue, lang.T(name)).OnChange(func() { *v = triOf(onValue.Peek()) }).OnChange(a.previewDrawing).Key(key).Label(lang.T(name))
	})
}

func (a *application) boolCheck(key, name string, v *bool) {
	ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(36), mygostyle.Align(mygostyle.Center)).Children(func() {
		vValue := ui.NewSignal(*v)
		ui.Checkbox(vValue, lang.T(name)).OnChange(func() { *v = vValue.Peek() }).OnChange(a.previewDrawing).Key(key).Label(lang.T(name))
	})
}

// intChoice is a drop-down of opts keyed by numbers, for *v.
func (a *application) intChoice(key string, opts []option, v *int, def int) ui.Element {
	cur := *v
	if cur == 0 {
		cur = def
	}
	return a.dropdown(key, opts, strconv.Itoa(cur), func(s string) { *v, _ = strconv.Atoi(s) }).Style(mygostyle.Width(120), mygostyle.MinWidth(120))
}

func (a *application) drawStylePage(t *ui.Theme, k palette, d *drawing) {
	id := strconv.FormatInt(d.ID, 10)
	key := func(s string) string { return "画线设置 " + s + " " + id }
	lineRow := func(name string) {
		row(name, func() {
			a.well(key("颜色"), func() (mygostyle.Color, hexColor) { return drawColor(d, k), d.Color }, func(h hexColor) { d.Color = h }).Label(lang.F("%s颜色", lang.T(name))).Tooltip(lang.T("颜色"))
			widthButtons(t, k, key("线宽"), d.Width, func(w float64) { d.Width = w; a.previewDrawing() })
			a.dropdown("线型", lineStyles, strconv.Itoa(d.Style), func(v string) { d.Style, _ = strconv.Atoi(v) }).Style(mygostyle.Width(96), mygostyle.MinWidth(96))
		})
	}
	_, arrow := arrowKind(d.Kind)
	switch {
	case arrow:
		row("颜色", func() {
			a.well(key("颜色"), func() (mygostyle.Color, hexColor) { return drawColor(d, k), d.Color }, func(h hexColor) { d.Color = h }).Label(lang.T("箭头颜色")).Tooltip(lang.T("颜色"))
		})
		row("大小", func() {
			a.dropdown("箭头大小", arrowSizes, strconv.Itoa(int(arrowSize(d))), func(v string) { d.Size, _ = strconv.ParseFloat(v, 64) }).Style(mygostyle.Width(96), mygostyle.MinWidth(96))
		})
		return
	case d.Kind == "callout":
		row("边框", func() {
			a.well(key("颜色"), func() (mygostyle.Color, hexColor) { return drawColor(d, k), d.Color }, func(h hexColor) { d.Color = h }).Label(lang.T("边框颜色")).Tooltip(lang.T("颜色"))
		})
	case d.Kind == "range":
		row("颜色", func() {
			a.well(key("上涨"), func() (mygostyle.Color, hexColor) { return d.Color.or(mygostyle.Hex(barUp)), d.Color }, func(h hexColor) { d.Color = h }).Label(lang.T("上涨颜色")).Tooltip(lang.T("向上"))
			a.well(key("下跌"), func() (mygostyle.Color, hexColor) { return d.Color2.or(mygostyle.Hex(barDown)), d.Color2 }, func(h hexColor) { d.Color2 = h }).Label(lang.T("下跌颜色")).Tooltip(lang.T("向下"))
		})
		row("箭头", func() {
			widthButtons(t, k, key("线宽"), d.Width, func(w float64) { d.Width = w; a.previewDrawing() })
		})
		a.triCheck(key("背景"), "背景", &d.Back, true)
		a.triCheck(key("读数"), "显示读数（涨跌、K线数、时长）", &d.Stats, true)
		row("读数字号", func() {
			size := 12
			if d.Size > 0 {
				size = int(d.Size)
			}
			a.dropdown("读数字号", drawTextSizes, strconv.Itoa(size), func(v string) { d.Size, _ = strconv.ParseFloat(v, 64) }).Style(mygostyle.Width(96), mygostyle.MinWidth(96))
		})
		return
	case isPosition(d.Kind):
		row("颜色", func() {
			a.well(key("止盈"), func() (mygostyle.Color, hexColor) { return d.Color.or(mygostyle.Hex(barUp)), d.Color }, func(h hexColor) { d.Color = h }).Label(lang.T("止盈颜色")).Tooltip(lang.T("止盈"))
			a.well(key("止损"), func() (mygostyle.Color, hexColor) { return d.Color2.or(mygostyle.Hex(barDown)), d.Color2 }, func(h hexColor) { d.Color2 = h }).Label(lang.T("止损颜色")).Tooltip(lang.T("止损"))
		})
		row("账户金额", func() {
			accountValue := ui.NewSignal(d.Account)
			ui.NumberInput(accountValue, 1, 1e12, 100).OnChange(func() { d.Account = accountValue.Peek() }).OnChange(a.previewDrawing).Key(key("账户")).Style(mygostyle.Width(170), mygostyle.NoShrink(true)).Label(lang.T("账户金额"))
		})
		row("风险", func() {
			step, hi := 0.5, 100.0
			if d.RiskAmt {
				step, hi = 10, 1e12
			}

			riskValue := ui.NewSignal(d.Risk)
			ui.NumberInput(riskValue, 0.01, hi, step).OnChange(func() { d.Risk = riskValue.Peek() }).OnChange(a.previewDrawing).Key(key("风险")).Style(mygostyle.Width(170), mygostyle.NoShrink(true)).Label(lang.T("风险"))
			mode := map[bool]string{false: "pct", true: "amt"}[d.RiskAmt]
			a.dropdown("风险单位", riskModes, mode, func(v string) {
				if amt := v == "amt"; amt != d.RiskAmt {
					money := riskMoney(d)
					d.RiskAmt = amt
					if amt {
						d.Risk = money
					} else {
						d.Risk = money / account(d) * 100
					}
				}
			}).Style(mygostyle.Width(110), mygostyle.MinWidth(110))
		})
		quantity := modelValue(a, func() string {
			if q, ok := positionSize(d); ok {
				return qtyText(q)
			}
			return ""
		})
		ui.Show(func() bool { return quantity.Get() != "" }, func() {
			row("数量", func() { ui.Text(quantity.Get).Style(mygostyle.FontSize(13)) })
		})
		a.triCheck(key("读数"), "显示读数（价格、涨跌、盈亏、盈亏比）", &d.Stats, true)
		return
	case hasLevels(d.Kind):
		if d.Kind == "fib" {
			a.triCheck(key("趋势线"), "趋势线（两点之间的虚线）", &d.Trend, true)
		}
		lineRow("档位线")
	default:
		lineRow("线条")
	}
	if d.Kind == "path" {
		row("端点", func() {
			a.drawingEndpoint(t, k, key("起点"), "起点", &d.StartHead, false, true, func(on bool) { d.StartHead = triOf(on); a.previewDrawing() })
			a.drawingEndpoint(t, k, key("终点"), "终点", &d.EndHead, true, false, func(on bool) { d.EndHead = triOf(on); a.previewDrawing() })
		})
	}
	if d.Kind == "avwap" {
		row("标准差带", func() {
			cur := strconv.FormatFloat(d.BandMult, 'f', -1, 64)
			a.dropdown("标准差倍数", avwapBands, cur, func(v string) {
				d.BandMult, _ = strconv.ParseFloat(v, 64)
			}).Style(mygostyle.Width(104), mygostyle.MinWidth(104))
			a.well(key("标准差带颜色"), func() (mygostyle.Color, hexColor) { return d.Color2.or(drawColor(d, k)), d.Color2 }, func(h hexColor) { d.Color2 = h }).Label(lang.T("标准差带颜色")).Tooltip(lang.T("标准差带"))
		})
	}
	if hasExtend(d.Kind) {
		row("延伸", func() {
			extLValue := ui.NewSignal(d.ExtL)
			ui.Checkbox(extLValue, lang.T("向左")).OnChange(func() { d.ExtL = extLValue.Peek() }).OnChange(a.previewDrawing).Key(key("向左")).Label(lang.T("向左延伸"))
			if d.Kind == "ray" {
				on := true

				onValue := ui.NewSignal(on)
				ui.Checkbox(onValue, lang.T("向右")).OnChange(func() { on = onValue.Peek() }).Key(key("向右")).Label(lang.T("向右延伸")).Disabled(true)
			} else {
				extRValue := ui.NewSignal(d.ExtR)
				ui.Checkbox(extRValue, lang.T("向右")).OnChange(func() { d.ExtR = extRValue.Peek() }).OnChange(a.previewDrawing).Key(key("向右")).Label(lang.T("向右延伸"))
			}
		})
	}
	if hasBack(d.Kind) {
		on := backOn(d)
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(40), mygostyle.Gap(12), mygostyle.Align(mygostyle.Center)).Children(func() {
			onValue := ui.NewSignal(on)
			ui.Checkbox(onValue, lang.T("背景")).OnChange(func() { d.Back = triOf(onValue.Peek()) }).OnChange(a.previewDrawing).Key(key("背景")).Label(lang.T("背景")).Style(mygostyle.Width(150), mygostyle.NoShrink(true))
			if d.Kind == "fib" || d.Kind == "fib_channel" || d.Kind == "avwap" {
				o := strconv.FormatFloat(float64(fibOpacity(d)), 'f', -1, 32)
				a.dropdown("背景不透明度", opacities, o, func(v string) { d.Opacity, _ = strconv.ParseFloat(v, 64) }).Style(mygostyle.Width(96), mygostyle.MinWidth(96)).Tooltip(lang.T("不透明度"))
			} else {
				a.well(key("背景色"), func() (mygostyle.Color, hexColor) { return backColor(d, drawColor(d, k)), d.Fill }, func(h hexColor) { d.Fill = h }).Label(lang.T("背景颜色")).Tooltip(lang.T("背景颜色（可调透明度）"))
			}
		})
	}
	if hasMid(d.Kind) {
		a.triCheck(key("中线"), "中线", &d.Mid, d.Kind == "channel")
	}
	if hasLabels(d.Kind) {
		name := map[string]string{"hline": "价格标签（价格轴上）", "hray": "价格标签（价格轴上）", "vline": "时间标签（时间轴上）", "avwap": "价格标签（价格轴上）"}[d.Kind]
		if name == "" {
			name = "坐标轴标签（各点的价格和时间）"
		}
		a.triCheck(key("标签"), name, &d.Labels, labelsOn(&drawing{Kind: d.Kind}))
	}
	if d.Kind == "trend" || d.Kind == "ray" {
		a.triCheck(key("统计"), "显示统计（涨跌、K线数、时长、角度）", &d.Stats, false)
	}
	if hasLevels(d.Kind) {
		a.fibSettings(t, k, d, key)
	}
}

// fibSettings are a retracement's, a Fibonacci channel's and a Gann box's:
// their levels, how they read, and which way they run.
func (a *application) fibSettings(t *ui.Theme, k palette, d *drawing, key func(string) string) {
	a.boolCheck(key("反转"), "反转（0 和 1 对调）", &d.Reverse)
	a.triCheck(key("价格"), "显示价格", &d.Stats, true)
	row("档位文字", func() {
		a.dropdown("档位文字", levelTexts, strconv.Itoa(d.LevelText), func(v string) { d.LevelText, _ = strconv.Atoi(v) }).Style(mygostyle.Width(110), mygostyle.MinWidth(110))
		a.dropdown("标签位置", labelSides, strconv.Itoa(d.LabelSide), func(v string) { d.LabelSide, _ = strconv.Atoi(v) }).Style(mygostyle.Width(96), mygostyle.MinWidth(96)).Tooltip(lang.T("标签在左边还是右边"))
		a.dropdown("标签字号", fibSizes, strconv.Itoa(int(fibSize(d))), func(v string) { d.Size, _ = strconv.ParseFloat(v, 64) }).Style(mygostyle.Width(80), mygostyle.MinWidth(80)).Tooltip(lang.T("字号"))
	})
	a.boolCheck(key("统一颜色"), "各档位都用线条的颜色", &d.OneColor)
	if d.Kind == "gann_box" {
		a.triCheck(key("价格水平"), "价格水平（横线和价格）", &d.PriceLevels, true)
		a.triCheck(key("时间水平"), "时间水平（竖线和时间）", &d.TimeLevels, true)
		a.triCheck(key("对角线"), "对角线", &d.Diagonals, true)
	}
	section(t, "档位")
	id := d.ID
	half := (len(d.Levels) + 1) / 2
	ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(18)).Children(func() {
		for col0 := range 2 {
			ui.Column().Style(mygostyle.Grow(1), mygostyle.Basis(0), mygostyle.MinWidth(0), mygostyle.Gap(4)).Children(func() {
				for i := col0 * half; i < min((col0+1)*half, len(d.Levels)); i++ {
					lv := &d.Levels[i]
					lvKey, name := "档位 "+strconv.Itoa(i+1), lang.F("档位 %d", i+1)
					ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(34), mygostyle.Gap(6), mygostyle.Align(mygostyle.Center)).Children(func() {
						on := !lv.Off

						onValue := ui.NewSignal(on)
						ui.Checkbox(onValue, "").OnChange(func() { lv.Off = !onValue.Peek() }).OnChange(a.previewDrawing).Key(key(lvKey + " 显示")).Label(lang.F("%s 显示", name)).Style(mygostyle.NoShrink(true))

						vValue := ui.NewSignal(lv.V)
						ui.NumberInput(vValue, -100, 100, 0.001).OnChange(func() { lv.V = vValue.Peek() }).OnChange(a.previewDrawing).Key(key(lvKey+" 数值")).Style(mygostyle.Grow(1), mygostyle.MinWidth(96)).Label(lang.F("%s 数值", name))
						if !d.OneColor {
							a.well(key(lvKey+" 颜色"), func() (mygostyle.Color, hexColor) { h := d.Levels[i].C; return h.or(drawColor(d, k)), h }, func(h hexColor) {
								if dd := a.drawingByID(id); dd != nil && i < len(dd.Levels) {
									dd.Levels[i].C = h
								}
							}).Label(lang.F("%s 颜色", name))
						}
						legendButton(t, k, key(lvKey+" 删除"), lang.F("%s 删除", name), clearIcon).OnClick(func() {
							if dd := a.drawingByID(id); dd != nil && i < len(dd.Levels) {
								dd.Levels = slices.Delete(dd.Levels, i, i+1)
								a.previewDrawing()
							}
						})
					})
				}
			})
		}
	})
	ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(10, 0, 0, 0), mygostyle.Gap(8)).Children(func() {
		ui.Button(lang.T("添加档位")).Key(key("添加档位")).OnClick(func() {
			if dd := a.drawingByID(id); dd != nil {
				next := 1.0
				for _, l := range dd.Levels {
					next = max(next, l.V+0.5)
				}
				dd.Levels = append(dd.Levels, fibLevel{V: next, C: hx("#787b86")})
				a.previewDrawing()
			}
		})
		ui.Button(lang.T("恢复默认档位")).Key(key("默认档位")).Tooltip(lang.T("TradingView 的档位和颜色")).OnClick(func() {
			if dd := a.drawingByID(id); dd != nil {
				dd.Levels, dd.OneColor = builtinDrawing(dd.Kind).Levels, false
				a.previewDrawing()
			}
		})
	})
}

func (a *application) drawTextPage(t *ui.Theme, k palette, d *drawing) {
	id := strconv.FormatInt(d.ID, 10)
	key := func(s string) string { return "画线设置 " + s + " " + id }
	if _, arrow := arrowKind(d.Kind); arrow { // a short label past its tail, the arrow sets its size

		textValue := ui.NewSignal(d.Text)
		ui.TextInput(textValue).OnChange(func() { d.Text = textValue.Peek() }).OnChange(a.previewDrawing).Placeholder(lang.T("箭头旁边的文字，可以不写")).Key(key("文字")).Style(mygostyle.Width(mygostyle.Fill), mygostyle.FontSize(13)).Label(lang.T("文字内容"))
		ui.Box().Style(mygostyle.Height(8))
		row("样式", func() {
			a.well(key("文字颜色"), func() (mygostyle.Color, hexColor) { return textColor(d, drawColor(d, k)), d.TextColor }, func(h hexColor) { d.TextColor = h }).Label(lang.T("文字颜色")).Tooltip(lang.T("颜色"))

			italicValue := ui.NewSignal(d.Italic)
			ui.Checkbox(italicValue, lang.T("斜体")).OnChange(func() { d.Italic = italicValue.Peek() }).OnChange(a.previewDrawing).Key(key("斜体")).Label(lang.T("斜体"))
		})
		return
	}

	textValue := ui.NewSignal(d.Text)
	ui.TextArea(textValue).OnChange(func() { d.Text = textValue.Peek() }).OnChange(a.previewDrawing).Placeholder(lang.T("在画线旁边写点什么")).Key(key("文字")).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(84), mygostyle.FontSize(13)).Label(lang.T("文字内容"))
	ui.Box().Style(mygostyle.Height(8))
	row("样式", func() {
		if d.Kind == "text" {
			a.well(key("文字颜色"), func() (mygostyle.Color, hexColor) { return drawColor(d, k), d.Color }, func(h hexColor) { d.Color = h }).Label(lang.T("文字颜色")).Tooltip(lang.T("颜色"))
		} else {
			a.well(key("文字颜色"), func() (mygostyle.Color, hexColor) {
				ink := drawColor(d, k)
				if d.Kind == "callout" {
					ink = k.text
				}
				return textColor(d, ink), d.TextColor
			}, func(h hexColor) { d.TextColor = h }).Label(lang.T("文字颜色")).Tooltip(lang.T("颜色"))
		}
		a.dropdown("文字字号", drawTextSizes, strconv.Itoa(int(textSize(d))), func(v string) { d.Size, _ = strconv.ParseFloat(v, 64) }).Style(mygostyle.Width(80), mygostyle.MinWidth(80)).Tooltip(lang.T("字号"))

		boldValue := ui.NewSignal(d.Bold)
		ui.Checkbox(boldValue, lang.T("粗体")).OnChange(func() { d.Bold = boldValue.Peek() }).OnChange(a.previewDrawing).Key(key("粗体")).Label(lang.T("粗体"))

		italicValue := ui.NewSignal(d.Italic)
		ui.Checkbox(italicValue, lang.T("斜体")).OnChange(func() { d.Italic = italicValue.Peek() }).OnChange(a.previewDrawing).Key(key("斜体")).Label(lang.T("斜体"))
	})
	switch d.Kind {
	case "text":
		on := backOn(d)
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(40), mygostyle.Gap(12), mygostyle.Align(mygostyle.Center)).Children(func() {
			onValue := ui.NewSignal(on)
			ui.Checkbox(onValue, lang.T("背景")).OnChange(func() { d.Back = triOf(onValue.Peek()) }).OnChange(a.previewDrawing).Key(key("背景")).Label(lang.T("文字背景")).Style(mygostyle.Width(150), mygostyle.NoShrink(true))
			a.well(key("背景色"), func() (mygostyle.Color, hexColor) { return backColor(d, drawColor(d, k)), d.Fill }, func(h hexColor) { d.Fill = h }).Label(lang.T("背景颜色"))
		})
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(40), mygostyle.Gap(12), mygostyle.Align(mygostyle.Center)).Children(func() {
			borderValue := ui.NewSignal(d.Border)
			ui.Checkbox(borderValue, lang.T("边框")).OnChange(func() { d.Border = borderValue.Peek() }).OnChange(a.previewDrawing).Key(key("边框")).Label(lang.T("文字边框")).Style(mygostyle.Width(150), mygostyle.NoShrink(true))
			a.well(key("边框色"), func() (mygostyle.Color, hexColor) { return d.Color2.or(drawColor(d, k)), d.Color2 }, func(h hexColor) { d.Color2 = h }).Label(lang.T("边框颜色"))
		})
	case "callout": // its text is the bubble's, centered
		ui.Text(lang.T("标注的框和背景在「样式」里改。")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.Padding(8, 0))
	case "vline":
		row("位置", func() {
			a.intChoice("文字位置", vlineTextH, &d.TextH, textH(d))
			a.intChoice("文字在线的哪边", vlineTextV, &d.TextV, textV(d))
		})
	case "rect":
		row("位置", func() {
			a.intChoice("文字水平位置", textHs, &d.TextH, textH(d))
			a.intChoice("文字垂直位置", textBoxVs, &d.TextV, textV(d))
		})
	default:
		row("位置", func() {
			a.intChoice("文字水平位置", textHs, &d.TextH, textH(d))
			a.intChoice("文字垂直位置", textVs, &d.TextV, textV(d))
		})
	}
}

// pointNames are what d's points are called, in the language shown, and whether each has a
// price and a time to set.
func pointNames(d *drawing) (names []string, price, when []bool) {
	switch d.Kind {
	case "long", "short":
		return []string{lang.T("入场"), lang.T("止盈"), lang.T("止损"), lang.T("右边界")}, []bool{true, true, true, false}, []bool{true, false, false, true}
	case "hline":
		return []string{lang.T("价格")}, []bool{true}, []bool{false}
	case "vline":
		return []string{lang.T("时间")}, []bool{false}, []bool{true}
	case "avwap":
		return []string{lang.T("锚点")}, []bool{false}, []bool{true}
	case "hray", "text", "arrow_up", "arrow_down":
		return []string{lang.T("位置")}, []bool{true}, []bool{true}
	case "callout":
		return []string{lang.T("指向"), lang.T("文字框")}, []bool{true, true}, []bool{true, true}
	}
	for i := range d.Pts {
		names = append(names, lang.F("点 %d", i+1))
		price, when = append(price, true), append(when, true)
	}
	return names, price, when
}

func (a *application) drawPointsPage(t *ui.Theme, d *drawing) {
	if d.Locked {
		ui.Text(lang.T("画线已锁定，解锁后才能改位置。")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.Padding(8, 0))
	}
	names, price, when := pointNames(d)
	for i := range min(len(names), len(d.Pts)) {
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(40), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center)).Children(func() {
			ui.Text(names[i]).Style(mygostyle.FontSize(13), mygostyle.Width(56), mygostyle.NoShrink(true))
			if price[i] {
				a.priceInput(d, i, names[i])
			}
			if when[i] {
				a.timeInput(d, i, names[i])
			}
		})
	}
	if isPosition(d.Kind) {
		fixPosition(d)
	}
	ui.Text(lang.T("时间按图表的时区，写法如 2026-11-15 09:30，落在最近的一根K线上。")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.Padding(10, 0, 0, 0))
}

// pointText is the text typed for a point's key, from what it is until the
// dialog closes: kept as typed while it reads as nothing yet.
func (a *application) pointText(key, now string) *string {
	text := a.ptTimes[key]
	if text == nil {
		text = &now
		a.ptTimes[key] = text
	}
	return text
}

// priceInput sets the price of d's point i, as typed. A text input, not a
// NumberInput, whose field is too narrow for prices of eight digits.
func (a *application) priceInput(d *drawing, i int, name string) {
	key := "画线坐标 价格 " + strconv.FormatInt(d.ID, 10) + " " + strconv.Itoa(i)
	now := formatPrice(d.Pts[i].P, a.chartDecimals(d.Pts[i].P))
	text := a.pointText(key, now)
	textValue := ui.NewSignal(*text)
	ui.TextInput(textValue).OnChange(func() {
		*text = textValue.Peek()

		if *text == now { // as it is: not rounded to what shows
			return
		}
		if v, err := strconv.ParseFloat(strings.TrimSpace(*text), 64); err == nil && !d.Locked && !math.IsInf(v, 0) {
			d.Pts[i].P = v
		}
		if isPosition(d.Kind) {
			fixPosition(d)
		}
		a.previewDrawing()
	}).Key(key).Style(mygostyle.Width(170), mygostyle.NoShrink(true)).ReadOnly(d.Locked).Label(lang.F("%s 价格", name)).Tooltip(lang.T("价格"))
}

// timeInput sets the time of d's point i, as typed in the chart's zone: on
// the bar nearest it, once it reads as a time.
func (a *application) timeInput(d *drawing, i int, name string) {
	key := "画线坐标 时间 " + strconv.FormatInt(d.ID, 10) + " " + strconv.Itoa(i)
	loc := a.set.Chart.loc()
	now := time.UnixMilli(d.Pts[i].T).In(loc).Format(timeLayout)
	text := a.pointText(key, now)
	textValue := ui.NewSignal(*text)
	ui.TextInput(textValue).OnChange(func() {
		*text = textValue.Peek()

		tm, err := time.ParseInLocation(timeLayout, strings.TrimSpace(*text), loc)
		if *text == now || err != nil || d.Locked {
			return
		}
		ms := tm.UnixMilli()
		if a.mapReady() {
			m := a.mapper()
			ms = m.timeAt(math.Round(m.idx(ms)))
		}
		d.Pts[i].T = ms
		if d.Kind == "avwap" && a.mapReady() {
			clampAVWAPAnchor(d, a.mapper().bars)
		}
		if isPosition(d.Kind) {
			fixPosition(d)
		}
		a.previewDrawing()
	}).Key(key).Style(mygostyle.Width(170), mygostyle.NoShrink(true)).ReadOnly(d.Locked).Label(lang.F("%s 时间", name)).Tooltip(lang.T("时间，如 2026-11-15 09:30"))
}

func (a *application) drawVisibilityPage(t *ui.Theme, d *drawing) {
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
				on := !hiddenOn(d, iv.key)
				ui.Box().Style(mygostyle.Grow(1), mygostyle.MinWidth(0)).Children(func() {
					onValue := ui.NewSignal(on)
					ui.Checkbox(onValue, iv.name()).OnChange(func() {
						on = onValue.Peek()
						switch {
						case on && hiddenOn(d, iv.key):
							d.HideOn = slices.DeleteFunc(d.HideOn, func(s string) bool { return s == iv.key })
						case !on && !hiddenOn(d, iv.key):
							d.HideOn = append(d.HideOn, iv.key)
						}
						if len(d.HideOn) == 0 {
							d.HideOn = nil
						}
						a.previewDrawing()
					}).Key("画线可见 " + iv.key).Label(lang.F("%s 显示", iv.name()))
				})

			}
		})
	}
	if len(d.HideOn) == 0 {
		d.HideOn = nil
	}
	ui.Text(lang.T("在没勾的周期上看不到它，也点不到它。")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.Padding(10, 0, 0, 0))
}
