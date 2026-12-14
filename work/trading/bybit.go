package trading

import (
	"context"
	"errors"
	"strconv"
	"strings"
)

// Bybit V5 adapter. It follows the same safety rules as the existing venues:
// client order IDs (orderLinkId) are used for acknowledgement checks and
// unknown write outcomes are reconciled by ID before a caller retries.

func bybitRows(v any) ([]map[string]any, error) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("Invalid Bybit response object")
	}
	list, exists := m["list"]
	if !exists {
		return []map[string]any{}, nil
	}
	return queryRows(list)
}

func bybitCategory(c *Client) string {
	if c.cfg.Market == Spot {
		return "spot"
	}
	return "linear"
}

func bybitSide(side string) string {
	if strings.EqualFold(side, "buy") {
		return "Buy"
	}
	return "Sell"
}

func bybitSideBack(side string) string {
	return strings.ToLower(side)
}

func bybitPositionSide(idx string) string {
	switch idx {
	case "1":
		return "long"
	case "2":
		return "short"
	default:
		return "net"
	}
}

func bybitPositionIdx(p Position, side string) string {
	if p.PositionSide == "long" {
		return "1"
	}
	if p.PositionSide == "short" {
		return "2"
	}
	if strings.EqualFold(side, "buy") {
		return "1"
	}
	return "2"
}

// bybitFreeBalance derives spendable balance for unified accounts. Their coin
// rows leave availableToWithdraw empty and may omit availableBalance entirely;
// walletBalance/equity alone would overstate the amount usable for spot orders
// because open orders and positions reserve margin.
func bybitFreeBalance(row map[string]any) string {
	if v := firstText(row, "availableToWithdraw", "availableBalance", "free"); v != "" && number(v) {
		return v
	}
	free := firstText(row, "walletBalance", "equity")
	if free == "" || !number(free) {
		return ""
	}
	for _, key := range []string{"totalOrderIM", "totalPositionIM"} {
		if reserved := str(row, key); number(reserved) {
			if rest, ok := subtractDecimal(free, reserved); ok {
				free = rest
			}
		}
	}
	return free
}

func (c *Client) bybitBalances(ctx context.Context) ([]Balance, error) {
	account := "UNIFIED"
	if c.cfg.Market == Spot {
		account = "SPOT"
	}
	v, e := c.request(ctx, "GET", "/v5/account/wallet-balance", values("accountType", account), nil, "")
	if c.cfg.Market == Spot && e != nil && strings.Contains(strings.ToLower(e.Error()), "unified") {
		// Unified trading accounts hold spot coins too but reject accountType=SPOT
		// with 10001. Retry once with UNIFIED instead of failing every spot query.
		v, e = c.request(ctx, "GET", "/v5/account/wallet-balance", values("accountType", "UNIFIED"), nil, "")
	}
	if e != nil {
		return nil, e
	}
	rs, e := bybitRows(v)
	if e != nil {
		return nil, e
	}
	out := make([]Balance, 0, len(rs))
	for _, r := range rs {
		// The V5 wallet-balance response nests per-coin rows under
		// result.list[].coin[]. Older/test fixtures used a flat row. Support
		// both shapes so a real UNIFIED account parses correctly.
		coins := []map[string]any{}
		if raw, ok := r["coin"]; ok {
			if rows, e := queryRows(raw); e == nil && len(rows) > 0 {
				for _, cr := range rows {
					if str(cr, "coin") != "" {
						coins = append(coins, cr)
					}
				}
			}
		}
		if len(coins) == 0 {
			coins = append(coins, r)
		}
		for _, c := range coins {
			b := Balance{
				Asset: str(c, "coin"),
				// UNIFIED accounts may leave availableToWithdraw blank while
				// reporting walletBalance / equity. bybitFreeBalance subtracts
				// reserved margin so the free amount is not overstated.
				Free:   bybitFreeBalance(c),
				Locked: str(c, "locked"),
				Total:  firstText(c, "equity", "walletBalance"),
			}
			if b.Asset == "" || !number(b.Free) || !number(b.Total) {
				return nil, errors.New("Invalid Bybit balance row")
			}
			if b.Locked == "" {
				b.Locked = "0"
			}
			out = append(out, b)
		}
	}
	return out, nil
}

