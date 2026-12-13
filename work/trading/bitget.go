package trading

import (
	"context"
	"errors"
	"strings"
)

func (c *Client) bitgetBalances(ctx context.Context) ([]Balance, error) {
	path := "/api/v2/spot/account/assets"
	q := values("assetType", "all")
	if c.cfg.Market == Perpetual {
		path = "/api/v2/mix/account/accounts"
		q = values("productType", "USDT-FUTURES")
	}
	v, e := c.request(ctx, "GET", path, q, nil, "")
	if e != nil {
		return nil, e
	}
	var out []Balance
	rs, e := queryRows(v)
	if e != nil {
		return nil, e
	}
	for _, r := range rs {
		b := Balance{Asset: str(r, "coin"), Free: str(r, "available"), Locked: add(str(r, "frozen"), str(r, "locked"))}
		if c.cfg.Market == Spot && (!number(str(r, "frozen")) || !number(str(r, "locked"))) {
			return nil, errors.New("Invalid exchange balance amount")
		}
		b.Total = add(b.Free, b.Locked)
		if c.cfg.Market == Perpetual {
			b.Asset = str(r, "marginCoin")
			b.Total = str(r, "accountEquity")
			b.Locked = str(r, "locked")
			// Bitget separates the wallet's available amount ("available")
			// from the balance actually usable to open positions:
			// crossedMaxAvailable (cross) / isolatedMaxAvailable (isolated).
			// Keep both so sizing can pick the one matching the run's margin
			// mode instead of trading on the wallet-style "available".
			b.CrossOpen = str(r, "crossedMaxAvailable")
			b.IsoOpen = str(r, "isolatedMaxAvailable")
		}
		if b.Asset == "" || !number(b.Free) || !number(b.Total) {
			return nil, errors.New("Invalid exchange balance row")
		}
		out = append(out, b)
	}
	return out, nil
}
func bitgetOrder(r map[string]any, algo bool) Order {
	o := Order{ID: str(r, "orderId"), ClientID: str(r, "clientOid"), Symbol: strings.ToUpper(str(r, "symbol")), Side: str(r, "side"), Type: str(r, "orderType"), Amount: str(r, "size"), Price: str(r, "price"), AvgPrice: str(r, "priceAvg"), Filled: str(r, "baseVolume"), Status: str(r, "status"), Time: firstText(r, "createTime", "uTime", "cTime"), Algo: algo}
	o.PositionSide = normalizedPositionSide(str(r, "posSide"))
	o.ReduceOnly = strings.EqualFold(str(r, "reduceOnly"), "yes") || strings.EqualFold(str(r, "reduceOnly"), "true") || str(r, "tradeSide") == "close"
	o.StopLoss, o.TakeProfit = positiveText(str(r, "presetStopLossPrice")), positiveText(str(r, "presetStopSurplusPrice"))
	if o.Price == "" {
		o.Price = str(r, "priceAvg")
	}
	if o.Status == "" {
		o.Status = str(r, "state")
	}
	if algo {
		o.Type = str(r, "planType")
		o.TriggerPrice = str(r, "triggerPrice")
		if o.Status == "" {
			o.Status = str(r, "planStatus")
		}
		if isProtectionType(o.Type) {
			o.ReduceOnly = true
			if str(r, "posMode") == "one_way_mode" {
				o.PositionSide = "net"
			}
			if o.PositionSide == "long" {
				o.Side = "sell"
			}
			if o.PositionSide == "short" {
				o.Side = "buy"
			}
			if hold := str(r, "holdSide"); hold != "" {
				switch hold {
				case "long":
					o.Side, o.PositionSide = "sell", "long"
				case "short":
					o.Side, o.PositionSide = "buy", "short"
				case "buy":
					o.Side, o.PositionSide = "sell", "net"
				case "sell":
					o.Side, o.PositionSide = "buy", "net"
				}
			}
			setExitTrigger(&o)
		}
	}
	return o
}
func (c *Client) bitgetOrders(ctx context.Context, symbol string, history bool) ([]Order, error) {
	base := "/api/v2/spot/trade/"
	q := values("limit", "100")
	if symbol != "" {
		q.Set("symbol", symbol)
	}
	name := "unfilled-orders"
	if c.cfg.Market == Perpetual {
		base = "/api/v2/mix/order/"
		q.Set("productType", "USDT-FUTURES")
		name = "orders-pending"
	}
	if history {
		name = "history-orders"
		if c.cfg.Market == Perpetual {
			name = "orders-history"
		}
	}
	v, e := c.request(ctx, "GET", base+name, q, nil, "")
	if e != nil {
		return nil, e
	}
	rs, e := queryRows(v)
	if c.cfg.Market == Perpetual {
		rs, e = bitgetOrderRows(v)
	}
	if e != nil {
		return nil, e
	}
	var out []Order
	for _, r := range rs {
		if str(r, "orderId") == "" || str(r, "symbol") == "" {
			return nil, errors.New("Invalid exchange order row")
		}
		out = append(out, bitgetOrder(r, false))
	}
	if c.cfg.Market == Perpetual {
		name = "orders-plan-pending"
		if history {
			name = "orders-plan-history"
		}
		for _, plan := range []string{"profit_loss", "normal_plan"} {
			q.Set("planType", plan)
			v, e = c.request(ctx, "GET", base+name, q, nil, "")
			if e != nil {
				return out, e
			}
			rs, e = bitgetOrderRows(v)
			if e != nil {
				return out, e
			}
			for _, r := range rs {
				if str(r, "orderId") == "" || str(r, "symbol") == "" {
					return out, errors.New("Invalid exchange algo order row")
				}
				out = append(out, bitgetOrder(r, true))
			}
		}
	}
	return out, nil
}

