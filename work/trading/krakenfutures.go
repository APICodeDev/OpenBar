package trading

// Kraken Derivatives (Futures) adapter. It is a separate platform from the
// Kraken Pro spot API: different host, base64-encoded secret and a
// form-urlencoded body signed with HMAC-SHA512. Only perpetual contracts are
// served here; spot accounts stay on the Kraken adapter.

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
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

// krakenFuturesRetryDelay backs off briefly between read-only retries.
func krakenFuturesRetryDelay(attempt int) *time.Timer {
	return time.NewTimer(time.Duration(attempt) * 150 * time.Millisecond)
}

// krakenFuturesRequest signs a private Kraken Futures call. The signature
// preimage is SHA256(postData + "/api/" + endpoint), HMAC-SHA512 keyed by the
// base64-decoded secret, then base64 encoded. GET parameters travel in the
// query string; POST parameters are form-encoded in the body. Each retry
// rebuilds the signature so a transient failure never reuses a stale stamp.
func (c *Client) krakenFuturesRequest(ctx context.Context, method, endpoint string, q url.Values, body url.Values, id string) (any, error) {
	if body == nil {
		body = url.Values{}
	}
	if q == nil {
		q = url.Values{}
	}
	secret, e := base64.StdEncoding.DecodeString(strings.TrimSpace(c.cfg.Secret))
	if e != nil {
		return nil, errors.New("Kraken Futures secret must be base64 encoded")
	}
	postData := body.Encode()
	attempts := 1
	if method == "GET" {
		attempts = 3
		postData = q.Encode()
	}
	var networkErr error
	for attempt := 0; attempt < attempts; attempt++ {
		preimage := postData + "/api/" + endpoint
		digest := sha256.Sum256([]byte(preimage))
		h := hmac.New(sha512.New, secret)
		_, _ = h.Write(digest[:])
		auth := base64.StdEncoding.EncodeToString(h.Sum(nil))

		u := c.host + "/" + endpoint
		var reader io.Reader
		if method == "GET" {
			if postData != "" {
				u += "?" + postData
			}
		} else {
			reader = bytes.NewReader([]byte(postData))
		}
		r, e := http.NewRequestWithContext(ctx, method, u, reader)
		if e != nil {
			return nil, errors.New("Could not construct Kraken Futures request")
		}
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Accept", "application/json")
		r.Header.Set("APIKey", c.cfg.APIKey)
		r.Header.Set("Authent", auth)
		resp, e := c.http.Do(r)
		if e != nil {
			if method != "GET" {
				return nil, &UnknownOutcome{ClientID: id}
			}
			networkErr = e
			if attempt+1 < attempts && ctx.Err() == nil {
				timer := krakenFuturesRetryDelay(attempt + 1)
				select {
				case <-ctx.Done():
					timer.Stop()
					return nil, fmt.Errorf("Kraken Futures request cancelled: %v", ctx.Err())
				case <-timer.C:
				}
				continue
			}
			break
		}
		parsed, e := parseKrakenFuturesResponse(resp, method, id)
		if e == nil {
			return parsed, nil
		}
		// Retry read-only calls on transport-shaped failures (an APIError means
		// the venue answered and must not be retried).
		if method == "GET" && attempt+1 < attempts && ctx.Err() == nil {
			if _, apiErr := e.(*APIError); apiErr {
				return nil, e
			}
			if _, unknown := e.(*UnknownOutcome); unknown {
				return nil, e
			}
			networkErr = e
			timer := krakenFuturesRetryDelay(attempt + 1)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, fmt.Errorf("Kraken Futures request cancelled: %v", ctx.Err())
			case <-timer.C:
			}
			continue
		}
		return nil, e
	}
	if networkErr != nil {
		return nil, fmt.Errorf("Kraken Futures request failed: %s; check connection, proxy and API permissions", c.redact(networkErr.Error()))
	}
	return nil, errors.New("Kraken Futures request failed")
}

