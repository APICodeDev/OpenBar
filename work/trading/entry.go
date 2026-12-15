package trading

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

type EntryResult struct {
	Order      Order
	Protection []Order
	Pending    bool
}

// PlaceEntry attaches exchange-hosted protection where supported. Pending means the caller must
// persist the confirmed entry and protect its observed fills, using stable protection client IDs.
func (c *Client) PlaceEntry(ctx context.Context, r OrderRequest, stopLoss, takeProfit string) (EntryResult, error) {
	if e := c.validateOrder(r); e != nil {
		return EntryResult{}, e
	}
	if stopLoss != "" || takeProfit != "" {
		if c.cfg.Market != Perpetual {
			return EntryResult{}, errors.New("Entry stop loss and take profit require a perpetual account")
		}
		if r.ReduceOnly {
			return EntryResult{}, errors.New("Attached entry protection cannot be used on a reduce-only order")
		}
		for _, v := range []string{stopLoss, takeProfit} {
			if v != "" && !positive(v) {
				return EntryResult{}, errors.New("Trigger prices must be positive decimals")
			}
		}
		if r.PositionSide == "long" && r.Side != "buy" || r.PositionSide == "short" && r.Side != "sell" {
			return EntryResult{}, errors.New("Protected entry side must open the selected hedge position")
		}
		if stopLoss != "" && takeProfit != "" {
			comparison := compare(stopLoss, takeProfit)
			if r.Side == "buy" && comparison >= 0 || r.Side == "sell" && comparison <= 0 {
				return EntryResult{}, errors.New("Stop loss and take profit must follow the entry direction")
			}
		}
		if r.Type == "limit" {
			if r.Side == "buy" && (stopLoss != "" && compare(stopLoss, r.Price) >= 0 || takeProfit != "" && compare(takeProfit, r.Price) <= 0) ||
				r.Side == "sell" && (stopLoss != "" && compare(stopLoss, r.Price) <= 0 || takeProfit != "" && compare(takeProfit, r.Price) >= 0) {
				return EntryResult{}, errors.New("Stop loss and take profit must be on the correct side of the limit entry price")
			}
		}
		if c.cfg.Exchange == Binance && r.Type == "market" {
			mark, e := c.MarkPrice(ctx, r.Symbol)
			if e != nil {
				return EntryResult{}, e
			}
			if r.Side == "buy" && (stopLoss != "" && compare(stopLoss, mark) >= 0 || takeProfit != "" && compare(takeProfit, mark) <= 0) ||
				r.Side == "sell" && (stopLoss != "" && compare(stopLoss, mark) <= 0 || takeProfit != "" && compare(takeProfit, mark) >= 0) {
				return EntryResult{}, errors.New("Stop loss and take profit must be on the correct side of the current Binance mark price")
			}
		}
		// Only venues whose Place attaches TP/SL to the entry order may carry
		// r.stopLoss/r.takeProfit. Kraken Futures and Coinbase International
		// turn those fields into an stp/stop_market order TYPE, which replaces
		// the entry itself: the account neither opens nor gets protection.
		// Every venue that cannot attach exits must defer protection until the
		// entry fills, and tell the caller via Pending so the guardian can
		// place the exits separately (the same path Binance has always used).
		if exchangeAttachesEntryProtection(c.cfg.Exchange) {
			r.stopLoss, r.takeProfit = stopLoss, takeProfit
		} else if r.PositionSide == "" || r.PositionSide == "net" {
			positions, e := c.Positions(ctx, r.Symbol)
			if e != nil {
				return EntryResult{}, e
			}
			entrySide := "long"
			if r.Side == "sell" {
				entrySide = "short"
			}
			for _, p := range positions {
				if p.Symbol == r.Symbol && p.PositionSide == "net" && p.Side != entrySide {
					return EntryResult{}, errors.New("Close the opposing net position before placing a protected entry")
				}
			}
		}
	}
	o, e := c.Place(ctx, r)
	if e != nil {
		return EntryResult{}, e
	}
	o = completeOrder(o, r)
	o.StopLoss, o.TakeProfit = stopLoss, takeProfit
	pending := !exchangeAttachesEntryProtection(c.cfg.Exchange) && (stopLoss != "" || takeProfit != "")
	return EntryResult{Order: o, Pending: pending}, nil
}

