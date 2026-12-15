package trading

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// Hyperliquid wraps a rejected order in an HTTP-200 envelope whose top-level
// "status" is "ok"; the real failure is under response.data.statuses[].error.
// The adapter must turn that into an APIError, never a successful order.
func TestHLOrderStatusParsesRejections(t *testing.T) {
	cases := []struct {
		name    string
		body    string
		wantErr bool
	}{
		{"resting order", `{"status":"ok","response":{"type":"order","data":{"statuses":[{"resting":{"oid":9,"status":"new"}}]}}}`, false},
		{"filled order", `{"status":"ok","response":{"type":"order","data":{"statuses":[{"filled":{"oid":9,"totalSz":"0.01"}}]}}}`, false},
		{"rejected order", `{"status":"ok","response":{"type":"order","data":{"statuses":[{"error":"Order price cannot be more than 95% away from the reference price"}]}}}`, true},
		{"insufficient margin", `{"status":"ok","response":{"type":"order","data":{"statuses":[{"error":"Insufficient margin"}]}}}`, true},
		{"cancel success string", `{"status":"ok","response":{"type":"cancel","data":{"statuses":["success"]}}}`, false},
		{"cancel waiting string", `{"status":"ok","response":{"type":"cancel","data":{"statuses":["waiting"]}}}`, false},
		{"armed trigger order", `{"status":"ok","response":{"type":"order","data":{"statuses":["waitingForTrigger"]}}}`, false},
		{"cancel error string", `{"status":"ok","response":{"type":"cancel","data":{"statuses":["Order not found"]}}}`, true},
		{"no statuses wrapper", `{"status":"ok","response":{"type":"default"}}`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var env map[string]any
			dec := jsonDecoder(tc.body)
			if e := dec.Decode(&env); e != nil {
				t.Fatal(e)
			}
			err := hlOrderStatus(env)
			if tc.wantErr && err == nil {
				t.Fatalf("expected rejection error, got nil")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("expected no error, got %v", err)
			}
		})
	}
}

func TestHLPlaceRejectedOrderReturnsError(t *testing.T) {
	secret := "012345678901234567890123456789012345678901234567890123456789abcd"
	addr := "0x0000000000000000000000000000000000000001"
	routes := map[string]func(*http.Request) (int, string){
		"POST /info type=meta": func(r *http.Request) (int, string) {
			return 200, `{"universe":[{"name":"BTC","szDecimals":5,"maxLeverage":50}]}`
		},
		"POST /exchange": func(r *http.Request) (int, string) {
			return 200, `{"status":"ok","response":{"type":"order","data":{"statuses":[{"error":"Insufficient margin"}]}}}`
		},
	}
	c, e := NewClient(Config{Exchange: Hyperliquid, Market: Perpetual, APIKey: addr, Secret: secret}, &http.Client{Transport: bodyAwareRoundTripper{routes: routes}})
	if e != nil {
		t.Fatal(e)
	}
	_, e = c.Place(context.Background(), OrderRequest{Symbol: "BTCUSDT", Side: "buy", Type: "limit", Amount: "0.001", Price: "23000", ClientID: "rejecttest123"})
	if e == nil {
		t.Fatal("a rejected order must not be reported as placed")
	}
	if _, ok := e.(*APIError); !ok {
		t.Fatalf("expected *APIError, got %T: %v", e, e)
	}
	if !strings.Contains(e.Error(), "Insufficient margin") {
		t.Fatalf("error must carry venue reason, got %v", e)
	}
}

