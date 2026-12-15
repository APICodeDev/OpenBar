package market

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// DepthLevel is a single price level in an L2 order book. Total is the
// cumulative quantity from the best bid/ask outward through this level.
type DepthLevel struct {
	Price float64
	Qty   float64
	Total float64
}

// OrderBook is an L2 market depth snapshot. Bids are sorted descending
// (best bid first) and Asks are sorted ascending (best ask first).
type OrderBook struct {
	Symbol    string
	Asks      []DepthLevel
	Bids      []DepthLevel
	UpdatedAt int64
}

// SupportsDepth reports whether OpenBar has a live L2 order book feed for sym:
// Binance Spot, Binance USD-M Perpetuals, Bybit Spot, and Bybit Linear Perpetuals.
func SupportsDepth(sym string) bool {
	if sym == "" {
		return false
	}
	if strings.HasPrefix(sym, bybitPrefix) {
		return strings.TrimSuffix(strings.TrimPrefix(sym, bybitPrefix), ".P") != ""
	}
	if !strings.Contains(sym, ":") {
		return strings.TrimSuffix(sym, ".P") != ""
	}
	return false
}

// parseDepthLevels converts [price, qty] string rows into sorted DepthLevels
// with cumulative Total computed outward from the best level. Rows that are
// malformed, non-finite, or have non-positive price or quantity are dropped.
func parseDepthLevels(rows [][]string, desc bool) []DepthLevel {
	out := make([]DepthLevel, 0, len(rows))
	for _, r := range rows {
		if len(r) < 2 {
			continue
		}
		p, errP := strconv.ParseFloat(r[0], 64)
		q, errQ := strconv.ParseFloat(r[1], 64)
		if errP != nil || errQ != nil || math.IsNaN(p) || math.IsInf(p, 0) || math.IsNaN(q) || math.IsInf(q, 0) || p <= 0 || q <= 0 {
			continue
		}
		out = append(out, DepthLevel{Price: p, Qty: q})
	}
	slices.SortFunc(out, func(a, b DepthLevel) int {
		if desc {
			return cmp.Compare(b.Price, a.Price)
		}
		return cmp.Compare(a.Price, b.Price)
	})
	cum := 0.0
	for i := range out {
		cum += out[i].Qty
		out[i].Total = cum
	}
	return out
}

// parseBinanceDepth parses Binance Spot (/api/v3/depth) and USD-M Perpetual
// (/fapi/v1/depth) order book JSON responses.
func parseBinanceDepth(sym string, body []byte) (OrderBook, error) {
	var r struct {
		Code int        `json:"code"`
		Msg  string     `json:"msg"`
		Bids [][]string `json:"bids"`
		Asks [][]string `json:"asks"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return OrderBook{}, err
	}
	if r.Code != 0 {
		return OrderBook{}, fmt.Errorf("binance depth %s: %d %s", sym, r.Code, r.Msg)
	}
	return OrderBook{
		Symbol:    sym,
		Bids:      parseDepthLevels(r.Bids, true),
		Asks:      parseDepthLevels(r.Asks, false),
		UpdatedAt: time.Now().UnixMilli(),
	}, nil
}

// parseBybitDepth parses Bybit v5 (/v5/market/orderbook) order book responses.
func parseBybitDepth(sym string, body []byte) (OrderBook, error) {
	var res struct {
		Bids [][]string `json:"b"`
		Asks [][]string `json:"a"`
		TS   int64      `json:"ts"`
	}
	if err := parseBybit(body, &res); err != nil {
		return OrderBook{}, fmt.Errorf("bybit depth: %w", err)
	}
	ts := res.TS
	if ts <= 0 {
		ts = time.Now().UnixMilli()
	}
	return OrderBook{
		Symbol:    sym,
		Bids:      parseDepthLevels(res.Bids, true),
		Asks:      parseDepthLevels(res.Asks, false),
		UpdatedAt: ts,
	}, nil
}

// binancePerpDepthLimit snaps limit to the smallest value accepted by
// Binance Futures /fapi/v1/depth (5, 10, 20, 50, 100, 500, 1000).
func binancePerpDepthLimit(limit int) int {
	for _, allowed := range []int{5, 10, 20, 50, 100, 500, 1000} {
		if limit <= allowed {
			return allowed
		}
	}
	return 1000
}

// FetchDepth fetches a live L2 order book snapshot for sym from Binance Spot,
// Binance USD-M Perpetuals, or Bybit Spot/Linear Perpetuals.
func FetchDepth(ctx context.Context, httpClient *http.Client, sym string, limit int) (OrderBook, error) {
	if !SupportsDepth(sym) {
		return OrderBook{}, fmt.Errorf("depth unsupported for %s", sym)
	}
	if limit <= 0 {
		limit = 20
	}
	switch {
	case strings.HasPrefix(sym, bybitPrefix):
		cat, maxLim := "spot", 200
		if IsPerp(sym) {
			cat, maxLim = "linear", 500
		}
		lim := min(limit, maxLim)
		q := url.Values{
			"category": {cat},
			"symbol":   {Code(sym)},
			"limit":    {strconv.Itoa(lim)},
		}
		body, err := get(ctx, httpClient, bybitREST+"/v5/market/orderbook?"+q.Encode())
		if err != nil {
			return OrderBook{}, fmt.Errorf("bybit depth: %w", err)
		}
		book, err := parseBybitDepth(sym, body)
		noteThrottle(httpClient, bybitHost, err)
		return book, err

	case IsPerp(sym):
		lim := binancePerpDepthLimit(limit)
		q := url.Values{
			"symbol": {perpSymbol(sym)},
			"limit":  {strconv.Itoa(lim)},
		}
		body, err := get(ctx, httpClient, perpREST+"/fapi/v1/depth?"+q.Encode())
		if err != nil {
			return OrderBook{}, fmt.Errorf("binance perp depth: %w", err)
		}
		return parseBinanceDepth(sym, body)

	default:
		lim := min(limit, 5000)
		q := url.Values{
			"symbol": {sym},
			"limit":  {strconv.Itoa(lim)},
		}
		body, err := get(ctx, httpClient, binanceREST+"/api/v3/depth?"+q.Encode())
		if err != nil {
			return OrderBook{}, fmt.Errorf("binance depth: %w", err)
		}
		return parseBinanceDepth(sym, body)
	}
}