// exchangeAttachesEntryProtection reports which venues accept preset TP/SL on
// the entry order itself. The others must place protection after the fill;
// passing preset exits to their Place either drops them or (Kraken Futures /
// Coinbase International) rewrites the entry into a trigger order.
func exchangeAttachesEntryProtection(x Exchange) bool {
	switch x {
	case OKX, Bitget, Bybit, Gate:
		return true
	}
	return false
}

// ReplaceProtection keeps the old exits until every replacement is acknowledged.
func (c *Client) ReplaceProtection(ctx context.Context, p Position, old []Order, stopLoss, takeProfit string) ([]Order, error) {
	for _, o := range old {
		if !o.Algo || !isProtectionType(o.Type) || o.Symbol != p.Symbol || o.ID == "" && o.ClientID == "" {
			return nil, errors.New("Only selected protective orders for this position may be replaced")
		}
		if o.Side != "" && o.Side != closeSide(p) || o.PositionSide != "" && normalizedPositionSide(o.PositionSide) != normalizedPositionSide(p.PositionSide) {
			return nil, errors.New("Selected protection belongs to another position direction")
		}
		if p.PositionSide != "net" && o.PositionSide == "" {
			return nil, errors.New("Hedge protection must identify its position side")
		}
	}
	accepted, e := c.Protect(ctx, p, stopLoss, takeProfit)
	if e != nil {
		return accepted, e
	}
	seen := map[string]bool{}
	for _, o := range old {
		key := o.ID
		if key == "" {
			key = "client:" + o.ClientID
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		if e := c.Cancel(ctx, o); e != nil {
			return accepted, &PartialError{Succeeded: accepted, Cause: fmt.Errorf("Replacement protection accepted but old exit %s was not confirmed canceled: %w", key, e)}
		}
	}
	return accepted, nil
}

func normalizedPositionSide(s string) string {
	s = strings.ToLower(s)
	if s == "both" {
		return "net"
	}
	return s
}

func completeOrder(o Order, r OrderRequest) Order {
	if o.ClientID == "" {
		o.ClientID = r.ClientID
	}
	if o.Symbol == "" {
		o.Symbol = r.Symbol
	}
	if o.Side == "" {
		o.Side = r.Side
	}
	if o.Type == "" {
		o.Type = r.Type
	}
	if o.Amount == "" {
		o.Amount = r.Amount
	}
	if o.Price == "" {
		o.Price = r.Price
	}
	if r.PositionSide != "" {
		o.PositionSide = r.PositionSide
	}
	o.ReduceOnly = o.ReduceOnly || r.ReduceOnly
	if r.stopLoss != "" {
		o.StopLoss = r.stopLoss
	}
	if r.takeProfit != "" {
		o.TakeProfit = r.takeProfit
	}
	return o
}

func positiveText(s string) string {
	if positive(s) {
		return s
	}
	return ""
}

func cancelIdentityMatches(row map[string]any, idKey, clientKey string, target Order) bool {
	if target.ID != "" {
		return str(row, idKey) == target.ID
	}
	return target.ClientID != "" && str(row, clientKey) == target.ClientID
}

func isProtectionType(kind string) bool {
	switch strings.ToLower(kind) {
	case "stop_loss", "take_profit", "stop_market", "take_profit_market", "stop", "loss_plan", "profit_plan", "pos_loss", "pos_profit", "tpsl":
		return true
	}
	return false
}

// exitKind names a resting exit that venues report only as a trigger order.
// A sell closing a long takes profit when it fires on a rise and stops out on
// a fall; a buy closing a short is the other way round.
func exitKind(side string, onRise bool) string {
	if strings.EqualFold(side, "sell") == onRise {
		return "take_profit"
	}
	return "stop_loss"
}

func setExitTrigger(o *Order) {
	switch strings.ToLower(o.Type) {
	case "stop_loss", "stop_market", "stop", "loss_plan", "pos_loss":
		o.StopLoss = positiveText(o.TriggerPrice)
	case "take_profit", "take_profit_market", "profit_plan", "pos_profit":
		o.TakeProfit = positiveText(o.TriggerPrice)
	}
}