func bybitOrder(r map[string]any) Order {
	o := Order{
		ID:           firstText(r, "orderId"),
		ClientID:     str(r, "orderLinkId"),
		Symbol:       str(r, "symbol"),
		Side:         bybitSideBack(str(r, "side")),
		Type:         strings.ToLower(str(r, "orderType")),
		Amount:       firstText(r, "qty"),
		Price:        str(r, "price"),
		AvgPrice:     str(r, "avgPrice"),
		Filled:       str(r, "cumExecQty"),
		Status:       strings.ToLower(str(r, "orderStatus")),
		TriggerPrice: str(r, "triggerPrice"),
		Time:         firstText(r, "createTime", "updatedTime"),
		ReduceOnly:   str(r, "reduceOnly") == "true",
	}
	// Bybit reports attached TP/SL as stopOrderType StopLoss/TakeProfit and
	// trigger-price condition orders (Protect) as Stop. Normalise to the
	// adapter's canonical stop_loss/take_profit types: the raw "stoploss" was
	// not in isProtectionType, so ReplaceProtection refused to touch these
	// orders and could leave a second stop on the venue.
	if kind := strings.ToLower(str(r, "stopOrderType")); kind == "stoploss" || kind == "takeprofit" || kind == "stop" {
		o.Algo = true
		switch kind {
		case "stoploss", "stop":
			o.Type = "stop_loss"
		case "takeprofit":
			o.Type = "take_profit"
		}
		if o.Amount == "" {
			o.Amount = str(r, "qty")
		}
		setExitTrigger(&o)
	}
	if o.Filled == "" {
		o.Filled = "0"
	}
	return o
}

func (c *Client) bybitOrders(ctx context.Context, symbol string, history bool) ([]Order, error) {
	base := "/v5/order/realtime"
	if history {
		base = "/v5/order/history"
	}
	q := values("category", bybitCategory(c), "limit", historyLimit(history))
	if symbol != "" {
		q.Set("symbol", symbol)
	} else if c.cfg.Market == Perpetual {
		// Bybit linear order pages need symbol or settleCoin.
		q.Set("settleCoin", "USDT")
	}
	v, e := c.request(ctx, "GET", base, q, nil, "")
	if e != nil {
		return nil, e
	}
	rs, e := bybitRows(v)
	if e != nil {
		return nil, e
	}
	var out []Order
	seen := map[string]bool{}
	for _, r := range rs {
		if str(r, "orderId") == "" || str(r, "symbol") == "" {
			return nil, errors.New("Invalid Bybit order row")
		}
		o := bybitOrder(r)
		key := o.ID + ":" + o.ClientID
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, o)
	}
	// Bybit keeps conditional exits in a separate order stream.
	if c.cfg.Market == Perpetual {
		q.Set("stopOrder", "true")
		v, e = c.request(ctx, "GET", base, q, nil, "")
		if e != nil {
			return out, e
		}
		rs, e = bybitRows(v)
		if e != nil {
			return out, e
		}
		for _, r := range rs {
			if str(r, "orderId") == "" {
				continue
			}
			o := bybitOrder(r)
			key := o.ID + ":" + o.ClientID
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, o)
		}
	}
	return out, nil
}

