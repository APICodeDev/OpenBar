package trading

import (
	"errors"
	"math"
	"strconv"
	"strings"
)

// LotSpec describes an exchange's order-size rules for one symbol.
// Step and MinQty are in the order unit: base coins on Binance and Bitget,
// contracts on OKX. Face is the base coins per contract (1 on base-unit
// exchanges). MinNotional is the minimum quote value; on OKX the effective
// minimum is MinQty*Face*price, computed at order time.
type LotSpec struct {
	Step, MinQty, MinNotional, Face float64
	Contracts                       bool
}

// BaseSymbol reduces an exchange symbol to its base coin: BTCUSDT -> BTC,
// BTC-USDT-SWAP -> BTC.
func BaseSymbol(symbol string) string {
	s := strings.ToUpper(strings.TrimSpace(symbol))
	// Coinbase International instruments: BTC-PERPETUAL / BTC_USDC-PERPETUAL
	// and the legacy BTC-USD-PERP spelling all reduce to BTC.
	if strings.HasSuffix(s, "-PERPETUAL") {
		s = strings.TrimSuffix(s, "-PERPETUAL")
		return strings.TrimSuffix(s, "_USDC")
	}
	if i := strings.Index(s, "-USD-PERP"); i > 0 {
		return s[:i]
	}
	// Coinbase Advanced Trade spot pairs: BTC-USDC / BTC-USD / BTC-USDT.
	if i := strings.LastIndex(s, "-"); i > 0 {
		switch s[i:] {
		case "-USDC", "-USD", "-USDT":
			return s[:i]
		}
	}
	// Gate pairs use an underscore: BTC_USDT.
	if i := strings.LastIndex(s, "_"); i > 0 {
		switch s[i:] {
		case "_USDC", "_USD", "_USDT":
			return s[:i]
		}
	}
	// Kraken Derivatives symbols: PF_XBTUSD / PI_XBTUSD -> XBT.
	if strings.HasPrefix(s, "PF_") || strings.HasPrefix(s, "PI_") {
		s = strings.TrimPrefix(strings.TrimPrefix(s, "PF_"), "PI_")
		return strings.TrimSuffix(s, "USD")
	}
	s = strings.TrimSuffix(s, "-USDT-SWAP")
	s = strings.TrimSuffix(s, "-USDT")
	s = strings.TrimSuffix(s, "USDT")
	s = strings.TrimSuffix(s, "-SWAP")
	// Hyperliquid spot pairs are USDC-quoted: PURRUSDC -> PURR.
	if strings.HasSuffix(s, "USDC") && len(s) > len("USDC") {
		return strings.TrimSuffix(s, "USDC")
	}
	return s
}

