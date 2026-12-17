package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

var mktUS = []market.Stock{
	{ID: "US:AAPL", Code: "AAPL", Name: "Apple Inc.", Logo: "apple", Sector: "Electronic Technology", Last: 250, Change: -1.18, Cap: 3.7e12, Amount: 5e10, Turnover: 0.8, PE: 33, PB: 50, YTD: 12},
	{ID: "US:NVDA", Code: "NVDA", Name: "NVIDIA Corporation", Logo: "nvidia", Sector: "Electronic Technology", Last: 180, Change: 2.4, Cap: 4.4e12, Amount: 3e10, Turnover: 1.2, PE: 45, PB: 40, YTD: 30},
	{ID: "US:MSFT", Code: "MSFT", Name: "Microsoft Corporation", Logo: "microsoft", Sector: "Electronic Technology", Last: 420, Change: 0.6, Cap: 3.1e12, Amount: 2e10, Turnover: 0.5, PE: 31, PB: 11, YTD: 8},
	{ID: "US:JPM", Code: "JPM", Name: "JPMorgan Chase & Co.", Sector: "Finance", Last: 300, Change: -0.44, Cap: 8e11, Amount: 5e9, Turnover: 0.6, PE: 13, PB: 2.2, YTD: 15},
	{ID: "US:XOM", Code: "XOM", Name: "Exxon Mobil Corporation", Sector: "Energy Minerals", Last: 110, Change: 3.6, Cap: 4.8e11, Amount: 4e9, Turnover: 0.9, PE: 14, PB: 1.9, YTD: 5},
	{ID: "US:LCID", Code: "LCID", Name: "Lucid", Sector: "", Last: 2.5, Change: -4.2, Cap: 7e9, Amount: 9e8, Turnover: 12, PE: -2, PB: 1.1, YTD: -40},
}

// marketMapApp is testApp whose boards come from mktUS and two coins, the
// fetches answered at once while the map is open.
func marketMapApp(t *testing.T) (*application, *[]string) {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	var asked []string
	a.allFetch = func(context.Context) ([]market.Ticker, error) {
		return []market.Ticker{
			{Symbol: "BTCUSDT", Open: 80000, Last: 81600, QuoteVolume: 2e9},
			{Symbol: "USDCUSDT", Open: 1, Last: 1, QuoteVolume: 5e9},
			{Symbol: "ETHUSDT", Open: 3000, Last: 2940, QuoteVolume: 1e9},
		}, nil
	}
	a.mkt.fetch = func(ctx context.Context, board string) ([]market.Stock, error) {
		asked = append(asked, board)
		if board == "crypto" {
			return a.fetchBoard(ctx, board)
		}
		return slices.Clone(mktUS), nil
	}
	a.spawn = func(fn func()) {
		if a.mkt.Open {
			fn()
		}
	}
	t.Cleanup(a.stopMarketMap)
	return a, &asked
}

// mktPoint is where the stock id is drawn, or its sector's name, in the
// window.
func mktPoint(t *testing.T, tt *ui.Tester, a *application, id, sector string) (float32, float32) {
	t.Helper()
	box, ok := tt.Find("热力图区域")
	if !ok {
		t.Fatalf("no map in %v", tt.Texts())
	}
	for _, g := range a.mkt.groups {
		if sector != "" && g.name == sector && g.head > 0 {
			return box.X + g.r.X + g.r.W/2, box.Y + g.r.Y + g.head/2
		}
	}
	for _, tl := range a.mkt.tiles {
		if sector == "" && a.mkt.shown[tl.i].ID == id {
			return box.X + tl.r.X + tl.r.W/2, box.Y + tl.r.Y + tl.r.H/2
		}
	}
	t.Fatalf("%s%s is not on the map", id, sector)
	return 0, 0
}

