package main

import (
	"cmp"
	"slices"
	"strings"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

type searchFilter struct{ query, kind, exchange string }

// filter is what the search for q shows: the category and exchange picked
// last, kept in the settings as TradingView keeps them.
func (a *application) filter(q string) searchFilter {
	return searchFilter{q, a.set.SearchKind, a.set.SearchExchange}
}

// oandaSections are OANDA's own, as the search parts them: its pairs, the
// CFDs that track an index, and the rest of its CFDs and metals.
var oandaSections = []watchSection{
	{"oanda_forex", "Oanda 外汇"},
	{"oanda_index", "Oanda 指数"},
	{"oanda_commodity", "Oanda 商品"},
}

// bqSectionsOf is biquote's kinds as the sections the search files them in.
func bqSectionsOf(kinds map[string]string) map[string]string {
	out := make(map[string]string, len(kinds))
	for id, kind := range kinds {
		if sec := bqKindSection(kind); sec != "" {
			out[id] = sec
		}
	}
	return out
}

// bqSections are biquote's own kinds, as the venue names them, in the order
// the filters show them.
var bqSections = []watchSection{
	{"bq_forex", "Biquote 外汇"},
	{"bq_stock", "Biquote 股票"},
	{"bq_crypto", "Biquote 加密"},
	{"bq_commodity", "Biquote 商品"},
	{"bq_index", "Biquote 指数"},
}

// bqKindSection is the section biquote's kind goes in, "" for a kind we do
// not know.
func bqKindSection(kind string) string {
	switch kind {
	case "Forex":
		return "bq_forex"
	case "Stock":
		return "bq_stock"
	case "Crypto":
		return "bq_crypto"
	case "Commodity":
		return "bq_commodity"
	case "Index":
		return "bq_index"
	}
	return ""
}

// sectionLabel is the name a section shows under, a data source's own kind
// among them and one of ours where the search parts one out.
func sectionLabel(key string) string {
	switch key {
	case "oanda":
		return "Oanda"
	case "bq":
		return "Biquote"
	}
	for _, list := range [][]watchSection{sections, oandaSections, bqSections} {
		if i := slices.IndexFunc(list, func(s watchSection) bool { return s.key == key }); i >= 0 {
			return list[i].label
		}
	}
	return key
}

var searchVenues = []struct {
	option
	kinds string
}{
	{option{"Binance", "Binance"}, "crypto perp"},
	{option{"Bybit", "Bybit"}, "crypto perp"},
	{option{"MEXC", "MEXC"}, "crypto perp"},
	{option{"Bitget", "Bitget"}, "crypto perp"},
	{option{"Hyperliquid", "Hyperliquid"}, "perp"},
	{option{"Bitstamp", "Bitstamp"}, "crypto perp"},
	{option{"CME", "CME"}, "futures"},
	{option{"SHFE", "上期所"}, "futures"},
	{option{"DCE", "大商所"}, "futures"},
	{option{"CZCE", "郑商所"}, "futures"},
	{option{"CFFEX", "中金所"}, "futures"},
	{option{"GFEX", "广期所"}, "futures"},
	{option{"INE", "上期能源"}, "futures"},
	{option{"US", "美股"}, "us"},
	{option{"CBOE", "Cboe"}, "us"},
	{option{"SSE", "上交所"}, "cn"},
	{option{"SZSE", "深交所"}, "cn"},
	{option{"HKEX", "港交所"}, "hk"},
	{option{"KRX", "韩国交易所"}, "kr"},
	{option{"TSE", "东京证券交易所"}, "jp"},
	{option{"NSE", "印度国家证券交易所"}, "in"},
	{option{"BMFBOVESPA", "B3"}, "br"},
	{option{"Oanda", "Oanda"}, "oanda"},
	{option{"Biquote", "Biquote"}, "bq"},
}

func symbolExchange(sym string) string {
	if market.IsOanda(sym) {
		return "Oanda"
	}
	if market.IsBiquote(sym) {
		return "Biquote"
	}
	if ex, ok := market.ExchangeOf(sym); ok {
		return ex.Name
	}
	ex, _, _ := strings.Cut(sym, ":")
	return ex
}

func browseHits(pairs []market.Ticker, watch []string, extra ...[]market.Instrument) []market.Ticker {
	byID := make(map[string]market.Ticker, len(pairs))
	for _, pair := range pairs {
		byID[pair.Symbol] = pair
	}
	seen := make(map[string]bool, len(pairs)+len(watch))
	var hits []market.Ticker
	add := func(h market.Ticker) {
		if !seen[h.Symbol] {
			seen[h.Symbol] = true
			hits = append(hits, h)
		}
	}
	for _, sym := range watch {
		h := byID[sym]
		h.Symbol = sym
		add(h)
	}
	for _, in := range localMarkets {
		add(market.Ticker{Symbol: in.ID})
	}
	for _, list := range extra {
		for _, in := range list {
			add(market.Ticker{Symbol: in.ID})
		}
	}
	for _, in := range market.PopularOnly() {
		add(market.Ticker{Symbol: in.ID})
	}
	usd := dollars(pairs)
	slices.SortStableFunc(pairs, func(a, b market.Ticker) int { return cmp.Compare(usd(b), usd(a)) })
	for _, pair := range pairs {
		add(pair)
	}
	return hits
}

func (a *application) searchGroups(f searchFilter) []hitGroup {
	groups := a.foundFor(f.query).groups
	if f.kind == "" && f.exchange == "" {
		return groups
	}
	var filtered []hitGroup
	for _, g := range groups {
		if f.kind != "" && g.sec.key != f.kind {
			continue
		}
		if f.exchange != "" {
			var hits []market.Ticker
			for _, h := range g.hits {
				if symbolExchange(h.Symbol) == f.exchange {
					hits = append(hits, h)
				}
			}
			g.hits = hits
		}
		if len(g.hits) > 0 {
			filtered = append(filtered, g)
		}
	}
	return filtered
}

// symbolFilters is the symbol search's categories, as TradingView's: grey
// pills, the one picked dark. Picking one keeps the type the same weight, so
// none of them moves.
func (a *application) symbolFilters(t *ui.Theme, k palette, field ui.Element) {
	ui.Row().Key("market-filters").Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Wrap(true), mygostyle.Padding(2, 28, 12, 28), mygostyle.Gap(6)).Children(func() {
		category := func(key, label string) {
			on := a.set.SearchKind == key
			b := ui.ButtonBase().Key("category-"+key).Style(mygostyle.Height(34), mygostyle.Padding(0, 15, 0, 15), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(17), mygostyle.Cursor(mygostyle.CursorPointer)).
				Label(lang.T(label)).AccessSelected(on)
			bg, ink := k.sel, t.Text
			switch {
			case on:
				bg, ink = t.Text, k.bg
			default:
				b.Style(mygostyle.Hover(mygostyle.Background(k.line)))
			}

			b.Style(mygostyle.Background(bg)).Children(func() {
				ui.Text(lang.T(label)).Style(mygostyle.FontSize(14), mygostyle.TextColor(ink), mygostyle.SingleLine(true))
			})
			b.OnClick(func() {
				if a.set.SearchKind != key {
					a.set.SearchKind, a.set.SearchExchange = key, ""
					a.save()
				}
				field.Focus()
			})
		}
		category("", "全部")
		for _, sec := range sections {
			category(sec.key, sec.label)
		}
	})
}

