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
	"candle/trading"
)

type realLevel struct {
	Revision         int
	Key, Label, Kind string
	Tone             string // "sl" = stop loss (red), "tp" = take profit (green)
	Price            float64
	Y                float32
	Position         trading.Position
	Order            trading.Order
}

// realStopColor is the chart's semantic colour for a stop line: losses red,
// targets green. Other levels fall back to the caller's default.
func realStopColor(tone string, fallback, sl, tp mygostyle.Color) mygostyle.Color {
	switch tone {
	case "sl":
		return sl
	case "tp":
		return tp
	}
	return fallback
}

func realValue(s string) float64 { v, _ := strconv.ParseFloat(s, 64); return v }

// defaultRealLeverage is used for percentage sizing when neither an open
// position nor the exchange's account setting could be read. The user's
// preferred default is 10x; the UI labels it as a fallback so it is clear the
// value is not the exchange's live setting.
const defaultRealLeverage = 10.0

// The live toolbar opens in percentage mode at 50% of available funds; the
// user can still switch to a fixed quantity from the same menu.
const (
	defaultRealSizeMode = "percent"
	defaultRealSizePct  = 0.5
)

// realSizes are the share-of-funds choices on the live toolbar. Paper trading
// keeps its own list; the live bar adds an 80% option.
var realSizes = []float64{0.1, 0.25, 0.5, 0.8, 1}

// realLeverage is the leverage the exchange uses for the account's symbol.
// An open position is the most authoritative source; when there is no position
// the exchange's account leverage setting is used. If neither is available a
// perpetual contract falls back to defaultRealLeverage (10x); spot returns 0
// because spot has no leverage.
func (a *application) realLeverage() float64 {
	s := &a.realTrade
	for _, p := range s.Positions {
		if p.Symbol != s.Symbol {
			continue
		}
		if v := realValue(p.Leverage); v > 0 {
			return v
		}
	}
	for _, l := range s.AccountLeverages {
		if !strings.EqualFold(l.Symbol, s.Symbol) {
			continue
		}
		if s.MarginMode != "" && l.MarginMode != "" && !strings.EqualFold(l.MarginMode, s.MarginMode) {
			continue
		}
		if s.PositionSide != "" && l.PositionSide != "" && l.PositionSide != "net" && !strings.EqualFold(l.PositionSide, s.PositionSide) {
			continue
		}
		if l.Value > 0 {
			return l.Value
		}
	}
	// Never borrow another symbol's leverage. For perpetuals use the agreed
	// fallback so percentage sizing does not silently collapse to 1x.
	if s.Config.Market == trading.Perpetual {
		return defaultRealLeverage
	}
	return 0
}

func (a *application) realLeverageSource() string {
	s := &a.realTrade
	for _, p := range s.Positions {
		if p.Symbol == s.Symbol && realValue(p.Leverage) > 0 {
			return lang.T("来自当前持仓")
		}
	}
	for _, l := range s.AccountLeverages {
		if strings.EqualFold(l.Symbol, s.Symbol) && l.Value > 0 {
			return lang.T("来自交易所账户设置")
		}
	}
	if s.Config.Market == trading.Perpetual {
		return lang.T("默认值")
	}
	return ""
}

func realPositionModeText(mode string) string {
	switch mode {
	case "hedge":
		return lang.T("双向")
	case "net":
		return lang.T("单向")
	}
	return lang.T("自动")
}

func (a *application) realLeverageText() string {
	if v := a.realLeverage(); v > 0 {
		return leverageText(v)
	}
	return "—"
}

// realAccountProfiles is the saved, usable API accounts offered by the live
// bar's leverage/account button. Stored profiles are loaded on first use so
// the menu works without first opening the exchange API dialog.
func (a *application) realAccountProfiles() []trading.Config {
	s := &a.trading
	if len(s.Profiles) == 0 && a.tradingPath() != "" {
		if profiles, err := trading.LoadConfigs(a.tradingPath()); err == nil {
			s.Profiles = profiles
		}
	}
	out := make([]trading.Config, 0, len(s.Profiles))
	for _, p := range s.Profiles {
		if p.Validate() == nil {
			out = append(out, p)
		}
	}
	return out
}

// realOrderAmount turns the selected size mode into the quantity sent to the
// exchange. Fixed uses the typed amount; percent sizes from available quote,
// leverage and the current price, mirroring the paper account's size control.
// The note is shown in the confirmation so the final quantity is always visible.
func (a *application) realOrderAmount(side, price string) (string, string) {
	s := &a.realTrade
	if s.SizeMode != "percent" {
		return strings.TrimSpace(s.Amount), ""
	}
	pct := s.SizePct
	if pct <= 0 || pct > 1 {
		pct = 1
	}
	_, free, _ := a.realBalance()
	if free <= 0 {
		return "", lang.T("可用计价币余额不足，无法按百分比下单")
	}
	spotQuote := s.Config.Market == trading.Spot && s.QuantityUnit == "quote"
	lev := 1.0
	if s.Config.Market == trading.Perpetual {
		if v := a.realLeverage(); v > 0 {
			lev = v
		}
	}
	if spotQuote {
		amount := floorText(free * pct)
		return amount, lang.F("按可用余额 %s × %s 估算的计价币金额", sizeText(pct), leverageText(lev))
	}
	px := realValue(price)
	// A chart on another symbol must not price this account's order: ETH's
	// 3000 would size a BTC order about thirty times too large.
	if px <= 0 && a.realSymbolHere() {
		if p, ok := a.livePrice(); ok {
			px = p
		}
	}
	if px <= 0 {
		for _, p := range s.Positions {
			if p.Symbol == s.Symbol {
				px = realValue(p.MarkPrice)
				break
			}
		}
	}
	if px <= 0 {
		return "", lang.T("无法取得价格，无法按百分比下单")
	}
	// Perpetual size must respect the exchange's lot size and minimums; the
	// spec book keeps fixed and percent modes consistent with what the
	// exchange will actually accept.
	if s.Config.Market == trading.Perpetual {
		amount, unitKey, notional, err := trading.PercentAmount(s.Config.Exchange, s.Symbol, px, free, pct, lev)
		unit := lang.T(map[string]string{"base": "基础币", "contracts": "张"}[unitKey])
		sp, _ := trading.OrderSpec(s.Config.Exchange, s.Symbol)
		switch err {
		case trading.ErrNoSpec:
			return "", lang.T("此品种的下单规格未知，请切换到固定数量手动输入")
		case trading.ErrBelowMinQty:
			return "", lang.F("按百分比估算的数量 %s %s 低于交易所最小下单数量 %s %s，请提高百分比或改用固定数量", amount, unit, trading.FormatQty(sp.MinQty, sp.Step), unit)
		case trading.ErrBelowNotional:
			return "", lang.F("按百分比估算的名义金额 %s USDT 低于交易所最低 %s USDT，请提高百分比或改用固定数量", a.realMoney(notional), a.realMoney(sp.MinValue(px)))
		}
		return amount, lang.F("%s 可用 %s × %s × 杠杆 %s ÷ 市价估算为 %s %s（约 %s）", lang.T("按"), a.realMoney(free), sizeText(pct), leverageText(lev), amount, unit, a.realMoney(notional))
	}
	amount := floorText(free * pct * lev / px)
	return amount, lang.F("%s 可用 %s × %s × 杠杆 %s ÷ 市价估算为 %s %s", lang.T("按"), a.realMoney(free), sizeText(pct), leverageText(lev), amount, lang.T("基础币"))
}

// floorText is a spot size at six decimals, rounded down so it never asks
// for more than the funds it was sized from.
func floorText(v float64) string {
	return strconv.FormatFloat(trading.FloorToStep(v, 1e-6), 'f', 6, 64)
}

func (a *application) realVisibleHere() bool {
	s := &a.realTrade
	if !s.On || a.cell != a.activeCell() || a.replay.active || a.replay.picking || s.MappingErr != "" {
		return false
	}
	id, err := a.realIdentity()
	return err == nil && id == s.identity
}

func (a *application) realStatus() string {
	s := &a.realTrade
	if s.GuardBusy {
		return lang.T("正在核对成交保护…")
	}
	if s.Writing {
		return lang.T("正在提交真实交易…")
	}
	if s.Querying && s.Updated.IsZero() {
		return lang.T("正在查询真实账户…")
	}
	if s.MappingErr != "" {
		return s.MappingErr
	}
	if s.BalanceErr != "" || s.PositionErr != "" || s.OrderErr != "" {
		return lang.T("账户查询失败，交易已暂停")
	}
	if s.Updated.IsZero() {
		return lang.T("尚未取得交易所账户数据")
	}
	if time.Since(s.Updated) > 12*time.Second {
		return lang.T("账户数据已过期，请刷新")
	}
	return lang.F("交易所数据 %s · 每 2 秒刷新", s.Updated.Format("15:04:05"))
}

// realStatusShort is the terse status shown at the bar's right edge. The full
// status lives in the 真实交易统计 dialog; on the bar only the essentials fit.
func (a *application) realStatusShort() string {
	s := &a.realTrade
	switch {
	case s.GuardBusy:
		return lang.T("核对中")
	case s.Writing:
		return lang.T("提交中")
	case s.Querying && s.Updated.IsZero():
		return lang.T("查询中")
	case s.MappingErr != "" || s.BalanceErr != "" || s.PositionErr != "" || s.OrderErr != "":
		return lang.T("账户异常")
	case s.Updated.IsZero():
		return lang.T("未连接")
	case time.Since(s.Updated) > 12*time.Second:
		return lang.T("数据过期")
	}
	return s.Updated.Format("15:04:05")
}

