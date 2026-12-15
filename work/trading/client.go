package trading

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

type Client struct {
	cfg  Config
	http *http.Client
	host string
	now  func() time.Time

	// Coinbase International exchanges an ES256 JWT for a short-lived gateway
	// bearer token. It is cached per client and refreshed before expiry.
	cbIntToken    string
	cbIntTokenExp time.Time

	// Hyperliquid account queries must name the master account, not the API
	// wallet that signs. Resolved once from userRole and cached here.
	hlAccount string

	// Hyperliquid spot pairs are named BASE/USDC and use asset ids starting
	// at 10000. Cached like the perpetual metadata to avoid an /info call
	// for every order and cancel.
	hlSpotPairs map[string]hlSpotPair

	// Bybit rejects a signed request when the local clock drifts outside
	// recvWindow. The offset (server - local, ms) is refreshed from the public
	// /v5/market/time endpoint and reused until it goes stale.
	clockOffset atomic.Int64
	clockSynced atomic.Int64
}

func (c *Client) syncVenueClock(ctx context.Context, force bool) {
	timePath, isBinance := "", false
	switch c.cfg.Exchange {
	case Bybit:
		timePath = "/v5/market/time"
	case Binance:
		isBinance = true
		timePath = "/api/v3/time"
		if c.cfg.Market == Perpetual {
			timePath = "/fapi/v1/time"
		}
	default:
		return
	}
	local := c.now().UnixMilli()
	if !force {
		if synced := c.clockSynced.Load(); synced > 0 && local-synced < 5*60*1000 {
			return
		}
	}
	// Remember the attempt even when the public endpoint is unreachable so a
	// missing time route cannot add latency to every signed request.
	c.clockSynced.Store(local)
	short, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	r, e := http.NewRequestWithContext(short, "GET", c.host+timePath, nil)
	if e != nil {
		return
	}
	resp, e := c.http.Do(r)
	if e != nil {
		return
	}
	defer resp.Body.Close()
	b, e := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if e != nil {
		return
	}
	var v map[string]any
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	if d.Decode(&v) != nil {
		return
	}
	server := ""
	if isBinance {
		server = str(v, "serverTime")
	} else if str(v, "retCode") == "0" {
		server = str(obj(v["result"]), "time")
	}
	ms, e := strconv.ParseInt(server, 10, 64)
	if e != nil {
		return
	}
	now := c.now().UnixMilli()
	c.clockOffset.Store(ms - now)
	c.clockSynced.Store(now)
}

func NewClient(cfg Config, h *http.Client) (*Client, error) {
	if e := cfg.Validate(); e != nil {
		return nil, e
	}
	if h == nil {
		h = &http.Client{Timeout: 20 * time.Second}
	}
	copyHTTP := *h
	if copyHTTP.Timeout == 0 {
		copyHTTP.Timeout = 20 * time.Second
	}
	copyHTTP.CheckRedirect = func(*http.Request, []*http.Request) error { return errors.New("Exchange redirects are disabled") }
	host := "https://api.binance.com"
	switch cfg.Exchange {
	case Binance:
		if cfg.Market == Perpetual {
			host = "https://fapi.binance.com"
		}
		if cfg.Demo {
			if cfg.Market == Spot {
				host = "https://demo-api.binance.com"
			} else {
				host = "https://demo-fapi.binance.com"
			}
		}
	case OKX:
		host = "https://www.okx.com"
	case Bitget:
		host = "https://api.bitget.com"
	case Bybit:
		host = "https://api.bybit.com"
		if cfg.Demo {
			host = "https://api-testnet.bybit.com"
		}
	case Gate:
		host = "https://api.gateio.ws"
		if cfg.Demo {
			host = "https://api-testnet.gateapi.io"
		}
	case Hyperliquid:
		host = "https://api.hyperliquid.xyz"
		if cfg.Demo {
			host = "https://api.hyperliquid-testnet.xyz"
		}
	case Coinbase:
		host = "https://api.coinbase.com"
	case Kraken:
		host = "https://api.kraken.com"
	case CoinbaseInt:
		// Coinbase International Exchange uses a Deribit gateway at drb.coinbase.com.
		host = "https://drb.coinbase.com/api/v2"
	case KrakenFutures:
		host = "https://futures.kraken.com/derivatives/api"
		if cfg.Demo {
			host = "https://demo-futures.kraken.com/derivatives/api"
		}
	}
	return &Client{cfg: cfg, http: &copyHTTP, host: host, now: time.Now}, nil
}

