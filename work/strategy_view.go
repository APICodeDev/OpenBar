package main

import (
	"fmt"
	"math"
	"strconv"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
	"candle/pine"
)

type strategyEntry struct {
	ind  *indicator
	kind *indKind
	res  *pine.StrategyResult
}

const strategyDateLayout = "2006-01-02"

// strategyRangeState is the report's date filter. Presets resolve to dates
// from the newest loaded bar, so "last year" follows the chart's data instead
// of the wall clock. Users can also type their own dates, which switches to
// the custom preset. The result is cached because the dialog draws every
// frame and a full Pine run is far too expensive to repeat each time.
type strategyRangeState struct {
	Preset, From, To string
	seenFrom, seenTo string
	invalid          string
	cacheKey         string
	result           *pine.StrategyResult
}

// strategyRangeBounds resolves the selected range against the loaded bars, in
// the days of this machine's zone, as the trade tables tell time.
func (a *application) strategyRangeBounds(bars []market.Bar) (time.Time, time.Time, bool) {
	return a.strategyRangeIn(bars, time.Local)
}

// strategyRangeIn is strategyRangeBounds in the days of loc.
func (a *application) strategyRangeIn(bars []market.Bar, loc *time.Location) (time.Time, time.Time, bool) {
	r := &a.stratRange
	if len(bars) == 0 {
		return time.Time{}, time.Time{}, false
	}
	endDay, first := dayIn(bars[len(bars)-1].T, loc), dayIn(bars[0].T, loc)
	if r.Preset == "" {
		r.Preset = "1y"
	}
	days := map[string]int{"30d": 30, "60d": 60, "180d": 180, "1y": 365}[r.Preset]
	if days > 0 {
		start := endDay.AddDate(0, 0, -days)
		if start.Before(first) {
			start = first
		}
		r.From, r.To = start.Format(strategyDateLayout), endDay.Format(strategyDateLayout)
		r.seenFrom, r.seenTo = r.From, r.To
		r.invalid = ""
		return start, endDay.AddDate(0, 0, 1).Add(-time.Millisecond), true
	}
	from, e1 := time.ParseInLocation(strategyDateLayout, r.From, loc)
	to, e2 := time.ParseInLocation(strategyDateLayout, r.To, loc)
	if e1 != nil || e2 != nil || from.After(to) {
		r.invalid = lang.T("日期格式应为 YYYY-MM-DD，且开始日期不晚于结束日期")
		return time.Time{}, time.Time{}, false
	}
	r.invalid = ""
	return from, to.AddDate(0, 0, 1).Add(-time.Millisecond), true
}

// dayIn is the midnight in loc that starts the day of ms: the range's dates
// are the days the trade table's times fall on.
func dayIn(ms int64, loc *time.Location) time.Time {
	t := time.UnixMilli(ms).In(loc)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
}

// strategyRangedResult reruns the strategy on just the bars in the selected
// window. The chart's own result stays untouched, so its markers and legend
// keep showing the full loaded range.
func (a *application) strategyRangedResult(e strategyEntry, from, to time.Time) *pine.StrategyResult {
	bars, _ := a.displayBars()
	if len(bars) == 0 || e.kind == nil || e.kind.script == nil {
		return nil
	}
	env, envKey := a.pineEnv()
	key := fmt.Sprintf("%s|%s|%d|%d|%d|%d|%v|%s|%s|%s", a.symbol, a.interval,
		len(bars), bars[0].T, bars[len(bars)-1].T, e.ind.ID, e.ind.Params, envKey,
		from.Format(strategyDateLayout), to.Format(strategyDateLayout))
	r := &a.stratRange
	if r.cacheKey == key {
		return r.result
	}
	subset := make([]market.Bar, 0, len(bars))
	for _, b := range bars {
		if b.T >= from.UnixMilli() && b.T <= to.UnixMilli() {
			subset = append(subset, b)
		}
	}
	var res *pine.StrategyResult
	if len(subset) > 0 {
		res = e.kind.script.Run(nil, subset, e.ind.Params, 0, env).Strategy
	}
	r.cacheKey, r.result = key, res
	return res
}

// strategyTradeTime is the entry time of a round-trip trade, in the same
// local format the other trade tables use.
func strategyTradeTime(tr pine.StrategyTrade) string {
	if tr.EntryTime <= 0 {
		return "—"
	}
	return time.UnixMilli(tr.EntryTime).Local().Format("2006-01-02 15:04")
}

func (a *application) strategyEntries() []strategyEntry {
	var out []strategyEntry
	for i := range a.indicators {
		ind := &a.indicators[i]
		kind, ok := kindOf(ind.Kind)
		if !ok || kind.script == nil || !kind.script.IsStrategy {
			continue
		}
		s := a.seriesFor(ind)
		var res *pine.StrategyResult
		if s != nil && s.vm != nil {
			res = s.vm.Strategy
		}
		out = append(out, strategyEntry{ind: ind, kind: kind, res: res})
	}
	return out
}

// strategyChoice is one selectable strategy: indID > 0 means it is already
// on the chart, 0 means selecting it adds the script to the chart first.
type strategyChoice struct {
	kind  *indKind
	indID int64
}

