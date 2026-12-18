package market

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// Oanda reads OANDA's v20 REST API and follows its pricing stream: the forex
// pairs, the metals and the CFDs the account has, named as TradingView names
// them: "Oanda:XAUUSD" for the account's "XAU_USD".
//
// The token and the account are the user's own, kept in the settings. Bars
// and prices are the mid of bid and ask; a bar's volume is the ticks it took.
// A market the account cannot trade still has its bars, and its prices while
// the stream carries it: it is asked for its bars again and again otherwise.
type Oanda struct {
	HTTP    *http.Client
	Token   string
	Account string
	Live    bool // the live account's hosts, false for the practice account's
	// Base and StreamBase are the hosts, "" for the ones Live says; for the
	// tests.
	Base, StreamBase string
	Every            time.Duration // how often the bars are asked for where the stream is not, 0 for 2 seconds
}

const (
	oandaPrefix = "Oanda:"
	// oandaOldPrefix is what earlier builds wrote; the watchlists, drawings and
	// notes of theirs still name markets that way, so it is read but never
	// written.
	oandaOldPrefix = "OANDA:"
	oandaLive      = "https://api-fxtrade.oanda.com"
	oandaDemo      = "https://api-fxpractice.oanda.com"
	oandaLiveS     = "https://stream-fxtrade.oanda.com"
	oandaDemoS     = "https://stream-fxpractice.oanda.com"
	// oandaPage is how many bars one request asks for: OANDA takes 5000, and
	// a thousand is what the rest of OpenBar pages by.
	oandaPage = 1000
)

func (o Oanda) base() string {
	if o.Base != "" {
		return o.Base
	}
	if o.Live {
		return oandaLive
	}
	return oandaDemo
}

func (o Oanda) streamBase() string {
	if o.StreamBase != "" {
		return o.StreamBase
	}
	if o.Live {
		return oandaLiveS
	}
	return oandaDemoS
}

func (o Oanda) every(defaults time.Duration) time.Duration {
	if o.Every != 0 {
		return o.Every
	}
	return defaults
}

// IsOanda is whether OpenBar's name for a market is one of OANDA's:
// "Oanda:XAUUSD", or "OANDA:XAUUSD" as earlier builds wrote it.
func IsOanda(id string) bool {
	return strings.HasPrefix(id, oandaPrefix) || strings.HasPrefix(id, oandaOldPrefix)
}

// OandaName is the market's name as OpenBar writes it: "Oanda:XAUUSD" for
// the account's "XAU_USD".
func OandaName(code string) string {
	return oandaPrefix + strings.ReplaceAll(code, "_", "")
}

// oandaCode is the market's name at OANDA: "XAU_USD" for "Oanda:XAUUSD".
// Its own names always carry the underscore; one written without it has the
// quote currency's three letters at its end.
func oandaCode(id string) (string, error) {
	code, ok := strings.CutPrefix(id, oandaPrefix)
	if !ok {
		code, ok = strings.CutPrefix(id, oandaOldPrefix)
	}
	if !ok || code == "" {
		return "", fmt.Errorf("oanda: no market %q", id)
	}
	if strings.Contains(code, "_") {
		return code, nil
	}
	if len(code) > 3 {
		code = code[:len(code)-3] + "_" + code[len(code)-3:]
	}
	return code, nil
}

// oandaLengths are the bars OANDA has, as OpenBar names them; the others
// are made of these.
var oandaLengths = []string{"1m", "2m", "4m", "5m", "10m", "15m", "30m", "1h", "2h", "3h", "4h", "6h", "8h", "12h", "1d", "1w", "1M"}

// oandaGranularity is what OANDA calls them.
var oandaGranularity = map[string]string{
	"1m": "M1", "2m": "M2", "4m": "M4", "5m": "M5", "10m": "M10", "15m": "M15", "30m": "M30",
	"1h": "H1", "2h": "H2", "3h": "H3", "4h": "H4", "6h": "H6", "8h": "H8", "12h": "H12",
	"1d": "D", "1w": "W", "1M": "M",
}

