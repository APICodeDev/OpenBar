package main

// The market map: a board's largest stocks as TradingView's stock heatmap
// has them, by sector, each as large as its market cap or turnover and
// colored by today's move; or the same stocks as a table to sort. Its
// filters narrow both.

import (
	"cmp"
	"context"
	"encoding/json"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// mktPrefs are the map's choices as last made, kept in the settings. ""
// is each one's first choice.
type mktPrefs struct {
	Board   string `json:",omitempty"` // a mktBoards key
	Size    string `json:",omitempty"` // "" market cap, "amount" turnover
	List    bool   `json:",omitempty"` // the table rather than the map
	Move    string `json:",omitempty"` // mktFilters' keys, by group
	PE      string `json:",omitempty"`
	Turn    string `json:",omitempty"`
	SortCol string `json:",omitempty"` // a mktCols key, "" the market cap
	SortAsc bool   `json:",omitempty"`
}

type mktState struct {
	Open    bool
	Rows    []market.Stock
	Board   string // whose Rows are
	Loading bool
	Err     string
	At      time.Time // when Rows came
	Sector  string    // the one sector shown, "" all
	gen     int
	stop    func()
	timer   *time.Timer
	// at is the pointer on the map, tiles where its stocks were last
	// drawn, for the click.
	at     ui.Point
	over   bool
	tiles  []mktTile
	groups []mktGroup
	shown  []market.Stock
	snaps  map[string]mktSnap                                              // by board
	fetch  func(ctx context.Context, board string) ([]market.Stock, error) // nil for the real feeds; the tests'
}

// mktSnap is a board as it last came. It is kept on disk too, so that the
// map shows at once, and while Eastmoney, which shuts out who asks it too
// much, does not answer.
type mktSnap struct {
	At   time.Time
	Rows []market.Stock
}

// mktEvery is how often the board shown is asked for again: five requests
// of Eastmoney's, as many a minute as the quotes of 250 A shares watched.
const mktEvery = time.Minute

type mktBoard struct {
	key, label string
	n          int // the largest asked for
}

var mktBoards = []mktBoard{{"", "美股", 500}, {"cn", "A股", 500}, {"hk", "港股", 300}, {"crypto", "加密货币", 150}}

type mktChoice struct {
	key, label string
	keeps      func(market.Stock) bool
}

// mktFilters are the filters' groups: what each narrows to, by its key in
// mktPrefs. A crypto board has only the move.
var mktFilters = []struct {
	name   string
	stocks bool // only for stocks, which have the ratios
	pick   func(*mktPrefs) *string
	opts   []mktChoice
}{
	{"涨跌", false, func(p *mktPrefs) *string { return &p.Move }, []mktChoice{
		{"", "不限", nil},
		{"up", "上涨", func(s market.Stock) bool { return s.Change > 0 }},
		{"down", "下跌", func(s market.Stock) bool { return s.Change < 0 }},
		{"up3", "涨超 3%", func(s market.Stock) bool { return s.Change >= 3 }},
		{"down3", "跌超 3%", func(s market.Stock) bool { return s.Change <= -3 }},
	}},
	{"市盈率", true, func(p *mktPrefs) *string { return &p.PE }, []mktChoice{
		{"", "不限", nil},
		{"lt15", "15 以下", func(s market.Stock) bool { return s.PE > 0 && s.PE < 15 }},
		{"15-30", "15–30", func(s market.Stock) bool { return s.PE >= 15 && s.PE <= 30 }},
		{"gt30", "30 以上", func(s market.Stock) bool { return s.PE > 30 }},
		{"loss", "亏损", func(s market.Stock) bool { return s.PE < 0 }},
	}},
	{"换手率", true, func(p *mktPrefs) *string { return &p.Turn }, []mktChoice{
		{"", "不限", nil},
		{"gt3", "3% 以上", func(s market.Stock) bool { return s.Turnover >= 3 }},
		{"gt10", "10% 以上", func(s market.Stock) bool { return s.Turnover >= 10 }},
	}},
}

type mktCol struct {
	key, label string // key "" the market cap, the first sort
	w          float32
	stocks     bool // only for stocks
	val        func(market.Stock) float64
	text       func(market.Stock) string
}

// mktCols are the table's columns after the name and the sector.
var mktCols = []mktCol{
	{"last", "最新价", 84, false, func(s market.Stock) float64 { return s.Last }, func(s market.Stock) string { return stockPrice(s) }},
	{"change", "涨跌", 76, false, func(s market.Stock) float64 { return s.Change }, func(s market.Stock) string { return signedPct(s.Change) }},
	{"", "市值", 92, true, func(s market.Stock) float64 { return s.Cap }, func(s market.Stock) string { return formatMoney(s.Cap) }},
	{"amount", "成交额", 92, false, func(s market.Stock) float64 { return s.Amount }, func(s market.Stock) string { return formatMoney(s.Amount) }},
	{"turn", "换手率", 72, true, func(s market.Stock) float64 { return s.Turnover }, func(s market.Stock) string { return strconv.FormatFloat(s.Turnover, 'f', 2, 64) + "%" }},
	{"pe", "市盈率", 72, true, func(s market.Stock) float64 { return s.PE }, func(s market.Stock) string { return ratio(s.PE) }},
	{"pb", "市净率", 64, true, func(s market.Stock) float64 { return s.PB }, func(s market.Stock) string { return ratio(s.PB) }},
	{"ytd", "年初至今", 80, true, func(s market.Stock) float64 { return s.YTD }, func(s market.Stock) string { return signedPct(s.YTD) }},
}

func signedPct(v float64) string {
	s := strconv.FormatFloat(v, 'f', 2, 64) + "%"
	if v > 0 {
		s = "+" + s
	}
	return s
}

func ratio(v float64) string {
	if v == 0 {
		return "—"
	}
	return strconv.FormatFloat(v, 'f', 1, 64)
}

// formatMoney is a market cap or turnover: 1.25万亿 or 1.25T.
func formatMoney(v float64) string {
	if lang.English() {
		for _, u := range []struct {
			n float64
			s string
		}{{1e12, "T"}, {1e9, "B"}, {1e6, "M"}} {
			if v >= u.n {
				return strconv.FormatFloat(v/u.n, 'f', 2, 64) + u.s
			}
		}
		return strconv.FormatFloat(v, 'f', 0, 64)
	}
	for _, u := range []struct {
		n float64
		s string
	}{{1e12, "万亿"}, {1e8, "亿"}, {1e4, "万"}} {
		if v >= u.n {
			return strconv.FormatFloat(v/u.n, 'f', 2, 64) + u.s
		}
	}
	return strconv.FormatFloat(v, 'f', 0, 64)
}

func (p mktPrefs) crypto() bool { return p.Board == "crypto" }

// weight is how large a stock is drawn.
func (p mktPrefs) weight(s market.Stock) float64 {
	if p.Size == "amount" || p.crypto() {
		return s.Amount
	}
	return s.Cap
}

func (p mktPrefs) keeps(s market.Stock) bool {
	for _, f := range mktFilters {
		if f.stocks && p.crypto() {
			continue
		}
		key := *f.pick(&p)
		for _, o := range f.opts {
			if o.key == key && o.keeps != nil && !o.keeps(s) {
				return false
			}
		}
	}
	return true
}

// mktShown are the stocks the filters and the sector leave, in the table's
// order.
func (a *application) mktShown() []market.Stock {
	p := a.set.Market
	var out []market.Stock
	for _, s := range a.mkt.Rows {
		if p.keeps(s) && (a.mkt.Sector == "" || s.Sector == a.mkt.Sector) {
			out = append(out, s)
		}
	}
	i := max(0, slices.IndexFunc(mktCols, func(c mktCol) bool { return c.key == p.SortCol }))
	if mktCols[i].stocks && p.crypto() { // a coin has no market cap or ratios: its turnover instead
		i = slices.IndexFunc(mktCols, func(c mktCol) bool { return c.key == "amount" })
	}
	// A ratio Eastmoney has none for is 0, and sorts last.
	val, missing := mktCols[i].val, p.SortCol == "pe" || p.SortCol == "pb"
	slices.SortStableFunc(out, func(x, y market.Stock) int {
		vx, vy := val(x), val(y)
		if missing && (vx == 0) != (vy == 0) {
			if vx == 0 {
				return 1
			}
			return -1
		}
		if p.SortAsc {
			return cmp.Compare(vx, vy)
		}
		return cmp.Compare(vy, vx)
	})
	return out
}

func (a *application) openMarketMap() {
	defer a.publishUI()
	a.setPopup(&a.toolsMenu, false)
	a.mkt.Open = true
	a.runMarketMap(false)
}

func (a *application) closeMarketMap() {
	defer a.publishUI()
	a.mkt.Open = false
	a.stopMarketMap()
}

func (a *application) stopMarketMap() {
	a.mkt.gen++
	if a.mkt.stop != nil {
		a.mkt.stop()
		a.mkt.stop = nil
	}
	if a.mkt.timer != nil {
		a.mkt.timer.Stop()
		a.mkt.timer = nil
	}
}

// runMarketMap shows the board picked as it last came, and asks for it when
// that is mktEvery old or force says to, then mktEvery after each answer
// while the map is open.
func (a *application) runMarketMap(force bool) {
	a.stopMarketMap()
	gen, board := a.mkt.gen, a.set.Market.Board
	file := a.marketCacheFile("market-map-" + cmp.Or(board, "us") + ".json")
	if a.mkt.snaps == nil {
		a.mkt.snaps = map[string]mktSnap{}
	}
	snap, ok := a.mkt.snaps[board]
	if !ok {
		if data, err := os.ReadFile(file); err == nil && json.Unmarshal(data, &snap) == nil {
			a.mkt.snaps[board] = snap
		}
	}
	if a.mkt.Board != board {
		a.mkt.Board, a.mkt.Sector, a.mkt.Err = board, "", ""
	}
	a.mkt.Rows, a.mkt.At = snap.Rows, snap.At
	after := func(d time.Duration) {
		a.mkt.timer = time.AfterFunc(d, func() {
			a.post(func() {
				if a.mkt.gen == gen && a.mkt.Open {
					a.runMarketMap(true)
				}
			})
		})
	}
	if age := time.Since(snap.At); !force && age < mktEvery {
		after(mktEvery - age)
		return
	}
	a.mkt.Loading = true
	ctx, stop := context.WithTimeout(context.Background(), 30*time.Second)
	a.mkt.stop = stop
	fetch := a.mkt.fetch
	if fetch == nil {
		fetch = a.fetchBoard
	}
	a.spawn(func() {
		rows, err := fetch(ctx, board)
		a.post(func() {
			if a.mkt.gen != gen {
				return
			}
			defer a.publishUI()
			a.mkt.Loading = false
			if err != nil {
				a.mkt.Err = shorten(errText(err), 80)
			} else {
				snap := mktSnap{At: time.Now(), Rows: rows}
				a.mkt.snaps[board] = snap
				a.mkt.Rows, a.mkt.At, a.mkt.Err = snap.Rows, snap.At, ""
				if data, err := json.Marshal(snap); err == nil && file != "" {
					writeFile(file, data)
				}
			}
			after(mktEvery)
		})
	})
}

func (a *application) fetchBoard(ctx context.Context, board string) ([]market.Stock, error) {
	i := max(0, slices.IndexFunc(mktBoards, func(b mktBoard) bool { return b.key == board }))
	if board == "crypto" {
		all, err := a.allFetch(ctx)
		if err != nil {
			return nil, err
		}
		return cryptoStocks(all, mktBoards[i].n), nil
	}
	b := market.BoardUS
	if board != "" {
		b = market.Board(board)
	}
	return a.east.Snapshot(ctx, b, mktBoards[i].n)
}

// cryptoStocks are the n Binance coins most traded against USDT, the
// stablecoins left out: they do not move.
func cryptoStocks(all []market.Ticker, n int) []market.Stock {
	var out []market.Stock
	for _, t := range all {
		base, ok := strings.CutSuffix(t.Symbol, "USDT")
		if !ok || base == "" || strings.Contains(base, "USD") || base == "DAI" || base == "EUR" || t.QuoteVolume <= 0 {
			continue
		}
		out = append(out, market.Stock{ID: t.Symbol, Code: base, Name: base, Last: t.Last, Change: t.Change() * 100, Amount: t.QuoteVolume})
	}
	slices.SortFunc(out, func(x, y market.Stock) int { return cmp.Compare(y.Amount, x.Amount) })
	return out[:min(n, len(out))]
}

// mktColor is a tile's color: grey unmoved, as deep as up or down as the
// move nears 3%.
func mktColor(change float64, k palette) (fill, ink mygostyle.Color) {
	grey := k.muted.Mix(k.bg, 0.55)
	t := float32(min(math.Abs(change)/3, 1))
	switch {
	case change > 0:
		fill = grey.Mix(k.up, 0.25+0.75*t)
	case change < 0:
		fill = grey.Mix(k.down, 0.25+0.75*t)
	default:
		fill = grey
	}
	return fill, mygostyle.RGB(255, 255, 255)
}

// sectorName is a sector as shown: GICS's eleven have English, Shenwan's
// industries are shown as Eastmoney names them.
func sectorName(s string) string {
	if s == "" {
		return lang.T("其他")
	}
	return lang.T(s)
}

// tileName is what a tile says: a US stock or a coin its ticker, a Chinese
// or Hong Kong one its name, the code meaning nothing to most.
func (p mktPrefs) tileName(s market.Stock) string {
	if p.Board == "" || p.crypto() {
		return s.Code
	}
	return s.Name
}

func (a *application) drawMarketMap(p *ui.Painter, r ui.Rect, k palette) {
	m := &a.mkt
	prefs := a.set.Market
	m.shown = a.mktShown()
	m.groups, m.tiles = layoutMarketMap(m.shown, prefs.weight, ui.Rect{W: r.W, H: r.H})
	hover := -1
	for _, g := range m.groups {
		if g.head > 0 {
			p.Clip(ui.Rect{X: r.X + g.r.X, Y: r.Y + g.r.Y, W: g.r.W, H: g.head}, 0, func() {
				p.RichText(r.X+g.r.X+4, r.Y+g.r.Y+2, 0, span(sectorName(g.name)+" ›", 11.5, k.text, 600))
			})
		}
	}
	for _, t := range m.tiles {
		s := m.shown[t.i]
		tr := ui.Rect{X: r.X + t.r.X + 0.5, Y: r.Y + t.r.Y + 0.5, W: t.r.W - 1, H: t.r.H - 1}
		if tr.W <= 0 || tr.H <= 0 {
			continue
		}
		fill, ink := mktColor(s.Change, k)
		p.Fill(tr, fill, 0)
		if m.over && t.r.Contains(m.at) {
			hover = t.i
			p.Border(tr, k.text, 1.5, 0)
		}
		if tr.W < 30 || tr.H < 22 {
			continue
		}
		name, pct := prefs.tileName(s), signedPct(s.Change)
		// The text is as large as the tile's height lets it, then as its
		// width does, measured: a Chinese name is twice as wide as its
		// characters count. Too small to read, the tile goes unnamed. Sizes
		// are whole: span keeps a style for each, and a few hundred tiles
		// of fractional ones would wear its cache out every frame.
		showPct := tr.H >= 34
		widest := func(size float64) (nameSp, pctSp ui.Span, w float32) {
			nameSp, pctSp = span(name, float32(size), ink, 600), span(pct, float32(math.Round(size*0.86)), ink, 400)
			w, _ = paintTextSize(p, 0, nameSp)
			if pw, _ := paintTextSize(p, 0, pctSp); showPct {
				w = max(w, pw)
			}
			return nameSp, pctSp, w
		}
		size := math.Round(min(float64(tr.H)/3.2, 30))
		nameSp, pctSp, w := widest(size)
		if room := tr.W - 6; w > room {
			size = math.Floor(size * float64(room/w))
			nameSp, pctSp, _ = widest(size)
		}
		if size < 9 {
			continue
		}
		nameW, nameH := paintTextSize(p, 0, nameSp)
		pctW, pctH := paintTextSize(p, 0, pctSp)
		if !showPct {
			pctH = 0
		}
		p.Clip(tr, 0, func() {
			top := tr.Y + (tr.H-nameH-pctH)/2
			p.RichText(tr.X+(tr.W-nameW)/2, top, 0, nameSp)
			if pctH > 0 {
				p.RichText(tr.X+(tr.W-pctW)/2, top+nameH, 0, pctSp)
			}
		})
	}
	if hover >= 0 {
		a.drawMarketTip(p, r, k, m.shown[hover])
	}
}

// drawMarketTip is the stock under the pointer told in full, beside it.
func (a *application) drawMarketTip(p *ui.Painter, r ui.Rect, k palette, s market.Stock) {
	lines := [][]ui.Span{{span(s.Name+"  "+s.Code, 12.5, k.text, 600)}}
	add := func(label, v string) {
		lines = append(lines, []ui.Span{span(lang.T(label)+"  ", 11.5, k.muted, 400), span(v, 11.5, k.text, 500)})
	}
	if s.Sector != "" {
		add("板块", sectorName(s.Sector))
	}
	add("涨跌", signedPct(s.Change))
	add("最新价", stockPrice(s))
	if s.Cap > 0 {
		add("市值", formatMoney(s.Cap))
	}
	add("成交额", formatMoney(s.Amount))
	if s.PE != 0 {
		add("市盈率", ratio(s.PE))
	}
	var w, h float32
	for _, l := range lines {
		lw, lh := float32(0), float32(0)
		for _, sp := range l {
			sw, sh := paintTextSize(p, 0, sp)
			lw, lh = lw+sw, max(lh, sh)
		}
		w, h = max(w, lw), h+lh+2
	}
	at := a.mkt.at
	box := ui.Rect{X: r.X + at.X + 14, Y: r.Y + at.Y + 14, W: w + 20, H: h + 14}
	if box.X+box.W > r.X+r.W {
		box.X = r.X + at.X - 14 - box.W
	}
	if box.Y+box.H > r.Y+r.H {
		box.Y = r.Y + at.Y - 14 - box.H
	}
	p.Fill(box, k.bg, 6)
	p.Border(box, k.line, 1, 6)
	y := box.Y + 7
	for _, l := range lines {
		x, lh := box.X+10, float32(0)
		for _, sp := range l {
			sw, sh := p.RichText(x, y, 0, sp)
			x, lh = x+sw, max(lh, sh)
		}
		y += lh + 2
	}
}

// clickMarketMap opens the stock under the pointer, or shows its sector
// alone when the pointer is on the sector's name.
func (a *application) clickMarketMap() {
	m := &a.mkt
	for _, g := range m.groups {
		if g.head > 0 && (ui.Rect{X: g.r.X, Y: g.r.Y, W: g.r.W, H: g.head}).Contains(m.at) {
			m.Sector = g.name
			a.publishUI()
			return
		}
	}
	for _, t := range m.tiles {
		if t.r.Contains(m.at) {
			id := m.shown[t.i].ID
			a.closeMarketMap()
			a.openSynced(id, a.interval)
			return
		}
	}
}

func (a *application) setMarketPrefs(change func(*mktPrefs)) {
	defer a.publishUI()
	was := a.set.Market.Board
	change(&a.set.Market)
	a.save()
	if a.set.Market.Board != was {
		a.runMarketMap(false)
	}
}

func (a *application) marketMapDialog(t *ui.Theme, k palette) {
	c := ui.Current()
	if !a.mkt.Open {
		return
	}
	size := c.Size()
	dialogBase(&a.mkt.Open, func(backdrop, panel ui.Element) {
		backdrop.Style(mygostyle.Background(mygostyle.RGBA(0, 0, 0, 0.45)))
		panel.Style(mygostyle.Width(func() float32 { return min(1240, size.Get().Width-48) })).Style(mygostyle.Height(func() float32 { return min(820, size.Get().Height-48) })).Style(mygostyle.Radius(10), mygostyle.Background(k.bg), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line), mygostyle.Shadow(mygostyle.BoxShadow{Y: 12, Blur: 40, Color: mygostyle.RGBA(0, 0, 0, 0.35)})).Label(lang.T("市场热力图"))
		ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill)).Children(func() {
			dialogHeader(t, k, "市场热力图", "关闭市场热力图", a.closeMarketMap)
			type state struct {
				prefs   mktPrefs
				sector  string
				loading bool
				err     string
				at      time.Time
				rows    int
				board   string
			}
			st := modelValue(a, func() state {
				return state{a.set.Market, a.mkt.Sector, a.mkt.Loading, a.mkt.Err, a.mkt.At, len(a.mkt.Rows), a.mkt.Board}
			})
			ui.DynamicOn(st.Get, func(state) {
				a.marketMapControls(t, k)
				if a.set.Market.List {
					a.marketTable(t, k)
					return
				}
				box := ui.Box().Key("mkt-map").Style(mygostyle.Grow(1), mygostyle.MinHeight(0), mygostyle.Margin(0, 16, 16, 16), mygostyle.Cursor(mygostyle.CursorPointer)).Label(lang.T("热力图区域"))
				box.OnHover(func(in bool) { a.mkt.over = in; box.Repaint() }).
					OnPointerMove(func(x, y float32) { a.mkt.at = ui.Point{X: x, Y: y}; box.Repaint() }).
					OnClick(a.clickMarketMap).
					Draw(func(p *ui.Painter, r ui.Rect) { a.drawMarketMap(p, r, k) })
				if msg := a.marketMapEmpty(); msg != "" {
					box.Children(func() {
						ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center)).Children(func() {
							ui.Text(msg).Style(mygostyle.FontSize(13), mygostyle.TextColor(t.TextMuted))
						})
					})
				}
			})
		})
	}, a.closeMarketMap)
}