func strategyKindUsable(k *indKind) bool {
	return k != nil && k.script != nil && k.script.IsStrategy && k.broken == ""
}

// strategyChoices lists every runnable strategy: the ones on the chart first,
// then the inbuilt and user Pine strategies that can be added in one click.
func (a *application) strategyChoices() []strategyChoice {
	var out []strategyChoice
	onChart := map[string]bool{}
	for _, e := range a.strategyEntries() {
		if !strategyKindUsable(e.kind) {
			continue
		}
		onChart[e.kind.key] = true
		out = append(out, strategyChoice{kind: e.kind, indID: e.ind.ID})
	}
	kinds := make([]*indKind, 0, len(indKinds)+len(customs))
	for i := range indKinds {
		kinds = append(kinds, &indKinds[i])
	}
	kinds = append(kinds, customList()...)
	for _, k := range kinds {
		if !strategyKindUsable(k) || onChart[k.key] {
			continue
		}
		out = append(out, strategyChoice{kind: k})
	}
	return out
}

// strategyEntryByID is the on-chart strategy bound to id, if still there.
func (a *application) strategyEntryByID(id int64) (strategyEntry, bool) {
	if id <= 0 {
		return strategyEntry{}, false
	}
	for _, e := range a.strategyEntries() {
		if e.ind.ID == id {
			return e, true
		}
	}
	return strategyEntry{}, false
}

// chooseStrategy binds a strategy to the backtest report and, when live is
// set, to the strategy → live bridge. A script not yet on the chart is added
// first. Changing the live strategy stops an armed session: its cursors and
// dedupe keys belong to the old script's signals.
func (a *application) chooseStrategy(ch strategyChoice, live bool) {
	defer a.publishUI()
	id := ch.indID
	if id == 0 {
		if !strategyKindUsable(ch.kind) {
			return
		}
		a.addIndicator(ch.kind)
		if n := len(a.indicators); n > 0 {
			id = a.indicators[n-1].ID
		}
	}
	if id == 0 {
		return
	}
	a.stratID = id
	a.stratRange.cacheKey = ""
	if !live {
		a.save()
		return
	}
	a.set.AutoTrade.IndID = id
	at := a.autoState()
	if at.On {
		at.On = false
		at.LastMessage = lang.T("策略已切换，请重新启动")
	}
	at.Seen = map[string]bool{}
	at.SignalSeen = map[string]bool{}
	at.SignalT = 0
	a.save()
}

// strategyPicker is the dropdown shared by the backtest report and the live
// auto-trade dialog. It lists every strategy, not just those already on the
// chart, so neither window can show an empty list.
func (a *application) strategyPicker(t *ui.Theme, k palette, key, tip string, open *bool, currentID int64, live bool) {
	label := lang.T("选择策略")
	if e, ok := a.strategyEntryByID(currentID); ok && e.kind != nil {
		label = lang.F("策略：%s", lang.T(e.kind.name))
	}
	b := ui.ButtonBase().Key(key).Style(mygostyle.Height(28), mygostyle.Padding(0, 8, 0, 8), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(6), mygostyle.Cursor(mygostyle.CursorPointer)).Label(tip).Tooltip(tip)
	shown := a.tradePopup(open)
	b.Style(mygostyle.Dynamic(func() mygostyle.Attr {
		if shown.Get() {
			return mygostyle.Background(k.chosen)
		}
		return mygostyle.Hover(mygostyle.Background(k.hover))
	}))
	b.Children(func() {
		fixedText(ui.Span{Text: label, Style: mygostyle.Of(mygostyle.FontSize(12.5), mygostyle.FontWeight(600), mygostyle.TextColor(t.Text))})
		ui.Icon(moreChevron).Style(mygostyle.Width(11), mygostyle.Height(11), mygostyle.TextColor(t.TextMuted))
	})
	b.OnClick(func() {
		*open = !shown.Peek()
		shown.Set(*open)
	})
	ui.Popover(b, shown, func(ui.Element) {
		choices := a.strategyChoices()
		ui.Column().Style(mygostyle.Width(300), mygostyle.Padding(6), mygostyle.Gap(2)).Children(func() {
			for _, group := range []struct {
				title   string
				onChart bool
			}{{lang.T("图表上的策略"), true}, {lang.T("可添加的策略"), false}} {
				count := 0
				for _, ch := range choices {
					if (ch.indID > 0) == group.onChart {
						count++
					}
				}
				if count == 0 {
					continue
				}
				ui.Text(group.title).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.Padding(4, 6), mygostyle.NoShrink(true))
				for _, ch := range choices {
					if (ch.indID > 0) != group.onChart {
						continue
					}
					name := lang.T(ch.kind.name)
					menuKey := fmt.Sprintf("%s-choice-%s-%d", key, ch.kind.key, ch.indID)
					if ch.indID == 0 {
						name = lang.T("添加") + " · " + name
					}
					paperChoice(t, k, menuKey, name, ch.indID > 0 && ch.indID == currentID, false).OnClick(func() {
						*open = false
						shown.Set(false)
						a.chooseStrategy(ch, live)
					})
				}
			}
		})
	})
}