func parseKrakenFuturesResponse(resp *http.Response, method, id string) (any, error) {
	defer resp.Body.Close()
	b, e := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024+1))
	if e != nil || len(b) > 4*1024*1024 {
		if method != "GET" {
			return nil, &UnknownOutcome{ClientID: id}
		}
		return nil, errors.New("Invalid Kraken Futures response")
	}
	var m map[string]any
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	if d.Decode(&m) != nil || len(m) == 0 {
		if method != "GET" {
			return nil, &UnknownOutcome{ClientID: id}
		}
		return nil, errors.New("Invalid Kraken Futures response")
	}
	if result := strings.ToLower(str(m, "result")); result != "" && result != "success" {
		// A 5xx or a missing/ambiguous result on a write may have reached the
		// venue; an explicit error with a message is a definitive rejection.
		if method != "GET" && resp.StatusCode >= 500 && firstText(m, "error") == "" {
			return nil, &UnknownOutcome{ClientID: id}
		}
		return nil, &APIError{Exchange: KrakenFutures, Code: result, Message: firstText(m, "error")}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if method != "GET" && resp.StatusCode >= 500 {
			return nil, &UnknownOutcome{ClientID: id}
		}
		return nil, &APIError{Exchange: KrakenFutures, Code: strconv.Itoa(resp.StatusCode), Message: firstText(m, "error", "message")}
	}
	return m, nil
}

func krakenFuturesRows(m map[string]any, keys ...string) []map[string]any {
	for _, k := range keys {
		if v, ok := m[k].([]any); ok {
			return rows(v)
		}
	}
	return nil
}

func krakenFuturesSide(s string) string {
	if strings.EqualFold(s, "buy") {
		return "buy"
	}
	return "sell"
}

func krakenFuturesDirection(side string) string {
	if side == "buy" {
		return "buy"
	}
	return "sell"
}

func krakenFuturesSameAmount(a, b string) bool {
	x, e1 := strconv.ParseFloat(a, 64)
	y, e2 := strconv.ParseFloat(b, 64)
	if e1 != nil || e2 != nil {
		return a == b
	}
	d := x - y
	if d < 0 {
		d = -d
	}
	return d < 1e-12
}

// krakenFuturesStatusErr checks a sendStatus/cancelStatus against the status
// that means the venue actually performed the operation. Kraken Futures wraps
// rejections in result:"success", so the envelope alone is not enough: an
// invalidPrice protection or a filled cancel must surface as an error rather
// than a silent no-op that leaves a stale or unprotected position.
func (c *Client) krakenFuturesStatusErr(status map[string]any, accepted ...string) error {
	st := strings.ToLower(str(status, "status"))
	if st == "" {
		return nil // handled by caller as an unknown outcome
	}
	for _, want := range accepted {
		if st == want {
			return nil
		}
	}
	return &APIError{
		Exchange: KrakenFutures, Code: st,
		Message: c.redact(firstText(status, "reason", "message", "error")),
	}
}

func krakenFuturesOrderType(t string) string {
	switch strings.ToLower(t) {
	case "lmt", "limit", "post", "ioc":
		return "limit"
	// openorders reports resting stop-losses as "stop" (and older wire shapes
	// as "stp"/"trigger") and take-profits as "take_profit". Mapping both to
	// "stop" made a take-profit look like a stop-loss, so ReplaceProtection
	// and the protective-order UI could not distinguish them.
	case "stp", "stop", "trigger":
		return "stop_loss"
	case "take_profit":
		return "take_profit"
	default:
		return "market"
	}
}

