package market

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Bitstamp has traded bitcoin since 2011, its bars going back to its first
// day, 18 August 2011 (#127). Its REST API pages bars back by their end, a
// thousand at a time; it has no stream of bars, so the newest are asked for
// every two seconds.
const (
	bitstampPrefix = "BITSTAMP:"
	bitstampREST   = "https://www.bitstamp.net"
	bitstampPage   = 1000
)

// Bitstamp reads Bitstamp's spot pairs, or with Perp its perpetuals, by
// OpenBar's names for them: "BITSTAMP:BTCUSD", "BITSTAMP:BTCUSD.P".
type Bitstamp struct {
	HTTP *http.Client
	Perp bool
}

// bitstampSteps are the bar lengths Bitstamp has, in seconds. Weeks and
// months it has not: they are made of days.
var bitstampSteps = map[string]int{
	"1m": 60, "3m": 180, "5m": 300, "15m": 900, "30m": 1800, "1h": 3600, "2h": 7200,
	"4h": 14400, "6h": 21600, "12h": 43200, "1d": 86400,
}

var bitstampLengths = []string{"1m", "3m", "5m", "15m", "30m", "1h", "2h", "4h", "6h", "12h", "1d", "1w", "1M"}

// code is the market's name at Bitstamp: "btcusd", "btcusd-perp".
func (b Bitstamp) code(symbol string) string {
	c := strings.ToLower(Code(symbol))
	if b.Perp {
		c += "-perp"
	}
	return c
}

// grouping is how bars of interval are made of Bitstamp's, false for its own.
func (b Bitstamp) grouping(interval string) (grouping, bool, error) {
	if iv, ok := ParseInterval(interval); ok && iv.N == 1 && (iv.Unit == 'w' || iv.Unit == 'M') {
		return grouping{iv: iv, base: "1d", n: map[byte]int{'w': 7, 'M': 31}[iv.Unit], loc: time.UTC}, true, nil
	}
	return groupingOf(interval, bitstampLengths, time.UTC)
}

// Klines returns up to limit bars opening at or before end, as
// Binance.Klines, a page at a time from the newest.
func (b Bitstamp) Klines(ctx context.Context, symbol, interval string, end int64, limit int) ([]Bar, error) {
	if g, ok, err := b.grouping(interval); err != nil || ok {
		if err != nil {
			return nil, err
		}
		return g.klines(ctx, b, symbol, end, limit, 1<<30)
	}
	step := bitstampSteps[interval]
	if end <= 0 {
		end = time.Now().UnixMilli()
	}
	var bars []Bar
	for len(bars) < limit {
		n := min(bitstampPage, limit-len(bars))
		q := url.Values{"step": {strconv.Itoa(step)}, "limit": {strconv.Itoa(n)}, "end": {strconv.FormatInt(end/1000, 10)}}
		body, err := get(ctx, b.HTTP, bitstampREST+"/api/v2/ohlc/"+b.code(symbol)+"/?"+q.Encode())
		if err != nil {
			return nil, fmt.Errorf("bitstamp klines: %w", err)
		}
		page, err := parseBitstampOHLC(body)
		if err != nil {
			return nil, fmt.Errorf("bitstamp klines: %w", err)
		}
		if len(page) == 0 {
			break
		}
		bars, end = append(page, bars...), page[0].T-1
		if len(page) < n { // the market's first bar
			break
		}
	}
	return bars, nil
}

