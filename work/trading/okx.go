package trading

import (
	"context"
	"errors"
	"strings"
)

func (c *Client) okxBalances(ctx context.Context) ([]Balance, error) {
	v, e := c.request(ctx, "GET", "/api/v5/account/balance", nil, nil, "")
	if e != nil {
		return nil, e
	}
	var out []Balance
	accounts, e := queryRows(v)
	if e != nil {
		return nil, e
	}
	for _, a := range accounts {
		details, e := queryRows(a["details"])
		if e != nil {
			return nil, e
		}
		for _, r := range details {
			free := str(r, "availBal")
			if free == "" {
				free = str(r, "availEq")
			}
			if str(r, "ccy") == "" || !number(free) || !number(str(r, "cashBal")) {
				return nil, errors.New("Invalid exchange balance row")
			}
			out = append(out, Balance{Asset: str(r, "ccy"), Free: free, Locked: str(r, "frozenBal"), Total: str(r, "cashBal")})
		}
	}
	return out, nil
}
func okxOrder(r map[string]any, algo bool) Order {
	o := Order{ID: str(r, "ordId"), ClientID: str(r, "clOrdId"), Symbol: str(r, "instId"), Side: str(r, "side"), Type: str(r, "ordType"), Amount: str(r, "sz"), Price: str(r, "px"), AvgPrice: str(r, "avgPx"), Filled: str(r, "accFillSz"), Status: str(r, "state"), Time: firstText(r, "cTime", "uTime"), Algo: algo}
	o.PositionSide = normalizedPositionSide(str(r, "posSide"))
	o.ReduceOnly = str(r, "reduceOnly") == "true"
	o.StopLoss, o.TakeProfit = positiveText(str(r, "slTriggerPx")), positiveText(str(r, "tpTriggerPx"))
	for _, child := range rows(r["attachAlgoOrds"]) {
		if v := positiveText(str(child, "slTriggerPx")); v != "" {
			o.StopLoss = v
		}
		if v := positiveText(str(child, "tpTriggerPx")); v != "" {
			o.TakeProfit = v
		}
	}
	if algo {
		o.ID = str(r, "algoId")
		o.ClientID = str(r, "algoClOrdId")
		o.TriggerPrice = o.StopLoss
		if o.TriggerPrice != "" {
			o.Type = "stop_loss"
		} else {
			o.TriggerPrice = o.TakeProfit
			o.Type = "take_profit"
		}
		if o.StopLoss != "" && o.TakeProfit != "" {
			o.Type = "tpsl"
		}
	}
	return o
}
func (c *Client) okxOrders(ctx context.Context, symbol string, history bool) ([]Order, error) {
	typ := "SPOT"
	if c.cfg.Market == Perpetual {
		typ = "SWAP"
	}
	path := "/api/v5/trade/orders-pending"
	if history {
		path = "/api/v5/trade/orders-history"
	}
	q := values("instType", typ, "limit", "100")
	if symbol != "" {
		q.Set("instId", symbol)
	}
	v, e := c.request(ctx, "GET", path, q, nil, "")
	if e != nil {
		return nil, e
	}
	var out []Order
	rs, e := queryRows(v)
	if e != nil {
		return nil, e
	}
	for _, r := range rs {
		if str(r, "ordId") == "" || str(r, "instId") == "" {
			return nil, errors.New("Invalid exchange order row")
		}
		out = append(out, okxOrder(r, false))
	}
	if c.cfg.Market == Perpetual {
		path = "/api/v5/trade/orders-algo-pending"
		if history {
			path = "/api/v5/trade/orders-algo-history"
		}
		q := values("ordType", "conditional", "instType", typ, "limit", "100")
		if symbol != "" {
			q.Set("instId", symbol)
		}
		states := []string{""}
		if history {
			states = []string{"effective", "canceled", "order_failed"}
		}
		seen := map[string]bool{}
		for _, kind := range []string{"conditional", "oco"} {
			q.Set("ordType", kind)
			for _, state := range states {
				if state != "" {
					q.Set("state", state)
				}
				v, e = c.request(ctx, "GET", path, q, nil, "")
				if e != nil {
					return out, e
				}
				rs, e = queryRows(v)
				if e != nil {
					return out, e
				}
				for _, r := range rs {
					if str(r, "algoId") == "" || str(r, "instId") == "" {
						return out, errors.New("Invalid exchange algo order row")
					}
					if id := str(r, "algoId"); !seen[id] {
						seen[id] = true
						out = append(out, okxOrder(r, true))
					}
				}
			}
		}
	}
	return out, nil
}
func (c *Client) okxPositions(ctx context.Context, symbol string) ([]Position, error) {
	q := values("instType", "SWAP")
	if symbol != "" {
		q.Set("instId", symbol)
	}
	v, e := c.request(ctx, "GET", "/api/v5/account/positions", q, nil, "")
	if e != nil {
		return nil, e
	}
	var out []Position
	rs, e := queryRows(v)
	if e != nil {
		return nil, e
	}
	for _, r := range rs {
		if str(r, "instId") == "" || !number(str(r, "pos")) {
			return nil, errors.New("Invalid exchange position row")
		}
		sym := str(r, "instId")
		if !strings.HasSuffix(sym, "-USDT-SWAP") {
			continue
		}
		a := str(r, "pos")
		if !nonzero(a) {
			continue
		}
		ps := str(r, "posSide")
		side := ps
		if ps == "net" {
			side = "long"
			if strings.HasPrefix(a, "-") {
				side = "short"
			}
		}
		if side != "long" && side != "short" {
			return nil, errors.New("Unsupported OKX position mode")
		}
		out = append(out, Position{Symbol: sym, Side: side, Amount: abs(a), EntryPrice: str(r, "avgPx"), MarkPrice: str(r, "markPx"), UnrealizedPnL: str(r, "upl"), MarginMode: str(r, "mgnMode"), PositionSide: ps, Leverage: firstText(r, "lever"), LiquidationPrice: firstText(r, "liqPx", "liquidationPrice")})
	}
	return out, nil
}
func (c *Client) okxPlace(ctx context.Context, r OrderRequest) (Order, error) {
	mode := "cash"
	if c.cfg.Market == Perpetual {
		mode = r.MarginMode
		if mode == "" {
			mode = "cross"
		}
	}
	b := map[string]any{"instId": r.Symbol, "tdMode": mode, "side": r.Side, "ordType": r.Type, "sz": r.Amount, "clOrdId": r.ClientID}
	if r.Type == "limit" {
		b["px"] = r.Price
	}
	if c.cfg.Market == Spot && r.Type == "market" {
		unit := "base_ccy"
		if r.QuantityUnit == "quote" {
			unit = "quote_ccy"
		}
		b["tgtCcy"] = unit
	}
	if c.cfg.Market == Perpetual {
		ps := r.PositionSide
		if ps == "" {
			// Net/one-way accounts require posSide=net. Hedge accounts reject
			// net and need long/short derived from the order side. Query the
			// account mode instead of always defaulting to net.
			ps = "net"
			if mode, e := c.PositionMode(ctx); e == nil && mode == "hedge" {
				if strings.EqualFold(r.Side, "buy") {
					ps = "long"
				} else {
					ps = "short"
				}
			}
		}
		b["posSide"] = ps
		if r.ReduceOnly {
			if ps == "net" {
				b["reduceOnly"] = true
			} else if ps == "long" && r.Side != "sell" || ps == "short" && r.Side != "buy" {
				return Order{}, errors.New("A closing hedge order must oppose the held side")
			}
		}
	}
	if r.stopLoss != "" || r.takeProfit != "" {
		attached := map[string]any{"attachAlgoClOrdId": r.ClientID}
		if r.stopLoss != "" {
			attached["slTriggerPx"], attached["slOrdPx"], attached["slTriggerPxType"] = r.stopLoss, "-1", "mark"
		}
		if r.takeProfit != "" {
			attached["tpTriggerPx"], attached["tpOrdPx"], attached["tpTriggerPxType"] = r.takeProfit, "-1", "mark"
		}
		b["attachAlgoOrds"] = []any{attached}
	}
	v, e := c.request(ctx, "POST", "/api/v5/trade/order", nil, b, r.ClientID)
	if e != nil {
		return Order{}, e
	}
	ack, e := c.acknowledged(v, "ordId", "clOrdId", r.ClientID, false)
	if e != nil {
		return Order{}, e
	}
	o := okxOrder(ack, false)
	o.Symbol = r.Symbol
	o.ClientID = r.ClientID
	o.Side = r.Side
	o.Type = r.Type
	o.Amount = r.Amount
	o.Price = r.Price
	return completeOrder(o, r), nil
}
func (c *Client) okxCancel(ctx context.Context, o Order) error {
	b := map[string]any{"instId": o.Symbol}
	path := "/api/v5/trade/cancel-order"
	var body any = b
	if o.Algo {
		if o.ID == "" {
			return errors.New("Algo ID is required")
		}
		b["algoId"] = o.ID
		path = "/api/v5/trade/cancel-algos"
		body = []any{b}
	} else if o.ID != "" {
		b["ordId"] = o.ID
	} else {
		b["clOrdId"] = o.ClientID
	}
	v, e := c.request(ctx, "POST", path, nil, body, o.ClientID)
	if e != nil {
		return e
	}
	key := "ordId"
	if o.Algo {
		key = "algoId"
	}
	clientKey := "clOrdId"
	if o.Algo {
		clientKey = "algoClOrdId"
	}
	if !cancelIdentityMatches(first(v), key, clientKey, o) {
		return &UnknownOutcome{ClientID: o.ClientID}
	}
	return nil
}
func (c *Client) okxProtect(ctx context.Context, p Position, price, kind, id string) (Order, error) {
	b := map[string]any{"instId": p.Symbol, "tdMode": p.MarginMode, "side": closeSide(p), "posSide": p.PositionSide, "ordType": "conditional", "sz": p.Amount, "algoClOrdId": id}
	if p.PositionSide == "net" {
		b["reduceOnly"] = true
	}
	prefix := "sl"
	if kind == "take_profit" {
		prefix = "tp"
	}
	b[prefix+"TriggerPx"] = price
	b[prefix+"OrdPx"] = "-1"
	b[prefix+"TriggerPxType"] = "mark"
	v, e := c.request(ctx, "POST", "/api/v5/trade/order-algo", nil, b, id)
	if e != nil {
		return Order{}, e
	}
	ack, e := c.acknowledged(v, "algoId", "algoClOrdId", id, false)
	if e != nil {
		return Order{}, e
	}
	o := okxOrder(ack, true)
	o.Symbol = p.Symbol
	o.ClientID = id
	o.Side = closeSide(p)
	o.Amount = p.Amount
	o.Type = kind
	o.TriggerPrice = price
	o.PositionSide, o.ReduceOnly = p.PositionSide, true
	setExitTrigger(&o)
	return o, nil
}
