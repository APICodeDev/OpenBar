package trading

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
)

// Gate.io V4 adapter. Spot sizes are base coins; USDT perpetual sizes are
// contract counts (each contract holds quanto_multiplier base coins), which
// is why the lot book marks Gate perps as Contracts.

// gateFinishReject returns the finish_as reason when Gate acknowledged an
// order but immediately cancelled it. An id in the response does not mean the
// order is live: these reasons all mean the venue did not accept the order.
func gateFinishReject(ack map[string]any) string {
	switch strings.ToLower(str(ack, "finish_as")) {
	case "", "filled", "partial_filled":
		return ""
	default:
		return str(ack, "finish_as")
	}
}

// gateSymbol converts OpenBar's BTCUSDT into Gate's BTC_USDT without
// doubling an already-native underscore form.
// gateText returns the wire client id. Gate V4 requires user-supplied `text`
// values to begin with the "t-" prefix.
func gateText(id string) string {
	if id == "" || strings.HasPrefix(id, "t-") {
		return id
	}
	return "t-" + id
}

func gateSymbol(symbol string) string {
	if strings.Contains(symbol, "_") {
		return strings.ToUpper(symbol)
	}
	return strings.Replace(strings.ToUpper(symbol), "USDT", "_USDT", 1)
}

func gateOrder(r map[string]any, contract bool) Order {
	size := firstText(r, "size", "initial_size", "amount")
	side := strings.ToLower(str(r, "side"))
	// Gate futures orders carry no `side`: the sign of size is the side.
	if contract && side == "" && number(size) {
		if strings.HasPrefix(size, "-") {
			side = "sell"
		} else {
			side = "buy"
		}
	}
	price := firstText(r, "price", "order_price")
	kind := strings.ToLower(str(r, "type"))
	if contract && kind == "" {
		if price == "" || price == "0" {
			kind = "market"
		} else {
			kind = "limit"
		}
	}
	// `filled_size` is legitimately "0" for an unfilled trigger order, so do
	// not use firstText here (it skips zero strings).
	filled := str(r, "filled_total")
	if filled == "" {
		filled = str(r, "filled_size")
	}
	if filled == "" {
		filled = str(r, "filled")
	}
	if filled == "" && contract && number(size) {
		// Futures orders report the remaining quantity as `left`, not
		// `filled_total`. Derive filled from size - left.
		if left := str(r, "left"); number(left) {
			if v, ok := subtractDecimal(abs(size), abs(left)); ok {
				filled = v
			}
		}
	}
	fillPrice := str(r, "fill_price")
	// Market orders are wire price "0". Showing the actual fill price is far
	// more useful than a literal zero in the order table.
	if (price == "" || price == "0") && number(fillPrice) && nonzero(fillPrice) {
		price = fillPrice
	} else if price == "0" {
		price = ""
	}
	status := strings.ToLower(firstText(r, "status", "state"))
	if status == "finished" {
		if finish := strings.ToLower(str(r, "finish_as")); finish != "" {
			status = finish
		}
	}
	o := Order{
		ID:           firstText(r, "id", "id_string"),
		ClientID:     strings.TrimPrefix(firstText(r, "client_order_id", "text"), "t-"),
		Symbol:       firstText(r, "contract", "symbol", "currency_pair"),
		Side:         side,
		Amount:       size,
		Price:        price,
		AvgPrice:     fillPrice,
		Filled:       filled,
		Type:         kind,
		Status:       status,
		TriggerPrice: str(r, "trigger_price"),
		Time:         firstText(r, "create_time", "update_time"),
		ReduceOnly:   str(r, "reduce_only") == "true" || str(r, "is_reduce_only") == "true",
	}
	if contract {
		o.Symbol = strings.ReplaceAll(o.Symbol, "_", "")
	}
	return o
}

// gatePriceOrder flattens Gate's {initial, trigger} price-order wire shape
// into the flat shape gateOrder understands. Without it, the order table
// showed empty symbol/side/size and no trigger price for TP/SL orders.
func gatePriceOrder(r map[string]any) map[string]any {
	flat := make(map[string]any, len(r)+8)
	for k, v := range r {
		flat[k] = v
	}
	if initial, ok := r["initial"].(map[string]any); ok {
		for k, v := range initial {
			flat[k] = v
		}
	}
	if trigger, ok := r["trigger"].(map[string]any); ok {
		if p := str(trigger, "price"); p != "" {
			flat["trigger_price"] = p
		}
	}
	return flat
}

