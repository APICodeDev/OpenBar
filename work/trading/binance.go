package trading

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
)

func (c *Client) binanceBalances(ctx context.Context) ([]Balance, error) {
	path := "/api/v3/account"
	if c.cfg.Market == Perpetual {
		path = "/fapi/v2/balance"
	}
	v, e := c.request(ctx, "GET", path, nil, nil, "")
	if e != nil {
		return nil, e
	}
	rs, e := queryRows(v)
	if c.cfg.Market == Spot {
		rs, e = objectRows(v, "balances")
	}
	if e != nil {
		return nil, e
	}
	out := make([]Balance, 0, len(rs))
	for _, r := range rs {
		b := Balance{Asset: str(r, "asset"), Free: str(r, "free"), Locked: str(r, "locked")}
		if b.Asset == "" {
			return nil, errors.New("Exchange balance is missing its asset")
		}
		if c.cfg.Market == Perpetual {
			b.Free = str(r, "availableBalance")
			b.Total = str(r, "balance")
			if !number(b.Free) || !number(b.Total) {
				return nil, errors.New("Invalid exchange balance amount")
			}
			b.Locked = add(b.Total, "-"+b.Free)
		} else {
			if !number(b.Free) || !number(b.Locked) {
				return nil, errors.New("Invalid exchange balance amount")
			}
			b.Total = add(b.Free, b.Locked)
		}
		out = append(out, b)
	}
	return out, nil
}

func binanceOrder(r map[string]any, algo bool) Order {
	o := Order{ID: str(r, "orderId"), ClientID: str(r, "clientOrderId"), Symbol: str(r, "symbol"), Side: strings.ToLower(str(r, "side")), Type: strings.ToLower(str(r, "type")), Amount: str(r, "origQty"), Price: str(r, "price"), AvgPrice: str(r, "avgPrice"), Filled: str(r, "executedQty"), Status: strings.ToLower(str(r, "status")), Time: firstText(r, "time", "updateTime", "createTime"), Algo: algo}
	o.PositionSide = normalizedPositionSide(str(r, "positionSide"))
	o.ReduceOnly = str(r, "reduceOnly") == "true" || str(r, "closePosition") == "true"
	if algo {
		o.ID = str(r, "algoId")
		o.ClientID = str(r, "clientAlgoId")
		o.Type = strings.ToLower(str(r, "orderType"))
		o.Amount = str(r, "quantity")
		o.Status = strings.ToLower(str(r, "algoStatus"))
		o.TriggerPrice = str(r, "triggerPrice")
		setExitTrigger(&o)
	}
	return o
}

// binanceFetchOrders reads one order endpoint. allOrders and allAlgoOrders
// require a symbol; the open variants accept a blank one for every market.
func (c *Client) binanceFetchOrders(ctx context.Context, base, name, symbol string, algo bool) ([]Order, error) {
	history := strings.HasPrefix(name, "all")
	q := values("limit", historyLimit(history))
	if symbol != "" {
		q.Set("symbol", symbol)
	}
	v, e := c.request(ctx, "GET", base+name, q, nil, "")
	if e != nil {
		return nil, e
	}
	rs, e := queryRows(v)
	if e != nil {
		return nil, e
	}
	var out []Order
	for _, r := range rs {
		if algo {
			if str(r, "algoId") == "" || str(r, "symbol") == "" {
				return nil, errors.New("Invalid exchange algo order row")
			}
		} else if str(r, "orderId") == "" || str(r, "symbol") == "" {
			return nil, errors.New("Invalid exchange order row")
		}
		out = append(out, binanceOrder(r, algo))
	}
	return out, nil
}

