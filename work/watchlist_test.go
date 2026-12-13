package main

import (
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"candle/market"
)

func TestWatchlistHoverRemove(t *testing.T) {
	for _, name := range []string{"default", "custom"} {
		t.Run(name, func(t *testing.T) {
			a := testApp()
			if name == "custom" {
				a.set.ActiveDeck = "Mine"
				a.set.WatchDecks = []watchDeck{{Name: "Mine", Groups: []watchGroup{{Name: "Main", Symbols: []string{"BTCUSDT", "ETHUSDT"}}}}}
			}
			a.quotes["ETHUSDT"] = market.Ticker{Symbol: "ETHUSDT", Last: 1234.5}
			a.dayOpens["ETHUSDT"] = dayOpen{day: a.dayStart(time.Now()), price: 1000}
			tt := newTester(a, true)
			const remove = "移出自选 ETH"
			if r, _ := tt.Find(remove); r.W > 0 && r.H > 0 {
				t.Fatalf("remove button shows before hover: %v", r)
			}
			row := findBounds(t, tt, "ETH/USDT")
			price := findBounds(t, tt, "1,234.5000")
			pct := findBounds(t, tt, "+23.45%")
			tt.MoveTo(testPoint(row.X+40, row.Y+row.H/2))
			tt.Frame()
			tt.Frame()
			button := findBounds(t, tt, remove)
			if !containsBounds(row, button) || button.X < pct.X+pct.W {
				t.Errorf("hover remove button %v overlaps the numbers or leaves row %v", button, row)
			}
			if got := findBounds(t, tt, "1,234.5000"); got != price {
				t.Errorf("hover moved the price from %v to %v", price, got)
			}
			if got := findBounds(t, tt, "+23.45%"); got != pct {
				t.Errorf("hover moved the percentage from %v to %v", pct, got)
			}
			click(t, tt, remove)
			if a.symbol != "BTCUSDT" || a.watched("ETHUSDT") || tt.HasText("ETH/USDT") {
				t.Fatalf("hover removal left chart at %s with watchlist %v", a.symbol, a.watchedSymbols())
			}
			if name == "custom" && !slices.Contains(a.set.Watch, "ETHUSDT") {
				t.Fatal("removing from a custom list also removed from the default list")
			}
		})
	}
}

func TestWatchQuoteUpdatesWhileNaming(t *testing.T) {
	a := testApp()
	a.dayOpens["ETHUSDT"] = dayOpen{day: a.dayStart(time.Now()), price: 1000}
	tt := newTester(a, true)
	click(t, tt, "切换自选列表")
	click(t, tt, "新建自定义列表…")
	tt.Type("Live")

	a.quotes["ETHUSDT"] = market.Ticker{Symbol: "ETHUSDT", Last: 1234.5}
	btc := a.quotes["BTCUSDT"]
	btc.QuoteVolume = 9e9
	a.quotes["BTCUSDT"] = btc
	a.refreshWatch()
	tt.Frame()
	for _, text := range []string{"1,234.5000", "+23.45%", "9.00B USDT"} {
		if !tt.HasExactText(text) {
			t.Errorf("quote update did not show %q", text)
		}
	}
	tt.Type(" quotes")
	press(tt, 0, ui.KeyEnter)
	if a.set.ActiveDeck != "Live quotes" {
		t.Fatalf("editing across a quote update created deck %q", a.set.ActiveDeck)
	}
}

func TestWatchKeysRevealLastRow(t *testing.T) {
	a := testApp()
	for i := range 80 {
		a.set.Watch = append(a.set.Watch, fmt.Sprintf("WATCH%02dUSDT", i))
	}
	tt := newTester(a, true)
	press(tt, 0, ui.KeyUp)
	row, ok := tt.Find("WATCH79/USDT")
	detail := findBounds(t, tt, "拖动调整商品详情的高度")
	if a.symbol != "WATCH79USDT" || !ok || row.H != quoteRowH || row.Y+row.H > detail.Y+1 {
		t.Fatalf("Up wrapped to %s with row %v above detail %v", a.symbol, row, detail)
	}
}

