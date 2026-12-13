package trading

import (
	"context"
	"errors"
	"net/url"
	"strings"
)

func (c *Client) utaCategory() string {
	if c.cfg.Market == Spot {
		return "SPOT"
	}
	return "USDT-FUTURES"
}

func utaNumber(s string) bool {
	return len(s) <= 80 && decimalPattern.MatchString(strings.TrimPrefix(s, "-"))
}

func (c *Client) utaBalances(ctx context.Context) ([]Balance, error) {
	v, err := c.request(ctx, "GET", "/api/v3/account/assets", nil, nil, "")
	if err != nil {
		return nil, err
	}
	rs, err := objectRows(v, "assets")
	if err != nil {
		return nil, err
	}
	out := make([]Balance, 0, len(rs))
	for _, r := range rs {
		b := Balance{Asset: str(r, "coin"), Free: str(r, "available"), Locked: str(r, "locked"), Total: str(r, "balance")}
		if b.Asset == "" || !utaNumber(b.Free) || !utaNumber(b.Locked) || !utaNumber(b.Total) {
			return nil, errors.New("Invalid Bitget unified balance row")
		}
		out = append(out, b)
	}
	return out, nil
}

func utaOrder(r map[string]any, strategy string) (Order, error) {
	o := Order{ID: str(r, "orderId"), ClientID: str(r, "clientOid"), Symbol: strings.ToUpper(str(r, "symbol")), Side: strings.ToLower(str(r, "side")), Type: str(r, "orderType"), Amount: str(r, "qty"), Price: str(r, "price"), AvgPrice: firstText(r, "avgPrice", "priceAvg"), Filled: str(r, "cumExecQty"), Status: str(r, "orderStatus"), Algo: strategy != ""}
	o.PositionSide = normalizedPositionSide(str(r, "posSide"))
	o.ReduceOnly = str(r, "reduceOnly") == "yes"
	o.StopLoss, o.TakeProfit = positiveText(str(r, "stopLoss")), positiveText(str(r, "takeProfit"))
	if o.ID == "" || o.Symbol == "" {
		return Order{}, errors.New("Invalid Bitget unified order row")
	}
	if strategy != "" {
		o.Status = str(r, "status")
		o.Type = strategy
		sl, tp := str(r, "stopLoss"), str(r, "takeProfit")
		switch {
		case sl != "" && tp != "":
			o.TriggerPrice = "SL " + sl + " / TP " + tp
		case sl != "":
			o.Type = "stop_loss"
			o.TriggerPrice = sl
		case tp != "":
			o.Type = "take_profit"
			o.TriggerPrice = tp
		default:
			o.TriggerPrice = str(r, "triggerPrice")
		}
	} else {
		if str(r, "category") == "SPOT" && o.Type == "market" && o.Side == "buy" && str(r, "amount") != "" {
			o.Amount = str(r, "amount")
		}
		if !utaNumber(o.Amount) {
			return Order{}, errors.New("Invalid Bitget unified order quantity")
		}
	}
	return o, nil
}

func (c *Client) utaOrderPages(ctx context.Context, path string, q url.Values, history bool) ([]Order, error) {
	var out []Order
	seen := map[string]bool{}
	for {
		v, err := c.request(ctx, "GET", path, q, nil, "")
		if err != nil {
			return out, err
		}
		rs, err := objectRows(v, "list")
		if err != nil {
			return out, err
		}
		for _, r := range rs {
			o, err := utaOrder(r, "")
			if err != nil {
				return out, err
			}
			if o.Symbol == q.Get("symbol") || q.Get("symbol") == "" {
				out = append(out, o)
			}
		}
		cursor := str(obj(v), "cursor")
		if history || len(rs) < 100 || cursor == "" {
			return out, nil
		}
		if seen[cursor] {
			return out, errors.New("Bitget unified order cursor repeated")
		}
		seen[cursor] = true
		q.Set("cursor", cursor)
	}
}

func (c *Client) utaOrders(ctx context.Context, symbol string, history bool) ([]Order, error) {
	path := "/api/v3/trade/unfilled-orders"
	if history {
		path = "/api/v3/trade/history-orders"
	}
	q := values("category", c.utaCategory(), "limit", "100")
	if symbol != "" {
		q.Set("symbol", symbol)
	}
	out, err := c.utaOrderPages(ctx, path, q, history)
	if err != nil {
		return out, err
	}
	path = "/api/v3/trade/unfilled-strategy-orders"
	if history {
		path = "/api/v3/trade/history-strategy-orders"
	}
	for _, strategy := range []string{"tpsl", "trigger"} {
		q := values("category", c.utaCategory(), "type", strategy)
		if history {
			q.Set("limit", "100")
			v, err := c.request(ctx, "GET", path, q, nil, "")
			if err != nil {
				return out, err
			}
			rs, err := objectRows(v, "list")
			if err != nil {
				return out, err
			}
			for _, r := range rs {
				o, err := utaOrder(r, strategy)
				if err != nil {
					return out, err
				}
				if symbol == "" || o.Symbol == symbol {
					out = append(out, o)
				}
			}
		} else {
			v, err := c.request(ctx, "GET", path, q, nil, "")
			if err != nil {
				return out, err
			}
			rs, err := queryRows(v)
			if err != nil {
				return out, err
			}
			for _, r := range rs {
				o, err := utaOrder(r, strategy)
				if err != nil {
					return out, err
				}
				if symbol == "" || o.Symbol == symbol {
					out = append(out, o)
				}
			}
		}
	}
	return out, nil
}

