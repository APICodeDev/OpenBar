package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"candle/market"
)

// biquoteFake answers as biquote does, for a market opened from it.
func biquoteFake(t *testing.T) *httptest.Server {
	t.Helper()
	bars := func(w http.ResponseWriter, r *http.Request, ms int64) {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		limit = min(max(limit, 1), 500)
		to := time.Now().UTC().Truncate(time.Duration(ms) * time.Millisecond)
		var out []string
		for i := 0; i < limit; i++ {
			open := to.Add(-time.Duration(i) * time.Duration(ms) * time.Millisecond)
			out = append(out, fmt.Sprintf(`{"openTime":%q,"open":3650,"high":3652,"low":3648,"close":3651,"volume":0,"tickVolume":100,"isOpen":%v}`,
				open.Format(time.RFC3339), i == 0))
		}
		fmt.Fprintf(w, `{"symbol":"XAUUSD","bars":[%s]}`, strings.Join(out, ","))
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/XAUUSD/ohlc", func(w http.ResponseWriter, r *http.Request) {
		bars(w, r, 5*60_000)
	})
	mux.HandleFunc("/api/XAUUSD", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"symbol":"XAUUSD","bid":3650.1,"ask":3650.3,"mid":3650.2,"dayDiffPercent":1}`)
	})
	mux.HandleFunc("/api/latest", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"XAUUSD":{"symbol":"XAUUSD","mid":3650.2,"dayDiffPercent":1}}`)
	})
	mux.HandleFunc("/api/symbols/XAUUSD", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"name":"XAUUSD","description":"Gold vs US Dollar","tickSize":0.01}`)
	})
	return httptest.NewServer(mux)
}

// A market opened from biquote fills its chart with biquote's bars, named as
// it names them.
func TestBiquoteChart(t *testing.T) {
	srv := biquoteFake(t)
	defer srv.Close()
	a := testApp()
	a.bq = market.Biquote{HTTP: srv.Client(), Base: srv.URL, Every: 50 * time.Millisecond}
	queue := make(chan func(), 100)
	a.spawn = func(f func()) { go f() }
	a.post = func(f func()) { queue <- f }
	a.open("Biquote:XAUUSD", "5m")
	defer a.park()
	tt := newTester(a, true)
	for i := 0; i < 200 && (len(a.bars) < 10 || a.loading || a.tick("Biquote:XAUUSD") == 0); i++ {
		tt.Frame()
		select {
		case f := <-queue:
			f()
		default:
		}
		time.Sleep(5 * time.Millisecond)
	}
	if a.err != "" {
		t.Fatalf("the chart says %q", a.err)
	}
	if len(a.bars) < 10 || a.loading {
		t.Fatalf("%d bars, loading %v", len(a.bars), a.loading)
	}
	if tick := a.tick("Biquote:XAUUSD"); tick != 0.01 {
		t.Fatalf("the gold's step is %v", tick)
	}
	title, _ := a.legendSpans(a.pal, -1)
	if !slices.ContainsFunc(title, func(s ui.Span) bool { return strings.Contains(s.Text, "Biquote") }) {
		t.Fatalf("the legend does not say biquote: %+v", title)
	}
}
