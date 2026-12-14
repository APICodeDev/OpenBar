package trading

// Coinbase International Exchange adapter. This is a separate platform from
// Coinbase Advanced Trade (spot): a Deribit-style JSON-RPC gateway where a
// short-lived ES256 JWT is exchanged for a bearer token, and private calls
// are GETs carrying query parameters. It serves perpetual contracts only.

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// coinbaseIntJWT builds the CDP JWT used to authenticate against the gateway.
// It accepts both PEM EC (ES256) and base64 Ed25519 (EdDSA) keys and omits the
// uri claim on the auth call (the gateway derives the audience from iss/sub).
func coinbaseIntJWT(cfg Config, now time.Time) (string, error) {
	key, e := parseCoinbaseKey(cfg.Secret)
	if e != nil {
		return "", e
	}
	// Coinbase now issues CDP Ed25519 keys for the derivatives gateway too.
	if key.ed != nil {
		nonce := make([]byte, 12)
		if _, e := rand.Read(nonce); e != nil {
			return "", e
		}
		header := map[string]any{"alg": "EdDSA", "kid": cfg.APIKey, "typ": "JWT", "nonce": cbB64(nonce)}
		payload := map[string]any{
			"sub": cfg.APIKey, "iss": "cdp", "aud": []string{"cdp_service"},
			"nbf": now.Unix(), "exp": now.Add(2 * time.Minute).Unix(),
		}
		h, _ := json.Marshal(header)
		p, _ := json.Marshal(payload)
		unsigned := cbB64(h) + "." + cbB64(p)
		return unsigned + "." + cbB64(ed25519.Sign(key.ed, []byte(unsigned))), nil
	}
	header := map[string]string{"alg": "ES256", "kid": cfg.APIKey, "typ": "JWT"}
	payload := map[string]any{
		"sub": cfg.APIKey, "iss": "coinbase-cloud", "aud": "retail_rest_api_proxy",
		"nbf": now.Add(-30 * time.Second).Unix(), "exp": now.Add(2 * time.Minute).Unix(),
		"iat": now.Unix(),
	}
	h, _ := json.Marshal(header)
	p, _ := json.Marshal(payload)
	unsigned := cbB64(h) + "." + cbB64(p)
	return jwtSign(unsigned, key.ec)
}

// coinbaseIntAuth exchanges the JWT for a bearer token, caching it until 80%
// of its lifetime elapses. Writes and reads share the token; a fresh JWT is
// minted on every refresh.
func (c *Client) coinbaseIntAuth(ctx context.Context) error {
	now := c.now()
	if c.cbIntToken != "" && now.Before(c.cbIntTokenExp) {
		return nil
	}
	token, e := coinbaseIntJWT(c.cfg, now)
	if e != nil {
		return e
	}
	body := map[string]any{"jsonrpc": "2.0", "id": 1, "method": "public/auth", "params": map[string]any{
		"grant_type": "coinbase_cdp", "token": token,
	}}
	raw, _ := json.Marshal(body)
	r, e := http.NewRequestWithContext(ctx, "POST", c.host+"/public/auth", bytes.NewReader(raw))
	if e != nil {
		return errors.New("Could not construct Coinbase International auth request")
	}
	r.Header.Set("Content-Type", "application/json")
	resp, e := c.http.Do(r)
	if e != nil {
		return fmt.Errorf("Coinbase International auth failed: %v", e)
	}
	defer resp.Body.Close()
	b, e := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if e != nil {
		return errors.New("Invalid Coinbase International auth response")
	}
	var out struct {
		Result struct {
			AccessToken string `json:"access_token"`
			ExpiresIn   int64  `json:"expires_in"`
		} `json:"result"`
		Error map[string]any `json:"error"`
	}
	if json.Unmarshal(b, &out) != nil {
		return &APIError{Exchange: CoinbaseInt, Code: strconv.Itoa(resp.StatusCode), Message: c.redact(string(b))}
	}
	if len(out.Error) > 0 {
		return &APIError{Exchange: CoinbaseInt, Code: str(out.Error, "code"), Message: c.redact(firstText(out.Error, "message"))}
	}
	if out.Result.AccessToken == "" || out.Result.ExpiresIn <= 0 {
		return errors.New("Coinbase International auth returned no access token")
	}
	c.cbIntToken = out.Result.AccessToken
	// Refresh at 80% of the venue lifetime, with a small floor.
	lifetime := time.Duration(out.Result.ExpiresIn) * time.Second
	c.cbIntTokenExp = now.Add(lifetime * 80 / 100)
	return nil
}

