package trading

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

const hlSpotMetaFixture = `{"tokens":[{"name":"USDC","index":0,"szDecimals":8},{"name":"PURR","index":1,"szDecimals":0}],"universe":[{"name":"PURR/USDC","index":0,"tokens":[1,0],"isCanonical":true}]}`

func hlSpotClient(t *testing.T, exchange func(*http.Request) (int, string)) (*Client, *map[string]any) {
	t.Helper()
	last := &map[string]any{}
	routes := map[string]func(*http.Request) (int, string){
		"POST /info type=spotMeta": func(*http.Request) (int, string) { return 200, hlSpotMetaFixture },
		"POST /info type=userRole": func(*http.Request) (int, string) {
			return 200, `{"role":"user"}`
		},
		"POST /info type=spotClearinghouseState": func(*http.Request) (int, string) {
			return 200, `{"balances":[{"coin":"USDC","token":0,"total":"6.94","hold":"0"},{"coin":"PURR","token":1,"total":"20","hold":"2"}],"tokenToAvailableAfterMaintenance":[[0,"6.94"],[1,"18"]]}`
		},
		"POST /info type=frontendOpenOrders": func(*http.Request) (int, string) {
			return 200, `[{"oid":1,"coin":"PURR/USDC","side":"B","sz":"10","origSz":"10","limitPx":"0.0546","timestamp":1700000000000}]`
		},
		"POST /info type=userFills": func(*http.Request) (int, string) {
			return 200, `[{"oid":2,"coin":"PURR/USDC","side":"B","sz":"10","px":"0.0546","time":1700000001000}]`
		},
		"POST /info type=l2Book": func(*http.Request) (int, string) {
			return 200, `{"levels":[[],[{"px":"0.0546"}]]}`
		},
		"POST /exchange": func(r *http.Request) (int, string) {
			b, _ := io.ReadAll(r.Body)
			dec := json.NewDecoder(bytes.NewReader(b))
			dec.UseNumber()
			_ = dec.Decode(last)
			if exchange != nil {
				return exchange(r)
			}
			return 200, `{"status":"ok","response":{"type":"order","data":{"statuses":[{"resting":{"oid":9,"status":"new"}}]}}}`
		},
	}
	c, e := NewClient(Config{Exchange: Hyperliquid, Market: Spot,
		APIKey: "0x0000000000000000000000000000000000000001",
		Secret: strings.Repeat("a", 64)}, &http.Client{Transport: bodyAwareRoundTripper{routes: routes}})
	if e != nil {
		t.Fatal(e)
	}
	return c, last
}

func TestHyperliquidSpotFullFlow(t *testing.T) {
	c, last := hlSpotClient(t, nil)
	if e := c.validateSymbol("PURRUSDC"); e != nil {
		t.Fatalf("spot symbol: %v", e)
	}
	bs, e := c.Balances(context.Background())
	if e != nil || len(bs) != 2 || bs[0].Asset != "USDC" || bs[0].Free != "6.94" {
		t.Fatalf("spot balances: %v %+v", e, bs)
	}
	for _, hist := range []bool{false, true} {
		os, e := c.Orders(context.Background(), "PURRUSDC", hist)
		if e != nil || len(os) != 1 {
			t.Fatalf("orders history=%v: %v %+v", hist, e, os)
		}
		if o := os[0]; o.Symbol != "PURRUSDC" || o.Side != "buy" || o.Amount != "10" {
			t.Fatalf("spot order = %+v", o)
		}
	}
	_, e = c.Place(context.Background(), OrderRequest{Symbol: "PURRUSDC", Side: "buy", Type: "limit",
		Amount: "10", Price: "0.054558", ClientID: "spotlimit1"})
	if e != nil {
		t.Fatalf("spot place: %v", e)
	}
	action := obj((*last)["action"])
	orders := rows(action["orders"])
	if len(orders) != 1 {
		t.Fatalf("wire orders = %+v", action)
	}
	// spot asset = 10000 + spotMeta index; size is base coins at szDecimals=0.
	if asset := firstText(orders[0], "a"); asset != "10000" {
		t.Fatalf("spot asset = %q, want 10000", asset)
	}
	if px := firstText(orders[0], "p"); px != "0.054558" {
		t.Fatalf("spot price = %q, want 0.054558", px)
	}
	if sz := firstText(orders[0], "s"); sz != "10" {
		t.Fatalf("spot size = %q, want 10", sz)
	}

	// Quote-unit spot buys are converted to base coins before lot rounding.
	_, e = c.Place(context.Background(), OrderRequest{Symbol: "PURRUSDC", Side: "buy", Type: "limit",
		Amount: "0.6", Price: "0.05", QuantityUnit: "quote", ClientID: "spotquote1"})
	if e != nil {
		t.Fatalf("spot quote buy: %v", e)
	}
	orders = rows(obj((*last)["action"])["orders"])
	if sz := firstText(orders[0], "s"); sz != "12" {
		t.Fatalf("quote-unit spot size = %q, want 12", sz)
	}

	o := Order{Symbol: "PURRUSDC", ClientID: "spotlimit1"}
	if e := c.Cancel(context.Background(), o); e != nil {
		t.Fatalf("spot cancel: %v", e)
	}
	if typ := str(obj((*last)["action"]), "type"); typ != "cancelByCloid" {
		t.Fatalf("spot cancel action = %q", typ)
	}
	cancels := rows(obj((*last)["action"])["cancels"])
	if len(cancels) != 1 || firstText(cancels[0], "asset") != "10000" {
		t.Fatalf("spot cancel wire = %+v", cancels)
	}
	if _, e := c.Protect(context.Background(), Position{Symbol: "PURRUSDC", Side: "long", Amount: "10"}, "0.04", "stop_loss"); e == nil {
		t.Fatal("spot must not place a position protection order")
	}
}

