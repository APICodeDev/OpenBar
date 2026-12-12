package market

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Hyperliquid reads Hyperliquid's perpetuals. Its public data all comes from
// POST /info, whose body names the dataset in "type"; candles are a nested
// candleSnapshot request. Its stream is wss://api.hyperliquid.xyz/ws: a
// subscription is {"method":"subscribe","subscription":{...}} and each push
// is {"channel":...,"data":...}. A perpetual's coin is the bare asset, e.g.
// "BTC"; its margin is USDC, so OpenBar names it "HYPERLIQUID:BTCUSDC.P" as
// TradingView does.
const (
	hyperliquidPrefix = "HYPERLIQUID:"
	hyperliquidREST   = "https://api.hyperliquid.xyz"
	hyperliquidWS     = "wss://api.hyperliquid.xyz/ws"
)

// Hyperliquid is a perpetual feed. REST and WS are the hosts; empty means
// the public venues, and the tests point them at a local server.
type Hyperliquid struct {
	HTTP     *http.Client
	REST, WS string
}

func (h Hyperliquid) rest() string {
	if h.REST != "" {
		return h.REST
	}
	return hyperliquidREST
}

func (h Hyperliquid) ws() string {
	if h.WS != "" {
		return h.WS
	}
	return hyperliquidWS
}

// id is OpenBar's name for a Hyperliquid coin.
func (h Hyperliquid) id(coin string) string { return hyperliquidPrefix + coin + "USDC.P" }

// code is Hyperliquid's coin for an OpenBar market id. Coins are
// case-sensitive: kPEPE is not KPEPE.
func (h Hyperliquid) code(id string) string {
	c := strings.TrimSuffix(strings.TrimPrefix(id, hyperliquidPrefix), ".P")
	return strings.TrimSuffix(c, "USDC")
}

// call posts an /info request and reads its JSON answer into result.
func (h Hyperliquid) call(ctx context.Context, req, result any) error {
	body, err := json.Marshal(req)
	if err != nil {
		return err
	}
	client := h.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, h.rest()+"/info", bytes.NewReader(body))
	if err != nil {
		return err
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("User-Agent", "Mozilla/5.0")
	res, err := client.Do(r)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if err != nil {
		return err
	}
	if res.StatusCode != http.StatusOK {
		return &StatusError{Code: res.StatusCode, Text: fmt.Sprintf("%s: %.300s", res.Status, raw), RetryAfter: retryAfter(res.Header)}
	}
	return json.Unmarshal(raw, result)
}

// hyperliquidLengths are the bar sizes /info serves natively. 6h is grouped
// from 2h, like an exchange without that exact size.
func hyperliquidLengths() []string {
	return []string{"1m", "3m", "5m", "15m", "30m", "1h", "2h", "4h", "8h", "12h", "1d", "1w", "1M"}
}

// hyperliquidPing keeps a stream open: the server drops a connection that
// has sent nothing for a minute.
var hyperliquidPing = map[string]string{"method": "ping"}

// hyperliquidCandle is one row of a candleSnapshot answer and of a candle
// push. Prices and volume are strings; t is the open time in milliseconds.
type hyperliquidCandle struct {
	// The wire also carries "T", the bar's close time. encoding/json folds
	// "T" onto any field tagged "t", so give it its own field or it would
	// overwrite the open time.
	Open  int64  `json:"t"`
	Close int64  `json:"T"`
	O     string `json:"o"`
	H     string `json:"h"`
	L     string `json:"l"`
	C     string `json:"c"`
	V     string `json:"v"`
}

func (c hyperliquidCandle) bar() (Bar, error) {
	return ohlcv(c.Open, [5]string{c.O, c.H, c.L, c.C, c.V})
}