// lotSpecs is the verified rule book, queried from each exchange's public
// contract/instrument endpoint. Single source of truth for sizing live orders.
var lotSpecs = map[Exchange]map[string]LotSpec{
	Binance: {
		"BTC":  {Step: 0.001, MinQty: 0.001, MinNotional: 50},
		"ETH":  {Step: 0.001, MinQty: 0.001, MinNotional: 20},
		"XRP":  {Step: 0.1, MinQty: 0.1, MinNotional: 5},
		"SOL":  {Step: 0.01, MinQty: 0.01, MinNotional: 5},
		"BNB":  {Step: 0.01, MinQty: 0.01, MinNotional: 5},
		"DOGE": {Step: 1, MinQty: 1, MinNotional: 5},
		"ADA":  {Step: 1, MinQty: 1, MinNotional: 5},
		"TRX":  {Step: 1, MinQty: 1, MinNotional: 5},
		"LTC":  {Step: 0.001, MinQty: 0.001, MinNotional: 20},
		"LINK": {Step: 0.01, MinQty: 0.01, MinNotional: 20},
		"AVAX": {Step: 1, MinQty: 1, MinNotional: 5},
	},
	OKX: {
		"BTC":  {Step: 0.01, MinQty: 0.01, Face: 0.01, Contracts: true},
		"ETH":  {Step: 0.01, MinQty: 0.01, Face: 0.1, Contracts: true},
		"XRP":  {Step: 0.01, MinQty: 0.01, Face: 100, Contracts: true},
		"SOL":  {Step: 0.01, MinQty: 0.01, Face: 1, Contracts: true},
		"BNB":  {Step: 1, MinQty: 1, Face: 0.01, Contracts: true},
		"DOGE": {Step: 0.01, MinQty: 0.01, Face: 1000, Contracts: true},
		"ADA":  {Step: 0.1, MinQty: 0.1, Face: 100, Contracts: true},
		"TRX":  {Step: 0.01, MinQty: 0.01, Face: 1000, Contracts: true},
		"LTC":  {Step: 0.1, MinQty: 0.1, Face: 1, Contracts: true},
		"AVAX": {Step: 0.1, MinQty: 0.1, Face: 1, Contracts: true},
	},
	Bitget: {
		"BTC":  {Step: 0.0001, MinQty: 0.0001, MinNotional: 5},
		"ETH":  {Step: 0.01, MinQty: 0.01, MinNotional: 5},
		"XRP":  {Step: 1, MinQty: 1, MinNotional: 5},
		"SOL":  {Step: 0.1, MinQty: 0.1, MinNotional: 5},
		"BNB":  {Step: 0.01, MinQty: 0.01, MinNotional: 5},
		"DOGE": {Step: 1, MinQty: 1, MinNotional: 5},
		"ADA":  {Step: 1, MinQty: 1, MinNotional: 5},
		"TRX":  {Step: 1, MinQty: 1, MinNotional: 5},
	},
	// Bybit V5 linear: qty is base coins, verified from /v5/market/instruments-info.
	Bybit: {
		"BTC":  {Step: 0.001, MinQty: 0.001, MinNotional: 5},
		"ETH":  {Step: 0.01, MinQty: 0.01, MinNotional: 5},
		"SOL":  {Step: 0.01, MinQty: 0.01, MinNotional: 5},
		"XRP":  {Step: 0.1, MinQty: 0.1, MinNotional: 5},
		"DOGE": {Step: 1, MinQty: 1, MinNotional: 5},
	},
	// Gate USDT futures: qty is contract count (Face = quanto_multiplier).
	Gate: {
		"BTC":  {Step: 1, MinQty: 1, Face: 0.0001, Contracts: true},
		"ETH":  {Step: 1, MinQty: 1, Face: 0.01, Contracts: true},
		"SOL":  {Step: 1, MinQty: 1, Face: 1, Contracts: true},
		"XRP":  {Step: 1, MinQty: 1, Face: 10, Contracts: true},
		"DOGE": {Step: 1, MinQty: 1, Face: 10, Contracts: true},
	},
	// Hyperliquid: qty is base coins; szDecimals from /info meta.
	Hyperliquid: {
		"PURR": {Step: 1, MinQty: 1, MinNotional: 1},
		"BTC":  {Step: 0.00001, MinQty: 0.00001, MinNotional: 10},
		"ETH":  {Step: 0.0001, MinQty: 0.0001, MinNotional: 10},
		"SOL":  {Step: 0.01, MinQty: 0.01, MinNotional: 10},
	},
	// Coinbase International (Deribit gateway): inverse contracts quote in
	// USD while USDC linear contracts take base coins. The size rules below
	// are expressed in base coins and verified from the instrument meta.
	CoinbaseInt: {
		"BTC":  {Step: 0.0001, MinQty: 0.0001, MinNotional: 10},
		"ETH":  {Step: 0.001, MinQty: 0.001, MinNotional: 10},
		"SOL":  {Step: 0.01, MinQty: 0.01, MinNotional: 10},
		"XRP":  {Step: 0.1, MinQty: 0.1, MinNotional: 10},
		"DOGE": {Step: 1, MinQty: 1, MinNotional: 10},
	},
	// Kraken Derivatives PF_ perpetuals are base-coin sized. The public
	// instrument metadata reports contractSize=1 (one unit of base coin), and
	// a live 0.0001 XBT order was accepted with ~40 USD free margin while a
	// 1 XBT order was rejected for insufficient funds. These are base units,
	// not contract counts with a hidden face value.
	KrakenFutures: {
		"XBT":  {Step: 0.0001, MinQty: 0.0001},
		"ETH":  {Step: 0.01, MinQty: 0.01},
		"SOL":  {Step: 0.1, MinQty: 0.1},
		"XRP":  {Step: 1, MinQty: 1},
		"DOGE": {Step: 100, MinQty: 100},
	},
}

