package market

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// hyperliquidFake answers /info by the request's "type": each reply is the
// JSON the public venue actually sends, shortened to two assets. Requests
// may come at once.
func hyperliquidFake(t *testing.T, asked *[]string) *http.Client {
	t.Helper()
	var mu sync.Mutex
	return &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		*asked = append(*asked, string(body))
		mu.Unlock()
		var req map[string]any
		if err := json.Unmarshal(body, &req); err != nil {
			t.Errorf("bad request %s: %v", body, err)
		}
		reply := ""
		switch req["type"] {
		case "candleSnapshot":
			reply = `[{"t":1796961600000,"T":1796965199999,"s":"BTC","i":"1h","o":"10","c":"12","h":"14","l":"9","v":"30","n":5},
			          {"t":1796965200000,"T":1796968799999,"s":"BTC","i":"1h","o":"12","c":"11","h":"13","l":"10","v":"20","n":4},
			          {"t":1796968800000,"T":1796972399999,"s":"BTC","i":"1h","o":"11","c":"15","h":"16","l":"10","v":"10","n":6}]`
		case "perpDexs":
			reply = `[null,{"name":"xyz","fullName":"xyz dex","deployer":"0x0000000000000000000000000000000000000001"}]`
		case "metaAndAssetCtxs":
			if req["dex"] == "xyz" {
				reply = `[{"universe":[{"szDecimals":0,"name":"xyz:XYZ100","maxLeverage":20},{"szDecimals":3,"name":"xyz:NVDA","maxLeverage":10}]},
				         [{"funding":"0.0005","prevDayPx":"26000","markPx":"26336","midPx":"26333","dayNtlVlm":"582548165"},
				          {"funding":"0.0001","prevDayPx":"120","markPx":"128","midPx":"127","dayNtlVlm":"24420940"}]]`
				break
			}
			reply = `[{"universe":[{"szDecimals":5,"name":"BTC","maxLeverage":40},{"szDecimals":2,"name":"SOL","maxLeverage":20},{"szDecimals":0,"name":"kPEPE","maxLeverage":10},{"szDecimals":0,"name":"DEAD","isDelisted":true}]},
			         [{"funding":"0.00001","prevDayPx":"46000","markPx":"47000","midPx":"46500","dayNtlVlm":"1000000"},
			          {"funding":"-0.00002","prevDayPx":"50","markPx":"55","midPx":"54","dayNtlVlm":"200000"},
			          {"funding":"-0.00004","prevDayPx":"0.003573","markPx":"0.003593","midPx":"0.003594","dayNtlVlm":"4549353"},
			          {"funding":"0","prevDayPx":"1","markPx":"1","midPx":"1","dayNtlVlm":"1"}]]`
		default:
			t.Errorf("unexpected info type %v", req["type"])
			reply = `null`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(reply)), Header: http.Header{}, Request: r}, nil
	})}
}

// Hyperliquid's perpetuals are named as TradingView names them, and a name
// without .P still reaches the perpetual feed: there is no spot one.
func TestHyperliquidExchangeOf(t *testing.T) {
	for _, id := range []string{"HYPERLIQUID:BTCUSDC.P", "HYPERLIQUID:BTCUSDC"} {
		ex, ok := ExchangeOf(id)
		feed := ex.Feed(nil, id)
		if !ok || ex.Name != "Hyperliquid" || reflect.TypeOf(feed).String() != "market.Hyperliquid" {
			t.Errorf("%s: %s %T", id, ex.Name, feed)
		}
	}
	if got := Code("HYPERLIQUID:BTCUSDC.P"); got != "BTCUSDC" {
		t.Errorf("Code = %q", got)
	}
	for _, coin := range []string{"BTC", "kPEPE", "xyz:XYZ100"} {
		if got := (Hyperliquid{}).code((Hyperliquid{}).id(coin)); got != coin {
			t.Errorf("coin of %s = %q", coin, got)
		}
	}
}