func (c *Client) gateBalances(ctx context.Context) ([]Balance, error) {
	path := "/api/v4/spot/accounts"
	if c.cfg.Market == Perpetual {
		path = "/api/v4/futures/usdt/accounts"
	}
	v, e := c.request(ctx, "GET", path, nil, nil, "")
	if e != nil {
		return nil, e
	}
	if c.cfg.Market == Perpetual {
		m, ok := v.(map[string]any)
		if !ok {
			return nil, errors.New("Invalid Gate futures account response")
		}
		free := firstText(m, "available")
		total := firstText(m, "total")
		if !number(free) || !number(total) {
			return nil, errors.New("Invalid Gate futures balance amount")
		}
		return []Balance{{Asset: "USDT", Free: free, Total: total, Locked: str(m, "locked")}}, nil
	}
	rs, err := queryRows(v)
	if err != nil {
		return nil, err
	}
	out := make([]Balance, 0, len(rs))
	for _, r := range rs {
		b := Balance{Asset: str(r, "currency"), Free: str(r, "available"), Locked: str(r, "locked")}
		if b.Asset == "" || !number(b.Free) || !number(b.Locked) {
			return nil, errors.New("Invalid Gate spot balance row")
		}
		b.Total = add(b.Free, b.Locked)
		out = append(out, b)
	}
	return out, nil
}

func (c *Client) gateOrders(ctx context.Context, symbol string, history bool) ([]Order, error) {
	native := gateSymbol(symbol)
	base := "/api/v4/spot/orders"
	name := "currency_pair"
	if c.cfg.Market == Perpetual {
		base = "/api/v4/futures/usdt/orders"
		name = "contract"
	}
	q := values("limit", historyLimit(history))
	if native != "" {
		q.Set(name, native)
	}
	if history {
		q.Set("status", "finished")
	} else {
		q.Set("status", "open")
	}
	v, e := c.request(ctx, "GET", base, q, nil, "")
	if e != nil {
		return nil, e
	}
	rs, err := queryRows(v)
	if err != nil {
		return nil, err
	}
	var out []Order
	for _, r := range rs {
		if str(r, "id") == "" {
			return nil, errors.New("Invalid Gate order row")
		}
		out = append(out, gateOrder(r, c.cfg.Market == Perpetual))
	}
	if c.cfg.Market == Perpetual {
		// Gate stores triggered TP/SL exits in a separate price-order stream.
		// This optional endpoint is best-effort: some accounts/regions return
		// 404 for it, which must not hide the regular open orders.
		pq := values("limit", historyLimit(history))
		if native != "" {
			pq.Set("contract", native)
		}
		if history {
			pq.Set("status", "finished")
		} else {
			pq.Set("status", "open")
		}
		v, e = c.request(ctx, "GET", "/api/v4/futures/usdt/price_orders", pq, nil, "")
		if e != nil {
			return out, nil
		}
		rs, err = queryRows(v)
		if err != nil {
			return out, nil
		}
		for _, r := range rs {
			if str(r, "id") == "" {
				continue
			}
			o := gateOrder(gatePriceOrder(r), true)
			o.Algo = true
			// isProtectionType does not recognise "trigger", so a price order
			// read back as trigger could not be found by ReplaceProtection and
			// a second stop was left on the venue. Use a canonical stop type.
			o.Type = "stop_loss"
			setExitTrigger(&o)
			out = append(out, o)
		}
	}
	return out, nil
}

func (c *Client) gatePositions(ctx context.Context, symbol string) ([]Position, error) {
	v, e := c.request(ctx, "GET", "/api/v4/futures/usdt/positions", nil, nil, "")
	if e != nil {
		return nil, e
	}
	rs, err := queryRows(v)
	if err != nil {
		return nil, err
	}
	var out []Position
	for _, r := range rs {
		size := str(r, "size")
		if str(r, "contract") == "" || !number(size) || !nonzero(size) {
			continue
		}
		sym := strings.ReplaceAll(str(r, "contract"), "_", "")
		if symbol != "" && gateSymbol(sym) != gateSymbol(symbol) {
			continue
		}
		side := "long"
		if strings.HasPrefix(size, "-") {
			side = "short"
		}
		mode := strings.ToLower(str(r, "margin_mode"))
		if mode != "isolated" {
			mode = "cross"
		}
		out = append(out, Position{
			Symbol: sym, Side: side, Amount: abs(size),
			EntryPrice: str(r, "entry_price"), MarkPrice: str(r, "mark_price"),
			UnrealizedPnL: str(r, "unrealised_pnl"), MarginMode: mode,
			PositionSide: "net", Leverage: str(r, "leverage"),
			LiquidationPrice: firstText(r, "liq_price", "liquidationPrice"),
		})
	}
	return out, nil
}