// An API wallet signs actions but the venue keeps the account under its
// master address. A unified account keeps its spendable USDC in the spot
// state, with clearinghouseState's withdrawable at 0.
func TestHLAccountResolutionAndUnifiedBalance(t *testing.T) {
	const agent = "0x0000000000000000000000000000000000000001"
	const master = "0x0000000000000000000000000000000000000002"
	var asked []string
	routes := map[string]func(*http.Request) (int, string){
		"POST /info type=userRole": func(r *http.Request) (int, string) {
			asked = append(asked, "userRole")
			return 200, `{"role":"agent","data":{"user":"` + master + `"}}`
		},
		"POST /info type=userAbstraction": func(r *http.Request) (int, string) {
			asked = append(asked, "userAbstraction")
			return 200, `"unifiedAccount"`
		},
		"POST /info type=spotClearinghouseState": func(r *http.Request) (int, string) {
			asked = append(asked, "spotClearinghouseState")
			b, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(b), master) || strings.Contains(string(b), agent+`"}`) {
				t.Errorf("spot state queried for the wrong user: %s", b)
			}
			return 200, `{"balances":[{"coin":"USDC","token":0,"total":"11.74","hold":"2.78"}],"tokenToAvailableAfterMaintenance":[[0,"11.394094"]]}`
		},
		"POST /info type=userFills": func(r *http.Request) (int, string) {
			b, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(b), master) {
				t.Errorf("fills queried for the wrong user: %s", b)
			}
			return 200, `[{"oid":7,"coin":"BTC","side":"A","sz":"0.0003","px":"46383","time":1796976691280}]`
		},
		"POST /info type=clearinghouseState": func(r *http.Request) (int, string) {
			return 200, `{"marginSummary":{"accountValue":"2.77"},"withdrawable":"0","assetPositions":[{"position":{"coin":"BTC","szi":"0.0003","entryPx":"46383.5","leverage":{"type":"cross","value":"20"}}}]}`
		},
		"POST /info type=allMids": func(r *http.Request) (int, string) {
			return 200, `{"BTC":"46390"}`
		},
	}
	c, e := NewClient(Config{Exchange: Hyperliquid, Market: Perpetual, APIKey: agent, Secret: "012345678901234567890123456789012345678901234567890123456789abcd"}, &http.Client{Transport: bodyAwareRoundTripper{routes: routes}})
	if e != nil {
		t.Fatal(e)
	}
	bs, e := c.Balances(context.Background())
	if e != nil || len(bs) != 1 || bs[0].Asset != "USDC" || bs[0].Free != "11.394094" || bs[0].Locked != "2.78" || bs[0].Total != "11.74" {
		t.Fatalf("unified balance: %v %+v", e, bs)
	}
	if c.hlAccount != master {
		t.Fatalf("account = %s, want master %s", c.hlAccount, master)
	}
	hs, e := c.Orders(context.Background(), "BTCUSDT", true)
	if e != nil || len(hs) != 1 || hs[0].Side != "sell" || hs[0].Time != "1796976691280" || hs[0].Status != "filled" {
		t.Fatalf("fills: %v %+v", e, hs)
	}
	ps, e := c.Positions(context.Background(), "BTCUSDT")
	if e != nil || len(ps) != 1 || ps[0].MarkPrice != "46390" {
		t.Fatalf("positions: %v %+v", e, ps)
	}
	if len(asked) < 3 || asked[0] != "userRole" {
		t.Fatalf("queries = %v", asked)
	}
}

// Hyperliquid's BTC tick on the live venue is 1. A market order's aggressive
// buffer must be rounded onto it, or the venue rejects it as an invalid price
// even though the account has funds.
func TestHLWirePriceTick(t *testing.T) {
	cases := map[string]string{
		"46246.462": "46246",
		"59840.1":   "59840",
		"1430.37":   "1430.4",
		"56.7082":   "56.708",
		"0.0467234": "0.046723",
	}
	for in, want := range cases {
		// szDecimals=0 allows 6 decimals, more than these need: only the
		// 5-figure rule applies.
		got, e := hlWirePrice(in, 0)
		if e != nil || got != want {
			t.Errorf("hlWirePrice(%s, 0) = %s, %v; want %s", in, got, e, want)
		}
	}
	if _, e := hlWirePrice("0", 0); e == nil {
		t.Error("zero price accepted")
	}
}