func (c *Client) bybitPositions(ctx context.Context, symbol string) ([]Position, error) {
	q := values("category", "linear")
	if symbol != "" {
		q.Set("symbol", symbol)
	} else {
		// Bybit requires one of symbol / settleCoin on linear positions.
		q.Set("settleCoin", "USDT")
	}
	v, e := c.request(ctx, "GET", "/v5/position/list", q, nil, "")
	if e != nil {
		return nil, e
	}
	rs, e := bybitRows(v)
	if e != nil {
		return nil, e
	}
	var out []Position
	for _, r := range rs {
		size := str(r, "size")
		if str(r, "symbol") == "" || !number(size) || !nonzero(size) {
			continue
		}
		side := "long"
		if strings.EqualFold(str(r, "side"), "sell") {
			side = "short"
		}
		mode := strings.ToLower(str(r, "marginMode"))
		if mode != "cross" && mode != "isolated" {
			mode = "cross"
		}
		out = append(out, Position{
			Symbol:           str(r, "symbol"),
			Side:             side,
			Amount:           size,
			EntryPrice:       str(r, "avgPrice"),
			MarkPrice:        str(r, "markPrice"),
			UnrealizedPnL:    str(r, "unrealisedPnl"),
			MarginMode:       mode,
			PositionSide:     bybitPositionSide(str(r, "positionIdx")),
			Leverage:         str(r, "leverage"),
			LiquidationPrice: firstText(r, "liqPrice", "liquidationPrice"),
		})
	}
	return out, nil
}

func (c *Client) bybitPlace(ctx context.Context, r OrderRequest) (Order, error) {
	body := map[string]any{
		"category":    bybitCategory(c),
		"symbol":      r.Symbol,
		"side":        bybitSide(r.Side),
		"orderType":   map[string]string{"market": "Market", "limit": "Limit"}[r.Type],
		"qty":         r.Amount,
		"orderLinkId": r.ClientID,
		"reduceOnly":  r.ReduceOnly,
		"timeInForce": "GTC",
	}
	if r.Type == "limit" {
		body["price"] = r.Price
	}
	if c.cfg.Market == Spot && r.Type == "market" {
		// Bybit spot market orders default to marketUnit=quoteCoin (the qty
		// is the quote spend). A qty expressed in base coins must say so,
		// otherwise the order spends the base number in quote currency and
		// the filled size is off by a price factor.
		if r.QuantityUnit == "quote" {
			body["marketUnit"] = "quoteCoin"
		} else {
			body["marketUnit"] = "baseCoin"
		}
	}
	if c.cfg.Market == Perpetual {
		// One-way accounts reject a non-zero positionIdx; hedge accounts
		// require one. Query the mode instead of always sending long/short.
		idx := "0"
		if mode, e := c.bybitPositionMode(ctx); e == nil && mode == "hedge" {
			idx = bybitPositionIdx(Position{PositionSide: r.PositionSide}, r.Side)
		}
		body["positionIdx"] = idx
		if r.MarginMode != "" {
			body["marginMode"] = r.MarginMode
		}
		if r.stopLoss != "" {
			body["stopLoss"] = r.stopLoss
		}
		if r.takeProfit != "" {
			body["takeProfit"] = r.takeProfit
		}
	}
	v, e := c.request(ctx, "POST", "/v5/order/create", nil, body, r.ClientID)
	if e != nil {
		return Order{}, e
	}
	ack, e := c.acknowledged(v, "orderId", "orderLinkId", r.ClientID, true)
	if e != nil {
		return Order{}, e
	}
	o := Order{ID: str(ack, "orderId"), ClientID: r.ClientID}
	return completeOrder(o, r), nil
}

func (c *Client) bybitCancel(ctx context.Context, o Order) error {
	body := map[string]any{"category": bybitCategory(c), "symbol": o.Symbol}
	if o.ID != "" {
		body["orderId"] = o.ID
	} else {
		body["orderLinkId"] = o.ClientID
	}
	v, e := c.request(ctx, "POST", "/v5/order/cancel", nil, body, o.ClientID)
	if e != nil {
		return e
	}
	_, e = c.acknowledged(v, "orderId", "orderLinkId", o.ClientID, o.ID == "")
	return e
}