// binanceRecentSymbols finds the markets worth asking allOrders for when the
// order page's symbol filter is blank. Binance has no account-wide allOrders:
// recent trades tell us which markets this account actually used, so we do
// not have to walk the entire exchangeInfo list.
func (c *Client) binanceRecentSymbols(ctx context.Context, base string, open []Order) []string {
	type symbolTime struct{ symbol, time string }
	latest := map[string]string{}
	for _, o := range open {
		if o.Symbol != "" {
			latest[o.Symbol] = o.Time
		}
	}
	path := "/api/v3/myTrades"
	if c.cfg.Market == Perpetual {
		path = "/fapi/v1/userTrades"
	}
	// Both myTrades (spot) and userTrades (futures) require a symbol: Binance
	// rejects the account-wide call with -1102. Older code swallowed that and
	// relied only on open orders, so an account with a filled order but no live
	// order showed "no orders". Fall back to positions (futures) and non-zero
	// balances (spot) to derive the markets this account actually touched.
	if v, e := c.request(ctx, "GET", path, values("limit", "100"), nil, ""); e == nil {
		if rs, e := queryRows(v); e == nil {
			for _, r := range rs {
				sym := str(r, "symbol")
				if sym == "" {
					continue
				}
				if t, old := str(r, "time"), latest[sym]; old == "" || t > old {
					latest[sym] = t
				}
			}
		}
	}
	if c.cfg.Market == Perpetual {
		if ps, e := c.binancePositions(ctx, ""); e == nil {
			for _, p := range ps {
				if p.Symbol != "" {
					if _, ok := latest[p.Symbol]; !ok {
						latest[p.Symbol] = ""
					}
				}
			}
		}
	} else if bs, e := c.binanceBalances(ctx); e == nil {
		for _, b := range bs {
			if b.Asset == "" || !number(b.Total) || !nonzero(b.Total) {
				continue
			}
			if b.Asset == "USDT" || b.Asset == "USDC" || b.Asset == "BUSD" {
				continue
			}
			for _, quote := range []string{"USDT", "USDC"} {
				sym := b.Asset + quote
				if _, ok := latest[sym]; !ok {
					latest[sym] = ""
				}
			}
		}
	}
	list := make([]symbolTime, 0, len(latest))
	for sym, t := range latest {
		list = append(list, symbolTime{sym, t})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].time == list[j].time {
			return list[i].symbol < list[j].symbol
		}
		return list[i].time > list[j].time
	})
	out := make([]string, 0, min(len(list), 16))
	for _, v := range list {
		out = append(out, v.symbol)
		if len(out) == 16 {
			break
		}
	}
	return out
}

func (c *Client) binanceOrders(ctx context.Context, symbol string, history bool) ([]Order, error) {
	base := "/api/v3/"
	if c.cfg.Market == Perpetual {
		base = "/fapi/v1/"
	}
	name := "openOrders"
	if history && symbol != "" {
		name = "allOrders"
	}
	out, e := c.binanceFetchOrders(ctx, base, name, symbol, false)
	if e != nil {
		return nil, e
	}
	if c.cfg.Market == Perpetual {
		algoName := "openAlgoOrders"
		if history && symbol != "" {
			algoName = "allAlgoOrders"
		}
		more, e := c.binanceFetchOrders(ctx, base, algoName, symbol, true)
		if e != nil {
			return out, e
		}
		out = append(out, more...)
	}
	if history && symbol == "" {
		// A blank filter used to degrade to open orders only, so cancelled
		// and filled orders looked like "no orders". Ask allOrders for the
		// markets this account traded recently and merge them in.
		symbols := c.binanceRecentSymbols(ctx, base, out)
		// A blank filter can touch a dozen markets. Fetch them a few at a
		// time: one request per symbol in a row makes the order page wait
		// for the whole round trip of every market.
		jobs := make(chan string)
		results := make(chan []Order, len(symbols))
		var wg sync.WaitGroup
		for worker := 0; worker < min(6, len(symbols)); worker++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for used := range jobs {
					var got []Order
					if more, e := c.binanceFetchOrders(ctx, base, "allOrders", used, false); e == nil {
						got = append(got, more...)
					}
					if c.cfg.Market == Perpetual {
						if more, e := c.binanceFetchOrders(ctx, base, "allAlgoOrders", used, true); e == nil {
							got = append(got, more...)
						}
					}
					results <- got
				}
			}()
		}
		for _, used := range symbols {
			jobs <- used
		}
		close(jobs)
		wg.Wait()
		close(results)
		for got := range results {
			out = append(out, got...)
		}
		seen := map[string]bool{}
		unique := out[:0]
		for _, o := range out {
			key := o.ID + "|" + o.ClientID
			if key == "|" || seen[key] {
				continue
			}
			seen[key] = true
			unique = append(unique, o)
		}
		out = unique
		sort.SliceStable(out, func(i, j int) bool { return out[i].Time > out[j].Time })
	}
	return out, nil
}
func historyLimit(history bool) string {
	if history {
		return "100"
	}
	return ""
}