// A low-priced coin with szDecimals=1 must not wire more than 6-1=5 decimals;
// six-decimal prices are rejected by the venue. Rounding onto the 5-decimal
// tick keeps the price valid.
func TestHLWirePriceRespectsSzDecimals(t *testing.T) {
	cases := map[string]string{
		"0.012345":  "0.01235",
		"0.099999":  "0.1",
		"0.0123456": "0.01235",
	}
	for in, want := range cases {
		got, e := hlWirePrice(in, 1)
		if e != nil || got != want {
			t.Errorf("hlWirePrice(%s, 1) = %s, %v; want %s", in, got, e, want)
		}
	}
	// szDecimals=0 still caps a perp price at 6 decimals.
	if got, e := hlWirePrice("0.00123456", 0); e != nil || got != "0.001235" {
		t.Errorf("hlWirePrice(0.00123456, 0) = %s, %v; want 0.001235", got, e)
	}
}

// A perp size is cut to the coin's szDecimals: the venue rejects BTC sizes
// with more than 5 decimals, and cutting down keeps within the amount asked.
func TestHLPerpSizeFollowsSzDecimals(t *testing.T) {
	secret := "012345678901234567890123456789012345678901234567890123456789abcd"
	var wireSize string
	routes := map[string]func(*http.Request) (int, string){
		"POST /info type=meta": func(*http.Request) (int, string) {
			return 200, `{"universe":[{"name":"BTC","szDecimals":5,"maxLeverage":50}]}`
		},
		"POST /info type=userRole": func(*http.Request) (int, string) {
			return 200, `{"role":"agent","user":"0x0000000000000000000000000000000000000001"}`
		},
		"POST /exchange": func(r *http.Request) (int, string) {
			b, _ := io.ReadAll(r.Body)
			var env struct {
				Action struct {
					Orders []struct {
						Size string `json:"s"`
					} `json:"orders"`
				} `json:"action"`
			}
			if e := json.Unmarshal(b, &env); e == nil && len(env.Action.Orders) == 1 {
				wireSize = env.Action.Orders[0].Size
			}
			return 200, `{"status":"ok","response":{"data":{"statuses":[{"resting":{"oid":9,"status":"new"}}]}}}`
		},
	}
	c, e := NewClient(Config{Exchange: Hyperliquid, Market: Perpetual, APIKey: "0x0000000000000000000000000000000000000001", Secret: secret}, &http.Client{Transport: bodyAwareRoundTripper{routes: routes}})
	if e != nil {
		t.Fatal(e)
	}
	if _, e := c.Place(context.Background(), OrderRequest{Symbol: "BTCUSDT", Side: "buy", Type: "limit", Amount: "0.0012399", Price: "60000", ClientID: "c1"}); e != nil {
		t.Fatalf("place: %v", e)
	}
	if wireSize != "0.00123" {
		t.Fatalf("wire size = %q, want 0.00123", wireSize)
	}
}

// hlWireFloat must not strip the trailing zeros of an integer: doing so wires
// "100" as "1" and silently fills a hundredth of the requested size. This
// affects market amounts and every close/protect size derived from szi.
func TestHLWireFloatKeepsIntegers(t *testing.T) {
	cases := map[string]string{
		"100":     "100",
		"10":      "10",
		"1000":    "1000",
		"0.0015":  "0.0015",
		"1.500":   "1.5",
		"250.000": "250",
		"0":       "0",
	}
	for in, want := range cases {
		got, e := hlWireFloat(in)
		if e != nil || got != want {
			t.Errorf("hlWireFloat(%s) = %s, %v; want %s", in, got, e, want)
		}
	}
}

// jsonDecoder keeps UseNumber so integers survive as json.Number, matching
// hlExchange's decoding path.
func jsonDecoder(body string) *json.Decoder {
	d := json.NewDecoder(io.NopCloser(strings.NewReader(body)))
	d.UseNumber()
	return d
}

