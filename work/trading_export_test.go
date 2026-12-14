package main

import (
	"archive/zip"
	"bytes"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"candle/lang"
	"candle/trading"
)

// Sheet names, headers and side labels must follow the UI language.
func TestExcelSheetsFollowLanguage(t *testing.T) {
	lang.Set("en")
	defer lang.Set("")
	real := realTradeSheets(nil, realStats{}, nil, "USDT")
	if real[0].Name != "Summary" || real[0].Rows[0][0] != "Indicators" {
		t.Fatalf("real summary not translated: %+v", real[0])
	}
	if real[1].Name != "Orders" || real[1].Rows[0][1] != "Time" {
		t.Fatalf("real orders sheet not translated: %+v", real[1])
	}
	paper := paperTradeSheets(&paperAccount{
		Trades: []paperTrade{{ID: 1, Side: 1, Why: exitStop}},
		Orders: []paperOrder{{ID: 2, Kind: orderLimit, Side: 1}},
	}, "BTCUSDT", true, paperStats{})
	if paper[3].Rows[1][0] != "Flat" {
		t.Fatalf("flat side not translated: %+v", paper[3].Rows)
	}
	if why := paper[1].Rows[1][11]; why != "Stop loss" {
		t.Fatalf("exit reason = %v, want Stop loss", why)
	}
	if kind, side := paper[2].Rows[1][1], paper[2].Rows[1][2]; kind != "Limit" || side != "Buy" {
		t.Fatalf("order = %v %v, want Limit Buy", kind, side)
	}
	long := paperTradeSheets(&paperAccount{Pos: paperPosition{Side: 1}}, "BTCUSDT", true, paperStats{})
	if long[3].Rows[1][0] != "Long" {
		t.Fatalf("long side not translated: %+v", long[3].Rows)
	}
}

func TestRealTradeSheets(t *testing.T) {
	orders := []trading.Order{{
		ID: "o1", Symbol: "BTCUSDT", Side: "buy", Type: "market",
		Amount: "0.001", Filled: "0.001", AvgPrice: "80000", Status: "filled",
		Time: "1733475845000",
	}}
	st := realStats{
		Initial: 1000, Equity: 1020, RealizedPnL: 20, TotalTrades: 1, Wins: 1,
		Closed: []realClosedTrade{{OrderID: "o1", Symbol: "BTCUSDT", Side: "long", Qty: 0.001, OpenPrice: 80000, ClosePrice: 82000, PnL: 2, ReturnPct: 2.5, CloseTime: 1733475845000}},
	}
	pos := []trading.Position{{Symbol: "ETHUSDT", Side: "long", Amount: "1", EntryPrice: "3000", MarkPrice: "3100"}}
	sheets := realTradeSheets(orders, st, pos, "USDT")
	if len(sheets) != 4 {
		t.Fatalf("sheets = %d, want 4", len(sheets))
	}
	if sheets[1].Name != "订单记录" || len(sheets[1].Rows) != 2 {
		t.Fatalf("order sheet wrong: %+v", sheets[1])
	}
	if !strings.Contains(fmt.Sprint(sheets[1].Rows[1]), "BTCUSDT") {
		t.Fatalf("order row missing symbol: %v", sheets[1].Rows[1])
	}
	if sheets[2].Name != "成交盈亏" || len(sheets[2].Rows) != 2 || !strings.Contains(fmt.Sprint(sheets[2].Rows[1]), "82000") {
		t.Fatalf("closed sheet wrong: %+v", sheets[2])
	}
	if sheets[3].Name != "当前持仓" || len(sheets[3].Rows) != 2 {
		t.Fatalf("position sheet wrong: %+v", sheets[3])
	}
	data, err := buildXLSX(sheets)
	if err != nil {
		t.Fatal(err)
	}
	// The exchange's decimal strings land as numbers, a missing one blank.
	orderCells, posCells := readXLSXSheet(t, data, 2), readXLSXSheet(t, data, 4)
	if orderCells["F2"] != (xlsxTestCell{"0.001", true}) || orderCells["I2"] != (xlsxTestCell{"80000", true}) {
		t.Fatalf("order amounts not numbers: %v", orderCells)
	}
	if _, ok := orderCells["H2"]; ok {
		t.Fatalf("missing price written as %v, want blank", orderCells["H2"])
	}
	if posCells["C2"] != (xlsxTestCell{"1", true}) || posCells["E2"] != (xlsxTestCell{"3100", true}) {
		t.Fatalf("position amounts not numbers: %v", posCells)
	}
}