// gateSpotLast reads the public spot ticker price. Gate's spot market BUY
// takes `amount` as the quote currency to spend, so a base-coin quantity must
// be converted with this price before it is sent.
func (c *Client) gateSpotLast(ctx context.Context, symbol string) (string, error) {
	v, e := c.request(ctx, "GET", "/api/v4/spot/tickers", values("currency_pair", gateSymbol(symbol)), nil, "")
	if e != nil {
		return "", e
	}
	rows, e := queryRows(v)
	if e != nil || len(rows) == 0 {
		return "", errors.New("Invalid Gate spot ticker response")
	}
	last := firstText(rows[0], "last")
	if !positive(last) {
		return "", errors.New("Gate spot ticker has no usable last price")
	}
	return last, nil
}

func (c *Client) gatePlace(ctx context.Context, r OrderRequest) (Order, error) {
	wireID := gateText(r.ClientID)
	body := map[string]any{"text": wireID}
	var q url.Values
	if c.cfg.Market == Spot {
		native := gateSymbol(r.Symbol)
		// Gate V4 spot order creation reads currency_pair from the JSON body,
		// while the order pages and cancel endpoint read it from the query.
		// Sending `symbol` in the body is ignored and the venue rejects the
		// request with "Missing required parameter: currency_pair".
		q = values("currency_pair", native)
		body["currency_pair"] = native
		body["side"] = r.Side
		body["type"] = map[string]string{"market": "market", "limit": "limit"}[r.Type]
		body["amount"] = r.Amount
		// Gate spot market orders only accept ioc/fok; gtc is rejected. Limit
		// orders use gtc so unfilled size rests on the book.
		if r.Type == "limit" {
			body["time_in_force"] = "gtc"
			body["price"] = r.Price
		} else {
			body["time_in_force"] = "ioc"
		}
		// Gate spot market BUY reads `amount` as quote spend, while a limit
		// order reads it as a base quantity. A base-quantity market buy must be
		// converted with the ticker price; sending the base number unconverted
		// buys a price-factor less. Quote-unit and limit orders pass through.
		if r.Type == "market" && r.Side == "buy" && r.QuantityUnit != "quote" {
			last, e := c.gateSpotLast(ctx, r.Symbol)
			if e != nil {
				return Order{}, e
			}
			quote, ok := multiplyDecimal(r.Amount, last)
			if !ok || !positive(quote) {
				return Order{}, errors.New("Invalid Gate spot quote amount")
			}
			body["amount"] = quote
		}
	} else {
		native := gateSymbol(r.Symbol)
		size, e := strconv.ParseInt(r.Amount, 10, 64)
		if e != nil || size == 0 {
			return Order{}, errors.New("Gate perpetual size must be an integer contract count")
		}
		if r.Side == "sell" {
			size = -size
		}
		body["contract"] = native
		body["size"] = size
		body["price"] = "0"
		body["tif"] = "ioc"
		body["reduce_only"] = r.ReduceOnly
		if r.Type == "limit" {
			body["price"] = r.Price
			body["tif"] = "gtc"
		}
		// Gate does not attach preset TP/SL to the entry order (stp_act is a
		// self-trade-prevention flag, not protection, and is rejected without
		// an STP group). exchangeAttachesEntryProtection excludes Gate, so
		// exits are placed after the fill by the guardian instead.
	}
	path := "/api/v4/spot/orders"
	if c.cfg.Market == Perpetual {
		path = "/api/v4/futures/usdt/orders"
	}
	v, e := c.request(ctx, "POST", path, q, body, wireID)
	if e != nil {
		return Order{}, e
	}
	ack, e := c.acknowledged(v, "id", "text", wireID, true)
	if e != nil {
		return Order{}, e
	}
	// Gate can acknowledge an order with an id yet cancel it immediately;
	// finish_as carries the reason (reduce_only, depth_not_enough, small, ioc,
	// ...). Reporting that as a success hides a failed close or entry.
	if reason := gateFinishReject(ack); reason != "" {
		return Order{}, &APIError{Exchange: Gate, Code: reason, Message: c.redact(reason)}
	}
	o := Order{ID: str(ack, "id"), ClientID: r.ClientID}
	return completeOrder(o, r), nil
}

