package trading

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

type wireTransport func(*http.Request) (*http.Response, error)

func (f wireTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func wireResponse(raw string) *http.Response {
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(raw))}
}
func envelope(ex Exchange, data string) string {
	if ex == Binance {
		return data
	}
	code := "0"
	if ex == Bitget {
		code = "00000"
	}
	return `{"code":"` + code + `","data":` + data + `}`
}
func wireClient(t *testing.T, ex Exchange, market Market, f wireTransport) *Client {
	t.Helper()
	// Clock sync is a public, unsigned read. Mock it locally so call counters
	// in signature/retry tests only see the endpoint under test.
	clock := wireTransport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/v3/time", "/fapi/v1/time":
			return wireResponse(`{"serverTime":1796518923456}`), nil
		case "/v5/market/time":
			return wireResponse(`{"retCode":0,"result":{"time":"1796518923456"}}`), nil
		}
		return f(r)
	})
	c, e := NewClient(Config{Exchange: ex, Market: market, APIKey: "key-private", Secret: "secret-private", Passphrase: "pass-private", Demo: true}, &http.Client{Transport: clock})
	if e != nil {
		t.Fatal(e)
	}
	c.now = func() time.Time { return time.Date(2026, 12, 6, 1, 2, 3, 456000000, time.UTC) }
	return c
}
func requestBody(t *testing.T, r *http.Request) map[string]any {
	t.Helper()
	var m map[string]any
	if e := json.NewDecoder(r.Body).Decode(&m); e != nil {
		t.Fatal(e)
	}
	return m
}
func signed(t *testing.T, c *Client, r *http.Request) {
	t.Helper()
	h := hmac.New(sha256.New, []byte("secret-private"))
	if c.cfg.Exchange == Binance {
		q := r.URL.Query()
		sig := q.Get("signature")
		q.Del("signature")
		h.Write([]byte(q.Encode()))
		if sig != hex.EncodeToString(h.Sum(nil)) || r.Header.Get("X-MBX-APIKEY") != "key-private" {
			t.Fatal("Binance signature differs from transmitted query")
		}
		return
	}
	body, e := io.ReadAll(r.Body)
	if e != nil {
		t.Fatal(e)
	}
	r.Body = io.NopCloser(strings.NewReader(string(body)))
	ts := r.Header.Get("OK-ACCESS-TIMESTAMP")
	sig := r.Header.Get("OK-ACCESS-SIGN")
	if c.cfg.Exchange == Bitget {
		ts = r.Header.Get("ACCESS-TIMESTAMP")
		sig = r.Header.Get("ACCESS-SIGN")
		if r.Header.Get("paptrading") != "1" {
			t.Fatal("missing Bitget demo header")
		}
	} else if r.Header.Get("x-simulated-trading") != "1" {
		t.Fatal("missing OKX demo header")
	}
	h.Write([]byte(ts + r.Method + r.URL.RequestURI() + string(body)))
	if sig != base64.StdEncoding.EncodeToString(h.Sum(nil)) {
		t.Fatal("signature differs from transmitted path/body")
	}
}