func TestPaperTradeSheets(t *testing.T) {
	sim := &paperAccount{
		Initial: 10000, Cash: 10020,
		Trades: []paperTrade{{ID: 1, Side: 1, Qty: 0.1, Entry: 100, Exit: 120, Fee: 0.04, PnL: 1.96, ReturnPct: 20, EntryTime: 1700000000000, ExitTime: 1700003600000, Why: exitTarget}},
		Orders: []paperOrder{{ID: 2, Kind: orderLimit, Side: 1, Qty: 0.1, Price: 110, Placed: 1700007200000}},
		Pos:    paperPosition{Side: 1, Qty: 0.1, Entry: 100, Fee: 0.04, Time: 1700000000000},
		Curve:  []float64{10000, 10010, 10020},
	}
	st := sim.stats(120)
	sheets := paperTradeSheets(sim, "BTCUSDT", false, st) // a replay's: its trades are in the chart's market
	if len(sheets) != 5 {
		t.Fatalf("sheets = %d, want 5", len(sheets))
	}
	if got := fmt.Sprint(sheets[1].Rows[1]); sheets[1].Name != "成交明细" || len(sheets[1].Rows) != 2 || got != fmt.Sprint([]any{1, "BTCUSDT", "多", 0.1, xlsxTime(1700000000000), xlsxTime(1700003600000), 100.0, 120.0, 0.04, 1.96, 20.0, "止盈"}) {
		t.Fatalf("trade row = %v", got)
	}
	if got := fmt.Sprint(sheets[2].Rows[1]); sheets[2].Name != "当前挂单" || got != fmt.Sprint([]any{2, "限价", "买", 0.1, 110.0, xlsxTime(1700007200000)}) {
		t.Fatalf("order row = %v", got)
	}
	if sheets[3].Name != "当前持仓" || len(sheets[3].Rows) != 2 {
		t.Fatalf("position sheet wrong: %+v", sheets[3])
	}
	if sheets[4].Name != "权益曲线" || len(sheets[4].Rows) != 4 {
		t.Fatalf("curve sheet wrong: %+v", sheets[4])
	}
	data, err := buildXLSX(sheets)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(zr.File) != 10 {
		t.Fatalf("bad workbook: files=%d err=%v", len(zr.File), err)
	}
}

// The live trading report's export button saves a real workbook.
func TestRealReportExportExcelButton(t *testing.T) {
	a := testApp()
	s := &a.realTrade
	s.On = true
	s.ReportOpen = true
	s.Symbol, s.Chart = "BTCUSDT", "BTCUSDT"
	s.Config = trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}
	s.Balances = []trading.Balance{{Asset: "USDT", Total: "102.00", Free: "100.00"}}
	s.History = []trading.Order{
		{ID: "o0", Symbol: "BTCUSDT", Side: "buy", Amount: "1", Filled: "1", AvgPrice: "100", Status: "filled", Time: "1700000000000"},
		{ID: "o1", Symbol: "BTCUSDT", Side: "sell", Amount: "0.5", Filled: "0.5", AvgPrice: "110", Status: "filled", Time: "1700000200000"},
		{ID: "o2", Symbol: "BTCUSDT", Side: "sell", Amount: "0.5", Filled: "0.5", AvgPrice: "105", Status: "filled", Time: "1700000100000"},
	}
	var savedName string
	var saved []byte
	a.saveXLSX = func(name string, data []byte) (string, error) {
		savedName, saved = name, data
		return "/tmp/" + name, nil
	}
	tt := newTester(a, true)
	tt.Resize(1320, 900)
	tt.Frame()
	if !tt.HasText("导出 Excel") {
		t.Fatalf("export button missing: %v", tt.Texts())
	}
	shot(t, tt, "real-report-excel-button")
	click(t, tt, "导出 Excel")
	tt.Frame()
	if !strings.HasPrefix(savedName, "real-trades-") || !strings.HasSuffix(savedName, ".xlsx") {
		t.Fatalf("bad workbook name %q", savedName)
	}
	zr, err := zip.NewReader(bytes.NewReader(saved), int64(len(saved)))
	if err != nil || len(zr.File) != 9 {
		t.Fatalf("bad workbook: files=%d err=%v", len(zr.File), err)
	}
	// Orders newest first, their amounts numbers.
	orders := readXLSXSheet(t, saved, 2)
	if ids := []string{orders["A2"].text, orders["A3"].text, orders["A4"].text}; fmt.Sprint(ids) != "[o1 o2 o0]" {
		t.Fatalf("order ids = %v, want newest first [o1 o2 o0]", ids)
	}
	if orders["F2"] != (xlsxTestCell{"0.5", true}) {
		t.Fatalf("amount F2 = %v, want the number 0.5", orders["F2"])
	}
}

