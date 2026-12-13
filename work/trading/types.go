// Package trading provides signed private exchange requests for spot and USDT perpetual accounts.
package trading

import (
	"context"
	"crypto/rand"
	"encoding/base64"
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
	Binance       Exchange = "binance"
	OKX           Exchange = "okx"
	Bitget        Exchange = "bitget"
	Bybit         Exchange = "bybit"
	Gate          Exchange = "gate"
	Hyperliquid   Exchange = "hyperliquid"
	Coinbase      Exchange = "coinbase"
	Kraken        Exchange = "kraken"
	CoinbaseInt   Exchange = "coinbaseint"   // Coinbase International Exchange (Deribit gateway), perpetuals only
	KrakenFutures Exchange = "krakenfutures" // Kraken Derivatives (Futures), contracts only
	Spot          Market   = "spot"
	Perpetual     Market   = "perpetual"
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
	Leverage, LiquidationPrice                                                           string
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
var symbolPattern = regexp.MustCompile(`^[A-Z0-9]+([-_][A-Z0-9]+){0,2}$`)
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

// multiplyDecimal returns a × b as a plain decimal. Used to convert a base
// coin quantity into a quote amount for venues whose spot market buy takes
// quote spend. The scale keeps both operands' fractional digits so the wire
// value never rounds a small quantity away.
func multiplyDecimal(a, b string) (string, bool) {
	x, ok := new(big.Rat).SetString(a)
	if !ok {
		return "", false
	}
	y, ok := new(big.Rat).SetString(b)
	if !ok {
		return "", false
	}
	scale := 0
	for _, s := range []string{a, b} {
		if _, v, ok := strings.Cut(s, "."); ok && len(v) > scale {
			scale = len(v)
		}
	}
	return x.Mul(x, y).FloatString(scale), true
}

// divideDecimal returns a ÷ b as a plain decimal with the requested scale,
// used to convert a spot quote spend into base coins before lot rounding.
func divideDecimal(a, b string, scale int) (string, bool) {
	x, ok := new(big.Rat).SetString(a)
	if !ok {
		return "", false
	}
	y, ok := new(big.Rat).SetString(b)
	if !ok || y.Sign() == 0 {
		return "", false
	}
	if scale < 0 {
		scale = 0
	}
	return x.Quo(x, y).FloatString(scale), true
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

// subtractDecimal returns a - b as a plain decimal, or false if either input
// is not a number. Used only for informational locked-balance derivation.
func subtractDecimal(a, b string) (string, bool) {
	x, ok := new(big.Rat).SetString(a)
	if !ok {
		return "", false
	}
	y, ok := new(big.Rat).SetString(b)
	if !ok {
		return "", false
	}
	scale := 0
	for _, s := range []string{a, b} {
		if _, v, ok := strings.Cut(s, "."); ok && len(v) > scale {
			scale = len(v)
		}
	}
	return x.Sub(x, y).FloatString(scale), true
}

func clientID() (string, error) {
	b := make([]byte, 12)
	if _, e := rand.Read(b); e != nil {
		return "", e
	}
	return "ob" + hex.EncodeToString(b), nil
}

// SupportedMarkets is the single source of truth for which account markets an
// exchange adapter implements. The UI uses it to hide unsupported choices,
// and Config.Validate uses it to reject combinations that would otherwise
// reach an adapter that cannot serve them.
func SupportedMarkets(ex Exchange) []Market {
	switch ex {
	case Coinbase, Kraken:
		return []Market{Spot}
	case CoinbaseInt, KrakenFutures:
		return []Market{Perpetual}
	case Hyperliquid:
		return []Market{Spot, Perpetual}
	case Binance, OKX, Bitget, Bybit, Gate:
		return []Market{Spot, Perpetual}
	default:
		return nil
	}
}

// DefaultMarket returns the only supported market for an exchange, or the
// requested market when it is supported. It is used when switching exchanges
// so an existing selection never survives into an incompatible profile.
func DefaultMarket(ex Exchange, market Market) Market {
	markets := SupportedMarkets(ex)
	for _, m := range markets {
		if m == market {
			return market
		}
	}
	if len(markets) == 0 {
		return market
	}
	return markets[0]
}

func (c Config) Validate() error {
	if c.Exchange == Bitget {
		if c.AccountMode != "" && c.AccountMode != "classic" && c.AccountMode != "unified" {
			return errors.New("Bitget account mode must be classic or unified")
		}
	} else if c.AccountMode != "" {
		return errors.New("Account mode is only applicable to Bitget")
	}
	markets := SupportedMarkets(c.Exchange)
	if len(markets) == 0 {
		return errors.New("Unsupported exchange")
	}
	validMarket := false
	for _, m := range markets {
		if c.Market == m {
			validMarket = true
			break
		}
	}
	if !validMarket {
		if c.Exchange == Hyperliquid {
			return errors.New("Hyperliquid supports perpetual accounts only")
		}
		if c.Exchange == CoinbaseInt || c.Exchange == KrakenFutures {
			return errors.New("This exchange supports perpetual accounts only")
		}
		if c.Exchange == Coinbase || c.Exchange == Kraken {
			return errors.New("Coinbase and Kraken support spot accounts only")
		}
		return errors.New("Unsupported market")
	}
	if strings.TrimSpace(c.APIKey) == "" || strings.TrimSpace(c.Secret) == "" {
		return errors.New("API key and secret are required")
	}
	// Binance and OKX/Bitget need a passphrase in addition to key/secret.
	// Bybit/Gate/Kraken/Coinbase/CoinbaseInt/KrakenFutures use key+secret only.
	// Hyperliquid is a wallet-signing DEX: APIKey carries the wallet address
	// and Secret the private key; none of these uses a passphrase.
	if c.Exchange != Binance && c.Exchange != Bybit && c.Exchange != Gate && c.Exchange != Hyperliquid && c.Exchange != Coinbase && c.Exchange != Kraken && c.Exchange != CoinbaseInt && c.Exchange != KrakenFutures && strings.TrimSpace(c.Passphrase) == "" {
		return errors.New("Passphrase is required")
	}
	if c.Exchange == Hyperliquid {
		if !strings.HasPrefix(strings.TrimSpace(c.APIKey), "0x") || len(strings.TrimSpace(c.APIKey)) != 42 {
			return errors.New("Hyperliquid wallet address must start with 0x and be 42 characters")
		}
		key := strings.TrimPrefix(strings.TrimSpace(c.Secret), "0x")
		if len(key) != 64 {
			return errors.New("Hyperliquid private key must be 32-byte hex")
		}
		if _, e := hex.DecodeString(key); e != nil {
			return errors.New("Hyperliquid private key must be 32-byte hex")
		}
	}
	if c.Exchange == KrakenFutures {
		// Kraken Derivatives secret is a base64-encoded key; require valid base64.
		key := strings.TrimSpace(c.Secret)
		if _, e := base64.StdEncoding.DecodeString(key); e != nil {
			return errors.New("Kraken Futures secret must be base64 encoded")
		}
	}
	for _, s := range []string{c.APIKey, c.Secret, c.Passphrase} {
		if (c.Exchange == Coinbase || c.Exchange == CoinbaseInt) && strings.Contains(s, "-----BEGIN") {
			continue // Coinbase stores a multi-line PEM private key
		}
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
	switch c.cfg.Exchange {
	case OKX:
		if c.cfg.Market == Perpetual && !strings.HasSuffix(symbol, "-USDT-SWAP") {
			return errors.New("Only USDT perpetual symbols are supported")
		}
		if c.cfg.Market == Spot && strings.Count(symbol, "-") != 1 {
			return errors.New("Use an OKX spot symbol such as BTC-USDT")
		}
	case Coinbase:
		// Advanced Trade quotes most pairs in USDC; legacy USD and USDT
		// pairs remain valid where the venue still lists them.
		if strings.Count(symbol, "-") != 1 || !(strings.HasSuffix(symbol, "-USDC") || strings.HasSuffix(symbol, "-USD") || strings.HasSuffix(symbol, "-USDT")) {
			return errors.New("Use a Coinbase symbol such as BTC-USDC")
		}
	case CoinbaseInt:
		// Current gateway instruments are BTC-PERPETUAL / ETH-PERPETUAL.
		// Keep the old BTC-USD-PERP spelling for saved profiles.
		s := strings.ToUpper(symbol)
		if (strings.Count(s, "-") == 1 && strings.HasSuffix(s, "-PERPETUAL")) ||
			(strings.Count(s, "-") == 2 && strings.HasSuffix(s, "-PERP")) {
			return nil
		}
		return errors.New("Use a Coinbase International instrument such as BTC-PERPETUAL")
	case Kraken:
		if strings.ContainsAny(symbol, "-_") || len(symbol) < 6 {
			return errors.New("Use a Kraken pair such as XBTUSD")
		}
	case KrakenFutures:
		// Kraken Derivatives futures symbols: PF_XBTUSD (linear) or PI_XBTUSD
		// (inverse); must carry the PF_/PI_ prefix and an underscore.
		if !strings.Contains(symbol, "_") || (!strings.HasPrefix(symbol, "PF_") && !strings.HasPrefix(symbol, "PI_")) {
			return errors.New("Use a Kraken Futures symbol such as PF_XBTUSD")
		}
	case Gate:
		// Gate native symbols use BTC_USDT; internal normalized symbols use BTCUSDT.
		native := strings.Replace(symbol, "_", "", 1)
		if !strings.HasSuffix(native, "USDT") || strings.Count(native, "USDT") != 1 {
			return errors.New("Use a Gate symbol such as BTC_USDT; perpetuals must settle in USDT")
		}
	case Hyperliquid:
		if c.cfg.Market == Spot {
			if !strings.HasSuffix(symbol, "USDC") || len(symbol) <= len("USDC") {
				return errors.New("Use a Hyperliquid spot symbol such as PURRUSDC")
			}
		} else if !strings.HasSuffix(symbol, "USDT") || len(symbol) <= len("USDT") {
			return errors.New("Use a Hyperliquid perpetual symbol such as BTCUSDT")
		}
	default:
		if strings.Contains(symbol, "-") || (c.cfg.Market == Perpetual && !strings.HasSuffix(symbol, "USDT")) {
			return errors.New("Use a native symbol such as BTCUSDT; perpetuals must settle in USDT")
		}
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
	quoteSpotBuy := c.cfg.Market == Spot && r.Side == "buy" && (r.Type == "market" || c.cfg.Exchange == Hyperliquid)
	if r.QuantityUnit == "quote" && c.cfg.Exchange != CoinbaseInt && !quoteSpotBuy {
		return errors.New("Quote quantity is only supported for spot buys")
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
	case Bybit:
		return c.bybitPlace(ctx, r)
	case Gate:
		return c.gatePlace(ctx, r)
	case Hyperliquid:
		return c.hlPlace(ctx, r)
	case Coinbase:
		return c.coinbasePlace(ctx, r)
	case Kraken:
		return c.krakenPlace(ctx, r)
	case CoinbaseInt:
		return c.coinbaseIntPlace(ctx, r)
	case KrakenFutures:
		return c.krakenFuturesPlace(ctx, r)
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
		case Bybit:
			o, e = c.bybitProtect(ctx, p, v.price, v.kind, id)
		case Gate:
			o, e = c.gateProtect(ctx, p, v.price, v.kind, id)
		case Hyperliquid:
			o, e = c.hlProtect(ctx, p, v.price, v.kind, id)
		case Coinbase:
			o, e = c.coinbaseProtect(ctx, p, v.price, v.kind, id)
		case Kraken:
			o, e = c.krakenProtect(ctx, p, v.price, v.kind, id)
		case CoinbaseInt:
			o, e = c.coinbaseIntProtect(ctx, p, v.price, v.kind, id)
		case KrakenFutures:
			o, e = c.krakenFuturesProtect(ctx, p, v.price, v.kind, id)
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