// krakenFuturesOrder parses the wire shapes returned by sendStatus, openOrders
// and the orders/status history. The nested order fields are flattened so a
// stop-loss/take-profit and a regular limit look the same to OpenBar.
func krakenFuturesOrder(r map[string]any) Order {
	o := Order{
		ID:       firstText(r, "order_id", "orderId", "uid"),
		ClientID: firstText(r, "cliOrdId", "clientId"),
		Symbol:   firstText(r, "symbol", "tradeable"),
		Side:     krakenFuturesSide(firstText(r, "side", "direction")),
		Type:     krakenFuturesOrderType(firstText(r, "orderType", "type")),
		// Live v3/openorders reports the resting size as unfilledSize; older
		// wire shapes (and history events) use quantity or size. Without this
		// key the open-orders page shows an empty quantity column.
		Amount:       firstText(r, "quantity", "size", "origSize", "unfilledSize", "amount"),
		Filled:       firstText(r, "filled", "filledSize"),
		Price:        firstText(r, "limitPrice", "price"),
		TriggerPrice: firstText(r, "stopPrice", "triggerPrice"),
		Status:       strings.ToLower(str(r, "status")),
		Time:         firstText(r, "timestamp", "receivedTime", "fillTime", "lastUpdateTimestamp"),
		ReduceOnly:   str(r, "reduceOnly") == "true",
	}
	if o.Filled == "" {
		o.Filled = "0"
	}
	if o.TriggerPrice != "" {
		o.Algo = true
	}
	return o
}

// flattenKrakenFuturesOrder digs the order body out of an execution event,
// where Kraken nests it as orderPriorExecution / order.
func flattenKrakenFuturesOrder(r map[string]any) map[string]any {
	for _, ev := range rows(r["orderEvents"]) {
		for _, k := range []string{"order", "orderPriorExecution", "makerOrder", "takerOrder"} {
			if nested := obj(ev[k]); len(nested) > 0 {
				out := map[string]any{}
				for key, v := range nested {
					out[key] = v
				}
				if trigger := obj(ev["orderTrigger"]); len(trigger) > 0 {
					out["stopPrice"] = trigger["triggerPrice"]
					out["triggerPrice"] = trigger["triggerPrice"]
				}
				if id := firstText(r, "order_id", "orderId"); id != "" {
					out["order_id"] = id
				}
				if status := str(r, "status"); status != "" {
					out["status"] = status
				}
				return out
			}
		}
	}
	return r
}

func (c *Client) krakenFuturesBalances(ctx context.Context) ([]Balance, error) {
	v, e := c.krakenFuturesRequest(ctx, "GET", "v3/accounts", nil, nil, "")
	if e != nil {
		return nil, e
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("Invalid Kraken Futures accounts response")
	}
	accounts := obj(m["accounts"])
	var out []Balance
	// Cash account holds the settled balances (usd/usdt/...). Values are
	// decimal strings on the wire, so use str which accepts string or number.
	if cash := obj(accounts["cash"]); len(cash) > 0 {
		for asset, raw := range obj(cash["balances"]) {
			val := str(map[string]any{"v": raw}, "v")
			if !number(val) || !nonzero(val) {
				continue
			}
			out = append(out, Balance{Asset: strings.ToUpper(asset), Free: val, Locked: "0", Total: val})
		}
	}
	// Margin accounts report available funds in auxiliary.af; the currency
	// is the margining asset. Merge into a cash row of the same asset if there
	// is one, otherwise append a separate row.
	byAsset := map[string]int{}
	for i, b := range out {
		byAsset[b.Asset] = i
	}
	// Kraken's current multi-collateral ("flex") wallet holds USD/USDT/USDC
	// collateral. Older adapters only read cash and single-currency margin
	// accounts, so a funded flex account looked empty. `available` is the
	// amount usable as margin; `quantity` is the wallet holding.
	if flex := obj(accounts["flex"]); len(flex) > 0 {
		for asset, raw := range obj(flex["currencies"]) {
			cur := obj(raw)
			free := str(cur, "available")
			total := firstText(cur, "quantity", "value")
			if !number(free) || !nonzero(free) {
				continue
			}
			if !number(total) || !nonzero(total) {
				total = free
			}
			locked := "0"
			if d, ok := subtractDecimal(total, free); ok && positive(d) {
				locked = d
			}
			asset = strings.ToUpper(asset)
			if idx, ok := byAsset[asset]; ok {
				out[idx].Free = free
				out[idx].Locked = locked
				out[idx].Total = total
				continue
			}
			byAsset[asset] = len(out)
			out = append(out, Balance{Asset: asset, Free: free, Locked: locked, Total: total})
		}
	}
	for name, raw := range accounts {
		acct := obj(raw)
		if strings.EqualFold(name, "cash") || str(acct, "type") != "marginAccount" {
			continue
		}
		af := str(obj(acct["auxiliary"]), "af")
		asset := strings.ToUpper(str(acct, "currency"))
		if asset == "" || !number(af) || !nonzero(af) {
			continue
		}
		total := af
		if bal := obj(acct["balances"])[strings.ToLower(asset)]; bal != nil {
			if v := str(map[string]any{"v": bal}, "v"); v != "" {
				total = v
			}
		}
		if idx, ok := byAsset[asset]; ok {
			out[idx].Free = af
			out[idx].Total = total
			continue
		}
		byAsset[asset] = len(out)
		out = append(out, Balance{Asset: asset, Free: af, Locked: "0", Total: total})
	}
	if len(out) == 0 {
		return nil, errors.New("Kraken Futures accounts carried no balances")
	}
	return out, nil
}