func TestCurrentSymbolWatchToggle(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	press(tt, ui.Alt, ui.KeyW)
	if a.watched("BTCUSDT") || !tt.HasText("已把 BTC 移出自选") {
		t.Fatal("Alt+W did not remove BTC and confirm the change")
	}
	press(tt, ui.Alt, ui.KeyW)
	if !a.watched("BTCUSDT") || !tt.HasText("已把 BTC 加入自选") {
		t.Fatal("Alt+W did not add BTC and confirm the change")
	}
	name := findBounds(t, tt, "切换品种")
	plus := findBounds(t, tt, "对比")
	star := findBounds(t, tt, "将当前品种移出自选")
	if star.X < plus.X+plus.W || star.X-plus.X-plus.W > 12 || star.Y < name.Y || star.Y+star.H > name.Y+name.H {
		t.Fatalf("watch star %v is not beside the compare button %v", star, plus)
	}
	click(t, tt, "将当前品种移出自选")
	if a.watched("BTCUSDT") || a.symSearch || a.symbol != "BTCUSDT" {
		t.Fatal("clicking the filled star did not just remove the current symbol")
	}
	click(t, tt, "将当前品种加入自选")
	if !a.watched("BTCUSDT") {
		t.Fatal("clicking the empty star did not add the current symbol")
	}
	tt.Resize(960, 560)
	tt.Frame()
	tt.Frame()
	click(t, tt, "将当前品种移出自选")
	if a.watched("BTCUSDT") {
		t.Fatal("the star did not remove the current symbol at minimum window width")
	}
}

// mixedApp is testApp watching coins, futures and stocks, mixed up.
func mixedApp() *application {
	a := testApp()
	a.set.Watch = []string{"BTCUSDT", "CME:NQ", "US:NVDA", "ETHUSDT", "CME:MNQ", "US:AAPL", "SOLUSDT"}
	for i, s := range a.set.Watch {
		if market.IsYahoo(s) {
			a.quotes[s] = market.Ticker{Symbol: s, Open: 100, Last: 100 + float64(i)}
		}
	}
	return a
}

func syms(rows []watchRow) (out []string) {
	for _, r := range rows {
		if r.sym == "" {
			out = append(out, "#"+r.sec.key)
		} else {
			out = append(out, r.sym)
		}
	}
	return out
}

// The watchlist parts by market, in the order the sections were put in, a
// folded one showing its heading only.
func TestWatchRows(t *testing.T) {
	a := mixedApp()
	if got, want := syms(a.watchRows()), []string{"#crypto", "BTCUSDT", "ETHUSDT", "SOLUSDT", "#futures", "CME:NQ", "CME:MNQ", "#us", "US:NVDA", "US:AAPL"}; !slices.Equal(got, want) {
		t.Fatalf("rows %v", got)
	}
	a.set.Sections, a.set.Folded = []string{"us", "nonsense", "crypto"}, []string{"crypto"}
	if got, want := syms(a.watchRows()), []string{"#us", "US:NVDA", "US:AAPL", "#crypto", "#futures", "CME:NQ", "CME:MNQ"}; !slices.Equal(got, want) {
		t.Fatalf("rows %v", got)
	}
	if r := a.watchRows()[3]; r.n != 3 {
		t.Fatalf("the folded coins count %d", r.n)
	}
	a.set.Watch = []string{"CME:NQ"}
	if got := syms(a.watchRows()); !slices.Equal(got, []string{"#futures", "CME:NQ"}) {
		t.Fatalf("an empty section shows: %v", got)
	}
}

// A market dragged goes where it drops in its section: to its top dropped
// above, its bottom below; the others stay where they are.
func TestMoveWatch(t *testing.T) {
	for _, c := range []struct {
		sym  string
		to   int // row it goes before
		want []string
	}{
		{"ETHUSDT", 1, []string{"ETHUSDT", "CME:NQ", "US:NVDA", "BTCUSDT", "CME:MNQ", "US:AAPL", "SOLUSDT"}},
		{"BTCUSDT", 4, []string{"ETHUSDT", "CME:NQ", "US:NVDA", "SOLUSDT", "CME:MNQ", "US:AAPL", "BTCUSDT"}},
		{"BTCUSDT", 10, []string{"ETHUSDT", "CME:NQ", "US:NVDA", "SOLUSDT", "CME:MNQ", "US:AAPL", "BTCUSDT"}}, // among the stocks: its bottom
		{"CME:MNQ", 0, []string{"BTCUSDT", "CME:MNQ", "US:NVDA", "ETHUSDT", "CME:NQ", "US:AAPL", "SOLUSDT"}},  // above all: its top
		{"US:AAPL", 8, []string{"BTCUSDT", "CME:NQ", "US:AAPL", "ETHUSDT", "CME:MNQ", "US:NVDA", "SOLUSDT"}},
	} {
		a := mixedApp()
		rows := a.watchRows()
		from := slices.IndexFunc(rows, func(r watchRow) bool { return r.sym == c.sym })
		a.moveWatch(rows, from, c.to)
		if !slices.Equal(a.set.Watch, c.want) {
			t.Errorf("%s before row %d: %v", c.sym, c.to, a.set.Watch)
		}
	}
}