func TestPrivateBalancesAndSignatures(t *testing.T) {
	for _, tc := range []struct {
		ex                       Exchange
		market                   Market
		data, asset, free, total string
	}{
		{Binance, Spot, `{"balances":[{"asset":"USDT","free":"0.123456789123456789","locked":"0.000000000000000001"}]}`, "USDT", "0.123456789123456789", "0.123456789123456790"},
		{Binance, Perpetual, `[{"asset":"USDT","availableBalance":"80.25","balance":"100.25"}]`, "USDT", "80.25", "100.25"},
		{OKX, Spot, `[{"details":[{"ccy":"USDT","availBal":"80.25","cashBal":"100.25","frozenBal":"20"}]}]`, "USDT", "80.25", "100.25"},
		{Bitget, Spot, `[{"coin":"USDT","available":"80.25","frozen":"10","locked":"10"}]`, "USDT", "80.25", "100.25"},
		{Bitget, Perpetual, `[{"marginCoin":"USDT","available":"80.25","accountEquity":"100.25","locked":"20","crossedMaxAvailable":"106.5","isolatedMaxAvailable":"72.25"}]`, "USDT", "80.25", "100.25"},
	} {
		t.Run(string(tc.ex)+"/"+string(tc.market), func(t *testing.T) {
			var c *Client
			c = wireClient(t, tc.ex, tc.market, func(r *http.Request) (*http.Response, error) {
				signed(t, c, r)
				return wireResponse(envelope(tc.ex, tc.data)), nil
			})
			bs, e := c.Balances(context.Background())
			if e != nil || len(bs) != 1 || bs[0].Asset != tc.asset || bs[0].Free != tc.free || bs[0].Total != tc.total {
				t.Fatalf("balances=%+v err=%v", bs, e)
			}
			if tc.ex == Bitget && tc.market == Perpetual {
				if bs[0].CrossOpen != "106.5" || bs[0].IsoOpen != "72.25" {
					t.Fatalf("open margin = cross %q / isolated %q, want 106.5 / 72.25", bs[0].CrossOpen, bs[0].IsoOpen)
				}
			}
		})
	}
}

func TestSpotOrderUnitsAndCancel(t *testing.T) {
	for _, ex := range []Exchange{Binance, OKX, Bitget} {
		for _, typ := range []string{"market", "limit"} {
			t.Run(string(ex)+"/"+typ, func(t *testing.T) {
				calls := 0
				var c *Client
				c = wireClient(t, ex, Spot, func(r *http.Request) (*http.Response, error) {
					calls++
					signed(t, c, r)
					if calls == 2 {
						return wireResponse(envelope(ex, `{"orderId":"123"}`)), nil
					}
					if ex == Binance {
						q := r.URL.Query()
						if q.Get("quantity") != "1.25" || q.Get("type") != strings.ToUpper(typ) {
							t.Fatal(q)
						}
						if typ == "limit" && q.Get("price") != "100" {
							t.Fatal(q)
						}
						return wireResponse(`{"orderId":123,"clientOrderId":"review123","symbol":"BTCUSDT"}`), nil
					}
					b := requestBody(t, r)
					if ex == OKX {
						if b["sz"] != "1.25" || b["tdMode"] != "cash" {
							t.Fatal(b)
						}
						if typ == "market" && b["tgtCcy"] != "base_ccy" {
							t.Fatal(b)
						}
						return wireResponse(envelope(ex, `[{"ordId":"123","clOrdId":"review123","sCode":"0"}]`)), nil
					}
					if b["size"] != "1.25" {
						t.Fatal(b)
					}
					return wireResponse(envelope(ex, `{"orderId":"123","clientOid":"review123"}`)), nil
				})
				sym := "BTCUSDT"
				if ex == OKX {
					sym = "BTC-USDT"
				}
				r := OrderRequest{Symbol: sym, Side: "sell", Type: typ, Amount: "1.25", ClientID: "review123"}
				if typ == "limit" {
					r.Price = "100"
				}
				o, e := c.Place(context.Background(), r)
				if e != nil || o.ID != "123" {
					t.Fatalf("order=%+v err=%v", o, e)
				}
				// The cancel acknowledgement must be a venue-specific order identity.
				if ex == OKX {
					c.http.Transport = wireTransport(func(req *http.Request) (*http.Response, error) {
						b := requestBody(t, req)
						if b["ordId"] != "123" {
							t.Fatal(b)
						}
						return wireResponse(envelope(ex, `[{"ordId":"123","sCode":"0"}]`)), nil
					})
				}
				if e := c.Cancel(context.Background(), o); e != nil {
					t.Fatal(e)
				}
			})
		}
	}
	for _, ex := range []Exchange{Binance, OKX, Bitget} {
		t.Run("quote/"+string(ex), func(t *testing.T) {
			c := wireClient(t, ex, Spot, func(r *http.Request) (*http.Response, error) {
				if ex == Binance {
					if r.URL.Query().Get("quoteOrderQty") != "25" || r.URL.Query().Get("quantity") != "" {
						t.Fatal(r.URL.Query())
					}
					return wireResponse(`{"orderId":1}`), nil
				}
				b := requestBody(t, r)
				if ex == OKX {
					if b["tgtCcy"] != "quote_ccy" {
						t.Fatal(b)
					}
					return wireResponse(envelope(ex, `[{"ordId":"1"}]`)), nil
				}
				if b["size"] != "25" {
					t.Fatal(b)
				}
				return wireResponse(envelope(ex, `{"orderId":"1"}`)), nil
			})
			sym := "BTCUSDT"
			if ex == OKX {
				sym = "BTC-USDT"
			}
			if _, e := c.Place(context.Background(), OrderRequest{Symbol: sym, Side: "buy", Type: "market", Amount: "25", QuantityUnit: "quote"}); e != nil {
				t.Fatal(e)
			}
		})
	}
}

