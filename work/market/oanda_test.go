package market

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// oandaServer answers as OANDA does: three minutes of gold, the account's
// markets and a pricing stream with one price in it.
func oandaServer(t *testing.T) (*httptest.Server, time.Time) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Minute)
	at := now.Add(-3 * time.Minute)
	candle := func(i int) string {
		o, h, l, c := 2650+i, 2652+i, 2649+i, 2651+i
		return fmt.Sprintf(`{"time":%q,"volume":%d,"complete":true,"mid":{"o":"%d","h":"%d","l":"%d","c":"%d"}}`,
			at.Add(time.Duration(i)*time.Minute).Format(time.RFC3339Nano), 10+i, o, h, l, c)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/v3/instruments/XAU_USD/candles", func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer tok" {
			t.Errorf("Authorization %q", got)
		}
		if got := r.URL.Query().Get("granularity"); got != "M1" {
			t.Errorf("granularity %q", got)
		}
		fmt.Fprintf(w, `{"candles":[%s,%s,%s]}`, candle(0), candle(1), candle(2))
	})
	mux.HandleFunc("/v3/accounts/ACC/instruments", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"instruments":[
			{"name":"XAU_USD","type":"METAL","displayName":"Gold/USD","pipLocation":-2,"displayPrecision":3},
			{"name":"EUR_USD","type":"CURRENCY","displayName":"EUR/USD","pipLocation":-5,"displayPrecision":5}]}`)
	})
	mux.HandleFunc("/v3/accounts/ACC/pricing", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"prices":[
			{"type":"PRICE","instrument":"EUR_USD","time":"2026-12-05T15:00:00.000000000Z","bids":[{"price":"1.0800"}],"asks":[{"price":"1.0802"}]},
			{"type":"PRICE","instrument":"XAU_USD","time":"2026-12-05T15:00:00.000000000Z","bids":[{"price":"2650.0"}],"asks":[{"price":"2651.0"}]}]}`)
	})
	mux.HandleFunc("/v3/accounts/ACC/pricing/stream", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "{\"type\":\"HEARTBEAT\",\"time\":%q}\n", at.Format(time.RFC3339Nano))
		// Inside the last of the bars the seed read: above its high, so the bar grows.
		fmt.Fprintf(w, "{\"type\":\"PRICE\",\"instrument\":\"XAU_USD\",\"time\":%q,\"bids\":[{\"price\":\"2655.4\"}],\"asks\":[{\"price\":\"2655.6\"}]}\n",
			at.Add(2*time.Minute+30*time.Second).Format(time.RFC3339Nano))
	})
	return httptest.NewServer(mux), at
}

func oandaClient(srv *httptest.Server) Oanda {
	return Oanda{HTTP: srv.Client(), Token: "tok", Account: "ACC", Base: srv.URL, StreamBase: srv.URL}
}

// The market's name at OANDA and OpenBar's are each other's back.
func TestOandaNames(t *testing.T) {
	for _, c := range []struct{ code, name string }{
		{"XAU_USD", "Oanda:XAUUSD"},
		{"EUR_USD", "Oanda:EURUSD"},
		{"SPX500_USD", "Oanda:SPX500USD"},
	} {
		if got := OandaName(c.code); got != c.name {
			t.Errorf("%s: %q, want %q", c.code, got, c.name)
		}
		if got, err := oandaCode(c.name); err != nil || got != c.code {
			t.Errorf("%s: %q %v, want %q", c.name, got, err, c.code)
		}
	}
	if _, err := oandaCode("XAUUSD"); err == nil {
		t.Error("a market without the prefix was read")
	}
}