func (c *Client) utaPositions(ctx context.Context, symbol string) ([]Position, error) {
	q := values("category", "USDT-FUTURES")
	if symbol != "" {
		q.Set("symbol", symbol)
	}
	v, err := c.request(ctx, "GET", "/api/v3/position/current-position", q, nil, "")
	if err != nil {
		return nil, err
	}
	rs, err := objectRows(v, "list")
	if err != nil {
		return nil, err
	}
	var out []Position
	for _, r := range rs {
		sym, amount := strings.ToUpper(str(r, "symbol")), str(r, "total")
		if sym == "" || !utaNumber(amount) || strings.HasPrefix(amount, "-") {
			return nil, errors.New("Invalid Bitget unified position row")
		}
		if symbol != "" && sym != symbol {
			continue
		}
		if !nonzero(amount) {
			continue
		}
		if !strings.HasSuffix(sym, "USDT") {
			return nil, errors.New("Unsupported Bitget unified settlement currency")
		}
		side := str(r, "posSide")
		if side != "long" && side != "short" {
			return nil, errors.New("Unsupported Bitget unified position side")
		}
		ps := side
		switch str(r, "holdMode") {
		case "one_way_mode":
			ps = "net"
		case "hedge_mode":
		default:
			return nil, errors.New("Unsupported Bitget unified holding mode")
		}
		mode := str(r, "marginMode")
		switch mode {
		case "crossed":
			mode = "cross"
		case "isolated":
		default:
			return nil, errors.New("Unsupported Bitget unified margin mode")
		}
		out = append(out, Position{Symbol: sym, Side: side, Amount: amount, EntryPrice: str(r, "avgPrice"), MarkPrice: str(r, "markPrice"), UnrealizedPnL: str(r, "unrealisedPnl"), MarginMode: mode, PositionSide: ps, LiquidationPrice: firstText(r, "liqPrice", "liquidationPrice")})
	}
	return out, nil
}

func utaMargin(mode string) string {
	if mode == "isolated" {
		return "isolated"
	}
	return "crossed"
}

func (c *Client) utaPlace(ctx context.Context, r OrderRequest) (Order, error) {
	b := map[string]any{"category": c.utaCategory(), "symbol": r.Symbol, "side": r.Side, "orderType": r.Type, "qty": r.Amount, "clientOid": r.ClientID}
	if r.Type == "limit" {
		b["price"] = r.Price
		b["timeInForce"] = "gtc"
	}
	if c.cfg.Market == Spot {
		b["autoBorrow"] = "no"
	} else {
		b["marginMode"] = utaMargin(r.MarginMode)
		ps := r.PositionSide
		if ps == "long" || ps == "short" {
			b["posSide"] = ps
			if r.ReduceOnly && (ps == "long" && r.Side != "sell" || ps == "short" && r.Side != "buy") {
				return Order{}, errors.New("A closing hedge order must oppose the held side")
			}
		} else if r.ReduceOnly {
			b["reduceOnly"] = "yes"
		}
	}
	if r.stopLoss != "" {
		b["stopLoss"], b["slTriggerBy"], b["slOrderType"] = r.stopLoss, "mark", "market"
	}
	if r.takeProfit != "" {
		b["takeProfit"], b["tpTriggerBy"], b["tpOrderType"] = r.takeProfit, "mark", "market"
	}
	v, err := c.request(ctx, "POST", "/api/v3/trade/place-order", nil, b, r.ClientID)
	if err != nil {
		return Order{}, err
	}
	ack, err := c.acknowledged(v, "orderId", "clientOid", r.ClientID, r.ReduceOnly)
	if err != nil {
		return Order{}, err
	}
	return completeOrder(Order{ID: str(ack, "orderId"), ClientID: r.ClientID}, r), nil
}

func (c *Client) utaCancel(ctx context.Context, o Order) error {
	path := "/api/v3/trade/cancel-order"
	b := map[string]any{}
	if o.ID != "" {
		b["orderId"] = o.ID
	} else {
		b["clientOid"] = o.ClientID
	}
	if o.Algo {
		path = "/api/v3/trade/cancel-strategy-order"
	} else {
		b["category"] = c.utaCategory()
	}
	v, err := c.request(ctx, "POST", path, nil, b, o.ClientID)
	if err != nil {
		return err
	}
	if o.Algo && v == nil {
		return nil
	}
	r := obj(v)
	if o.ID != "" && str(r, "orderId") == o.ID || o.ID == "" && str(r, "clientOid") == o.ClientID {
		return nil
	}
	return &UnknownOutcome{ClientID: o.ClientID}
}

func (c *Client) utaProtect(ctx context.Context, p Position, price, kind, id string) (Order, error) {
	b := map[string]any{"category": "USDT-FUTURES", "symbol": p.Symbol, "type": "tpsl", "side": closeSide(p), "tpslMode": "partial", "qty": p.Amount, "marginMode": utaMargin(p.MarginMode), "clientOid": id}
	if p.PositionSide == "net" {
		b["reduceOnly"] = "yes"
	} else {
		b["posSide"] = p.PositionSide
	}
	if kind == "stop_loss" {
		b["stopLoss"] = price
		b["slTriggerBy"] = "mark"
		b["slOrderType"] = "market"
	} else {
		b["takeProfit"] = price
		b["tpTriggerBy"] = "mark"
		b["tpOrderType"] = "market"
	}
	v, err := c.request(ctx, "POST", "/api/v3/trade/place-strategy-order", nil, b, id)
	if err != nil {
		return Order{}, err
	}
	ack, err := c.acknowledged(v, "orderId", "clientOid", id, false)
	if err != nil {
		return Order{}, err
	}
	o := Order{ID: str(ack, "orderId"), ClientID: id, Symbol: p.Symbol, Side: closeSide(p), Type: kind, Amount: p.Amount, TriggerPrice: price, Algo: true, PositionSide: p.PositionSide, ReduceOnly: true}
	setExitTrigger(&o)
	return o, nil
}
