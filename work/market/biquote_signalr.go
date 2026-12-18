package market

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

// biquote's ticks come over SignalR, its JSON protocol on a WebSocket: the
// negotiate hands out a token, a handshake opens the record stream, and the
// records that follow are one JSON object each, separated by 0x1e. The hub
// pushes ReceiveTick; Subscribe and SubscribeCandles ask for it. The REST API
// stays as the floor, asked only while the socket is down: biquote's terms,
// and its own documentation, ask not to be polled.

// biquoteFresh is how old a pushed tick may be and still be the open bar's
// close: a closed market's last quote is pushed again every few seconds, hours
// after it was made, and it would price the open bar away from the feed's own.
const biquoteFresh = 2 * time.Minute

const (
	bqRecord    = 0x1e             // SignalR's record separator
	bqPing      = 15 * time.Second // how often the socket is told we are here
	bqSilent    = 45 * time.Second // nothing heard for this long: the socket is dead
	bqHandshake = 10 * time.Second
)

// bqHub is biquote's tick hub: the socket, the subscriptions, and the ticks it
// pushes, reconnected for as long as its context lives. up says whether the
// subscriptions are in: it is what the REST floor is asked by.
type bqHub struct {
	ctx      context.Context
	stop     context.CancelFunc
	base     string
	client   *http.Client
	codes    []string
	interval string

	ticks       chan biquoteTick
	up          atomic.Bool
	invocations atomic.Int64

	wmu  sync.Mutex // one write to the socket at a time
	mu   sync.Mutex // conn, set while a session is up
	conn *websocket.Conn
}

// hub connects to biquote's hub, subscribing to the markets' codes, and to
// their candles of interval where interval is not "". It returns at once: the
// socket is opened, and reopened, on its own.
func (b Biquote) hub(ctx context.Context, codes []string, interval string) *bqHub {
	c := b.HTTP
	if c == nil {
		c = http.DefaultClient
	}
	hctx, stop := context.WithCancel(ctx)
	h := &bqHub{
		ctx: hctx, stop: stop, base: b.base(), client: c,
		codes: codes, interval: interval, ticks: make(chan biquoteTick, 64),
	}
	go h.run()
	return h
}

// run keeps a session up: one connection after another, backing off while the
// hub does not answer.
func (h *bqHub) run() {
	backoff := time.Second
	for h.ctx.Err() == nil {
		connected := h.session()
		h.up.Store(false)
		wait := backoff
		if connected {
			wait, backoff = time.Second, time.Second
		} else if backoff < 10*time.Second {
			if backoff *= 2; backoff > 10*time.Second {
				backoff = 10 * time.Second
			}
		}
		select {
		case <-h.ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// session is one socket's life: the handshake, the subscriptions, and the
// records until it fails. It reports whether the socket was ever connected.
func (h *bqHub) session() bool {
	conn, err := h.dial()
	if err != nil {
		return false
	}
	defer conn.Close(websocket.StatusNormalClosure, "")
	h.mu.Lock()
	h.conn = conn
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		if h.conn == conn {
			h.conn = nil
		}
		h.mu.Unlock()
	}()

	if err := h.write(conn, map[string]any{"protocol": "json", "version": 1}); err != nil {
		return false
	}
	// The hub answers the handshake with an empty object, and takes nothing
	// else until it has.
	hctx, cancel := context.WithTimeout(h.ctx, bqHandshake)
	_, data, err := conn.Read(hctx)
	cancel()
	if err != nil || !bytes.Contains(data, []byte("{}")) {
		return false
	}

	// A new socket holds no subscription: each one asks again.
	if h.interval != "" {
		h.invoke(conn, "SubscribeCandles", h.codes, h.interval)
	}
	if err := h.invoke(conn, "Subscribe", h.codes); err != nil {
		return false
	}
	h.up.Store(true)
	defer h.up.Store(false)

	ctx, cancel := context.WithCancel(h.ctx)
	defer cancel()
	var heard atomic.Int64
	heard.Store(time.Now().UnixNano())
	go h.keepalive(conn, ctx, &heard)

	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return true
		}
		heard.Store(time.Now().UnixNano())
		for _, rec := range bytes.Split(data, []byte{bqRecord}) {
			if len(bytes.TrimSpace(rec)) > 0 {
				h.receive(rec)
			}
		}
	}
}

