package market

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// biquoteOHLC serves bars of a fixed run, newest first as biquote does, so
// many every ms. Any interval asked for is answered with them.
func biquoteOHLC(t *testing.T, ms int64, run int) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		to := time.Now().UTC().Add(time.Minute)
		if s := r.URL.Query().Get("to"); s != "" {
			p, err := time.Parse(time.RFC3339, s)
			if err != nil {
				t.Errorf("to %q: %v", s, err)
			}
			to = p
		}
		var bars []string
		for i := 0; i < run && len(bars) < limit; i++ {
			open := to.Truncate(time.Duration(ms) * time.Millisecond).Add(-time.Duration(i) * time.Duration(ms) * time.Millisecond)
			bars = append(bars, fmt.Sprintf(`{"openTime":%q,"open":%d,"high":%d,"low":%d,"close":%d,"volume":0,"tickVolume":%d,"isOpen":%v}`,
				open.Format(time.RFC3339), 100+i, 101+i, 99+i, 100+i, 5+i, i == 0))
		}
		fmt.Fprintf(w, `{"symbol":"XAUUSD","interval":%q,"bars":[%s]}`, r.URL.Query().Get("interval"), strings.Join(bars, ","))
	}
}

func biquoteServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/latest", func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query()["symbols"]; len(got) != 2 || got[0] != "EURUSD" || got[1] != "XAUUSD" {
			t.Errorf("symbols %v", got)
		}
		fmt.Fprint(w, `{"EURUSD":{"symbol":"EURUSD","bid":1.08209,"ask":1.08215,"mid":1.08212,"dayDiffPercent":-0.3343},
			"XAUUSD":{"symbol":"XAUUSD","bid":3658.755,"ask":3658.895,"mid":3658.825,"dayDiffPercent":1.7661}}`)
	})
	mux.HandleFunc("/api/symbols/XAUUSD", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"name":"XAUUSD","description":"Gold vs US Dollar","exchange":"OTC","type":"Commodity","digits":2,"tickSize":0.01}`)
	})
	mux.HandleFunc("/api/symbols/UNKNOWN", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"message":"No market 'UNKNOWN'"}`)
	})
	mux.HandleFunc("/api/XAUUSD/ohlc", biquoteOHLC(t, 5*60_000, 20))
	return httptest.NewServer(mux)
}

