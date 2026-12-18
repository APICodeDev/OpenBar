package market

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// biquoteTypes are the kinds of market OpenBar offers from biquote: the forex
// pairs, the indices and the commodities. Its coins and single stocks are
// left to the venues that trade them proper.
var biquoteTypes = map[string]bool{"Forex": true, "Index": true, "Commodity": true}

// biquoteRepeats are the Turkish feeds that quote the same contracts again,
// with _HRM or _HKN on the name: the same EURUSD twice is no use in a search.
var biquoteRepeats = map[string]bool{"haremaltin": true, "hakandoviz": true}

// biquoteLevered says whether name is a multiple of the contract before it, as
// USTEC_X100 and US30_X10 are: one index again at ten or a hundred times its
// move, no use in a search beside the plain one.
func biquoteLevered(name string) bool {
	i := strings.LastIndex(name, "_X")
	if i <= 0 || i+2 == len(name) {
		return false
	}
	for _, r := range name[i+2:] {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// Biquote reads biquote.io's REST API and follows its SignalR hub: an MT5
// broker feed's mid prices of forex pairs, gold and the other metals, index,
// energy and stock CFDs, and coins; OpenBar takes the forex pairs, the indices
// and the commodities that quote, about 180 of them.
// No key, free, CORS open.
//
// A bar's volume is the ticks it took, its volume field being 0 on this feed.
type Biquote struct {
	HTTP  *http.Client
	Base  string        // the API's host, "" for biquote's; for the tests
	Every time.Duration // how often Stream and Watch ask while the hub is down, 0 for five seconds
}

const (
	biquotePrefix = "Biquote:"
	// biquoteOldPrefix is what earlier builds wrote; the watchlists, drawings
	// and notes of theirs still name markets that way, so it is read but never
	// written.
	biquoteOldPrefix = "BQ:"
	biquoteBase      = "https://biquote.io"
	biquotePage      = 500 // bars a request is asked for, more than its windows hold
	// biquoteRest is how often the REST API is asked while the hub is down:
	// a floor under a dropped socket, not the feed. biquote asks not to be
	// polled while its ticks come, so nothing is asked then.
	biquoteRest = 5 * time.Second
)

func (b Biquote) base() string {
	if b.Base != "" {
		return b.Base
	}
	return biquoteBase
}

func (b Biquote) every(defaults time.Duration) time.Duration {
	if b.Every != 0 {
		return b.Every
	}
	return defaults
}

// biquoteLengths are the bars biquote has; the others are made of these.
var biquoteLengths = []string{"1m", "5m", "15m", "30m", "1h", "4h", "1d"}

// IsBiquote is whether OpenBar's name for a market is one of biquote's:
// "Biquote:XAUUSD", or "BQ:XAUUSD" as earlier builds wrote it.
func IsBiquote(id string) bool {
	return strings.HasPrefix(id, biquotePrefix) || strings.HasPrefix(id, biquoteOldPrefix)
}

// biquoteCode is the market's name at biquote: "XAUUSD" for "Biquote:XAUUSD".
func biquoteCode(id string) (string, error) {
	code, ok := strings.CutPrefix(id, biquotePrefix)
	if !ok {
		code, ok = strings.CutPrefix(id, biquoteOldPrefix)
	}
	if !ok || code == "" {
		return "", fmt.Errorf("biquote: no market %q", id)
	}
	return code, nil
}

// Klines returns up to limit bars opening at or before end, as Binance.Klines,
// made of biquote's own where it has none.
func (b Biquote) Klines(ctx context.Context, symbol, interval string, end int64, limit int) ([]Bar, error) {
	if g, ok := spotDay(symbol); ok && interval == "1d" {
		return b.spotDays(ctx, symbol, g, end, limit)
	}
	if g, ok, err := groupingOf(interval, biquoteLengths, time.UTC); err != nil || ok {
		if err != nil {
			return nil, err
		}
		return g.klines(ctx, b, symbol, end, limit, biquotePage)
	}
	code, err := biquoteCode(symbol)
	if err != nil {
		return nil, err
	}
	bars, err := b.ohlc(ctx, code, interval, end, limit)
	if err != nil {
		return nil, err
	}
	return bars[max(len(bars)-limit, 0):], nil
}

// spotDays are a metal's or an index CFD's days: biquote's own open at
// midnight UTC and it aligns no other way, so the days its hours still hold
// are cut at 18:00 in New York, where its market opens, and the older ones
// stay as biquote has them, its hours not reaching back that far.
func (b Biquote) spotDays(ctx context.Context, symbol string, g grouping, end int64, limit int) ([]Bar, error) {
	recent, err := g.klines(ctx, b, symbol, end, limit, biquotePage)
	if err != nil {
		return nil, err
	}
	if len(recent) >= limit {
		return recent[len(recent)-limit:], nil
	}
	code, err := biquoteCode(symbol)
	if err != nil {
		return nil, err
	}
	old, err := b.ohlc(ctx, code, "1d", end, limit+len(recent)+1)
	if err != nil {
		return nil, err
	}
	if len(recent) > 0 {
		// biquote's own day bars open at midnight UTC and cover the calendar
		// day; a day of them is dropped once most of it lies in the first day
		// cut from the hours. Gold's first session from 23:00Z overlaps the
		// calendar day before it by one hour only, and that day is a trading
		// day of its own.
		cut := recent[0].T - 12*time.Hour.Milliseconds()
		old = slices.DeleteFunc(old, func(x Bar) bool { return x.T > cut })
	}
	if need := limit - len(recent); len(old) > need {
		old = old[len(old)-need:]
	}
	return append(old, recent...), nil
}

// ohlc is up to limit of code's bars of interval opening at or before end
// (the newest when 0), oldest first.
func (b Biquote) ohlc(ctx context.Context, code, interval string, end int64, limit int) ([]Bar, error) {
	q := url.Values{"interval": {interval}, "limit": {strconv.Itoa(limit)}}
	if end > 0 {
		q.Set("to", time.UnixMilli(end+1).UTC().Format(time.RFC3339))
	}
	body, err := get(ctx, b.HTTP, b.base()+"/api/"+url.PathEscape(code)+"/ohlc?"+q.Encode())
	if err != nil {
		return nil, fmt.Errorf("biquote %s: %w", code, err)
	}
	bars, err := parseBiquoteOHLC(body)
	if err != nil {
		return nil, fmt.Errorf("biquote %s: %w", code, err)
	}
	return bars, nil
}

// parseBiquoteOHLC reads the bars of an ohlc answer, oldest first. The newest
// is the one open, and comes first.
func parseBiquoteOHLC(body []byte) ([]Bar, error) {
	var r struct {
		Bars []struct {
			OpenTime   string  `json:"openTime"`
			Open       float64 `json:"open"`
			High       float64 `json:"high"`
			Low        float64 `json:"low"`
			Close      float64 `json:"close"`
			Volume     float64 `json:"volume"`
			TickVolume float64 `json:"tickVolume"`
		} `json:"bars"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, err
	}
	if r.Message != "" {
		return nil, fmt.Errorf("%s", r.Message)
	}
	out := make([]Bar, 0, len(r.Bars))
	for _, c := range r.Bars {
		t, err := time.Parse(time.RFC3339, c.OpenTime)
		if err != nil {
			return nil, fmt.Errorf("openTime %q: %w", c.OpenTime, err)
		}
		v := c.Volume
		if v == 0 {
			v = c.TickVolume // FX and CFD bars trade no size, only ticks
		}
		out = append(out, Bar{T: t.UnixMilli(), O: c.Open, H: c.High, L: c.Low, C: c.Close, V: v})
	}
	slices.SortFunc(out, func(a, b Bar) int { return cmp.Compare(a.T, b.T) })
	return out, nil
}

// Symbols looks markets up by name: their description, and the step of their
// prices. One unknown name fails the lookup.
func (b Biquote) Symbols(ctx context.Context, names ...string) ([]Symbol, error) {
	var out []Symbol
	for _, n := range names {
		code, err := biquoteCode(n)
		if err != nil {
			return nil, err
		}
		body, err := get(ctx, b.HTTP, b.base()+"/api/symbols/"+url.PathEscape(code))
		if err != nil {
			return nil, fmt.Errorf("biquote symbols: %w", err)
		}
		s, err := parseBiquoteSymbol(body)
		if err != nil {
			return nil, fmt.Errorf("biquote %s: %w", code, err)
		}
		out = append(out, Symbol{Name: biquotePrefix + code, Base: code, Tick: s.TickSize, Desc: s.Description})
	}
	return out, nil
}

// Quotes is the markets' latest ticks in one request, the REST floor under
// the hub.
func (b Biquote) Quotes(ctx context.Context, symbols []string) ([]Ticker, error) {
	q := url.Values{}
	for _, s := range symbols {
		code, err := biquoteCode(s)
		if err != nil {
			return nil, err
		}
		q.Add("symbols", code)
	}
	body, err := get(ctx, b.HTTP, b.base()+"/api/latest?"+q.Encode())
	if err != nil {
		return nil, fmt.Errorf("biquote watch: %w", err)
	}
	return parseBiquoteLatest(body), nil
}

// parseBiquoteLatest reads an /api/latest answer, which is the ticks by their
// name, into the markets' day: their price, and where the day began from its
// change.
func parseBiquoteLatest(body []byte) []Ticker {
	var r map[string]biquoteTick
	if err := json.Unmarshal(body, &r); err != nil {
		return nil
	}
	out := make([]Ticker, 0, len(r))
	for _, t := range r {
		if t.Symbol == "" {
			continue
		}
		out = append(out, t.ticker())
	}
	slices.SortFunc(out, func(a, b Ticker) int { return strings.Compare(a.Symbol, b.Symbol) })
	return out
}

// ticker is the market's state as OpenBar reads it: the mid price, and where
// the day began, from the change.
func (t biquoteTick) ticker() Ticker {
	price := t.price()
	out := Ticker{Symbol: biquotePrefix + t.Symbol, Last: price}
	if t.DayDiffPercent != 0 {
		out.Open = price / (1 + t.DayDiffPercent/100)
	}
	return out
}

// at is the tick's time in Unix ms, 0 when it came without one.
func (t biquoteTick) at() int64 {
	if t.Timestamp == "" {
		return 0
	}
	ts, err := time.Parse(time.RFC3339, t.Timestamp)
	if err != nil {
		return 0
	}
	return ts.UnixMilli()
}

// biquoteTick is a market's latest tick: its mid price, the day so far and
// whether that day's change is from the day's open.
type biquoteTick struct {
	Symbol         string  `json:"symbol"`
	Description    string  `json:"description"`
	Bid            float64 `json:"bid"`
	Ask            float64 `json:"ask"`
	Mid            float64 `json:"mid"`
	High           float64 `json:"high"`
	Low            float64 `json:"low"`
	DayDiffPercent float64 `json:"dayDiffPercent"`
	MarketState    string  `json:"marketState"`
	Timestamp      string  `json:"timestamp"`
}

func (t biquoteTick) price() float64 {
	if t.Mid > 0 {
		return t.Mid
	}
	return (t.Bid + t.Ask) / 2
}

// biquoteSymbol is what biquote tells of one market.
type biquoteSymbol struct {
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Type        string  `json:"type"`
	Exchange    string  `json:"exchange"`
	Source      string  `json:"source"`
	TickSize    float64 `json:"tickSize"`
	HasData     *bool   `json:"hasData"` // its price streaming this minute, not that it exists
}

func parseBiquoteSymbol(body []byte) (biquoteSymbol, error) {
	var s biquoteSymbol
	if err := json.Unmarshal(body, &s); err != nil {
		return biquoteSymbol{}, err
	}
	if s.Name == "" {
		var e struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(body, &e)
		return biquoteSymbol{}, fmt.Errorf("no market: %.100s", cmp.Or(e.Message, string(body)))
	}
	return s, nil
}

// BiquoteList asks for every market biquote has quoted in the last week, as
// JSON: about 730 of the 1,700 it lists, a name, a description and a step
// each.
func BiquoteList(ctx context.Context, c *http.Client) ([]byte, error) {
	return get(ctx, c, biquoteBase+"/api/symbols?quotedWithinDays=7")
}

// ParseBiquoteList reads biquote's markets as OpenBar's: "BQ:XAUUSD", gold.
// Only the kinds OpenBar offers (forex, indices, commodities) that quoted in
// the last week are kept; its coins and single stocks are not, and neither are
// the Turkish feeds' repeats of the same contract and the levered contracts
// that quote an index again. The kinds are the venue's own words, by market.
// About 205 markets: hasData is not asked, as it says whether the venue is
// streaming a price this minute and not whether the market exists — on a
// weekend it is false for every currency and index, whose bars still come.
func ParseBiquoteList(data []byte) ([]Instrument, map[string]string, error) {
	var list []biquoteSymbol
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, nil, err
	}
	out := make([]Instrument, 0, len(list))
	kinds := make(map[string]string, len(list))
	for _, s := range list {
		if s.Name == "" || !biquoteTypes[s.Type] || biquoteRepeats[s.Source] || biquoteLevered(s.Name) {
			continue
		}
		id := biquotePrefix + s.Name
		out = append(out, Instrument{ID: id, Code: s.Name, Name: s.Description, Tick: s.TickSize})
		if s.Type != "" {
			kinds[id] = s.Type
		}
	}
	return out, kinds, nil
}
