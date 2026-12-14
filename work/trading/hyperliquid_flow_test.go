package trading

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestHyperliquidFullFlow(t *testing.T) {
	// A deterministic test key (never used on a live venue).
	secret := "012345678901234567890123456789012345678901234567890123456789abcd"
	addr := "0x0000000000000000000000000000000000000001"
	var marketPrices []string
	routes := map[string]func(*http.Request) (int, string){
		"POST /info type=clearinghouseState": func(r *http.Request) (int, string) {
			return 200, `{"marginSummary":{"accountValue":"120"},"withdrawable":"100","assetPositions":[{"position":{"coin":"BTC","szi":"0.01","entryPx":"59000","markPx":"60000","unrealizedPnl":"10","leverage":{"value":"5","type":"cross"}}}]}`
		},
		"POST /info type=meta": func(r *http.Request) (int, string) {
			return 200, `{"universe":[{"name":"BTC","szDecimals":5,"maxLeverage":50}]}`
		},
		"POST /info type=allMids": func(r *http.Request) (int, string) {
			return 200, `{"BTC":"60000"}`
		},
		"POST /info type=l2Book": func(r *http.Request) (int, string) {
			return 200, `{"coin":"BTC","levels":[[{"px":"59900","sz":"2"}],[{"px":"60100","sz":"2"}]],"time":"1700000000000"}`
		},
		"POST /info type=frontendOpenOrders": func(r *http.Request) (int, string) {
			return 200, `[{"oid":7,"cloid":"0x00000000000000000000000000000001","coin":"BTC","side":"B","orderType":"limit","sz":"0.01","limitPx":"59000","timestamp":1700000000000}]`
		},
		"POST /info type=userFills": func(r *http.Request) (int, string) {
			return 200, `[{"oid":7,"coin":"BTC","side":"B","sz":"0.01","px":"60000","timestamp":1700000000000}]`
		},
		"POST /exchange": func(r *http.Request) (int, string) {
			// Verify the signature's V is a valid Ethereum recovery id and
			// capture the wire price of IOC market orders.
			var env struct {
				Signature struct {
					V int `json:"v"`
				} `json:"signature"`
				Action struct {
					Type   string `json:"type"`
					Orders []struct {
						Price string `json:"p"`
					} `json:"orders"`
					Cancels []map[string]any `json:"cancels"`
					ByCloid any              `json:"byCloid"`
				} `json:"action"`
			}
			b, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(b, &env)
			if env.Signature.V != 27 && env.Signature.V != 28 {
				t.Errorf("invalid signature V=%d", env.Signature.V)
			}
			if len(env.Action.Orders) == 1 {
				marketPrices = append(marketPrices, env.Action.Orders[0].Price)
			}
			// Real Hyperliquid rejects a separate `byCloid` key; by-cloid
			// cancels must be carried in the `cancels` array.
			if env.Action.Type == "cancelByCloid" {
				if env.Action.ByCloid != nil {
					t.Error("cancelByCloid must not send a byCloid field")
				}
				if len(env.Action.Cancels) == 0 {
					t.Error("cancelByCloid must send the cancels array")
				}
			}
			return 200, `{"status":"ok","response":{"type":"default","data":{"statuses":[{"resting":{"oid":9,"status":"new"}}]}}}`
		},
	}
	c, e := NewClient(Config{Exchange: Hyperliquid, Market: Perpetual, APIKey: addr, Secret: secret}, &http.Client{Transport: bodyAwareRoundTripper{routes: routes}})
	if e != nil {
		t.Fatal(e)
	}
	bs, e := c.Balances(context.Background())
	if e != nil || len(bs) != 1 || bs[0].Free != "100" {
		t.Fatalf("balances: %v %+v", e, bs)
	}
	ps, e := c.Positions(context.Background(), "BTCUSDT")
	if e != nil || len(ps) != 1 || ps[0].MarkPrice != "60000" {
		t.Fatalf("positions: %v %+v", e, ps)
	}
	os, e := c.Orders(context.Background(), "BTCUSDT", false)
	if e != nil || len(os) != 1 || os[0].ID != "7" {
		t.Fatalf("open orders: %v %+v", e, os)
	}
	hs, e := c.Orders(context.Background(), "BTCUSDT", true)
	if e != nil || len(hs) != 1 || hs[0].Status != "filled" {
		t.Fatalf("order history: %v %+v", e, hs)
	}
	// Market entry uses an IOC limit priced off the mid; must not be rejected.
	o, e := c.Place(context.Background(), OrderRequest{Symbol: "BTCUSDT", Side: "buy", Type: "market", Amount: "0.01", ClientID: "ob2"})
	if e != nil || o.ClientID != "ob2" {
		t.Fatalf("place market: %v %+v", e, o)
	}
	// Close (reduceOnly market) and protection are the paths that failed with V=27.
	if _, e = c.Place(context.Background(), OrderRequest{Symbol: "BTCUSDT", Side: "sell", Type: "market", Amount: "0.01", ReduceOnly: true, ClientID: "ob3"}); e != nil {
		t.Fatalf("close: %v", e)
	}
	if len(marketPrices) != 2 || marketPrices[0] != "60160" || marketPrices[1] != "59840" {
		t.Fatalf("market prices from l2Book = %v, want [60160 59840]", marketPrices)
	}
	if _, e = c.Protect(context.Background(), ps[0], "55000", "65000"); e != nil {
		t.Fatalf("protect: %v", e)
	}
	if e = c.Cancel(context.Background(), o); e != nil {
		t.Fatalf("cancel: %v", e)
	}
	if _, e = c.AccountLeverages(context.Background(), "BTCUSDT"); e != nil {
		t.Fatalf("leverages: %v", e)
	}
}

func TestValidateNewExchanges(t *testing.T) {
	for _, ex := range []Exchange{Bybit, Gate} {
		c := Config{Exchange: ex, Market: Perpetual, APIKey: "k", Secret: "s"}
		if e := c.Validate(); e != nil {
			t.Fatalf("%s: %v", ex, e)
		}
	}
	c := Config{Exchange: Hyperliquid, Market: Perpetual, APIKey: "0x0000000000000000000000000000000000000001", Secret: strings.Repeat("a", 64)}
	if e := c.Validate(); e != nil {
		t.Fatalf("hyperliquid: %v", e)
	}
}