func TestHyperliquidSpotFreeBalanceExcludesCollateralHold(t *testing.T) {
	routes := map[string]func(*http.Request) (int, string){
		"POST /info type=userRole": func(*http.Request) (int, string) {
			return 200, `{"role":"user"}`
		},
		"POST /info type=spotClearinghouseState": func(*http.Request) (int, string) {
			return 200, `{"balances":[{"coin":"USDC","token":0,"total":"14.377292","hold":"14.377292"}],"tokenToAvailableAfterMaintenance":[[0,"11.375359"]]}`
		},
	}
	c, e := NewClient(Config{Exchange: Hyperliquid, Market: Spot,
		APIKey: "0x0000000000000000000000000000000000000001",
		Secret: strings.Repeat("a", 64)}, &http.Client{Transport: bodyAwareRoundTripper{routes: routes}})
	if e != nil {
		t.Fatal(e)
	}
	bs, e := c.Balances(context.Background())
	if e != nil || len(bs) != 1 {
		t.Fatalf("balances: %v %+v", e, bs)
	}
	if bs[0].Free != "0" {
		t.Fatalf("spot free = %q, want 0 when USDC is held as collateral", bs[0].Free)
	}
}

func TestHyperliquidSpotRejectionIsAnError(t *testing.T) {
	c, _ := hlSpotClient(t, func(*http.Request) (int, string) {
		return 200, `{"status":"ok","response":{"type":"order","data":{"statuses":[{"error":"Insufficient spot balance"}]}}}`
	})
	_, e := c.Place(context.Background(), OrderRequest{Symbol: "PURRUSDC", Side: "buy", Type: "limit",
		Amount: "10", Price: "0.05", ClientID: "spotreject1"})
	if e == nil || !strings.Contains(e.Error(), "Insufficient spot balance") {
		t.Fatalf("rejected spot order reported as success: %v", e)
	}
}

func TestHyperliquidSpotWireRounding(t *testing.T) {
	if got, e := hlSpotWirePrice("0.054558", 0); e != nil || got != "0.054558" {
		t.Fatalf("spot price = %q, %v", got, e)
	}
	// 9 decimals would exceed spot's 8 - szDecimals limit.
	if got, e := hlSpotWirePrice("0.00004659", 1); e != nil || strings.Count(strings.TrimPrefix(got, "0."), "")-1 > 7 {
		t.Fatalf("spot price decimals = %q, %v", got, e)
	}
	if got, e := hlSpotWireSize("10.4", 0); e != nil || got != "10" {
		t.Fatalf("spot size = %q, %v", got, e)
	}
}