// OrderSpec returns the verified lot rules for an exchange symbol.
func OrderSpec(ex Exchange, symbol string) (LotSpec, bool) {
	m, ok := lotSpecs[ex]
	if !ok {
		return LotSpec{}, false
	}
	sp, ok := m[BaseSymbol(symbol)]
	if !ok {
		return LotSpec{}, false
	}
	if sp.Face == 0 {
		sp.Face = 1
	}
	return sp, true
}

// FaceValue is the base amount held by one OKX perpetual contract.
func FaceValue(symbol string) (float64, bool) {
	sp, ok := OrderSpec(OKX, symbol)
	if !ok || !sp.Contracts {
		return 0, false
	}
	return sp.Face, true
}

// baseLotStep returns the smallest step expressed in base coins. Contract
// markets multiply the contract step by the face value; every other market
// already quotes its step in base coins.
func baseLotStep(ex Exchange, market Market, symbol string) (float64, bool) {
	sp, ok := OrderSpec(ex, symbol)
	if !ok {
		return 0, false
	}
	if market == Perpetual && sp.Contracts {
		return sp.Step * sp.Face, true
	}
	// The lot book for Gate/OKX stores the perpetual's contract step (1 on
	// Gate), but their spot markets accept fractional base coins. Reusing the
	// contract step rounds a quote-budget buy to a whole coin (150000 USDT at
	// 60000 -> 2 BTC instead of 2.5, or below-minimum on smaller budgets).
	if market == Spot && sp.Contracts {
		return 1e-8, true
	}
	return sp.Step, true
}