func (a *application) openStrategyTester(id int64) {
	defer a.publishUI()
	a.stratOpen = true
	if id > 0 {
		a.stratID = id
		return
	}
	entries := a.strategyEntries()
	for _, e := range entries {
		if e.ind.ID == a.stratID {
			return
		}
	}
	if len(entries) > 0 {
		a.stratID = entries[0].ind.ID
	} else {
		a.stratID = 0
	}
}

func (a *application) addBuiltinStrategy(key string) {
	defer a.publishUI()
	k, ok := kindOf(key)
	if !ok {
		return
	}
	a.addIndicator(k)
	if n := len(a.indicators); n > 0 {
		a.stratID = a.indicators[n-1].ID
	}
}

func (a *application) strategyLegendPill(t *ui.Theme, k palette, id int64, kind *indKind, res *pine.StrategyResult) {
	tint, ink := k.up, k.upInk
	if res.NetProfit < 0 {
		tint, ink = k.down, k.downInk
	} else if res.TotalTrades == 0 && res.PosSide == 0 {
		tint, ink = k.muted, t.TextMuted
	}
	pillText := lang.F("回测 %s (%d笔)", pctText(res.NetProfitPct, 1), res.TotalTrades)
	b := ui.ButtonBase().Key(fmt.Sprintf("strat-pill-%d", id)).Style(mygostyle.Height(19), mygostyle.Padding(0, 6, 0, 6), mygostyle.Margin(0, 4, 0, 0), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(4), mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.BorderWidth(1), mygostyle.BorderColor(tint.Alpha(0.45))).Label(lang.F("%s 策略回测", kind.short)).Tooltip(lang.T("打开策略回测报告（Alt+B）"))

	b.Style(mygostyle.Background(tint.Alpha(0.14)), mygostyle.Hover(mygostyle.Background(tint.Alpha(0.24))))
	b.Children(func() {
		fixedText(ui.Span{Text: pillText, Style: mygostyle.Of(mygostyle.FontSize(11), mygostyle.FontWeight(600), mygostyle.TextColor(ink), mygostyle.FontFeatures("tnum"))})
	}).OnClick(func() {
		a.openStrategyTester(id)
	})
}

func strategyCommissionText(cfg pine.StrategyConfig) string {
	if cfg.CommissionValue <= 0 {
		return "0%"
	}
	switch cfg.CommissionType {
	case "cash_per_order":
		return lang.F("%s/笔", formatUSD(cfg.CommissionValue))
	case "cash_per_contract":
		return lang.F("%s/份", formatUSD(cfg.CommissionValue))
	default:
		return strconv.FormatFloat(cfg.CommissionValue, 'f', -1, 64) + "%"
	}
}

func strategySignalText(tr pine.StrategyTrade) string {
	en := lang.T(tr.EntryID)
	ex := lang.T(tr.ExitID)
	switch {
	case en != "" && ex != "" && ex != en:
		return en + " → " + ex
	case en != "":
		return en
	case ex != "":
		return ex
	default:
		return "—"
	}
}

func (a *application) jumpToStrategyBar(barIdx int) {
	bars, _ := a.displayBars()
	n := len(bars)
	if n == 0 || a.plotW <= 0 {
		return
	}
	i := min(max(barIdx, 0), n-1)
	if n == len(a.bars) {
		a.centerOn(i)
	} else {
		right := float32(i) + (a.plotW/2-a.view.spacing/2)/a.view.spacing
		a.view.offset = right - float32(n-1)
		a.clampView(&a.view, a.plotW, n)
	}
	a.scale = prices{}
	a.syncTime()
}

