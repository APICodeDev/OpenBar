// Package trading provides signed private exchange requests for spot and USDT perpetual accounts.
package trading

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strings"
)

type Exchange string
type Market string

const (
	Binance   Exchange = "binance"
	OKX       Exchange = "okx"
	Bitget    Exchange = "bitget"
	Spot      Market   = "spot"
	Perpetual Market   = "perpetual"
)

// Credentials are excluded from ordinary JSON snapshots. SaveConfigs is the disk boundary.
type Config struct {
	ID, Name    string
	Default     bool
	Exchange    Exchange
	Market      Market
	AccountMode string
	APIKey      string `json:"-"`
	Secret      string `json:"-"`
	Passphrase  string `json:"-"`
	Demo        bool
}

type Balance struct {
	Asset, Free, Locked, Total string
	// Max balance usable to open positions in each margin mode. The strategy
	// account cache uses these to size contract entries; empty on spot.
	CrossOpen, IsoOpen string
}
type Order struct {
	ID, ClientID, Symbol, Side, Type, Amount, Price, Filled, Status, TriggerPrice string
	PositionSide                                                                  string
	StopLoss, TakeProfit                                                          string
	Time                                                                          string // exchange timestamp (raw ms, or RFC3339), used for the trade history
	AvgPrice                                                                      string // actual average fill price (avgPrice / avgPx / priceAvg), used for realized PnL
	ReduceOnly                                                                    bool
	Algo                                                                          bool
}
type Position struct {
	Symbol, Side, Amount, EntryPrice, MarkPrice, UnrealizedPnL, MarginMode, PositionSide string
	Leverage                                                                             string
}
type OrderRequest struct {
	Symbol, Side, Type, Amount, Price, PositionSide, MarginMode, ClientID, QuantityUnit string
	ReduceOnly                                                                          bool
	stopLoss, takeProfit                                                                string
}

type APIError struct {
	Exchange      Exchange
	Code, Message string
}

func (e *APIError) Error() string { return fmt.Sprintf("%s [%s]: %s", e.Exchange, e.Code, e.Message) }

// UnknownOutcome means a write may have reached the venue. Reconcile by ClientID before retrying.
type UnknownOutcome struct{ ClientID string }

func (e *UnknownOutcome) Error() string {
	return "Exchange write outcome unknown; refresh orders before retrying. Client ID: " + e.ClientID
}

type PartialError struct {
	Succeeded []Order
	Cause     error
}

func (e *PartialError) Error() string {
	return fmt.Sprintf("%d protection order(s) accepted; another failed: %v. Refresh orders before retrying", len(e.Succeeded), e.Cause)
}
func (e *PartialError) Unwrap() error { return e.Cause }

var decimalPattern = regexp.MustCompile(`^(0|[1-9][0-9]*)(\.[0-9]+)?$`)
var symbolPattern = regexp.MustCompile(`^[A-Z0-9]+(-[A-Z0-9]+){0,2}$`)
var idPattern = regexp.MustCompile(`^[a-zA-Z0-9]{1,32}$`)

func number(s string) bool {
	return len(s) <= 80 && decimalPattern.MatchString(strings.TrimPrefix(s, "-"))
}

func positive(s string) bool {
	if len(s) > 80 || !decimalPattern.MatchString(s) {
		return false
	}
	n, ok := new(big.Rat).SetString(s)
	return ok && n.Sign() > 0
}
func nonzero(s string) bool { n, ok := new(big.Rat).SetString(s); return ok && n.Sign() != 0 }
func compare(a, b string) int {
	x, ok := new(big.Rat).SetString(a)
	if !ok {
		return 0
	}
	y, ok := new(big.Rat).SetString(b)
	if !ok {
		return 0
	}
	return x.Cmp(y)
}
func abs(s string) string { return strings.TrimPrefix(s, "-") }
func add(a, b string) string {
	x, ok := new(big.Rat).SetString(a)
	if !ok {
		x = new(big.Rat)
	}
	y, ok := new(big.Rat).SetString(b)
	if !ok {
		y = new(big.Rat)
	}
	scale := 0
	for _, s := range []string{a, b} {
		if _, v, ok := strings.Cut(s, "."); ok && len(v) > scale {
			scale = len(v)
		}
	}
	return x.Add(x, y).FloatString(scale)
}
func clientID() (string, error) {
	b := make([]byte, 12)
	if _, e := rand.Read(b); e != nil {
		return "", e
	}
	return "ob" + hex.EncodeToString(b), nil
}