// exchangeMenu is the symbol search's 交易所 ⌄ beside the field: the exchanges
// of the category picked, in a menu, the one picked showing on the button.
// Nothing when the category has one exchange or none.
func (a *application) exchangeMenu(t *ui.Theme, k palette, field ui.Element) {
	c := ui.Current()
	var venues []option
	for _, ex := range searchVenues {
		if a.set.SearchKind == "" || slices.Contains(strings.Fields(ex.kinds), a.set.SearchKind) {
			venues = append(venues, ex.option)
		}
	}
	if len(venues) < 2 {
		a.exMenu = false
		return
	}
	shown := lang.T("全部")
	for _, v := range venues {
		if v.key == a.set.SearchExchange {
			shown = lang.T(v.label)
		}
	}
	b := ui.ButtonBase().Key("exchange-menu").Style(mygostyle.Height(34), mygostyle.Padding(0, 12, 0, 14), mygostyle.NoShrink(true), mygostyle.Radius(17), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line), mygostyle.Cursor(mygostyle.CursorPointer)).Label(lang.T("选择交易所"))
	b.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
	open := ui.NewSignal(false)
	ui.Watch(open.Get, func(value, _ bool) { a.exMenu = value })
	b.Style(mygostyle.Background(func() mygostyle.Color {
		if open.Get() {
			return k.hover
		}
		return mygostyle.Transparent
	}))
	b.Children(func() {
		ui.Row().Style(mygostyle.Height(mygostyle.Fill), mygostyle.Gap(6), mygostyle.Align(mygostyle.Center)).Children(func() {
			ui.Text(lang.T("交易所")).Style(mygostyle.FontSize(14), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
			ui.Text(shown).Style(mygostyle.FontSize(14), mygostyle.TextColor(t.Text), mygostyle.SingleLine(true))
			ui.Icon(chevronIcon).Style(mygostyle.Width(10), mygostyle.Height(10), mygostyle.NoShrink(true), mygostyle.TextColor(t.TextMuted), mygostyle.Rotate(90))
		})
	})
	b.OnClick(func() {
		open.Set(!open.Peek())
	})
	// The menu scrolls in what the window has below the button: above it,
	// in the dialog's top, it would not fit.
	room := func() float32 {
		under := b.Bounds()
		return max(c.Size().Get().Height-under.Y-under.H-16, 160)
	}
	ui.Popover(b, open, func(panel ui.Element) {
		ui.ScrollView().Key("exchange-list").Style(mygostyle.Width(200), mygostyle.MaxHeight(room)).Children(func() {
			item := func(key, label string) {
				on := a.set.SearchExchange == key
				// Not the bare name, which the rows show too.
				name := lang.T(label)
				if key != "" {
					name = lang.F("交易所：%s", lang.T(label))
				}
				r := ui.ButtonBase().Key("exchange-"+key).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(32), mygostyle.Padding(0, 10, 0, 10), mygostyle.Radius(6), mygostyle.Cursor(mygostyle.CursorPointer)).
					Label(name).AccessSelected(on)
				r.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
				r.Children(func() {
					ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
						ui.Text(lang.T(label)).Style(mygostyle.FontSize(13), mygostyle.TextColor(t.Text), mygostyle.SingleLine(true), mygostyle.Grow(1), mygostyle.MinWidth(0))
						if on {
							ui.Icon(checkIcon).Style(mygostyle.Width(14), mygostyle.Height(14), mygostyle.NoShrink(true), mygostyle.TextColor(k.accent))
						}
					})
				})
				r.OnClick(func() {
					if !on {
						a.set.SearchExchange = key
						a.save()
					}
					open.Set(false)
					field.Focus()
				})
			}
			ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(4)).Children(func() {
				item("", "全部交易所")
				for _, v := range venues {
					item(v.key, v.label)
				}
			})
		})
	})
}