// krakenFuturesHistory reads the account's order-event history. The old
// v3/orders/status endpoint needs explicit order IDs and answers an empty
// list without them; the history API returns every placed, filled and
// cancelled order and is what the UI's order history needs.
func (c *Client) krakenFuturesHistory(ctx context.Context, symbol string) ([]Order, error) {
	secret, e := base64.StdEncoding.DecodeString(strings.TrimSpace(c.cfg.Secret))
	if e != nil {
		return nil, errors.New("Kraken Futures secret must be base64 encoded")
	}
	path := "/api/history/v3/orders"
	q := url.Values{"sort": {"desc"}, "count": {"100"}}
	if symbol != "" {
		q.Set("tradeable", symbol)
	}
	postData := q.Encode()
	digest := sha256.Sum256([]byte(postData + path))
	h := hmac.New(sha512.New, secret)
	_, _ = h.Write(digest[:])
	auth := base64.StdEncoding.EncodeToString(h.Sum(nil))
	base := strings.TrimSuffix(c.host, "/derivatives/api")
	r, e := http.NewRequestWithContext(ctx, http.MethodGet, base+path+"?"+postData, nil)
	if e != nil {
		return nil, errors.New("Could not construct Kraken Futures history request")
	}
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Accept", "application/json")
	r.Header.Set("APIKey", c.cfg.APIKey)
	r.Header.Set("Authent", auth)
	resp, e := c.http.Do(r)
	if e != nil {
		return nil, fmt.Errorf("Kraken Futures history request failed: %v", e)
	}
	v, e := parseKrakenFuturesResponse(resp, http.MethodGet, "")
	if e != nil {
		return nil, e
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("Invalid Kraken Futures history response")
	}
	var out []Order
	seen := map[string]bool{}
	for _, raw := range rows(m["elements"]) {
		event := obj(raw["event"])
		for name, value := range event {
			body := obj(obj(value)["order"])
			if len(body) == 0 {
				continue
			}
			id := firstText(body, "uid", "order_id", "orderId")
			if id == "" || seen[id] {
				continue // newest event first: keep only the latest per order
			}
			seen[id] = true
			o := krakenFuturesOrder(body)
			o.Status = strings.ToLower(name)
			switch {
			case strings.Contains(o.Status, "cancel"):
				o.Status = "canceled"
			case strings.Contains(o.Status, "reject"):
				o.Status = "rejected"
			case nonzero(o.Filled) && (o.Amount == "" || !nonzero(o.Amount) || krakenFuturesSameAmount(o.Filled, o.Amount)):
				o.Status = "filled"
			default:
				o.Status = "placed"
			}
			if !nonzero(o.Amount) {
				o.Amount = o.Filled // market orders carry the fill as their quantity
			}
			if symbol != "" && o.Symbol != "" && o.Symbol != symbol {
				continue
			}
			out = append(out, o)
		}
	}
	return out, nil
}