// realBarSize returns the toolbar's width and its one-line height.
func realBarSize(chart ui.Size) (float32, float32) {
	return max(float32(320), min(float32(1060), chart.Width-axisW-20)), 40
}

// realBarRoom is how far the bar's top-left can travel across and down the
// plot, keeping it off the price axis and the time axis.
func (a *application) realBarRoom(chart ui.Size) (float32, float32) {
	w, h := realBarSize(chart)
	mainH, _ := a.layout(chart.Height - timeH)
	bottom := float32(timeH + 12)
	if a.set.Paper.On {
		bottom += 54
	}
	return max(chart.Width-axisW-w, 0), max(mainH-h-bottom, 0)
}

// realBarAt is the bar's top-left within the cell, from its saved fraction.
// The default (0.5, 1) docks it bottom-centre, where it used to sit.
func (a *application) realBarAt(chart ui.Size) (float32, float32) {
	rw, rh := a.realBarRoom(chart)
	return float32(a.set.RealBarX) * rw, float32(a.set.RealBarY) * rh
}

// moveRealBar drags the bar by dx, dy, keeping it on the chart, and persists
// the new position.
func (a *application) moveRealBar(chart ui.Size, dx, dy float32) {
	defer a.publishUI()
	rw, rh := a.realBarRoom(chart)
	x, y := a.realBarAt(chart)
	dropAt(&a.set.RealBarX, &a.set.RealBarY, x, y, dx, dy, rw, rh)
}

func (a *application) realBalance() (float64, float64, float64) {
	var balance, free, pnl float64
	quote := a.realQuote()
	for _, b := range a.realTrade.Balances {
		if b.Asset == quote {
			balance += realValue(b.Total)
			free += realValue(b.Free)
		}
	}
	for _, p := range a.realTrade.Positions {
		pnl += realValue(p.UnrealizedPnL)
	}
	return balance, free, pnl
}

// realTradingBar is a single draggable lane floating over the chart. It keeps
// the account's PnL pill (opens 真实交易统计), the order controls, 买入 / 卖出,
// the open position's 平仓 / 止盈止损 (止盈止损 only when the position is on
// this chart), the account status and refresh — all on one line, followed by
// the close button. It can be dragged by its grip and
// remembers where it was dropped.
func (a *application) realTradingBar(t *ui.Theme, k palette) {
	tradeCellRegion(a, func() realBarState {
		s := &a.realTrade
		return realBarState{s.On && a.cell == a.activeCell(), s.Config, s.Symbol, s.Kind, s.SizeMode, s.SizePct, s.MarginMode, s.Writing, s.PositionMode, a.realHere(), a.realHasPosition(), len(a.realOpenOrders()), a.set.RealTagsHidden}
	}, func() {
		if a.realTrade.On && a.cell == a.activeCell() {
			owner := a.cell
			ui.DynamicOn(owner.chartEl.Size().Get, func(size ui.Size) {
				a.on(owner, func() { a.buildRealTradingBar(t, k, size) })
			})
		}
	})
}

type autoBarStatus struct {
	on      bool
	orders  int
	message string
}

type realAccountPillState struct {
	money string
	pnl   float64
	open  bool
	side  string
}

type realStatusState struct {
	status, message string
	busy            bool
}

type realBarState struct {
	visible                bool
	config                 trading.Config
	symbol, kind, sizeMode string
	pct                    float64
	margin                 string
	writing                bool
	positionMode           string
	here                   bool
	hasPosition            bool
	orders                 int
	hidden                 bool
}

func (a *application) buildRealTradingBar(t *ui.Theme, k palette, size ui.Size) {
	s := &a.realTrade
	a.syncRealIdentity()
	width, _ := realBarSize(size)
	compact := width < 900
	// Fit the bar to its controls instead of reserving the full 900px lane:
	// the old fixed width left a dead empty patch on the right. MaxWidth still
	// keeps an unusually long row inside the chart, off the price axis.
	ui.Column().Key("real-trading-bar").Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Left(modelValue(a, func() float32 { x, _ := a.realBarAt(size); return x })), mygostyle.Top(modelValue(a, func() float32 { _, y := a.realBarAt(size); return y })), mygostyle.MaxWidth(width), mygostyle.Padding(0, 6), mygostyle.Radius(8), mygostyle.Background(k.field), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.accent.Alpha(0.6)), mygostyle.Shadow(mygostyle.BoxShadow{X: 0, Y: 4, Blur: 14, Spread: 0, Color: mygostyle.RGBA(0, 0, 0, 0.25)})).Label(lang.T("真实交易工具栏")).Children(func() {
		ui.Row().Style(mygostyle.Height(40), mygostyle.Gap(2), mygostyle.Align(mygostyle.Center)).Children(func() {
			a.dragGrip(t, k, "real-bar-grip", lang.T("拖动真实交易工具栏"), lang.T("按住拖动工具栏"), 14, 30, 13, func(dx, dy float32) { a.moveRealBar(size, dx, dy) })

			tradeRegion(a, func() realAccountPillState {
				side := ""
				if pos := a.realAnyPosition(); pos != nil {
					side = pos.Side
				}
				_, _, pnl := a.realBalance()
				return realAccountPillState{a.realMoneyShort(), pnl, a.realTrade.ReportOpen, side}
			}, func() { a.realAccountPill(t, k, compact) })
			replayDivider(k, compact)
			// The order controls always stay: leverage/account, size %, 买入 /
			// 卖出, 止盈止损 and the hint toggle work on the account's symbol
			// (s.Symbol) even when the chart shows a different one. When the
			// position lives on another symbol, show only a compact 切过去
			// button instead of replacing the whole order form.
			a.realOrderControls(t, k, compact)
			if a.realHasPosition() {
				replayDivider(k, compact)
				// When the position lives on another symbol, only 平仓 stays
				// next to 切过去: the position's 止盈止损 is dropped here.
				a.realPositionControls(t, k, compact, a.realHere())
			}
			if !a.realHere() {
				replayDivider(k, compact)
				a.replayIconButton(t, k, "real-goto", "切过去", "切到持仓的品种", replayIcon, false, true).OnClick(func() {
					defer a.publishUI()
					a.realGoto()
				})
			}
			// The former second line, abbreviated and moved to the right of
			// the first: a message takes precedence over the terse status. A
			// hover tip shows the whole text above the bar, since this line
			// is clipped to keep the toolbar on one row.
			replayDivider(k, compact)
			tradeRegion(a, func() realStatusState {
				return realStatusState{a.realStatusShort(), s.Message, s.Writing || s.Querying}
			}, func() {
				status, ink := a.realStatusShort(), t.TextMuted
				if s.Message != "" {
					status, ink = s.Message, k.accent
				}
				realHintText(t, k, "real-status-hint", status, 10.5, 95, ink)
				a.replayIconButton(t, k, "real-refresh", "刷新", "刷新真实账户", refreshIcon, s.Querying || s.Writing, true).OnClick(func() {
					defer a.publishUI()
					a.refreshRealTrading(true)
				})
			})
			replayDivider(k, compact)
			at := a.autoState()
			tradeRegion(a, func() autoBarStatus { return autoBarStatus{at.On, at.Orders, at.LastMessage} }, func() {
				autoLabel := lang.T("策略自动")
				autoTip := lang.T("设置策略信号自动下单与通知")
				if at.On {
					autoLabel = lang.F("自动 %d", at.Orders)
					autoTip = at.LastMessage
				}
				a.replayTextButton(t, k, "real-auto", autoLabel, autoTip, strategyIcon, compact, func() {
					at.Dialog = true
					a.publishUI()
				})
			})
			a.replayIconButton(t, k, "real-off", "关闭真实交易", "关闭真实交易工具栏", clearIcon, s.Writing, compact).OnClick(func() {
				defer a.publishUI()
				a.stopRealTrading()
			})
		})
	})
}

// realHintText is the clipped right-side status in the live bar. The visible
// label stays on one line so the toolbar keeps its compact size; hovering it
// shows the unabridged text in a wide tooltip above the bar.
func realHintText(t *ui.Theme, k palette, key, text string, size, maxW float32, ink mygostyle.Color) {
	hint := ui.Text(text).Key(key).Style(mygostyle.FontSize(size), mygostyle.TextColor(ink), mygostyle.NoShrink(true), mygostyle.MaxWidth(maxW), mygostyle.SingleLine(true))
	ui.TooltipBase(hint, text, func(tip ui.Element) {
		tip.Style(mygostyle.MaxWidth(360), mygostyle.Padding(6, 9), mygostyle.Radius(6), mygostyle.Background(k.label), mygostyle.TextColor(k.onLabel), mygostyle.FontSize(11.5), mygostyle.Shadow(mygostyle.BoxShadow{Y: 3, Blur: 10, Color: mygostyle.RGBA(0, 0, 0, 0.28)})).
			Children(func() { ui.Text(text).Style(mygostyle.FontSize(11.5)) })
	})
}