// A row of the symbol search's, as TradingView's: roomy, the logo large.
const (
	pickRowH  = 80
	pickIconW = 48
)

// pickRow is one market the symbol search found: its logo, its code, what it
// is and of what kind, the exchange, and the button watching it. A click on
// the row opens the market on the chart.
func (a *application) pickRow(t *ui.Theme, k palette, sym string) {
	base, quote := a.names(sym)
	tag, label := exchangeTag(sym), base+a.after(sym)
	if tag != "" {
		label += "  " + tag
	}
	listed := market.IsListed(sym)
	in, _ := market.InstrumentOf(sym)
	row := ui.Row().Key("row-"+sym).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(pickRowH), mygostyle.NoShrink(true), mygostyle.Padding(0, 22, 0, 28), mygostyle.Gap(16), mygostyle.Align(mygostyle.Center), mygostyle.Cursor(mygostyle.CursorPointer)).Label(label)
	selected := ui.NewMemo(func() bool { return a.qb.selected.Get() == sym })
	row.AccessSelected(selected).Style(mygostyle.Dynamic(func() mygostyle.Attr {
		if selected.Get() {
			return mygostyle.Background(k.sel)
		}
		if sym == a.symbol || a.symSearchCompare && a.hasCompare(sym) {
			return mygostyle.Background(k.hover)
		}
		return mygostyle.Hover(mygostyle.Background(k.hover))
	}))
	ui.Watch(selected.Get, func(on, _ bool) {
		if on && a.searchReveal {
			row.ScrollIntoView(ui.ScrollIntoViewOptions{})
			a.searchReveal = false
		}
	})
	row.Children(func() {
		a.symIcon(sym, pickIconW)
		ui.Column().Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Gap(4)).Children(func() {
			ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(4), mygostyle.Align(mygostyle.Start)).Children(func() {
				name := []ui.Span{{Text: base, Style: mygostyle.Of(mygostyle.FontSize(17), mygostyle.FontWeight(500), mygostyle.TextColor(k.text))}}
				if !listed && quote != "" {
					name = append(name, ui.Span{Text: suffix(quote), Style: mygostyle.Of(mygostyle.FontSize(15), mygostyle.TextColor(t.TextMuted))})
				}
				ui.Spans(name).Style(mygostyle.Shrink(1), mygostyle.MinWidth(0), mygostyle.SingleLine(true))
				if in.Delay > 0 { // TradingView's D, high beside the name
					ui.Text("D").Style(mygostyle.FontSize(10), mygostyle.FontWeight(700), mygostyle.TextColor(k.amber), mygostyle.NoShrink(true), mygostyle.SingleLine(true))
				}
			})
			ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
				if listed {
					if d := strings.TrimSpace(a.after(sym)); d != "" {
						ui.Text(d).Style(mygostyle.FontSize(14), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true), mygostyle.Shrink(1), mygostyle.MinWidth(0))
					}
				}
				ui.Text(a.kindTag(sym)).Style(mygostyle.FontSize(11), mygostyle.FontWeight(500), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true), mygostyle.NoShrink(true), mygostyle.Padding(1, 6), mygostyle.Radius(4), mygostyle.Background(k.line.Alpha(0.6)))
			})
		})
		ui.Text(venueName(sym)).Style(mygostyle.FontSize(14), mygostyle.TextColor(t.Text), mygostyle.SingleLine(true), mygostyle.NoShrink(true))
		a.watchToggle(t, k, sym).OnClick(func() {
			if a.watched(sym) {
				a.unwatch(sym)
			} else {
				a.watch(sym)
			}
		})
	})
	row.OnClick(func() { a.choose(sym) })
}