// BaseAmount renders a wire size as base coins for the exchange-API panel.
// Gate and OKX perpetuals report contract counts on the wire; showing those
// numbers to a user who thinks in coins is misleading. Other markets pass
// through unchanged.
func BaseAmount(ex Exchange, market Market, symbol, wire string) string {
	s := strings.TrimSpace(wire)
	sp, ok := OrderSpec(ex, symbol)
	if !ok || market != Perpetual || !sp.Contracts {
		return s
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v <= 0 {
		return s
	}
	qty := FormatQty(v*sp.Face, sp.Step*sp.Face)
	if i := strings.IndexByte(qty, '.'); i >= 0 {
		qty = strings.TrimRight(qty, "0")
		qty = strings.TrimSuffix(qty, ".")
	}
	return qty
}

// perpetualUsesContracts reports whether an exchange sizes its perpetual
// orders in contract counts rather than base coins. Gate and OKX do; sending
// a base-coin amount to them without a known face value would wire the base
// count as contract count and multiply the position by 1/Face (10x on Gate's
// ADA_USDT, 1e7x on PEPE).
func perpetualUsesContracts(ex Exchange) bool {
	for _, sp := range lotSpecs[ex] {
		if sp.Contracts {
			return true
		}
	}
	return false
}

// WireAmount converts a base-coin size from the exchange-API panel into the
// quantity the venue expects. Base-unit venues keep base coins; Gate and OKX
// perpetuals are rounded down to a whole contract lot.
func WireAmount(ex Exchange, market Market, symbol, base string) (string, error) {
	s := strings.TrimSpace(base)
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v <= 0 {
		return "", errors.New("Amount must be a positive decimal")
	}
	sp, ok := OrderSpec(ex, symbol)
	if !ok {
		// A contract-count perpetual without a verified face value must be
		// rejected: the base-coin number cannot be safely wired as a contract
		// count. Base-unit venues can still use the entered decimal as-is.
		if market == Perpetual && perpetualUsesContracts(ex) {
			return "", ErrNoSpec
		}
		return s, nil
	}
	if market == Perpetual && sp.Contracts {
		contracts := FloorToStep(v/sp.Face, sp.Step)
		if contracts <= 0 {
			return "", ErrBelowMinQty
		}
		qty := FormatQty(contracts, sp.Step)
		if i := strings.IndexByte(qty, '.'); i >= 0 {
			qty = strings.TrimRight(qty, "0")
			qty = strings.TrimSuffix(qty, ".")
		}
		return qty, nil
	}
	// Base-unit venues accept the decimal string the user entered; do not
	// rewrite it into the lot precision or an already-reviewed order changes.
	return s, nil
}

// QuoteToBaseAmount converts a quote-currency budget into base coins with the
// supplied execution price. Limit orders pass their limit price; market
// orders pass the latest market price supplied by the caller.
func QuoteToBaseAmount(ex Exchange, market Market, symbol, quote, price string) (string, error) {
	q, err := strconv.ParseFloat(strings.TrimSpace(quote), 64)
	if err != nil || q <= 0 {
		return "", errors.New("Quote amount must be a positive decimal")
	}
	px, err := strconv.ParseFloat(strings.TrimSpace(price), 64)
	if err != nil || px <= 0 {
		return "", errors.New("A positive price is required to convert a quote amount")
	}
	base := q / px
	step, ok := baseLotStep(ex, market, symbol)
	if ok {
		base = FloorToStep(base, step)
	}
	if base <= 0 {
		return "", ErrBelowMinQty
	}
	if ok {
		return FormatQty(base, step), nil
	}
	return strconv.FormatFloat(base, 'f', 8, 64), nil
}

// FloorToStep rounds down to a multiple of step, keeping an order within its
// funded budget.
func FloorToStep(v, step float64) float64 {
	if step <= 0 {
		return v
	}
	return math.Floor(v/step+1e-9) * step
}

// FormatQty renders a quantity at exactly the step's precision.
func FormatQty(q, step float64) string {
	s := strconv.FormatFloat(step, 'f', -1, 64)
	dec := 0
	if i := strings.IndexByte(s, '.'); i >= 0 {
		dec = len(s) - i - 1
	}
	if dec > 8 {
		dec = 8
	}
	return strconv.FormatFloat(q, 'f', dec, 64)
}

// PercentAmount converts a percentage of available quote with leverage into
// a perpetual order quantity on the exchange's lot size, rounded down. It
// returns the order unit ("base" or "contracts") and the resulting notional;
// below the exchange minimums it still returns the rounded amount, with
// ErrBelowMinQty or ErrBelowNotional, so the caller can show it.
func PercentAmount(ex Exchange, symbol string, px, free, pct, leverage float64) (amount, unit string, notional float64, err error) {
	sp, ok := OrderSpec(ex, symbol)
	if !ok {
		return "", "", 0, ErrNoSpec
	}
	base := free * pct * leverage / px
	unit = "base"
	if sp.Contracts {
		base /= sp.Face
		unit = "contracts"
	}
	qty := FloorToStep(base, sp.Step)
	amount = FormatQty(qty, sp.Step)
	q, _ := strconv.ParseFloat(amount, 64)
	if q <= 0 || q+1e-9 < sp.MinQty {
		return amount, unit, 0, ErrBelowMinQty
	}
	notional = q
	if sp.Contracts {
		notional *= sp.Face
	}
	notional *= px
	if notional+1e-9 < sp.MinValue(px) {
		return amount, unit, notional, ErrBelowNotional
	}
	return amount, unit, notional, nil
}

// MinValue is the smallest quote value an order may have at price: the
// exchange's minimum notional, or one minimum lot of contracts on OKX.
func (sp LotSpec) MinValue(price float64) float64 {
	if sp.Contracts {
		return sp.MinQty * sp.Face * price
	}
	return sp.MinNotional
}

var (
	ErrNoSpec        = errors.New("order-size rules unknown for this symbol")
	ErrBelowMinQty   = errors.New("quantity below exchange minimum")
	ErrBelowNotional = errors.New("notional below exchange minimum")
)