// Klines returns up to limit bars opening at or before end, oldest first.
// Hyperliquid keeps the last few thousand bars of each size; one request
// since a window wide enough for limit is all that is needed.
func (h Hyperliquid) Klines(ctx context.Context, symbol, interval string, end int64, limit int) ([]Bar, error) {
	if g, ok, err := groupingOf(interval, hyperliquidLengths(), time.UTC); err != nil || ok {
		if err != nil {
			return nil, err
		}
		return g.klines(ctx, h, symbol, end, limit, 1000)
	}
	iv, ok := ParseInterval(interval)
	if !ok {
		return nil, fmt.Errorf("no bars of %q", interval)
	}
	step := iv.Ms()
	stop := time.Now().UnixMilli() + step
	if end > 0 {
		// +1 keeps the bar opening exactly at end: the server drops rows
		// whose open is after endTime.
		stop = end + 1
	}
	start := stop - int64(limit+2)*step
	if start < 0 {
		start = 0
	}
	req := map[string]any{"type": "candleSnapshot", "req": map[string]any{
		"coin":      h.code(symbol),
		"interval":  interval,
		"startTime": start,
		"endTime":   stop,
	}}
	var rows []hyperliquidCandle
	if err := h.call(ctx, req, &rows); err != nil {
		return nil, fmt.Errorf("hyperliquid klines: %w", err)
	}
	bars := make([]Bar, 0, len(rows))
	for _, row := range rows {
		b, err := row.bar()
		if err != nil {
			return nil, fmt.Errorf("hyperliquid kline %d: %w", row.Open, err)
		}
		if end > 0 && b.T > end {
			continue
		}
		bars = append(bars, b)
	}
	if len(bars) > limit {
		bars = bars[len(bars)-limit:]
	}
	return bars, nil
}

// hyperliquidInstrument is one asset from /info's meta. Delisted coins stay
// in the answer but must not be offered in the search.
type hyperliquidInstrument struct {
	Name     string `json:"name"`
	Decimals int    `json:"szDecimals"`
	Delisted bool   `json:"isDelisted"`
}

// hyperliquidAssetCtx is the current day's context for one asset, in the
// same order as meta's universe. Its prices are strings and may be empty.
type hyperliquidAssetCtx struct {
	Funding   string `json:"funding"`
	PrevDayPx string `json:"prevDayPx"`
	MarkPx    string `json:"markPx"`
	MidPx     string `json:"midPx"`
	QuoteVol  string `json:"dayNtlVlm"`
}

// hyperliquidMetaSet is one perp dex's universe and its contexts. HIP-3
// builders such as xyz have their own dex, and their wire coins are prefixed
// ("xyz:XYZ100") so they stay distinct from first-dex symbols.
type hyperliquidMetaSet struct {
	Dex      string
	Universe []hyperliquidInstrument
	Contexts []hyperliquidAssetCtx
}

// hyperliquidSplitCoin separates a HIP-3 dex prefix from the asset name.
// First-dex coins have no prefix.
func hyperliquidSplitCoin(coin string) (dex, name string) {
	if i := strings.IndexByte(coin, ':'); i >= 0 {
		return coin[:i], coin[i+1:]
	}
	return "", coin
}

// hyperliquidCoin prefixes an asset with its dex unless the venue already
// returned the full coin.
func hyperliquidCoin(dex, name string) string {
	if dex == "" || strings.Contains(name, ":") {
		return name
	}
	return dex + ":" + name
}

// perpDexs lists the first perp dex ("") and every builder-deployed dex.
func (h Hyperliquid) perpDexs(ctx context.Context) ([]string, error) {
	var rows []json.RawMessage
	if err := h.call(ctx, map[string]any{"type": "perpDexs"}, &rows); err != nil {
		return nil, err
	}
	dexs := []string{""}
	for _, row := range rows {
		var d struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(row, &d); err != nil || d.Name == "" {
			continue
		}
		if !slices.Contains(dexs, d.Name) {
			dexs = append(dexs, d.Name)
		}
	}
	return dexs, nil
}

// perpMetas reads every perp dex, all at once: one after another, the ten
// builder dexes took six seconds where the first dex alone takes one. A
// failed builder dex must not hide the first dex's markets, so only the first
// dex is fatal.
func (h Hyperliquid) perpMetas(ctx context.Context) ([]hyperliquidMetaSet, error) {
	dexs, err := h.perpDexs(ctx)
	if err != nil {
		return nil, err
	}
	metas := make([]hyperliquidMetaSet, len(dexs))
	errs := make([]error, len(dexs))
	var wg sync.WaitGroup
	for i, dex := range dexs {
		wg.Go(func() {
			metas[i].Dex = dex
			metas[i].Universe, metas[i].Contexts, errs[i] = h.metaAndAssetCtxs(ctx, dex)
		})
	}
	wg.Wait()
	if errs[0] != nil {
		return nil, errs[0]
	}
	out := metas[:0]
	for i, m := range metas {
		if errs[i] == nil {
			out = append(out, m)
		}
	}
	return out, nil
}

