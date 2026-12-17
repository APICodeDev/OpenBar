package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"candle/market"
)

// perpApp is testApp with perpetuals to search and BTC's on the chart.
func perpApp() *application {
	a := testApp()
	a.perps = []market.Ticker{
		{Symbol: "BTCUSDT.P", Open: 79000, Last: 79950, QuoteVolume: 2e10},
		{Symbol: "ETHUSDT.P", Open: 2300, Last: 2320, QuoteVolume: 9e9},
		{Symbol: "1000PEPEUSDT.P", Open: 0.004, Last: 0.0041, QuoteVolume: 3e8},
		{Symbol: "NVDAUSDT.P", Open: 214, Last: 216, QuoteVolume: 5e7},
	}
	a.perpState = 2
	a.infos["NVDAUSDT.P"] = market.Symbol{Name: "NVDAUSDT.P", Base: "NVDA", Quote: "USDT", Tick: 0.01, Desc: "股票永续"}
	a.infos["BTCUSDT.P"] = market.Symbol{Name: "BTCUSDT.P", Base: "BTC", Quote: "USDT", Tick: 0.1}
	a.searchGen++
	return a
}

// A perpetual is its pair and 永续, from Binance's perpetuals feed, in a
// section of its own; the legend has its mark price and funding.
func TestPerpOnTheChart(t *testing.T) {
	a := perpApp()
	a.open("BTCUSDT.P", "1h")
	a.loading, a.bars, a.stream = false, fakeBars(600, 3_600_000), live
	if _, ok := a.feedOf("BTCUSDT.P").(market.Perp); !ok {
		t.Fatal("BTCUSDT.P not from the perpetuals feed")
	}
	if _, ok := a.barFeed("BTCUSDT.P").(market.Perp); !ok {
		t.Fatal("BTCUSDT.P's bars not from the perpetuals feed")
	}
	if base, quote := a.names("ETHUSDT.P"); base != "ETH" || quote != "USDT" || a.after("ETHUSDT.P") != "/USDT 永续" || a.after("NVDAUSDT.P") != "/USDT 股票永续" {
		t.Fatalf("names: %q %q %q %q", base, quote, a.after("ETHUSDT.P"), a.after("NVDAUSDT.P"))
	}
	if venue("BTCUSDT.P") != "币安永续" || sectionOf("BTCUSDT.P") != "perp" || !a.countsDown(3_600_000) {
		t.Fatal("venue, section or countdown")
	}
	a.funding, a.fundingOf = market.Funding{Mark: 79953.4, Rate: 0.00004967, Next: time.Now().Add(56*time.Minute + 49*time.Second).UnixMilli()}, "BTCUSDT.P"
	tt := newTester(a, true)
	for _, want := range []string{" 永续", "  ·  1小时  ·  币安永续", "标记 79953.4  ·  资金费率 +0.0050%  00:56:4"} {
		if !tt.HasText(want) {
			t.Fatalf("no %q in the legend", want)
		}
	}
	shot(t, tt, "perp")
	// A number left over is no coin: 100000X stays.
	for in, want := range map[string]string{"1000PEPE": "PEPE", "1MBABYDOGE": "BABYDOGE", "1000000MOG": "MOG", "10000SATS": "SATS", "1INCH": "1INCH", "BTC": "BTC", "1000": "1000", "100000X": "100000X"} {
		if got := iconCoin(in); got != want {
			t.Errorf("iconCoin(%s) = %s", in, got)
		}
	}
}