func TestMoveSection(t *testing.T) {
	a := mixedApp()
	a.moveSection("us", "crypto")
	if !slices.Equal(a.set.Sections, []string{"us", "crypto", "perp", "futures", "fx", "cn", "hk", "kr", "jp"}) {
		t.Fatalf("us dropped on crypto: %v", a.set.Sections)
	}
	a.moveSection("us", "futures")
	if !slices.Equal(a.set.Sections, []string{"crypto", "perp", "futures", "us", "fx", "cn", "hk", "kr", "jp"}) {
		t.Fatalf("us dropped on futures: %v", a.set.Sections)
	}
}

// On the screen: a click on a heading folds it and another opens it; a
// row dragged below another in its section goes there; a heading dragged
// onto another takes its place; a market picked from the search opens its
// folded section.
func TestWatchlistOnScreen(t *testing.T) {
	a := mixedApp()
	tt := newTester(a, true)
	shot(t, tt, "watch-sections")
	click(t, tt, "期货")
	if !slices.Equal(a.set.Folded, []string{"futures"}) || tt.HasText(" 微型纳指") {
		t.Fatalf("folded %v, MNQ shows %v", a.set.Folded, tt.HasText(" 微型纳指"))
	}
	shot(t, tt, "watch-folded")
	click(t, tt, "期货")
	if len(a.set.Folded) != 0 || !tt.HasText(" 微型纳指") {
		t.Fatal("not opened again")
	}
	drag := func(from, to string, below bool) {
		t.Helper()
		f, ok1 := tt.Find(from)
		g, ok2 := tt.Find(to)
		if !ok1 || !ok2 {
			t.Fatalf("no %q or %q", from, to)
		}
		x, y := f.X+f.W/2, f.Y+f.H/2
		ty := g.Y + g.H*0.25
		if below {
			ty = g.Y + g.H*0.75
		}
		tt.Press(testPoint(x, y), 0)
		for i := 1; i <= 8; i++ {
			tt.MoveTo(testPoint(x, y+(ty-y)*float32(i)/8))
			tt.Frame()
		}
		tt.Release(testPoint(x, ty))
		tt.Frame()
		tt.Frame()
	}
	// (BTC/USDT is the chart's too, in the top bar: ETH is the watchlist's alone.)
	drag("ETH/USDT", "SOL/USDT", true)
	if got := a.set.Watch; got[3] != "SOLUSDT" || got[len(got)-1] != "ETHUSDT" {
		t.Fatalf("ETH dragged below SOL: %v", got)
	}
	drag("AAPL 苹果", "加密货币", false)
	if got := a.set.Watch; got[2] != "US:AAPL" || got[5] != "US:NVDA" {
		t.Fatalf("AAPL dragged above the coins, to the top of its own section: %v", got)
	}
	drag("美股", "加密货币", false)
	if got := syms(a.watchRows())[0]; got != "#us" {
		t.Fatalf("the stocks dragged above the coins: %v", a.set.Sections)
	}
	shot(t, tt, "watch-moved")
	a.fold("futures")
	a.watch("CME:ES")
	if len(a.set.Folded) != 0 || a.set.Watch[0] != "CME:ES" {
		t.Fatalf("watched ES: folded %v, watch %v", a.set.Folded, a.set.Watch)
	}
}