// coinbaseIntRequest performs a private JSON-RPC GET call with the gateway
// bearer token. The result object (or list) is returned on success.
func (c *Client) coinbaseIntRequest(ctx context.Context, method string, q url.Values, id string) (any, error) {
	if e := c.coinbaseIntAuth(ctx); e != nil {
		return nil, e
	}
	u := c.host + "/private/" + method
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	r, e := http.NewRequestWithContext(ctx, "GET", u, nil)
	if e != nil {
		return nil, errors.New("Could not construct Coinbase International request")
	}
	r.Header.Set("Authorization", "Bearer "+c.cbIntToken)
	r.Header.Set("Content-Type", "application/json")
	resp, e := c.http.Do(r)
	if e != nil {
		if method == "buy" || method == "sell" || method == "cancel" {
			return nil, &UnknownOutcome{ClientID: id}
		}
		return nil, fmt.Errorf("Coinbase International request failed: %v", e)
	}
	defer resp.Body.Close()
	b, e := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024+1))
	if e != nil || len(b) > 4*1024*1024 {
		if method == "buy" || method == "sell" || method == "cancel" {
			return nil, &UnknownOutcome{ClientID: id}
		}
		return nil, errors.New("Invalid Coinbase International response")
	}
	var m map[string]any
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	if d.Decode(&m) != nil || len(m) == 0 {
		if method == "buy" || method == "sell" || method == "cancel" {
			return nil, &UnknownOutcome{ClientID: id}
		}
		return nil, errors.New("Invalid Coinbase International response")
	}
	if errObj := obj(m["error"]); len(errObj) > 0 {
		code := str(errObj, "code")
		if code == "10004" || code == "10005" { // rate/timeout shaped failures
			return nil, fmt.Errorf("Coinbase International error %s: %s", code, firstText(errObj, "message"))
		}
		return nil, &APIError{Exchange: CoinbaseInt, Code: code, Message: c.redact(firstText(errObj, "message"))}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if resp.StatusCode >= 500 && (method == "buy" || method == "sell" || method == "cancel") {
			return nil, &UnknownOutcome{ClientID: id}
		}
		return nil, &APIError{Exchange: CoinbaseInt, Code: strconv.Itoa(resp.StatusCode), Message: c.redact(firstText(m, "message"))}
	}
	result, ok := m["result"]
	if !ok {
		if method == "buy" || method == "sell" || method == "cancel" {
			return nil, &UnknownOutcome{ClientID: id}
		}
		return nil, errors.New("Coinbase International response is missing result")
	}
	return result, nil
}

func coinbaseIntSide(s string) string {
	if strings.EqualFold(s, "buy") {
		return "buy"
	}
	return "sell"
}

// coinbaseIntLinear reports whether the instrument is USDC-settled. The
// Deribit gateway takes linear futures/perpetuals amounts in base coins and
// inverse contracts amounts in USD, so the conversion direction differs.
func coinbaseIntLinear(symbol string) bool {
	s := strings.ToUpper(symbol)
	return strings.Contains(s, "_USDC-") || strings.HasSuffix(s, "_USDC-PERPETUAL")
}

// coinbaseIntWireAmount converts OpenBar's base-unit order size into the unit
// expected by the gateway: USD for inverse contracts, base coins for USDC
// linear contracts. Quote-unit callers speak the venue's quote currency; an
// unknown price falls back to the caller's value so a network hiccup can never
// silently double-size an order.
func (c *Client) coinbaseIntWireAmount(ctx context.Context, r OrderRequest) string {
	linear := coinbaseIntLinear(r.Symbol)
	quote := strings.EqualFold(r.QuantityUnit, "quote") || strings.EqualFold(r.QuantityUnit, "usd")
	if linear && !quote {
		return r.Amount
	}
	if !linear && quote {
		return r.Amount
	}
	px := strings.TrimSpace(r.Price)
	if !number(px) {
		raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "public/ticker", "params": map[string]any{"instrument_name": r.Symbol}})
		req, e := http.NewRequestWithContext(ctx, "POST", c.host+"/public/ticker", bytes.NewReader(raw))
		if e == nil {
			req.Header.Set("Content-Type", "application/json")
			resp, e := c.http.Do(req)
			if e == nil {
				b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
				resp.Body.Close()
				var out map[string]any
				if json.Unmarshal(b, &out) == nil {
					px = firstText(obj(out["result"]), "mark_price", "last_price", "index_price")
				}
			}
		}
	}
	if number(px) && number(r.Amount) {
		p, _ := strconv.ParseFloat(px, 64)
		a, _ := strconv.ParseFloat(r.Amount, 64)
		if p > 0 && a > 0 {
			if linear {
				return strconv.FormatFloat(a/p, 'f', 8, 64)
			}
			return strconv.FormatFloat(a*p, 'f', 2, 64)
		}
	}
	return r.Amount
}

