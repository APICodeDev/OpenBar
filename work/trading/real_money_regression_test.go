package trading

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

// A venue can answer HTTP 200 with result=success while rejecting the order
// inside sendStatus. A rejected close/protective order must never be reported
// as placed — otherwise a failed exit looks like a successful one.
func TestKrakenFuturesRejectedOrderIsAnError(t *testing.T) {
	const secret = "dGVzdC1zZWNyZXQ=" // base64("test-secret")
	routes := map[string]func(*http.Request) (int, string){
		"POST /derivatives/api/v3/sendorder": func(*http.Request) (int, string) {
			return 200, `{"result":"success","sendStatus":{"order_id":"","status":"insufficientAvailableFunds","reason":"Insufficient available funds"}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: KrakenFutures, Market: Perpetual, APIKey: "api-key", Secret: secret}, routes)
	_, e := c.Place(context.Background(), OrderRequest{Symbol: "PF_XBTUSD", Side: "sell", Type: "market", Amount: "1", ClientID: "ob1"})
	if e == nil {
		t.Fatal("rejected Kraken Futures order returned no error")
	}
	if _, ok := e.(*APIError); !ok {
		t.Fatalf("error = %T %v, want *APIError", e, e)
	}
}

// A protected entry on Kraken Futures must place a plain entry and defer the
// exits until the fill. Passing preset exits to Place would rewrite the entry
// itself into orderType=stp, so the account neither opens nor gets protection.
func TestKrakenFuturesProtectedEntryStaysAnEntry(t *testing.T) {
	const secret = "dGVzdC1zZWNyZXQ="
	var sentBody string
	routes := map[string]func(*http.Request) (int, string){
		"GET /derivatives/api/v3/openpositions": func(*http.Request) (int, string) {
			return 200, `{"result":"success","openPositions":[]}`
		},
		"POST /derivatives/api/v3/sendorder": func(r *http.Request) (int, string) {
			b, _ := io.ReadAll(r.Body)
			sentBody = string(b)
			return 200, `{"result":"success","sendStatus":{"order_id":"oid-1","status":"placed","orderEvents":[{"order":{"orderId":"oid-1","type":"mkt","symbol":"PF_XBTUSD","side":"buy","quantity":"1","filled":"0"}}]}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: KrakenFutures, Market: Perpetual, APIKey: "api-key", Secret: secret}, routes)
	result, e := c.PlaceEntry(context.Background(),
		OrderRequest{Symbol: "PF_XBTUSD", Side: "buy", Type: "market", Amount: "1", ClientID: "ob1"}, "50000", "70000")
	if e != nil {
		t.Fatalf("entry: %v", e)
	}
	if !result.Pending {
		t.Fatal("protected entry must be Pending so exits are placed after the fill")
	}
	if strings.Contains(sentBody, "orderType=stp") || strings.Contains(sentBody, "stopPrice=") || strings.Contains(sentBody, "orderType=take_profit") {
		t.Fatalf("entry order was rewritten into a trigger order: %q", sentBody)
	}
	if !strings.Contains(sentBody, "orderType=mkt") {
		t.Fatalf("entry order lost its market type: %q", sentBody)
	}
}

// Only venues whose Place attaches TP/SL may carry preset exits. The rest —
// including Kraken Futures and Coinbase International — must defer them.
func TestEntryProtectionAttachmentVenues(t *testing.T) {
	for _, x := range []Exchange{OKX, Bitget, Bybit} {
		if !exchangeAttachesEntryProtection(x) {
			t.Errorf("%s should attach preset protection", x)
		}
	}
	for _, x := range []Exchange{Binance, Hyperliquid, Kraken, KrakenFutures, Coinbase, CoinbaseInt, Gate} {
		if exchangeAttachesEntryProtection(x) {
			t.Errorf("%s must defer protection until the fill", x)
		}
	}
}

// Bybit spot market orders default to quote spend. A base-quantity buy must
// explicitly set marketUnit=baseCoin or the filled size is off by a price.
func TestBybitSpotBaseMarketBuyUsesBaseCoin(t *testing.T) {
	var body string
	routes := map[string]func(*http.Request) (int, string){
		"POST /v5/order/create": func(r *http.Request) (int, string) {
			b, _ := io.ReadAll(r.Body)
			body = string(b)
			id := ""
			for _, part := range strings.Split(strings.Trim(string(b), "{}"), ",") {
				if kv := strings.SplitN(part, ":", 2); len(kv) == 2 && strings.Contains(kv[0], "orderLinkId") {
					id = strings.Trim(strings.TrimSpace(kv[1]), `"`)
				}
			}
			return 200, `{"retCode":0,"result":{"orderId":"2","orderLinkId":"` + id + `"}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Bybit, Market: Spot, APIKey: "k", Secret: "s"}, routes)
	if _, e := c.Place(context.Background(), OrderRequest{Symbol: "BTCUSDT", Side: "buy", Type: "market", Amount: "0.01", ClientID: "ob1"}); e != nil {
		t.Fatalf("place: %v", e)
	}
	if !strings.Contains(body, `"marketUnit":"baseCoin"`) {
		t.Fatalf("base market buy missing marketUnit=baseCoin: %q", body)
	}
	if _, e := c.Place(context.Background(), OrderRequest{Symbol: "BTCUSDT", Side: "buy", Type: "market", Amount: "100", ClientID: "ob2", QuantityUnit: "quote"}); e != nil {
		t.Fatalf("quote place: %v", e)
	}
	if !strings.Contains(body, `"marketUnit":"quoteCoin"`) {
		t.Fatalf("quote market buy missing marketUnit=quoteCoin: %q", body)
	}
}

// Gate spot market BUY reads `amount` as quote spend; a base quantity must be
// converted with the ticker price or it buys a price-factor less.
func TestGateSpotBaseMarketBuyConvertsToQuote(t *testing.T) {
	var body string
	routes := map[string]func(*http.Request) (int, string){
		"GET /api/v4/spot/tickers": func(*http.Request) (int, string) {
			return 200, `[{"currency_pair":"BTC_USDT","last":"60000"}]`
		},
		"POST /api/v4/spot/orders": func(r *http.Request) (int, string) {
			b, _ := io.ReadAll(r.Body)
			body = string(b)
			return 200, `{"id":"2","text":"t-ob1"}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Gate, Market: Spot, APIKey: "k", Secret: "s"}, routes)
	if _, e := c.Place(context.Background(), OrderRequest{Symbol: "BTC_USDT", Side: "buy", Type: "market", Amount: "0.01", ClientID: "ob1"}); e != nil {
		t.Fatalf("place: %v", e)
	}
	// 0.01 BTC × 60000 = 600 USDT of quote spend.
	if !strings.Contains(body, `"amount":"600.00"`) {
		t.Fatalf("base market buy did not convert to quote: %q", body)
	}
}

// Gate hedge accounts report dual_long/dual_short rows, not just "dual".
func TestGatePositionModeDualVariants(t *testing.T) {
	for _, tc := range []struct {
		rows string
		want string
	}{
		{`[{"contract":"BTC_USDT","size":"1","mode":"dual"}]`, "hedge"},
		{`[{"contract":"BTC_USDT","size":"1","mode":"dual_long"}]`, "hedge"},
		{`[{"contract":"BTC_USDT","size":"1","mode":"dual_short"}]`, "hedge"},
		{`[{"contract":"BTC_USDT","size":"1","mode":"single"}]`, "net"},
	} {
		routes := map[string]func(*http.Request) (int, string){
			"GET /api/v4/futures/usdt/positions": func(*http.Request) (int, string) {
				return 200, tc.rows
			},
		}
		c := newRoutedClient(t, Config{Exchange: Gate, Market: Perpetual, APIKey: "k", Secret: "s"}, routes)
		got, e := c.gatePositionMode(context.Background())
		if e != nil || got != tc.want {
			t.Errorf("rows %s: mode = %q, %v; want %q", tc.rows, got, e, tc.want)
		}
	}
}