func (c *Client) binancePositions(ctx context.Context, symbol string) ([]Position, error) {
	q := values()
	if symbol != "" {
		q.Set("symbol", symbol)
	}
	v, e := c.request(ctx, "GET", "/fapi/v2/positionRisk", q, nil, "")
	if e != nil {
		return nil, e
	}
	var out []Position
	rs, e := queryRows(v)
	if e != nil {
		return nil, e
	}
	for _, r := range rs {
		if str(r, "symbol") == "" || !number(str(r, "positionAmt")) {
			return nil, errors.New("Invalid exchange position row")
		}
		a := str(r, "positionAmt")
		if !nonzero(a) {
			continue
		}
		side := "long"
		if strings.HasPrefix(a, "-") {
			side = "short"
		}
		ps := strings.ToLower(str(r, "positionSide"))
		if ps == "both" {
			ps = "net"
		}
		if ps != "long" && ps != "short" && ps != "net" {
			return nil, errors.New("Unsupported Binance position mode")
		}
		out = append(out, Position{Symbol: str(r, "symbol"), Side: side, Amount: abs(a), EntryPrice: str(r, "entryPrice"), MarkPrice: str(r, "markPrice"), UnrealizedPnL: str(r, "unRealizedProfit"), MarginMode: str(r, "marginType"), PositionSide: ps, Leverage: firstText(r, "leverage"), LiquidationPrice: str(r, "liquidationPrice")})
	}
	return out, nil
}

// binanceDualSide reads whether the account uses hedge (long/short) mode.
// Binance rejects BOTH with "position side does not match user's setting" on
// a hedge account, and rejects LONG/SHORT on a one-way account.
func (c *Client) binanceDualSide(ctx context.Context) (bool, error) {
	v, e := c.request(ctx, "GET", "/fapi/v1/positionSide/dual", nil, nil, "")
	if e != nil {
		return false, e
	}
	m, ok := v.(map[string]any)
	if !ok {
		return false, errors.New("Invalid Binance position mode response")
	}
	return str(m, "dualSidePosition") == "true", nil
}

// binanceOrderSide resolves the positionSide Binance expects for this order.
// A hedge account needs long/short derived from the trade direction: an entry
// follows buy/sell, a reduce-only close is the opposite side of the holding.
func (c *Client) binanceOrderSide(ctx context.Context, r OrderRequest) string {
	ps := strings.ToLower(r.PositionSide)
	dual, e := c.binanceDualSide(ctx)
	if e != nil {
		// Keep the prior behaviour if the account-mode query is unavailable.
		if ps == "" || ps == "net" {
			return "both"
		}
		return ps
	}
	if !dual {
		return "both"
	}
	if ps == "long" || ps == "short" {
		return ps
	}
	if r.ReduceOnly {
		if r.Side == "buy" {
			return "short"
		}
		return "long"
	}
	if r.Side == "buy" {
		return "long"
	}
	return "short"
}