// coinbaseIntOrder parses a Deribit order object (snapshot / result.order).
func coinbaseIntOrder(r map[string]any) Order {
	o := Order{
		ID:           firstText(r, "order_id", "id"),
		ClientID:     str(r, "label"),
		Symbol:       str(r, "instrument_name"),
		Side:         coinbaseIntSide(str(r, "direction")),
		Type:         strings.ToLower(firstText(r, "original_order_type", "order_type")),
		Amount:       firstText(r, "amount", "contracts"),
		Filled:       str(r, "filled_amount"),
		Price:        str(r, "price"),
		AvgPrice:     str(r, "average_price"),
		Status:       strings.ToLower(firstText(r, "order_state", "status")),
		TriggerPrice: firstText(r, "trigger_price", "trigger_price_value"),
		Time:         firstText(r, "creation_timestamp", "last_update_timestamp", "timestamp"),
		ReduceOnly:   str(r, "reduce_only") == "true",
	}
	if o.Filled == "" {
		o.Filled = "0"
	}
	// Market orders carry a wire price of 0; the fill price is what a reader
	// actually wants to see in the order table.
	if (o.Price == "" || o.Price == "0" || o.Price == "0.0") && number(o.AvgPrice) && nonzero(o.AvgPrice) {
		o.Price = o.AvgPrice
	}
	if strings.Contains(str(r, "order_type"), "stop") || strings.Contains(str(r, "original_order_type"), "stop") || o.TriggerPrice != "" {
		o.Algo = true
	}
	return o
}

func (c *Client) coinbaseIntBalances(ctx context.Context) ([]Balance, error) {
	v, e := c.coinbaseIntRequest(ctx, "get_account_summaries", url.Values{}, "")
	if e != nil {
		return nil, e
	}
	// result may be {"summaries":[...]} or a bare list.
	var summaries []map[string]any
	switch x := v.(type) {
	case []any:
		summaries = rows(x)
	case map[string]any:
		summaries = rows(x["summaries"])
		if len(summaries) == 0 {
			summaries = rows(x["result"])
		}
	}
	var out []Balance
	for _, r := range summaries {
		asset := strings.ToUpper(str(r, "currency"))
		free := firstText(r, "available_funds")
		total := firstText(r, "margin_balance", "equity", "balance")
		if asset == "" || !number(free) || !number(total) {
			continue
		}
		locked := "0"
		if compare(total, free) > 0 {
			// Locked is informational for perpetuals; derive it as total - free
			// only when both are plain non-negative decimals.
			if f, ok := subtractDecimal(total, free); ok {
				locked = f
			}
		}
		out = append(out, Balance{Asset: asset, Free: free, Locked: locked, Total: total})
	}
	if len(out) == 0 {
		return nil, errors.New("Coinbase International summaries carried no balances")
	}
	return out, nil
}

func (c *Client) coinbaseIntOrders(ctx context.Context, symbol string, history bool) ([]Order, error) {
	q := url.Values{}
	// Deribit's gateway offers currency-wide open orders and order history;
	// the *_by_instrument variants need an instrument name and cannot be used
	// for the blank "query everything" field.
	method := "get_open_orders"
	if history {
		method = "get_order_history_by_currency"
		q.Set("currency", "USDC")
		q.Set("count", "100")
		// Deribit's history omits fully unfilled orders unless asked. Without
		// this, a limit order that was placed and cancelled looks like it never
		// existed in the order page.
		q.Set("include_unfilled", "true")
	}
	if symbol != "" {
		q = url.Values{"instrument_name": {symbol}}
		method = "get_open_orders_by_instrument"
		if history {
			method = "get_order_history_by_instrument"
			q.Set("count", "100")
			q.Set("include_unfilled", "true")
		}
	}
	v, e := c.coinbaseIntRequest(ctx, method, q, "")
	if e != nil {
		return nil, e
	}
	var rs []map[string]any
	switch x := v.(type) {
	case []any:
		rs = rows(x)
	case map[string]any:
		rs = rows(x["orders"])
	default:
		return nil, errors.New("Invalid Coinbase International orders response")
	}
	out := coinbaseIntDedupeOrders(rs)
	// Coinbase International's Deribit-style order history can return an
	// empty list even when the account has orders placed and cancelled
	// minutes earlier (verified live with include_unfilled/include_old and
	// explicit symbols; historical=true is rejected by the gateway). Open
	// orders, trigger history and fills still work, so merge those sources
	// instead of showing an empty order page.
	if history && len(out) == 0 {
		out = append(out, c.coinbaseIntRecentFallback(ctx, symbol)...)
	}
	return out, nil
}