func parseBitstampOHLC(body []byte) ([]Bar, error) {
	var r struct {
		Data struct {
			OHLC []struct {
				T string `json:"timestamp"`
				O string `json:"open"`
				H string `json:"high"`
				L string `json:"low"`
				C string `json:"close"`
				V string `json:"volume"`
			} `json:"ohlc"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, err
	}
	out := make([]Bar, 0, len(r.Data.OHLC))
	for _, row := range r.Data.OHLC {
		t, err := strconv.ParseInt(row.T, 10, 64)
		if err != nil {
			return nil, err
		}
		bar, err := ohlcv(t*1000, [5]string{row.O, row.H, row.L, row.C, row.V})
		if err != nil {
			return nil, err
		}
		out = append(out, bar)
	}
	return out, nil
}

// Stream asks for the newest bars every two seconds. closed is always false.
func (b Bitstamp) Stream(ctx context.Context, symbol, interval string, fn func(bar Bar, closed bool, at int64)) error {
	if g, ok, err := b.grouping(interval); err != nil || ok {
		if err != nil {
			return err
		}
		return g.stream(ctx, b, symbol, fn)
	}
	var wait pollDelay
	for {
		got, err := b.Klines(ctx, symbol, interval, 0, 2)
		if err != nil {
			return err
		}
		now := time.Now().UnixMilli()
		for _, bar := range got {
			fn(bar, false, now)
		}
		if err := wait.wait(ctx, 2*time.Second); err != nil {
			return err
		}
	}
}

// bitstampMarket is a market as /api/v2/markets/ lists it.
type bitstampMarket struct {
	Symbol   string `json:"market_symbol"`
	Base     string `json:"base_currency"`
	Quote    string `json:"counter_currency"`
	Decimals int    `json:"counter_decimals"`
	Type     string `json:"market_type"`
}

// id is OpenBar's name for the market: "BITSTAMP:BTCUSD", "BITSTAMP:BTCUSD.P".
func (m bitstampMarket) id() string {
	code, perp := strings.CutSuffix(m.Symbol, "-perp")
	id := bitstampPrefix + strings.ToUpper(code)
	if perp {
		id += ".P"
	}
	return id
}

func (b Bitstamp) kind() string {
	if b.Perp {
		return "PERPETUAL"
	}
	return "SPOT"
}

// Symbols looks markets up by name, from the list of every market, 100 KB;
// one unknown name fails the lookup.
func (b Bitstamp) Symbols(ctx context.Context, names ...string) ([]Symbol, error) {
	body, err := get(ctx, b.HTTP, bitstampREST+"/api/v2/markets/")
	if err != nil {
		return nil, fmt.Errorf("bitstamp symbols: %w", err)
	}
	var list []bitstampMarket
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("bitstamp symbols: %w", err)
	}
	byID := make(map[string]Symbol, len(list))
	for _, m := range list {
		if m.Type == b.kind() {
			byID[m.id()] = Symbol{Name: m.id(), Base: m.Base, Quote: m.Quote, Tick: math.Pow10(-m.Decimals)}
		}
	}
	out := make([]Symbol, 0, len(names))
	for _, n := range names {
		s, ok := byID[n]
		if !ok {
			return nil, fmt.Errorf("bitstamp symbols: no market %s", n)
		}
		out = append(out, s)
	}
	return out, nil
}

// Tickers returns every market's last 24 hours, 80 KB for spot and
// perpetuals both.
func (b Bitstamp) Tickers(ctx context.Context) ([]Ticker, error) {
	body, err := get(ctx, b.HTTP, bitstampREST+"/api/v2/ticker/")
	if err != nil {
		return nil, fmt.Errorf("bitstamp tickers: %w", err)
	}
	return parseBitstampTickers(body, b.kind())
}

func parseBitstampTickers(body []byte, kind string) ([]Ticker, error) {
	var rows []struct {
		Pair   string `json:"pair"`
		Open   string `json:"open_24"`
		Last   string `json:"last"`
		Volume string `json:"volume"`
		Type   string `json:"market_type"`
	}
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, fmt.Errorf("bitstamp tickers: %w", err)
	}
	out := make([]Ticker, 0, len(rows))
	for _, r := range rows {
		if r.Type != kind {
			continue
		}
		id := bitstampMarket{Symbol: strings.ToLower(strings.ReplaceAll(r.Pair, "/", ""))}.id()
		t, err := ticker(id, r.Open, r.Last, r.Volume)
		if err != nil {
			continue // a market not yet traded has no open
		}
		t.QuoteVolume *= t.Last // Bitstamp tells the volume in the base asset
		out = append(out, t)
	}
	return out, nil
}

// Watch asks for every market's last 24 hours every five seconds, handing
// fn those of symbols.
func (b Bitstamp) Watch(ctx context.Context, symbols []string, fn func(Ticker)) error {
	want := make(map[string]bool, len(symbols))
	for _, s := range symbols {
		want[s] = true
	}
	var wait pollDelay
	for {
		got, err := b.Tickers(ctx)
		if err != nil {
			return err
		}
		for _, t := range got {
			if want[t.Symbol] {
				fn(t)
			}
		}
		if err := wait.wait(ctx, 5*time.Second); err != nil {
			return err
		}
	}
}