func (c *Client) krakenFuturesOrders(ctx context.Context, symbol string, history bool) ([]Order, error) {
	if history {
		return c.krakenFuturesHistory(ctx, symbol)
	}
	endpoint := "v3/openorders"
	key := "openOrders"
	// Kraken Futures order endpoints are account-wide and do NOT accept a
	// symbol query parameter (sending one yields authenticationError). Filter
	// the returned rows client-side instead, as ccxt does.
	v, e := c.krakenFuturesRequest(ctx, "GET", endpoint, nil, nil, "")
	if e != nil {
		return nil, e
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("Invalid Kraken Futures orders response")
	}
	var out []Order
	for _, r := range krakenFuturesRows(m, key) {
		if firstText(r, "order_id", "orderId", "uid") == "" {
			continue
		}
		o := krakenFuturesOrder(flattenKrakenFuturesOrder(r))
		if o.ID == "" {
			continue
		}
		if symbol != "" && o.Symbol != "" && o.Symbol != symbol {
			continue
		}
		out = append(out, o)
	}
	return out, nil
}

func (c *Client) krakenFuturesPositions(ctx context.Context, symbol string) ([]Position, error) {
	v, e := c.krakenFuturesRequest(ctx, "GET", "v3/openpositions", nil, nil, "")
	if e != nil {
		return nil, e
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("Invalid Kraken Futures positions response")
	}
	// openpositions has no markPrice field. Read the current mark from the
	// public tickers endpoint so protection can validate trigger prices.
	marks := map[string]string{}
	if tv, te := c.krakenFuturesRequest(ctx, "GET", "v3/tickers", nil, nil, ""); te == nil {
		if tm, ok := tv.(map[string]any); ok {
			for _, tr := range rows(tm["tickers"]) {
				sym := str(tr, "symbol")
				if px := firstText(tr, "markPrice", "last"); sym != "" && positive(px) {
					marks[strings.ToUpper(sym)] = px
				}
			}
		}
	}
	var out []Position
	for _, r := range krakenFuturesRows(m, "openPositions") {
		sym := firstText(r, "symbol", "tradeable")
		size := firstText(r, "size", "quantity")
		if sym == "" || !number(size) || !nonzero(size) {
			continue
		}
		if symbol != "" && !strings.EqualFold(sym, symbol) {
			continue
		}
		mark := firstText(r, "markPrice")
		if !positive(mark) {
			mark = marks[strings.ToUpper(sym)]
		}
		out = append(out, Position{
			Symbol:           sym,
			Side:             strings.ToLower(str(r, "side")),
			Amount:           size,
			EntryPrice:       firstText(r, "price", "avgPrice"),
			MarkPrice:        mark,
			UnrealizedPnL:    firstText(r, "unrealizedPnl", "unrealisedPnl"),
			Leverage:         str(r, "leverage"),
			PositionSide:     "net",
			LiquidationPrice: firstText(r, "estLiqPx", "liquidationPrice", "liqPrice"),
		})
	}
	return out, nil
}

func (c *Client) krakenFuturesPlace(ctx context.Context, r OrderRequest) (Order, error) {
	body := url.Values{}
	body.Set("symbol", r.Symbol)
	body.Set("side", krakenFuturesDirection(r.Side))
	body.Set("size", r.Amount)
	body.Set("cliOrdId", r.ClientID)
	switch r.Type {
	case "limit":
		body.Set("orderType", "lmt")
		body.Set("limitPrice", r.Price)
	default:
		body.Set("orderType", "mkt")
	}
	if r.ReduceOnly {
		body.Set("reduceOnly", "true")
	}
	if r.stopLoss != "" {
		body.Set("orderType", "stp")
		body.Set("stopPrice", r.stopLoss)
		body.Set("triggerSignal", "last")
	}
	if r.takeProfit != "" {
		body.Set("orderType", "take_profit")
		body.Set("stopPrice", r.takeProfit)
		body.Set("triggerSignal", "last")
	}
	v, e := c.krakenFuturesRequest(ctx, "POST", "v3/sendorder", nil, body, r.ClientID)
	if e != nil {
		return Order{}, e
	}
	m, ok := v.(map[string]any)
	if !ok {
		return Order{}, &UnknownOutcome{ClientID: r.ClientID}
	}
	send := obj(m["sendStatus"])
	if len(send) == 0 {
		return Order{}, &UnknownOutcome{ClientID: r.ClientID}
	}
	// The envelope's result can be "success" while the sent order was rejected
	// (e.g. insufficientAvailableFunds). Only status == "placed" means the
	// venue accepted the order; treating anything else as placed would show a
	// failed close or protective order as a success.
	if e := c.krakenFuturesStatusErr(send, "placed"); e != nil {
		return Order{}, e
	}
	flat := flattenKrakenFuturesOrder(send)
	o := krakenFuturesOrder(flat)
	if o.ClientID != "" && o.ClientID != r.ClientID {
		return Order{}, &UnknownOutcome{ClientID: r.ClientID}
	}
	o.ClientID = r.ClientID
	if o.Symbol == "" {
		o.Symbol = r.Symbol
	}
	if o.Side == "" {
		o.Side = r.Side
	}
	return completeOrder(o, r), nil
}