func TestMarketMap(t *testing.T) {
	a, asked := marketMapApp(t)
	tt := newTester(a, true)
	click(t, tt, "工具")
	click(t, tt, "市场热力图")
	if !a.mkt.Open || !a.modalOpen() || len(a.mkt.Rows) != len(mktUS) {
		t.Fatalf("Tools → 市场热力图: open %v, %d stocks", a.mkt.Open, len(a.mkt.Rows))
	}
	for _, want := range []string{"美股", "A股", "港股", "加密货币", "按市值", "按成交额", "热力图", "列表", "6 只", "涨跌：上涨", "市盈率：亏损", "换手率：10% 以上"} {
		if !tt.HasText(want) {
			t.Errorf("missing %q in %v", want, tt.Texts())
		}
	}
	shot(t, tt, "market-map-dark")

	// A sector's name shows it alone, until 全部板块.
	x, y := mktPoint(t, tt, a, "", "Electronic Technology")
	tt.ClickAt(testPoint(x, y))
	tt.Frame()
	if a.mkt.Sector != "Electronic Technology" || len(a.mktShown()) != 3 {
		t.Fatalf("clicking 电子科技 shows %q, %d stocks", a.mkt.Sector, len(a.mktShown()))
	}
	click(t, tt, "← 全部板块（当前：电子科技）")
	if a.mkt.Sector != "" {
		t.Fatalf("全部板块 left %q", a.mkt.Sector)
	}

	// The filters narrow the map, and are kept.
	click(t, tt, "涨跌：上涨")
	for _, s := range a.mktShown() {
		if s.Change <= 0 {
			t.Errorf("上涨 kept %s at %v%%", s.ID, s.Change)
		}
	}
	click(t, tt, "涨跌：不限")
	click(t, tt, "市盈率：亏损")
	if got := a.mktShown(); len(got) != 1 || got[0].ID != "US:LCID" {
		t.Errorf("亏损 shows %+v, want LCID", got)
	}
	if loadSettings(a.file).Market.PE != "loss" {
		t.Errorf("saved %+v, want the loss filter", loadSettings(a.file).Market)
	}
	click(t, tt, "市盈率：不限")

	// The table sorts by a column, and a row opens its stock.
	click(t, tt, "列表")
	if !a.set.Market.List || !tt.HasText("NVDA") || !tt.HasText("电子科技") {
		t.Fatalf("list view %v: %v", a.set.Market.List, tt.Texts())
	}
	shot(t, tt, "market-map-list")
	click(t, tt, "涨跌")
	if got := a.mktShown(); got[0].ID != "US:XOM" || got[len(got)-1].ID != "US:LCID" {
		t.Errorf("by 涨跌 %v … %v, want XOM first, LCID last", got[0].ID, got[len(got)-1].ID)
	}
	click(t, tt, "涨跌 ▼")
	if got := a.mktShown(); got[0].ID != "US:LCID" {
		t.Errorf("涨跌 again starts at %v, want LCID", got[0].ID)
	}
	if !tt.HasText("Exxon Mobil Corporation") {
		t.Errorf("a US stock's name is not by its ticker: %v", tt.Texts())
	}
	click(t, tt, "XOM")
	if a.mkt.Open || a.symbol != "US:XOM" {
		t.Fatalf("a row: open %v, chart on %q, want US:XOM", a.mkt.Open, a.symbol)
	}

	// On the map, a stock's tile opens it.
	click(t, tt, "工具")
	click(t, tt, "市场热力图")
	click(t, tt, "热力图")
	x, y = mktPoint(t, tt, a, "US:NVDA", "")
	tt.ClickAt(testPoint(x, y))
	tt.Frame()
	if a.mkt.Open || a.symbol != "US:NVDA" {
		t.Fatalf("NVDA's tile: open %v, chart on %q", a.mkt.Open, a.symbol)
	}

	// Coins have no ratios: those choices go. TradingView not answering,
	// they are Binance's by turnover, the stablecoins left off.
	click(t, tt, "工具")
	click(t, tt, "市场热力图")
	click(t, tt, "加密货币")
	if (*asked)[len(*asked)-1] != "crypto" {
		t.Fatalf("asked %v", *asked)
	}
	a.setMarketPrefs(func(p *mktPrefs) { p.SortCol, p.SortAsc = "pe", false }) // a stock's column, sorting coins by turnover
	if got := a.mktShown(); len(got) != 2 || got[0].ID != "BTCUSDT" || got[1].ID != "ETHUSDT" {
		t.Errorf("coins %+v, want BTC and ETH by turnover", got)
	}
	for _, gone := range []string{"市盈率：亏损", "换手率：不限"} {
		if tt.HasText(gone) {
			t.Errorf("coins still offer %q", gone)
		}
	}
	shot(t, tt, "market-map-crypto")
}

func TestMarketMapEnglish(t *testing.T) {
	lang.Set("en")
	t.Cleanup(func() { lang.Set("") })
	a, _ := marketMapApp(t)
	tt := newTester(a, false)
	a.openMarketMap()
	tt.Frame()
	tt.Frame()
	check := func(view string) {
		for _, s := range tt.Texts() {
			if han(s) {
				t.Errorf("%s: %q", view, s)
			}
		}
	}
	check("map")
	shot(t, tt, "market-map-en-light")
	a.setMarketPrefs(func(p *mktPrefs) { p.List = true })
	tt.Frame()
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), "|"), "Electronic Technology") {
		t.Errorf("no sector in %v", tt.Texts())
	}
	check("list")
}