// A trigger order still needs a valid wire limit price. Sending "0" gets
// rejected by the venue with "Order has invalid price" even though the trigger
// price itself is valid.
func TestHLProtectWireLimitPrice(t *testing.T) {
	secret := "012345678901234567890123456789012345678901234567890123456789abcd"
	var wirePrice string
	routes := map[string]func(*http.Request) (int, string){
		"POST /info type=meta": func(*http.Request) (int, string) {
			return 200, `{"universe":[{"name":"BTC","szDecimals":5,"maxLeverage":50}]}`
		},
		"POST /info type=userRole": func(*http.Request) (int, string) {
			return 200, `{"role":"agent","user":"0x0000000000000000000000000000000000000001"}`
		},
		"POST /info type=clearinghouseState": func(*http.Request) (int, string) {
			return 200, `{"marginSummary":{"accountValue":"120"},"withdrawable":"100","assetPositions":[{"position":{"coin":"BTC","szi":"0.0001","entryPx":"59000","markPx":"60000","unrealizedPnl":"1","leverage":{"value":"5","type":"cross"}}}]}`
		},
		"POST /info type=allMids": func(*http.Request) (int, string) {
			return 200, `{"BTC":"60000"}`
		},
		"POST /exchange": func(r *http.Request) (int, string) {
			b, _ := io.ReadAll(r.Body)
			var env struct {
				Action struct {
					Orders []struct {
						Price string `json:"p"`
					} `json:"orders"`
				} `json:"action"`
			}
			if e := json.Unmarshal(b, &env); e == nil && len(env.Action.Orders) == 1 {
				wirePrice = env.Action.Orders[0].Price
			}
			return 200, `{"status":"ok","response":{"data":{"statuses":[{"resting":{"oid":9,"status":"new"}}]}}}`
		},
	}
	c, e := NewClient(Config{Exchange: Hyperliquid, Market: Perpetual, APIKey: "0x0000000000000000000000000000000000000001", Secret: secret}, &http.Client{Transport: bodyAwareRoundTripper{routes: routes}})
	if e != nil {
		t.Fatal(e)
	}
	p := Position{Symbol: "BTCUSDT", Side: "long", Amount: "0.0001", MarkPrice: "60000", MarginMode: "cross", PositionSide: "net"}
	if _, e := c.ProtectWithClientIDs(context.Background(), p, "23200", "", "sl1", ""); e != nil {
		t.Fatalf("protect: %v", e)
	}
	if wirePrice != "23200" {
		t.Fatalf("trigger wire price = %q, want the rounded trigger price", wirePrice)
	}
}

// Live openOrders rows have no orderType/status/filledSz. They must still
// render as a limit order with an open status and a derived filled amount.
func TestHLOpenOrderFields(t *testing.T) {
	cases := []struct {
		name       string
		row        map[string]any
		wantType   string
		wantStatus string
		wantFilled string
		wantAmount string
	}{
		{
			name:     "untouched",
			row:      map[string]any{"coin": "BTC", "side": "B", "limitPx": "46000.0", "sz": "0.0003", "origSz": "0.0003", "oid": json.Number("632362782158"), "cloid": "0x2eea", "timestamp": json.Number("1796991101358")},
			wantType: "limit", wantStatus: "open", wantFilled: "0", wantAmount: "0.0003",
		},
		{
			name:     "partially filled",
			row:      map[string]any{"coin": "BTC", "side": "B", "limitPx": "36888.0", "sz": "0.0004", "origSz": "0.001", "oid": json.Number("632347099630")},
			wantType: "limit", wantStatus: "open", wantFilled: "0.0006", wantAmount: "0.0004",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			o := hlOrderFromInfo(tc.row, false)
			if o.Type != tc.wantType || o.Status != tc.wantStatus || o.Filled != tc.wantFilled || o.Amount != tc.wantAmount {
				t.Fatalf("open order = %+v", o)
			}
			if o.Side != "buy" || o.Price != tc.row["limitPx"] {
				t.Fatalf("side/price = %q/%q", o.Side, o.Price)
			}
		})
	}
}