func positionFixture(ex Exchange, side, mode, amount string) string {
	sign := ""
	if side == "short" && mode == "net" {
		sign = "-"
	}
	switch ex {
	case Binance:
		if side == "short" {
			sign = "-"
		}
		ps := strings.ToUpper(mode)
		if mode == "net" {
			ps = "BOTH"
		}
		return `[{"symbol":"BTCUSDT","positionAmt":"` + sign + amount + `","positionSide":"` + ps + `","entryPrice":"100","markPrice":"100","unRealizedProfit":"1","marginType":"cross"}]`
	case OKX:
		return `[{"instId":"BTC-USDT-SWAP","pos":"` + sign + amount + `","posSide":"` + mode + `","avgPx":"100","markPx":"100","upl":"1","mgnMode":"cross"}]`
	default:
		pm := "hedge_mode"
		if mode == "net" {
			pm = "one_way_mode"
		}
		return `[{"symbol":"BTCUSDT","total":"` + amount + `","holdSide":"` + side + `","posMode":"` + pm + `","openPriceAvg":"100","markPrice":"100","unrealizedPL":"1","marginMode":"crossed"}]`
	}
}

func TestPositionCloseRespectsReviewedAmountAndDirection(t *testing.T) {
	for _, ex := range []Exchange{Binance, OKX, Bitget} {
		for _, side := range []string{"long", "short"} {
			for _, hedged := range []bool{false, true} {
				t.Run(string(ex)+"/"+side+"/"+map[bool]string{false: "net", true: "hedge"}[hedged], func(t *testing.T) {
					mode := "net"
					if hedged {
						mode = side
					}
					sym := "BTCUSDT"
					if ex == OKX {
						sym = "BTC-USDT-SWAP"
					}
					writes := 0
					c := wireClient(t, ex, Perpetual, func(r *http.Request) (*http.Response, error) {
						if r.Method == "GET" {
							if strings.HasSuffix(r.URL.Path, "symbolConfig") {
								return wireResponse(`[{"symbol":"BTCUSDT","marginType":"CROSSED"}]`), nil
							}
							return wireResponse(envelope(ex, positionFixture(ex, side, mode, "5"))), nil
						}
						writes++
						wantSide := "sell"
						if side == "short" {
							wantSide = "buy"
						}
						if ex == Binance {
							q := r.URL.Query()
							if q.Get("quantity") != "1" || q.Get("side") != strings.ToUpper(wantSide) {
								t.Fatal(q)
							}
							if !hedged && q.Get("reduceOnly") != "true" {
								t.Fatal(q)
							}
							if hedged && (q.Get("positionSide") != strings.ToUpper(side) || q.Has("reduceOnly")) {
								t.Fatal(q)
							}
							return wireResponse(`{"orderId":1}`), nil
						}
						b := requestBody(t, r)
						if ex == OKX {
							if b["sz"] != "1" || b["side"] != wantSide || b["posSide"] != mode {
								t.Fatal(b)
							}
							if !hedged && b["reduceOnly"] != true {
								t.Fatal(b)
							}
							return wireResponse(envelope(ex, `[{"ordId":"1"}]`)), nil
						}
						if b["size"] != "1" {
							t.Fatal(b)
						}
						if hedged {
							longSide := "buy"
							if side == "short" {
								longSide = "sell"
							}
							if b["tradeSide"] != "close" || b["side"] != longSide {
								t.Fatal(b)
							}
						} else if b["tradeSide"] != "close" || b["side"] != wantSide {
							t.Fatal(b)
						}
						return wireResponse(envelope(ex, `{"orderId":"1"}`)), nil
					})
					p := Position{Symbol: sym, Side: side, PositionSide: mode, MarginMode: "cross", Amount: "1"}
					if _, e := c.Close(context.Background(), p); e != nil {
						t.Fatal(e)
					}
					if writes != 1 {
						t.Fatalf("writes=%d", writes)
					}
				})
			}
		}
	}
}