// marketMapEmpty says why nothing shows, "" when something does.
func (a *application) marketMapEmpty() string {
	switch {
	case len(a.mkt.Rows) == 0 && a.mkt.Loading:
		return lang.T("正在加载…")
	case len(a.mkt.Rows) == 0 && a.mkt.Err != "":
		return lang.F("没加载上：%s", a.mkt.Err)
	case len(a.mktShown()) == 0:
		return lang.T("当前筛选条件下没有匹配的品种")
	}
	return ""
}

// mktPill is one choice of a row of them; label names it for the tests and
// screen readers where its text alone repeats another row's.
func mktPill(t *ui.Theme, k palette, key, text, label string, chosen bool, do func()) {
	b := ui.ButtonBase().Key(key).Style(mygostyle.Height(26), mygostyle.Padding(0, 9), mygostyle.Align(mygostyle.Center), mygostyle.Radius(6), mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.BorderWidth(1)).Label(label)
	ink := t.TextMuted
	if chosen {
		b.Style(mygostyle.Background(k.chosen), mygostyle.BorderColor(k.accent.Alpha(0.6)))
		ink = k.accent
	} else {
		b.Style(mygostyle.Background(k.field), mygostyle.BorderColor(k.line))
		b.Group().Style(mygostyle.Hover(mygostyle.Background(k.hover)))
	}
	b.Children(func() {
		fixedText(ui.Span{Text: text, Style: mygostyle.Of(mygostyle.FontSize(12), mygostyle.FontWeight(600), mygostyle.TextColor(ink))})
	}).OnClick(func() {
		if !chosen {
			do()
		}
	})
}