// The paper report's export button saves the simulated account's workbook.
func TestPaperReportExportExcelButton(t *testing.T) {
	a := testApp()
	sim := &a.set.Paper.Acct
	sim.ReportOpen = true
	sim.Trades = []paperTrade{
		{ID: 1, Side: 1, Qty: 0.1, Entry: 100, Exit: 120, PnL: 2, EntryTime: 1700000000000, ExitTime: 1700003600000}, // from before trades kept their market
		{ID: 2, Symbol: "ETHUSDT", Side: -1, Qty: 2, Entry: 3000, Exit: 3100, PnL: -200, EntryTime: 1700007200000, ExitTime: 1700010800000, Why: exitStop},
	}
	sim.Orders = []paperOrder{{ID: 3, Kind: orderStop, Side: -1, Qty: 1, Price: 2900, Placed: 1700014400000}}
	var savedName string
	var saved []byte
	a.saveXLSX = func(name string, data []byte) (string, error) {
		savedName, saved = name, data
		return "/tmp/" + name, nil
	}
	tt := newTester(a, true)
	tt.Frame()
	if !tt.HasText("导出 Excel") {
		t.Fatalf("export button missing: %v", tt.Texts())
	}
	shot(t, tt, "paper-report-excel-button")
	click(t, tt, "导出 Excel")
	tt.Frame()
	if !strings.HasPrefix(savedName, "paper-trades-") || !strings.HasSuffix(savedName, ".xlsx") {
		t.Fatalf("bad workbook name %q", savedName)
	}
	zr, err := zip.NewReader(bytes.NewReader(saved), int64(len(saved)))
	if err != nil || len(zr.File) != 10 {
		t.Fatalf("bad workbook: files=%d err=%v", len(zr.File), err)
	}
	// Each trade's market and why it closed, the order's kind and side, in words.
	trades, orders := readXLSXSheet(t, saved, 2), readXLSXSheet(t, saved, 3)
	for ref, want := range map[string]xlsxTestCell{
		"B1": {text: "品种"}, "B2": {text: "—"}, "B3": {text: "ETHUSDT"},
		"C3": {text: "空"}, "D3": {"2", true}, "L3": {text: "止损"},
	} {
		if trades[ref] != want {
			t.Errorf("trades %s = %v, want %v", ref, trades[ref], want)
		}
	}
	if orders["B2"].text != "触发单" || orders["C2"].text != "卖" || orders["D2"] != (xlsxTestCell{"1", true}) {
		t.Fatalf("order row = %v %v %v", orders["B2"], orders["C2"], orders["D2"])
	}
}

