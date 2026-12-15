package trading

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestKrakenFuturesSignaturePreimage(t *testing.T) {
	const secretRaw = "kraken-futures-test-secret-0123456789"
	secret := base64.StdEncoding.EncodeToString([]byte(secretRaw))
	const endpoint = "v3/sendorder"

	var capturedAuth, capturedAPIKey, capturedBody string
	routes := map[string]func(*http.Request) (int, string){
		"POST /derivatives/api/v3/sendorder": func(r *http.Request) (int, string) {
			capturedAuth = r.Header.Get("Authent")
			capturedAPIKey = r.Header.Get("APIKey")
			b, _ := io.ReadAll(r.Body)
			capturedBody = string(b)
			return 200, `{"result":"success","sendStatus":{"order_id":"oid-1","status":"placed","orderEvents":[{"order":{"orderId":"oid-1","cliOrdId":"ob1","type":"lmt","symbol":"PF_XBTUSD","side":"buy","quantity":"1","filled":"0","limitPrice":"60000","reduceOnly":false}}]}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: KrakenFutures, Market: Perpetual, APIKey: "api-key", Secret: secret}, routes)
	_, e := c.Place(context.Background(), OrderRequest{Symbol: "PF_XBTUSD", Side: "buy", Type: "limit", Amount: "1", Price: "60000", ClientID: "ob1"})
	if e != nil {
		t.Fatalf("place: %v", e)
	}
	if capturedAPIKey != "api-key" {
		t.Errorf("APIKey = %q", capturedAPIKey)
	}
	// Recompute the expected signature from the exact body the adapter sent,
	// using an algorithm independent of the adapter code.
	expected := krakenFuturesSignatureVector(secret, endpoint, capturedBody)
	if capturedAuth != expected {
		t.Errorf("Authent = %q, want %q (body %q)", capturedAuth, expected, capturedBody)
	}
	if !strings.Contains(capturedBody, "symbol=PF_XBTUSD") || !strings.Contains(capturedBody, "orderType=lmt") {
		t.Errorf("body = %q", capturedBody)
	}
}

func TestKrakenFuturesFullFlow(t *testing.T) {
	const secret = "dGVzdC1zZWNyZXQ=" // base64("test-secret")
	routes := map[string]func(*http.Request) (int, string){
		"GET /derivatives/api/v3/accounts": func(r *http.Request) (int, string) {
			return 200, `{"result":"success","accounts":{"cash":{"type":"cashAccount","balances":{"usd":"0","usdt":"0"}},"flex":{"type":"multiCollateralMarginAccount","availableMargin":"40.8786","currencies":{"USD":{"available":"20","quantity":"20","value":"20"},"USDT":{"available":"20","quantity":"20","value":"19.98"},"USDC":{"available":"1","quantity":"1"}}},"pf_xbtusd":{"type":"marginAccount","currency":"xbt","auxiliary":{"af":"0.5"},"balances":{"xbt":"0.5"}}}}`
		},
		"GET /derivatives/api/v3/openpositions": func(r *http.Request) (int, string) {
			return 200, `{"result":"success","openPositions":[{"symbol":"PF_XBTUSD","side":"long","size":"1","price":"60000","markPrice":"61000","unrealizedPnl":"1000","leverage":"5"}]}`
		},
		"GET /derivatives/api/v3/openorders": func(r *http.Request) (int, string) {
			// Kraken Futures rejects a symbol query param on this account-wide
			// endpoint with authenticationError; filtering is client-side.
			if r.URL.Query().Has("symbol") {
				t.Error("openorders must not send a symbol query parameter")
			}
			return 200, `{"result":"success","openOrders":[{"order_id":"o1","cliOrdId":"ob1","symbol":"PF_XBTUSD","direction":"Buy","quantity":"1","filled":"0","limitPrice":"60000","orderType":"lmt","status":"placed","timestamp":"1700000000000","reduceOnly":false}]}`
		},
		"GET /api/history/v3/orders": func(r *http.Request) (int, string) {
			if r.URL.Query().Get("sort") != "desc" || r.URL.Query().Get("count") == "" {
				t.Error("history request missing sort/count")
			}
			if r.Header.Get("Authent") == "" {
				t.Error("history request missing signature")
			}
			return 200, `{"elements":[{"uid":"ev1","timestamp":1700000000000,"event":{"OrderPlaced":{"order":{"uid":"o1","clientId":"ob1","tradeable":"PF_XBTUSD","direction":"Buy","quantity":"1","filled":"1","limitPrice":"60000","orderType":"lmt","reduceOnly":false,"timestamp":"1700000000000"}}}}]}`
		},
		"GET /derivatives/api/v3/leveragepreferences": func(r *http.Request) (int, string) {
			return 200, `{"result":"success","leveragePreferences":[{"symbol":"PF_XBTUSD","leverage":5}]}`
		},
		"POST /derivatives/api/v3/sendorder": func(r *http.Request) (int, string) {
			b, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(b), "orderType=mkt") && !strings.Contains(string(b), "orderType=stp") {
				t.Errorf("sendorder body missing order type: %q", string(b))
			}
			return 200, `{"result":"success","sendStatus":{"order_id":"oid-2","status":"placed","orderEvents":[{"order":{"orderId":"oid-2","type":"mkt","symbol":"PF_XBTUSD","side":"buy","quantity":"1","filled":"0"}}]}}`
		},
		"POST /derivatives/api/v3/cancelorder": func(r *http.Request) (int, string) {
			return 200, `{"result":"success","cancelStatus":{"order_id":"o1","status":"cancelled"}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: KrakenFutures, Market: Perpetual, APIKey: "api-key", Secret: secret}, routes)

	bs, e := c.Balances(context.Background())
	if e != nil || len(bs) == 0 {
		t.Fatalf("balances: %v %+v", e, bs)
	}
	foundUSD, foundUSDT, foundXBT := false, false, false
	for _, b := range bs {
		switch b.Asset {
		case "USD":
			foundUSD = b.Free == "20" && b.Total == "20"
		case "USDT":
			foundUSDT = b.Free == "20" && b.Total == "20"
		case "XBT":
			foundXBT = b.Free == "0.5"
		}
	}
	if !foundUSD || !foundUSDT || !foundXBT {
		t.Errorf("flex/margin balances missing: %+v", bs)
	}

	ps, e := c.Positions(context.Background(), "PF_XBTUSD")
	if e != nil || len(ps) != 1 || ps[0].Side != "long" || ps[0].Amount != "1" {
		t.Fatalf("positions: %v %+v", e, ps)
	}

	os, e := c.Orders(context.Background(), "PF_XBTUSD", false)
	if e != nil || len(os) != 1 || os[0].ID != "o1" {
		t.Fatalf("orders: %v %+v", e, os)
	}
	hs, e := c.Orders(context.Background(), "PF_XBTUSD", true)
	if e != nil || len(hs) != 1 || hs[0].Filled != "1" {
		t.Fatalf("history: %v %+v", e, hs)
	}

	o, e := c.Place(context.Background(), OrderRequest{Symbol: "PF_XBTUSD", Side: "buy", Type: "market", Amount: "1", ClientID: "ob2"})
	if e != nil || o.ID != "oid-2" {
		t.Fatalf("place: %v %+v", e, o)
	}
	if e = c.Cancel(context.Background(), o); e != nil {
		t.Fatalf("cancel: %v", e)
	}

	lv, e := c.AccountLeverages(context.Background(), "PF_XBTUSD")
	if e != nil || len(lv) != 1 || lv[0].Value != 5 {
		t.Fatalf("leverage: %v %+v", e, lv)
	}

	// Protect needs a mark price on the position; the mock position has one.
	prot, e := c.Protect(context.Background(), ps[0], "55000", "")
	if e != nil || len(prot) != 1 || !prot[0].Algo {
		t.Fatalf("protect: %v %+v", e, prot)
	}
}

func TestKrakenFuturesErrorClassification(t *testing.T) {
	routes := map[string]func(*http.Request) (int, string){
		"POST /derivatives/api/v3/sendorder": func(r *http.Request) (int, string) {
			return 200, `{"result":"error","error":"insufficient funds"}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: KrakenFutures, Market: Perpetual, APIKey: "k", Secret: "dGVzdA=="}, routes)
	_, e := c.Place(context.Background(), OrderRequest{Symbol: "PF_XBTUSD", Side: "buy", Type: "market", Amount: "1", ClientID: "ob1"})
	var apiErr *APIError
	if !errors.As(e, &apiErr) {
		t.Fatalf("definitive rejection should be APIError, got %T: %v", e, e)
	}
	if apiErr.Code != "error" {
		t.Errorf("code = %q", apiErr.Code)
	}
}

func TestDerivativesMarketSupportAndValidation(t *testing.T) {
	// Coinbase Int and Kraken Futures are perpetual-only.
	for _, ex := range []Exchange{CoinbaseInt, KrakenFutures} {
		mk := SupportedMarkets(ex)
		if len(mk) != 1 || mk[0] != Perpetual {
			t.Errorf("%s markets = %v", ex, mk)
		}
		spot := Config{Exchange: ex, Market: Spot, APIKey: "k", Secret: "s"}
		if e := spot.Validate(); e == nil {
			t.Errorf("%s spot should be rejected", ex)
		}
	}
	// Kraken Futures needs a base64 secret.
	if e := (Config{Exchange: KrakenFutures, Market: Perpetual, APIKey: "k", Secret: "not-base64!!!"}).Validate(); e == nil {
		t.Error("Kraken Futures invalid base64 secret should be rejected")
	}
	// Symbol validation.
	c1, _ := NewClient(Config{Exchange: CoinbaseInt, Market: Perpetual, APIKey: "k", Secret: testPEMKey}, nil)
	if e := c1.validateSymbol("BTC-PERPETUAL"); e != nil {
		t.Errorf("CoinbaseInt symbol: %v", e)
	}
	if e := c1.validateSymbol("BTC-USD-PERP"); e != nil {
		t.Errorf("CoinbaseInt legacy symbol: %v", e)
	}
	if e := c1.validateSymbol("BTC_USDC-PERPETUAL"); e != nil {
		t.Errorf("CoinbaseInt USDC symbol: %v", e)
	}
	if e := c1.validateSymbol("BTCUSDT"); e == nil {
		t.Error("CoinbaseInt should reject BTCUSDT")
	}
	c2, _ := NewClient(Config{Exchange: KrakenFutures, Market: Perpetual, APIKey: "k", Secret: "dGVzdA=="}, nil)
	if e := c2.validateSymbol("PF_XBTUSD"); e != nil {
		t.Errorf("KrakenFutures symbol: %v", e)
	}
	if e := c2.validateSymbol("XBTUSD"); e == nil {
		t.Error("KrakenFutures should reject XBTUSD without prefix")
	}
	// BaseSymbol normalization for lot specs.
	if b := BaseSymbol("BTC-USD-PERP"); b != "BTC" {
		t.Errorf("BaseSymbol CoinbaseInt legacy = %q", b)
	}
	if b := BaseSymbol("BTC-PERPETUAL"); b != "BTC" {
		t.Errorf("BaseSymbol CoinbaseInt = %q", b)
	}
	if b := BaseSymbol("BTC_USDC-PERPETUAL"); b != "BTC" {
		t.Errorf("BaseSymbol CoinbaseInt USDC = %q", b)
	}
	if b := BaseSymbol("BTC-USDC"); b != "BTC" {
		t.Errorf("BaseSymbol Coinbase spot USDC = %q", b)
	}
	if b := BaseSymbol("PF_XBTUSD"); b != "XBT" {
		t.Errorf("BaseSymbol KrakenFutures = %q", b)
	}
	if _, ok := OrderSpec(CoinbaseInt, "BTC-USD-PERP"); !ok {
		t.Error("CoinbaseInt legacy BTC spec missing")
	}
	if _, ok := OrderSpec(CoinbaseInt, "BTC-PERPETUAL"); !ok {
		t.Error("CoinbaseInt BTC spec missing")
	}
	if _, ok := OrderSpec(CoinbaseInt, "BTC_USDC-PERPETUAL"); !ok {
		t.Error("CoinbaseInt USDC BTC spec missing")
	}
	if sp, ok := OrderSpec(KrakenFutures, "PF_XBTUSD"); !ok {
		t.Error("KrakenFutures XBT spec missing")
	} else if sp.Contracts || sp.Step != 0.0001 || sp.MinQty != 0.0001 {
		t.Errorf("KrakenFutures XBT spec = %+v, want base-unit 0.0001", sp)
	}
}

func TestKrakenFuturesOpenOrderUsesUnfilledSize(t *testing.T) {
	o := krakenFuturesOrder(map[string]any{
		"order_id":     "a36f7147",
		"cliOrdId":     "ob27e95086f2b74fa691a30c31",
		"symbol":       "PF_XBTUSD",
		"direction":    "buy",
		"orderType":    "lmt",
		"unfilledSize": json.Number("0.0001"),
		"filledSize":   json.Number("0"),
		"limitPrice":   json.Number("36888"),
		"status":       "untouched",
	})
	if o.Amount != "0.0001" || o.Filled != "0" || o.Price != "36888" || o.Status != "untouched" {
		t.Fatalf("open order = %+v", o)
	}
}