// Eastmoney shuts out who asks too much: a board asked for again within
// the minute is not, and one it does not answer shows as it last came.
func TestMarketMapKeepsLastData(t *testing.T) {
	a, asked := marketMapApp(t)
	tt := newTester(a, true)
	click(t, tt, "工具")
	click(t, tt, "市场热力图")
	click(t, tt, "A股")
	click(t, tt, "美股")
	if want := []string{"", "cn"}; !slices.Equal(*asked, want) {
		t.Errorf("asked %q, want the US board once", *asked)
	}
	fetch := a.mkt.fetch
	a.mkt.fetch = func(context.Context, string) ([]market.Stock, error) { return nil, market.ErrEastmoneyResting }
	click(t, tt, "刷新")
	if len(a.mkt.Rows) != len(mktUS) || !tt.HasText("没刷新上，显示的是") {
		t.Errorf("unanswered: %d stocks, %v", len(a.mkt.Rows), tt.Texts())
	}
	a.mkt.fetch = fetch
	click(t, tt, "刷新")
	if tt.HasText("没刷新上") || !tt.HasText("6 只") {
		t.Errorf("answered again: %v", tt.Texts())
	}
}

// The tiles take TradingView's seven colors, the move rounded to a whole
// percent; red and green change places where up is red.
func TestMarketMapColors(t *testing.T) {
	k := themePalette(true)
	for _, c := range []struct {
		change float64
		want   string
	}{{-5, "#f23645"}, {-1.86, "#b22833"}, {-1.18, "#801922"}, {-0.44, "#303030"}, {0.49, "#303030"}, {1.06, "#1a3326"}, {2.84, "#089950"}, {5, "#089950"}} {
		if got := mktColor(c.change, k); got != mygostyle.Hex(c.want) {
			t.Errorf("%v%%: %+v, want %s", c.change, got, c.want)
		}
	}
	k.up, k.down = k.down, k.up
	if got := mktColor(3, k); got != mygostyle.Hex("#f23645") {
		t.Errorf("up 3%% where up is red: %+v", got)
	}
}

// When TradingView does not answer, a board comes from Eastmoney.
func TestMarketMapFallsBackToEastmoney(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"data":{"total":1,"diff":[{"f3":1,"f12":"AAPL","f13":105,"f14":"苹果","f20":3e12,"f100":"信息技术"}]}}`)
	}))
	defer srv.Close()
	a := testApp()
	a.east = market.Eastmoney{HTTP: srv.Client(), Push: srv.URL}
	got, err := a.fetchBoard(context.Background(), "")
	if err != nil || len(got) != 1 || got[0].ID != "US:AAPL" {
		t.Fatalf("%+v %v, want Eastmoney's AAPL", got, err)
	}
}

// A logo that comes after the map is drawn shows without the pointer
// moving: here a magenta disc, kept on disk, on Apple's tile.
func TestMarketMapLogoArrives(t *testing.T) {
	a, _ := marketMapApp(t)
	a.icons.dir = t.TempDir()
	writeFile(filepath.Join(a.icons.dir, "tv-logos", "apple.svg"), []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="56" height="56"><rect width="56" height="56" fill="#ff00ff"/></svg>`))
	a.mkt.snaps = map[string]mktSnap{"": {At: time.Now(), Rows: slices.Clone(mktUS)}} // shown without asking
	var later []func()
	a.spawn = func(fn func()) { later = append(later, fn) } // the logo comes after the map is drawn
	a.post = func(fn func()) { fn() }                       // and publishes nothing: the map repaints itself
	tt := newTester(a, true)
	a.openMarketMap()
	tt.Frame()
	a.setMarketPrefs(func(p *mktPrefs) { p.Board = "cn" }) // the map is built again, as each board, load and filter builds it
	tt.Frame()
	a.setMarketPrefs(func(p *mktPrefs) { p.Board = "" })
	tt.Frame()
	tt.Frame()
	if len(later) == 0 {
		t.Fatal("the logo was not asked for")
	}
	for _, fn := range later {
		fn()
	}
	tt.Frame()
	tt.Frame()
	x, y := mktPoint(t, tt, a, "US:AAPL", "")
	box, _ := tt.Find("热力图区域")
	tile := a.mkt.tiles[slices.IndexFunc(a.mkt.tiles, func(tl mktTile) bool { return a.mkt.shown[tl.i].ID == "US:AAPL" })]
	img := tt.Image()
	sx := float32(img.Bounds().Dx()) / 1320
	found := false
	for py := box.Y + tile.r.Y; py < y && !found; py++ {
		c := img.RGBAAt(int(x*sx), int(py*sx))
		found = c.R > 200 && c.G < 60 && c.B > 200
	}
	if !found {
		t.Errorf("Apple's logo is not on its tile")
	}
}
