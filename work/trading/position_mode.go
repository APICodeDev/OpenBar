package trading

import (
	"context"
	"errors"
	"strings"
)

// PositionMode reports the account's position mode: "net" for one-way,
// "hedge" for long/short. Orders must carry a positionSide the account
// accepts, otherwise Binance answers "position side does not match setting".
func (c *Client) PositionMode(ctx context.Context) (string, error) {
	if c.cfg.Market == Spot {
		return "net", nil
	}
	switch c.cfg.Exchange {
	case Binance:
		dual, e := c.binanceDualSide(ctx)
		if e != nil {
			return "", e
		}
		if dual {
			return "hedge", nil
		}
		return "net", nil
	case Bybit:
		return c.bybitPositionMode(ctx, "")
	case Gate:
		return c.gatePositionMode(ctx)
	case Hyperliquid:
		return "net", nil // Hyperliquid uses one-way positions only
	case Coinbase, Kraken:
		return "net", nil
	case CoinbaseInt:
		return c.coinbaseIntPositionMode(ctx)
	case KrakenFutures:
		return "net", nil // Kraken Derivatives uses one-way positions
	case OKX:
		v, e := c.request(ctx, "GET", "/api/v5/account/config", nil, nil, "")
		if e != nil {
			return "", e
		}
		// OKX names this field posMode; older SDKs used posSideMode.
		mode := strings.ToLower(firstText(first(v), "posMode", "posSideMode"))
		switch mode {
		case "long_short_mode":
			return "hedge", nil
		case "net_mode":
			return "net", nil
		}
		return "", errors.New("Unsupported OKX position mode")
	default:
		if c.cfg.AccountMode == "unified" {
			v, e := c.request(ctx, "GET", "/api/v3/account/settings", nil, nil, "")
			if e != nil {
				return "", e
			}
			m, ok := v.(map[string]any)
			if !ok {
				return "", errors.New("Invalid Bitget unified account settings")
			}
			switch strings.ToLower(str(m, "holdMode")) {
			case "hedge_mode":
				return "hedge", nil
			case "one_way_mode":
				return "net", nil
			}
			return "", errors.New("Unsupported Bitget unified position mode")
		}
		v, e := c.request(ctx, "GET", "/api/v2/mix/account/account", values("symbol", "BTCUSDT", "productType", "USDT-FUTURES", "marginCoin", "USDT"), nil, "")
		if e != nil {
			return "", e
		}
		switch strings.ToLower(str(first(v), "posMode")) {
		case "hedge_mode":
			return "hedge", nil
		case "one_way_mode":
			return "net", nil
		}
		return "", errors.New("Unsupported Bitget position mode")
	}
}