// keepalive tells the hub the socket is wanted, and ends it when nothing has
// been heard for longer than any ping would leave it.
func (h *bqHub) keepalive(conn *websocket.Conn, ctx context.Context, heard *atomic.Int64) {
	t := time.NewTicker(bqPing)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if time.Since(time.Unix(0, heard.Load())) > bqSilent {
			conn.Close(websocket.StatusGoingAway, "silent")
			return
		}
		if err := h.write(conn, map[string]any{"type": 6}); err != nil {
			return
		}
	}
}

// receive takes one record: the hub's tick, its ping, or what it says and we
// have no use for.
func (h *bqHub) receive(rec []byte) {
	var m struct {
		Type      int               `json:"type"`
		Target    string            `json:"target"`
		Arguments []json.RawMessage `json:"arguments"`
	}
	if json.Unmarshal(rec, &m) != nil || m.Type != 1 || m.Target != "ReceiveTick" || len(m.Arguments) == 0 {
		return
	}
	var t biquoteTick
	if json.Unmarshal(m.Arguments[0], &t) != nil {
		return
	}
	select {
	case h.ticks <- t:
	default: // a stalled reader drops a tick, the next one is just as good
	}
}

// invoke asks the hub for something: its method, and the arguments it takes.
func (h *bqHub) invoke(conn *websocket.Conn, target string, args ...any) error {
	return h.write(conn, map[string]any{
		"type": 1, "invocationId": strconv.FormatInt(h.invocations.Add(1), 10),
		"target": target, "arguments": args,
	})
}

// write sends one record: the value as JSON, and the separator after it.
func (h *bqHub) write(conn *websocket.Conn, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	data = append(data, bqRecord)
	ctx, cancel := context.WithTimeout(h.ctx, bqHandshake)
	defer cancel()
	h.wmu.Lock()
	defer h.wmu.Unlock()
	return conn.Write(ctx, websocket.MessageText, data)
}

// dial negotiates a connection and opens its socket.
func (h *bqHub) dial() (*websocket.Conn, error) {
	token, err := h.negotiate()
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(h.base + "/hubs/tick")
	if err != nil {
		return nil, fmt.Errorf("biquote hub: %w", err)
	}
	switch u.Scheme {
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	}
	q := u.Query()
	q.Set("id", token)
	u.RawQuery = q.Encode()
	ctx, cancel := context.WithTimeout(h.ctx, bqHandshake)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, u.String(), &websocket.DialOptions{HTTPClient: h.client})
	if err != nil {
		return nil, fmt.Errorf("biquote hub: %w", err)
	}
	conn.SetReadLimit(1 << 20)
	return conn, nil
}

// negotiate asks for a connection's token: negotiateVersion 1's, or the plain
// connection id an older hub hands out.
func (h *bqHub) negotiate() (string, error) {
	req, err := http.NewRequestWithContext(h.ctx, http.MethodPost, h.base+"/hubs/tick/negotiate?negotiateVersion=1", nil)
	if err != nil {
		return "", fmt.Errorf("biquote hub: %w", err)
	}
	res, err := h.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("biquote hub: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(res.Body, 200))
		return "", fmt.Errorf("biquote hub: %s: %s", res.Status, body)
	}
	var r struct {
		ConnectionID    string `json:"connectionId"`
		ConnectionToken string `json:"connectionToken"`
	}
	if err := json.NewDecoder(res.Body).Decode(&r); err != nil {
		return "", fmt.Errorf("biquote hub: %w", err)
	}
	if r.ConnectionToken != "" {
		return r.ConnectionToken, nil
	}
	if r.ConnectionID != "" {
		return r.ConnectionID, nil
	}
	return "", fmt.Errorf("biquote hub: no connection was handed out")
}

// Stop ends the hub: its context, and the socket with it.
func (h *bqHub) Stop() {
	h.stop()
	h.mu.Lock()
	conn := h.conn
	h.mu.Unlock()
	if conn != nil {
		conn.Close(websocket.StatusNormalClosure, "")
	}
}