// realAccountPill shows the account's equity, or the open position's unrealized
// gain, opening 真实交易统计 — the same control as the paper account pill.
func (a *application) realAccountPill(t *ui.Theme, k palette, compact bool) {
	s := &a.realTrade
	_, _, pnl := a.realBalance()
	text, col := lang.F("权益 %s", a.realMoneyShort()), t.Text
	if p := a.realAnyPosition(); p != nil {
		if p.Side == "long" {
			text, col = lang.F("多 %s", formatCompactSignedUSD(pnl)), k.move(pnl)
		} else {
			text, col = lang.F("空 %s", formatCompactSignedUSD(pnl)), k.move(pnl)
		}
	} else if compact {
		text = a.realMoneyShort()
	}
	b := ui.ButtonBase().Key("real-stats").Style(mygostyle.Height(28), mygostyle.Padding(0, 8, 0, 8), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(6), mygostyle.Cursor(mygostyle.CursorPointer)).
		Label(lang.T("真实交易统计")).Tooltip(lang.T("查看真实账户持仓、成交与盈亏"))
	if s.ReportOpen {
		b.Style(mygostyle.Background(k.chosen), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.accent.Alpha(0.6)))
	} else {
		b.Style(mygostyle.Background(k.bg.Alpha(0.5)), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line))
		b.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
	}
	b.Children(func() {
		fixedText(ui.Span{Text: text, Style: mygostyle.Of(mygostyle.FontSize(12), mygostyle.FontWeight(600), mygostyle.TextColor(col), mygostyle.FontFeatures("tnum"))})
	}).OnClick(func() {
		defer a.publishUI()
		s.ReportOpen = true
		a.refreshRealTrading(true)
	})
}

func (a *application) realMoneyShort() string {
	balance, _, _ := a.realBalance()
	return formatWholeUSD(balance)
}

// realSymbolHere reports whether the chart actually shows the account's
// symbol. The chart's price may only be used for sizing/prefill when it does.
func (a *application) realSymbolHere() bool {
	s := &a.realTrade
	chart := s.Chart
	if chart == "" {
		chart = s.Symbol
	}
	return chart == a.symbol
}

// realHere reports whether the chart shows the account's symbol, so a position
// elsewhere offers 切过去 like the paper bar does.
func (a *application) realHere() bool {
	return !a.realHasPosition() || a.realSymbolHere()
}

// realAnyPosition returns the first open position of the account's symbol.
func (a *application) realAnyPosition() *trading.Position {
	s := &a.realTrade
	for i := range s.Positions {
		if s.Positions[i].Symbol == s.Symbol {
			return &s.Positions[i]
		}
	}
	return nil
}

func (a *application) realHasPosition() bool {
	return a.realAnyPosition() != nil
}

func (a *application) realGoto() {
	a.choose(a.realTrade.Chart)
}

// realOrderControls are the order's kind, price, size and 买入 / 卖出.
func (a *application) realOrderControls(t *ui.Theme, k palette, compact bool) {
	s := &a.realTrade
	kindLabel := lang.T(map[string]string{"market": "市价", "limit": "限价"}[s.Kind])
	if s.Config.Market == trading.Perpetual {
		kindLabel += " · " + s.MarginMode + " / " + realPositionModeText(s.PositionMode)
	}
	a.paperMenuButton(t, k, "real-lev", modelValue(a, a.realLeverageText), lang.T("账户杠杆 / 切换默认 API 账户"), &s.LeverageMenu, nil, func() {
		ui.Column().Style(mygostyle.Width(320), mygostyle.Padding(6), mygostyle.Gap(2)).Children(func() {
			ui.Text(lang.T("切换默认 API 账户")).Style(mygostyle.FontSize(12), mygostyle.FontWeight(600), mygostyle.Padding(4, 6))
			profiles := a.realAccountProfiles()
			if len(profiles) == 0 {
				ui.Text(lang.T("尚未配置 API 账户")).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.Padding(4, 6))
			}
			currentID := ""
			if cfg, ok := a.defaultTradingProfile(); ok {
				currentID = trading.ProfileID(cfg)
			}
			for _, p := range profiles {
				cfg := p
				id := trading.ProfileID(cfg)
				label := tradingProfileLabel(cfg)
				if id == currentID {
					label += " · " + lang.T("当前")
				}
				paperChoice(t, k, "real-account-"+id, label, id == currentID, s.Writing).OnClick(func() {
					defer a.publishUI()
					a.setPopup(&s.LeverageMenu, false)
					a.switchRealTradingAccount(cfg)
				})
			}
			replayDivider(k, false)
			ui.Text(lang.T("账户杠杆")).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600), mygostyle.Padding(4, 6))
			ui.Text(lang.T("真实账户的杠杆由交易所设置，请在交易所调整后刷新账户。")).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.Padding(0, 6, 4, 6))
			if v := a.realLeverage(); v > 0 {
				if src := a.realLeverageSource(); src != "" {
					ui.Text(lang.F("当前品种杠杆 %s（%s）", leverageText(v), src)).Style(mygostyle.FontSize(12), mygostyle.Padding(0, 6))
				} else {
					ui.Text(lang.F("当前品种杠杆 %s", leverageText(v))).Style(mygostyle.FontSize(12), mygostyle.Padding(0, 6))
				}
			} else {
				ui.Text(lang.T("尚未读取到杠杆设置，百分比下单暂按默认 10 倍估算")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.Padding(0, 6))
			}
		})
	})
	a.paperMenuButton(t, k, "real-kind", kindLabel, lang.T("订单类型与仓位模式"), &s.Kinds, nil, func() {
		ui.Column().Style(mygostyle.Width(190), mygostyle.Padding(4), mygostyle.Gap(2)).Children(func() {
			for _, kind := range []struct{ id, label string }{{"market", "市价"}, {"limit", "限价"}} {
				paperChoice(t, k, "real-kind-"+kind.id, lang.T(kind.label), s.Kind == kind.id, s.Writing).OnClick(func() {
					defer a.publishUI()
					s.Kind = kind.id
					a.setPopup(&s.Kinds, false)
					if p, ok := a.livePrice(); ok && s.Price == "" && a.realSymbolHere() {
						s.Price = strconv.FormatFloat(p, 'f', -1, 64)
					}
				})
			}
			if s.Config.Market == trading.Perpetual {
				replayDivider(k, false)
				for _, mode := range []string{"cross", "isolated"} {
					paperChoice(t, k, "real-margin-"+mode, mode, s.MarginMode == mode, s.Writing).OnClick(func() {
						defer a.publishUI()
						s.MarginMode = mode
					})
				}
				replayDivider(k, false)
				ui.Text(lang.F("账户仓位模式：%s（交易所自动适配）", realPositionModeText(s.PositionMode))).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted))
				replayDivider(k, false)
				ui.Text(lang.T("入场止盈止损")).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted))
				for _, in := range []struct {
					key, name string
					text      *string
				}{{"real-entry-sl", "下单止损", &s.SL}, {"real-entry-tp", "下单止盈", &s.TP}} {
					ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(6), mygostyle.Align(mygostyle.Center)).Children(func() {
						ui.Text(lang.T(in.name)).Style(mygostyle.FontSize(11), mygostyle.Width(56), mygostyle.NoShrink(true))
						textValue := ui.NewSignal(*in.text)
						ui.TextInput(textValue).OnChange(func() { *in.text = textValue.Peek(); a.publishUI() }).
							Placeholder(lang.T("不设")).Key(in.key).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(28), mygostyle.FontSize(12), mygostyle.FontFeatures("tnum"), mygostyle.Background(k.bg)).Label(lang.T(in.name)).ReadOnly(s.Writing)
					})
				}
			}
		})
	})
	if s.Kind == "limit" {
		a.realPriceControls(t, k, compact)
	}
	sizeLabel := lang.T("固定数量")
	if s.SizeMode == "percent" {
		sizeLabel = sizeText(s.SizePct)
	}
	a.paperMenuButton(t, k, "real-size", sizeLabel, lang.T("下单数量：固定数量或可用资金百分比"), &s.SizeMenu, nil, func() {
		ui.Column().Style(mygostyle.Width(150), mygostyle.Padding(4), mygostyle.Gap(2)).Children(func() {
			paperChoice(t, k, "real-size-fixed", lang.T("固定数量"), s.SizeMode == "fixed", false).OnClick(func() {
				defer a.publishUI()
				s.SizeMode = "fixed"
				a.setPopup(&s.SizeMenu, false)
			})
			replayDivider(k, false)
			for _, p := range realSizes {
				paperChoice(t, k, "real-size-"+sizeText(p), sizeText(p), s.SizeMode == "percent" && s.SizePct == p, false).OnClick(func() {
					defer a.publishUI()
					s.SizeMode, s.SizePct = "percent", p
					a.setPopup(&s.SizeMenu, false)
				})
			}
		})
	})
	if s.SizeMode == "fixed" {
		amountValue := ui.NewSignal(s.Amount)
		ui.TextInput(amountValue).OnChange(func() { s.Amount = amountValue.Peek() }).
			Placeholder(lang.T("数量")).Key("real-amount").Style(mygostyle.Width(86), mygostyle.Height(28), mygostyle.FontSize(12.5), mygostyle.FontFeatures("tnum"), mygostyle.Background(k.bg)).
			Label(lang.T("真实委托数量")).ReadOnly(s.Writing)
	}
	unit := lang.T("基础币")
	if s.Config.Exchange == trading.OKX && s.Config.Market == trading.Perpetual {
		unit = lang.T("张")
	}
	if s.Config.Exchange == trading.Bitget && s.Config.Market == trading.Spot {
		unit = lang.T("金额")
	}
	ui.Text(unit).Style(mygostyle.FontSize(10.5), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
	padX := float32(9)
	if compact {
		padX = 6
	}
	for _, o := range []struct {
		key, label string
		tint, ink  mygostyle.Color
		side       string
	}{{"real-buy", lang.T("买入"), k.up, k.upInk, "buy"}, {"real-sell", lang.T("卖出"), k.down, k.downInk, "sell"}} {
		b := ui.ButtonBase().Key(o.key).Style(mygostyle.Height(28), mygostyle.Padding(0, padX, 0, padX), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(6), mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.BorderWidth(1), mygostyle.BorderColor(o.tint.Alpha(0.45))).Label(o.label).Disabled(modelValue(a, func() bool { return !a.realCanWrite() }))
		b.Style(mygostyle.Background(o.tint.Alpha(0.16)), mygostyle.Hover(mygostyle.Background(o.tint.Alpha(0.28))))
		b.Children(func() {
			fixedText(ui.Span{Text: o.label, Style: mygostyle.Of(mygostyle.FontSize(12.5), mygostyle.FontWeight(600), mygostyle.TextColor(o.ink))})
		}).OnClick(func() {
			defer a.publishUI()
			a.reviewRealEntryUI(o.side)
		})
	}
	// Stops sit right after 买入 / 卖出: without a position they preset the
	// next entry's protection; with one they open the protection editor.
	stopLabel := modelValue(a, func() string {
		if s.SL != "" || s.TP != "" {
			return lang.T("止盈止损已设")
		}
		return lang.T("止盈 止损")
	})
	a.paperMenuButton(t, k, "real-entry-stops", stopLabel, lang.T("设置下单止盈止损或修改持仓保护"), &s.EntryStopsMenu, func() {
		if current := a.realAnyPosition(); current != nil {
			a.editRealStops(*current)
		}
	}, func() { a.realStopsMenu(t, k, a.realAnyPosition()) })
	// The eye toggle hides the chart's order/PnL pills without removing
	// their price lines. It sits right after 止盈止损, as asked.
	tagLabel, tagTip, tagIcon := lang.T("隐藏提示"), lang.T("隐藏图表订单盈亏提示条"), eyeIcon
	if a.set.RealTagsHidden {
		tagLabel, tagTip, tagIcon = lang.T("显示提示"), lang.T("显示图表订单盈亏提示条"), eyeOffIcon
	}
	// Icon-only: the word is kept as the label/tooltip for accessibility, but
	// the bar shows just the eye so it takes a single button's width.
	toggle := ui.ButtonBase().Key("real-tag-toggle").Style(mygostyle.Height(30), mygostyle.Width(30), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(6), mygostyle.Cursor(mygostyle.CursorPointer)).
		Label(tagLabel).Tooltip(tagTip)
	toggle.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
	toggle.Children(func() {
		ui.Icon(tagIcon).Style(mygostyle.Width(15), mygostyle.Height(15), mygostyle.TextColor(t.Text))
	})
	toggle.OnClick(func() {
		defer a.publishUI()
		a.set.RealTagsHidden = !a.set.RealTagsHidden
		a.save()
	})
	if n := len(a.realOpenOrders()); n > 0 {
		a.paperMenuButton(t, k, "real-orders", lang.F("挂单 %d", n), lang.T("挂单"), &s.OrdersMenu, nil, func() { tradeRegion(a, func() int { return s.Revision }, func() { a.realOrdersMenu(t, k) }) })
	}
}

