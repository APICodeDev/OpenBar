package main

import (
	"fmt"
	"sort"
	"time"

	"candle/lang"
	"candle/trading"
)

// exportRealTradingExcel writes the live account's record: raw exchange
// orders, paired closed trades with realized PnL and a performance summary.
func (a *application) exportRealTradingExcel() {
	s := &a.realTrade
	orders := sortRealOrdersForExport(s.History)
	balance, _, pnl := a.realBalance()
	st := computeRealStats(s.Config.Exchange, s.History, balance, pnl)
	quote := a.realQuote()
	name := fmt.Sprintf("real-trades-%s-%s.xlsx", tradingProfileLabel(s.Config), time.Now().Format("20060102-150405"))
	data, err := buildXLSX(realTradeSheets(orders, st, s.Positions, quote))
	if err != nil {
		a.notify(lang.F("Excel 没导出上：%s", err), "")
		return
	}
	switch path, err := a.saveXLSX(name, data); {
	case err != nil:
		a.notify(lang.F("Excel 没导出上：%s", err), "")
	case path != "":
		a.notify(lang.F("已导出 Excel：%s", path), "")
	}
}

// realTradeSheets builds the workbook for an exchange account's records.
func realTradeSheets(orders []trading.Order, st realStats, positions []trading.Position, quote string) []xlsxSheet {
	summary := xlsxSheet{Name: lang.T("绩效摘要"), Rows: [][]any{
		{lang.T("指标"), lang.T("数值")},
		{lang.T("初始资金"), st.Initial},
		{lang.T("当前权益"), st.Equity},
		{lang.T("已实现盈亏"), st.RealizedPnL},
		{lang.T("未实现盈亏"), st.Unrealized},
		{lang.T("净盈亏"), st.NetPnL},
		{lang.T("净收益率 %"), st.NetPct},
		{lang.T("交易笔数"), st.TotalTrades},
		{lang.T("盈利笔数"), st.Wins},
		{lang.T("亏损笔数"), st.Losses},
		{lang.T("胜率 %"), st.WinRate},
		{lang.T("盈亏比"), st.ProfitFactor},
		{lang.T("最大回撤 %"), st.MaxDrawdown},
		{lang.T("计价币种"), quote},
	}}

	orderRows := [][]any{{lang.T("订单 ID"), lang.T("时间"), lang.T("品种"), lang.T("方向"), lang.T("类型"), lang.T("委托数量"), lang.T("成交数量"), lang.T("价格"), lang.T("均价"), lang.T("状态"), lang.T("持仓方向"), lang.T("止盈"), lang.T("止损")}}
	for _, o := range orders {
		orderRows = append(orderRows, []any{
			o.ID, trading.OrderTimeText(o.Time), o.Symbol, o.Side, o.Type,
			xlsxNumber(o.Amount), xlsxNumber(o.Filled), xlsxNumber(o.Price), xlsxNumber(o.AvgPrice), o.Status,
			o.PositionSide, xlsxNumber(o.TakeProfit), xlsxNumber(o.StopLoss),
		})
	}
	orderSheet := xlsxSheet{Name: lang.T("订单记录"), Rows: orderRows}

	closedRows := [][]any{{lang.T("订单 ID"), lang.T("品种"), lang.T("方向"), lang.T("数量"), lang.T("开仓价"), lang.T("平仓价"), lang.T("盈亏"), lang.T("收益率 %"), lang.T("平仓时间")}}
	for _, c := range st.Closed {
		closedRows = append(closedRows, []any{
			c.OrderID, c.Symbol, c.Side, c.Qty,
			c.OpenPrice, c.ClosePrice, c.PnL,
			c.ReturnPct, trading.OrderTimeText(fmt.Sprintf("%d", c.CloseTime)),
		})
	}
	closed := xlsxSheet{Name: lang.T("成交盈亏"), Rows: closedRows}

	posRows := [][]any{{lang.T("品种"), lang.T("方向"), lang.T("数量"), lang.T("开仓价"), lang.T("标记价"), lang.T("未实现盈亏"), lang.T("杠杆"), lang.T("持仓模式")}}
	for _, p := range positions {
		posRows = append(posRows, []any{
			p.Symbol, p.Side, xlsxNumber(p.Amount), xlsxNumber(p.EntryPrice), xlsxNumber(p.MarkPrice),
			xlsxNumber(p.UnrealizedPnL), xlsxNumber(p.Leverage), p.MarginMode,
		})
	}
	posSheet := xlsxSheet{Name: lang.T("当前持仓"), Rows: posRows}

	return []xlsxSheet{summary, orderSheet, closed, posSheet}
}