func mac(secret, payload string) []byte {
	h := hmac.New(sha256.New, []byte(secret))
	_, _ = h.Write([]byte(payload))
	return h.Sum(nil)
}
func (c *Client) redact(s string) string {
	for _, secret := range []string{c.cfg.APIKey, c.cfg.Secret, c.cfg.Passphrase} {
		if secret != "" {
			s = strings.ReplaceAll(s, secret, "[redacted]")
		}
	}
	s = strings.Map(func(r rune) rune {
		if r < ' ' && r != '\t' {
			return ' '
		}
		return r
	}, s)
	if len(s) > 500 {
		s = s[:500]
	}
	return s
}

// cloneValues keeps each retry's signed URL independent of the caller's query.
func cloneValues(src url.Values) url.Values {
	dst := make(url.Values, len(src))
	for k, vs := range src {
		dst[k] = append([]string(nil), vs...)
	}
	return dst
}

func (c *Client) request(ctx context.Context, method, path string, q url.Values, body any, id string) (any, error) {
	if q == nil {
		q = url.Values{}
	}
	original := cloneValues(q)
	var raw []byte
	var e error
	if body != nil {
		raw, e = json.Marshal(body)
		if e != nil {
			return nil, e
		}
	}
	write := method != "GET"
	attempts := 1
	if !write {
		// Balance/order/position pages are read-only. A brief proxy or socket
		// failure should not blank the whole page; retry with a fresh signature.
		attempts = 3
	}
	var networkErr error
	timestampRetries := 0
	for attempt := 0; attempt < attempts; attempt++ {
		q := cloneValues(original)
		requestPath := path
		stamp := c.now().UTC()
		headers := http.Header{}
		headers.Set("Content-Type", "application/json")
		if c.cfg.Exchange == Binance {
			c.syncVenueClock(ctx, false)
			q.Set("timestamp", strconv.FormatInt(stamp.UnixMilli()+c.clockOffset.Load(), 10))
			q.Set("recvWindow", "5000")
			q.Set("signature", hex.EncodeToString(mac(c.cfg.Secret, q.Encode())))
			headers.Set("X-MBX-APIKEY", c.cfg.APIKey)
		}
		if len(q) > 0 {
			requestPath += "?" + q.Encode()
		}
		if c.cfg.Exchange == OKX {
			ts := stamp.Format("2006-01-02T15:04:05.000Z")
			headers.Set("OK-ACCESS-KEY", c.cfg.APIKey)
			headers.Set("OK-ACCESS-PASSPHRASE", c.cfg.Passphrase)
			headers.Set("OK-ACCESS-TIMESTAMP", ts)
			headers.Set("OK-ACCESS-SIGN", base64.StdEncoding.EncodeToString(mac(c.cfg.Secret, ts+method+requestPath+string(raw))))
			if c.cfg.Demo {
				headers.Set("x-simulated-trading", "1")
			}
		}
		if c.cfg.Exchange == Bitget {
			ts := strconv.FormatInt(stamp.UnixMilli(), 10)
			headers.Set("ACCESS-KEY", c.cfg.APIKey)
			headers.Set("ACCESS-PASSPHRASE", c.cfg.Passphrase)
			headers.Set("ACCESS-TIMESTAMP", ts)
			headers.Set("ACCESS-SIGN", base64.StdEncoding.EncodeToString(mac(c.cfg.Secret, ts+method+requestPath+string(raw))))
			headers.Set("locale", "en-US")
			if c.cfg.Demo {
				headers.Set("paptrading", "1")
			}
		}
		if c.cfg.Exchange == Bybit {
			// Bybit V5 signs timestamp + apiKey + recvWindow + (query for GET / JSON for POST).
			c.syncVenueClock(ctx, false)
			ts := strconv.FormatInt(stamp.UnixMilli()+c.clockOffset.Load(), 10)
			recv := "5000"
			payload := ts + c.cfg.APIKey + recv
			if method == "GET" {
				// Bybit V5 signs timestamp + apiKey + recvWindow + the raw
				// query string only. Including the API path (requestPath) here
				// produces a signature Bybit rejects for every private GET.
				payload += q.Encode()
			} else {
				payload += string(raw)
			}
			headers.Set("X-BAPI-API-KEY", c.cfg.APIKey)
			headers.Set("X-BAPI-TIMESTAMP", ts)
			headers.Set("X-BAPI-RECV-WINDOW", recv)
			headers.Set("X-BAPI-SIGN", hex.EncodeToString(mac(c.cfg.Secret, payload)))
		}
		if c.cfg.Exchange == Gate {
			// Gate V4 signs method + path + query + hex(SHA512(body)) + timestamp with HMAC-SHA512.
			// Gate's Timestamp header is in SECONDS; a millisecond value is rejected
			// as a >60s clock skew (found on a real account smoke test).
			ts := strconv.FormatInt(stamp.Unix(), 10)
			bodyHash := sha512.Sum512(raw)
			payload := method + "\n" + path + "\n" + q.Encode() + "\n" + hex.EncodeToString(bodyHash[:]) + "\n" + ts
			h := hmac.New(sha512.New, []byte(c.cfg.Secret))
			_, _ = h.Write([]byte(payload))
			headers.Set("KEY", c.cfg.APIKey)
			headers.Set("Timestamp", ts)
			headers.Set("SIGN", hex.EncodeToString(h.Sum(nil)))
			headers.Set("Accept", "application/json")
		}
		r, e := http.NewRequestWithContext(ctx, method, c.host+requestPath, bytes.NewReader(raw))
		if e != nil {
			return nil, errors.New("Could not construct exchange request")
		}
		r.Header = headers
		resp, e := c.http.Do(r)
		if e != nil {
			if write {
				return nil, &UnknownOutcome{ClientID: id}
			}
			networkErr = e
			if attempt+1 < attempts && ctx.Err() == nil {
				timer := time.NewTimer(time.Duration(attempt+1) * 150 * time.Millisecond)
				select {
				case <-ctx.Done():
					timer.Stop()
					return nil, fmt.Errorf("Exchange request cancelled on %s %s: %v", method, path, ctx.Err())
				case <-timer.C:
				}
				continue
			}
			break
		}
		defer resp.Body.Close()
		b, e := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024+1))
		if e != nil || len(b) > 4*1024*1024 {
			if write {
				return nil, &UnknownOutcome{ClientID: id}
			}
			return nil, errors.New("Invalid exchange response")
		}
		var result any
		d := json.NewDecoder(bytes.NewReader(b))
		d.UseNumber()
		e = d.Decode(&result)
		if e == nil {
			var extra any
			if d.Decode(&extra) != io.EOF {
				e = errors.New("Trailing response content")
			}
		}
		if e != nil {
			if write {
				return nil, &UnknownOutcome{ClientID: id}
			}
			return nil, fmt.Errorf("Exchange returned HTTP %d with an invalid JSON response", resp.StatusCode)
		}
		if _, ok := result.([]any); !ok {
			if m, ok := result.(map[string]any); !ok || len(m) == 0 {
				if write {
					return nil, &UnknownOutcome{ClientID: id}
				}
				return nil, errors.New("Invalid exchange response shape")
			}
		}
		m, _ := result.(map[string]any)
		code := str(m, "code")
		failed := resp.StatusCode < 200 || resp.StatusCode >= 300
		switch c.cfg.Exchange {
		case Binance:
			failed = failed || strings.HasPrefix(code, "-")
		case Bitget:
			failed = failed || code != "00000"
		case Bybit:
			// Bybit returns retCode inside every response, including errors.
			if rc := str(m, "retCode"); rc != "" && rc != "0" {
				code = rc
				failed = true
			}
		case Gate:
			// Gate errors carry a label/message instead of a numeric code.
			if !failed {
				code = str(m, "label")
				failed = code != ""
			}
		default:
			failed = failed || code != "0"
		}
		if failed {
			staleClock := (c.cfg.Exchange == Bybit && code == "10002") ||
				(c.cfg.Exchange == Binance && code == "-1021")
			if staleClock && timestampRetries < 2 {
				// Timestamp rejection means the venue never accepted the
				// order; it is safe to re-sign with the corrected clock.
				// Restart the attempt loop without treating this as a
				// network replay: a write is retried only after an explicit
				// venue-side timestamp rejection.
				resp.Body.Close()
				timestampRetries++
				c.syncVenueClock(ctx, true)
				attempt = -1
				continue
			}
			if write && (resp.StatusCode >= 500 || code == "-1007" || code == "40010" || code == "40725" || code == "45001" || code == "50004") {
				return nil, &UnknownOutcome{ClientID: id}
			}
			if code == "" {
				code = strconv.Itoa(resp.StatusCode)
			}
			msg := firstText(m, "msg", "retMsg", "message")
			if msg == "" {
				msg = "Exchange rejected request"
			}
			return nil, &APIError{Exchange: c.cfg.Exchange, Code: c.redact(code), Message: c.redact(msg)}
		}
		if c.cfg.Exchange == Binance {
			return result, nil
		}
		if c.cfg.Exchange == Gate {
			return result, nil
		}
		data := m["data"]
		if c.cfg.Exchange == Bybit {
			data = m["result"]
		}
		if data == nil {
			if c.cfg.Exchange == Bitget && method == "POST" && strings.HasPrefix(path, "/api/v3/trade/cancel-strategy-order") {
				return nil, nil
			}
			if write {
				return nil, &UnknownOutcome{ClientID: id}
			}
			return nil, errors.New("Exchange response is missing data")
		}
		if c.cfg.Exchange == OKX {
			for _, row := range rows(data) {
				if s := str(row, "sCode"); s != "" && s != "0" {
					if write && s == "50004" {
						return nil, &UnknownOutcome{ClientID: id}
					}
					return nil, &APIError{Exchange: c.cfg.Exchange, Code: c.redact(s), Message: c.redact(str(row, "sMsg"))}
				}
			}
		}
		return data, nil
	}
	cause := "unknown network error"
	if networkErr != nil {
		cause = c.redact(networkErr.Error())
	}
	return nil, fmt.Errorf("Exchange request failed on %s %s: %s; check connection, proxy and API permissions", method, path, cause)
}