// The watchlist's left edge drags it wider or narrower, kept in the
// settings; too narrow for them all, the move in price goes, the percent
// stays. Its rows keep no room for the remove button, which shows over the
// numbers on hover.
func TestWatchColumn(t *testing.T) {
	a := mixedApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	tt := newTester(a, false)
	edge, ok := tt.Find("拖动调整自选列表的宽度")
	if !ok || math.Abs(float64(edge.X-(1320-watchW))) > 1 {
		t.Fatalf("the column's edge at %+v, want at %v", edge, 1320-watchW)
	}
	drag := func(dx float32) {
		t.Helper()
		// By the middle below the fold button, which takes the middle itself.
		x, y := edge.X+edge.W/2, edge.Y+edge.H*3/4
		tt.Press(testPoint(x, y), 0)
		for i := 1; i <= 4; i++ {
			tt.MoveTo(testPoint(x+dx*float32(i)/4, y))
			tt.Frame()
		}
		tt.Release(testPoint(x+dx, y))
		tt.Frame()
		tt.Frame()
		edge, _ = tt.Find("拖动调整自选列表的宽度")
	}
	// The fold button rides the edge as it moves.
	onEdge := func(when string) {
		t.Helper()
		if b, ok := tt.Find("折叠自选列表"); !ok || math.Abs(float64(b.X+b.W/2-edge.X)) > 1 {
			t.Fatalf("%s: the fold button at %+v, the edge at %v", when, b, edge.X)
		}
	}
	onEdge("as it starts")
	drag(-60)
	onEdge("dragged 60 left")
	if a.set.Chart.WatchW != watchW+60 || loadSettings(a.file).Chart.WatchW != watchW+60 || math.Abs(float64(edge.X-(1320-watchW-60))) > 1 {
		t.Fatalf("dragged 60 left: %v wide, saved %v, edge at %v", a.set.Chart.WatchW, loadSettings(a.file).Chart.WatchW, edge.X)
	}
	if _, ok := tt.Find("按涨跌排序"); !ok {
		t.Fatal("no column of moves in price, wide")
	}
	drag(400) // as narrow as it goes
	if a.set.Chart.WatchW != watchMinW {
		t.Fatalf("dragged far right: %v wide, want %v", a.set.Chart.WatchW, watchMinW)
	}
	onEdge("dragged far right")
	if _, ok := tt.Find("按涨跌排序"); ok {
		t.Fatal("the moves in price still show, narrow")
	}
	if _, ok := tt.Find("按涨跌%排序"); !ok {
		t.Fatal("no column of moves in percent, narrow")
	}
	// A narrow window keeps the charts chartMinW wide.
	a.set.Chart.WatchW = watchMaxW
	tt.Resize(900, 820)
	tt.Frame()
	tt.Frame()
	if w := a.watchWidth(); w != 900-chartMinW {
		t.Fatalf("in a window 900 wide the column is %v, want %v", w, 900-chartMinW)
	}
	edge, _ = tt.Find("拖动调整自选列表的宽度")
	if math.Abs(float64(edge.X-chartMinW)) > 1 {
		t.Fatalf("in a window 900 wide the column's edge is at %v, want %v", edge.X, chartMinW)
	}
	onEdge("in a narrow window")

	tt.Resize(1320, 820)
	a.set.Chart.WatchW = watchW
	tt.MoveTo(testPoint(400, 400)) // off the rows, on the chart
	tt.Frame()
	tt.Frame()
	// Delete after a click on the chart leaves the list as it is: it is the
	// drawings' key there. After a click on a row, it takes that row off.
	tt.ClickAt(testPoint(400, 400))
	tt.Frame()
	tt.Key(0, ui.KeyDelete)
	tt.Frame()
	if !slices.Contains(a.set.Watch, a.symbol) {
		t.Fatalf("Delete over the chart took %s off: %v", a.symbol, a.set.Watch)
	}
	click(t, tt, "ETH/USDT")
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if slices.Contains(a.set.Watch, "ETHUSDT") {
		t.Fatalf("ETH clicked, then Backspace: still watched %v", a.set.Watch)
	}
}

// A click on a column's name sorts each section by it, high to low, then
// low to high, then back as dragged; sorted, the rows do not drag.
func TestWatchSorts(t *testing.T) {
	a := mixedApp()
	a.quotes["CME:NQ"] = market.Ticker{Symbol: "CME:NQ", Open: 100, Last: 200}
	tt := newTester(a, false)
	futures := func() []string {
		var out []string
		for _, r := range a.watchRows() {
			if r.sec.key == "futures" && r.sym != "" {
				out = append(out, r.sym)
			}
		}
		return out
	}
	for _, want := range [][]string{{"CME:NQ", "CME:MNQ"}, {"CME:MNQ", "CME:NQ"}, {"CME:NQ", "CME:MNQ"}} {
		click(t, tt, "按最新价排序")
		if got := futures(); !slices.Equal(got, want) {
			t.Fatalf("sorted %+v: %v, want %v", a.set.WatchSort, got, want)
		}
		before := slices.Clone(a.set.Watch)
		top := findBounds(t, tt, rowLabel(a, want[0]))
		bottom := findBounds(t, tt, rowLabel(a, want[1]))
		tt.Drag(testPoint(bottom.X+30, bottom.Y+bottom.H/2), testPoint(top.X+30, top.Y+1))
		tt.Frame()
		if same := slices.Equal(before, a.set.Watch); same != (a.set.WatchSort.Col != "") {
			t.Fatalf("after drag with sort %+v: %v became %v", a.set.WatchSort, before, a.set.Watch)
		}
	}
	if a.set.WatchSort.Col != "" {
		t.Fatalf("three clicks leave it sorted %+v", a.set.WatchSort)
	}
}