func TestProtectUsesFixedReductionAndReportsPartialFailure(t *testing.T) {
	for _, ex := range []Exchange{Binance, OKX, Bitget} {
		t.Run(string(ex), func(t *testing.T) {
			writes := 0
			sym := "BTCUSDT"
			if ex == OKX {
				sym = "BTC-USDT-SWAP"
			}
			c := wireClient(t, ex, Perpetual, func(r *http.Request) (*http.Response, error) {
				if r.Method == "GET" {
					return wireResponse(envelope(ex, positionFixture(ex, "long", "net", "5"))), nil
				}
				writes++
				if ex == Binance {
					q := r.URL.Query()
					if q.Get("quantity") != "1" || q.Get("reduceOnly") != "true" || q.Get("closePosition") != "" || r.URL.Path != "/fapi/v1/algoOrder" {
						t.Fatal(q)
					}
				} else {
					b := requestBody(t, r)
					if ex == OKX {
						if b["sz"] != "1" || b["reduceOnly"] != true || b["slOrdPx"] != "-1" && writes == 1 {
							t.Fatal(b)
						}
					} else if b["size"] != "1" || b["holdSide"] != "buy" {
						t.Fatal(b)
					}
				}
				if writes == 2 {
					if ex == Binance {
						return wireResponse(`{"code":-1100,"msg":"rejected"}`), nil
					}
					code := "51000"
					if ex == Bitget {
						code = "40000"
					}
					return wireResponse(`{"code":"` + code + `","msg":"rejected"}`), nil
				}
				ack := `{"algoId":7}`
				if ex == OKX {
					ack = `[{"algoId":"7"}]`
				}
				if ex == Bitget {
					ack = `{"orderId":"7"}`
				}
				return wireResponse(envelope(ex, ack)), nil
			})
			os, e := c.Protect(context.Background(), Position{Symbol: sym, Side: "long", PositionSide: "net", MarginMode: "cross", Amount: "1"}, "90", "110")
			var partial *PartialError
			if !errors.As(e, &partial) || len(os) != 1 || os[0].ID != "7" || writes != 2 {
				t.Fatalf("orders=%+v error=%v writes=%d", os, e, writes)
			}
		})
	}
}