// kindTag is what sym is, for its row in the symbol search: 现货, 永续,
// 期货, 指数, 外汇 or 股票.
func (a *application) kindTag(sym string) string {
	in, _ := market.InstrumentOf(sym)
	switch {
	case market.IsPerp(sym):
		return a.perpKind(sym)
	case in.Index:
		return lang.T("指数")
	case in.Future:
		return lang.T("期货")
	case in.FX:
		return lang.T("外汇")
	case market.IsListed(sym):
		return lang.T("股票")
	}
	return lang.T("现货")
}

// venueName is where sym trades, by the name the exchange filter gives it.
func venueName(sym string) string {
	ex := symbolExchange(sym)
	for _, v := range searchVenues {
		if v.key == ex {
			return lang.T(v.label)
		}
	}
	if in, ok := market.InstrumentOf(sym); ok && in.Venue != "" {
		return lang.T(in.Venue)
	}
	return ex
}

// symbolSearch is the search over the charts, as TradingView's: opened by
// a click on the market's name in the top bar, by ⌘K, or by typing a letter
// or a digit with nothing else taking the keys, the watchlist shown or not.
// A market picked shows on the chart and the search closes, the watchlist
// left as it is; the button on its row watches it or takes it off. It edits
// the watchlist's query, which it empties as it closes.
func (a *application) symbolSearch(t *ui.Theme, k palette) {
	c := ui.Current()
	if !a.symSearch {
		if a.symShown { // closed by Escape or a click beside it
			a.symShown, a.exMenu = false, false
			a.symSearchCompare, a.symTab = false, -1
			a.pendTab = nil // a tab left unpicked is not made
			a.clearSearch()
		}
		return
	}
	first := !a.symShown
	a.symShown = true
	compare := a.symSearchCompare
	size := c.Size()
	dialogBase(&a.symSearch, func(backdrop, panel ui.Element) {
		backdrop.Style(mygostyle.Background(mygostyle.RGBA(0, 0, 0, 0.45)))
		panelLabel, closeLabel := lang.T("搜索品种"), lang.T("关闭搜索")
		if compare {
			panelLabel, closeLabel = lang.T("对比品种"), lang.T("关闭对比")
		}
		ring, shade := mygostyle.RGBA(0, 0, 0, 0.06), mygostyle.RGBA(0, 0, 0, 0.2)
		if t.Dark {
			ring, shade = mygostyle.RGBA(255, 255, 255, 0.07), mygostyle.RGBA(0, 0, 0, 0.55)
		}
		// Large as TradingView's, and no title: the field says what it is.

		panel.Style(mygostyle.Width(func() float32 { return min(860, size.Get().Width-48) })).Style(mygostyle.Height(func() float32 { return min(760, size.Get().Height-48) })).Style(mygostyle.Radius(18), mygostyle.Background(k.bg), mygostyle.BorderWidth(1), mygostyle.BorderColor(ring), mygostyle.Shadow(mygostyle.BoxShadow{Y: 16, Blur: 48, Color: shade})).Label(panelLabel)
		ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill)).Children(func() {
			filters := modelValue(a, func() searchFilter { return a.filter("") })
			var field ui.Element
			ui.Row().Key("pick-field").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(70), mygostyle.NoShrink(true), mygostyle.Padding(22, 20, 12, 28), mygostyle.Gap(14), mygostyle.Align(mygostyle.Center)).Children(func() {
				ui.Icon(searchIcon).Style(mygostyle.Width(22), mygostyle.Height(22), mygostyle.TextColor(t.TextMuted), mygostyle.NoShrink(true))
				field = a.searchField(t, k, pickFont)
				if first {
					field.AutoFocus()
				}
				ui.Show(func() bool { v := a.searchState().Get(); return v.query != "" || v.compose != "" }, func() {
					// A filled disc, as a search field's: not the dialog's close beside it.
					x := ui.ButtonBase().Key("clear").Style(mygostyle.Width(28), mygostyle.Height(28), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Cursor(mygostyle.CursorPointer)).Label(lang.T("清空搜索"))
					disc := t.TextMuted.Alpha(0.45)
					x.Group()
					x.Children(func() {
						ui.Box().Style(mygostyle.Width(18), mygostyle.Height(18), mygostyle.Radius(9), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Background(disc), mygostyle.GroupHover(mygostyle.Background(t.TextMuted.Alpha(0.7)))).Children(func() {
							ui.Icon(clearIcon).Style(mygostyle.Width(8), mygostyle.Height(8), mygostyle.TextColor(k.bg))
						})
					}).OnClick(func() {
						a.clearSearch()
					})
				})
				ui.DynamicOn(filters.Get, func(searchFilter) { a.exchangeMenu(t, k, field) })
				x := ui.ButtonBase().Key("pick-close").Style(mygostyle.Width(32), mygostyle.Height(32), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(8), mygostyle.Cursor(mygostyle.CursorPointer)).Label(closeLabel)
				x.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
				x.Children(func() {
					ui.Icon(clearIcon).Style(mygostyle.Width(14), mygostyle.Height(14), mygostyle.TextColor(t.TextMuted))
				}).OnClick(func() {
					a.symSearch, a.symSearchCompare, a.symTab = false, false, -1
					a.publishUI()
				})
			})
			ui.DynamicOn(func() string { return filters.Get().kind }, func(string) { a.symbolFilters(t, k, field) })
			if compare {
				comps := modelValue(a, func() string {
					var names []string
					for _, cs := range a.compares {
						names = append(names, cs.Symbol)
					}
					return strings.Join(names, "\x00")
				})
				ui.DynamicOn(comps.Get, func(names string) {
					if names == "" {
						return
					}
					ui.Row().Key("compare-pills").Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Wrap(true), mygostyle.Padding(0, 28, 10, 28), mygostyle.Gap(6), mygostyle.Align(mygostyle.Center)).Children(func() {
						for _, cs := range a.compares {
							sym := cs.Symbol
							name := a.compareDisplayName(sym)
							col := modelValue(a, cs.color)
							ui.Row().Key("cmp-pill-"+sym).Style(mygostyle.Height(26), mygostyle.Padding(0, 4, 0, 8), mygostyle.Gap(6), mygostyle.Align(mygostyle.Center), mygostyle.Radius(13), mygostyle.Background(k.field), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line)).Children(func() {
								ui.Box().Style(mygostyle.Width(8), mygostyle.Height(8), mygostyle.Radius(4), mygostyle.NoShrink(true), mygostyle.Background(col))
								ui.Text(name).Style(mygostyle.FontSize(12), mygostyle.FontWeight(500), mygostyle.TextColor(t.Text), mygostyle.SingleLine(true))
								x := ui.ButtonBase().Key("cmp-pill-del-"+sym).Style(mygostyle.Width(18), mygostyle.Height(18), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(9), mygostyle.Cursor(mygostyle.CursorPointer)).
									Label(lang.F("移除对比 %s", name)).Tooltip(lang.T("移除对比"))
								x.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
								x.Children(func() {
									ui.Icon(clearIcon).Style(mygostyle.Width(10), mygostyle.Height(10), mygostyle.TextColor(t.TextMuted))
								}).OnClick(func() {
									a.removeCompare(sym)
								})
							})
						}
					})
				})
			}
			query := ui.NewMemo(a.searchQuery)
			ui.Watch(query.Get, func(q, _ string) {
				a.loadStocks()
				a.searchUS(q)
				a.searchZh(q)
			})
			type sources struct {
				gen, all, perps int
				us, zh, watch   string
			}
			catalogs := modelValue(a, func() sources {
				var watch string
				if a.query == "" {
					watch = strings.Join(a.watchedSymbols(), "\x00")
				}
				return sources{a.searchGen, a.allState, a.perpState, a.usAsking, a.zhAsking, watch}
			})
			type resultKey struct {
				filter  searchFilter
				sources sources
			}
			ui.DynamicOn(func() resultKey {
				f := filters.Get()
				f.query = query.Get()
				return resultKey{f, catalogs.Get()}
			}, func(resultKey) {
				a.results(t, k)
			})
		})
	}, func() { a.symSearch = false; a.publishUI() })
}