// oandaExtras are the markets OpenBar charts from OANDA even where the
// account does not trade them: a demo account of pairs has no gold in its
// instruments at all, yet OANDA has its bars and its prices. They are asked
// for, charted and quoted, never ordered.
var oandaExtras = []Instrument{
	{ID: "Oanda:XAUUSD", Code: "XAUUSD", Name: "Gold/USD", Alias: "黄金", Tick: 0.01},
	{ID: "Oanda:XAGUSD", Code: "XAGUSD", Name: "Silver/USD", Alias: "白银", Tick: 0.001},
}

// oandaExtra is the market among the extras, if it is one.
func oandaExtra(code string) (Instrument, bool) {
	code = strings.ReplaceAll(code, "_", "")
	for _, in := range oandaExtras {
		if in.Code == code {
			return in, true
		}
	}
	return Instrument{}, false
}

// Klines returns up to limit bars opening at or before end, as Binance.Klines,
// made of OANDA's own where it has none.
func (o Oanda) Klines(ctx context.Context, symbol, interval string, end int64, limit int) ([]Bar, error) {
	if g, ok, err := groupingOf(interval, oandaLengths, london); err != nil || ok {
		if err != nil {
			return nil, err
		}
		return g.klines(ctx, o, symbol, end, limit, oandaPage)
	}
	code, err := oandaCode(symbol)
	if err != nil {
		return nil, err
	}
	in, _ := SpotSession(symbol)
	if in.Spot == 0 || interval != "1d" {
		in = Instrument{}
	}
	bars, err := o.candles(ctx, code, oandaGranularity[interval], end, min(limit, oandaPage), in)
	if err != nil {
		return nil, err
	}
	return bars[max(len(bars)-limit, 0):], nil
}

// candles is up to count of code's bars of granularity opening at or before
// end, oldest first, the newest when end is 0. Days and weeks open at London
// midnight and on Monday, as the rest of OpenBar's forex does; a spot CFD's
// day opens where its market does, at Opens on its clock: 18:00 in New York
// for the CME's metals, index CFDs and energy, 01:00 in London for Brent.
// in is zero for every other market.
func (o Oanda) candles(ctx context.Context, code, granularity string, end int64, count int, in Instrument) ([]Bar, error) {
	q := url.Values{
		"granularity": {granularity}, "count": {strconv.Itoa(count)}, "price": {"M"},
		"dailyAlignment": {"0"}, "alignmentTimezone": {"Europe/London"}, "weeklyAlignment": {"Monday"},
	}
	if in.Spot > 0 {
		q.Set("dailyAlignment", strconv.Itoa(int(in.Opens/time.Hour)))
		q.Set("alignmentTimezone", in.clock().String())
	}
	if end > 0 {
		q.Set("to", time.UnixMilli(end+1).UTC().Format(time.RFC3339Nano))
	}
	body, err := o.do(ctx, o.base()+"/v3/instruments/"+url.PathEscape(code)+"/candles?"+q.Encode())
	if err != nil {
		return nil, fmt.Errorf("oanda %s: %w", code, err)
	}
	bars, err := parseOandaCandles(body)
	if err != nil {
		return nil, fmt.Errorf("oanda %s: %w", code, err)
	}
	if end > 0 {
		bars = slices.DeleteFunc(bars, func(b Bar) bool { return b.T > end })
	}
	return bars, nil
}