func TestInputValidationAndUnknownOutcomes(t *testing.T) {
	for _, ex := range []Exchange{Binance, OKX, Bitget} {
		t.Run(string(ex), func(t *testing.T) {
			calls := 0
			c := wireClient(t, ex, Spot, func(r *http.Request) (*http.Response, error) {
				calls++
				return nil, errors.New("transport contains secret-private URL")
			})
			sym := "BTCUSDT"
			if ex == OKX {
				sym = "BTC-USDT"
			}
			for _, amount := range []string{"0", "-1", "NaN", "1e3", "1/2", ".5"} {
				if _, e := c.Place(context.Background(), OrderRequest{Symbol: sym, Side: "sell", Type: "market", Amount: amount}); e == nil {
					t.Fatal("invalid amount accepted", amount)
				}
			}
			if calls != 0 {
				t.Fatal("invalid input reached venue")
			}
			_, e := c.Place(context.Background(), OrderRequest{Symbol: sym, Side: "sell", Type: "market", Amount: "1", ClientID: "review123"})
			var unknown *UnknownOutcome
			if !errors.As(e, &unknown) || unknown.ClientID != "review123" || calls != 1 || strings.Contains(e.Error(), "secret-private") {
				t.Fatalf("error=%v calls=%d", e, calls)
			}
		})
	}
}

func TestMalformedResponsesDoNotBecomeSuccess(t *testing.T) {
	for _, ex := range []Exchange{Binance, OKX, Bitget} {
		for _, data := range []string{`null`, `{}`, `{"unexpected":"x"}`, `[]`, `[null]`} {
			t.Run(string(ex)+data, func(t *testing.T) {
				c := wireClient(t, ex, Spot, func(*http.Request) (*http.Response, error) { return wireResponse(envelope(ex, data)), nil })
				sym := "BTCUSDT"
				if ex == OKX {
					sym = "BTC-USDT"
				}
				_, e := c.Place(context.Background(), OrderRequest{Symbol: sym, Side: "sell", Type: "market", Amount: "1", ClientID: "review123"})
				var unknown *UnknownOutcome
				if !errors.As(e, &unknown) {
					t.Fatalf("missing unknown outcome: %v", e)
				}
				if e = c.Cancel(context.Background(), Order{ID: "1", Symbol: sym}); e == nil {
					t.Fatal("malformed cancel became success")
				}
			})
		}
	}
	for _, ex := range []Exchange{Binance, OKX, Bitget} {
		for _, data := range []string{`null`, `{}`, `{"unexpected":"x"}`, `[null]`} {
			t.Run("query/"+string(ex)+data, func(t *testing.T) {
				c := wireClient(t, ex, Spot, func(*http.Request) (*http.Response, error) { return wireResponse(envelope(ex, data)), nil })
				if _, e := c.Balances(context.Background()); e == nil {
					t.Fatal("malformed balance became success")
				}
			})
		}
	}
}

func TestExchangeErrorsAreTypedAndRedacted(t *testing.T) {
	for _, ex := range []Exchange{Binance, OKX, Bitget} {
		c := wireClient(t, ex, Spot, func(*http.Request) (*http.Response, error) {
			return wireResponse(`{"code":"-123","msg":"key-private secret-private pass-private"}`), nil
		})
		_, e := c.Balances(context.Background())
		var api *APIError
		if !errors.As(e, &api) || strings.Contains(e.Error(), "private") {
			t.Fatalf("unredacted error %v", e)
		}
	}
	c := wireClient(t, OKX, Spot, func(*http.Request) (*http.Response, error) {
		return wireResponse(`{"code":"0","data":[{"sCode":"50004","sMsg":"timeout"}]}`), nil
	})
	_, e := c.Place(context.Background(), OrderRequest{Symbol: "BTC-USDT", Type: "market", Side: "sell", Amount: "1", ClientID: "review123"})
	var unknown *UnknownOutcome
	if !errors.As(e, &unknown) {
		t.Fatal(e)
	}
}