// Under the watchlist, the chart's market: what it is and where it trades,
// its price, how it comes; its button folds it to a line and opens it, its
// top edge drags it higher. Futures read late, with TradingView's D and
// the badge of the index they follow.
func TestWatchDetail(t *testing.T) {
	a := mixedApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	tt := newTester(a, false)
	shot(t, tt, "watch-detail")
	if !tt.HasText(a.describe(a.symbol)) || !tt.HasText("24 小时成交额") {
		t.Fatalf("no %q or turnover in the detail", a.describe(a.symbol))
	}
	if _, ok := tt.Find("D"); !ok {
		t.Fatal("no D on the late futures")
	}
	if _, ok := tt.Find("100"); !ok {
		t.Fatal("no Nasdaq 100 badge on NQ")
	}
	grip, _ := tt.Find("拖动调整商品详情的高度")
	gy := grip.Y + grip.H/2
	tt.Press(testPoint(grip.X+40, gy), 0)
	tt.MoveTo(testPoint(grip.X+40, gy-20))
	tt.Frame()
	tt.MoveTo(testPoint(grip.X+40, gy-40))
	tt.Frame()
	tt.Release(testPoint(grip.X+40, gy-40))
	tt.Frame()
	tt.Frame()
	if a.set.Chart.WatchDetailH != 212+40 || loadSettings(a.file).Chart.WatchDetailH != 212+40 {
		t.Fatalf("dragged 40 up: %v high, saved %v", a.set.Chart.WatchDetailH, loadSettings(a.file).Chart.WatchDetailH)
	}
	click(t, tt, "收起商品详情")
	if a.set.Chart.WatchDetail || loadSettings(a.file).Chart.WatchDetail || tt.HasText(a.describe(a.symbol)) {
		t.Fatal("not folded")
	}
	click(t, tt, "展开商品详情")
	if !a.set.Chart.WatchDetail || !tt.HasText(a.describe(a.symbol)) {
		t.Fatal("not opened again")
	}
}