func str(m map[string]any, k string) string {
	switch v := m[k].(type) {
	case string:
		return v
	case json.Number:
		return string(v)
	case bool:
		return strconv.FormatBool(v)
	}
	return ""
}

// firstText returns the first non-empty field among keys. Exchanges name the
// order creation time differently, so history parsing tries them in order.
func firstText(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v := str(m, k); v != "" && v != "0" {
			return v
		}
	}
	return ""
}

// parseOrderTime accepts the timestamp shapes used by the adapters: integer
// or fractional epoch seconds (Gate), epoch milliseconds, and RFC3339. Values
// below 1e11 are seconds; current millisecond timestamps are above 1e12.
func parseOrderTime(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	if ms, err := strconv.ParseInt(s, 10, 64); err == nil && ms > 0 {
		if ms < 1e11 {
			return time.Unix(ms, 0), true
		}
		return time.UnixMilli(ms), true
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil && f > 0 {
		if f < 1e11 {
			sec := int64(f)
			ns := int64((f - float64(sec)) * 1e9)
			if ns < 0 {
				ns = 0
			}
			if ns >= 1e9 {
				ns = 1e9 - 1
			}
			return time.Unix(sec, ns), true
		}
		return time.UnixMilli(int64(f)), true
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, true
	}
	return time.Time{}, false
}

// OrderTimeText renders an exchange timestamp as a local date-time. It
// returns "—" when absent, so the history table stays aligned.
func OrderTimeText(raw string) string {
	if raw == "" {
		return "—"
	}
	if t, ok := parseOrderTime(raw); ok {
		return t.Local().Format("2006-01-02 15:04:05")
	}
	return raw
}

// DisplayPrice is the price shown in the order tables. Market orders carry no
// limit price on the wire; the number a reader wants is the actual average
// fill, which every adapter keeps in AvgPrice. A zero or empty limit price
// must fall back to it instead of leaving the cell blank.
func DisplayPrice(o Order) string {
	if positive(o.Price) {
		return o.Price
	}
	if positive(o.AvgPrice) {
		return o.AvgPrice
	}
	return ""
}

// OrderTimeCompact is the compact form used in tight table columns: month-day
// and time without the year. The full timestamp stays available in a tooltip.
func OrderTimeCompact(raw string) string {
	if raw == "" {
		return "—"
	}
	if t, ok := parseOrderTime(raw); ok {
		return t.Local().Format("01-02 15:04:05")
	}
	return raw
}

// OrderTimeValue returns the epoch milliseconds used to sort fills chronologically.
// Unparseable or missing timestamps sort last, in their original order.
func OrderTimeValue(raw string) int64 {
	if t, ok := parseOrderTime(raw); ok {
		return t.UnixMilli()
	}
	return 0
}
func obj(v any) map[string]any { m, _ := v.(map[string]any); return m }
func rows(v any) []map[string]any {
	a, _ := v.([]any)
	out := make([]map[string]any, 0, len(a))
	for _, v := range a {
		if m, ok := v.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}
func first(v any) map[string]any {
	if a := rows(v); len(a) > 0 {
		return a[0]
	}
	return obj(v)
}
func values(kv ...string) url.Values {
	v := url.Values{}
	for i := 0; i+1 < len(kv); i += 2 {
		if kv[i+1] != "" {
			v.Set(kv[i], kv[i+1])
		}
	}
	return v
}
func closeSide(p Position) string {
	if p.Side == "short" {
		return "buy"
	}
	return "sell"
}

func queryRows(v any) ([]map[string]any, error) {
	a, ok := v.([]any)
	if !ok {
		return nil, errors.New("Expected an exchange response list")
	}
	out := make([]map[string]any, 0, len(a))
	for _, v := range a {
		r, ok := v.(map[string]any)
		if !ok {
			return nil, errors.New("Invalid exchange response row")
		}
		out = append(out, r)
	}
	return out, nil
}
func objectRows(v any, key string) ([]map[string]any, error) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("Expected an exchange response object")
	}
	return queryRows(m[key])
}
func (c *Client) acknowledged(v any, idKey, clientKey, id string, clientOnly bool) (map[string]any, error) {
	r := first(v)
	if str(r, idKey) == "" && (!clientOnly || str(r, clientKey) != id) {
		return nil, &UnknownOutcome{ClientID: id}
	}
	if got := str(r, clientKey); got != "" && got != id {
		return nil, &UnknownOutcome{ClientID: id}
	}
	return r, nil
}