func coinbaseIntDedupeOrders(rs []map[string]any) []Order {
	var out []Order
	seen := map[string]bool{}
	for _, r := range rs {
		o := coinbaseIntOrder(r)
		if o.ID == "" {
			continue
		}
		key := o.ID + ":" + o.ClientID
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, o)
	}
	return out
}

// coinbaseIntTriggerOrder converts a get_trigger_order_history entry into the
// same Order shape the order table uses. Trigger events have no client label
// and carry the trigger order id rather than an order id.
func coinbaseIntTriggerOrder(r map[string]any, symbol string) (Order, bool) {
	id := firstText(r, "trigger_order_id", "order_id")
	if id == "" {
		return Order{}, false
	}
	sym := str(r, "instrument_name")
	if symbol != "" && !strings.EqualFold(sym, symbol) {
		return Order{}, false
	}
	typ := strings.ToLower(str(r, "order_type"))
	upper := strings.ToUpper(id)
	switch {
	case strings.Contains(upper, "TPTS"):
		typ = "take_market"
	case strings.Contains(upper, "SLTS"):
		typ = "stop_market"
	case typ != "":
		typ = "trigger_" + typ
	}
	o := Order{
		ID:           id,
		ClientID:     str(r, "label"),
		Symbol:       sym,
		Side:         coinbaseIntSide(str(r, "direction")),
		Type:         typ,
		Amount:       firstText(r, "amount", "contracts"),
		Filled:       "0",
		Price:        firstText(r, "trigger_price", "price"),
		Status:       strings.ToLower(firstText(r, "order_state", "status")),
		TriggerPrice: firstText(r, "trigger_price", "trigger_price_value"),
		Time:         firstText(r, "timestamp", "last_update_timestamp"),
		Algo:         true,
	}
	if o.Price == "" || o.Price == "0" || o.Price == "0.0" {
		o.Price = str(r, "price")
	}
	return o, true
}

// coinbaseIntRecentFallback reads the three Coinbase International endpoints
// that do return recent activity when order-history is empty: live open
// orders, trigger (TP/SL) history and filled trades. Errors are ignored per
// source so one unsupported endpoint never hides the others.
func (c *Client) coinbaseIntRecentFallback(ctx context.Context, symbol string) []Order {
	var out []Order
	q := url.Values{}
	method := "get_open_orders"
	if symbol != "" {
		method = "get_open_orders_by_instrument"
		q.Set("instrument_name", symbol)
	}
	if v, e := c.coinbaseIntRequest(ctx, method, q, ""); e == nil {
		switch x := v.(type) {
		case []any:
			out = append(out, coinbaseIntDedupeOrders(rows(x))...)
		case map[string]any:
			out = append(out, coinbaseIntDedupeOrders(rows(x["orders"]))...)
		}
	}

	currency := "USDC"
	if symbol != "" {
		switch {
		case strings.Contains(strings.ToUpper(symbol), "_USDT-"):
			currency = "USDT"
		case strings.Contains(strings.ToUpper(symbol), "_BTC-"):
			currency = "BTC"
		}
	}
	if v, e := c.coinbaseIntRequest(ctx, "get_trigger_order_history", url.Values{
		"currency": {currency}, "count": {"100"},
	}, ""); e == nil {
		for _, r := range rows(obj(v)["entries"]) {
			if o, ok := coinbaseIntTriggerOrder(r, symbol); ok {
				out = append(out, o)
			}
		}
	}

	fillMethod := "get_user_trades_by_currency"
	fq := url.Values{"currency": {currency}, "count": {"100"}}
	if symbol != "" {
		fillMethod = "get_user_trades_by_instrument"
		fq = url.Values{"instrument_name": {symbol}, "count": {"100"}}
	}
	if v, e := c.coinbaseIntRequest(ctx, fillMethod, fq, ""); e == nil {
		for _, r := range rows(obj(v)["trades"]) {
			id := firstText(r, "order_id", "id")
			if id == "" {
				continue
			}
			amount := firstText(r, "amount", "contracts")
			price := firstText(r, "price", "average_price")
			typ := strings.ToLower(str(r, "order_type"))
			out = append(out, Order{
				ID:       id,
				ClientID: str(r, "label"),
				Symbol:   str(r, "instrument_name"),
				Side:     coinbaseIntSide(str(r, "direction")),
				Type:     typ,
				Amount:   amount,
				Filled:   amount,
				Price:    price,
				AvgPrice: price,
				Status:   "filled",
				Time:     firstText(r, "timestamp", "last_update_timestamp", "starbase_timestamp"),
				Algo:     strings.Contains(typ, "stop") || strings.Contains(typ, "trigger"),
			})
		}
	}

	deduped := make([]Order, 0, len(out))
	index := map[string]int{}
	for _, o := range out {
		key := o.ID + ":" + o.ClientID
		if i, ok := index[key]; ok {
			if o.Time != "" && (deduped[i].Time == "" || o.Time >= deduped[i].Time) {
				deduped[i] = o
			}
			continue
		}
		index[key] = len(deduped)
		deduped = append(deduped, o)
	}
	return deduped
}