func (c *Client) binancePlace(ctx context.Context, r OrderRequest) (Order, error) {
	if c.cfg.Market == Perpetual && r.MarginMode != "" {
		v, e := c.request(ctx, "GET", "/fapi/v1/symbolConfig", values("symbol", r.Symbol), nil, "")
		if e != nil {
			return Order{}, e
		}
		rs, e := queryRows(v)
		if e != nil {
			return Order{}, e
		}
		matched := false
		for _, row := range rs {
			if str(row, "symbol") == r.Symbol {
				matched = true
				mode := strings.ToLower(str(row, "marginType"))
				if mode == "crossed" {
					mode = "cross"
				}
				if mode != r.MarginMode {
					return Order{}, errors.New("Requested margin mode differs from Binance symbol settings; change it at the exchange and refresh")
				}
			}
		}
		if !matched {
			return Order{}, errors.New("Binance symbol configuration was not returned")
		}
	}
	path := "/api/v3/order"
	if c.cfg.Market == Perpetual {
		path = "/fapi/v1/order"
	}
	q := values("symbol", r.Symbol, "side", strings.ToUpper(r.Side), "type", strings.ToUpper(r.Type), "newClientOrderId", r.ClientID, "newOrderRespType", "RESULT")
	qty := "quantity"
	if r.QuantityUnit == "quote" {
		qty = "quoteOrderQty"
	}
	q.Set(qty, r.Amount)
	if r.Type == "limit" {
		q.Set("price", r.Price)
		q.Set("timeInForce", "GTC")
	}
	if c.cfg.Market == Perpetual {
		ps := c.binanceOrderSide(ctx, r)
		q.Set("positionSide", strings.ToUpper(ps))
		if r.ReduceOnly {
			if ps == "both" {
				q.Set("reduceOnly", "true")
			} else if ps == "long" && r.Side != "sell" || ps == "short" && r.Side != "buy" {
				return Order{}, errors.New("A closing hedge order must oppose the held side")
			}
		}
	}
	v, e := c.request(ctx, "POST", path, q, nil, r.ClientID)
	if e != nil {
		return Order{}, e
	}
	ack, e := c.acknowledged(v, "orderId", "clientOrderId", r.ClientID, false)
	if e != nil {
		return Order{}, e
	}
	o := binanceOrder(ack, false)
	if o.ClientID == "" {
		o.ClientID = r.ClientID
	}
	if o.Symbol == "" {
		o.Symbol = r.Symbol
	}
	return completeOrder(o, r), nil
}
func (c *Client) binanceCancel(ctx context.Context, o Order) error {
	path := "/api/v3/order"
	if c.cfg.Market == Perpetual {
		path = "/fapi/v1/order"
	}
	q := values("symbol", o.Symbol)
	if o.Algo {
		if c.cfg.Market != Perpetual {
			return errors.New("Unsupported spot algo cancellation")
		}
		path = "/fapi/v1/algoOrder"
		if o.ID != "" {
			q.Set("algoId", o.ID)
		} else {
			q.Set("clientAlgoId", o.ClientID)
		}
	} else if o.ID != "" {
		q.Set("orderId", o.ID)
	} else {
		q.Set("origClientOrderId", o.ClientID)
	}
	v, e := c.request(ctx, "DELETE", path, q, nil, o.ClientID)
	if e != nil {
		return e
	}
	key := "orderId"
	if o.Algo {
		key = "algoId"
	}
	clientKey := "origClientOrderId"
	if o.Algo {
		clientKey = "clientAlgoId"
	}
	if !cancelIdentityMatches(obj(v), key, clientKey, o) {
		return &UnknownOutcome{ClientID: o.ClientID}
	}
	return nil
}
func (c *Client) binanceProtect(ctx context.Context, p Position, price, kind, id string) (Order, error) {
	typ := "STOP_MARKET"
	if kind == "take_profit" {
		typ = "TAKE_PROFIT_MARKET"
	}
	ps := p.PositionSide
	if ps == "net" {
		ps = "both"
	}
	q := values("symbol", p.Symbol, "algoType", "CONDITIONAL", "type", typ, "side", strings.ToUpper(closeSide(p)), "positionSide", strings.ToUpper(ps), "triggerPrice", price, "workingType", "MARK_PRICE", "quantity", p.Amount, "clientAlgoId", id)
	if ps == "both" {
		q.Set("reduceOnly", "true")
	}
	v, e := c.request(ctx, "POST", "/fapi/v1/algoOrder", q, nil, id)
	if e != nil {
		return Order{}, e
	}
	ack, e := c.acknowledged(v, "algoId", "clientAlgoId", id, false)
	if e != nil {
		return Order{}, e
	}
	o := binanceOrder(ack, true)
	o.Symbol = p.Symbol
	o.ClientID = id
	o.Side = closeSide(p)
	o.TriggerPrice = price
	o.Type = kind
	o.Amount = p.Amount
	o.PositionSide, o.ReduceOnly = p.PositionSide, true
	setExitTrigger(&o)
	return o, nil
}