// realStopsMenu is the toolbar's quick 止盈 止损 editor. With no position the
// values are entry presets, drawn on the chart and submitted with the next
// order; with a position the same values apply to live protection orders.
func (a *application) realStopsMenu(t *ui.Theme, k palette, p *trading.Position) {
	s := &a.realTrade
	ui.Column().Style(mygostyle.Width(240), mygostyle.Padding(10), mygostyle.Gap(8)).Children(func() {
		if p != nil {
			ui.Text(lang.T("修改持仓止盈止损")).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600))
		} else {
			ui.Text(lang.T("下单止盈止损")).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600))
			ui.Text(lang.T("填写后随下一笔委托提交，并显示为图表上的虚线。")).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted))
		}
		for _, in := range []struct {
			key, name string
			text      *string
		}{{"real-quick-sl", "止损", &s.SL}, {"real-quick-tp", "止盈", &s.TP}} {
			ui.Text(lang.T(in.name)).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted))
			textValue := ui.NewSignal(*in.text)
			ui.TextInput(textValue).OnChange(func() { *in.text = textValue.Peek(); a.publishUI() }).
				Placeholder(lang.T("不设")).Key(in.key).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(30), mygostyle.FontSize(13), mygostyle.FontFeatures("tnum"), mygostyle.Background(k.field)).
				Label(lang.T(in.name)).ReadOnly(s.Writing)
		}
		if p != nil {
			ui.PrimaryButton(lang.T("应用到持仓")).Key("real-quick-apply").OnClick(func() {
				defer a.publishUI()
				if current := a.realAnyPosition(); current != nil {
					a.reviewRealPositionUI("protect", *current)
				}
				a.setPopup(&s.EntryStopsMenu, false)
			})
		}
		ui.Button(lang.T("清除预设")).Key("real-quick-clear").OnClick(func() {
			defer a.publishUI()
			s.SL, s.TP = "", ""
			a.setPopup(&s.EntryStopsMenu, false)
		})
	})
}

// realPriceControls holds the limit price field.
func (a *application) realPriceControls(t *ui.Theme, k palette, compact bool) {
	s := &a.realTrade

	priceValue := ui.NewSignal(s.Price)
	ui.TextInput(priceValue).OnChange(func() { s.Price = priceValue.Peek() }).
		Placeholder(lang.T("限价")).Key("real-limit-price").Style(mygostyle.Width(92), mygostyle.Height(28), mygostyle.FontSize(12.5), mygostyle.FontFeatures("tnum"), mygostyle.Background(k.bg)).Label(lang.T("真实限价价格")).ReadOnly(s.Writing)
}

// realOpenOrders lists this symbol's live orders, including protections.
func (a *application) realOpenOrders() []trading.Order {
	s := &a.realTrade
	out := []trading.Order{}
	for _, o := range s.Orders {
		if o.Symbol == s.Symbol {
			out = append(out, o)
		}
	}
	return out
}

func (a *application) realOrdersMenu(t *ui.Theme, k palette) {
	ui.Column().Style(mygostyle.Width(260), mygostyle.Padding(4), mygostyle.Gap(2)).Children(func() {
		for i, o := range a.realOpenOrders() {
			labelText := o.Side + " " + o.Type + "  " + o.Amount
			if o.StopLoss != "" {
				labelText += "  SL " + o.StopLoss
			}
			if o.TakeProfit != "" {
				labelText += "  TP " + o.TakeProfit
			}
			ui.Row().Key(fmt.Sprintf("real-order-%d", i)).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(30), mygostyle.Padding(0, 4, 0, 10), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
				ui.Text(labelText).Style(mygostyle.FontSize(12.5), mygostyle.FontFeatures("tnum"), mygostyle.Grow(1), mygostyle.SingleLine(true))
				a.replayIconButton(t, k, fmt.Sprintf("real-cancel-%d", i), "撤单", "撤单", clearIcon, !a.realCanWrite(), true).OnClick(func() {
					defer a.publishUI()
					a.reviewRealCancelUI(o)
				})
			})
		}
	})
}

// realPositionControls closes the position and, when showStops is set, offers
// its 止盈止损. A position on another chart symbol keeps 平仓 and 切过去 only.
func (a *application) realPositionControls(t *ui.Theme, k palette, compact, showStops bool) {
	s := &a.realTrade
	if a.realAnyPosition() == nil {
		return
	}
	a.replayTextButton(t, k, "real-close", "平仓", "按市价平掉真实持仓", powerIcon, compact, func() {
		if current := a.realAnyPosition(); current != nil {
			a.reviewRealPositionUI("close", *current)
		}
		a.publishUI()
	})
	if !showStops {
		return
	}
	stops := modelValue(a, func() string {
		label := lang.T("止盈止损")
		if current := a.realAnyPosition(); current != nil {
			for _, order := range s.Orders {
				if realProtectiveOrder(order, *current) {
					return label + " ✓"
				}
			}
		}
		return label
	})
	a.paperMenuButton(t, k, "real-stops", stops, lang.T("给真实持仓设止损和止盈"), &s.Stops, func() {
		if current := a.realAnyPosition(); current != nil {
			a.editRealStops(*current)
		}
	}, func() {
		ui.Column().Style(mygostyle.Width(220), mygostyle.Padding(10), mygostyle.Gap(8)).Children(func() {
			for _, in := range []struct {
				key, name string
				text      *string
			}{{"real-sl", "止损", &s.SL}, {"real-tp", "止盈", &s.TP}} {
				ui.Text(lang.T(in.name)).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))
				textValue := ui.NewSignal(*in.text)
				ui.TextInput(textValue).OnChange(func() { *in.text = textValue.Peek(); a.publishUI() }).
					Placeholder(lang.T("不设")).Key(in.key).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(30), mygostyle.FontSize(13), mygostyle.FontFeatures("tnum"), mygostyle.Background(k.field)).
					Label(lang.T(in.name)).ReadOnly(s.Writing)
			}
			ui.PrimaryButton(lang.T("设置")).Key("real-stops-set").OnClick(func() {
				defer a.publishUI()
				if current := a.realAnyPosition(); current != nil {
					a.reviewRealPositionUI("protect", *current)
				}
				a.setPopup(&s.Stops, false)
			})
			ui.Button(lang.T("移除全部止盈止损")).Key("real-stops-clear").OnClick(func() {
				defer a.publishUI()
				if current := a.realAnyPosition(); current != nil {
					a.reviewRealPositionUI("cancel-protection", *current)
				}
				a.setPopup(&s.Stops, false)
			})
		})
	})
}