func (c *Client) gateCancel(ctx context.Context, o Order) error {
	native := gateSymbol(o.Symbol)
	if o.ID == "" && c.cfg.Market == Spot {
		// DELETE /spot/orders/ with an empty id cancels every open order on
		// the currency pair. Never send a blanket cancel for one client id.
		return errors.New("Gate spot cancel requires an order ID; refresh orders first")
	}
	path := "/api/v4/spot/orders/" + o.ID
	q := values("currency_pair", native)
	if c.cfg.Market == Perpetual {
		if o.Algo {
			// Triggered TP/SL exits live in the price_orders stream and must be
			// cancelled through that endpoint, not the regular order endpoint.
			path = "/api/v4/futures/usdt/price_orders/" + o.ID
		} else {
			path = "/api/v4/futures/usdt/orders/" + o.ID
		}
		q = nil
	}
	v, e := c.request(ctx, "DELETE", path, q, nil, o.ClientID)
	if e != nil {
		return e
	}
	if o.Algo && c.cfg.Market == Perpetual {
		return nil // price_orders cancel returns [] with no id/text
	}
	_, e = c.acknowledged(v, "id", "text", gateText(o.ClientID), o.ID == "")
	return e
}

func (c *Client) gateProtect(ctx context.Context, p Position, price, kind, id string) (Order, error) {
	wireID := gateText(id)
	contract := gateSymbol(p.Symbol)
	size, e := strconv.ParseInt(p.Amount, 10, 64)
	if e != nil || size <= 0 {
		return Order{}, errors.New("Gate protection size must be an integer contract count")
	}
	// For a reduce-only close the size sign is the trade direction: selling to
	// close a long is negative, buying to close a short is positive. The old
	// code negated shorts, which sent a positive (buy) size for a long stop:
	// reduce-only then cancelled it on trigger, leaving the position exposed.
	if p.Side == "long" {
		size = -size
	}
	// Gate price-triggered orders use a nested {initial, trigger} structure at
	// POST /futures/{settle}/price_orders (underscore). The old flat body at
	// price-orders returned 404 and every protective order was lost.
	initial := map[string]any{
		"contract":    contract,
		"size":        size,
		"price":       "0", // market order once triggered
		"tif":         "ioc",
		"text":        wireID,
		"reduce_only": true,
	}
	// Use a signed partial close instead of close=true. Gate rejects close=true
	// on hedge/dual-mode accounts ("isclose in dual mode cannot be true"); a
	// signed size works for both one-way and dual-mode positions. rule is 2
	// (price falls to) for a long stop / short take-profit and 1 otherwise.
	rule := 2
	if p.Side == "short" {
		rule = 1
	}
	if kind == "take_profit" {
		if p.Side == "long" {
			rule = 1
		} else {
			rule = 2
		}
	}
	body := map[string]any{
		"initial": initial,
		"trigger": map[string]any{
			"strategy_type": 0,
			"price_type":    0, // latest trade price
			"price":         price,
			"rule":          rule,
		},
	}
	v, e := c.request(ctx, "POST", "/api/v4/futures/usdt/price_orders", nil, body, wireID)
	if e != nil {
		return Order{}, e
	}
	// The create response is {"id": <order id>} and carries no text field, so
	// acknowledge on id alone (clientOnly=false).
	ack, e := c.acknowledged(v, "id", "text", wireID, false)
	if e != nil {
		return Order{}, e
	}
	o := Order{ID: str(ack, "id"), ClientID: id, Algo: true, Type: kind, TriggerPrice: price, Symbol: p.Symbol, ReduceOnly: true}
	setExitTrigger(&o)
	return o, nil
}

func (c *Client) gateLeverages(ctx context.Context, symbol string) ([]LeverageSetting, error) {
	v, e := c.request(ctx, "GET", "/api/v4/futures/usdt/positions", nil, nil, "")
	if e != nil {
		return nil, e
	}
	rs, err := queryRows(v)
	if err != nil {
		return nil, err
	}
	var out []LeverageSetting
	for _, r := range rs {
		sym := strings.ReplaceAll(str(r, "contract"), "_", "")
		if sym == "" || symbol != "" && sym != symbol {
			continue
		}
		mode := strings.ToLower(str(r, "margin_mode"))
		if mode != "isolated" {
			mode = "cross"
		}
		out = appendLeverage(out, sym, mode, "net", str(r, "leverage"))
	}
	return out, nil
}

func (c *Client) gatePositionMode(ctx context.Context) (string, error) {
	v, e := c.request(ctx, "GET", "/api/v4/futures/usdt/positions", nil, nil, "")
	if e != nil {
		return "", e
	}
	rs, err := queryRows(v)
	if err != nil {
		return "", err
	}
	for _, r := range rs {
		// Gate reports the position mode as "dual", and dual-mode rows can
		// carry "dual_long"/"dual_short" instead. All of them mean hedge;
		// only a plain "single" (or missing mode) is one-way.
		mode := strings.ToLower(str(r, "mode"))
		if mode == "dual" || strings.HasPrefix(mode, "dual_") {
			return "hedge", nil
		}
	}
	return "net", nil
}