// exportPaperTradingExcel writes the simulated (live paper or replay) account
// record: closed trades, working orders, the open position and a summary.
func (a *application) exportPaperTradingExcel(sim *paperAccount, symbol string) {
	price := 0.0
	if len(a.bars) > 0 {
		price = a.bars[len(a.bars)-1].C
	}
	if !a.replay.active {
		price = a.paperMark()
	}
	st := sim.stats(price)
	label := "paper"
	if a.replay.active {
		label = "replay"
	}
	name := fmt.Sprintf("%s-trades-%s.xlsx", label, time.Now().Format("20060102-150405"))
	data, err := buildXLSX(paperTradeSheets(sim, symbol, !a.replay.active, st))
	if err != nil {
		a.notify(lang.F("Excel 没导出上：%s", err), "")
		return
	}
	switch path, err := a.saveXLSX(name, data); {
	case err != nil:
		a.notify(lang.F("Excel 没导出上：%s", err), "")
	case path != "":
		a.notify(lang.F("已导出 Excel：%s", path), "")
	}
}

// paperTradeSheets builds the workbook for a simulated account: live is the
// live paper account, otherwise the replay's, whose market is symbol.
func paperTradeSheets(sim *paperAccount, symbol string, live bool, st paperStats) []xlsxSheet {
	summary := xlsxSheet{Name: lang.T("绩效摘要"), Rows: [][]any{
		{lang.T("指标"), lang.T("数值")},
		{lang.T("品种"), symbol},
		{lang.T("初始资金"), st.Initial},
		{lang.T("当前权益"), st.Equity},
		{lang.T("现金"), st.Cash},
		{lang.T("已实现盈亏"), st.RealizedPnL},
		{lang.T("未实现盈亏"), st.Unrealized},
		{lang.T("净盈亏"), st.NetPnL},
		{lang.T("净收益率 %"), st.NetPct},
		{lang.T("交易笔数"), st.TotalTrades},
		{lang.T("盈利笔数"), st.Wins},
		{lang.T("亏损笔数"), st.Losses},
		{lang.T("胜率 %"), st.WinRate},
		{lang.T("盈亏比"), st.ProfitFactor},
		{lang.T("最大回撤 %"), st.MaxDrawdown},
	}}

	tradeRows := [][]any{{lang.T("序号"), lang.T("品种"), lang.T("方向"), lang.T("数量"), lang.T("开仓时间"), lang.T("平仓时间"), lang.T("开仓价"), lang.T("平仓价"), lang.T("手续费"), lang.T("盈亏"), lang.T("收益率 %"), lang.T("平仓原因")}}
	for _, tr := range sim.Trades {
		side := lang.T("多")
		if tr.Side < 0 {
			side = lang.T("空")
		}
		sym := tr.market(live, symbol)
		if sym == "" {
			sym = "—"
		}
		tradeRows = append(tradeRows, []any{
			tr.ID, sym, side, tr.Qty,
			xlsxTime(tr.EntryTime), xlsxTime(tr.ExitTime),
			tr.Entry, tr.Exit, tr.Fee,
			tr.PnL, tr.ReturnPct, exitText(tr.Why),
		})
	}
	trades := xlsxSheet{Name: lang.T("成交明细"), Rows: tradeRows}

	orderRows := [][]any{{lang.T("订单 ID"), lang.T("类型"), lang.T("方向"), lang.T("数量"), lang.T("价格"), lang.T("下单时间")}}
	for _, o := range sim.Orders {
		orderRows = append(orderRows, []any{
			o.ID, kindText(o.Kind), sideText(o.Side), o.Qty, o.Price, xlsxTime(o.Placed),
		})
	}
	orders := xlsxSheet{Name: lang.T("当前挂单"), Rows: orderRows}

	side := lang.T("空仓")
	if sim.Pos.Side > 0 {
		side = lang.T("多")
	} else if sim.Pos.Side < 0 {
		side = lang.T("空")
	}
	pos := xlsxSheet{Name: lang.T("当前持仓"), Rows: [][]any{
		{lang.T("方向"), lang.T("数量"), lang.T("开仓价"), lang.T("手续费"), lang.T("开仓时间"), lang.T("止损"), lang.T("止盈")},
		{side, sim.Pos.Qty, sim.Pos.Entry, sim.Pos.Fee, xlsxTime(sim.Pos.Time), sim.Pos.SL, sim.Pos.TP},
	}}

	curve := xlsxSheet{Name: lang.T("权益曲线"), Rows: [][]any{{lang.T("序号"), lang.T("权益")}}}
	for i, v := range sim.Curve {
		curve.Rows = append(curve.Rows, []any{i, v})
	}

	return []xlsxSheet{summary, trades, orders, pos, curve}
}