// The funding is asked for while the perpetual is on a chart, and goes to
// the charts its feed feeds only.
func TestFollowFunding(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"markPrice":"79953.4","lastFundingRate":"0.0001","nextFundingTime":1793260800000}`)
	}))
	defer srv.Close()
	a := testApp()
	got := make(chan func(), 4)
	a.post = func(f func()) { got <- f }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f := a.share
	go a.followFunding(ctx, f, market.Perp{HTTP: srv.Client(), Base: srv.URL}, "BTCUSDT.P")
	(<-got)()
	if a.fundingOf != "BTCUSDT.P" || a.funding.Rate != 0.0001 || a.funding.Mark != 79953.4 {
		t.Fatalf("funding %+v of %s", a.funding, a.fundingOf)
	}
	a.open("ETHUSDT", "1h") // another market
	a.fundingOf = ""
	go a.followFunding(ctx, f, market.Perp{HTTP: srv.Client(), Base: srv.URL}, "BTCUSDT.P")
	(<-got)()
	if a.fundingOf != "" {
		t.Fatal("an old chart's funding taken")
	}
}

// Perpetuals are found as their pairs are, after them; 1000PEPE as pepe.
func TestSearchFindsPerps(t *testing.T) {
	a := perpApp()
	ids := func(ts []market.Ticker) (s []string) {
		for _, x := range ts {
			s = append(s, x.Symbol)
		}
		return s
	}
	a.all = append(a.all, market.Ticker{Symbol: "PEPECOINUSDT", Open: 1, Last: 1, QuoteVolume: 1e9},
		market.Ticker{Symbol: "1000PEPEXUSDT", Open: 1, Last: 1, QuoteVolume: 1e9})
	a.searchGen++
	for q, want := range map[string][]string{
		"btc":      {"BTCUSDT", "BTCUSDT.P"},
		"pepe":     {"PEPEUSDT", "PEPEFDUSD", "1000PEPEUSDT.P", "PEPECOINUSDT"}, // the perpetual as pepe's own
		"nvda":     {"US:NVDA", "NVDAUSDT.P"},                                   // the stock before Binance's perpetual on it
		"1000pepe": {"1000PEPEUSDT.P", "1000PEPEXUSDT"},                         // the perpetual's own coin as it reads
	} {
		if got := ids(a.findings(q, 10)); !slices.Equal(got[:min(len(got), len(want))], want) {
			t.Errorf("%s: %v, want %v first", q, got, want)
		}
	}
	got := byFeed([]string{"BTCUSDT.P", "BTCUSDT", "US:AAPL", "ETHUSDT.P"})
	if len(got) != 3 || !slices.Equal(got[1], []string{"BTCUSDT.P", "ETHUSDT.P"}) {
		t.Fatalf("by feed: %v", got)
	}
}

// The symbol search shows each section's first few, the section of the
// best match first; a category picked shows it whole; Enter opens the best
// of what shows.
func TestSearchGroups(t *testing.T) {
	a := perpApp()
	var many []market.Ticker
	for i := range 6 {
		many = append(many, market.Ticker{Symbol: fmt.Sprintf("BTC%cUSDT", 'A'+i), Open: 1, Last: 1, QuoteVolume: float64(1e6 - i)})
	}
	a.all = append(a.all, many...)
	a.us.list = market.WithPopular([]market.Instrument{{ID: "US:BTC", Code: "BTC", Ticker: "BTC", Name: "Grayscale Bitcoin Mini Trust", Tick: 0.01}})
	for i := range 6 {
		code := fmt.Sprintf("BTC%c", 'A'+i)
		a.us.list = append(a.us.list, market.Instrument{ID: "US:" + code, Code: code, Ticker: code, Tick: 0.01})
	}
	a.searchGen++
	tt := newTester(a, true)
	a.openSymSearch("btc")
	tt.Frame()
	tt.Frame()
	var keys []string
	for _, g := range a.foundFor("btc").groups {
		keys = append(keys, g.sec.key)
	}
	if !slices.Equal(keys, []string{"crypto", "perp", "us"}) {
		t.Fatalf("sections %v", keys)
	}
	if !symbolRowShown(t, a, tt, "BTCAUSDT") || symbolRowShown(t, a, tt, "BTCFUSDT") {
		t.Fatal("not the coins' first four alone")
	}
	shot(t, tt, "search-groups")
	click(t, tt, "加密货币")
	if !symbolRowShown(t, a, tt, "BTCFUSDT") || symbolRowShown(t, a, tt, "BTCUSDT.P") {
		t.Fatal("the coins not whole, or not alone")
	}
	shot(t, tt, "search-whole")
	click(t, tt, "永续合约")
	if a.firstFinding() != "BTCUSDT.P" {
		t.Fatalf("Enter in the perpetuals opens %s", a.firstFinding())
	}
	a.set.SearchKind = "" // every category again
	a.setSearchQuery("nvda")
	a.publishUI()
	tt.Frame()
	tt.Frame()
	if g := a.foundFor("nvda").groups; g[0].sec.key != "us" || g[1].sec.key != "perp" {
		t.Fatalf("nvda: %v first", g[0].sec.key)
	}
	a.perpState = 3
	a.publishUI()
	tt.Frame()
	if !tt.HasText("币安永续没连上（国内要开代理）") {
		t.Fatal("no word that the perpetuals did not come")
	}
	if a.firstFinding() != "US:NVDA" {
		t.Fatalf("Enter on nvda opens %s", a.firstFinding())
	}
}

// A section added since the order was kept goes after the one it follows at
// first: the perpetuals after the coins, forex after futures, A shares after
// US stocks, Hong Kong's, Korea's, Japan's, India's, Brazil's and the UK's
// after them.
func TestSectionOrderTakesNewSections(t *testing.T) {
	a := testApp()
	for _, c := range []struct{ kept, want []string }{
		{nil, []string{"crypto", "perp", "futures", "fx", "us", "cn", "hk", "kr", "jp", "in", "br", "uk"}},
		{[]string{"us", "crypto", "futures"}, []string{"us", "cn", "hk", "kr", "jp", "in", "br", "uk", "crypto", "perp", "futures", "fx"}},
		{[]string{"futures", "us"}, []string{"crypto", "perp", "futures", "fx", "us", "cn", "hk", "kr", "jp", "in", "br", "uk"}},
		{[]string{"perp", "us", "crypto", "futures"}, []string{"perp", "us", "cn", "hk", "kr", "jp", "in", "br", "uk", "crypto", "futures", "fx"}},
		{[]string{"futures", "perp", "hk", "us", "crypto"}, []string{"futures", "fx", "perp", "hk", "kr", "jp", "in", "br", "uk", "us", "cn", "crypto"}},
	} {
		a.set.Sections = c.kept
		var got []string
		for _, s := range a.sectionOrder() {
			got = append(got, s.key)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("kept %v: %v, want %v", c.kept, got, c.want)
		}
	}
}

// Pairs of the coin itself come first, in whatever money, the busiest in
// dollars first: BTCIDR's rupiah count through USDTIDR's price, not as so
// many rupiah; money with no price counts nothing.
func TestSearchRanksPairsInDollars(t *testing.T) {
	pairs := []market.Ticker{
		{Symbol: "BTCJPY", Last: 1.2e7, QuoteVolume: 1e12},
		{Symbol: "BTCIDR", Last: 1.3e9, QuoteVolume: 1e12}, // 62.5M dollars
		{Symbol: "BTCUSDC", Last: 79900, QuoteVolume: 2e9},
		{Symbol: "BTCUSDT", Last: 79950, QuoteVolume: 9e9},
		{Symbol: "ETHBTC", Last: 0.029, QuoteVolume: 3000}, // 240M dollars, not BTC's own
		{Symbol: "USDTIDR", Last: 16000, QuoteVolume: 1e10},
		{Symbol: "BTCDOMUSDT.P", Last: 5584, QuoteVolume: 1e7},
	}
	var got []string
	for _, h := range searchAll("btc", pairs, nil, nil, nil, 10) {
		got = append(got, h.Symbol)
	}
	if want := []string{"BTCUSDT", "BTCUSDC", "BTCIDR", "BTCJPY", "BTCDOMUSDT.P", "ETHBTC"}; !slices.Equal(got, want) {
		t.Fatalf("btc: %v, want %v", got, want)
	}
	if b, q := splitPair("BTCFDUSD"); b != "BTC" || q != "FDUSD" {
		t.Fatalf("BTCFDUSD is %s in %s", b, q)
	}
	if b, q := splitPair("ETHBTC"); b != "ETH" || q != "BTC" {
		t.Fatalf("ETHBTC is %s in %s", b, q)
	}
}

// A perpetual's detail shows its four figures whole at the height it
// starts at; dragged lower, the last row is a scroll away.
func TestPerpDetailFits(t *testing.T) {
	a := perpApp()
	a.open("BTCUSDT.P", "1h")
	a.loading, a.bars, a.stream = false, fakeBars(600, 3_600_000), live
	a.funding, a.fundingOf = market.Funding{Mark: 79953.4, Rate: 0.00004967, Next: time.Now().Add(time.Hour).UnixMilli()}, "BTCUSDT.P"
	a.quotes["BTCUSDT.P"] = market.Ticker{Symbol: "BTCUSDT.P", Open: 79000, Last: 79950, QuoteVolume: 2e10}
	tt := newTester(a, false)
	whole := func() (ui.Rect, bool) {
		r, ok := tt.Find("24 小时成交额")
		return r, ok && r.H > 13 && r.Y+r.H <= 820
	}
	if r, ok := whole(); !ok {
		t.Fatalf("the turnover's row is cut at the height the detail starts at: %+v", r)
	}
	grip := findBounds(t, tt, "拖动调整商品详情的高度")
	x, y := grip.X+40, grip.Y+grip.H/2
	to := y + float32(a.set.Chart.WatchDetailH) - (detailMinH + 30)
	tt.Press(testPoint(x, y), 0)
	tt.MoveTo(testPoint(x, to))
	tt.Release(testPoint(x, to))
	tt.Frame()
	if r, ok := whole(); ok {
		t.Fatalf("the turnover's row fits %v high: %+v", detailMinH+30, r)
	}
	g, _ := tt.Find("标记价格")
	tt.Scroll(testPoint(g.X, g.Y), 0, 200)
	tt.Frame()
	if r, ok := whole(); !ok {
		t.Fatalf("the turnover's row cannot be scrolled to: %+v", r)
	}
}

// Each chart keeps its own funding. With several perpetuals open, the answer
// for one must not replace another's: that made a legend show a funding for a
// moment and then lose it as a later chart's answer overwrote the shared slot.
func TestFundingIsPerCell(t *testing.T) {
	a := testApp()
	a.setLayout("2h")
	first, second := a.cells[0], a.cells[1]
	posts := make(chan func(), 4)
	a.post = func(fn func()) { posts <- fn }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"markPrice":"79953.4","lastFundingRate":"0.0001","nextFundingTime":1793260800000}`)
	}))
	defer srv.Close()
	perp := market.Perp{HTTP: srv.Client(), Base: srv.URL}
	// Two charts, two markets, each with its own feed.
	a.on(first, func() { a.open("BTCUSDT.P", "1h") })
	a.on(second, func() { a.open("ETHUSDT.P", "1h") })
	f1, f2 := first.share, second.share
	go a.followFunding(ctx, f1, perp, "BTCUSDT.P")
	(<-posts)() // BTC's funding, posted onto f1's only chart
	go a.followFunding(ctx, f2, perp, "ETHUSDT.P")
	(<-posts)() // ETH's funding, must not overwrite BTC's chart

	a.on(first, func() {
		if a.fundingOf != "BTCUSDT.P" || a.funding.Rate != 0.0001 {
			t.Fatalf("first chart lost its funding: %q %+v", a.fundingOf, a.funding)
		}
	})
	a.on(second, func() {
		if a.fundingOf != "ETHUSDT.P" || a.funding.Rate != 0.0001 {
			t.Fatalf("second chart: %q %+v", a.fundingOf, a.funding)
		}
	})
}

// The application embeds the active chart's *cell: a field of its own named
// as one of the cell's hides that chart's, and every chart then shares the
// application's one, as funding did.
func TestApplicationShadowsNoCellField(t *testing.T) {
	cellType := reflect.TypeFor[cell]()
	appType := reflect.TypeFor[application]()
	for i := range appType.NumField() {
		f := appType.Field(i)
		if f.Anonymous {
			continue
		}
		if _, ok := cellType.FieldByName(f.Name); ok {
			t.Errorf("application.%s hides cell.%s", f.Name, f.Name)
		}
	}
}