// metaAndAssetCtxs reads one dex's universe and contexts together. The two
// arrays are index-aligned, as Hyperliquid documents.
func (h Hyperliquid) metaAndAssetCtxs(ctx context.Context, dex string) ([]hyperliquidInstrument, []hyperliquidAssetCtx, error) {
	req := map[string]any{"type": "metaAndAssetCtxs"}
	if dex != "" {
		req["dex"] = dex
	}
	var pair []json.RawMessage
	if err := h.call(ctx, req, &pair); err != nil {
		return nil, nil, err
	}
	if len(pair) != 2 {
		return nil, nil, fmt.Errorf("hyperliquid meta: %d parts", len(pair))
	}
	var m struct {
		Universe []hyperliquidInstrument `json:"universe"`
	}
	if err := json.Unmarshal(pair[0], &m); err != nil {
		return nil, nil, err
	}
	var ctxs []hyperliquidAssetCtx
	if err := json.Unmarshal(pair[1], &ctxs); err != nil {
		return nil, nil, err
	}
	return m.Universe, ctxs, nil
}

// hyperliquidTick is a perpetual's price step by Hyperliquid's rule: five
// significant figures, at most 6-szDecimals decimals, and a whole number
// always allowed (BTC 1, ETH 0.1, ATOM at 0.99 with szDecimals 2 0.0001).
func hyperliquidTick(px float64, szDecimals int) float64 {
	if math.IsNaN(px) || math.IsInf(px, 0) || px <= 0 {
		return 0
	}
	sig := math.Pow10(int(math.Floor(math.Log10(px))) - 4)
	return min(1, max(sig, math.Pow10(szDecimals-6)))
}

// Symbols lists the live perpetuals. With names, it looks each one up and
// fails the whole batch if a name is unknown, as the other feeds do.
func (h Hyperliquid) Symbols(ctx context.Context, names ...string) ([]Symbol, error) {
	metas, err := h.perpMetas(ctx)
	if err != nil {
		return nil, fmt.Errorf("hyperliquid symbols: %w", err)
	}
	syms := make([]Symbol, 0, len(metas))
	for _, meta := range metas {
		for i, a := range meta.Universe {
			if a.Delisted || strings.HasPrefix(a.Name, "@") {
				continue
			}
			coin := hyperliquidCoin(meta.Dex, a.Name)
			_, base := hyperliquidSplitCoin(coin)
			px := 0.0
			if i < len(meta.Contexts) {
				px, _ = strconv.ParseFloat(firstOf(meta.Contexts[i].MidPx, meta.Contexts[i].MarkPx, meta.Contexts[i].PrevDayPx), 64)
			}
			syms = append(syms, Symbol{
				Name:  h.id(coin),
				Base:  base,
				Quote: "USDC",
				Tick:  hyperliquidTick(px, a.Decimals),
			})
		}
	}
	if len(names) == 0 {
		return syms, nil
	}
	var out []Symbol
	for _, n := range names {
		coin := h.code(n)
		i := slices.IndexFunc(syms, func(s Symbol) bool { return s.Name == h.id(coin) || s.Name == n })
		if i < 0 {
			return nil, fmt.Errorf("hyperliquid: no %s", n)
		}
		out = append(out, syms[i])
	}
	return out, nil
}