// realPresetLevels turns the toolbar's SL/TP presets into chart lines while
// there is no position to attach real protection orders to yet.
func realPresetLevels(s *realTradingState) []realLevel {
	var out []realLevel
	if len(s.Positions) != 0 {
		return out
	}
	if price := realValue(s.SL); price > 0 {
		out = append(out, realLevel{Key: "preset-sl", Kind: "preset", Tone: "sl", Price: price, Label: lang.T("预设止损")})
	}
	if price := realValue(s.TP); price > 0 {
		out = append(out, realLevel{Key: "preset-tp", Kind: "preset", Tone: "tp", Price: price, Label: lang.T("预设止盈")})
	}
	return out
}

// sortedRealHistoryDesc returns the exchange's order records newest first.
// Orders with an unparseable timestamp go last, keeping their relative order.
// The caller's slice is left untouched: stats and other views use it as-is.
func sortedRealHistoryDesc(orders []trading.Order) []trading.Order {
	out := append([]trading.Order(nil), orders...)
	slices.SortStableFunc(out, func(x, y trading.Order) int {
		xt, yt := trading.OrderTimeValue(x.Time), trading.OrderTimeValue(y.Time)
		if xt == 0 {
			xt = math.MinInt64
		}
		if yt == 0 {
			yt = math.MinInt64
		}
		return cmp.Compare(yt, xt) // descending: newest first
	})
	return out
}

func (a *application) drawRealTrading(p *ui.Painter, plot ui.Rect, y func(float64) float32, k palette) {
	s := &a.realTrade
	if !a.realVisibleHere() {
		if a.cell == a.activeCell() {
			s.Levels = nil
		}
		return
	}
	levels := []realLevel{}
	for i, pos := range s.Positions {
		if pos.Symbol != s.Symbol {
			continue
		}
		levels = append(levels, realLevel{Key: fmt.Sprintf("position-%d", i), Kind: "position", Price: realValue(pos.EntryPrice), Position: pos, Label: lang.F("真实持仓 %s · %s · 盈亏 %s", pos.Side, pos.Amount, pos.UnrealizedPnL)})
	}
	for i, o := range s.Orders {
		if o.Symbol != s.Symbol {
			continue
		}
		if !o.Algo {
			if price := realValue(o.Price); price > 0 {
				levels = append(levels, realLevel{Key: fmt.Sprintf("order-%d", i), Kind: "order", Price: price, Order: o, Label: lang.F("真实委托 %s · %s", o.Side, o.Amount)})
			}
			continue
		}
		var pos trading.Position
		ok := false
		for _, candidate := range s.Positions {
			if realProtectiveOrder(o, candidate) {
				pos = candidate
				ok = true
				break
			}
		}
		if !ok {
			continue
		}
		if o.StopLoss != "" {
			levels = append(levels, realLevel{Key: fmt.Sprintf("sl-%d", i), Kind: "stop", Tone: "sl", Price: realValue(o.StopLoss), Position: pos, Order: o})
		}
		if o.TakeProfit != "" {
			levels = append(levels, realLevel{Key: fmt.Sprintf("tp-%d", i), Kind: "stop", Tone: "tp", Price: realValue(o.TakeProfit), Position: pos, Order: o})
		}
		if o.StopLoss == "" && o.TakeProfit == "" && realValue(o.TriggerPrice) > 0 {
			levels = append(levels, realLevel{Key: fmt.Sprintf("stop-%d", i), Kind: "stop", Price: realValue(o.TriggerPrice), Position: pos, Order: o, Label: lang.F("真实保护 %s", o.Type)})
		}
	}
	levels = append(levels, realPresetLevels(s)...)
	for i := range levels {
		level := &levels[i]
		level.Revision = s.Revision
		if level.Price <= 0 {
			continue
		}
		yy := y(level.Price)
		if math.IsNaN(float64(yy)) || math.IsInf(float64(yy), 0) {
			continue
		}
		col := k.accent
		if level.Kind == "stop" || level.Kind == "preset" {
			col = k.amber
		}
		if level.Kind == "position" {
			col = k.move(realValue(level.Position.UnrealizedPnL))
		}
		// Stop loss is red, take profit is green, as asked; the label only
		// carries the price, so the colour tells the two apart.
		col = realStopColor(level.Tone, col, k.down, k.up)
		stopTag := level.Tone == "sl" || level.Tone == "tp"
		if yy >= plot.Y && yy <= plot.Y+plot.H {
			dash(p, plot.X, yy, plot.X+plot.W, yy, 1, col, "dotted")
			if stopTag {
				// Paint the price tag here, in the same frame and with the very
				// same price->pixel mapping as the line. A UI overlay would use
				// last frame's position and drift off while zooming or panning.
				drawRealStopTag(p, plot, yy, level.Price, col, k)
			}
		}
		if stopTag {
			// The invisible click target in the overlay uses this Y too: keep
			// it on the line, never clamped away from it.
			level.Y = yy - a.bounds.Y - 11
		} else {
			level.Y = max(float32(48), min(yy-a.bounds.Y-11, a.plotH-230))
		}
	}
	if !slices.Equal(s.Levels, levels) {
		s.Levels = levels
		a.publishUI()
	}
}

// drawRealStopTag paints a stop/target price pill centred on its line, right
// against the price axis. It runs inside drawChart, in the very same frame and
// with the very same price->pixel map as the dashed line, so zooming, panning
// or any other chart operation can never pull the price off the line.
func drawRealStopTag(p *ui.Painter, plot ui.Rect, yy float32, price float64, col mygostyle.Color, k palette) {
	sp := span(strconv.FormatFloat(price, 'f', -1, 64), 11.5, col, 600)

	tw, _ := paintTextSize(p, 0, sp)
	const padX, tagH = float32(7), float32(22)
	w := tw + 2*padX
	x := plot.X + plot.W - axisW - 8 - w
	// One-pixel accent frame, like the old UI pill's border.
	p.Fill(ui.Rect{X: x - 1, Y: yy - tagH/2 - 1, W: w + 2, H: tagH + 2}, k.accent.Alpha(0.7), 5)
	p.Fill(ui.Rect{X: x, Y: yy - tagH/2, W: w, H: tagH}, k.field, 4)
	label(p, x+padX, yy, sp, alignStart)
}

func (a *application) realTradingOverlay(t *ui.Theme, k palette) {
	tradeCellRegion(a, func() realOverlayState {
		return realOverlayState{a.realVisibleHere(), a.set.RealTagsHidden, firstTradeRow(a.realTrade.Levels), a.realTrade.Revision, a.realTrade.Writing}
	}, func() { a.buildRealTradingOverlay(t, k) })
}

type realOverlayState struct {
	visible, hidden bool
	levels          *realLevel
	revision        int
	writing         bool
}