// The watchlist's header picks its columns of numbers, from its menu or a
// right click, and its edges drag them wider; both are kept, turnover then
// sorting as the others do, until the menu puts them back.
func TestWatchColumnsPickedAndDragged(t *testing.T) {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	a.set.Chart.WatchW = 520
	tt := newTester(a, true)
	shown := func(tt *ui.Tester, name string) bool {
		_, ok := tt.Find("按" + name + "排序")
		return ok
	}
	for name, want := range map[string]bool{"最新价": true, "涨跌": true, "涨跌%": true, "成交额": false} {
		if shown(tt, name) != want {
			t.Fatalf("column %s shown = %v at first, want %v", name, !want, want)
		}
	}
	pick := func(tt *ui.Tester, item string) {
		t.Helper()
		click(t, tt, "自选列表的列")
		if err := tt.ChooseMenuItem(item); err != nil {
			t.Fatalf("%v in %v", err, tt.Menu())
		}
		tt.Frame()
		tt.Frame()
	}
	pick(tt, "成交额")
	if !shown(tt, "成交额") || !tt.HasText(formatVolume(2e9)) {
		t.Fatalf("turnover not shown: %v", tt.Texts())
	}
	pick(tt, "涨跌")
	if shown(tt, "涨跌") {
		t.Fatal("the move in price still shows, switched off")
	}
	if err := tt.RightClick("按最新价排序"); err != nil {
		t.Fatal(err)
	}
	if menu := tt.Menu(); !slices.Contains(menu, "成交额") || !slices.Contains(menu, "恢复默认的列和列宽") {
		t.Fatalf("a right click on the header gave %v", menu)
	}
	tt.CloseMenu()

	grip := findBounds(t, tt, "拖动调整「最新价」列宽")
	x, y := grip.X+grip.W/2, grip.Y+grip.H/2
	tt.Press(testPoint(x, y), 0)
	for i := 1; i <= 3; i++ {
		tt.MoveTo(testPoint(x-10*float32(i), y))
		tt.Frame()
	}
	tt.Release(testPoint(x-30, y))
	tt.Frame()
	tt.Frame()
	if w := findBounds(t, tt, "按最新价排序").W; math.Abs(float64(w-(priceColW+30))) > 0.5 {
		t.Fatalf("last price column %v wide after dragging its edge 30 left, want %v", w, priceColW+30)
	}

	b := testAppFrom(loadSettings(a.file))
	tb := newTester(b, true)
	if !shown(tb, "成交额") || shown(tb, "涨跌") || math.Abs(float64(findBounds(t, tb, "按最新价排序").W-(priceColW+30))) > 0.5 {
		t.Fatalf("columns not kept: %+v", b.set.WatchCols)
	}
	shot(t, tb, "watch-columns")
	click(t, tb, "按成交额排序")
	if rows := b.watchRows(); b.set.WatchSort.Col != "vol" || rows[1].sym != "BTCUSDT" {
		t.Fatalf("sorted by %q, first %q; want vol, BTCUSDT with the most turnover", b.set.WatchSort.Col, rows[1].sym)
	}
	pick(tb, "恢复默认的列和列宽")
	if b.set.WatchCols != nil || !shown(tb, "涨跌") || shown(tb, "成交额") {
		t.Fatalf("reset left %+v", b.set.WatchCols)
	}
}

// TestWatchlistLook: the market shown is a grey row, not the accent; the
// header leaves the name column unnamed, its bar naming the list; the
// columns' menu is on that bar, the 🔍 opening the symbol search beside it,
// no search box over the list.
func TestWatchlistLook(t *testing.T) {
	for _, dark := range []bool{false, true} {
		a := testApp()
		tt := newTester(a, dark)
		k := paletteFor(dark)
		r, ok := tt.Find(rowLabel(a, a.symbol))
		if !ok || r.H != quoteRowH {
			t.Fatalf("the row shown is at %+v", r)
		}
		tt.MoveTo(testPoint(10, 10)) // no hover on the row
		tt.Frame()
		if got := tt.Image().RGBAAt(int(r.X+r.W-30), int(r.Y+2)); !near8(got, k.sel, 6) {
			t.Errorf("dark %v: the row shown is %v, want %v", dark, got, k.sel)
		}
		if slices.Contains(tt.Texts(), "自选") {
			t.Errorf("dark %v: the header still names the column 自选", dark)
		}
		bar, _ := tt.Find("切换自选列表")
		cols, ok := tt.Find("自选列表的列")
		if !ok || cols.Y != bar.Y+(bar.H-cols.H)/2 {
			t.Errorf("dark %v: the columns' menu at %+v, the bar's list at %+v", dark, cols, bar)
		}
		// No search box over the list: a 🔍 beside the columns' menu.
		if s, ok := tt.Find("打开品种搜索"); !ok || s.Y != cols.Y || s.X+s.W > cols.X || tt.HasText(cmdKey+"K") {
			t.Errorf("dark %v: the 🔍 at %+v, the columns' menu at %+v", dark, s, cols)
		}
		shot(t, tt, "watchlist-look-"+map[bool]string{false: "light", true: "dark"}[dark])
	}
}

// A data source's market goes into a section of its own, as the others do:
// watching one puts a row under its venue's heading.
func TestWatchlistVenueSections(t *testing.T) {
	a := testApp()
	a.set.Watch = []string{"Oanda:XAUUSD", "Biquote:XAUUSD"}
	rows := a.watchRows()
	secs, syms := []string{}, []string{}
	for _, r := range rows {
		if r.sym == "" {
			secs = append(secs, r.sec.key+"="+r.sec.label)
			continue
		}
		syms = append(syms, r.sym)
	}
	if !slices.Equal(secs, []string{"oanda=Oanda", "bq=Biquote"}) {
		t.Fatalf("the headings are %v", secs)
	}
	if !slices.Equal(syms, []string{"Oanda:XAUUSD", "Biquote:XAUUSD"}) {
		t.Fatalf("the rows are %v", syms)
	}
}