func TestBiquoteBars(t *testing.T) {
	srv := biquoteServer(t)
	defer srv.Close()
	b := Biquote{HTTP: srv.Client(), Base: srv.URL}
	bars, err := b.Klines(context.Background(), "Biquote:XAUUSD", "5m", 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(bars) != 10 || bars[0].T >= bars[9].T {
		t.Fatalf("%d bars, %v..%v", len(bars), bars[0].T, bars[len(bars)-1].T)
	}
	if bars[9].H <= bars[9].O || bars[9].V == 0 {
		t.Fatalf("the newest bar: %+v", bars[9])
	}
	if _, err := b.Klines(context.Background(), "XAUUSD", "5m", 0, 10); err == nil {
		t.Fatal("a market without the prefix was read")
	}
}

func TestBiquoteGroupedBars(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/XAUUSD/ohlc", biquoteOHLC(t, 60_000, 60))
	srv := httptest.NewServer(mux)
	defer srv.Close()
	b := Biquote{HTTP: srv.Client(), Base: srv.URL}
	bars, err := b.Klines(context.Background(), "Biquote:XAUUSD", "3m", 0, 6)
	if err != nil {
		t.Fatal(err)
	}
	if len(bars) != 6 {
		t.Fatalf("%d bars", len(bars))
	}
	for i, bar := range bars {
		if bar.T%180_000 != 0 || bar.T >= bars[min(i+1, 5)].T && i < 5 {
			t.Fatalf("bar %d: %+v", i, bar)
		}
	}
}

func TestBiquoteSymbols(t *testing.T) {
	srv := biquoteServer(t)
	defer srv.Close()
	b := Biquote{HTTP: srv.Client(), Base: srv.URL}
	syms, err := b.Symbols(context.Background(), "Biquote:XAUUSD")
	if err != nil {
		t.Fatal(err)
	}
	if len(syms) != 1 || syms[0].Name != "Biquote:XAUUSD" || syms[0].Tick != 0.01 || syms[0].Desc != "Gold vs US Dollar" {
		t.Fatalf("%+v", syms)
	}
	if _, err := b.Symbols(context.Background(), "Biquote:UNKNOWN"); err == nil {
		t.Fatal("an unknown market was found")
	}
}

func TestBiquoteWatch(t *testing.T) {
	srv := biquoteServer(t)
	defer srv.Close()
	b := Biquote{HTTP: srv.Client(), Base: srv.URL, Every: time.Millisecond}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var got []Ticker
	err := b.Watch(ctx, []string{"Biquote:EURUSD", "Biquote:XAUUSD"}, func(rt Ticker) {
		got = append(got, rt)
		if len(got) == 2 {
			cancel()
		}
	})
	if len(got) != 2 || err == nil { // cancelled, as the test ends it
		t.Fatalf("%d ticks, %v", len(got), err)
	}
	eur, xau := got[0], got[1]
	if eur.Symbol != "Biquote:EURUSD" || xau.Symbol != "Biquote:XAUUSD" {
		t.Fatalf("%+v", got)
	}
	if eur.Last != 1.08212 || eur.Open == eur.Last {
		t.Fatalf("the euro: %+v", eur)
	}
	if want := 3658.825 / (1 + 1.7661/100); xau.Open != want || xau.Last != 3658.825 {
		t.Fatalf("gold: %+v, want the open %v", xau, want)
	}
}

func TestBiquoteList(t *testing.T) {
	data := []byte(`[{"name":"XAUUSD","description":"Gold vs US Dollar","type":"Commodity","tickSize":0.01,"hasData":true},
		{"name":"EURUSD","description":"Euro vs US Dollar","type":"Forex","tickSize":0.00001,"hasData":true},
		{"name":"USDHNL","description":"USD / HNL","type":"Forex","tickSize":0.0001,"hasData":false},
		{"name":"AAPLUSDT","description":"Apple","type":"Stock","tickSize":0.01,"hasData":true},
		{"name":"USDTRY_HRM","description":"USD / TRY","type":"Forex","tickSize":0.0001,"source":"haremaltin","hasData":true},
		{"name":"US30","description":"US Wall Street 30 Index","type":"Index","tickSize":0.01},
		{"name":"US30_X10","description":"US Wall Street 30 Index x10","type":"Index","tickSize":0.01},
		{"name":"USTEC_X100","description":"US Tech 100 x100","type":"Index","tickSize":0.01}]`)
	list, kinds, err := ParseBiquoteList(data)
	if err != nil || len(list) != 4 {
		t.Fatalf("%+v, %v", list, err)
	}
	if list[0].ID != "Biquote:XAUUSD" || list[0].Code != "XAUUSD" || list[0].Tick != 0.01 || !IsBiquote(list[0].ID) {
		t.Fatalf("%+v", list[0])
	}
	if kinds["Biquote:XAUUSD"] != "Commodity" || kinds["Biquote:EURUSD"] != "Forex" {
		t.Fatalf("kinds %v", kinds)
	}
	// USDHNL is kept although the venue streams no price for it this minute: a
	// weekend leaves every currency and index unflagged, and their bars still
	// come. A stock, a Turkish feed's repeat and a levered contract are left out.
	for _, in := range list {
		if in.ID == "Biquote:AAPLUSDT" || in.ID == "Biquote:USDTRY_HRM" {
			t.Fatalf("a stock or a repeat was kept: %+v", list)
		}
		if in.ID == "Biquote:US30_X10" || in.ID == "Biquote:USTEC_X100" {
			t.Fatalf("a levered contract was kept: %+v", list)
		}
	}
	if list[2].ID != "Biquote:USDHNL" || list[3].ID != "Biquote:US30" {
		t.Fatalf("currencies and indices without a price this minute were left out: %+v", list)
	}
}

func TestBiquoteJSONShape(t *testing.T) {
	var tk biquoteTick
	if err := json.Unmarshal([]byte(`{"symbol":"XAUUSD","bid":1,"ask":2,"mid":1.5,"dayDiffPercent":0}`), &tk); err != nil || tk.price() != 1.5 {
		t.Fatalf("%+v, %v", tk, err)
	}
}

// 旧前缀 still names a market: earlier builds wrote "BQ:", and what they left
// in a settings file is read as it was written.
func TestBiquoteOldPrefix(t *testing.T) {
	if !IsBiquote("BQ:XAUUSD") {
		t.Fatal("not biquote's")
	}
	if code, err := biquoteCode("BQ:XAUUSD"); err != nil || code != "XAUUSD" {
		t.Fatalf("%q, %v", code, err)
	}
}