func (a *application) buildRealTradingOverlay(t *ui.Theme, k palette) {
	if !a.realVisibleHere() {
		return
	}
	s := &a.realTrade
	used := []float32{}
	for _, level := range s.Levels {
		if level.Price <= 0 || level.Revision != s.Revision {
			continue
		}
		y := level.Y
		stopTag := level.Tone == "sl" || level.Tone == "tp"
		if a.set.RealTagsHidden && !stopTag {
			// The toggle hides the order/PnL pills; price lines and their
			// stop-price tags stay on the chart.
			continue
		}
		if !stopTag {
			// Ordinary pills step aside from one another. Stop/target prices
			// are painted onto their lines: nudging the hit area would take
			// it off the visible price tag.
			for _, previous := range used {
				if math.Abs(float64(y-previous)) < 25 {
					y = previous + 26
				}
			}
			used = append(used, y)
		}
		children := func() {
			if level.Kind == "position" {
				a.realPositionTag(t, k, level)
			} else if stopTag {
				// The visible pill comes from drawRealStopTag. Keep an invisible
				// hit area so clicking the price still opens the stop editor.
				ui.ButtonBase().Key("real-level-label-"+level.Key).Style(mygostyle.Width(64), mygostyle.Height(22), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Background(mygostyle.Transparent), mygostyle.BorderWidth(0), mygostyle.BorderColor(mygostyle.Transparent)).Disabled(s.Writing).OnClick(func() {
					defer a.publishUI()
					if level.Kind == "preset" {
						a.setPopup(&s.EntryStopsMenu, true)
					} else {
						a.editRealStops(level.Position)
					}
				})
			} else {
				price := strconv.FormatFloat(level.Price, 'f', -1, 64)
				ui.Button(level.Label + " · " + price).Key("real-level-label-" + level.Key).Style(mygostyle.FontSize(11)).Disabled(s.Writing).OnClick(func() {
					defer a.publishUI()
					if level.Kind == "preset" {
						a.setPopup(&s.EntryStopsMenu, true)
					} else {
						a.reviewRealCancelUI(level.Order)
					}
				})
			}
			if level.Kind == "position" {
				ui.Button(lang.T("平仓")).Key("real-level-close-" + level.Key).Style(mygostyle.FontSize(11)).Disabled(modelValue(a, func() bool { return !a.realCanWrite() })).OnClick(func() {
					defer a.publishUI()
					a.reviewRealPositionUI("close", level.Position)
				})
			}
		}
		row := ui.Row().Key("real-level-"+level.Key).Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Top(y), mygostyle.Gap(2), mygostyle.Align(mygostyle.Center))
		if level.Kind == "position" {
			// The live position's PnL pill lives on the left of the chart.
			row = row.Style(mygostyle.Left(8))
		} else {
			row = row.Style(mygostyle.Right(axisW + 8))
		}
		if stopTag {
			row.Style(mygostyle.Background(mygostyle.Transparent), mygostyle.BorderWidth(0), mygostyle.BorderColor(mygostyle.Transparent)).Children(children)
		} else {
			row.Style(mygostyle.Background(k.field), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.accent.Alpha(0.7)), mygostyle.Radius(4)).Children(children)
		}
	}
}

// realPositionTint picks the left pill's background and a readable ink for
// "side + entry price". The ink must contrast with the tint: reusing upInk /
// downInk paints red text on a red field (a profitable short) or green text on
// a green field, which makes the entry price disappear.
func realPositionTint(p trading.Position, k palette) (mygostyle.Color, mygostyle.Color, string) {
	tint, side := k.up, lang.T("多")
	if p.Side == "short" {
		tint, side = k.down, lang.T("空")
	}
	if realValue(p.UnrealizedPnL) < 0 {
		tint = k.move(realValue(p.UnrealizedPnL))
	}
	return tint, onColor(tint), side
}

// realPositionTag draws the open position's chart tag as a two-tone pill, like
// the paper chart: the side and entry on a coloured field, then the live PnL
// and its percentage. Clicking it opens 止盈止损.
func (a *application) realPositionTag(t *ui.Theme, k palette, level realLevel) {
	p := level.Position
	pnl := realValue(p.UnrealizedPnL)
	tint, ink, side := realPositionTint(p, k)
	retPct := 0.0
	entry, mark := realValue(p.EntryPrice), realValue(p.MarkPrice)
	if entry > 0 {
		retPct = (mark - entry) / entry * map[bool]float64{true: 1, false: -1}[p.Side == "long"] * 100
	}
	left := ui.ButtonBase().Key("real-level-label-"+level.Key).Style(mygostyle.Height(22), mygostyle.Padding(0, 7, 0, 7), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(4), mygostyle.Background(tint)).Label(lang.T("修改真实止盈止损")).Disabled(a.realTrade.Writing)
	right := ui.ButtonBase().Key("real-level-pnl-"+level.Key).Style(mygostyle.Height(22), mygostyle.Padding(0, 7, 0, 7), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(4), mygostyle.Background(k.field)).Label(lang.T("修改真实止盈止损")).Disabled(a.realTrade.Writing)
	left.Children(func() {
		fixedText(ui.Span{Text: side + " " + a.commaPrice(p.Symbol, level.Price), Style: mygostyle.Of(mygostyle.FontSize(11), mygostyle.FontWeight(600), mygostyle.TextColor(ink))})
	})
	right.Children(func() {
		fixedText(ui.Span{Text: formatSignedUSD(pnl) + " (" + pctText(retPct, 1) + ")", Style: mygostyle.Of(mygostyle.FontSize(11), mygostyle.FontWeight(600), mygostyle.TextColor(k.move(pnl)))})
	})
	submit := func() {
		defer a.publishUI()
		a.editRealStops(p)
	}
	left.OnClick(submit)
	right.OnClick(submit)
}

func (a *application) editRealStops(p trading.Position) {
	defer a.publishUI()
	if !a.realCanWrite() {
		return
	}
	s := &a.realTrade
	s.SL = ""
	s.TP = ""
	for _, o := range s.Orders {
		if !realProtectiveOrder(o, p) {
			continue
		}
		if o.StopLoss != "" {
			s.SL = o.StopLoss
		}
		if o.TakeProfit != "" {
			s.TP = o.TakeProfit
		}
		if o.StopLoss == "" && o.TakeProfit == "" {
			if strings.Contains(o.Type, "loss") || strings.Contains(o.Type, "stop") {
				s.SL = o.TriggerPrice
			} else if strings.Contains(o.Type, "profit") {
				s.TP = o.TriggerPrice
			}
		}
	}
	copy := p
	s.Editing = &copy
}

// realReportStats mirrors the paper report's KPI cards and equity curve so
// both pages present the same win rate, profit factor, drawdown and curve.
func (a *application) realReportStats(t *ui.Theme, k palette, st realStats) {
	winRateText := "—"
	if st.TotalTrades > 0 {
		winRateText = fmt.Sprintf("%.1f%%", st.WinRate)
	}
	pfText, pfSub := "—", ""
	switch {
	case st.TotalTrades == 0:
	case st.Losses == 0 && st.Wins > 0:
		pfText = "∞"
		pfSub = lang.T("无亏损")
	default:
		pfText = fmt.Sprintf("%.2f", st.ProfitFactor)
	}
	ddText, ddCol := "0.00%", t.Text
	if st.MaxDrawdown >= 0.005 {
		ddText = fmt.Sprintf("-%.2f%%", st.MaxDrawdown)
		ddCol = k.downInk
	}
	kpiCard := func(title, value, note string, valCol, noteCol mygostyle.Color) {
		ui.Column().Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Height(74), mygostyle.Padding(10, 12), mygostyle.Gap(2), mygostyle.Radius(8), mygostyle.Background(k.field), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line)).Children(func() {
			ui.Text(title).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
			ui.Text(value).Style(mygostyle.FontSize(16), mygostyle.FontWeight(700), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(valCol), mygostyle.SingleLine(true))
			if note != "" {
				ui.Text(note).Style(mygostyle.FontSize(11.5), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(noteCol), mygostyle.SingleLine(true))
			}
		})
	}
	ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Gap(8)).Children(func() {
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8)).Children(func() {
			kpiCard(lang.T("账户权益"), a.realMoney(st.Equity), lang.F("初始 %s", a.realMoney(st.Initial)), t.Text, t.TextMuted)
			kpiCard(lang.T("已实现盈亏"), a.realSignedMoney(st.RealizedPnL), lang.F("未实现 %s", a.realSignedMoney(st.Unrealized)), k.move(st.RealizedPnL), k.move(st.RealizedPnL))
			kpiCard(lang.T("胜率"), winRateText, lang.F("%d胜 / %d负", st.Wins, st.Losses), t.Text, t.TextMuted)
		})
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8)).Children(func() {
			kpiCard(lang.T("盈亏比"), pfText, pfSub, t.Text, t.TextMuted)
			kpiCard(lang.T("最大回撤"), ddText, "", ddCol, t.TextMuted)
			kpiCard(lang.T("成交笔数"), strconv.Itoa(st.TotalTrades), lang.T("近100笔按先进先出配对"), t.Text, t.TextMuted)
		})
		ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(6)).Children(func() {
			ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Align(mygostyle.Center)).Children(func() {
				ui.Text(lang.T("资金曲线")).Style(mygostyle.FontSize(12.5), mygostyle.FontWeight(600), mygostyle.Grow(1), mygostyle.SingleLine(true))
				ui.Text(lang.F("基准 %s", a.realMoney(st.Initial))).Style(mygostyle.FontSize(11.5), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
			})
			ui.Box().Key("real-equity-curve").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(130), mygostyle.Radius(8), mygostyle.Background(k.field), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line)).
				Draw(func(p *ui.Painter, r ui.Rect) {
					drawReplayEquityCurve(p, r, paperStats{Initial: st.Initial, Equity: st.Initial + st.RealizedPnL, NetPnL: st.RealizedPnL, EquityCurve: st.EquityCurve}, k)
				})
		})
	})
}

func (a *application) realTradingDialog(t *ui.Theme, k palette) {
	tradeRegion(a, func() realDialogState { s := &a.realTrade; return realDialogState{s.Pending, s.Editing, s.ReportOpen} }, func() { a.buildRealTradingDialog(t, k) })
}

type realReportState struct {
	updated, history                                       time.Time
	revision, operations                                   int
	message, balanceErr, orderErr, positionErr, historyErr string
	writable                                               bool
}

type realDialogState struct {
	action   *realAction
	position *trading.Position
	report   bool
}