func mktGap(w float32) { ui.Box().Style(mygostyle.Width(w), mygostyle.NoShrink(true)) }

func (a *application) marketMapControls(t *ui.Theme, k palette) {
	p := a.set.Market
	row := func(key string, fn func()) {
		ui.Row().Key(key).Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Padding(0, 24, 10, 24), mygostyle.Gap(6), mygostyle.Align(mygostyle.Center)).Children(fn)
	}
	row("mkt-controls", func() {
		for _, b := range mktBoards {
			mktPill(t, k, "mkt-board-"+b.key, lang.T(b.label), lang.T(b.label), p.Board == b.key, func() {
				a.setMarketPrefs(func(p *mktPrefs) { p.Board = b.key })
			})
		}
		mktGap(12)
		if !p.crypto() {
			for _, z := range []struct{ key, label string }{{"", "按市值"}, {"amount", "按成交额"}} {
				mktPill(t, k, "mkt-size-"+z.key, lang.T(z.label), lang.T(z.label), p.Size == z.key, func() {
					a.setMarketPrefs(func(p *mktPrefs) { p.Size = z.key })
				})
			}
			mktGap(12)
		}
		for _, v := range []struct {
			label string
			list  bool
		}{{"热力图", false}, {"列表", true}} {
			mktPill(t, k, "mkt-view-"+v.label, lang.T(v.label), lang.T(v.label), p.List == v.list, func() {
				a.setMarketPrefs(func(p *mktPrefs) { p.List = v.list })
			})
		}
		status := ""
		switch {
		case a.mkt.Loading && len(a.mkt.Rows) == 0:
		case a.mkt.Err != "" && len(a.mkt.Rows) > 0:
			status = lang.F("没刷新上，显示的是 %s 的数据，稍后自动再试", a.mkt.At.Format("01-02 15:04"))
		case !a.mkt.At.IsZero():
			status = lang.F("%d 只 · %s 更新", len(a.mktShown()), a.mkt.At.Format("15:04:05"))
		}
		ui.Text(status).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.Grow(1), mygostyle.TextAlign(mygostyle.End), mygostyle.SingleLine(true), mygostyle.MinWidth(0))
		ui.Button(lang.T("刷新")).Key("mkt-refresh").OnClick(func() {
			defer a.publishUI()
			a.runMarketMap(true)
		})
	})
	row("mkt-filters", func() {
		for _, f := range mktFilters {
			if f.stocks && p.crypto() {
				continue
			}
			ui.Text(lang.T(f.name)).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
			for _, o := range f.opts {
				label := lang.F("%s：%s", lang.T(f.name), lang.T(o.label))
				mktPill(t, k, "mkt-"+f.name+"-"+o.key, lang.T(o.label), label, *f.pick(&p) == o.key, func() {
					a.setMarketPrefs(func(p *mktPrefs) { *f.pick(p) = o.key })
				})
			}
			mktGap(10)
		}
		if a.mkt.Sector != "" {
			ui.Button(lang.F("← 全部板块（当前：%s）", sectorName(a.mkt.Sector))).Key("mkt-all-sectors").OnClick(func() {
				defer a.publishUI()
				a.mkt.Sector = ""
			})
		}
	})
}