func (c Config) Validate() error {
	if c.Exchange == Bitget {
		if c.AccountMode != "" && c.AccountMode != "classic" && c.AccountMode != "unified" {
			return errors.New("Bitget account mode must be classic or unified")
		}
	} else if c.AccountMode != "" {
		return errors.New("Account mode is only applicable to Bitget")
	}
	if c.Exchange != Binance && c.Exchange != OKX && c.Exchange != Bitget {
		return errors.New("Unsupported exchange")
	}
	if c.Market != Spot && c.Market != Perpetual {
		return errors.New("Unsupported market")
	}
	if strings.TrimSpace(c.APIKey) == "" || strings.TrimSpace(c.Secret) == "" {
		return errors.New("API key and secret are required")
	}
	if c.Exchange != Binance && strings.TrimSpace(c.Passphrase) == "" {
		return errors.New("Passphrase is required")
	}
	for _, s := range []string{c.APIKey, c.Secret, c.Passphrase} {
		if strings.ContainsAny(s, "\r\n") {
			return errors.New("Invalid credential characters")
		}
	}
	return nil
}

func (c *Client) validateSymbol(symbol string) error {
	if len(symbol) > 50 || !symbolPattern.MatchString(symbol) {
		return errors.New("Enter an exchange-native symbol")
	}
	if c.cfg.Exchange == OKX {
		if c.cfg.Market == Perpetual && !strings.HasSuffix(symbol, "-USDT-SWAP") {
			return errors.New("Only USDT perpetual symbols are supported")
		}
		if c.cfg.Market == Spot && strings.Count(symbol, "-") != 1 {
			return errors.New("Use an OKX spot symbol such as BTC-USDT")
		}
	} else if strings.Contains(symbol, "-") || (c.cfg.Market == Perpetual && !strings.HasSuffix(symbol, "USDT")) {
		return errors.New("Use a native symbol such as BTCUSDT; perpetuals must settle in USDT")
	}
	return nil
}

func (c *Client) validateOrder(r OrderRequest) error {
	if e := c.validateSymbol(r.Symbol); e != nil {
		return e
	}
	if r.Side != "buy" && r.Side != "sell" {
		return errors.New("Side must be buy or sell")
	}
	if r.Type != "market" && r.Type != "limit" {
		return errors.New("Order type must be market or limit")
	}
	if !positive(r.Amount) {
		return errors.New("Amount must be a positive decimal")
	}
	if r.Type == "limit" && !positive(r.Price) {
		return errors.New("Limit price must be a positive decimal")
	}
	if r.Type == "market" && r.Price != "" {
		return errors.New("Market orders must not include a limit price")
	}
	if r.ClientID != "" && !idPattern.MatchString(r.ClientID) {
		return errors.New("Client ID must be 1 to 32 alphanumeric characters")
	}
	if r.QuantityUnit != "" && r.QuantityUnit != "base" && r.QuantityUnit != "quote" {
		return errors.New("Quantity unit must be base or quote")
	}
	if r.QuantityUnit == "quote" && (c.cfg.Market != Spot || r.Type != "market" || r.Side != "buy") {
		return errors.New("Quote quantity is only supported for spot market buys")
	}
	if c.cfg.Exchange == Bitget && c.cfg.Market == Spot && r.Type == "market" && r.Side == "buy" && r.QuantityUnit != "quote" {
		return errors.New("Bitget spot market buys require an explicit quote amount")
	}
	if c.cfg.Market == Spot {
		if r.ReduceOnly || r.PositionSide != "" || r.MarginMode != "" {
			return errors.New("Spot orders cannot set position side, margin mode or reduce-only")
		}
	} else {
		if r.MarginMode != "" && r.MarginMode != "cross" && r.MarginMode != "isolated" {
			return errors.New("Margin mode must be cross or isolated")
		}
		if r.PositionSide != "" && r.PositionSide != "net" && r.PositionSide != "long" && r.PositionSide != "short" {
			return errors.New("Position side must be net, long or short")
		}
	}
	return nil
}

func (c *Client) Place(ctx context.Context, r OrderRequest) (Order, error) {
	if e := c.validateOrder(r); e != nil {
		return Order{}, e
	}
	if r.ClientID == "" {
		id, e := clientID()
		if e != nil {
			return Order{}, e
		}
		r.ClientID = id
	}
	switch c.cfg.Exchange {
	case Binance:
		return c.binancePlace(ctx, r)
	case OKX:
		return c.okxPlace(ctx, r)
	default:
		if c.cfg.AccountMode == "unified" {
			return c.utaPlace(ctx, r)
		}
		return c.bitgetPlace(ctx, r)
	}
}