func (c *Client) coinbaseIntPositions(ctx context.Context, symbol string) ([]Position, error) {
	q := url.Values{}
	if symbol != "" {
		q.Set("instrument_name", symbol)
	}
	v, e := c.coinbaseIntRequest(ctx, "get_positions", q, "")
	if e != nil {
		return nil, e
	}
	rs, ok := v.([]any)
	if !ok {
		return nil, errors.New("Invalid Coinbase International positions response")
	}
	var out []Position
	for _, row := range rs {
		r, ok := row.(map[string]any)
		if !ok {
			continue
		}
		sym := str(r, "instrument_name")
		// Deribit-gateway positions report short sizes as negative (the
		// direction field is the authoritative side). Keep the magnitude:
		// a negative Amount makes Close/Protect reject the position as an
		// invalid decimal, leaving shorts unclosable and unprotected.
		size := abs(firstText(r, "size_currency", "size"))
		if sym == "" || !number(size) || !nonzero(size) {
			continue
		}
		if symbol != "" && !strings.EqualFold(sym, symbol) {
			continue
		}
		side := "long"
		if strings.EqualFold(str(r, "direction"), "sell") {
			side = "short"
		}
		out = append(out, Position{
			Symbol:           sym,
			Side:             side,
			Amount:           size,
			EntryPrice:       str(r, "average_price"),
			MarkPrice:        str(r, "mark_price"),
			UnrealizedPnL:    str(r, "floating_profit_loss"),
			Leverage:         str(r, "leverage"),
			PositionSide:     "net",
			LiquidationPrice: firstText(r, "estimated_liquidation_price", "liquidation_price", "liquidationPrice"),
		})
	}
	return out, nil
}

func (c *Client) coinbaseIntPlace(ctx context.Context, r OrderRequest) (Order, error) {
	q := url.Values{}
	q.Set("instrument_name", r.Symbol)
	q.Set("amount", c.coinbaseIntWireAmount(ctx, r))
	q.Set("label", r.ClientID)
	if r.ReduceOnly {
		q.Set("reduce_only", "true")
	}
	switch r.Type {
	case "limit":
		q.Set("type", "limit")
		q.Set("price", r.Price)
	default:
		q.Set("type", "market")
	}
	if r.stopLoss != "" {
		q.Set("type", "stop_market")
		q.Set("trigger_price", r.stopLoss)
		q.Set("trigger", "last_price")
	}
	if r.takeProfit != "" {
		// Deribit's gateway (Coinbase International) distinguishes a stop
		// from a take: a sell stop fires below the last price while a sell
		// take fires above it. Sending stop_market for a take-profit trigger
		// above the mark is rejected with 10034 trigger_price_too_high.
		q.Set("type", "take_market")
		q.Set("trigger_price", r.takeProfit)
		q.Set("trigger", "last_price")
	}
	method := "sell"
	if r.Side == "buy" {
		method = "buy"
	}
	v, e := c.coinbaseIntRequest(ctx, method, q, r.ClientID)
	if e != nil {
		return Order{}, e
	}
	m, ok := v.(map[string]any)
	if !ok {
		return Order{}, &UnknownOutcome{ClientID: r.ClientID}
	}
	order := obj(m["order"])
	if len(order) == 0 {
		return Order{}, &UnknownOutcome{ClientID: r.ClientID}
	}
	o := coinbaseIntOrder(order)
	if o.ClientID != "" && o.ClientID != r.ClientID {
		return Order{}, &UnknownOutcome{ClientID: r.ClientID}
	}
	return completeOrder(o, r), nil
}