func TestCredentialStoreAndSnapshotIsolation(t *testing.T) {
	file := filepath.Join(t.TempDir(), "trading", "accounts.json")
	if cs, e := LoadConfigs(file); e != nil || len(cs) != 0 {
		t.Fatalf("missing store %v %v", cs, e)
	}
	cs := []Config{{Exchange: Bitget, Market: Spot, APIKey: "my-key", Secret: "my-secret", Passphrase: "my-pass", AccountMode: "classic"}, {Exchange: Bitget, Market: Spot, APIKey: "uta-key", Secret: "uta-secret", Passphrase: "uta-pass", AccountMode: "unified"}}
	if e := SaveConfigs(file, cs); e != nil {
		t.Fatal(e)
	}
	got, e := LoadConfigs(file)
	if e != nil || len(got) != 2 || got[1] != cs[1] {
		t.Fatalf("store round trip %v %v", got, e)
	}
	if runtime.GOOS != "windows" {
		info, _ := os.Stat(file)
		dir, _ := os.Stat(filepath.Dir(file))
		if info.Mode().Perm() != 0o600 || dir.Mode().Perm() != 0o700 {
			t.Fatal("credentials permissions", info.Mode(), dir.Mode())
		}
	}
	b, _ := json.Marshal(cs)
	if strings.Contains(string(b), "my-secret") || strings.Contains(string(b), "my-key") || strings.Contains(string(b), "my-pass") {
		t.Fatal("snapshot exposes credentials")
	}
	cs[1] = cs[0]
	cs[1].AccountMode = ""
	if e := SaveConfigs(file, cs); e == nil {
		t.Fatal("classic and empty mode duplicate accepted")
	}
	if runtime.GOOS != "windows" {
		link := filepath.Join(t.TempDir(), "link")
		if e := os.Symlink(file, link); e != nil {
			t.Fatal(e)
		}
		if _, e := LoadConfigs(link); e == nil {
			t.Fatal("symlink credentials accepted")
		}
	}
}

func TestDemoHostsAndMarginModeMismatch(t *testing.T) {
	c := wireClient(t, Binance, Spot, func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "demo-api.binance.com" {
			t.Fatal(r.URL.Host)
		}
		return wireResponse(`{"balances":[]}`), nil
	})
	if _, e := c.Balances(context.Background()); e != nil {
		t.Fatal(e)
	}
	writes := 0
	c = wireClient(t, Binance, Perpetual, func(r *http.Request) (*http.Response, error) {
		if r.Method != "GET" {
			writes++
		}
		return wireResponse(`[{"symbol":"BTCUSDT","marginType":"CROSSED"}]`), nil
	})
	_, e := c.Place(context.Background(), OrderRequest{Symbol: "BTCUSDT", Type: "market", Side: "buy", Amount: "1", MarginMode: "isolated"})
	if e == nil || writes != 0 {
		t.Fatalf("mode mismatch write %v %d", e, writes)
	}
}

// A dropped socket through a proxy must not blank a read-only query page.
// Writes are never replayed, because the first attempt may have reached the
// venue even though the response was lost.
func TestReadOnlyRequestRetriesAndWritesDoNot(t *testing.T) {
	calls := 0
	c := wireClient(t, Binance, Perpetual, func(r *http.Request) (*http.Response, error) {
		calls++
		if calls < 3 {
			return nil, errors.New("proxy connect: connection reset by peer")
		}
		return wireResponse(`[{"asset":"USDT","availableBalance":"10","balance":"10"}]`), nil
	})
	bs, err := c.Balances(context.Background())
	if err != nil || len(bs) != 1 || calls != 3 {
		t.Fatalf("retry read: balances=%+v err=%v calls=%d", bs, err, calls)
	}

	writes := 0
	w := wireClient(t, Binance, Spot, func(*http.Request) (*http.Response, error) {
		writes++
		return nil, errors.New("proxy connect: connection reset by peer")
	})
	_, err = w.Place(context.Background(), OrderRequest{Symbol: "BTCUSDT", Type: "market", Side: "buy", Amount: "1", ClientID: "retry123"})
	var unknown *UnknownOutcome
	if !errors.As(err, &unknown) || writes != 1 {
		t.Fatalf("write was replayed: err=%v calls=%d", err, writes)
	}
}

func TestReadErrorNamesEndpointAndCause(t *testing.T) {
	c := wireClient(t, Binance, Perpetual, func(*http.Request) (*http.Response, error) {
		return nil, errors.New("dial tcp: i/o timeout")
	})
	_, err := c.Balances(context.Background())
	if err == nil || !strings.Contains(err.Error(), "/fapi/v2/balance") || !strings.Contains(err.Error(), "i/o timeout") {
		t.Fatalf("diagnostic error = %v", err)
	}
}