func (a *application) marketTable(t *ui.Theme, k palette) {
	p := a.set.Market
	cell := func(text string, w float32, ink mygostyle.Color, weight int) {
		ui.Text(text).Style(mygostyle.FontSize(12.5), mygostyle.FontWeight(mygostyle.Weight(weight)), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(ink), mygostyle.Width(w), mygostyle.NoShrink(true), mygostyle.TextAlign(mygostyle.End), mygostyle.SingleLine(true))
	}
	ui.Row().Key("mkt-header").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(32), mygostyle.NoShrink(true), mygostyle.Padding(0, 24), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), mygostyle.BorderColor(k.line), mygostyle.BorderWidth(1, 0, 1, 0)).Children(func() {
		ui.Text(lang.T("名称")).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.Grow(1), mygostyle.MinWidth(120), mygostyle.SingleLine(true))
		if !p.crypto() {
			ui.Text(lang.T("板块")).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.Width(120), mygostyle.NoShrink(true), mygostyle.SingleLine(true))
		}
		for _, col := range mktCols {
			if col.stocks && p.crypto() {
				continue
			}
			label, active := lang.T(col.label), p.SortCol == col.key
			text := label
			if active {
				text += map[bool]string{true: " ▲", false: " ▼"}[p.SortAsc]
			}
			ink := t.TextMuted
			if active {
				ink = t.Text
			}
			ui.Row().Key("mkt-sort-"+col.label).Style(mygostyle.Width(col.w), mygostyle.NoShrink(true), mygostyle.Height(mygostyle.Fill), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.End), mygostyle.Cursor(mygostyle.CursorPointer)).Label(label).Children(func() {
				ui.Text(text).Style(mygostyle.FontSize(11.5), mygostyle.FontWeight(mygostyle.Weight(map[bool]int{true: 600, false: 500}[active])), mygostyle.TextColor(ink), mygostyle.SingleLine(true))
			}).OnClick(func() {
				a.setMarketPrefs(func(p *mktPrefs) {
					if p.SortCol == col.key {
						p.SortAsc = !p.SortAsc
					} else {
						p.SortCol, p.SortAsc = col.key, false
					}
				})
			})
		}
	})
	shown := a.mktShown()
	ui.ScrollView().Key("mkt-rows").Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(0)).Children(func() {
		if msg := a.marketMapEmpty(); msg != "" {
			ui.Text(msg).Style(mygostyle.FontSize(13), mygostyle.TextColor(t.TextMuted), mygostyle.Padding(48, 24))
			return
		}
		for _, s := range shown {
			// A ticker has the company's name beside it, which Eastmoney has
			// in Chinese only; a name its code.
			name, aside := p.tileName(s), s.Code
			if name == s.Code {
				aside = map[bool]string{true: "", false: s.Name}[lang.English() || s.Name == s.Code]
			}
			row := ui.Row().Key("mkt-row-"+s.ID).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(34), mygostyle.Padding(0, 24), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), mygostyle.Cursor(mygostyle.CursorPointer)).Label(name)
			row.Group().Style(mygostyle.Hover(mygostyle.Background(k.hover)))
			row.Children(func() {
				ui.Row().Style(mygostyle.Grow(1), mygostyle.MinWidth(120), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
					ui.Text(name).Style(mygostyle.FontSize(12.5), mygostyle.FontWeight(600), mygostyle.SingleLine(true), mygostyle.NoShrink(true))
					ui.Text(aside).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true), mygostyle.MinWidth(0))
				})
				if !p.crypto() {
					ui.Text(sectorName(s.Sector)).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.Width(120), mygostyle.NoShrink(true), mygostyle.SingleLine(true))
				}
				for _, col := range mktCols {
					if col.stocks && p.crypto() {
						continue
					}
					ink, weight := t.Text, 400
					if col.key == "change" || col.key == "ytd" {
						if v := col.val(s); v > 0 {
							ink, weight = k.upInk, 600
						} else if v < 0 {
							ink, weight = k.downInk, 600
						}
					}
					cell(col.text(s), col.w, ink, weight)
				}
			}).OnClick(func() {
				id := s.ID
				a.closeMarketMap()
				a.openSynced(id, a.interval)
			})
		}
	})
}

// stockPrice is a stock's price as its exchange ticks it, a coin's as its
// size needs.
func stockPrice(s market.Stock) string {
	switch {
	case strings.HasPrefix(s.ID, "HKEX:"):
		return strconv.FormatFloat(s.Last, 'f', 3, 64)
	case strings.Contains(s.ID, ":"):
		return strconv.FormatFloat(s.Last, 'f', 2, 64)
	}
	return formatPrice(s.Last, -1)
}