func (c *Client) currentPosition(ctx context.Context, p Position) (Position, error) {
	if c.cfg.Market != Perpetual {
		return Position{}, errors.New("Positions require a perpetual account")
	}
	if e := c.validateSymbol(p.Symbol); e != nil {
		return Position{}, e
	}
	if p.Side != "long" && p.Side != "short" {
		return Position{}, errors.New("Position side must be long or short")
	}
	if !positive(p.Amount) {
		return Position{}, errors.New("Reviewed position amount must be a positive decimal")
	}
	ps, e := c.Positions(ctx, p.Symbol)
	if e != nil {
		return Position{}, e
	}
	for _, v := range ps {
		if v.Symbol == p.Symbol && v.Side == p.Side && v.PositionSide == p.PositionSide && v.MarginMode == p.MarginMode && positive(v.Amount) {
			if compare(v.Amount, p.Amount) > 0 {
				v.Amount = p.Amount
			}
			return v, nil
		}
	}
	return Position{}, errors.New("Position is no longer open; refresh the account")
}

func (c *Client) Close(ctx context.Context, p Position) (Order, error) {
	p, e := c.currentPosition(ctx, p)
	if e != nil {
		return Order{}, e
	}
	side := "sell"
	if p.Side == "short" {
		side = "buy"
	}
	return c.Place(ctx, OrderRequest{Symbol: p.Symbol, Side: side, Type: "market", Amount: p.Amount, PositionSide: p.PositionSide, MarginMode: p.MarginMode, ReduceOnly: true})
}

// Protect creates independent exchange-hosted exits. It returns accepted orders even on partial failure.
func (c *Client) Protect(ctx context.Context, p Position, stopLoss, takeProfit string) ([]Order, error) {
	return c.ProtectWithClientIDs(ctx, p, stopLoss, takeProfit, "", "")
}

// ProtectWithClientIDs allows a persisted fill guardian to reconcile an ambiguous write before continuing.
func (c *Client) ProtectWithClientIDs(ctx context.Context, p Position, stopLoss, takeProfit, stopLossID, takeProfitID string) ([]Order, error) {
	for _, id := range []string{stopLossID, takeProfitID} {
		if id != "" && !idPattern.MatchString(id) {
			return nil, errors.New("Protection client ID must be 1 to 32 alphanumeric characters")
		}
	}
	if stopLoss != "" && takeProfit != "" && stopLossID != "" && stopLossID == takeProfitID {
		return nil, errors.New("Stop loss and take profit must use distinct client IDs")
	}
	if stopLoss == "" && takeProfit == "" {
		return nil, errors.New("Enter a stop loss or take profit")
	}
	for _, v := range []string{stopLoss, takeProfit} {
		if v != "" && !positive(v) {
			return nil, errors.New("Trigger prices must be positive decimals")
		}
	}
	p, e := c.currentPosition(ctx, p)
	if e != nil {
		return nil, e
	}
	if !positive(p.MarkPrice) {
		return nil, errors.New("A current mark price is required to set protection")
	}
	if (p.Side == "long" && (stopLoss != "" && compare(stopLoss, p.MarkPrice) >= 0 || takeProfit != "" && compare(takeProfit, p.MarkPrice) <= 0)) || (p.Side == "short" && (stopLoss != "" && compare(stopLoss, p.MarkPrice) <= 0 || takeProfit != "" && compare(takeProfit, p.MarkPrice) >= 0)) {
		return nil, errors.New("Stop loss and take profit must be on the correct side of the current mark price")
	}
	var orders []Order
	for _, v := range []struct{ price, kind, id string }{{stopLoss, "stop_loss", stopLossID}, {takeProfit, "take_profit", takeProfitID}} {
		if v.price == "" {
			continue
		}
		id := v.id
		if id == "" {
			id, e = clientID()
			if e != nil {
				return orders, e
			}
		}
		var o Order
		switch c.cfg.Exchange {
		case Binance:
			o, e = c.binanceProtect(ctx, p, v.price, v.kind, id)
		case OKX:
			o, e = c.okxProtect(ctx, p, v.price, v.kind, id)
		default:
			if c.cfg.AccountMode == "unified" {
				o, e = c.utaProtect(ctx, p, v.price, v.kind, id)
			} else {
				o, e = c.bitgetProtect(ctx, p, v.price, v.kind, id)
			}
		}
		if e != nil {
			if len(orders) > 0 {
				return orders, &PartialError{Succeeded: orders, Cause: e}
			}
			return orders, e
		}
		orders = append(orders, o)
	}
	return orders, nil
}