func (c *Client) krakenFuturesCancel(ctx context.Context, o Order) error {
	body := url.Values{}
	if o.ID != "" {
		body.Set("order_id", o.ID)
	} else {
		body.Set("cliOrdId", o.ClientID)
	}
	v, e := c.krakenFuturesRequest(ctx, "POST", "v3/cancelorder", nil, body, o.ClientID)
	if e != nil {
		return e
	}
	m, ok := v.(map[string]any)
	if !ok {
		return errors.New("Invalid Kraken Futures cancel response")
	}
	status := obj(m["cancelStatus"])
	if len(status) == 0 || str(status, "status") == "" {
		return errors.New("Kraken Futures cancel was not acknowledged")
	}
	// "filled" means the order completed and cannot be cancelled: the user
	// would otherwise believe a live position was flattened when it was not.
	if e := c.krakenFuturesStatusErr(status, "cancelled", "canceled"); e != nil {
		return e
	}
	return nil
}

func (c *Client) krakenFuturesProtect(ctx context.Context, p Position, price, kind, id string) (Order, error) {
	side := closeSide(p)
	orderType := "stp"
	if kind == "take_profit" {
		orderType = "take_profit"
	}
	body := url.Values{}
	body.Set("symbol", p.Symbol)
	body.Set("side", krakenFuturesDirection(side))
	body.Set("size", p.Amount)
	body.Set("cliOrdId", id)
	body.Set("orderType", orderType)
	body.Set("stopPrice", price)
	body.Set("triggerSignal", "last")
	body.Set("reduceOnly", "true")
	v, e := c.krakenFuturesRequest(ctx, "POST", "v3/sendorder", nil, body, id)
	if e != nil {
		return Order{}, e
	}
	m, ok := v.(map[string]any)
	if !ok {
		return Order{}, &UnknownOutcome{ClientID: id}
	}
	send := obj(m["sendStatus"])
	if len(send) == 0 {
		return Order{}, &UnknownOutcome{ClientID: id}
	}
	// A rejected protective order (e.g. status=invalidPrice) must not be
	// reported as placed: the position would look protected while no stop
	// exists on the venue.
	if e := c.krakenFuturesStatusErr(send, "placed"); e != nil {
		return Order{}, e
	}
	o := krakenFuturesOrder(flattenKrakenFuturesOrder(send))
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

func (c *Client) krakenFuturesLeverages(ctx context.Context, symbol string) ([]LeverageSetting, error) {
	v, e := c.krakenFuturesRequest(ctx, "GET", "v3/leveragepreferences", nil, nil, "")
	if e != nil {
		return nil, e
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("Invalid Kraken Futures leverage response")
	}
	var out []LeverageSetting
	for _, r := range rows(m["leveragePreferences"]) {
		sym := strings.ToUpper(firstText(r, "symbol", "instrument"))
		if sym == "" || symbol != "" && sym != strings.ToUpper(symbol) {
			continue
		}
		out = appendLeverage(out, sym, "cross", "net", firstText(r, "leverage", "maxLeverage"))
	}
	return out, nil
}