func (c *Client) Balances(ctx context.Context) ([]Balance, error) {
	switch c.cfg.Exchange {
	case Binance:
		return c.binanceBalances(ctx)
	case OKX:
		return c.okxBalances(ctx)
	case Bybit:
		return c.bybitBalances(ctx)
	case Gate:
		return c.gateBalances(ctx)
	case Hyperliquid:
		return c.hlBalances(ctx)
	case Coinbase:
		return c.coinbaseBalances(ctx)
	case Kraken:
		return c.krakenBalances(ctx)
	case CoinbaseInt:
		return c.coinbaseIntBalances(ctx)
	case KrakenFutures:
		return c.krakenFuturesBalances(ctx)
	default:
		if c.cfg.AccountMode == "unified" {
			return c.utaBalances(ctx)
		}
		return c.bitgetBalances(ctx)
	}
}
func (c *Client) Orders(ctx context.Context, symbol string, history bool) ([]Order, error) {
	// A blank symbol means every instrument the venue will return.
	if symbol != "" {
		if e := c.validateSymbol(symbol); e != nil {
			return nil, e
		}
	}
	switch c.cfg.Exchange {
	case Binance:
		return c.binanceOrders(ctx, symbol, history)
	case OKX:
		return c.okxOrders(ctx, symbol, history)
	case Bybit:
		return c.bybitOrders(ctx, symbol, history)
	case Gate:
		return c.gateOrders(ctx, symbol, history)
	case Hyperliquid:
		return c.hlOrders(ctx, symbol, history)
	case Coinbase:
		return c.coinbaseOrders(ctx, symbol, history)
	case Kraken:
		return c.krakenOrders(ctx, symbol, history)
	case CoinbaseInt:
		return c.coinbaseIntOrders(ctx, symbol, history)
	case KrakenFutures:
		return c.krakenFuturesOrders(ctx, symbol, history)
	default:
		if c.cfg.AccountMode == "unified" {
			return c.utaOrders(ctx, symbol, history)
		}
		return c.bitgetOrders(ctx, symbol, history)
	}
}
func (c *Client) Positions(ctx context.Context, symbol string) ([]Position, error) {
	if c.cfg.Market == Spot {
		return []Position{}, nil
	}
	if symbol != "" {
		if e := c.validateSymbol(symbol); e != nil {
			return nil, e
		}
	}
	switch c.cfg.Exchange {
	case Binance:
		return c.binancePositions(ctx, symbol)
	case OKX:
		return c.okxPositions(ctx, symbol)
	case Bybit:
		return c.bybitPositions(ctx, symbol)
	case Gate:
		return c.gatePositions(ctx, symbol)
	case Hyperliquid:
		return c.hlPositions(ctx, symbol)
	case Coinbase:
		return c.coinbasePositions(ctx, symbol)
	case Kraken:
		return c.krakenPositions(ctx, symbol)
	case CoinbaseInt:
		return c.coinbaseIntPositions(ctx, symbol)
	case KrakenFutures:
		return c.krakenFuturesPositions(ctx, symbol)
	default:
		if c.cfg.AccountMode == "unified" {
			return c.utaPositions(ctx, symbol)
		}
		return c.bitgetPositions(ctx, symbol)
	}
}
func (c *Client) Cancel(ctx context.Context, o Order) error {
	if e := c.validateSymbol(o.Symbol); e != nil {
		return e
	}
	if o.ID == "" && o.ClientID == "" {
		return errors.New("Order ID or client ID is required")
	}
	if len(o.ID) > 100 || len(o.ClientID) > 100 {
		return errors.New("Invalid order ID")
	}
	switch c.cfg.Exchange {
	case Binance:
		return c.binanceCancel(ctx, o)
	case OKX:
		return c.okxCancel(ctx, o)
	case Bybit:
		return c.bybitCancel(ctx, o)
	case Gate:
		return c.gateCancel(ctx, o)
	case Hyperliquid:
		return c.hlCancel(ctx, o)
	case Coinbase:
		return c.coinbaseCancel(ctx, o)
	case Kraken:
		return c.krakenCancel(ctx, o)
	case CoinbaseInt:
		return c.coinbaseIntCancel(ctx, o)
	case KrakenFutures:
		return c.krakenFuturesCancel(ctx, o)
	default:
		if c.cfg.AccountMode == "unified" {
			return c.utaCancel(ctx, o)
		}
		return c.bitgetCancel(ctx, o)
	}
}