func bitgetOrderRows(v any) ([]map[string]any, error) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("Expected a Bitget order response object")
	}
	list, present := m["entrustedList"]
	if !present {
		return nil, errors.New("Bitget order response is missing entrustedList")
	}
	if list == nil {
		return []map[string]any{}, nil
	}
	return queryRows(list)
}
func (c *Client) bitgetPositions(ctx context.Context, symbol string) ([]Position, error) {
	v, e := c.request(ctx, "GET", "/api/v2/mix/position/all-position", values("productType", "USDT-FUTURES", "marginCoin", "USDT"), nil, "")
	if e != nil {
		return nil, e
	}
	var out []Position
	rs, e := queryRows(v)
	if e != nil {
		return nil, e
	}
	for _, r := range rs {
		if str(r, "symbol") == "" || !number(str(r, "total")) {
			return nil, errors.New("Invalid exchange position row")
		}
		sym := strings.ToUpper(str(r, "symbol"))
		if symbol != "" && sym != symbol {
			continue
		}
		a := str(r, "total")
		if !nonzero(a) {
			continue
		}
		side := str(r, "holdSide")
		if side != "long" && side != "short" {
			return nil, errors.New("Unsupported Bitget position side")
		}
		ps := side
		switch str(r, "posMode") {
		case "one_way_mode":
			ps = "net"
		case "hedge_mode":
		default:
			return nil, errors.New("Unsupported Bitget position mode")
		}
		mode := str(r, "marginMode")
		if mode == "crossed" {
			mode = "cross"
		}
		out = append(out, Position{Symbol: sym, Side: side, Amount: abs(a), EntryPrice: str(r, "openPriceAvg"), MarkPrice: str(r, "markPrice"), UnrealizedPnL: str(r, "unrealizedPL"), MarginMode: mode, PositionSide: ps, Leverage: firstText(r, "leverage"), LiquidationPrice: firstText(r, "liquidationPrice", "liqPrice")})
	}
	return out, nil
}
func (c *Client) bitgetPlace(ctx context.Context, r OrderRequest) (Order, error) {
	path := "/api/v2/spot/trade/place-order"
	b := map[string]any{"symbol": r.Symbol, "side": r.Side, "orderType": r.Type, "size": r.Amount, "clientOid": r.ClientID}
	if r.Type == "limit" {
		b["price"] = r.Price
		b["force"] = "gtc"
	}
	if c.cfg.Market == Perpetual {
		path = "/api/v2/mix/order/place-order"
		b["productType"] = "USDT-FUTURES"
		b["marginCoin"] = "USDT"
		mode := r.MarginMode
		if mode == "" || mode == "cross" {
			mode = "crossed"
		}
		b["marginMode"] = mode
		if r.PositionSide == "long" || r.PositionSide == "short" {
			b["tradeSide"] = "open"
			if r.ReduceOnly {
				if r.PositionSide == "long" && r.Side != "sell" || r.PositionSide == "short" && r.Side != "buy" {
					return Order{}, errors.New("A closing hedge order must oppose the held side")
				}
				b["tradeSide"] = "close"
				side := "buy"
				if r.PositionSide == "short" {
					side = "sell"
				}
				b["side"] = side
			} else if r.PositionSide == "long" && r.Side != "buy" || r.PositionSide == "short" && r.Side != "sell" {
				return Order{}, errors.New("Bitget hedge opening side must match the selected position side")
			}
		} else {
			// One-way accounts also require tradeSide on Bitget v2; sending only
			// reduceOnly is rejected with 40774 (unilateral position type).
			if r.ReduceOnly {
				b["tradeSide"] = "close"
			} else {
				b["tradeSide"] = "open"
			}
		}
	}
	// Bitget preset TP/SL takes only the trigger prices. The optional
	// execute-price fields must be >0 when present (error 40808:
	// exeTakeProfitPrice gt 0), so leaving them out is what makes the
	// triggered order execute at market — as Bitget's own examples do.
	if r.stopLoss != "" {
		b["presetStopLossPrice"] = r.stopLoss
	}
	if r.takeProfit != "" {
		b["presetStopSurplusPrice"] = r.takeProfit
	}
	v, e := c.request(ctx, "POST", path, nil, b, r.ClientID)
	if e != nil {
		return Order{}, e
	}
	ack, e := c.acknowledged(v, "orderId", "clientOid", r.ClientID, c.cfg.Market == Perpetual && r.ReduceOnly)
	if e != nil {
		return Order{}, e
	}
	o := bitgetOrder(ack, false)
	o.Symbol = r.Symbol
	o.ClientID = r.ClientID
	o.Side = r.Side
	o.Type = r.Type
	o.Amount = r.Amount
	o.Price = r.Price
	return completeOrder(o, r), nil
}
func (c *Client) bitgetCancel(ctx context.Context, o Order) error {
	path := "/api/v2/spot/trade/cancel-order"
	b := map[string]any{"symbol": o.Symbol}
	if o.ID != "" {
		b["orderId"] = o.ID
	} else {
		b["clientOid"] = o.ClientID
	}
	if c.cfg.Market == Perpetual {
		path = "/api/v2/mix/order/cancel-order"
		b["productType"] = "USDT-FUTURES"
		b["marginCoin"] = "USDT"
	}
	if o.Algo {
		if c.cfg.Market != Perpetual {
			return errors.New("Unsupported spot algo cancellation")
		}
		path = "/api/v2/mix/order/cancel-plan-order"
		entry := map[string]any{}
		if o.ID != "" {
			entry["orderId"] = o.ID
		} else {
			entry["clientOid"] = o.ClientID
		}
		delete(b, "orderId")
		delete(b, "clientOid")
		b["orderIdList"] = []any{entry}
		if o.Type != "" {
			b["planType"] = o.Type
		}
	}
	v, e := c.request(ctx, "POST", path, nil, b, o.ClientID)
	if e != nil {
		return e
	}
	if failed := rows(obj(v)["failureList"]); len(failed) > 0 {
		return &APIError{Exchange: Bitget, Code: "cancel_failed", Message: c.redact(str(failed[0], "errorMsg"))}
	}
	if o.Algo {
		succeeded := rows(obj(v)["successList"])
		if len(succeeded) != 1 || !cancelIdentityMatches(succeeded[0], "orderId", "clientOid", o) {
			return &UnknownOutcome{ClientID: o.ClientID}
		}
	} else if !cancelIdentityMatches(obj(v), "orderId", "clientOid", o) {
		return &UnknownOutcome{ClientID: o.ClientID}
	}
	return nil
}
func (c *Client) bitgetProtect(ctx context.Context, p Position, price, kind, id string) (Order, error) {
	plan := "loss_plan"
	if kind == "take_profit" {
		plan = "profit_plan"
	}
	hold := p.Side
	if p.PositionSide == "net" {
		hold = "buy"
		if p.Side == "short" {
			hold = "sell"
		}
	}
	b := map[string]any{"symbol": p.Symbol, "productType": "USDT-FUTURES", "marginCoin": "USDT", "planType": plan, "triggerPrice": price, "triggerType": "mark_price", "executePrice": "0", "holdSide": hold, "size": p.Amount, "clientOid": id}
	v, e := c.request(ctx, "POST", "/api/v2/mix/order/place-tpsl-order", nil, b, id)
	if e != nil {
		return Order{}, e
	}
	ack, e := c.acknowledged(v, "orderId", "clientOid", id, false)
	if e != nil {
		return Order{}, e
	}
	o := bitgetOrder(ack, true)
	o.Symbol = p.Symbol
	o.ClientID = id
	o.Side = closeSide(p)
	o.Amount = p.Amount
	o.Type = plan
	o.TriggerPrice = price
	o.PositionSide, o.ReduceOnly = p.PositionSide, true
	setExitTrigger(&o)
	return o, nil
}