// parseOandaCandles reads a candles answer: its bars from their open time,
// their mid prices (bid's or ask's where that was asked for).
func parseOandaCandles(body []byte) ([]Bar, error) {
	var r struct {
		Candles []struct {
			Time   string     `json:"time"`
			Volume float64    `json:"volume"`
			Mid    *oandaOHLC `json:"mid"`
			Bid    *oandaOHLC `json:"bid"`
			Ask    *oandaOHLC `json:"ask"`
		} `json:"candles"`
		ErrorMessage string `json:"errorMessage"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, err
	}
	if r.ErrorMessage != "" {
		return nil, fmt.Errorf("%s", r.ErrorMessage)
	}
	out := make([]Bar, 0, len(r.Candles))
	for _, c := range r.Candles {
		p := cmp.Or(c.Mid, c.Bid, c.Ask)
		if p == nil {
			continue
		}
		t, err := time.Parse(time.RFC3339Nano, c.Time)
		if err != nil {
			return nil, fmt.Errorf("candle time %q: %w", c.Time, err)
		}
		b := Bar{T: t.UnixMilli(), V: c.Volume}
		for i, dst := range [4]*float64{&b.O, &b.H, &b.L, &b.C} {
			s := [4]string{p.O, p.H, p.L, p.C}[i]
			if *dst, err = strconv.ParseFloat(s, 64); err != nil {
				return nil, fmt.Errorf("candle %s: %w", c.Time, err)
			}
		}
		out = append(out, b)
	}
	slices.SortFunc(out, func(a, b Bar) int { return cmp.Compare(a.T, b.T) })
	return out, nil
}

// oandaOHLC is one bar's prices, as strings of OANDA's.
type oandaOHLC struct {
	O string `json:"o"`
	H string `json:"h"`
	L string `json:"l"`
	C string `json:"c"`
}

// Stream calls fn for every update of the current bar as the account's
// pricing stream brings the mid price, until ctx ends. A market the stream
// does not carry is asked for its bars every two seconds instead.
func (o Oanda) Stream(ctx context.Context, symbol, interval string, fn func(bar Bar, closed bool, at int64)) error {
	if g, ok, err := groupingOf(interval, oandaLengths, london); err != nil || ok {
		if err != nil {
			return err
		}
		return g.stream(ctx, o, symbol, fn)
	}
	err := o.ticks(ctx, symbol, interval, fn)
	if err == nil || ctx.Err() != nil {
		return err
	}
	return o.poll(ctx, symbol, interval, fn)
}

// ticks follows the stream's price of symbol, opening, growing and closing
// its bars of interval as the price crosses them. OANDA sends four a second
// about an open market, a snapshot when the stream starts and a heartbeat
// every five seconds; a closed market sends the snapshot and the heartbeats
// only, and is left on the stream, for its bars are back at its open.
//
// The stream carries prices and no volume: a bar's volume is asked for from
// REST, as it opens, now and then while it is open, and once more as it
// closes, so that VWAP and the volume plots have it.
func (o Oanda) ticks(ctx context.Context, symbol, interval string, fn func(Bar, bool, int64)) error {
	code, err := oandaCode(symbol)
	if err != nil {
		return err
	}
	in, _ := SpotSession(symbol)
	iv, ok := ParseInterval(interval)
	if !ok {
		return fmt.Errorf("oanda: no %s bars", interval)
	}
	seed, err := o.Klines(ctx, symbol, interval, 0, 2)
	if err != nil {
		return err
	}
	var cur Bar
	open := len(seed) > 0
	if open {
		cur = seed[len(seed)-1]
	}
	// asked is when the bar's volume was last asked for: not for a while,
	// when the bar opens, when it closes, and every few seconds between.
	asked := time.Time{}
	newest := func() []Bar {
		asked = time.Now()
		got, err := o.Klines(ctx, symbol, interval, 0, 2)
		if err != nil {
			return nil
		}
		return got
	}
	// rest is the bar opening at t as REST has it, if it has it.
	rest := func(bars []Bar, t int64) (Bar, bool) {
		for i := len(bars) - 1; i >= 0; i-- {
			if bars[i].T == t {
				return bars[i], true
			}
		}
		return Bar{}, false
	}
	return o.prices(ctx, []string{code}, func(_ string, mid float64, at int64) error {
		k := iv.bucket(at, london, false)
		if in.Spot > 0 && interval == "1d" {
			k = in.SessionStart(at) // a spot CFD's day opens where its market does
		}
		if !open || k != cur.T {
			bars := newest()
			if open {
				closed := cur
				if b, ok := rest(bars, cur.T); ok {
					closed = b // as REST has it, its volume and all
				}
				fn(closed, true, at)
			}
			cur, open = Bar{T: k, O: mid, H: mid, L: mid, C: mid}, true
			if b, ok := rest(bars, k); ok {
				cur = b
			}
		} else {
			cur.H, cur.L, cur.C = max(cur.H, mid), min(cur.L, mid), mid
			if time.Since(asked) > 5*time.Second {
				if b, ok := rest(newest(), cur.T); ok {
					cur.V = b.V
				}
			}
		}
		fn(cur, false, at)
		return nil
	})
}

// poll asks for symbol's two newest bars every two seconds, for a stream that
// failed: the bars still come, as REST has them.
func (o Oanda) poll(ctx context.Context, symbol, interval string, fn func(Bar, bool, int64)) error {
	every := o.every(2 * time.Second)
	for {
		got, err := o.Klines(ctx, symbol, interval, 0, 2)
		if err != nil {
			return err
		}
		now := time.Now().UnixMilli()
		for _, b := range got {
			fn(b, false, now)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(every):
		}
	}
}

// Symbols looks markets up by name: what they read as, and the step of their
// prices. It reads the account's whole list, for OANDA answers a name it does
// not trade with a 404 for every name asked with it.
func (o Oanda) Symbols(ctx context.Context, names ...string) ([]Symbol, error) {
	var codes []string
	for _, n := range names {
		code, err := oandaCode(n)
		if err != nil {
			return nil, err
		}
		codes = append(codes, code)
	}
	list, err := o.instruments(ctx)
	if err != nil {
		return nil, err
	}
	byName := make(map[string]oandaInstrument, len(list))
	for _, in := range list {
		byName[in.Name] = in
	}
	var out []Symbol
	for _, code := range codes {
		switch in, ok := byName[code]; {
		case ok:
			out = append(out, in.symbol())
		default:
			// A market the account does not have: OANDA still has its bars,
			// so it is charted, with the extras' own step or none at all.
			if extra, known := oandaExtra(code); known {
				out = append(out, Symbol{Name: extra.ID, Base: extra.Code, Tick: extra.Tick, Desc: extra.Name})
			} else {
				out = append(out, Symbol{Name: OandaName(code), Base: strings.ReplaceAll(code, "_", "")})
			}
		}
	}
	return out, nil
}

// Quotes is the markets' last mid prices, one request for all of them.
func (o Oanda) Quotes(ctx context.Context, ids []string) ([]Ticker, error) {
	var codes []string
	for _, id := range ids {
		code, err := oandaCode(id)
		if err != nil {
			return nil, err
		}
		codes = append(codes, code)
	}
	q := url.Values{"instruments": {strings.Join(codes, ",")}}
	body, err := o.do(ctx, o.base()+"/v3/accounts/"+url.PathEscape(o.Account)+"/pricing?"+q.Encode())
	if err != nil {
		return nil, fmt.Errorf("oanda quotes: %w", err)
	}
	want := make(map[string]bool, len(codes))
	for _, code := range codes {
		want[code] = true
	}
	return parseOandaPrices(body, want)
}

// Watch calls fn with each market's price as the pricing stream brings it,
// until ctx ends: four a second about an open market, a snapshot and a
// heartbeat while it is shut. A stream that fails is asked for its prices
// every five seconds instead.
func (o Oanda) Watch(ctx context.Context, symbols []string, fn func(Ticker)) error {
	var codes []string
	for _, s := range symbols {
		code, err := oandaCode(s)
		if err != nil {
			return err
		}
		codes = append(codes, code)
	}
	err := o.prices(ctx, codes, func(code string, mid float64, _ int64) error {
		fn(Ticker{Symbol: OandaName(code), Last: mid})
		return nil
	})
	if err == nil || ctx.Err() != nil {
		return err
	}
	for {
		got, err := o.Quotes(ctx, symbols)
		if err != nil {
			return err
		}
		for _, t := range got {
			fn(t)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(o.every(5 * time.Second)):
		}
	}
}

// prices follows the account's pricing stream for codes, handing each
// instrument's mid price and time to fn, until ctx ends or the stream goes
// quiet for a minute.
func (o Oanda) prices(ctx context.Context, codes []string, fn func(code string, mid float64, at int64) error) error {
	if o.Account == "" {
		return fmt.Errorf("oanda: no account in the settings")
	}
	q := url.Values{"instruments": {strings.Join(codes, ",")}}
	u := o.streamBase() + "/v3/accounts/" + url.PathEscape(o.Account) + "/pricing/stream?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	o.auth(req)
	// The stream outlives any request timeout the client has: only its
	// handshake is bounded.
	c := &http.Client{}
	if o.HTTP != nil {
		c.Transport = o.HTTP.Transport
	}
	res, err := c.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(res.Body, 300))
		return fmt.Errorf("%s: %s", res.Status, body)
	}
	// A connection whose network went away can wait on a read forever: the
	// stream heartbeats every five seconds, so a minute of silence is dead.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var heard atomic.Int64
	heard.Store(time.Now().UnixNano())
	go func() {
		t := time.NewTicker(10 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if time.Since(time.Unix(0, heard.Load())) > time.Minute {
					cancel()
					return
				}
			}
		}
	}()
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
	for sc.Scan() {
		heard.Store(time.Now().UnixNano())
		p, ok, err := parseOandaPrice(sc.Bytes())
		if err != nil {
			return err
		}
		if !ok {
			continue // a heartbeat, or news
		}
		if err := fn(p.Instrument, p.mid(), p.at()); err != nil {
			return err
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	return ctx.Err()
}

// oandaPrice is one line of the pricing stream: a price, or a heartbeat.
type oandaPrice struct {
	Type       string `json:"type"`
	Instrument string `json:"instrument"`
	Time       string `json:"time"`
	Bids       []struct {
		Price string `json:"price"`
	} `json:"bids"`
	Asks []struct {
		Price string `json:"price"`
	} `json:"asks"`
}

// parseOandaPrice reads a stream line: the price it carries, and whether it
// carried one at all.
func parseOandaPrice(line []byte) (oandaPrice, bool, error) {
	var p oandaPrice
	if err := json.Unmarshal(line, &p); err != nil {
		return p, false, err
	}
	if p.Type != "PRICE" || p.Instrument == "" {
		return p, false, nil
	}
	return p, true, nil
}

// mid is the middle of the best bid and ask.
func (p oandaPrice) mid() float64 {
	var bid, ask float64
	if len(p.Bids) > 0 {
		bid, _ = strconv.ParseFloat(p.Bids[0].Price, 64)
	}
	if len(p.Asks) > 0 {
		ask, _ = strconv.ParseFloat(p.Asks[0].Price, 64)
	}
	switch {
	case bid > 0 && ask > 0:
		return (bid + ask) / 2
	case bid > 0:
		return bid
	}
	return ask
}

// at is the price's time in Unix ms, 0 when it came without one.
func (p oandaPrice) at() int64 {
	t, err := time.Parse(time.RFC3339Nano, p.Time)
	if err != nil {
		return 0
	}
	return t.UnixMilli()
}

// parseOandaPrices reads a pricing answer, the markets in want only.
func parseOandaPrices(body []byte, want map[string]bool) ([]Ticker, error) {
	var r struct {
		Prices       []json.RawMessage `json:"prices"`
		ErrorMessage string            `json:"errorMessage"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, err
	}
	if r.ErrorMessage != "" {
		return nil, fmt.Errorf("%s", r.ErrorMessage)
	}
	out := make([]Ticker, 0, len(r.Prices))
	for _, raw := range r.Prices {
		var p oandaPrice
		if err := json.Unmarshal(raw, &p); err != nil || p.Instrument == "" || want != nil && !want[p.Instrument] {
			continue
		}
		out = append(out, Ticker{Symbol: OandaName(p.Instrument), Last: p.mid()})
	}
	slices.SortFunc(out, func(a, b Ticker) int { return strings.Compare(a.Symbol, b.Symbol) })
	return out, nil
}