// strategyDialog renders the interactive Strategy Tester modal with KPI cards,
// native equity curve + underwater drawdown chart, and click-to-jump trade list.
func (a *application) strategyDialog(t *ui.Theme, k palette) {
	c := ui.Current()
	if !a.stratOpen {
		return
	}
	size := c.Size()
	a.tradingModal("strategy-report", func() { a.stratOpen = false }, func() bool { return a.stratOpen }, func(backdrop, panel ui.Element) {
		backdrop.Style(mygostyle.Background(mygostyle.RGBA(0, 0, 0, 0.45)))

		panel.Style(mygostyle.Width(func() float32 { return min(900, size.Get().Width-32) })).Style(mygostyle.Height(func() float32 { return min(680, size.Get().Height-48) })).Style(mygostyle.Radius(10), mygostyle.Background(k.bg), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line), mygostyle.Shadow(mygostyle.BoxShadow{Y: 12, Blur: 40, Color: mygostyle.RGBA(0, 0, 0, 0.35)})).Label(lang.T("策略回测"))
		ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill)).Children(func() {
			dialogHeader(t, k, "策略回测", "关闭策略回测", func() { a.stratOpen, a.stratMenu = false, false; a.publishUI() })
			tradeRegion(a, func() strategySelection { return strategySelection{a.stratID, len(a.indicators)} }, func() {
				entries := a.strategyEntries()
				ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(42), mygostyle.NoShrink(true), mygostyle.Padding(0, 18), mygostyle.Align(mygostyle.Center)).Children(func() {
					a.strategyPicker(t, k, "strat-picker", lang.T("选择策略回测"), &a.stratMenu, a.stratID, false)
				})
				if len(entries) == 0 {
					a.strategyEmptyState(t, k)
					return
				}
				active := entries[0]
				for _, e := range entries {
					if e.ind.ID == a.stratID {
						active = e
						break
					}
				}
				a.stratID = active.ind.ID

				ui.ScrollView().Key("strat-report-body").Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(0)).Children(func() {
					ui.Column().Style(mygostyle.Width(mygostyle.Fill)).Children(func() {
						if len(entries) > 1 {
							ui.Row().Key("strat-tabs").Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Padding(0, 24, 8, 24), mygostyle.Gap(6), mygostyle.Align(mygostyle.Center)).Children(func() {
								for _, e := range entries {
									sel := e.ind.ID == active.ind.ID
									eid := e.ind.ID
									tab := ui.ButtonBase().Key(fmt.Sprintf("strat-tab-%d", eid)).Style(mygostyle.Height(28), mygostyle.Padding(0, 10, 0, 10), mygostyle.Radius(6), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Cursor(mygostyle.CursorPointer)).Label(lang.T(e.kind.name))
									ink := t.TextMuted
									switch {
									case sel:
										tab.Style(mygostyle.Background(k.chosen), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.accent.Alpha(0.6)))
										ink = k.accent
									default:
										tab.Style(mygostyle.Hover(mygostyle.Background(k.hover)))

										tab.Style(mygostyle.Background(k.field), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line))
									}

									text := lang.T(e.kind.name)
									if e.res != nil {
										text += " " + pctText(e.res.NetProfitPct, 1)
									}
									tradeChoiceLabel(tab, text, 12, 600, ink, t.Text, !sel).Style(mygostyle.FontFeatures("tnum"))
									tab.OnClick(func() {
										a.stratID = eid
										a.publishUI()
									})
								}
							})
						}

						bars, _ := a.displayBars()
						a.strategyRangeBounds(bars)
						cfg := active.kind.script.Strategy
						base, _ := a.names(a.symbol)
						iv, _ := intervalOf(a.interval)
						sub := fmt.Sprintf("%s · %s · %s · %s",
							lang.T(active.kind.name),
							base+a.after(a.symbol),
							iv.name(),
							lang.F("初始资金 %s · 手续费 %s", formatWholeUSD(cfg.InitialCapital), strategyCommissionText(cfg)),
						)
						ui.Text(sub).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.Padding(0, 18, 8, 24), mygostyle.SingleLine(true))
						ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Padding(0, 24, 9, 24), mygostyle.Gap(6)).Children(func() {
							ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(6), mygostyle.Align(mygostyle.Center)).Children(func() {
								ui.Text(lang.T("回测区间")).Style(mygostyle.FontSize(12), mygostyle.FontWeight(600), mygostyle.Width(60), mygostyle.NoShrink(true), mygostyle.SingleLine(true))
								tradeRegion(a, func() string { return a.stratRange.Preset }, func() {
									presets := []tradeOption{
										{"30d", lang.T("最近30天")}, {"60d", lang.T("最近60天")},
										{"180d", lang.T("最近180天")}, {"1y", lang.T("最近1年")},
									}
									tradeSegments(t, k, "strat-range", presets, a.stratRange.Preset, false, func(p string) {
										defer a.publishUI()
										a.stratRange.Preset = p
										a.stratRange.From, a.stratRange.To = "", ""
										bars, _ := a.displayBars()
										a.strategyRangeBounds(bars)
									})
								})
								ui.Text(lang.T("开始日期")).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.NoShrink(true), mygostyle.SingleLine(true))

								fromValue := modelValue(a, func() string { return a.stratRange.From })
								ui.TextInput(fromValue).OnChange(func() { a.stratRange.From = fromValue.Peek(); a.stratRange.Preset = "custom"; a.publishUI() }).
									Placeholder(strategyDateLayout).Key("strat-range-from").Style(mygostyle.Width(106), mygostyle.Height(30), mygostyle.FontSize(12), mygostyle.FontFeatures("tnum"), mygostyle.Background(k.field)).Label(lang.T("开始日期"))
								ui.Text(lang.T("结束日期")).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.NoShrink(true), mygostyle.SingleLine(true))

								toValue := modelValue(a, func() string { return a.stratRange.To })
								ui.TextInput(toValue).OnChange(func() { a.stratRange.To = toValue.Peek(); a.stratRange.Preset = "custom"; a.publishUI() }).
									Placeholder(strategyDateLayout).Key("strat-range-to").Style(mygostyle.Width(106), mygostyle.Height(30), mygostyle.FontSize(12), mygostyle.FontFeatures("tnum"), mygostyle.Background(k.field)).Label(lang.T("结束日期"))
							})
						})
						ui.DynamicOn(modelValue(a, func() strategyReportRange {
							bars, _ := a.displayBars()
							var last int64
							if len(bars) > 0 {
								last = bars[len(bars)-1].T
							}
							current := a.series[active.ind.ID]
							var result *pine.StrategyResult
							if current != nil && current.vm != nil {
								result = current.vm.Strategy
							}
							return strategyReportRange{a.stratRange.Preset, a.stratRange.From, a.stratRange.To, len(bars), last, result}
						}).Get, func(state strategyReportRange) {
							bars, _ := a.displayBars()
							from, to, ok := a.strategyRangeBounds(bars)
							res := state.result
							if ok {
								if ranged := a.strategyRangedResult(active, from, to); ranged != nil {
									res = ranged
								}
							}
							if res == nil {
								res = &pine.StrategyResult{InitialCapital: active.kind.script.Strategy.InitialCapital, Equity: active.kind.script.Strategy.InitialCapital, Cash: active.kind.script.Strategy.InitialCapital}
							}
							if !ok && a.stratRange.invalid != "" {
								ui.Text(a.stratRange.invalid).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(k.accent), mygostyle.Padding(0, 24), mygostyle.SingleLine(true))
							}
							ui.Box().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(1), mygostyle.NoShrink(true), mygostyle.Background(k.line))

							a.strategyKPIs(t, k, res)

							ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Padding(2, 24, 10, 24), mygostyle.Gap(6)).Children(func() {
								ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Align(mygostyle.Center)).Children(func() {
									ui.Text(lang.T("资金曲线与回撤")).Style(mygostyle.FontSize(12.5), mygostyle.FontWeight(600), mygostyle.Grow(1), mygostyle.SingleLine(true))
									ui.Text(lang.F("当前权益 %s · 基准 %s", formatUSD(res.Equity), formatWholeUSD(res.InitialCapital))).
										Style(mygostyle.FontSize(11.5), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
								})
								ui.Box().Key("strat-equity-curve").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(148), mygostyle.Radius(8), mygostyle.Background(k.field), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line)).
									Draw(func(p *ui.Painter, r ui.Rect) {
										drawStrategyEquityCurve(p, r, res, k)
									})
							})

							ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Padding(0, 24, 6, 24), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
								ui.Text(lang.T("成交明细")).Style(mygostyle.FontSize(12.5), mygostyle.FontWeight(600), mygostyle.SingleLine(true))
								ui.Text(strconv.Itoa(len(res.Trades))).Style(mygostyle.FontSize(12), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
								ui.Box().Style(mygostyle.Grow(1))
								ui.Text(lang.T("点击任意一笔跳转到图表对应 K 线")).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
							})
							ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Height(28), mygostyle.Padding(0, 24), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), mygostyle.BorderColor(k.line), mygostyle.BorderWidth(0, 0, 1, 0)).Children(func() {
								ui.Text(lang.T("时间")).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.Width(116), mygostyle.NoShrink(true), mygostyle.SingleLine(true))
								ui.Text("#").Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.Width(32), mygostyle.NoShrink(true), mygostyle.SingleLine(true))
								ui.Text(lang.T("方向")).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.Width(48), mygostyle.NoShrink(true), mygostyle.SingleLine(true))
								ui.Text(lang.T("信号")).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.Width(164), mygostyle.NoShrink(true), mygostyle.SingleLine(true))
								ui.Text(lang.T("开仓价")).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.SingleLine(true))
								ui.Text(lang.T("平仓价")).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.SingleLine(true))
								ui.Text(lang.T("收益率")).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.Width(78), mygostyle.NoShrink(true), mygostyle.TextAlign(mygostyle.End), mygostyle.SingleLine(true))
								ui.Text(lang.T("净盈亏")).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.Width(98), mygostyle.NoShrink(true), mygostyle.TextAlign(mygostyle.End), mygostyle.SingleLine(true))
							})
							ui.Column().Style(mygostyle.Width(mygostyle.Fill)).Children(func() {
								if len(res.Trades) == 0 {
									ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(26, 24), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center)).Children(func() {
										ui.Text(lang.T("当前 K 线范围内还没有产生完整平仓交易")).Style(mygostyle.FontSize(12.5), mygostyle.TextColor(t.TextMuted), mygostyle.TextAlign(mygostyle.Center))
									})
									return
								}
								ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(2, 0, 10, 0)).Children(func() {
									for _, tr := range res.Trades {
										trade := tr
										sideText, sideTint, sideInk := lang.T("多"), k.up, k.upInk
										if trade.Side < 0 {
											sideText, sideTint, sideInk = lang.T("空"), k.down, k.downInk
										}
										pnlCol := k.move(trade.PnL)
										row := ui.Row().Key(fmt.Sprintf("strat-trade-%d", trade.ID)).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(32), mygostyle.NoShrink(true), mygostyle.Padding(0, 24), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), mygostyle.BorderColor(k.line.Alpha(0.5)), mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.BorderWidth(0, 0, 1, 0)).Label(lang.F("跳转到第 %d 笔交易", trade.ID))
										row.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
										row.Children(func() {
											ui.Text(strategyTradeTime(trade)).Style(mygostyle.FontSize(12), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(t.TextMuted), mygostyle.Width(116), mygostyle.NoShrink(true), mygostyle.SingleLine(true))
											ui.Text(strconv.Itoa(trade.ID)).Style(mygostyle.FontSize(12), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(t.TextMuted), mygostyle.Width(32), mygostyle.NoShrink(true), mygostyle.SingleLine(true))
											ui.Row().Style(mygostyle.Width(48), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center)).Children(func() {
												ui.Box().Style(mygostyle.Padding(2, 7), mygostyle.Radius(4), mygostyle.Background(sideTint.Alpha(0.16))).Children(func() {
													ui.Text(sideText).Style(mygostyle.FontSize(11.5), mygostyle.FontWeight(600), mygostyle.TextColor(sideInk), mygostyle.SingleLine(true))
												})
											})
											ui.Text(strategySignalText(trade)).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.Width(164), mygostyle.NoShrink(true), mygostyle.SingleLine(true))
											ui.Text(a.commaPrice(a.symbol, trade.Entry)).Style(mygostyle.FontSize(12), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(t.Text), mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.SingleLine(true))
											ui.Text(a.commaPrice(a.symbol, trade.Exit)).Style(mygostyle.FontSize(12), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(t.Text), mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.SingleLine(true))
											ui.Text(pctText(trade.ReturnPct, 2)).Style(mygostyle.FontSize(12), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(pnlCol), mygostyle.Width(78), mygostyle.NoShrink(true), mygostyle.TextAlign(mygostyle.End), mygostyle.SingleLine(true))
											ui.Text(formatSignedUSD(trade.PnL)).Style(mygostyle.FontSize(12), mygostyle.FontWeight(600), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(pnlCol), mygostyle.Width(98), mygostyle.NoShrink(true), mygostyle.TextAlign(mygostyle.End), mygostyle.SingleLine(true))
										})
										row.OnClick(func() {
											barIdx := trade.EntryBar
											a.jumpToStrategyBar(barIdx)
											a.stratOpen = false
											a.publishUI()
										})
									}
								})
							})
						})
					})
				})

				ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(54), mygostyle.NoShrink(true), mygostyle.Padding(0, 24), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center), mygostyle.BorderColor(k.line), mygostyle.BorderWidth(1, 0, 0, 0)).Children(func() {
					indID := active.ind.ID
					ui.PrimaryButton(lang.T("应用到实盘")).Key("strat-auto").OnClick(func() {
						// Go through the same binding path as the dialog's picker:
						// changing a live strategy must stop an armed run instead
						// of swapping signals under a still-running instance.
						a.chooseStrategy(strategyChoice{indID: indID}, true)
						a.autoState().Dialog = true
						a.stratOpen = false
						a.publishUI()
					})
					ui.Button(lang.T("参数设置")).Key("strat-settings").OnClick(func() {
						a.stratOpen = false
						a.publishUI()
						a.openIndicator(indID)
					})
					ui.Button(lang.T("导出 Excel")).Key("strat-export-excel").Label(lang.T("把当前回测报告导出为 Excel 文件")).OnClick(func() {
						a.exportStrategyExcel()
					})
					ui.Box().Style(mygostyle.Grow(1))
					ui.PrimaryButton(lang.T("关闭")).Key("strat-close").OnClick(func() {
						a.stratOpen = false
						a.publishUI()
					})
				})
			})
		})
	})
}