func (c *Client) bybitProtect(ctx context.Context, p Position, price, kind, id string) (Order, error) {
	triggerDirection := "2"
	if p.Side == "short" {
		triggerDirection = "1"
	}
	if (kind == "stop_loss" && p.Side == "short") || (kind == "take_profit" && p.Side == "long") {
		triggerDirection = "1"
	}
	if (kind == "stop_loss" && p.Side == "long") || (kind == "take_profit" && p.Side == "short") {
		triggerDirection = "2"
	}
	side := closeSide(p)
	// One-way accounts reject a non-zero positionIdx; hedge accounts require
	// one. Match bybitPlace by querying the account mode instead of always
	// deriving long/short from the position side.
	idx := "0"
	if mode, e := c.bybitPositionMode(ctx); e == nil && mode == "hedge" {
		idx = bybitPositionIdx(p, side)
	}
	body := map[string]any{
		"category":         "linear",
		"symbol":           p.Symbol,
		"side":             bybitSide(side),
		"orderType":        "Market",
		"qty":              p.Amount,
		"triggerPrice":     price,
		"triggerDirection": triggerDirection,
		"timeInForce":      "GTC",
		"reduceOnly":       true,
		"closeOnTrigger":   true,
		"orderLinkId":      id,
		"positionIdx":      idx,
	}
	v, e := c.request(ctx, "POST", "/v5/order/create", nil, body, id)
	if e != nil {
		return Order{}, e
	}
	ack, e := c.acknowledged(v, "orderId", "orderLinkId", id, true)
	if e != nil {
		return Order{}, e
	}
	o := Order{ID: str(ack, "orderId"), ClientID: id, Algo: true, Type: kind, TriggerPrice: price, Symbol: p.Symbol, Side: side, ReduceOnly: true}
	setExitTrigger(&o)
	return o, nil
}

func (c *Client) bybitLeverages(ctx context.Context, symbol string) ([]LeverageSetting, error) {
	// Per-symbol leverage tiers live in instruments-info under leverageFilter.
	q := values("category", bybitCategory(c))
	if symbol != "" {
		q.Set("symbol", symbol)
	}
	v, e := c.request(ctx, "GET", "/v5/market/instruments-info", q, nil, "")
	if e != nil {
		return nil, e
	}
	rs, e := bybitRows(v)
	if e != nil {
		return nil, e
	}
	var out []LeverageSetting
	for _, row := range rs {
		sym := strings.ToUpper(firstText(row, "symbol"))
		if sym == "" || symbol != "" && sym != strings.ToUpper(symbol) {
			continue
		}
		best := firstText(obj(row["leverageFilter"]), "maxLeverage", "max_leverage")
		if best == "" {
			best = firstText(row, "leverage", "maxLeverage", "max_leverage")
		}
		out = appendLeverage(out, sym, "cross", "net", best)
	}
	return out, nil
}

func (c *Client) bybitPositionMode(ctx context.Context) (string, error) {
	v, e := c.request(ctx, "GET", "/v5/account/info", nil, nil, "")
	if e != nil {
		return "", e
	}
	m, ok := v.(map[string]any)
	if !ok {
		return "", errors.New("Invalid Bybit account settings")
	}
	switch strings.ToLower(firstText(m, "positionMode", "posMode")) {
	case "1", "hedge", "long_short_mode":
		return "hedge", nil
	case "0", "one_way_mode", "oneway":
		return "net", nil
	}
	// /v5/account/info on standard accounts omits positionMode. Ask the raw
	// position list: a hedge account returns positionIdx 1/2 rows even with a
	// zero size, while a one-way account only ever returns idx 0. Judging the
	// wire rows (not just open positions) lets the first hedge-mode order carry
	// the required 1/2 instead of being rejected for positionIdx=0.
	q := values("category", "linear", "settleCoin", "USDT")
	v2, e := c.request(ctx, "GET", "/v5/position/list", q, nil, "")
	if e == nil {
		if rs, re := bybitRows(v2); re == nil {
			for _, r := range rs {
				switch str(r, "positionIdx") {
				case "1", "2":
					return "hedge", nil
				}
			}
		}
	}
	// Fall back to the parsed open positions when the raw rows are unavailable.
	ps, e := c.bybitPositions(ctx, "")
	if e != nil {
		return "net", nil
	}
	for _, p := range ps {
		if p.PositionSide != "net" {
			return "hedge", nil
		}
	}
	return "net", nil
}

// bybitStep is used only to format contract size when the caller asks for an
// integer contract count; qty is base coins on Bybit linear contracts.
func bybitStep(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}