// oandaInstrument is what OANDA tells of one market.
type oandaInstrument struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	DisplayName string `json:"displayName"`
	PipLocation int    `json:"pipLocation"`
	DisplayPrec int    `json:"displayPrecision"`
	Tradeable   bool   `json:"tradeable"`
	MarginRate  string `json:"marginRate"`
}

// symbol is the instrument as OpenBar knows it: its name, what it reads as
// and the step of its prices.
func (in oandaInstrument) symbol() Symbol {
	return Symbol{Name: OandaName(in.Name), Base: strings.ReplaceAll(in.Name, "_", ""), Tick: math.Pow(10, float64(in.PipLocation)), Desc: in.DisplayName}
}

// instruments asks for every market the account has.
func (o Oanda) instruments(ctx context.Context) ([]oandaInstrument, error) {
	body, err := OandaList(ctx, o.HTTP, o)
	if err != nil {
		return nil, fmt.Errorf("oanda instruments: %w", err)
	}
	return parseOandaInstruments(body)
}

// parseOandaInstruments reads an answer to OandaList: the account's markets,
// or the error OANDA answered with.
func parseOandaInstruments(data []byte) ([]oandaInstrument, error) {
	var r struct {
		Instruments  []oandaInstrument `json:"instruments"`
		ErrorMessage string            `json:"errorMessage"`
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, err
	}
	if r.ErrorMessage != "" {
		return nil, fmt.Errorf("%s", r.ErrorMessage)
	}
	return r.Instruments, nil
}