type strategyReportRange struct {
	preset, from, to string
	bars             int
	last             int64
	result           *pine.StrategyResult
}

type strategySelection struct {
	id         int64
	indicators int
}

func (a *application) strategyEmptyState(t *ui.Theme, k palette) {
	ui.Box().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(1), mygostyle.NoShrink(true), mygostyle.Background(k.line))
	ui.Column().Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.Padding(32, 48), mygostyle.Gap(16), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center)).Children(func() {
		ui.Text(lang.T("当前图表还没有回测策略")).Style(mygostyle.FontSize(16), mygostyle.FontWeight(600), mygostyle.TextColor(t.Text))
		ui.Text(lang.T("原生支持 Pine Script v5/v6 strategy() 脚本：无未来函数逐根撮合、手续费与滑点计算、图表开平仓标记与绩效报告。你可以一键添加内置策略，或在「指标」里导入自己的 Pine 策略代码。")).
			Style(mygostyle.FontSize(13), mygostyle.TextColor(t.TextMuted), mygostyle.MaxWidth(520), mygostyle.TextAlign(mygostyle.Center))
		ui.Row().Style(mygostyle.Gap(10), mygostyle.Padding(8, 0, 0, 0), mygostyle.Align(mygostyle.Center)).Children(func() {
			ui.PrimaryButton(lang.T("添加双均线交叉策略")).Key("strat-add-ma").OnClick(func() {
				a.addBuiltinStrategy("strat_ma_cross")
			})
			ui.Button(lang.T("添加超级趋势策略")).Key("strat-add-st").OnClick(func() {
				a.addBuiltinStrategy("strat_supertrend")
			})
		})
	})
	ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(54), mygostyle.NoShrink(true), mygostyle.Padding(0, 24), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center), mygostyle.BorderColor(k.line), mygostyle.BorderWidth(1, 0, 0, 0)).Children(func() {
		ui.Button(lang.T("打开指标列表")).Key("strat-open-ind").OnClick(func() {
			a.stratOpen = false
			a.publishUI()
			a.indList, a.indFocus, a.indQuery = true, true, ""
		})
		ui.Box().Style(mygostyle.Grow(1))
		ui.Button(lang.T("关闭")).Key("strat-empty-close").OnClick(func() {
			a.stratOpen = false
			a.publishUI()
		})
	})
}