func (a *application) buildRealTradingDialog(t *ui.Theme, k palette) {
	c := ui.Current()
	s := &a.realTrade
	if s.Pending != nil {
		a.realConfirmation(t, k)
		return
	}
	if s.Editing != nil {
		a.realStopDialog(t, k)
		return
	}
	if !s.ReportOpen {
		return
	}
	size := c.Size()
	a.tradingModal("real-report", func() { s.ReportOpen = false }, func() bool { return s.ReportOpen }, func(backdrop, panel ui.Element) {
		backdrop.Style(mygostyle.Background(mygostyle.RGBA(0, 0, 0, 0.45)))

		panel.Style(mygostyle.Width(880), mygostyle.Height(func() float32 { return min(760, size.Get().Height-48) })).Style(mygostyle.Radius(10), mygostyle.Background(k.bg), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line)).Label(lang.T("真实交易统计"))
		ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill)).Children(func() {
			dialogHeader(t, k, "真实交易统计", "关闭真实交易统计", func() { s.ReportOpen = false; a.publishUI() })
			ui.ScrollView().Key("real-report-body").Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(0)).Children(func() {
				ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(0, 22, 20, 22), mygostyle.Gap(12)).Children(func() {
					tradeRegion(a, func() realReportState {
						return realReportState{s.Updated, s.HistoryAt, s.Revision, len(s.Journal.Operations), s.Message, s.BalanceErr, s.OrderErr, s.PositionErr, s.HistoryErr, a.realCanWrite()}
					}, func() {
						var meta []string
						if p := realProfileLabel(s.Config); p != "" {
							meta = append(meta, p)
						}
						if sym := strings.TrimSpace(s.Symbol); sym != "" {
							meta = append(meta, sym)
						}
						if len(meta) > 0 {
							ui.Text(strings.Join(meta, " · ")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))
						}
						ui.Text(a.realStatus()).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted))
						balance, _, pnl := a.realBalance()
						st := computeRealStats(s.Config.Exchange, s.History, balance, pnl)
						// Balance / available / unrealized tiles are hidden here;
						// those figures stay available in the trading bar and the
						// asset balances list below.
						a.realReportStats(t, k, st)
						ui.Text(lang.T("当前持仓")).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600), mygostyle.Padding(6, 0, 0, 0))
						if s.Config.Market == trading.Spot {
							ui.Text(lang.T("现货资产请查看下方余额，未计算成本盈亏")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))
						} else if len(s.Positions) == 0 {
							ui.Text(lang.T("没有持仓")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))
						}
						for i, p := range s.Positions {
							ui.Column().Key(fmt.Sprintf("real-report-position-%d", i)).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(12), mygostyle.Gap(6), mygostyle.Background(k.field), mygostyle.Radius(6)).Children(func() {
								ui.Textf("%s · %s · %s", p.Symbol, p.Side, p.Amount).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600))
								ui.Text(lang.F("开仓价 %s · 标记价 %s · 未实现盈亏 %s", p.EntryPrice, p.MarkPrice, p.UnrealizedPnL)).Style(mygostyle.FontSize(12))
								ui.Row().Style(mygostyle.Gap(8)).Children(func() {
									ui.Button(lang.T("平仓")).Key(fmt.Sprintf("real-report-close-%d", i)).Disabled(modelValue(a, func() bool { return !a.realCanWrite() })).OnClick(func() {
										defer a.publishUI()
										a.reviewRealPositionUI("close", p)
									})
									ui.Button(lang.T("修改止盈止损")).Key(fmt.Sprintf("real-report-stops-%d", i)).Disabled(modelValue(a, func() bool { return !a.realCanWrite() })).OnClick(func() {
										defer a.publishUI()
										a.editRealStops(p)
									})
								})
							})
						}
						ui.Text(lang.T("资产余额")).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600), mygostyle.Padding(6, 0, 0, 0))
						if len(s.Balances) == 0 {
							ui.Text(lang.T("没有非零余额")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))
						}
						for _, b := range s.Balances {
							ui.Text(lang.F("%s · 可用 %s · 冻结 %s · 总额 %s", b.Asset, b.Free, b.Locked, b.Total)).Style(mygostyle.FontSize(12), mygostyle.FontFeatures("tnum"))
						}
						// Order tables mirror the paper account's 成交记录: a labeled
						// header with divider, then rows with a tinted direction chip.
						orderTable := func(title string, orders []trading.Order, cancellable, showPnL bool) {
							ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
								ui.Text(lang.T(title)).Style(mygostyle.FontSize(12.5), mygostyle.FontWeight(600), mygostyle.SingleLine(true))
								ui.Text(strconv.Itoa(len(orders))).Style(mygostyle.FontSize(12), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
							})
							ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(28), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), mygostyle.BorderColor(k.line), mygostyle.BorderWidth(0, 0, 1, 0)).Children(func() {
								ui.Text(lang.T("时间")).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.Width(176), mygostyle.NoShrink(true), mygostyle.SingleLine(true))
								ui.Text(lang.T("方向")).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.Width(52), mygostyle.NoShrink(true), mygostyle.SingleLine(true))
								ui.Text(lang.T("品种")).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.SingleLine(true))
								ui.Text(lang.T("数量")).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.Width(120), mygostyle.NoShrink(true), mygostyle.TextAlign(mygostyle.End), mygostyle.SingleLine(true))
								ui.Text(lang.T("价格")).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.Width(90), mygostyle.NoShrink(true), mygostyle.TextAlign(mygostyle.End), mygostyle.SingleLine(true))
								ui.Text(lang.T("状态")).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.Width(76), mygostyle.NoShrink(true), mygostyle.TextAlign(mygostyle.End), mygostyle.SingleLine(true))
								if showPnL {
									ui.Text(lang.T("收益")).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.Width(112), mygostyle.NoShrink(true), mygostyle.TextAlign(mygostyle.End), mygostyle.SingleLine(true))
								}
								if cancellable {
									ui.Text("").Style(mygostyle.Width(44), mygostyle.NoShrink(true))
								}
							})
							if len(orders) == 0 {
								ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(18, 0), mygostyle.Align(mygostyle.Center)).Children(func() {
									ui.Text(lang.T("没有订单")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.TextAlign(mygostyle.Center))
								})
								return
							}
							ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(2, 0, 10, 0)).Children(func() {
								for i, o := range orders {
									sideText, sideTint, sideInk := lang.T("买入"), k.up, k.upInk
									if o.Side == "sell" {
										sideText, sideTint, sideInk = lang.T("卖出"), k.down, k.downInk
									}
									statusInk := t.Text
									if strings.Contains(strings.ToLower(o.Status), "cancel") || strings.Contains(strings.ToLower(o.Status), "reject") || strings.Contains(strings.ToLower(o.Status), "expire") {
										statusInk = t.TextMuted
									}
									ui.Row().Key(fmt.Sprintf("real-report-%s-row-%d", title, i)).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(32), mygostyle.NoShrink(true), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), mygostyle.BorderColor(k.line.Alpha(0.5)), mygostyle.BorderWidth(0, 0, 1, 0)).Children(func() {
										ui.Text(trading.OrderTimeText(o.Time)).Style(mygostyle.FontSize(11.5), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(t.TextMuted), mygostyle.Width(176), mygostyle.NoShrink(true), mygostyle.SingleLine(true))
										ui.Row().Style(mygostyle.Width(52), mygostyle.NoShrink(true), mygostyle.Gap(4), mygostyle.Align(mygostyle.Center)).Children(func() {
											ui.Box().Style(mygostyle.Padding(2, 6), mygostyle.Radius(4), mygostyle.Background(sideTint.Alpha(0.16))).Children(func() {
												ui.Text(sideText).Style(mygostyle.FontSize(11), mygostyle.FontWeight(600), mygostyle.TextColor(sideInk), mygostyle.SingleLine(true))
											})
										})
										typeText := o.Type
										if o.Algo {
											if o.StopLoss != "" {
												typeText = lang.T("止损") + " " + o.StopLoss
											} else if o.TakeProfit != "" {
												typeText = lang.T("止盈") + " " + o.TakeProfit
											}
										}
										ui.Text(o.Symbol+" · "+typeText).Style(mygostyle.FontSize(11.5), mygostyle.FontFeatures("tnum"), mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.SingleLine(true))
										ui.Text(o.Filled+"/"+o.Amount).Style(mygostyle.FontSize(11.5), mygostyle.FontFeatures("tnum"), mygostyle.Width(120), mygostyle.NoShrink(true), mygostyle.TextAlign(mygostyle.End), mygostyle.SingleLine(true))
										price := o.Price
										if price == "" || price == "0" {
											price = o.TriggerPrice
										}
										ui.Text(price).Style(mygostyle.FontSize(11.5), mygostyle.FontFeatures("tnum"), mygostyle.Width(90), mygostyle.NoShrink(true), mygostyle.TextAlign(mygostyle.End), mygostyle.SingleLine(true))
										ui.Text(o.Status).Style(mygostyle.FontSize(11.5), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(statusInk), mygostyle.Width(76), mygostyle.NoShrink(true), mygostyle.TextAlign(mygostyle.End), mygostyle.SingleLine(true))
										if showPnL {
											if pnl, ok := st.PnLByOrder[o.ID]; ok && math.Abs(pnl) > 0.0001 {
												ui.Text(a.realSignedMoney(pnl)).Style(mygostyle.FontSize(11.5), mygostyle.FontFeatures("tnum"), mygostyle.FontWeight(600), mygostyle.TextColor(k.move(pnl)), mygostyle.Width(112), mygostyle.NoShrink(true), mygostyle.TextAlign(mygostyle.End), mygostyle.SingleLine(true))
											} else {
												ui.Text("").Style(mygostyle.Width(112), mygostyle.NoShrink(true))
											}
										}
										if cancellable {
											ui.Button(lang.T("撤单")).Key(fmt.Sprintf("real-report-cancel-%d", i)).Style(mygostyle.FontSize(11)).Disabled(modelValue(a, func() bool { return !a.realCanWrite() })).OnClick(func() {
												defer a.publishUI()
												a.reviewRealCancelUI(o)
											})
										}
									})
								}
							})
						}
						orderTable("当前委托", s.Orders, true, false)
						if s.HistoryErr != "" {
							ui.Text(s.HistoryErr).Style(mygostyle.TextColor(k.down), mygostyle.FontSize(12))
						}
						orderTable("交易所订单记录", sortedRealHistoryDesc(s.History), false, true)
						for _, in := range s.Journal.Intents {
							if in.State == "complete" || in.State == "rejected" {
								continue
							}
							ui.Text(lang.F("保护跟踪 %s · 已保护 %s / %s · %s", in.Symbol, in.Protected, in.Amount, in.State)).Style(mygostyle.FontSize(12), mygostyle.TextColor(k.amber))
							if in.Error != "" {
								ui.Text(in.Error).Style(mygostyle.FontSize(11), mygostyle.TextColor(k.down))
							}
						}
						if s.Message != "" {
							ui.Text(s.Message).Style(mygostyle.FontSize(12), mygostyle.MaxWidth(700))
						}
					})
				})
			})
			ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(54), mygostyle.NoShrink(true), mygostyle.Padding(8, 22), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), mygostyle.BorderColor(k.line), mygostyle.BorderWidth(1, 0, 0, 0)).Children(func() {
				ui.Button(lang.T("刷新账户与记录")).Disabled(modelValue(a, func() bool { return s.Querying || s.Writing })).OnClick(func() {
					defer a.publishUI()
					a.refreshRealTrading(true)
				})
				ui.Button(lang.T("导出 Excel")).Key("real-report-export-excel").Label(lang.T("把真实交易记录导出为 Excel 文件")).OnClick(func() {
					defer a.publishUI()
					a.exportRealTradingExcel()
				})
				ui.Box().Style(mygostyle.Grow(1))
				ui.PrimaryButton(lang.T("关闭")).OnClick(func() {
					defer a.publishUI()
					s.ReportOpen = false
				})
			})
		})
	})
}