// OandaList asks for every market the account has, as JSON.
func OandaList(ctx context.Context, c *http.Client, o Oanda) ([]byte, error) {
	o.HTTP = c
	if o.Account == "" {
		return nil, fmt.Errorf("oanda: no account in the settings")
	}
	return o.do(ctx, o.base()+"/v3/accounts/"+url.PathEscape(o.Account)+"/instruments")
}

// oandaIndices are the CFDs that track an index rather than a commodity:
// OANDA calls both of them CFD.
var oandaIndices = map[string]bool{
	"AU200": true, "CH20": true, "CN50": true, "DE30": true, "DE50": true, "EU50": true,
	"FR40": true, "HK33": true, "IN50": true, "JP225": true, "NAS100": true, "SG30": true,
	"SPX500": true, "TWIX": true, "UK100": true, "US2000": true, "US30": true, "US400": true,
}

// oandaKind is the section the search parts a market into: a pair, an index
// or a commodity. What it cannot tell apart stays OANDA's own.
func oandaKind(in oandaInstrument) string {
	switch in.Type {
	case "CURRENCY":
		return "oanda_forex"
	case "METAL":
		return "oanda_commodity"
	case "CFD":
		if code, _, _ := strings.Cut(in.Name, "_"); oandaIndices[code] {
			return "oanda_index"
		}
		return "oanda_commodity"
	}
	return ""
}