func TestHyperliquidKlines(t *testing.T) {
	var asked []string
	h := Hyperliquid{HTTP: hyperliquidFake(t, &asked)}
	got, err := h.Klines(context.Background(), "HYPERLIQUID:BTCUSDC.P", "1h", 1796965200000, 2)
	if err != nil {
		t.Fatal(err)
	}
	want := []Bar{
		{T: 1796961600000, O: 10, H: 14, L: 9, C: 12, V: 30},
		{T: 1796965200000, O: 12, H: 13, L: 10, C: 11, V: 20},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("bars = %+v, want %+v", got, want)
	}
	var req struct {
		Type string `json:"type"`
		Req  struct {
			Coin      string `json:"coin"`
			Interval  string `json:"interval"`
			StartTime int64  `json:"startTime"`
			EndTime   int64  `json:"endTime"`
		} `json:"req"`
	}
	if err := json.Unmarshal([]byte(asked[0]), &req); err != nil {
		t.Fatal(err)
	}
	if req.Type != "candleSnapshot" || req.Req.Coin != "BTC" || req.Req.Interval != "1h" || req.Req.EndTime != 1796965200001 {
		t.Fatalf("candle request %+v", req)
	}
	if req.Req.StartTime >= req.Req.EndTime {
		t.Errorf("start %d not before end %d", req.Req.StartTime, req.Req.EndTime)
	}
	if _, err := h.Klines(context.Background(), "HYPERLIQUID:xyz:XYZ100USDC.P", "1h", 1796965200000, 2); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(asked[1]), &req); err != nil {
		t.Fatal(err)
	}
	if req.Req.Coin != "xyz:XYZ100" {
		t.Fatalf("xyz candle request coin = %q", req.Req.Coin)
	}
	// Every chart interval has either a native size or a coarser one it can
	// be grouped from (6h from 2h).
	for _, iv := range []string{"1m", "3m", "5m", "15m", "30m", "1h", "2h", "4h", "6h", "12h", "1d", "1w", "1M"} {
		if _, _, err := groupingOf(iv, hyperliquidLengths(), UTCForTest); err != nil {
			t.Errorf("%s: %v", iv, err)
		}
	}
}