func (a *application) realConfirmation(t *ui.Theme, k palette) {
	c := ui.Current()
	s := &a.realTrade
	action := s.Pending
	size := c.Size()
	a.tradingModal("real-confirmation", func() { s.Pending = nil }, func() bool { return s.Pending == action }, func(backdrop, panel ui.Element) {
		backdrop.Style(mygostyle.Background(mygostyle.RGBA(0, 0, 0, 0.5)))

		panel.Style(mygostyle.Width(func() float32 { return min(620, size.Get().Width-32) })).Style(mygostyle.Height(func() float32 { return min(420, size.Get().Height-48) })).Style(mygostyle.Radius(10), mygostyle.Background(k.bg), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.accent)).Label(lang.T("确认真实交易"))
		ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill)).Children(func() {
			dialogHeader(t, k, "确认真实交易", "取消真实交易", func() { s.Pending = nil; a.publishUI() })
			ui.Column().Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.Padding(12, 24), mygostyle.Gap(12)).Children(func() {
				ui.Text(realProfileLabel(action.Identity.Config)).Style(mygostyle.FontSize(14), mygostyle.FontWeight(600))
				switch action.Kind {
				case "entry":
					ui.Textf("%s · %s %s · %s", action.Request.Symbol, action.Request.Side, action.Request.Type, action.Request.Amount).Style(mygostyle.FontSize(15))
					if action.SizeNote != "" {
						ui.Text(action.SizeNote).Style(mygostyle.FontSize(12), mygostyle.TextColor(k.amber), mygostyle.MaxWidth(550))
					}
					ui.Text(lang.F("价格 %s · 止损 %s · 止盈 %s", action.Request.Price, action.SL, action.TP)).Style(mygostyle.FontSize(13))
				case "close":
					ui.Text(lang.F("市价平仓 %s · %s · 数量 %s", action.Position.Symbol, action.Position.Side, action.Position.Amount)).Style(mygostyle.FontSize(14))
				case "protect":
					ui.Text(lang.F("保护持仓 %s · %s · 数量 %s", action.Position.Symbol, action.Position.Side, action.Position.Amount)).Style(mygostyle.FontSize(14))
					ui.Text(lang.F("止损 %s · 止盈 %s", action.SL, action.TP)).Style(mygostyle.FontSize(13))
				case "cancel-protection":
					ui.Text(lang.F("移除 %s · %s 的全部已选保护单", action.Position.Symbol, action.Position.Side)).Style(mygostyle.FontSize(14))
					ui.Text(lang.T("此操作同时停用对应入场委托的自动保护，尚未成交的数量也不会自动补设保护。")).Style(mygostyle.FontSize(12), mygostyle.TextColor(k.amber), mygostyle.MaxWidth(550))
				case "cancel":
					ui.Text(lang.F("撤销订单 %s · %s", action.Order.ID, action.Order.Symbol)).Style(mygostyle.FontSize(14))
				}
				if action.Identity.Config.Exchange == trading.Binance && action.Kind == "entry" && (action.SL != "" || action.TP != "") {
					ui.Text(lang.T("币安入场成交后由本机提交保护单；应用关闭时无法监控新的成交。")).Style(mygostyle.FontSize(12), mygostyle.TextColor(k.amber), mygostyle.MaxWidth(550))
				}
				ui.Text(lang.T("提交后不会自动重试；网络超时后请先查询订单状态。")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))
			})
			ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(56), mygostyle.NoShrink(true), mygostyle.Padding(8, 24), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center)).Children(func() {
				ui.PrimaryButton(lang.T("确认提交真实交易")).Key("real-confirm-submit").Disabled(modelValue(a, func() bool { return !a.realCanWrite() })).OnClick(func() {
					defer a.publishUI()
					if s.Pending == action {
						a.confirmRealTrade()
					}
				})
				ui.Button(lang.T("取消")).OnClick(func() {
					defer a.publishUI()
					s.Pending = nil
				})
			})
		})
	})
}

func (a *application) realStopDialog(t *ui.Theme, k palette) {
	s := &a.realTrade
	position := *s.Editing
	a.tradingModal("real-edit-stops", func() { s.Editing = nil }, func() bool { return s.Editing != nil }, func(backdrop, panel ui.Element) {
		backdrop.Style(mygostyle.Background(mygostyle.RGBA(0, 0, 0, 0.5)))

		panel.Style(mygostyle.Width(500), mygostyle.Height(330), mygostyle.Radius(10), mygostyle.Background(k.bg), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line)).Label(lang.T("修改真实止盈止损"))
		ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill)).Children(func() {
			dialogHeader(t, k, "修改真实止盈止损", "关闭止盈止损", func() { s.Editing = nil; a.publishUI() })
			ui.Column().Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.Padding(8, 22), mygostyle.Gap(10)).Children(func() {
				ui.Text(position.Symbol + " · " + position.Side + " · " + position.Amount).Style(mygostyle.FontSize(13))
				a.tradeInput(k, "real-edit-sl", "止损触发价", &s.SL, false, s.Writing)
				a.tradeInput(k, "real-edit-tp", "止盈触发价", &s.TP, false, s.Writing)
				ui.Text(lang.T("先建立新的保护单，再撤销旧的保护单。")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))
			})
			ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(52), mygostyle.NoShrink(true), mygostyle.Padding(8, 22)).Children(func() {
				ui.PrimaryButton(lang.T("核对止盈止损")).Key("real-review-stops").Disabled(modelValue(a, func() bool { return !a.realCanWrite() })).OnClick(func() {
					defer a.publishUI()
					a.reviewRealPositionUI("protect", position)
				})
				ui.Button(lang.T("移除全部止盈止损")).Key("real-remove-stops").Disabled(modelValue(a, func() bool { return !a.realCanWrite() })).OnClick(func() {
					defer a.publishUI()
					a.reviewRealPositionUI("cancel-protection", position)
				})
			})
		})
	})
}

func (a *application) realQuote() string {
	s := a.realTrade.Symbol
	for _, quote := range []string{"USDT", "USDC", "FDUSD", "BTC", "ETH", "BNB", "EUR", "TRY"} {
		if strings.HasSuffix(strings.TrimSuffix(s, "-SWAP"), quote) {
			return quote
		}
	}
	return "USDT"
}
func (a *application) realMoney(v float64) string {
	return strconv.FormatFloat(v, 'f', 2, 64) + " " + a.realQuote()
}

// realSignedMoney keeps the sign visible for gains and losses in the report.
func (a *application) realSignedMoney(v float64) string {
	if math.Abs(v) < 0.005 {
		return "0.00 " + a.realQuote()
	}
	sign := "+"
	if v < 0 {
		sign = "-"
	}
	return sign + strconv.FormatFloat(math.Abs(v), 'f', 2, 64) + " " + a.realQuote()
}