// navShortcuts are the keys that go through the watchlist and open the
// symbol search, as TradingView's: Space and ↓ show the next market on the
// chart, Shift+Space and ↑ the one before; ⌘1 to ⌘9 a tab; ⌘K, or a letter or 0 typed,
// opens the search with it, and a digit 1 to 9 the box switching the bar
// size (ivQuick), which hands a stock's code on to the search. None of them is taken from a dialog, from text
// being typed or from a drawing being drawn, moved or edited.
func (a *application) navShortcuts() {
	state := modelValue(a, func() [2]bool {
		return [2]bool{a.modalOpen(), a.naming.what != "" || a.tplNaming || a.wsNaming || a.sel != 0 || a.creating != nil || a.drag != dragNone}
	})
	ui.DynamicOn(state.Get, func(block [2]bool) {
		if block[0] {
			return
		}

		ui.Shortcut(ui.Cmd, ui.KeyK, func() { a.openSymSearch("") })
		ui.Shortcut(ui.Cmd, ui.KeyT, func() { a.setPopup(&a.tabMenu, true) })
		// ⌘/Ctrl and a digit show a tab, as in a browser: 1 to 8 that one, 9 the last.
		for key := ui.Key1; key <= ui.Key9; key++ {
			ui.Shortcut(ui.Cmd, key, func() {
				i := int(key - ui.Key1)
				if key == ui.Key9 {
					i = len(a.tabs) - 1
				}
				a.showTab(i)
			})
		}
		ui.Shortcut(ui.Alt, ui.KeyA, func() { a.openAlerts(0) })
		ui.Shortcut(ui.Alt, ui.KeyB, func() { a.openStrategyTester(0) })
		ui.Shortcut(ui.Alt, ui.KeyD, a.toggleOrderBook)
		ui.Shortcut(ui.Alt, ui.KeyG, a.openGoto)
		ui.Shortcut(ui.Alt, ui.KeyN, a.openNotes)
		ui.Shortcut(ui.Alt, ui.KeyH, a.openMarketMap)
		ui.Shortcut(ui.Alt, ui.KeyO, a.openTree)
		ui.Shortcut(ui.Alt, ui.KeyS, a.openScreener)
		ui.Shortcut(ui.Alt, ui.KeyW, a.toggleWatchCurrent)
		if block[1] {
			return
		}
		for _, s := range []struct {
			mods ui.Modifiers
			key  ui.Key
			by   int
		}{{0, ui.KeySpace, 1}, {0, ui.KeyDown, 1}, {ui.Shift, ui.KeySpace, -1}, {0, ui.KeyUp, -1}} {
			ui.Shortcut(s.mods, s.key, func() { a.stepWatch(s.by) })
		}
		typed := func(mods ui.Modifiers, key ui.Key, s string) {
			ui.Shortcut(mods, key, func() { a.openSymSearch(s) })
		}
		for key := ui.KeyA; key <= ui.KeyZ; key++ {
			s := string(rune('a' + int(key-ui.KeyA)))
			typed(0, key, s)
			typed(ui.Shift, key, strings.ToUpper(s))
		}
		typed(0, ui.Key0, "0")
		for key := ui.Key1; key <= ui.Key9; key++ {
			d := string(rune('0' + int(key-ui.Key0)))
			ui.Shortcut(0, key, func() { a.openIntervalQuick(d) })
		}
	})
}

// modalOpen is whether a dialog takes the keys.
func (a *application) modalOpen() bool {
	return a.dialog || a.indList || a.indDialog || a.drawDialog || a.ed != nil || a.intra != nil || a.symSearch || a.ivq.open || a.alertsOpen || a.gotoOpen || a.treeOpen || a.replay.sim.ReportOpen || a.set.Paper.Acct.ReportOpen || a.stratOpen || a.scr.Open || a.mkt.Open || a.notesOpen || a.trading.Open || a.realTrade.ReportOpen || a.realTrade.Pending != nil || a.realTrade.Editing != nil
}

// typing is whether text is being typed outside a dialog: in the search,
// or a name for a list, a section, a template or a workspace.
func (a *application) typing() bool {
	return a.symSearch && a.qb.focused || a.naming.what != "" || a.tplNaming || a.wsNaming
}