// Watch follows the markets' mid prices: the hub's ticks, and the REST API's
// answer as a floor while the socket is down.
func (b Biquote) Watch(ctx context.Context, symbols []string, fn func(Ticker)) error {
	codes := make([]string, 0, len(symbols))
	for _, s := range symbols {
		code, err := biquoteCode(s)
		if err != nil {
			return err
		}
		codes = append(codes, code)
	}
	hub := b.hub(ctx, codes, "")
	defer hub.Stop()
	if ticks, err := b.Quotes(ctx, symbols); err == nil { // priced at once, not in five seconds
		for _, t := range ticks {
			fn(t)
		}
	}
	rest := time.NewTicker(b.every(biquoteRest))
	defer rest.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case t := <-hub.ticks:
			fn(t.ticker())
		case <-rest.C:
			if hub.up.Load() {
				continue // the hub carries the prices: no poll while it does
			}
			if ticks, err := b.Quotes(ctx, symbols); err == nil {
				for _, t := range ticks {
					fn(t)
				}
			}
		}
	}
}

// Stream follows the newest bar of interval from the hub's ticks: each tick
// is the open bar's close, its high and its low, and the first tick of a new
// window closes the bar before it, as biquote's own candles close.
func (b Biquote) Stream(ctx context.Context, symbol, interval string, fn func(bar Bar, closed bool, at int64)) error {
	if g, ok := spotDay(symbol); ok && interval == "1d" {
		return g.stream(ctx, b, symbol, fn) // the day's hours from 18:00 in New York
	}
	if g, ok, err := groupingOf(interval, biquoteLengths, time.UTC); err != nil || ok {
		if err != nil {
			return err
		}
		return g.stream(ctx, b, symbol, fn) // its base's ticks, grouped
	}
	code, err := biquoteCode(symbol)
	if err != nil {
		return err
	}
	iv, ok := ParseInterval(interval)
	if !ok {
		return fmt.Errorf("biquote: no bars of %q", interval)
	}
	seed, err := b.ohlc(ctx, code, interval, 0, 1) // the open bar so far
	if err != nil {
		return fmt.Errorf("biquote stream: %w", err)
	}
	var cur Bar
	if len(seed) > 0 {
		cur = seed[len(seed)-1]
		fn(cur, false, time.Now().UnixMilli()) // the bar as it stands, before any tick
	}
	hub := b.hub(ctx, []string{code}, "")
	defer hub.Stop()
	rest := time.NewTicker(b.every(biquoteRest)) // the feed's own bar, a floor under a dropped socket
	defer rest.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-rest.C:
			if hub.up.Load() {
				continue // the ticks carry the bar: no poll while they come
			}
			bars, err := b.ohlc(ctx, code, interval, 0, 1)
			if err != nil || len(bars) == 0 {
				continue
			}
			nb := bars[len(bars)-1]
			if nb.T < cur.T {
				continue // the feed's open bar closes before the ticks' one: stale
			}
			if nb.T > cur.T && cur.T != 0 {
				fn(cur, true, time.Now().UnixMilli())
			}
			cur = nb // biquote's open bar is the whole of the ticks, ours is a part
			fn(cur, false, time.Now().UnixMilli())
		case t := <-hub.ticks:
			p := t.price()
			if t.Symbol != code || p <= 0 {
				continue
			}
			at := t.at()
			if at == 0 {
				at = time.Now().UnixMilli()
			}
			if time.Since(time.UnixMilli(at)) > biquoteFresh {
				continue // a dead quote pushed again
			}
			if k := iv.bucket(at, time.UTC, false); k > cur.T { // a new window
				if cur.T != 0 {
					fn(cur, true, at)
				}
				cur = Bar{T: k, O: p, H: p, L: p, C: p}
			} else if k < cur.T {
				continue // older than the open bar: it was priced already
			}
			cur.C = p
			if p > cur.H || cur.H == 0 {
				cur.H = p
			}
			if p < cur.L || cur.L == 0 {
				cur.L = p
			}
			cur.V++ // a tick is one of the count a bar's volume is on this feed
			fn(cur, false, at)
		}
	}
}