func firstOf(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// Tickers returns the perpetuals traded in the last day, with their day's
// open, last price and USDC quote volume from the asset contexts.
func (h Hyperliquid) Tickers(ctx context.Context) ([]Ticker, error) {
	metas, err := h.perpMetas(ctx)
	if err != nil {
		return nil, fmt.Errorf("hyperliquid tickers: %w", err)
	}
	out := make([]Ticker, 0, len(metas))
	for _, meta := range metas {
		for i, a := range meta.Universe {
			if a.Delisted || strings.HasPrefix(a.Name, "@") || i >= len(meta.Contexts) {
				continue
			}
			c := meta.Contexts[i]
			last := firstOf(c.MidPx, c.MarkPx, c.PrevDayPx)
			if last == "" || c.PrevDayPx == "" || c.QuoteVol == "" {
				continue
			}
			t, err := ticker(h.id(hyperliquidCoin(meta.Dex, a.Name)), c.PrevDayPx, last, c.QuoteVol)
			if err != nil {
				return nil, err
			}
			if t.QuoteVolume > 0 {
				out = append(out, t)
			}
		}
	}
	return out, nil
}

// Funding reads the current rate and mark price from the asset contexts.
// Hyperliquid settles funding every hour on the hour.
func (h Hyperliquid) Funding(ctx context.Context, symbol string) (Funding, error) {
	coin := h.code(symbol)
	dex, name := hyperliquidSplitCoin(coin)
	universe, ctxs, err := h.metaAndAssetCtxs(ctx, dex)
	if err != nil {
		return Funding{}, fmt.Errorf("hyperliquid funding: %w", err)
	}
	i := slices.IndexFunc(universe, func(a hyperliquidInstrument) bool { return a.Name == coin || a.Name == name })
	if i < 0 || i >= len(ctxs) {
		return Funding{}, fmt.Errorf("hyperliquid funding: no %s", symbol)
	}
	var f Funding
	if f.Mark, err = strconv.ParseFloat(firstOf(ctxs[i].MarkPx, ctxs[i].MidPx), 64); err != nil {
		return Funding{}, fmt.Errorf("hyperliquid mark price %q", ctxs[i].MarkPx)
	}
	if f.Rate, err = strconv.ParseFloat(ctxs[i].Funding, 64); err != nil {
		return Funding{}, fmt.Errorf("hyperliquid funding rate %q", ctxs[i].Funding)
	}
	f.Next = time.Now().Truncate(time.Hour).Add(time.Hour).UnixMilli()
	f.Hours = 1
	return f, nil
}

// hyperliquidFrame is an inbound stream message. The subscribe ack and the
// pong have channels of their own and carry no market data.
type hyperliquidFrame struct {
	Channel string          `json:"channel"`
	Data    json.RawMessage `json:"data"`
}

func hyperliquidSubscribe(subscription any) any {
	return map[string]any{"method": "subscribe", "subscription": subscription}
}

// Stream follows a candle. A push is the bar so far, with no closed flag.
func (h Hyperliquid) Stream(ctx context.Context, symbol, interval string, fn func(bar Bar, closed bool, at int64)) error {
	if g, ok, err := groupingOf(interval, hyperliquidLengths(), time.UTC); err != nil || ok {
		if err != nil {
			return err
		}
		return g.stream(ctx, h, symbol, fn)
	}
	coin := h.code(symbol)
	sub := hyperliquidSubscribe(map[string]string{"type": "candle", "coin": coin, "interval": interval})
	err := subscribe(ctx, h.HTTP, h.ws(), []any{sub}, hyperliquidPing, func(data []byte) error {
		var m hyperliquidFrame
		if err := json.Unmarshal(data, &m); err != nil {
			return err
		}
		if m.Channel != "candle" {
			return nil
		}
		var c hyperliquidCandle
		if err := json.Unmarshal(m.Data, &c); err != nil {
			return err
		}
		bar, err := c.bar()
		if err != nil {
			return err
		}
		fn(bar, false, c.Open)
		return nil
	})
	return fmt.Errorf("hyperliquid stream: %w", err)
}

// Watch follows the last prices of symbols. Each coin's activeAssetCtx push
// carries the day's open and volume with the mid, as /info's contexts do.
func (h Hyperliquid) Watch(ctx context.Context, symbols []string, fn func(Ticker)) error {
	subs := make([]any, 0, len(symbols))
	for _, s := range symbols {
		subs = append(subs, hyperliquidSubscribe(map[string]string{"type": "activeAssetCtx", "coin": h.code(s)}))
	}
	err := subscribe(ctx, h.HTTP, h.ws(), subs, hyperliquidPing, func(data []byte) error {
		var m hyperliquidFrame
		if err := json.Unmarshal(data, &m); err != nil {
			return err
		}
		if m.Channel != "activeAssetCtx" {
			return nil
		}
		var pushed struct {
			Coin string              `json:"coin"`
			Ctx  hyperliquidAssetCtx `json:"ctx"`
		}
		if err := json.Unmarshal(m.Data, &pushed); err != nil {
			return err
		}
		c := pushed.Ctx
		last := firstOf(c.MidPx, c.MarkPx)
		if last == "" || c.PrevDayPx == "" || c.QuoteVol == "" {
			return nil
		}
		t, err := ticker(h.id(pushed.Coin), c.PrevDayPx, last, c.QuoteVol)
		if err == nil {
			fn(t)
		}
		return err
	})
	return fmt.Errorf("hyperliquid watch: %w", err)
}