func (a *application) strategyKPIs(t *ui.Theme, k palette, res *pine.StrategyResult) {
	winRateText := "—"
	if res.TotalTrades > 0 {
		winRateText = fmt.Sprintf("%.1f%%", res.WinRate)
	}
	pfText, pfSub := "—", ""
	switch {
	case res.TotalTrades == 0:
		pfText = "—"
	case math.IsInf(res.ProfitFactor, 1):
		pfText = "∞"
		pfSub = lang.T("无亏损")
	default:
		pfText = fmt.Sprintf("%.2f", res.ProfitFactor)
	}
	ddText, ddSub := "0.00%", "$0.00"
	ddCol := t.Text
	if res.MaxDrawdownPct >= 0.005 {
		ddText = fmt.Sprintf("-%.2f%%", res.MaxDrawdownPct)
		ddSub = "-" + formatUSD(res.MaxDrawdown)
		ddCol = k.downInk
	}
	sharpeText := "—"
	sharpeCol := t.Text
	if res.TotalTrades > 0 || res.PosSide != 0 {
		sharpeText = fmt.Sprintf("%.2f", res.SharpeRatio)
		if res.SharpeRatio > 0 {
			sharpeCol = k.upInk
		} else if res.SharpeRatio < 0 {
			sharpeCol = k.downInk
		}
	}
	tradesSub := lang.T("空仓")
	if res.PosSide != 0 {
		tradesSub = lang.T("持仓中")
	}
	avgWinText := "—"
	avgWinCol := t.TextMuted
	if res.WinningTrades > 0 {
		avgWinText = formatSignedUSD(res.AvgWin)
		avgWinCol = k.upInk
	}
	avgLossText := "—"
	avgLossCol := t.TextMuted
	if res.LosingTrades > 0 {
		avgLossText = formatSignedUSD(res.AvgLoss)
		avgLossCol = k.downInk
	}

	kpiCard := func(title, value, note string, valCol, noteCol mygostyle.Color) {
		ui.Column().Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Height(68), mygostyle.Padding(8, 12), mygostyle.Gap(2), mygostyle.Radius(8), mygostyle.Background(k.field), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line)).Children(func() {
			ui.Text(title).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
			ui.Text(value).Style(mygostyle.FontSize(15), mygostyle.FontWeight(700), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(valCol), mygostyle.SingleLine(true))
			if note != "" {
				ui.Text(note).Style(mygostyle.FontSize(11), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(noteCol), mygostyle.SingleLine(true))
			}
		})
	}
	ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Padding(12, 24, 8, 24), mygostyle.Gap(8)).Children(func() {
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8)).Children(func() {
			kpiCard(lang.T("净利润"), formatSignedUSD(res.NetProfit), pctText(res.NetProfitPct, 2), k.move(res.NetProfit), k.move(res.NetProfit))
			kpiCard(lang.T("胜率"), winRateText, lang.F("%d胜 / %d负", res.WinningTrades, res.LosingTrades), t.Text, t.TextMuted)
			kpiCard(lang.T("盈亏比"), pfText, pfSub, t.Text, t.TextMuted)
			kpiCard(lang.T("最大回撤"), ddText, ddSub, ddCol, t.TextMuted)
		})
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8)).Children(func() {
			kpiCard(lang.T("夏普比率"), sharpeText, lang.T("年化"), sharpeCol, t.TextMuted)
			kpiCard(lang.T("总成交"), strconv.Itoa(res.TotalTrades), tradesSub, t.Text, t.TextMuted)
			kpiCard(lang.T("平均盈利"), avgWinText, lang.F("%d笔盈利", res.WinningTrades), avgWinCol, t.TextMuted)
			kpiCard(lang.T("平均亏损"), avgLossText, lang.F("%d笔亏损", res.LosingTrades), avgLossCol, t.TextMuted)
		})
	})
}