func (c *Client) coinbaseIntCancel(ctx context.Context, o Order) error {
	id := o.ID
	if id == "" {
		// Resolve by label before cancelling; the gateway cancels by order_id.
		v, e := c.coinbaseIntRequest(ctx, "get_order_state_by_label", url.Values{"label": []string{o.ClientID}}, o.ClientID)
		if e != nil {
			return e
		}
		id = firstText(obj(v), "order_id", "id")
	}
	if id == "" {
		return errors.New("Coinbase International order id is required to cancel")
	}
	v, e := c.coinbaseIntRequest(ctx, "cancel", url.Values{"order_id": []string{id}}, o.ClientID)
	if e != nil {
		return e
	}
	// The gateway returns the cancelled order as the JSON-RPC result directly.
	// Accept a wrapped "order" object as well for gateway variants.
	order := obj(v)
	if len(order) == 0 || firstText(order, "order_id", "id") != id {
		order = obj(order["order"])
	}
	if len(order) == 0 || firstText(order, "order_id", "id") != id {
		return errors.New("Coinbase International cancel was not acknowledged")
	}
	return nil
}

func (c *Client) coinbaseIntProtect(ctx context.Context, p Position, price, kind, id string) (Order, error) {
	side := closeSide(p)
	q := url.Values{}
	q.Set("instrument_name", p.Symbol)
	q.Set("amount", c.coinbaseIntWireAmount(ctx, OrderRequest{Symbol: p.Symbol, Amount: p.Amount, Price: price}))
	q.Set("label", id)
	if kind == "take_profit" {
		q.Set("type", "take_market")
	} else {
		q.Set("type", "stop_market")
	}
	q.Set("trigger_price", price)
	q.Set("trigger", "last_price")
	q.Set("reduce_only", "true")
	method := "sell"
	if side == "buy" {
		method = "buy"
	}
	v, e := c.coinbaseIntRequest(ctx, method, q, id)
	if e != nil {
		return Order{}, e
	}
	order := obj(obj(v)["order"])
	if len(order) == 0 {
		return Order{}, &UnknownOutcome{ClientID: id}
	}
	o := coinbaseIntOrder(order)
	o.ClientID = id
	o.Symbol = p.Symbol
	o.Side = side
	o.Type = kind
	o.TriggerPrice = price
	o.Algo = true
	o.ReduceOnly = true
	setExitTrigger(&o)
	return o, nil
}

func (c *Client) coinbaseIntLeverages(ctx context.Context, symbol string) ([]LeverageSetting, error) {
	q := url.Values{}
	if symbol != "" {
		q.Set("instrument_name", symbol)
	}
	v, e := c.coinbaseIntRequest(ctx, "get_leverage", q, "")
	if e != nil {
		return nil, e
	}
	// get_leverage returns {"leverage": n} or a list of per-instrument rows.
	if m, ok := v.(map[string]any); ok {
		sym := strings.ToUpper(firstText(m, "instrument_name"))
		if sym == "" {
			sym = strings.ToUpper(symbol)
		}
		if out := appendLeverage(nil, sym, "cross", "net", str(m, "leverage")); len(out) > 0 {
			return out, nil
		}
		return nil, nil
	}
	var out []LeverageSetting
	for _, row := range rows(v) {
		sym := strings.ToUpper(firstText(row, "instrument_name"))
		if sym == "" || symbol != "" && sym != strings.ToUpper(symbol) {
			continue
		}
		out = appendLeverage(out, sym, "cross", "net", str(row, "leverage"))
	}
	return out, nil
}

func (c *Client) coinbaseIntPositionMode(ctx context.Context) (string, error) {
	// The Deribit gateway is one-way only; no account setting is exposed.
	return "net", nil
}