// A stream that sends only heartbeats — a market that is shut — is stayed on,
// not asked about instead: its prices come back four a second at the open.
func TestOandaQuietStream(t *testing.T) {
	var candles atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/v3/instruments/XAU_USD/candles", func(w http.ResponseWriter, r *http.Request) {
		candles.Add(1)
		fmt.Fprint(w, `{"candles":[]}`)
	})
	mux.HandleFunc("/v3/accounts/ACC/pricing/stream", func(w http.ResponseWriter, r *http.Request) {
		for i := 0; i < 5; i++ {
			fmt.Fprintf(w, "{\"type\":\"HEARTBEAT\",\"time\":%q}\n", time.Now().UTC().Format(time.RFC3339Nano))
			w.(http.Flusher).Flush()
			time.Sleep(50 * time.Millisecond)
		}
		<-r.Context().Done()
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	n := 0
	if err := oandaClient(srv).Stream(ctx, "Oanda:XAUUSD", "1m", func(Bar, bool, int64) { n++ }); err == nil {
		t.Error("a quiet stream ended without an error")
	}
	if n != 0 {
		t.Errorf("%d bars from a quiet stream", n)
	}
	if got := candles.Load(); got != 1 {
		t.Errorf("%d candle requests: it asked instead of listening", got)
	}
}

// Gold's bars come back oldest first, its mid prices read.
func TestOandaBars(t *testing.T) {
	srv, at := oandaServer(t)
	defer srv.Close()
	o := oandaClient(srv)
	bars, err := o.Klines(context.Background(), "Oanda:XAUUSD", "1m", 0, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(bars) != 2 {
		t.Fatalf("%d bars", len(bars))
	}
	last := bars[len(bars)-1]
	if last.T != at.Add(2*time.Minute).UnixMilli() || last.C != 2653 || last.H != 2654 || last.V != 12 {
		t.Fatalf("the newest bar: %+v", last)
	}
	// A market it has no bars of, or no token, is an error, not silence.
	if _, err := o.Klines(context.Background(), "XAUUSD", "1m", 0, 2); err == nil {
		t.Error("a market without the prefix was read")
	}
	o.Token = ""
	if _, err := o.Klines(context.Background(), "Oanda:XAUUSD", "1m", 0, 2); err == nil {
		t.Error("asked without a token")
	}
}

// The pricing stream moves the newest bar of the chart as its price comes.
func TestOandaStream(t *testing.T) {
	srv, _ := oandaServer(t)
	defer srv.Close()
	o := oandaClient(srv)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var got []Bar
	if err := o.Stream(ctx, "Oanda:XAUUSD", "1m", func(b Bar, closed bool, at int64) {
		if closed {
			t.Errorf("a closed bar from a price")
		}
		got = append(got, b)
	}); err != nil {
		t.Fatal(err)
	}
	if len(got) == 0 {
		t.Fatal("no bars from the stream")
	}
	last := got[len(got)-1]
	if last.C != 2655.5 || last.H != 2655.5 || last.O != 2652 {
		t.Fatalf("the bar the price moved: %+v", last)
	}
}

// The stream carries prices and no volume: a bar closed as the price crosses
// on is the one REST has, its volume and all, so VWAP has something to weigh.
func TestOandaStreamVolume(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Minute)
	at := now.Add(-4 * time.Minute)
	candle := func(i int) string {
		return fmt.Sprintf(`{"time":%q,"volume":%d,"complete":true,"mid":{"o":"%d","h":"%d","l":"%d","c":"%d"}}`,
			at.Add(time.Duration(i)*time.Minute).Format(time.RFC3339Nano), 100+i, 2650+i, 2652+i, 2649+i, 2651+i)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/v3/instruments/XAU_USD/candles", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"candles":[%s,%s,%s,%s,%s,%s,%s]}`, candle(0), candle(1), candle(2), candle(3),
			candle(4), candle(5), candle(6))
	})
	mux.HandleFunc("/v3/accounts/ACC/pricing/stream", func(w http.ResponseWriter, r *http.Request) {
		price := func(off time.Duration) {
			fmt.Fprintf(w, "{\"type\":\"PRICE\",\"instrument\":\"XAU_USD\",\"time\":%q,\"bids\":[{\"price\":\"2655.4\"}],\"asks\":[{\"price\":\"2655.6\"}]}\n",
				at.Add(off).Format(time.RFC3339Nano))
			w.(http.Flusher).Flush()
		}
		price(6*time.Minute + 30*time.Second) // inside the last bar the seed read
		price(7*time.Minute + 10*time.Second) // on into the next one
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var closed, open []Bar
	if err := oandaClient(srv).Stream(ctx, "Oanda:XAUUSD", "1m", func(b Bar, isClosed bool, at int64) {
		if isClosed {
			closed = append(closed, b)
			return
		}
		open = append(open, b)
	}); err != nil {
		t.Fatal(err)
	}
	if len(closed) != 1 || closed[0].T != at.Add(6*time.Minute).UnixMilli() ||
		closed[0].V != 106 || closed[0].C != 2657 {
		t.Fatalf("the bar closed: %+v", closed)
	}
	last := open[len(open)-1]
	if last.T != at.Add(7*time.Minute).UnixMilli() || last.V != 0 {
		t.Fatalf("the bar opened: %+v", last)
	}
}

// The account's markets read as OpenBar's, with the step of their prices.
func TestOandaSymbols(t *testing.T) {
	srv, _ := oandaServer(t)
	defer srv.Close()
	o := oandaClient(srv)
	syms, err := o.Symbols(context.Background(), "Oanda:XAUUSD", "Oanda:EURUSD")
	if err != nil {
		t.Fatal(err)
	}
	if len(syms) != 2 || syms[0].Tick != 0.01 || syms[0].Desc != "Gold/USD" || syms[1].Tick != 0.00001 {
		t.Fatalf("%+v", syms)
	}
	// A market the account has not: charted all the same, its step unknown.
	if got, err := o.Symbols(context.Background(), "Oanda:XPTUSD"); err != nil || got[0].Tick != 0 || got[0].Name != "Oanda:XPTUSD" {
		t.Fatalf("%+v %v", got, err)
	}
	data, err := OandaList(context.Background(), srv.Client(), o)
	if err != nil {
		t.Fatal(err)
	}
	list, kinds, err := ParseOandaList(data)
	if err != nil || len(list) != 3 || list[0].ID != "Oanda:EURUSD" || list[1].Name != "Silver/USD" || list[2].Name != "Gold/USD" {
		t.Fatalf("%+v %v", list, err)
	}
	if kinds["Oanda:EURUSD"] != "oanda_forex" || kinds["Oanda:XAUUSD"] != "oanda_commodity" {
		t.Fatalf("kinds %v", kinds)
	}
	// Gold is charted even where the account has no metals at all.
	only, onlyKinds, err := ParseOandaList([]byte(`{"instruments":[{"name":"EUR_USD","displayName":"EUR/USD","pipLocation":-5}]}`))
	if err != nil || len(only) != 3 || only[2].ID != "Oanda:XAUUSD" || only[2].Alias != "黄金" {
		t.Fatalf("%+v %v", only, err)
	}
	if onlyKinds["Oanda:XAGUSD"] != "oanda_commodity" {
		t.Fatalf("kinds %v", onlyKinds)
	}
	// An index CFD files under the indices, a metal under the commodities.
	var cfd strings.Builder
	cfd.WriteString(`{"instruments":[{"name":"SPX500_USD","displayName":"US SPX 500","type":"CFD","pipLocation":-1},`)
	cfd.WriteString(`{"name":"BCO_USD","displayName":"Brent Crude Oil","type":"CFD","pipLocation":-3}]}`)
	_, cfdKinds, err := ParseOandaList([]byte(cfd.String()))
	if err != nil || cfdKinds["Oanda:SPX500USD"] != "oanda_index" || cfdKinds["Oanda:BCOUSD"] != "oanda_commodity" {
		t.Fatalf("cfd kinds %v %v", cfdKinds, err)
	}
	// Quotes: the middle of bid and ask, by market.
	ts, err := o.Quotes(context.Background(), []string{"Oanda:XAUUSD"})
	if err != nil || len(ts) != 1 || ts[0].Last != 2650.5 {
		t.Fatalf("%+v %v", ts, err)
	}
}

// 旧前缀 still names a market: earlier builds wrote "OANDA:", and what they
// left in a settings file is read as it was written.
func TestOandaOldPrefix(t *testing.T) {
	if !IsOanda("OANDA:XAUUSD") {
		t.Fatal("not OANDA's")
	}
	if code, err := oandaCode("OANDA:XAUUSD"); err != nil || code != "XAU_USD" {
		t.Fatalf("%q, %v", code, err)
	}
}

// A spot CFD's daily bars are aligned where its market opens: 18:00 in New
// York for the CME's metals, index CFDs and energy (WTI, natural gas, and
// OANDA's copper); 01:00 in London for Brent; a currency pair's at midnight
// in London, as before.
func TestOandaSpotDailyAlignment(t *testing.T) {
	seen := map[string]string{}
	mux := http.NewServeMux()
	serve := func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		seen[strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v3/instruments/"), "/candles")] = q.Get("granularity") + " " + q.Get("dailyAlignment") + " " + q.Get("alignmentTimezone")
		fmt.Fprint(w, `{"candles":[{"time":"2026-12-17T23:00:00Z","volume":1,"complete":true,"mid":{"o":"1","h":"2","l":"1","c":"1"}}]}`)
	}
	for _, code := range []string{"XAU_USD", "SPX500_USD", "EUR_USD", "WTICO_USD", "NATGAS_USD", "XCU_USD", "BCO_USD"} {
		mux.HandleFunc("/v3/instruments/"+code+"/candles", serve)
	}
	srv := httptest.NewServer(mux)
	defer srv.Close()
	o := oandaClient(srv)
	for _, sym := range []string{"Oanda:XAUUSD", "Oanda:SPX500USD", "Oanda:EURUSD", "Oanda:WTICOUSD", "Oanda:NATGASUSD", "Oanda:XCUUSD", "Oanda:BCOUSD"} {
		if _, err := o.Klines(context.Background(), sym, "1d", 0, 1); err != nil {
			t.Fatal(err)
		}
	}
	for code, want := range map[string]string{
		"XAU_USD":    "D 18 America/New_York",
		"SPX500_USD": "D 18 America/New_York",
		"EUR_USD":    "D 0 Europe/London",
		"WTICO_USD":  "D 18 America/New_York",
		"NATGAS_USD": "D 18 America/New_York",
		"XCU_USD":    "D 18 America/New_York",
		"BCO_USD":    "D 1 Europe/London",
	} {
		if got := seen[code]; got != want {
			t.Errorf("%s daily bars: %q, want %q", code, got, want)
		}
	}
}