// drawStrategyEquityCurve paints the mark-to-market equity curve (top) and
// underwater drawdown curve (bottom) inside r.
func drawStrategyEquityCurve(p *ui.Painter, r ui.Rect, res *pine.StrategyResult, k palette) {
	if r.W <= 32 || r.H <= 32 {
		return
	}
	curve := res.EquityCurve
	if len(curve) == 0 {
		curve = []float64{res.InitialCapital}
	}
	const padL, padR, padT, padB, gap = float32(12), float32(74), float32(10), float32(8), float32(6)
	innerW := max(r.W-padL-padR, 10)
	innerH := max(r.H-padT-padB-gap, 20)
	eqH := float32(math.Round(float64(innerH * 0.68)))
	ddH := max(innerH-eqH, 14)

	eqRect := ui.Rect{X: r.X + padL, Y: r.Y + padT, W: innerW, H: eqH}
	ddRect := ui.Rect{X: r.X + padL, Y: eqRect.Y + eqH + gap, W: innerW, H: ddH}

	// Build underwater drawdown % series and downsample when bars > canvas pixels.
	ddFull := make([]float64, len(curve))
	peak := res.InitialCapital
	maxDD := 0.0
	for i, v := range curve {
		if v > peak {
			peak = v
		}
		if peak > 0 {
			dd := (peak - v) / peak * 100.0
			ddFull[i] = dd
			if dd > maxDD {
				maxDD = dd
			}
		}
	}
	maxPts := max(int(innerW), 2)
	eqPts := curve
	ddPts := ddFull
	if len(curve) > maxPts {
		eqPts = make([]float64, maxPts)
		ddPts = make([]float64, maxPts)
		for b := range maxPts {
			i0 := b * len(curve) / maxPts
			i1 := (b + 1) * len(curve) / maxPts
			if i1 <= i0 {
				i1 = i0 + 1
			}
			eqPts[b] = curve[i1-1]
			worstDD := 0.0
			for j := i0; j < i1 && j < len(ddFull); j++ {
				if ddFull[j] > worstDD {
					worstDD = ddFull[j]
				}
			}
			ddPts[b] = worstDD
		}
	}

	lo, hi := res.InitialCapital, res.InitialCapital
	for _, v := range eqPts {
		lo, hi = min(lo, v), max(hi, v)
	}
	minSpan := max(res.InitialCapital*0.005, 10.0)
	if hi-lo < minSpan {
		midVal := (lo + hi) / 2
		lo, hi = midVal-minSpan/2, midVal+minSpan/2
	} else {
		pad := (hi - lo) * 0.12
		lo, hi = lo-pad, hi+pad
	}
	yEq := func(v float64) float32 {
		return eqRect.Y + float32((hi-v)/(hi-lo))*eqRect.H
	}
	s := p.Scale()
	px := 1 / s
	mid := func(v float32) float32 { return (float32(math.Floor(float64(v*s))) + 0.5) / s }

	col := k.up
	ink := k.upInk
	if res.NetProfit < 0 {
		col = k.down
		ink = k.downInk
	}

	// Equity pane.
	p.Clip(eqRect, 0, func() {
		initY := mid(yEq(res.InitialCapital))
		dash(p, eqRect.X, initY, eqRect.X+eqRect.W, initY, px, k.muted.Alpha(0.55), "")
		if len(eqPts) == 1 {
			y0 := mid(yEq(eqPts[0]))
			p.Line(eqRect.X, y0, eqRect.X+eqRect.W, y0, 2, col)
			return
		}
		xs := make([]float32, len(eqPts))
		ys := make([]float32, len(eqPts))
		for i, v := range eqPts {
			xs[i] = eqRect.X + eqRect.W*float32(i)/float32(len(eqPts)-1)
			ys[i] = yEq(v)
		}
		var area ui.Path
		area.MoveTo(xs[0], ys[0])
		for i := 1; i < len(eqPts); i++ {
			area.LineTo(xs[i], ys[i])
		}
		area.LineTo(xs[len(eqPts)-1], eqRect.Y+eqRect.H).LineTo(xs[0], eqRect.Y+eqRect.H).Close()
		p.FillPathGradient(&area, ui.LinearGradient{From: col.Alpha(0.24), To: col.Alpha(0.02), Angle: 180})

		line := liner{p: p, w: 1.8, c: col}
		for i := range eqPts {
			line.lineTo(xs[i], ys[i])
		}
		line.flush()
	})

	// Subtle separator between equity and drawdown panes.
	sepY := mid(eqRect.Y + eqH + gap/2)
	p.Line(r.X+padL, sepY, r.X+r.W-padR, sepY, px, k.line)

	// Underwater drawdown pane.
	ddMax := max(maxDD*1.15, 1.0)
	yDD := func(dd float64) float32 {
		return ddRect.Y + float32(dd/ddMax)*ddRect.H
	}
	p.Clip(ddRect, 0, func() {
		p.Line(ddRect.X, mid(ddRect.Y), ddRect.X+ddRect.W, mid(ddRect.Y), px, k.muted.Alpha(0.35))
		if len(ddPts) >= 2 && maxDD > 0 {
			var area ui.Path
			area.MoveTo(ddRect.X, ddRect.Y)
			line := liner{p: p, w: 1.2, c: k.down.Alpha(0.85)}
			for i, dd := range ddPts {
				x := ddRect.X + ddRect.W*float32(i)/float32(len(ddPts)-1)
				y := yDD(dd)
				area.LineTo(x, y)
				line.lineTo(x, y)
			}
			area.LineTo(ddRect.X+ddRect.W, ddRect.Y).Close()
			p.FillPath(&area, k.down.Alpha(0.22))
			line.flush()
		}
	})

	// Right-side scale annotations.
	axX := eqRect.X + eqRect.W + 8
	label(p, axX, eqRect.Y+5, span(formatWholeUSD(hi), 10, k.muted, 0), alignStart)
	lastY := min(max(yEq(res.Equity), eqRect.Y+18), eqRect.Y+eqRect.H-5)
	label(p, axX, lastY, span(formatWholeUSD(res.Equity), 10.5, ink, 600), alignStart)

	label(p, axX, ddRect.Y+5, span("0%", 9.5, k.muted, 0), alignStart)
	if maxDD >= 0.01 {
		label(p, axX, ddRect.Y+ddRect.H-4, span(fmt.Sprintf("-%.1f%%", maxDD), 9.5, k.downInk, 500), alignStart)
	}
}