// exportExchangeAPIOrdersExcel saves the orders currently shown on the
// exchange API page's Orders tab. It uses the same realized-PnL pairing as the
// table, so the exported figures match what the user sees on screen.
func (a *application) exportExchangeAPIOrdersExcel() {
	s := &a.trading
	if !s.OrderDone || len(s.Orders) == 0 {
		a.notify(lang.T("没有可导出的订单"), "")
		return
	}
	label := tradingProfileLabel(s.Config)
	st := computeRealStats(s.Config.Exchange, s.Orders, 0, 0)
	name := fmt.Sprintf("exchange-orders-%s-%s.xlsx", label, time.Now().Format("20060102-150405"))
	data, err := buildXLSX(exchangeAPIOrderSheets(s.Orders, st.PnLByOrder, label))
	if err != nil {
		a.notify(lang.F("Excel 没导出上：%s", err), "")
		return
	}
	switch path, err := a.saveXLSX(name, data); {
	case err != nil:
		a.notify(lang.F("Excel 没导出上：%s", err), "")
	case path != "":
		a.notify(lang.F("已导出 Excel：%s", path), "")
	}
}

// exchangeAPIOrderSheets mirrors the Orders table: one row per displayed
// order, with the order and client IDs in their own columns and the amount
// columns written as numbers Excel can sum. A missing PnL stays blank.
func exchangeAPIOrderSheets(orders []trading.Order, pnl map[string]float64, profile string) []xlsxSheet {
	rows := [][]any{{lang.T("时间"), lang.T("品种"), lang.T("订单 ID"), lang.T("Client ID"),
		lang.T("方向"), lang.T("类型"), lang.T("数量"), lang.T("已成交"),
		lang.T("价格"), lang.T("均价"), lang.T("触发价"), lang.T("状态"), lang.T("盈亏"),
		lang.T("持仓方向"), lang.T("止盈"), lang.T("止损")}}
	for _, o := range orders {
		var gain any = ""
		if v, ok := pnl[o.ID]; ok && v != 0 {
			gain = v
		}
		kind := tradeWord(o.Type)
		if o.Algo {
			kind = lang.T("条件订单")
		}
		rows = append(rows, []any{
			trading.OrderTimeText(o.Time), o.Symbol, o.ID, o.ClientID,
			tradeWord(o.Side), kind, xlsxNumber(o.Amount), xlsxNumber(o.Filled),
			xlsxNumber(trading.DisplayPrice(o)), xlsxNumber(o.AvgPrice), xlsxNumber(o.TriggerPrice), o.Status, gain,
			o.PositionSide, xlsxNumber(o.TakeProfit), xlsxNumber(o.StopLoss),
		})
	}
	return []xlsxSheet{{Name: lang.T("订单记录"), Rows: rows}, {Name: lang.T("查询信息"), Rows: [][]any{
		{lang.T("账户"), profile},
		{lang.T("导出时间"), time.Now().Format("2006-01-02 15:04:05")},
	}}}
}

// sortRealOrdersForExport returns the account's order history newest first,
// leaving the caller's slice untouched. Unparseable timestamps go last.
func sortRealOrdersForExport(orders []trading.Order) []trading.Order {
	out := append([]trading.Order(nil), orders...)
	sort.SliceStable(out, func(i, j int) bool {
		return trading.OrderTimeValue(out[i].Time) > trading.OrderTimeValue(out[j].Time)
	})
	return out
}