// An empty position filter asks the venue for every position instead of
// sending an empty symbol that some exchanges reject.
func TestPositionsWithoutSymbolQueryAll(t *testing.T) {
	for _, tc := range []struct {
		ex     Exchange
		market Market
		path   string
		data   string
	}{
		{Binance, Perpetual, "/fapi/v2/positionRisk", `[{"symbol":"BTCUSDT","positionAmt":"0.01","entryPrice":"1","markPrice":"1","unRealizedProfit":"0","marginType":"CROSSED","positionSide":"BOTH","leverage":"1"}]`},
		{OKX, Perpetual, "/api/v5/account/positions", `[{"instId":"BTC-USDT-SWAP","pos":"1","avgPx":"1","markPx":"1","upl":"0","mgnMode":"crossed","posSide":"net","lever":"1"}]`},
	} {
		var c *Client
		c = wireClient(t, tc.ex, tc.market, func(r *http.Request) (*http.Response, error) {
			signed(t, c, r)
			if r.URL.Path != tc.path {
				t.Fatalf("unexpected path %s", r.URL.Path)
			}
			for _, k := range []string{"symbol", "instId"} {
				if r.URL.Query().Has(k) {
					t.Fatalf("empty filter still sent %s: %s", k, r.URL.RawQuery)
				}
			}
			return wireResponse(envelope(tc.ex, tc.data)), nil
		})
		ps, err := c.Positions(context.Background(), "")
		if err != nil || len(ps) != 1 {
			t.Fatalf("%s all positions = %+v, err=%v", tc.ex, ps, err)
		}
	}
	c := wireClient(t, Bitget, Perpetual, func(r *http.Request) (*http.Response, error) {
		if r.URL.Query().Has("symbol") {
			t.Fatalf("Bitget UTA empty filter still sent symbol: %s", r.URL.RawQuery)
		}
		return wireResponse(envelope(Bitget, `{"list":[{"symbol":"BTCUSDT","total":"1","posSide":"long","holdMode":"one_way_mode","marginMode":"crossed","avgPrice":"1","markPrice":"1","unrealisedPnl":"0"}]}`)), nil
	})
	c.cfg.AccountMode = "unified"
	ps, err := c.Positions(context.Background(), "")
	if err != nil || len(ps) != 1 {
		t.Fatalf("Bitget UTA all positions = %+v, err=%v", ps, err)
	}
}

// Spot and venues without a separate figure keep reporting the wallet amount;
// the open-margin fields must only be set for contract accounts that actually
// returned them.
func TestBalanceOpenMarginOnlyForPerpetual(t *testing.T) {
	for _, ex := range []Exchange{Binance, OKX, Bitget} {
		var c *Client
		c = wireClient(t, ex, Spot, func(r *http.Request) (*http.Response, error) {
			signed(t, c, r)
			if ex == Bitget {
				return wireResponse(envelope(ex, `[{"coin":"USDT","available":"80","frozen":"1","locked":"1","crossedMaxAvailable":"999","isolatedMaxAvailable":"999"}]`)), nil
			}
			if ex == OKX {
				return wireResponse(envelope(ex, `[{"details":[{"ccy":"USDT","availBal":"80","cashBal":"81","frozenBal":"1"}]}]`)), nil
			}
			return wireResponse(`{"balances":[{"asset":"USDT","free":"80","locked":"1"}]}`), nil
		})
		bs, e := c.Balances(context.Background())
		if e != nil || len(bs) != 1 || bs[0].CrossOpen != "" || bs[0].IsoOpen != "" {
			t.Fatalf("%s spot open margin = %q / %q, want empty (err %v)", ex, bs[0].CrossOpen, bs[0].IsoOpen, e)
		}
	}
}