func TestHyperliquidSymbolsTickersFunding(t *testing.T) {
	var asked []string
	h := Hyperliquid{HTTP: hyperliquidFake(t, &asked)}
	syms, err := h.Symbols(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []Symbol{
		{Name: "HYPERLIQUID:BTCUSDC.P", Base: "BTC", Quote: "USDC", Tick: 1},
		{Name: "HYPERLIQUID:SOLUSDC.P", Base: "SOL", Quote: "USDC", Tick: 0.001},
		{Name: "HYPERLIQUID:kPEPEUSDC.P", Base: "kPEPE", Quote: "USDC", Tick: 0.000001},
		{Name: "HYPERLIQUID:xyz:XYZ100USDC.P", Base: "XYZ100", Quote: "USDC", Tick: 1},
		{Name: "HYPERLIQUID:xyz:NVDAUSDC.P", Base: "NVDA", Quote: "USDC", Tick: 0.01},
	}
	if !reflect.DeepEqual(syms, want) {
		t.Fatalf("symbols = %+v, want %+v", syms, want)
	}
	one, err := h.Symbols(context.Background(), "HYPERLIQUID:kPEPEUSDC.P")
	if err != nil || len(one) != 1 || one[0].Base != "kPEPE" {
		t.Fatalf("one symbol = %+v, %v", one, err)
	}
	one, err = h.Symbols(context.Background(), "HYPERLIQUID:xyz:XYZ100USDC.P")
	if err != nil || len(one) != 1 || one[0].Base != "XYZ100" {
		t.Fatalf("one xyz symbol = %+v, %v", one, err)
	}
	if _, err := h.Symbols(context.Background(), "HYPERLIQUID:NOPEUSDC.P"); err == nil {
		t.Error("unknown symbol accepted")
	}
	ticks, err := h.Tickers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(ticks) != 5 || ticks[0].Symbol != "HYPERLIQUID:BTCUSDC.P" || ticks[0].Open != 46000 || ticks[0].Last != 46500 || ticks[0].QuoteVolume != 1e6 {
		t.Fatalf("tickers = %+v", ticks)
	}
	if ticks[3].Symbol != "HYPERLIQUID:xyz:XYZ100USDC.P" || ticks[3].Last != 26333 || ticks[3].QuoteVolume != 582548165 {
		t.Fatalf("xyz ticker = %+v", ticks[3])
	}
	if math.Abs(ticks[0].Change()-(46500.0/46000-1)) > 1e-9 {
		t.Errorf("change = %v", ticks[0].Change())
	}
	f, err := h.Funding(context.Background(), "HYPERLIQUID:kPEPEUSDC.P")
	if err != nil {
		t.Fatal(err)
	}
	next := time.UnixMilli(f.Next)
	if f.Mark != 0.003593 || math.Abs(f.Rate+0.00004) > 1e-12 || f.Hours != 1 || !next.Equal(next.Truncate(time.Hour)) || time.Until(next) > time.Hour || time.Until(next) <= 0 {
		t.Fatalf("funding = %+v", f)
	}
	f, err = h.Funding(context.Background(), "HYPERLIQUID:xyz:XYZ100USDC.P")
	if err != nil || f.Mark != 26336 || math.Abs(f.Rate-0.0005) > 1e-12 {
		t.Fatalf("xyz funding = %+v, %v", f, err)
	}
}

// The watchlist's prices come from each coin's activeAssetCtx push, with
// the day's open and volume, under OpenBar's name for the coin.
func TestHyperliquidWatch(t *testing.T) {
	subs := make(chan string, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		_, sub, err := c.Read(r.Context())
		if err != nil {
			return
		}
		subs <- string(sub)
		c.Write(r.Context(), websocket.MessageText, []byte(`{"channel":"subscriptionResponse","data":{}}`))
		c.Write(r.Context(), websocket.MessageText, []byte(`{"channel":"activeAssetCtx","data":{"coin":"kPEPE","ctx":{"funding":"-0.00004","prevDayPx":"0.003573","dayNtlVlm":"4549353.5","markPx":"0.003593","midPx":"0.003594"}}}`))
		<-r.Context().Done()
	}))
	defer srv.Close()
	h := Hyperliquid{HTTP: srv.Client(), WS: "ws" + strings.TrimPrefix(srv.URL, "http")}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var got Ticker
	err := h.Watch(ctx, []string{"HYPERLIQUID:kPEPEUSDC.P"}, func(x Ticker) { got = x; cancel() })
	if got.Symbol != "HYPERLIQUID:kPEPEUSDC.P" || got.Open != 0.003573 || got.Last != 0.003594 || got.QuoteVolume != 4549353.5 {
		t.Fatalf("watch: %+v, %v", got, err)
	}
	if sub := <-subs; !strings.Contains(sub, `"type":"activeAssetCtx"`) || !strings.Contains(sub, `"coin":"kPEPE"`) {
		t.Errorf("subscribed %s", sub)
	}
}

func TestHyperliquidTick(t *testing.T) {
	// Five significant figures, at most 6-szDecimals decimals, whole
	// numbers always: the meta and books on 2026-12-11.
	for _, c := range []struct {
		px   float64
		sz   int
		want float64
	}{
		{146229, 5, 1}, {46229, 5, 1}, {1430.5, 4, 0.1}, {56.708, 2, 0.001}, {0.046722, 0, 0.000001},
		{0.9941, 2, 0.0001}, {0.05204, 1, 0.00001}, {0.000341, 0, 0.000001},
	} {
		if got := hyperliquidTick(c.px, c.sz); math.Abs(got-c.want) > 1e-12 {
			t.Errorf("tick(%v, %d) = %v, want %v", c.px, c.sz, got, c.want)
		}
	}
}