// ParseOandaList reads the account's markets as OpenBar's: "Oanda:XAUUSD",
// gold, with the step of its prices, and the section of the search each is
// filed under. Its names are the ones OpenBar shows.
func ParseOandaList(data []byte) ([]Instrument, map[string]string, error) {
	list, err := parseOandaInstruments(data)
	if err != nil {
		return nil, nil, err
	}
	out := make([]Instrument, 0, len(list)+len(oandaExtras))
	kinds := make(map[string]string, len(list)+len(oandaExtras))
	seen := make(map[string]bool, len(list))
	for _, in := range list {
		if in.Name == "" {
			continue
		}
		code := strings.ReplaceAll(in.Name, "_", "")
		seen[code] = true
		out = append(out, Instrument{ID: OandaName(in.Name), Code: code, Name: in.DisplayName, Tick: math.Pow(10, float64(in.PipLocation))})
		if kind := oandaKind(in); kind != "" {
			kinds[OandaName(in.Name)] = kind
		}
	}
	// Gold and silver are charted even where the account does not have them.
	for _, extra := range oandaExtras {
		if !seen[extra.Code] {
			out = append(out, extra)
			kinds[extra.ID] = "oanda_commodity"
		}
	}
	slices.SortFunc(out, func(a, b Instrument) int { return strings.Compare(a.ID, b.ID) })
	return out, kinds, nil
}

// do asks OANDA's REST API at u, with the account's token.
func (o Oanda) do(ctx context.Context, u string) ([]byte, error) {
	if o.Token == "" {
		return nil, fmt.Errorf("oanda: no token in the settings")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	o.auth(req)
	c := o.HTTP
	if c == nil {
		c = http.DefaultClient
	}
	res, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %.300s", res.Status, body)
	}
	return body, nil
}

func (o Oanda) auth(req *http.Request) {
	req.Header.Set("Authorization", "Bearer "+o.Token)
	req.Header.Set("Accept-Datetime-Format", "RFC3339")
}