// The exchange API page's Orders tab exports exactly the rows on screen: the
// displayed fill price, the same realized PnL and the IDs hidden in the symbol
// column, all as a real workbook.
func TestExchangeAPIOrdersExcelButton(t *testing.T) {
	a, f := tradingTestApp()
	a.trading.Tab = "orders"
	f.orders = []trading.Order{
		{ID: "o1", ClientID: "cli1", Symbol: "BTCUSDT", Side: "buy", Type: "limit", Amount: "0.01", Filled: "0", Price: "46067", Status: "new", Time: "1700000200000"},
		{ID: "o2", ClientID: "cli2", Symbol: "BTCUSDT", Side: "sell", Type: "market", Amount: "0.01", Filled: "0.01", AvgPrice: "46859", Status: "filled", Time: "1700000100000"},
	}
	var savedName string
	var saved []byte
	a.saveXLSX = func(name string, data []byte) (string, error) {
		savedName, saved = name, data
		return "/tmp/" + name, nil
	}
	tt := newTester(a, true)
	tt.Frame()
	if !tt.HasText("导出 Excel") {
		t.Fatalf("order export button missing: %v", tt.Texts())
	}
	click(t, tt, "导出 Excel")
	if !strings.HasPrefix(savedName, "exchange-orders-") || !strings.HasSuffix(savedName, ".xlsx") {
		t.Fatalf("bad workbook name %q", savedName)
	}
	zr, err := zip.NewReader(bytes.NewReader(saved), int64(len(saved)))
	if err != nil || len(zr.File) != 7 {
		t.Fatalf("bad workbook: files=%d err=%v", len(zr.File), err)
	}
	rows := readXLSXSheet(t, saved, 1)
	for ref, want := range map[string]xlsxTestCell{
		"A1": {text: "时间"}, "B1": {text: "品种"}, "C1": {text: "订单 ID"}, "M1": {text: "盈亏"},
		"C2": {text: "o1"}, "D2": {text: "cli1"}, "E2": {text: "买入"}, "F2": {text: "限价"},
		"G2": {"0.01", true}, "I2": {"46067", true},
		"F3": {text: "市价"}, "I3": {"46859", true}, "J3": {"46859", true},
	} {
		if rows[ref] != want {
			t.Errorf("orders %s = %v, want %v", ref, rows[ref], want)
		}
	}
}

// The export mirrors the table's PnL pairing: only closing orders get a
// figure, and a missing exchange price falls back to the fill average.
func TestExchangeAPIOrderSheetPnLAndBlanks(t *testing.T) {
	orders := []trading.Order{
		{ID: "open", Symbol: "BTCUSDT", Side: "buy", Algo: true, Amount: "0.001", TriggerPrice: "38899"},
		{ID: "close", Symbol: "BTCUSDT", Side: "sell", Type: "market", Price: "", AvgPrice: "46285.16"},
	}
	rows := exchangeAPIOrderSheets(orders, map[string]float64{"close": 0.7863}, "test · 实盘")
	if len(rows) != 2 || len(rows[0].Rows) != 3 {
		t.Fatalf("sheets = %d, order rows = %d", len(rows), len(rows[0].Rows))
	}
	if rows[0].Rows[1][5] != "条件订单" || rows[0].Rows[1][10] != float64(38899) {
		t.Fatalf("algo row = %+v", rows[0].Rows[1])
	}
	if rows[0].Rows[2][8] != 46285.16 || rows[0].Rows[2][12] != 0.7863 {
		t.Fatalf("close row = %+v", rows[0].Rows[2])
	}
	if rows[0].Rows[1][12] != "" {
		t.Fatalf("open order got a PnL: %+v", rows[0].Rows[1])
	}
}

// Nothing in an exported workbook may be left in Chinese when the UI is in
// English: sheet names, headers and every translated cell value. Exchange
// native codes (status, position side) stay as the exchange sent them.
func TestExchangeAPIOrderExportIsEnglishInEnglishMode(t *testing.T) {
	lang.Set("en")
	defer lang.Set("")
	orders := []trading.Order{
		{ID: "o1", Symbol: "BTCUSDT", Side: "buy", Type: "limit", Amount: "0.01", Filled: "0", Price: "46067", Status: "new", Time: "1700000200000", PositionSide: "net"},
		{ID: "o2", Symbol: "BTCUSDT", Side: "sell", Type: "market", Amount: "0.01", Filled: "0.01", AvgPrice: "46859", Status: "filled", Time: "1700000100000", TakeProfit: "48000", StopLoss: "45000"},
		{ID: "o3", Symbol: "BTCUSDT", Side: "buy", Algo: true, Amount: "0.001", TriggerPrice: "38899", Time: "1700000300000", PositionSide: "long"},
	}
	sheets := exchangeAPIOrderSheets(orders, map[string]float64{}, "BTCUSDT · Live")
	han := regexp.MustCompile(`[\p{Han}]`)
	for _, sh := range sheets {
		if loc := han.FindString(sh.Name); loc != "" {
			t.Errorf("sheet name %q has Chinese %q", sh.Name, loc)
		}
		for ri, row := range sh.Rows {
			for ci, cell := range row {
				s, ok := cell.(string)
				if !ok {
					continue
				}
				if loc := han.FindString(s); loc != "" {
					t.Errorf("sheet %q row %d col %d: %q has Chinese %q", sh.Name, ri+1, ci+1, s, loc)
				}
			}
		}
	}
}
