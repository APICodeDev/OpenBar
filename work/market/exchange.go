package market

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
)

// Crypto is a feed of a crypto exchange's spot pairs or of its perpetuals:
// a Feed that also lists every market it has, for the search.
type Crypto interface {
	Feed
	Tickers(ctx context.Context) ([]Ticker, error)
}

// A Funder tells a perpetual's mark price and funding.
type Funder interface {
	Funding(ctx context.Context, symbol string) (Funding, error)
}

var (
	_ Crypto = Binance{}
	_ Crypto = Perp{}
	_ Crypto = Bybit{}
	_ Crypto = Mexc{}
	_ Crypto = MexcPerp{}
	_ Crypto = Bitget{}
	_ Crypto = Hyperliquid{}
	_ Crypto = Bitstamp{}
	_ Funder = Perp{}
	_ Funder = Bybit{}
	_ Funder = MexcPerp{}
	_ Funder = Bitget{}
	_ Funder = Hyperliquid{}
)

// An Exchange is a crypto exchange whose spot pairs and USDT perpetuals
// OpenBar shows. OpenBar names its markets as TradingView does: Prefix,
// the exchange's own symbol, and ".P" for a perpetual: "BYBIT:BTCUSDT",
// "BYBIT:BTCUSDT.P". Binance's have no prefix, as they had before the
// others came, so the settings, watchlists and drawings keyed by them stay.
// Spot is nil for an exchange OpenBar follows the perpetuals of only.
type Exchange struct {
	Prefix     string
	Name       string // as the legend shows it: "Bybit"
	Spot, Perp func(*http.Client) Crypto
}

// Exchanges are the crypto exchanges, Binance first: for a pair all of
// them have, the search shows Binance's first.
var Exchanges = []Exchange{
	{"", "Binance", func(c *http.Client) Crypto { return Binance{HTTP: c} }, func(c *http.Client) Crypto { return Perp{HTTP: c} }},
	{bybitPrefix, "Bybit", func(c *http.Client) Crypto { return Bybit{HTTP: c, Category: "spot"} }, func(c *http.Client) Crypto { return Bybit{HTTP: c, Category: "linear"} }},
	{mexcPrefix, "MEXC", func(c *http.Client) Crypto { return Mexc{HTTP: c} }, func(c *http.Client) Crypto { return MexcPerp{HTTP: c} }},
	{bitgetPrefix, "Bitget", func(c *http.Client) Crypto { return Bitget{HTTP: c, Market: "spot"} }, func(c *http.Client) Crypto { return Bitget{HTTP: c, Market: "USDT-FUTURES"} }},
	{hyperliquidPrefix, "Hyperliquid", nil, func(c *http.Client) Crypto { return Hyperliquid{HTTP: c} }},
	{bitstampPrefix, "Bitstamp", func(c *http.Client) Crypto { return Bitstamp{HTTP: c} }, func(c *http.Client) Crypto { return Bitstamp{HTTP: c, Perp: true} }},
}

// ExchangeOf is the exchange a crypto market is on; false for a future's,
// a stock's or an index's.
func ExchangeOf(id string) (Exchange, bool) {
	if IsListed(id) {
		return Exchange{}, false
	}
	for _, ex := range Exchanges[1:] {
		if strings.HasPrefix(id, ex.Prefix) {
			return ex, true
		}
	}
	return Exchanges[0], true
}

// Feed is the feed of a crypto market: its exchange's spot pairs' or
// perpetuals'.
func (ex Exchange) Feed(c *http.Client, id string) Crypto {
	if IsPerp(id) || ex.Spot == nil {
		return ex.Perp(c)
	}
	return ex.Spot(c)
}

// barLength is one of the bar lengths an exchange whose names for them are
// not Binance's has, as it writes it: Bybit's in bybit, MEXC's in mexc and
// mexcFull, empty where it has none. The others are made of these
// (groupingOf).
type barLength struct {
	ms       int64
	bybit    string // "60"
	mexc     string // MEXC's spot REST API: "60m"
	mexcFull string // its spot streams and its perpetuals: "Min60"
}

var barLengths = map[string]barLength{
	"1m":  {ms: 60_000, bybit: "1", mexc: "1m", mexcFull: "Min1"},
	"3m":  {ms: 180_000, bybit: "3"},
	"5m":  {ms: 300_000, bybit: "5", mexc: "5m", mexcFull: "Min5"},
	"15m": {ms: 900_000, bybit: "15", mexc: "15m", mexcFull: "Min15"},
	"30m": {ms: 1_800_000, bybit: "30", mexc: "30m", mexcFull: "Min30"},
	"1h":  {ms: 3_600_000, bybit: "60", mexc: "60m", mexcFull: "Min60"},
	"2h":  {ms: 7_200_000, bybit: "120"},
	"4h":  {ms: 14_400_000, bybit: "240", mexc: "4h", mexcFull: "Hour4"},
	"6h":  {ms: 21_600_000, bybit: "360"},
	"12h": {ms: 43_200_000, bybit: "720"},
	"1d":  {ms: 86_400_000, bybit: "D", mexc: "1d", mexcFull: "Day1"},
	"1w":  {ms: 604_800_000, bybit: "W", mexc: "1W", mexcFull: "Week1"},
	// The shortest month: MEXC reads a page's window from its start, so one
	// holding more than a page of bars would leave the newest out.
	"1M": {ms: 28 * 86_400_000, bybit: "M", mexc: "1M", mexcFull: "Month1"},
}

// The bar lengths each exchange has, the rest made of them; Binance's
// spot pairs and perpetuals have 3 days too, which nothing is made of, and
// its spot pairs seconds, which its perpetuals have not.
var (
	binanceLengths     = []string{"1m", "3m", "5m", "15m", "30m", "1h", "2h", "4h", "6h", "8h", "12h", "1d", "1w", "1M"}
	binanceSpotLengths = append([]string{"1s"}, binanceLengths...)
	bybitLengths       = lengthsOf(func(b barLength) string { return b.bybit })
	mexcLengths        = lengthsOf(func(b barLength) string { return b.mexc })
)

func lengthsOf(name func(barLength) string) []string {
	var out []string
	for k, b := range barLengths {
		if name(b) != "" {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}

func joinBar(o, b Bar) Bar {
	o.H, o.L, o.C, o.V, o.Buy = max(o.H, b.H), min(o.L, b.L), b.C, o.V+b.V, o.Buy+b.Buy
	return o
}

// grouper follows the newest group of g as its base bars stream in:
// seeded with the group's bars so far, it turns each bar into the group
// holding it.
type grouper struct {
	g     grouping
	parts []Bar // the newest group's, by open
}

func (gr *grouper) add(b Bar) Bar {
	key := gr.g.key(b.T)
	gr.parts = slices.DeleteFunc(gr.parts, func(p Bar) bool { return gr.g.key(p.T) != key || p.T == b.T })
	gr.parts = append(gr.parts, b)
	slices.SortFunc(gr.parts, func(x, y Bar) int { return cmp.Compare(x.T, y.T) })
	return gr.g.group(gr.parts)[0]
}

func barLengthOf(interval string) (barLength, error) {
	b, ok := barLengths[interval]
	if !ok {
		return barLength{}, fmt.Errorf("no bars of %q", interval)
	}
	return b, nil
}

// Code is a crypto market's symbol on its exchange, without the exchange
// and the perpetual's ".P": "BTCUSDT" for "BYBIT:BTCUSDT.P".
func Code(id string) string {
	ex, _ := ExchangeOf(id)
	return strings.TrimSuffix(strings.TrimPrefix(id, ex.Prefix), ".P")
}
