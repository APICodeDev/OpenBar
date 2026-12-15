package trading

import (
	"context"
	"errors"
	"strconv"
	"strings"
)

// LeverageSetting is the leverage configured at the exchange for one symbol,
// margin mode and position side. Live leverage is always set at the exchange;
// this package only reads it back for display and for percentage sizing.
type LeverageSetting struct {
	Symbol       string
	MarginMode   string // cross / isolated; empty when the exchange does not split by mode
	PositionSide string // net / long / short
	Value        float64
}

// AccountLeverages reads the exchange's account-level leverage settings.
// Spot has no leverage and returns an empty slice. Read failures are returned
// to the caller, which may keep using position leverage as a fallback.
func (c *Client) AccountLeverages(ctx context.Context, symbol string) ([]LeverageSetting, error) {
	if c.cfg.Market == Spot {
		return nil, nil
	}
	if symbol != "" {
		if e := c.validateSymbol(symbol); e != nil {
			return nil, e
		}
	}
	switch c.cfg.Exchange {
	case Binance:
		return c.binanceLeverages(ctx, symbol)
	case OKX:
		return c.okxLeverages(ctx, symbol)
	case Bybit:
		return c.bybitLeverages(ctx, symbol)
	case Gate:
		return c.gateLeverages(ctx, symbol)
	case Hyperliquid:
		return c.hlLeverages(ctx, symbol)
	case Coinbase:
		return c.coinbaseLeverages(ctx, symbol)
	case Kraken:
		return c.krakenLeverages(ctx, symbol)
	case CoinbaseInt:
		return c.coinbaseIntLeverages(ctx, symbol)
	case KrakenFutures:
		return c.krakenFuturesLeverages(ctx, symbol)
	default:
		if c.cfg.AccountMode == "unified" {
			return c.utaLeverages(ctx, symbol)
		}
		return c.bitgetLeverages(ctx, symbol)
	}
}

func leverageValue(s string) float64 {
	v, e := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if e != nil || v <= 0 {
		return 0
	}
	return v
}

func appendLeverage(out []LeverageSetting, sym, mode, side, raw string) []LeverageSetting {
	v := leverageValue(raw)
	if sym == "" || v <= 0 {
		return out
	}
	return append(out, LeverageSetting{Symbol: sym, MarginMode: mode, PositionSide: side, Value: v})
}

func parseBinanceLeverage(rs []map[string]any, symbol string) []LeverageSetting {
	var out []LeverageSetting
	for _, r := range rs {
		sym := str(r, "symbol")
		if sym == "" || symbol != "" && sym != symbol {
			continue
		}
		side := strings.ToLower(str(r, "positionSide"))
		if side == "both" || side == "" || side != "long" && side != "short" {
			side = "net"
		}
		out = appendLeverage(out, sym, "", side, str(r, "leverage"))
	}
	return out
}

// Binance positionRisk returns a leverage for every contract, even with no
// open position, so it doubles as the account leverage-setting endpoint.
func (c *Client) binanceLeverages(ctx context.Context, symbol string) ([]LeverageSetting, error) {
	v, e := c.request(ctx, "GET", "/fapi/v2/positionRisk", values("symbol", symbol), nil, "")
	if e != nil {
		return nil, e
	}
	rs, e := queryRows(v)
	if e != nil {
		return nil, e
	}
	return parseBinanceLeverage(rs, symbol), nil
}

func parseOKXLeverage(v any, mode, symbol string) []LeverageSetting {
	var out []LeverageSetting
	for _, r := range rows(v) {
		inst := str(r, "instId")
		if inst == "" || symbol != "" && inst != symbol {
			continue
		}
		side := strings.ToLower(str(r, "posSide"))
		if side != "long" && side != "short" {
			side = "net"
		}
		out = appendLeverage(out, inst, mode, side, str(r, "lever"))
	}
	return out
}

// OKX splits leverage by margin mode, so both modes are queried. One mode may
// be unavailable for an account (for example portfolio margin); a successful
// partial answer is still useful.
func (c *Client) okxLeverages(ctx context.Context, symbol string) ([]LeverageSetting, error) {
	var out []LeverageSetting
	var firstErr error
	for _, mode := range []string{"cross", "isolated"} {
		v, e := c.request(ctx, "GET", "/api/v5/account/leverage-info", values("mgnMode", mode, "instId", symbol), nil, "")
		if e != nil {
			if firstErr == nil {
				firstErr = e
			}
			continue
		}
		out = append(out, parseOKXLeverage(v, mode, symbol)...)
	}
	if len(out) == 0 && firstErr != nil {
		return nil, firstErr
	}
	return out, nil
}

func parseBitgetLeverage(v any, symbol string) []LeverageSetting {
	r := first(v)
	if len(r) == 0 {
		return nil
	}
	sym := strings.ToUpper(str(r, "symbol"))
	if sym == "" && symbol != "" {
		sym = strings.ToUpper(symbol)
	}
	if symbol != "" && sym != strings.ToUpper(symbol) {
		return nil
	}
	var out []LeverageSetting
	out = appendLeverage(out, sym, "cross", "net", str(r, "crossedMarginLeverage"))
	out = appendLeverage(out, sym, "isolated", "long", str(r, "isolatedLongLever"))
	out = appendLeverage(out, sym, "isolated", "short", str(r, "isolatedShortLever"))
	return out
}

func (c *Client) bitgetLeverages(ctx context.Context, symbol string) ([]LeverageSetting, error) {
	v, e := c.request(ctx, "GET", "/api/v2/mix/account/account", values("symbol", symbol, "productType", "USDT-FUTURES", "marginCoin", "USDT"), nil, "")
	if e != nil {
		return nil, e
	}
	return parseBitgetLeverage(v, symbol), nil
}

func parseUTALeverage(v any, symbol string) ([]LeverageSetting, error) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("Invalid Bitget unified account settings")
	}
	rs, e := queryRows(m["symbolConfigList"])
	if e != nil {
		return nil, e
	}
	var out []LeverageSetting
	for _, r := range rs {
		if strings.ToUpper(str(r, "category")) != "USDT-FUTURES" {
			continue
		}
		sym := strings.ToUpper(str(r, "symbol"))
		if sym == "" || symbol != "" && sym != strings.ToUpper(symbol) {
			continue
		}
		mode := strings.ToLower(str(r, "marginMode"))
		if mode == "crossed" {
			mode = "cross"
		}
		out = appendLeverage(out, sym, mode, "net", str(r, "leverage"))
	}
	return out, nil
}

func (c *Client) utaLeverages(ctx context.Context, symbol string) ([]LeverageSetting, error) {
	v, e := c.request(ctx, "GET", "/api/v3/account/settings", nil, nil, "")
	if e != nil {
		return nil, e
	}
	return parseUTALeverage(v, symbol)
}
